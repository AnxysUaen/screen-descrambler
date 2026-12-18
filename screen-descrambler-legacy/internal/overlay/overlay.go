// Package overlay implements a click-through layered top-level window that
// displays a decrypted image at a fixed screen position. It only paints; it
// never receives input and is excluded from screen capture (Windows 10 2004+)
// so the detector can keep seeing the underlying obfuscated image.
//
//go:build windows

package overlay

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

const className = "ScreenDescramblerOverlay"

var (
	classPtr   *uint16
	classReg   bool
	wndProcPtr uintptr
)

func init() {
	classPtr = winapi.UTF16Ptr(className)
	wndProcPtr = syscall.NewCallback(windowProc)
}

func windowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case winapi.WM_NCHITTEST:
		// Belt and braces in addition to WS_EX_TRANSPARENT: let every click
		// fall through to the window underneath.
		return ^uintptr(0) // HTTRANSPARENT == -1
	}
	r, _, _ := winapi.ProcDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// Overlay owns the layered window.
type Overlay struct {
	hwnd     uintptr
	excluded bool
	visible  bool
	w, h     int
}

// New creates the hidden overlay window. It must be called on the UI thread
// that runs the message loop.
func New() (*Overlay, error) {
	hInst := winapi.GetModuleHandle()
	if !classReg {
		wc := winapi.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(winapi.WNDCLASSEXW{})),
			LpfnWndProc:   wndProcPtr,
			HInstance:     hInst,
			LpszClassName: classPtr,
		}
		atom, _, err := winapi.ProcRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			return nil, fmt.Errorf("RegisterClassExW overlay: %w", err)
		}
		classReg = true
	}

	exStyle := winapi.WS_EX_LAYERED | winapi.WS_EX_TRANSPARENT |
		winapi.WS_EX_TOPMOST | winapi.WS_EX_TOOLWINDOW | winapi.WS_EX_NOACTIVATE
	hwnd, _, err := winapi.ProcCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(winapi.UTF16Ptr("ScreenDescrambler Overlay"))),
		uintptr(winapi.WS_POPUP),
		0, 0, 1, 1,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW overlay: %w", err)
	}
	o := &Overlay{hwnd: hwnd}
	// Hide from screen captures / screen sharing. This is what prevents the
	// detector from tripping over its own overlay.
	o.tryExcludeFromCapture()
	return o, nil
}

// HWND returns the underlying window handle.
func (o *Overlay) HWND() uintptr { return o.hwnd }

// CaptureExcluded reports whether SetWindowDisplayAffinity succeeded. When it
// is false the overlay may show up in screenshots (very old Windows builds).
func (o *Overlay) CaptureExcluded() bool { return o.excluded }

func (o *Overlay) tryExcludeFromCapture() {
	r, _, _ := winapi.ProcSetWindowDisplayAffinity.Call(o.hwnd, winapi.WDA_EXCLUDEFROMCAPTURE)
	if r != 0 {
		o.excluded = true
	}
}

// Show displays pixels (top-down BGRA, 4 bytes per pixel) at the given
// virtual-screen rectangle. The image is scaled only if its size differs from
// the rectangle, which callers avoid. Window pixels get alpha 255.
func (o *Overlay) Show(x, y, w, h int, pixels []byte) error {
	if w <= 0 || h <= 0 || len(pixels) < w*h*4 {
		return errors.New("overlay: invalid image buffer")
	}
	if o.hwnd == 0 {
		return errors.New("overlay: window destroyed")
	}

	hdcScreen, _, _ := winapi.ProcGetDC.Call(0)
	if hdcScreen == 0 {
		return errors.New("overlay: GetDC failed")
	}
	defer winapi.ProcReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := winapi.ProcCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return errors.New("overlay: CreateCompatibleDC failed")
	}
	defer winapi.ProcDeleteDC.Call(hdcMem)

	bi := winapi.BITMAPINFO{}
	bi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bi.BmiHeader))
	bi.BmiHeader.BiWidth = int32(w)
	bi.BmiHeader.BiHeight = -int32(h) // top-down
	bi.BmiHeader.BiPlanes = 1
	bi.BmiHeader.BiBitCount = 32
	bi.BmiHeader.BiCompression = winapi.BI_RGB

	var bits unsafe.Pointer
	hbm, _, err := winapi.ProcCreateDIBSection.Call(hdcMem,
		uintptr(unsafe.Pointer(&bi)), winapi.DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		return fmt.Errorf("overlay: CreateDIBSection failed: %w", err)
	}
	defer winapi.ProcDeleteObject.Call(hbm)

	// Copy with alpha forced opaque. Because the DIB is top-down 32bpp its
	// rows are tightly packed (4-byte aligned).
	dst := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i < len(dst); i += 4 {
		dst[i] = pixels[i]
		dst[i+1] = pixels[i+1]
		dst[i+2] = pixels[i+2]
		dst[i+3] = 255
	}

	old, _, _ := winapi.ProcSelectObject.Call(hdcMem, hbm)

	ptDst := winapi.POINT{X: int32(x), Y: int32(y)}
	size := winapi.SIZE{CX: int32(w), CY: int32(h)}
	ptSrc := winapi.POINT{}
	blend := winapi.BLENDFUNCTION{
		BlendOp:             winapi.AC_SRC_OVER,
		SourceConstantAlpha: 255,
		AlphaFormat:         winapi.AC_SRC_ALPHA,
	}
	r, _, uerr := winapi.ProcUpdateLayeredWindow.Call(
		o.hwnd, 0,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&size)),
		hdcMem,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		winapi.ULW_ALPHA,
	)
	winapi.ProcSelectObject.Call(hdcMem, old)
	if r == 0 {
		return fmt.Errorf("overlay: UpdateLayeredWindow failed: %w", uerr)
	}

	o.w, o.h = w, h
	if !o.visible {
		winapi.ProcShowWindow.Call(o.hwnd, winapi.SW_SHOWNOACTIVATE)
		o.visible = true
	}
	// Keep it above other topmost windows without activating it.
	winapi.ProcSetWindowPos.Call(o.hwnd, winapi.HWND_TOPMOST, 0, 0, 0, 0,
		winapi.SWP_NOMOVE|winapi.SWP_NOSIZE|winapi.SWP_NOACTIVATE)
	if !o.excluded {
		// Some systems only accept the affinity after the window has been shown.
		o.tryExcludeFromCapture()
	}
	return nil
}

// Hide removes the overlay from the screen.
func (o *Overlay) Hide() {
	if o.hwnd == 0 || !o.visible {
		return
	}
	winapi.ProcShowWindow.Call(o.hwnd, winapi.SW_HIDE)
	o.visible = false
}

// Destroy destroys the overlay window.
func (o *Overlay) Destroy() {
	if o.hwnd == 0 {
		return
	}
	winapi.ProcDestroyWindow.Call(o.hwnd)
	o.hwnd = 0
	o.visible = false
}
