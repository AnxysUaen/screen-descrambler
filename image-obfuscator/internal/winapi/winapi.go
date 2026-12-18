// Package winapi holds the small subset of Win32 declarations needed by
// screen-descrambler. Only the standard library is used (no cgo).
//
//go:build windows

package winapi

import (
	"syscall"
	"unsafe"
)

var (
	User32   = syscall.NewLazyDLL("user32.dll")
	Gdi32    = syscall.NewLazyDLL("gdi32.dll")
	Shell32  = syscall.NewLazyDLL("shell32.dll")
	Kernel32 = syscall.NewLazyDLL("kernel32.dll")
	Advapi32 = syscall.NewLazyDLL("advapi32.dll")
	Ntdll    = syscall.NewLazyDLL("ntdll.dll")
	Dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
)

// user32
var (
	ProcSetProcessDPIAware            = User32.NewProc("SetProcessDPIAware")
	ProcSetProcessDpiAwarenessContext = User32.NewProc("SetProcessDpiAwarenessContext")
	ProcGetSystemMetrics              = User32.NewProc("GetSystemMetrics")
	ProcGetDC                         = User32.NewProc("GetDC")
	ProcReleaseDC                     = User32.NewProc("ReleaseDC")
	ProcRegisterClassExW              = User32.NewProc("RegisterClassExW")
	ProcUnregisterClassW              = User32.NewProc("UnregisterClassW")
	ProcCreateWindowExW               = User32.NewProc("CreateWindowExW")
	ProcDestroyWindow                 = User32.NewProc("DestroyWindow")
	ProcDefWindowProcW                = User32.NewProc("DefWindowProcW")
	ProcGetMessageW                   = User32.NewProc("GetMessageW")
	ProcPeekMessageW                  = User32.NewProc("PeekMessageW")
	ProcTranslateMessage              = User32.NewProc("TranslateMessage")
	ProcDispatchMessageW              = User32.NewProc("DispatchMessageW")
	ProcPostQuitMessage               = User32.NewProc("PostQuitMessage")
	ProcPostMessageW                  = User32.NewProc("PostMessageW")
	ProcSetTimer                      = User32.NewProc("SetTimer")
	ProcKillTimer                     = User32.NewProc("KillTimer")
	ProcSetForegroundWindow           = User32.NewProc("SetForegroundWindow")
	ProcGetCursorPos                  = User32.NewProc("GetCursorPos")
	ProcCreatePopupMenu               = User32.NewProc("CreatePopupMenu")
	ProcAppendMenuW                   = User32.NewProc("AppendMenuW")
	ProcDestroyMenu                   = User32.NewProc("DestroyMenu")
	ProcTrackPopupMenu                = User32.NewProc("TrackPopupMenu")
	ProcLoadImageW                    = User32.NewProc("LoadImageW")
	ProcLoadIconW                     = User32.NewProc("LoadIconW")
	ProcLoadCursorW                   = User32.NewProc("LoadCursorW")
	ProcDestroyIcon                   = User32.NewProc("DestroyIcon")
	ProcShowWindow                    = User32.NewProc("ShowWindow")
	ProcSetWindowPos                  = User32.NewProc("SetWindowPos")
	ProcSetWindowDisplayAffinity      = User32.NewProc("SetWindowDisplayAffinity")
	ProcUpdateLayeredWindow           = User32.NewProc("UpdateLayeredWindow")
	ProcIsWindowVisible               = User32.NewProc("IsWindowVisible")
	ProcMessageBoxW                   = User32.NewProc("MessageBoxW")
	ProcGetWindowLongPtrW             = User32.NewProc("GetWindowLongPtrW")
	ProcSetWindowLongPtrW             = User32.NewProc("SetWindowLongPtrW")
	ProcWindowFromPoint               = User32.NewProc("WindowFromPoint")
	ProcGetAncestor                   = User32.NewProc("GetAncestor")
	ProcGetWindowThreadProcessId      = User32.NewProc("GetWindowThreadProcessId")
	ProcGetWindowRect                 = User32.NewProc("GetWindowRect")
	ProcIsIconic                      = User32.NewProc("IsIconic")
	ProcEnumWindows                   = User32.NewProc("EnumWindows")
	ProcGetWindowTextLengthW          = User32.NewProc("GetWindowTextLengthW")
	ProcGetWindowTextW                = User32.NewProc("GetWindowTextW")
	ProcBeginPaint                    = User32.NewProc("BeginPaint")
	ProcEndPaint                      = User32.NewProc("EndPaint")
	ProcDrawTextW                     = User32.NewProc("DrawTextW")
	ProcInvalidateRect                = User32.NewProc("InvalidateRect")
	ProcSetWindowRgn                  = User32.NewProc("SetWindowRgn")
)

// gdi32
var (
	ProcCreateCompatibleDC     = Gdi32.NewProc("CreateCompatibleDC")
	ProcCreateCompatibleBitmap = Gdi32.NewProc("CreateCompatibleBitmap")
	ProcCreateDIBSection       = Gdi32.NewProc("CreateDIBSection")
	ProcSelectObject           = Gdi32.NewProc("SelectObject")
	ProcDeleteObject           = Gdi32.NewProc("DeleteObject")
	ProcDeleteDC               = Gdi32.NewProc("DeleteDC")
	ProcBitBlt                 = Gdi32.NewProc("BitBlt")
	ProcGetDIBits              = Gdi32.NewProc("GetDIBits")
	ProcCreateSolidBrush       = Gdi32.NewProc("CreateSolidBrush")
	ProcCreateFontW            = Gdi32.NewProc("CreateFontW")
	ProcCreateRoundRectRgn     = Gdi32.NewProc("CreateRoundRectRgn")
	ProcSetBkMode              = Gdi32.NewProc("SetBkMode")
	ProcSetTextColor           = Gdi32.NewProc("SetTextColor")
)

// shell32
var (
	ProcShellNotifyIconW     = Shell32.NewProc("Shell_NotifyIconW")
	ProcSHGetPathFromIDListW = Shell32.NewProc("SHGetPathFromIDListW")
	ProcShellExecuteW        = Shell32.NewProc("ShellExecuteW")
)

// kernel32
var (
	ProcGetModuleHandleW           = Kernel32.NewProc("GetModuleHandleW")
	ProcOpenProcess                = Kernel32.NewProc("OpenProcess")
	ProcCloseHandle                = Kernel32.NewProc("CloseHandle")
	ProcQueryFullProcessImageNameW = Kernel32.NewProc("QueryFullProcessImageNameW")
	ProcReadProcessMemory          = Kernel32.NewProc("ReadProcessMemory")
	ProcDuplicateHandle            = Kernel32.NewProc("DuplicateHandle")
	ProcGetCurrentProcess          = Kernel32.NewProc("GetCurrentProcess")
	ProcGetFinalPathNameByHandleW  = Kernel32.NewProc("GetFinalPathNameByHandleW")
)

// advapi32
var (
	ProcRegOpenKeyExW = Advapi32.NewProc("RegOpenKeyExW")
	ProcRegEnumValueW = Advapi32.NewProc("RegEnumValueW")
	ProcRegEnumKeyExW = Advapi32.NewProc("RegEnumKeyExW")
	ProcRegCloseKey   = Advapi32.NewProc("RegCloseKey")
)

// ntdll
var (
	ProcNtQueryInformationProcess = Ntdll.NewProc("NtQueryInformationProcess")
	ProcNtQuerySystemInformation  = Ntdll.NewProc("NtQuerySystemInformation")
)

// dwmapi
var (
	ProcDwmGetWindowAttribute = Dwmapi.NewProc("DwmGetWindowAttribute")
)

// Constants -----------------------------------------------------------------

const (
	// GetSystemMetrics
	SM_CXSCREEN        = 0
	SM_CYSCREEN        = 1
	SM_CXSMICON        = 49
	SM_CYSMICON        = 50
	SM_XVIRTUALSCREEN  = 76
	SM_YVIRTUALSCREEN  = 77
	SM_CXVIRTUALSCREEN = 78
	SM_CYVIRTUALSCREEN = 79
	SM_CXICON          = 11
	SM_CYICON          = 12
)

const (
	WS_POPUP          uint32 = 0x80000000
	WS_OVERLAPPED     uint32 = 0x00000000
	WS_EX_TOPMOST     uint32 = 0x00000008
	WS_EX_TRANSPARENT uint32 = 0x00000020
	WS_EX_TOOLWINDOW  uint32 = 0x00000080
	WS_EX_LAYERED     uint32 = 0x00080000
	WS_EX_NOACTIVATE  uint32 = 0x08000000
)

const (
	SW_HIDE           = 0
	SW_SHOWNOACTIVATE = 4
	SW_SHOW           = 5
)

const (
	SWP_NOSIZE       = 0x0001
	SWP_NOMOVE       = 0x0002
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	SWP_SHOWWINDOW   = 0x0040
	SWP_FRAMECHANGED = 0x0020
)

// HWND_TOPMOST is (HWND)-1.
var HWND_TOPMOST = ^uintptr(0)

const (
	WM_NULL            = 0x0000
	WM_DESTROY         = 0x0002
	WM_PAINT           = 0x000F
	WM_CLOSE           = 0x0010
	WM_NCHITTEST       = 0x0084
	WM_NCLBUTTONDBLCLK = 0x00A3
	WM_TIMER           = 0x0113
	WM_COMMAND         = 0x0111
	WM_LBUTTONDBLCLK   = 0x0203
	WM_RBUTTONUP       = 0x0205
	WM_CONTEXTMENU     = 0x007B
	WM_APP             = 0x8000
	HTTRANSPARENT      = -1
	HTCAPTION          = 2
	DT_CENTER          = 0x0001
	DT_VCENTER         = 0x0004
	DT_SINGLELINE      = 0x0020
	DT_END_ELLIPSIS    = 0x8000
	TRANSPARENT        = 1
)

const (
	// Notify icon
	NIM_ADD    = 0x00000000
	NIM_MODIFY = 0x00000001
	NIM_DELETE = 0x00000002

	NIF_MESSAGE = 0x00000001
	NIF_ICON    = 0x00000002
	NIF_TIP     = 0x00000004
	NIF_STATE   = 0x00000008
)

const (
	MF_STRING    = 0x00000000
	MF_CHECKED   = 0x00000008
	MF_GRAYED    = 0x00000001
	MF_SEPARATOR = 0x00000800

	TPM_RIGHTBUTTON = 0x0002
	TPM_RETURNCMD   = 0x0100
)

const (
	IMAGE_ICON      = 1
	LR_LOADFROMFILE = 0x00000010
	LR_DEFAULTSIZE  = 0x00000040
	IDI_APPLICATION = 32512
)

const (
	SRCCOPY        = 0x00CC0020
	CAPTUREBLT     = 0x40000000
	DIB_RGB_COLORS = 0
	BI_RGB         = 0
)

const (
	ULW_ALPHA              = 0x00000002
	AC_SRC_OVER            = 0x00
	AC_SRC_ALPHA           = 0x01
	WDA_EXCLUDEFROMCAPTURE = 0x00000011
	WDA_MONITOR            = 0x00000001
)

const (
	PER_MONITOR_AWARE_V2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	MB_OK                = 0
	MB_ICONERROR         = 0x10
	MB_YESNO             = 0x04
	MB_ICONQUESTION      = 0x20
	IDYES                = 6
)

const (
	PM_NOREMOVE = 0x0000
	PM_REMOVE   = 0x0001
)

const (
	GA_PARENT = 1
	GA_ROOT   = 2

	GWL_EXSTYLE = -20

	DWMWA_CLOAKED = 14
)

const (
	PROCESS_QUERY_INFORMATION         = 0x0400
	PROCESS_VM_READ                   = 0x0010
	PROCESS_DUP_HANDLE                = 0x0040
	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
	DUPLICATE_SAME_ACCESS             = 0x00000002
)

const (
	KEY_READ = 0x20019
	// HKEY_CURRENT_USER is sign-extended on 64-bit Windows.
	HKEYCurrentUser = ^uintptr(0x7FFFFFFE)

	ERROR_MORE_DATA     = 234
	ERROR_NO_MORE_ITEMS = 259

	STATUS_INFO_LENGTH_MISMATCH = 0xC0000004
	// SystemExtendedHandleInformation is the NtQuerySystemInformation class
	// that returns SYSTEM_HANDLE_INFORMATION_EX.
	SystemExtendedHandleInformation = 64
)

// Structures ----------------------------------------------------------------

type POINT struct {
	X, Y int32
}

type SIZE struct {
	CX, CY int32
}

type RECT struct {
	Left, Top, Right, Bottom int32
}

type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32 // union of uTimeout / uVersion
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	BmiHeader BITMAPINFOHEADER
	BmiColors [1]uint32
}

type BLENDFUNCTION struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

// Helpers -------------------------------------------------------------------

// UTF16Ptr converts a Go string to a NUL-terminated UTF-16 pointer.
func UTF16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		// UTF16PtrFromString only fails on embedded NUL; callers never pass one.
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}

// UTF16Ptrs returns a pointer for strings passed transiently to Win32. The
// returned pointer stays valid as long as the caller keeps the slice alive;
// to be safe we hand out a specially allocated copy here.
func UTF16Ptrs(s string) *uint16 {
	u := syscall.StringToUTF16(s)
	return &u[0]
}

// CopyUTF16 copies s into a fixed UTF-16 buffer, NUL terminating it.
func CopyUTF16(dst []uint16, s string) {
	for i := range dst {
		dst[i] = 0
	}
	u := syscall.StringToUTF16(s)
	n := len(u) - 1 // drop terminating NUL
	if n > len(dst)-1 {
		n = len(dst) - 1
	}
	copy(dst[:n], u[:n])
	dst[n] = 0
}

// LParamLo / LParamHi extract the two 16-bit halves of an lParam (for
// NOTIFYICON_VERSION_4 notifications if we ever enable them).
func LParamLo(l uintptr) uint32 { return uint32(l) & 0xffff }
func LParamHi(l uintptr) uint32 { return uint32(l>>16) & 0xffff }

// GetSystemMetrics is a small convenience wrapper.
func GetSystemMetrics(index int) int {
	r, _, _ := ProcGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}

// SetDPIAware makes the process per-monitor DPI aware so that all coordinates
// (screen capture, overlay placement) are physical pixels. It must be called
// before any window or device context is created.
func SetDPIAware() {
	// Windows 10 1703+: per-monitor v2.
	if r, _, _ := ProcSetProcessDpiAwarenessContext.Call(PER_MONITOR_AWARE_V2); r != 0 {
		return
	}
	// Older systems: system DPI aware.
	_, _, _ = ProcSetProcessDPIAware.Call()
}

// ErrorString converts a Win32 error code into a Go error.
func ErrorString(code uintptr) error {
	if code == 0 {
		return nil
	}
	return syscall.Errno(code)
}

// GetModuleHandle returns the executable module handle.
func GetModuleHandle() uintptr {
	h, _, _ := ProcGetModuleHandleW.Call(0)
	return h
}

// MessageBox shows a simple error dialog; used only for fatal start-up errors.
func MessageBox(text, title string) {
	_, _, _ = ProcMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(UTF16Ptrs(text))),
		uintptr(unsafe.Pointer(UTF16Ptrs(title))),
		MB_OK|MB_ICONERROR)
}

// MessageBoxYesNo shows a question dialog and reports whether Yes was chosen.
func MessageBoxYesNo(text, title string) bool {
	r, _, _ := ProcMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(UTF16Ptrs(text))),
		uintptr(unsafe.Pointer(UTF16Ptrs(title))),
		MB_YESNO|MB_ICONQUESTION)
	return int(r) == IDYES
}

// OpenURL opens a URL in the user's default browser.
func OpenURL(url string) error {
	op := UTF16Ptrs("open")
	file := UTF16Ptrs(url)
	r, _, err := ProcShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(op)),
		uintptr(unsafe.Pointer(file)),
		0, 0, 1)
	if r <= 32 {
		return err
	}
	return nil
}
