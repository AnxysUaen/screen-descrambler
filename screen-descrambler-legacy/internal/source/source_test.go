//go:build windows

package source

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

func TestSplitCommandLine(t *testing.T) {
	got := splitCommandLine(`"C:\Program Files\Viewer\view.exe" "C:\pics\my photo.png" --flag=1`)
	want := []string{`C:\Program Files\Viewer\view.exe`, `C:\pics\my photo.png`, `--flag=1`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitCommandLine = %q, want %q", got, want)
	}
	got = splitCommandLine(`viewer.exe "C:\dir\a.png"`)
	want = []string{`viewer.exe`, `C:\dir\a.png`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("escaped splitCommandLine = %q, want %q", got, want)
	}
}

func TestExtractTitleNames(t *testing.T) {
	cases := []struct {
		title string
		want  []string
	}{
		{"photo.png - Photos", []string{"photo.png"}},
		{"my image.jpg | ImageGlass", []string{"my image.jpg"}},
		{`C:\pics\a.jpg - Viewer`, []string{`C:\pics\a.jpg`, "a.jpg"}},
		{"[Viewer] b.webp", []string{"b.webp"}},
		{"No extension here", nil},
		{"", nil},
	}
	for _, tc := range cases {
		got := extractTitleNames(tc.title)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("extractTitleNames(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("..", "..", "testdata", name)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	dst := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return dst
}

func TestTokenToPathFileURL(t *testing.T) {
	p := tokenToPath("file:///C:/Users/test/my%20photo.png")
	want := filepath.FromSlash("C:/Users/test/my photo.png")
	if p != want {
		t.Fatalf("tokenToPath(file URL) = %q, want %q", p, want)
	}
	if got := tokenToPath("--not-a-path"); got != "" {
		t.Fatalf("tokenToPath(flag) = %q", got)
	}
}

func TestPathsFromCommandLine(t *testing.T) {
	img := copyFixture(t, "encrypted.png")
	dir := filepath.Dir(img)
	cmd := `"C:\Viewer\viewer.exe" "` + img + `"`
	got := pathsFromCommandLine(cmd, dir, `C:\Viewer`)
	if len(got) != 1 || !strings.EqualFold(got[0], img) {
		t.Fatalf("pathsFromCommandLine = %q, want [%q]", got, img)
	}
	// Relative path resolved against the process working directory.
	base := filepath.Base(img)
	got = pathsFromCommandLine(`viewer.exe `+base, dir, `C:\Viewer`)
	if len(got) != 1 || !strings.EqualFold(got[0], img) {
		t.Fatalf("relative path = %q, want [%q]", got, img)
	}
}

func TestLoadImageAndSize(t *testing.T) {
	imgPath := copyFixture(t, "encrypted.png")
	w, h, err := ImageSize(imgPath)
	if err != nil {
		t.Fatalf("ImageSize: %v", err)
	}
	if w != 240 || h != 160 {
		t.Fatalf("ImageSize = %dx%d, want 240x160", w, h)
	}
	im, err := LoadImage(imgPath)
	if err != nil {
		t.Fatalf("LoadImage: %v", err)
	}
	if im.W != w || im.H != h || len(im.Pixels) != w*h*4 {
		t.Fatalf("LoadImage = %dx%d len=%d", im.W, im.H, len(im.Pixels))
	}
	if im.Pixels[3] != 255 {
		t.Fatalf("alpha = %d, want 255", im.Pixels[3])
	}
}

func TestDecodeBMP(t *testing.T) {
	// 2x2 bottom-up 24-bit BMP: top row red, bottom row blue.
	w, h := 2, 2
	stride := ((w*3 + 3) / 4) * 4
	row := func(b, g, r byte) []byte {
		buf := make([]byte, stride)
		for x := 0; x < w; x++ {
			buf[x*3] = b
			buf[x*3+1] = g
			buf[x*3+2] = r
		}
		return buf
	}
	pixelData := append(append([]byte{}, row(255, 0, 0)...), row(0, 0, 255)...)
	hdr := make([]byte, 54)
	copy(hdr[0:2], []byte("BM"))
	off := uint32(54)
	size := off + uint32(len(pixelData))
	hdr[2], hdr[3], hdr[4], hdr[5] = byte(size), byte(size>>8), byte(size>>16), byte(size>>24)
	hdr[10], hdr[11], hdr[12], hdr[13] = byte(off), byte(off>>8), byte(off>>16), byte(off>>24)
	hdr[14] = 40
	hdr[18], hdr[19] = byte(w), byte(w>>8)
	hdr[22], hdr[23] = byte(h), byte(h>>8)
	hdr[26] = 1
	hdr[28] = 24
	file := append(hdr, pixelData...)
	im, err := decodeBMP(file)
	if err != nil {
		t.Fatalf("decodeBMP: %v", err)
	}
	if im.W != 2 || im.H != 2 {
		t.Fatalf("size = %dx%d", im.W, im.H)
	}
	// Top-left pixel should be red: B=0,G=0,R=255.
	if im.Pixels[0] != 0 || im.Pixels[1] != 0 || im.Pixels[2] != 255 {
		t.Fatalf("top-left BGRA = %v, want red", im.Pixels[:4])
	}
}

func TestValidPIDL(t *testing.T) {
	// One 4-byte item followed by the 2-byte terminator.
	good := []byte{4, 0, 0x10, 0x20, 0, 0}
	if !validPIDL(good) {
		t.Fatal("valid PIDL rejected")
	}
	if validPIDL([]byte{4, 0, 0x10}) || validPIDL([]byte{0, 0}) {
		t.Fatal("invalid PIDL accepted")
	}
}

func TestPIDLPathsFromShell(t *testing.T) {
	img := copyFixture(t, "encrypted.png")
	shell32 := syscall.NewLazyDLL("shell32.dll")
	proc := shell32.NewProc("SHSimpleIDListFromPath")
	u, err := syscall.UTF16PtrFromString(img)
	if err != nil {
		t.Fatal(err)
	}
	pidl, _, _ := proc.Call(uintptr(unsafe.Pointer(u)))
	if pidl == 0 {
		t.Skip("SHSimpleIDListFromPath unavailable")
	}
	defer syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree").Call(pidl)

	cur, _, _ := winapi.ProcGetCurrentProcess.Call()
	var raw []byte
	off := uintptr(0)
	for i := 0; i < 64; i++ {
		var szBuf [2]byte
		if !readProcessMemory(cur, pidl+off, szBuf[:]) {
			break
		}
		sz := binary.LittleEndian.Uint16(szBuf[:])
		if sz == 0 {
			raw = append(raw, 0, 0)
			break
		}
		chunk := make([]byte, sz)
		if !readProcessMemory(cur, pidl+off, chunk) {
			break
		}
		raw = append(raw, chunk...)
		off += uintptr(sz)
	}
	if len(raw) == 0 {
		t.Fatal("could not read PIDL bytes")
	}
	for _, data := range [][]byte{raw, append([]byte{0x14, 0, 0, 0}, raw...)} {
		got := pidlPaths(data)
		if len(got) == 0 || !strings.EqualFold(got[0], img) {
			t.Fatalf("pidlPaths = %v, want [%q]", got, img)
		}
	}
}

func TestOrderRecentValues(t *testing.T) {
	vals := []regValue{
		{Name: "a.png", Data: []byte{1}},
		{Name: "b.png", Data: []byte{2}},
		{Name: "c.png", Data: []byte{3}},
		{Name: "MRUListEx", Data: []byte{2, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}},
	}
	got := orderRecentValues(vals)
	if len(got) < 3 || got[0].Name != "c.png" || got[1].Name != "b.png" || got[2].Name != "a.png" {
		t.Fatalf("orderRecentValues order = %+v", got)
	}
}

func TestCandidatesFromWindow(t *testing.T) {
	img := copyFixture(t, "encrypted.png")
	w := Window{
		Title:  filepath.Base(img) + " - Viewer",
		Titles: []string{filepath.Base(img) + " - Viewer"},
		Processes: []Process{{
			PID:     1,
			CmdLine: `"C:\Viewer\viewer.exe" "` + img + `"`,
		}},
	}
	cands := Candidates(w)
	if len(cands) == 0 || !strings.EqualFold(cands[0].Path, img) {
		t.Fatalf("Candidates = %+v, want first %q", cands, img)
	}
}

func solidBGRA(w, h int, b, g, r byte) []byte {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i] = b
		pix[i+1] = g
		pix[i+2] = r
		pix[i+3] = 255
	}
	return pix
}

func TestBlockDiff(t *testing.T) {
	a := solidBGRA(64, 64, 50, 100, 200)
	b := solidBGRA(32, 32, 50, 100, 200)
	if d := BlockDiff(a, 64, 64, b, 32, 32); d > 0.001 {
		t.Fatalf("identical images differ by %.3f", d)
	}
	c := solidBGRA(64, 64, 10, 20, 30)
	if d := BlockDiff(a, 64, 64, c, 64, 64); d < 50 {
		t.Fatalf("unrelated images differ by only %.3f", d)
	}
}

func TestScanAppImagesAndAspectFilter(t *testing.T) {
	root := t.TempDir()
	ori := filepath.Join(root, "123", "nt_qq", "nt_data", "Pic", "2026-12", "Ori")
	thumb := filepath.Join(root, "123", "nt_qq", "nt_data", "Pic", "2026-12", "Thumb")
	other := filepath.Join(root, "123", "nt_qq", "nt_data", "Other")
	for _, d := range []string{ori, thumb, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "encrypted.png"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(p string) {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oriFile := filepath.Join(ori, "a.png")
	thumbFile := filepath.Join(thumb, "a_0.png")
	write(oriFile)
	write(thumbFile)
	write(filepath.Join(other, "ignored.png"))

	spec := appCacheSpec{root: root, mustContain: `\nt_data\pic\`}
	entries := scanAppImages(spec)
	if len(entries) != 2 {
		t.Fatalf("scanAppImages returned %d entries, want 2: %+v", len(entries), entries)
	}
	if !entries[0].ori || filepath.Base(entries[0].path) != "a.png" {
		t.Fatalf("Ori image not first: %+v", entries)
	}
	if w, h, ok := cachedImageSize(entries[0].path, entries[0].mod); !ok || w != 240 || h != 160 {
		t.Fatalf("dimensions = %dx%d ok=%v", w, h, ok)
	}
	// 240x160 has aspect 1.5; a matching rectangle must find it.
	got := appImageCandidates([]appCacheSpec{spec}, 240, 160)
	if len(got) == 0 || !strings.Contains(got[0].Path, "Ori") {
		t.Fatalf("appImageCandidates = %+v, want Ori image first", got)
	}
	if len(got) != 1 {
		t.Fatalf("appImageCandidates kept %d variants of one picture: %+v", len(got), got)
	}
	if got[0].PreviewPath == "" || !strings.Contains(got[0].PreviewPath, "Thumb") {
		t.Fatalf("PreviewPath = %q, want the Thumb variant", got[0].PreviewPath)
	}
	// A square display rectangle is far from the image aspect and returns nothing.
	if got := appImageCandidates([]appCacheSpec{spec}, 160, 160); len(got) != 0 {
		t.Fatalf("aspect filter returned %+v for a square rect", got)
	}
}

func TestParseEverythingPaths(t *testing.T) {
	out := []byte("C:\\pics\\571af7c9.jpg\r\nC:\\pics\\571af7c9.jpg.bak\r\n\"D:\\other\\571AF7C9.JPG\"\r\n")
	got := parseEverythingPaths(out, "571af7c9.jpg")
	if len(got) != 2 || got[0] != `C:\pics\571af7c9.jpg` || got[1] != `D:\other\571AF7C9.JPG` {
		t.Fatalf("parseEverythingPaths = %q", got)
	}
}

func TestAppImageGroupKey(t *testing.T) {
	base := filepath.Join("C:", "pics", "2026-12")
	a := appImageGroupKey(filepath.Join(base, "Ori", "abc123.jpg"))
	b := appImageGroupKey(filepath.Join(base, "Thumb", "abc123_0.jpg"))
	c := appImageGroupKey(filepath.Join(base, "Thumb", "abc123_720.jpg"))
	if a != b || a != c {
		t.Fatalf("variants not grouped: %q %q %q", a, b, c)
	}
	if d := appImageGroupKey(filepath.Join(base, "Ori", "other.jpg")); d == a {
		t.Fatalf("different images share group %q", a)
	}
}

func TestProcessInfoSelf(t *testing.T) {
	pid := uint32(os.Getpid())
	p := processInfo(pid)
	if p.PID != pid {
		t.Fatalf("PID = %d", p.PID)
	}
	if p.Cwd == "" {
		t.Fatalf("Cwd is empty for the current process")
	}
	if !strings.Contains(strings.ToLower(p.CmdLine), "go") &&
		!strings.Contains(strings.ToLower(p.CmdLine), "test") {
		t.Logf("current command line: %q", p.CmdLine)
	}
}
