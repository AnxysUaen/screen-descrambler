// Package capture grabs the visible desktop (all monitors, physical pixels)
// into a top-down BGRA buffer.
//
//go:build windows

package capture

import (
	"fmt"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

// Screenshot is a BGRA image of the virtual desktop.
//
// Pixels is row-major, top-down, 4 bytes per pixel in B,G,R,A order (the
// alpha byte is not meaningful for screen captures).
type Screenshot struct {
	Pixels  []byte
	W, H    int
	OriginX int // virtual-screen X of Pixels[0] (usually <= 0)
	OriginY int
}

// Capturer reuses a screen DC, a compatible memory DC, a top-down DIB section
// and its pixel buffer between captures.
//
// BitBlt writes straight into the DIB's memory, so there is no per-capture
// allocation and no GetDIBits copy. This makes captures noticeably cheaper
// than creating a compatible bitmap and converting it on every scan.
//
// A Capturer is not safe for concurrent use. The returned Screenshot's Pixels
// slice is valid until the next call to Capture or Close.
type Capturer struct {
	hdcScreen uintptr
	hdcMem    uintptr
	hbm       uintptr
	oldBmp    uintptr
	w, h      int
	pixels    []byte
}

// New returns a reusable screen capturer.
func New() *Capturer {
	return &Capturer{}
}

// Close releases the GDI resources. The Capturer may be reused after Close by
// calling Capture again.
func (c *Capturer) Close() {
	if c.hdcMem != 0 {
		if c.hbm != 0 {
			winapi.ProcSelectObject.Call(c.hdcMem, c.oldBmp)
			winapi.ProcDeleteObject.Call(c.hbm)
			c.hbm = 0
		}
		winapi.ProcDeleteDC.Call(c.hdcMem)
		c.hdcMem = 0
	}
	if c.hdcScreen != 0 {
		winapi.ProcReleaseDC.Call(0, c.hdcScreen)
		c.hdcScreen = 0
	}
	c.oldBmp = 0
	c.w, c.h = 0, 0
	c.pixels = nil
}

func (c *Capturer) ensure(w, h int) error {
	if c.hdcMem != 0 && c.w == w && c.h == h && c.hbm != 0 {
		return nil
	}
	c.Close()

	hdcScreen, _, _ := winapi.ProcGetDC.Call(0)
	if hdcScreen == 0 {
		return fmt.Errorf("GetDC failed")
	}
	c.hdcScreen = hdcScreen

	hdcMem, _, err := winapi.ProcCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		c.Close()
		return fmt.Errorf("CreateCompatibleDC failed: %w", err)
	}
	c.hdcMem = hdcMem

	bi := winapi.BITMAPINFO{}
	bi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bi.BmiHeader))
	bi.BmiHeader.BiWidth = int32(w)
	bi.BmiHeader.BiHeight = -int32(h) // top-down DIB
	bi.BmiHeader.BiPlanes = 1
	bi.BmiHeader.BiBitCount = 32
	bi.BmiHeader.BiCompression = winapi.BI_RGB

	var bits unsafe.Pointer
	hbm, _, err := winapi.ProcCreateDIBSection.Call(hdcMem,
		uintptr(unsafe.Pointer(&bi)), winapi.DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		c.Close()
		return fmt.Errorf("CreateDIBSection failed: %w", err)
	}
	c.hbm = hbm
	c.pixels = unsafe.Slice((*byte)(bits), w*h*4)

	old, _, _ := winapi.ProcSelectObject.Call(hdcMem, hbm)
	c.oldBmp = old
	c.w, c.h = w, h
	return nil
}

// Capture takes a full-desktop screenshot.
func (c *Capturer) Capture() (*Screenshot, error) {
	vx := winapi.GetSystemMetrics(winapi.SM_XVIRTUALSCREEN)
	vy := winapi.GetSystemMetrics(winapi.SM_YVIRTUALSCREEN)
	w := winapi.GetSystemMetrics(winapi.SM_CXVIRTUALSCREEN)
	h := winapi.GetSystemMetrics(winapi.SM_CYVIRTUALSCREEN)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid virtual screen size %dx%d", w, h)
	}
	if err := c.ensure(w, h); err != nil {
		return nil, err
	}

	// CAPTUREBLT is intentionally not set: the overlay excludes itself from
	// capture with WDA_EXCLUDEFROMCAPTURE, the target image lives in a normal
	// top-level window, and omitting CAPTUREBLT measurably reduces BitBlt cost.
	r, _, err := winapi.ProcBitBlt.Call(c.hdcMem, 0, 0, uintptr(w), uintptr(h),
		c.hdcScreen, uintptr(vx), uintptr(vy), uintptr(winapi.SRCCOPY))
	if r == 0 {
		return nil, fmt.Errorf("BitBlt failed: %w", err)
	}

	return &Screenshot{
		Pixels:  c.pixels,
		W:       w,
		H:       h,
		OriginX: vx,
		OriginY: vy,
	}, nil
}

// CaptureRegion copies a single rectangle of the virtual desktop into a
// reusable DIB. x and y are virtual-screen coordinates, the same ones BitBlt
// uses for a full capture. It lets the monitor poll a known overlay region
// cheaply without grabbing the whole desktop.
func (c *Capturer) CaptureRegion(x, y, w, h int) (*Screenshot, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid capture region %dx%d", w, h)
	}
	if err := c.ensure(w, h); err != nil {
		return nil, err
	}
	r, _, err := winapi.ProcBitBlt.Call(c.hdcMem, 0, 0, uintptr(w), uintptr(h),
		c.hdcScreen, uintptr(x), uintptr(y), uintptr(winapi.SRCCOPY))
	if r == 0 {
		return nil, fmt.Errorf("BitBlt region failed: %w", err)
	}
	return &Screenshot{
		Pixels:  c.pixels,
		W:       w,
		H:       h,
		OriginX: x,
		OriginY: y,
	}, nil
}

// RGB returns the colour of pixel (x,y) in the screenshot's own coordinates.
func (s *Screenshot) RGB(x, y int) (r, g, b byte) {
	i := (y*s.W + x) * 4
	return s.Pixels[i+2], s.Pixels[i+1], s.Pixels[i]
}

// Crop returns a copy of a sub-rectangle in the screenshot's coordinates.
func (s *Screenshot) Crop(x, y, w, h int) []byte {
	out := make([]byte, 0, w*h*4)
	for row := 0; row < h; row++ {
		start := ((y+row)*s.W + x) * 4
		out = append(out, s.Pixels[start:start+w*4]...)
	}
	return out
}
