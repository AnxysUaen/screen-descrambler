//go:build windows

package source

import (
	"encoding/binary"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

type regValue struct {
	Name string
	Data []byte
}

func openRegKey(path string) uintptr {
	p := winapi.UTF16Ptr(path)
	var hkey uintptr
	r, _, _ := winapi.ProcRegOpenKeyExW.Call(winapi.HKEYCurrentUser,
		uintptr(unsafe.Pointer(p)), 0, winapi.KEY_READ,
		uintptr(unsafe.Pointer(&hkey)))
	runtime.KeepAlive(p)
	if r != 0 {
		return 0
	}
	return hkey
}

func regEnumValues(path string) []regValue {
	hkey := openRegKey(path)
	if hkey == 0 {
		return nil
	}
	defer winapi.ProcRegCloseKey.Call(hkey)

	nameBuf := make([]uint16, 512)
	dataBuf := make([]byte, 4096)
	var out []regValue
	const maxValues = 512
	for idx := uint32(0); idx < maxValues; {
		nameLen := uint32(len(nameBuf))
		dataLen := uint32(len(dataBuf))
		var typ uint32
		r, _, _ := winapi.ProcRegEnumValueW.Call(hkey, uintptr(idx),
			uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(unsafe.Pointer(&nameLen)),
			0, uintptr(unsafe.Pointer(&typ)),
			uintptr(unsafe.Pointer(&dataBuf[0])), uintptr(unsafe.Pointer(&dataLen)))
		if r == winapi.ERROR_MORE_DATA {
			if dataLen > uint32(len(dataBuf)) && dataLen <= 1<<20 {
				dataBuf = make([]byte, dataLen)
				continue
			}
			if nameLen > uint32(len(nameBuf)) && nameLen <= 4096 {
				nameBuf = make([]uint16, nameLen)
				continue
			}
			idx++
			continue
		}
		if r == winapi.ERROR_NO_MORE_ITEMS {
			break
		}
		if r != 0 {
			if len(out) == 0 {
				return nil
			}
			break
		}
		if nameLen > uint32(len(nameBuf)) {
			nameLen = uint32(len(nameBuf))
		}
		if dataLen > uint32(len(dataBuf)) {
			dataLen = uint32(len(dataBuf))
		}
		name := syscall.UTF16ToString(nameBuf[:nameLen])
		out = append(out, regValue{Name: name, Data: append([]byte(nil), dataBuf[:dataLen]...)})
		idx++
	}
	return out
}

func regEnumSubKeys(path string) []string {
	hkey := openRegKey(path)
	if hkey == 0 {
		return nil
	}
	defer winapi.ProcRegCloseKey.Call(hkey)

	buf := make([]uint16, 256)
	var out []string
	const maxKeys = 128
	for idx := uint32(0); idx < maxKeys; {
		n := uint32(len(buf))
		r, _, _ := winapi.ProcRegEnumKeyExW.Call(hkey, uintptr(idx),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)),
			0, 0, 0, 0)
		if r == winapi.ERROR_MORE_DATA {
			if n > uint32(len(buf)) && n <= 4096 {
				buf = make([]uint16, n)
				continue
			}
			idx++
			continue
		}
		if r == winapi.ERROR_NO_MORE_ITEMS {
			break
		}
		if r != 0 {
			break
		}
		if n > uint32(len(buf)) {
			n = uint32(len(buf))
		}
		out = append(out, syscall.UTF16ToString(buf[:n]))
		idx++
	}
	return out
}

// validPIDL reports whether b starts with a well-formed, NUL-terminated item
// id list that stays inside the slice.
func validPIDL(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	off := 0
	items := 0
	for {
		if off+2 > len(b) {
			return false
		}
		sz := int(binary.LittleEndian.Uint16(b[off : off+2]))
		if sz == 0 {
			return items > 0
		}
		if sz < 2 || off+sz > len(b) || off > 8192 {
			return false
		}
		off += sz
		items++
		if items > 64 {
			return false
		}
	}
}

// pidlPaths recovers filesystem paths from a registry value that stores one
// or more shell item id lists, possibly preceded by a small header.
func pidlPaths(data []byte) []string {
	if len(data) < 4 {
		return nil
	}
	maxOff := 32
	if len(data)-2 < maxOff {
		maxOff = len(data) - 2
	}
	var out []string
	for off := 0; off <= maxOff; off += 2 {
		if !validPIDL(data[off:]) {
			continue
		}
		var buf [1024]uint16
		r, _, _ := winapi.ProcSHGetPathFromIDListW.Call(
			uintptr(unsafe.Pointer(&data[off])),
			uintptr(unsafe.Pointer(&buf[0])))
		runtime.KeepAlive(data)
		if r == 0 {
			continue
		}
		p := syscall.UTF16ToString(buf[:])
		if p == "" {
			continue
		}
		out = append(out, p)
		if len(out) >= 2 {
			break
		}
	}
	return out
}

var (
	recentMu     sync.Mutex
	recentLoaded bool
	recentAt     time.Time
	recentList   []string
)

const recentCacheTTL = 2 * time.Second

func recentPaths() []string {
	recentMu.Lock()
	defer recentMu.Unlock()
	if recentLoaded && time.Since(recentAt) < recentCacheTTL {
		return recentList
	}
	recentList = collectRecentPaths()
	recentLoaded = true
	recentAt = time.Now()
	return recentList
}

func collectRecentPaths() []string {
	const (
		recentDocsKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\RecentDocs`
		comDlgKey     = `Software\Microsoft\Windows\CurrentVersion\Explorer\ComDlg32\OpenSavePidlMRU`
	)
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p == "" || !IsImagePath(p) || !isRegularFile(p) {
			return
		}
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		if len(out) < 400 {
			out = append(out, p)
		}
	}
	collectKey := func(key string, includeSubKeys bool) {
		vals := regEnumValues(key)
		vals = orderRecentValues(vals)
		for _, v := range vals {
			if strings.EqualFold(v.Name, "MRUListEx") {
				continue
			}
			for _, p := range pidlPaths(v.Data) {
				add(p)
			}
		}
		if !includeSubKeys {
			return
		}
		for _, sub := range regEnumSubKeys(key) {
			subPath := key + `\` + sub
			for _, v := range regEnumValues(subPath) {
				if strings.EqualFold(v.Name, "MRUListEx") {
					continue
				}
				for _, p := range pidlPaths(v.Data) {
					add(p)
				}
			}
		}
	}
	collectKey(recentDocsKey, true)
	collectKey(comDlgKey, true)
	return out
}

// orderRecentValues puts values in the order given by the MRUListEx value
// (a sequence of little-endian value indices terminated by 0xFFFFFFFF).
// Values not listed are appended in enumeration order.
func orderRecentValues(vals []regValue) []regValue {
	var mru []byte
	for _, v := range vals {
		if strings.EqualFold(v.Name, "MRUListEx") {
			mru = v.Data
			break
		}
	}
	if len(mru) < 4 {
		return vals
	}
	used := make([]bool, len(vals))
	out := make([]regValue, 0, len(vals))
	for i := 0; i+4 <= len(mru); i += 4 {
		idx := binary.LittleEndian.Uint32(mru[i : i+4])
		if idx == 0xFFFFFFFF {
			break
		}
		if int(idx) < len(vals) && !used[idx] {
			used[idx] = true
			out = append(out, vals[idx])
		}
	}
	for i, v := range vals {
		if !used[i] {
			out = append(out, v)
		}
	}
	return out
}
