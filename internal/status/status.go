// Package status implements a small always-on-top rounded status window at
// the top-right of the screen. It shows what the monitor is currently doing
// and can be dragged anywhere by the user.
//
//go:build windows

package status

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

const (
	className = "ScreenDescramblerStatus"
	statusW   = 380
	statusH   = 58
	radius    = 16
	margin    = 20

	// COLORREF is 0x00BBGGRR. Dark slate background, white text.
	bgColorRef   = 0x00241E1C
	textColorRef = 0x00F2F4F8

	statusAppMsg = winapi.WM_APP + 1
)

var (
	classPtr   *uint16
	classReg   bool
	wndProcPtr uintptr
	active     *Status
)

func init() {
	classPtr = winapi.UTF16Ptr(className)
	wndProcPtr = syscall.NewCallback(windowProc)
}

// Status owns the status window.
type Status struct {
	hwnd uintptr
	w, h int
	font uintptr

	mu   sync.Mutex
	text string
}

func windowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case winapi.WM_NCHITTEST:
		// Treat the whole rounded rectangle as a title bar so the user can
		// drag the window anywhere.
		return winapi.HTCAPTION
	case winapi.WM_NCLBUTTONDBLCLK:
		return 0
	case statusAppMsg:
		winapi.ProcInvalidateRect.Call(hwnd, 0, 1)
		return 0
	case winapi.WM_PAINT:
		st := active
		if st == nil {
			break
		}
		var ps winapi.PAINTSTRUCT
		winapi.ProcBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		st.paint(ps.Hdc)
		winapi.ProcEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	r, _, _ := winapi.ProcDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func (s *Status) paint(hdc uintptr) {
	s.mu.Lock()
	text := s.text
	s.mu.Unlock()
	old, _, _ := winapi.ProcSelectObject.Call(hdc, s.font)
	winapi.ProcSetBkMode.Call(hdc, winapi.TRANSPARENT)
	winapi.ProcSetTextColor.Call(hdc, textColorRef)
	r := winapi.RECT{Left: 0, Top: 0, Right: int32(s.w), Bottom: int32(s.h)}
	winapi.ProcDrawTextW.Call(hdc,
		uintptr(unsafe.Pointer(winapi.UTF16Ptrs(text))),
		^uintptr(0),
		uintptr(unsafe.Pointer(&r)),
		winapi.DT_CENTER|winapi.DT_VCENTER|winapi.DT_SINGLELINE|winapi.DT_END_ELLIPSIS)
	winapi.ProcSelectObject.Call(hdc, old)
}

// New creates and shows the status window. It must be called on the UI thread.
func New() (*Status, error) {
	hInst := winapi.GetModuleHandle()
	if !classReg {
		brush, _, _ := winapi.ProcCreateSolidBrush.Call(bgColorRef)
		wc := winapi.WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(winapi.WNDCLASSEXW{})),
			LpfnWndProc:   wndProcPtr,
			HInstance:     hInst,
			HbrBackground: brush,
			LpszClassName: classPtr,
		}
		atom, _, err := winapi.ProcRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			return nil, fmt.Errorf("RegisterClassExW status: %w", err)
		}
		classReg = true
	}

	screenW := winapi.GetSystemMetrics(winapi.SM_CXSCREEN)
	x := screenW - statusW - margin
	if x < 0 {
		x = 0
	}
	exStyle := winapi.WS_EX_TOPMOST | winapi.WS_EX_TOOLWINDOW
	hwnd, _, err := winapi.ProcCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(winapi.UTF16Ptr("屏幕解混淆状态"))),
		uintptr(winapi.WS_POPUP),
		uintptr(x), uintptr(margin), uintptr(statusW), uintptr(statusH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW status: %w", err)
	}

	font, _, _ := winapi.ProcCreateFontW.Call(
		uintptr(0xFFFFFFF0), 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(winapi.UTF16Ptr("Microsoft YaHei UI"))),
	)
	if font == 0 {
		winapi.ProcDestroyWindow.Call(hwnd)
		return nil, fmt.Errorf("CreateFontW status failed")
	}

	s := &Status{hwnd: hwnd, w: statusW, h: statusH, font: font, text: "屏幕解混淆 · 启动中…"}
	active = s
	if rgn, _, _ := winapi.ProcCreateRoundRectRgn.Call(0, 0, uintptr(statusW+1), uintptr(statusH+1), radius*2, radius*2); rgn != 0 {
		winapi.ProcSetWindowRgn.Call(hwnd, rgn, 1)
	}
	winapi.ProcSetWindowDisplayAffinity.Call(hwnd, winapi.WDA_EXCLUDEFROMCAPTURE)
	winapi.ProcShowWindow.Call(hwnd, winapi.SW_SHOWNOACTIVATE)
	winapi.ProcSetWindowPos.Call(hwnd, winapi.HWND_TOPMOST, 0, 0, 0, 0,
		winapi.SWP_NOMOVE|winapi.SWP_NOSIZE|winapi.SWP_NOACTIVATE)
	return s, nil
}

// SetText updates the displayed stage. It is safe to call from any goroutine.
func (s *Status) SetText(text string) {
	if s == nil || text == "" {
		return
	}
	s.mu.Lock()
	if s.text == text {
		s.mu.Unlock()
		return
	}
	s.text = text
	s.mu.Unlock()
	if s.hwnd != 0 {
		winapi.ProcPostMessageW.Call(s.hwnd, statusAppMsg, 0, 0)
	}
}

// Destroy closes the status window.
func (s *Status) Destroy() {
	if s == nil || s.hwnd == 0 {
		return
	}
	if active == s {
		active = nil
	}
	winapi.ProcDestroyWindow.Call(s.hwnd)
	s.hwnd = 0
	if s.font != 0 {
		winapi.ProcDeleteObject.Call(s.font)
		s.font = 0
	}
}
