//go:build windows

package source

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

// Process describes a process that owns (part of) the window.
type Process struct {
	PID     uint32
	ExePath string
	CmdLine string
	Cwd     string
}

// Window is the top-level window under a screen point together with the
// processes that own it and its child windows.
type Window struct {
	HWND      uintptr
	PID       uint32
	Title     string
	Titles    []string
	Processes []Process
}

type enumState struct {
	x, y int32
	self uint32
	hwnd uintptr
}

var (
	enumMu      sync.Mutex
	currentEnum *enumState
)

var enumWindowsProc = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
	st := currentEnum
	if hwnd == 0 || st == nil {
		return 1
	}
	if windowPID(hwnd) == st.self || !isUsableWindow(hwnd) {
		return 1
	}
	var r winapi.RECT
	winapi.ProcGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if st.x < r.Left || st.x >= r.Right || st.y < r.Top || st.y >= r.Bottom {
		return 1
	}
	st.hwnd = hwnd
	return 0
})

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	winapi.ProcGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func windowTitle(hwnd uintptr) string {
	n, _, _ := winapi.ProcGetWindowTextLengthW.Call(hwnd)
	if int(n) <= 0 {
		return ""
	}
	buf := make([]uint16, int(n)+1)
	r, _, _ := winapi.ProcGetWindowTextW.Call(hwnd,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:r])
}

func isCloaked(hwnd uintptr) bool {
	var cloaked uint32
	r, _, _ := winapi.ProcDwmGetWindowAttribute.Call(hwnd,
		uintptr(winapi.DWMWA_CLOAKED), uintptr(unsafe.Pointer(&cloaked)), 4)
	return r == 0 && cloaked != 0
}

var gwlExStyle = func() uintptr {
	v := int32(winapi.GWL_EXSTYLE)
	return uintptr(v)
}()

func isUsableWindow(hwnd uintptr) bool {
	if r, _, _ := winapi.ProcIsWindowVisible.Call(hwnd); r == 0 {
		return false
	}
	if r, _, _ := winapi.ProcIsIconic.Call(hwnd); r != 0 {
		return false
	}
	ex, _, _ := winapi.ProcGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if ex&uintptr(winapi.WS_EX_TRANSPARENT) != 0 {
		return false
	}
	return !isCloaked(hwnd)
}

// FindWindowAt returns the topmost visible top-level window covering the
// physical screen point (x, y). Windows owned by this process are skipped.
func FindWindowAt(x, y int) (Window, bool) {
	pt := winapi.POINT{X: int32(x), Y: int32(y)}
	hwndAt, _, _ := winapi.ProcWindowFromPoint.Call(uintptr(unsafe.Pointer(&pt)))
	root := uintptr(0)
	if hwndAt != 0 {
		root, _, _ = winapi.ProcGetAncestor.Call(hwndAt, uintptr(winapi.GA_ROOT))
		if root == 0 {
			root = hwndAt
		}
		if windowPID(root) == uint32(os.Getpid()) || !isUsableWindow(root) {
			root, hwndAt = 0, 0
		}
	}
	if root == 0 {
		st := &enumState{x: int32(x), y: int32(y), self: uint32(os.Getpid())}
		enumMu.Lock()
		currentEnum = st
		winapi.ProcEnumWindows.Call(enumWindowsProc, 0)
		currentEnum = nil
		enumMu.Unlock()
		if st.hwnd == 0 {
			return Window{}, false
		}
		root, hwndAt = st.hwnd, st.hwnd
	}
	return buildWindow(root, hwndAt), true
}

func buildWindow(root, hwndAt uintptr) Window {
	chain := make([]uintptr, 0, 8)
	seenHWND := make(map[uintptr]bool)
	cur := hwndAt
	for i := 0; i < 16 && cur != 0 && !seenHWND[cur]; i++ {
		seenHWND[cur] = true
		chain = append(chain, cur)
		if cur == root {
			break
		}
		next, _, _ := winapi.ProcGetAncestor.Call(cur, uintptr(winapi.GA_PARENT))
		if next == 0 || next == cur {
			break
		}
		cur = next
	}
	if root != 0 && !seenHWND[root] {
		chain = append(chain, root)
	}

	w := Window{HWND: root, PID: windowPID(root)}
	self := uint32(os.Getpid())
	seenTitle := make(map[string]bool)
	addTitle := func(t string) {
		if t == "" || seenTitle[t] {
			return
		}
		seenTitle[t] = true
		w.Titles = append(w.Titles, t)
		if w.Title == "" {
			w.Title = t
		}
	}
	addTitle(windowTitle(root))
	seenPID := make(map[uint32]bool)
	addPID := func(pid uint32) {
		if pid == 0 || pid == self || seenPID[pid] {
			return
		}
		seenPID[pid] = true
		w.Processes = append(w.Processes, processInfo(pid))
	}
	addPID(w.PID)
	for _, h := range chain {
		addTitle(windowTitle(h))
		addPID(windowPID(h))
	}
	return w
}

func processInfo(pid uint32) Process {
	p := Process{PID: pid}
	h, _, _ := winapi.ProcOpenProcess.Call(winapi.PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if h != 0 {
		p.ExePath = fullProcessImageName(h)
		winapi.ProcCloseHandle.Call(h)
	}
	p.CmdLine, p.Cwd = readProcessParams(pid)
	return p
}

func fullProcessImageName(h uintptr) string {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := winapi.ProcQueryFullProcessImageNameW.Call(h, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 || size == 0 || int(size) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

type processBasicInformation struct {
	ExitStatus                   uintptr
	PebBaseAddress               uintptr
	AffinityMask                 uintptr
	BasePriority                 uintptr
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
}

// Offsets inside the process environment block and RTL_USER_PROCESS_PARAMETERS
// for the current pointer size.
var (
	pebParamsOffset = func() uintptr {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return 0x20
		}
		return 0x10
	}()
	curDirOffset = func() uintptr {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return 0x38
		}
		return 0x24
	}()
	cmdLineOffset = func() uintptr {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return 0x70
		}
		return 0x40
	}()
	ucsBufferOffset = func() uintptr {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return 8
		}
		return 4
	}()
	ucsSize = func() uintptr {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return 16
		}
		return 8
	}()
)

func readProcessParams(pid uint32) (cmdLine, cwd string) {
	h, _, _ := winapi.ProcOpenProcess.Call(
		winapi.PROCESS_QUERY_INFORMATION|winapi.PROCESS_VM_READ, 0, uintptr(pid))
	if h == 0 {
		h, _, _ = winapi.ProcOpenProcess.Call(
			winapi.PROCESS_QUERY_LIMITED_INFORMATION|winapi.PROCESS_VM_READ, 0, uintptr(pid))
	}
	if h == 0 {
		return "", ""
	}
	defer winapi.ProcCloseHandle.Call(h)

	var pbi processBasicInformation
	var ret uintptr
	st, _, _ := winapi.ProcNtQueryInformationProcess.Call(h, 0,
		uintptr(unsafe.Pointer(&pbi)), unsafe.Sizeof(pbi), uintptr(unsafe.Pointer(&ret)))
	if uint32(st) != 0 || pbi.PebBaseAddress == 0 {
		return "", ""
	}

	ptrBuf := make([]byte, unsafe.Sizeof(uintptr(0)))
	if !readProcessMemory(h, pbi.PebBaseAddress+pebParamsOffset, ptrBuf) {
		return "", ""
	}
	params := *(*uintptr)(unsafe.Pointer(&ptrBuf[0]))
	if params == 0 {
		return "", ""
	}
	block := make([]byte, 0x100)
	if !readProcessMemory(h, params, block) {
		return "", ""
	}
	readUS := func(offset uintptr) string {
		if offset+ucsSize > uintptr(len(block)) {
			return ""
		}
		length := *(*uint16)(unsafe.Pointer(&block[offset]))
		buffer := *(*uintptr)(unsafe.Pointer(&block[offset+ucsBufferOffset]))
		if length == 0 || buffer == 0 {
			return ""
		}
		if length > 0xFFFE {
			length = 0xFFFE
		}
		raw := make([]byte, int(length))
		if !readProcessMemory(h, buffer, raw) {
			return ""
		}
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = uint16(raw[i*2]) | uint16(raw[i*2+1])<<8
		}
		return syscall.UTF16ToString(u16)
	}
	return readUS(cmdLineOffset), readUS(curDirOffset)
}

func readProcessMemory(h, addr uintptr, dst []byte) bool {
	if addr == 0 || len(dst) == 0 {
		return false
	}
	var n uintptr
	r, _, _ := winapi.ProcReadProcessMemory.Call(h, addr,
		uintptr(unsafe.Pointer(&dst[0])), uintptr(len(dst)), uintptr(unsafe.Pointer(&n)))
	return r != 0 && n == uintptr(len(dst))
}

type handleEntry struct {
	Object                uintptr
	UniqueProcessID       uintptr
	HandleValue           uintptr
	GrantedAccess         uint32
	CreatorBackTraceIndex uint16
	ObjectTypeIndex       uint16
	HandleAttributes      uint32
	Reserved              uint32
}

func queryHandlesForPIDs(pids map[uintptr]bool) map[uintptr][]uintptr {
	if len(pids) == 0 {
		return nil
	}
	size := uintptr(1 << 20)
	for attempt := 0; attempt < 8; attempt++ {
		buf := make([]byte, size)
		var ret uintptr
		st, _, _ := winapi.ProcNtQuerySystemInformation.Call(
			winapi.SystemExtendedHandleInformation,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			uintptr(unsafe.Pointer(&ret)))
		if uint32(st) == winapi.STATUS_INFO_LENGTH_MISMATCH {
			if ret > size {
				size = ret + 1<<20
			} else {
				size *= 2
			}
			if size > 256<<20 {
				return nil
			}
			continue
		}
		if st != 0 {
			return nil
		}
		header := 2 * unsafe.Sizeof(uintptr(0))
		entrySize := unsafe.Sizeof(handleEntry{})
		count := *(*uintptr)(unsafe.Pointer(&buf[0]))
		maxCount := uintptr((len(buf) - int(header)) / int(entrySize))
		if count > maxCount {
			count = maxCount
		}
		out := make(map[uintptr][]uintptr)
		base := unsafe.Pointer(&buf[0])
		for i := uintptr(0); i < count; i++ {
			e := (*handleEntry)(unsafe.Add(base, header+i*entrySize))
			if pids[e.UniqueProcessID] {
				out[e.UniqueProcessID] = append(out[e.UniqueProcessID], e.HandleValue)
			}
		}
		runtime.KeepAlive(buf)
		return out
	}
	return nil
}

// OpenFileCandidates inspects the handles held by the window's processes and
// returns image files they currently have open. It is best-effort and returns
// nothing when handles cannot be queried or duplicated.
func OpenFileCandidates(w Window) []Candidate {
	pids := make(map[uintptr]bool)
	for _, p := range w.Processes {
		if p.PID != 0 {
			pids[uintptr(p.PID)] = true
		}
	}
	byPID := queryHandlesForPIDs(pids)
	if len(byPID) == 0 {
		return nil
	}
	var out []Candidate
	seen := make(map[string]bool)
	for _, p := range w.Processes {
		handles := byPID[uintptr(p.PID)]
		if len(handles) == 0 {
			continue
		}
		for _, path := range finalPathsForHandles(uintptr(p.PID), handles) {
			key := strings.ToLower(path)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Candidate{Path: path, Via: "open-handle"})
		}
	}
	return out
}

func finalPathsForHandles(pid uintptr, handles []uintptr) []string {
	h, _, _ := winapi.ProcOpenProcess.Call(
		winapi.PROCESS_DUP_HANDLE|winapi.PROCESS_QUERY_LIMITED_INFORMATION, 0, pid)
	if h == 0 {
		return nil
	}
	defer winapi.ProcCloseHandle.Call(h)
	cur, _, _ := winapi.ProcGetCurrentProcess.Call()
	buf := make([]uint16, 1024)
	var out []string
	seen := make(map[string]bool)
	const maxHandles = 4096
	if len(handles) > maxHandles {
		handles = handles[:maxHandles]
	}
	for _, hv := range handles {
		var dup uintptr
		r, _, _ := winapi.ProcDuplicateHandle.Call(h, hv, cur,
			uintptr(unsafe.Pointer(&dup)), 0, 0, winapi.DUPLICATE_SAME_ACCESS)
		if r == 0 || dup == 0 {
			continue
		}
		n, _, _ := winapi.ProcGetFinalPathNameByHandleW.Call(dup,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if int(n) > len(buf) {
			big := make([]uint16, n+1)
			n, _, _ = winapi.ProcGetFinalPathNameByHandleW.Call(dup,
				uintptr(unsafe.Pointer(&big[0])), uintptr(len(big)), 0)
			if n > 0 && int(n) <= len(big) {
				buf = big
			}
		}
		winapi.ProcCloseHandle.Call(dup)
		if n == 0 || int(n) > len(buf) {
			continue
		}
		p := stripLongPathPrefix(syscall.UTF16ToString(buf[:n]))
		if !IsImagePath(p) || !isRegularFile(p) {
			continue
		}
		key := strings.ToLower(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

func stripLongPathPrefix(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(p, `\\?\`) {
		return p[4:]
	}
	return p
}
