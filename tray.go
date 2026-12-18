//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"screen-descrambler/internal/winapi"
)

//go:embed assets/icon.ico
var iconData []byte

const (
	wmTrayIcon = winapi.WM_APP + 1
	trayIconID = 1

	menuStart = 1
	menuStop  = 2
	menuExit  = 3
)

var (
	trayClassPtr   *uint16
	trayWndProcPtr uintptr
)

func init() {
	trayClassPtr = winapi.UTF16Ptr("ScreenDescramblerTrayWindow")
	trayWndProcPtr = syscall.NewCallback(trayWndProc)
}

// initWindow creates the hidden top-level window that receives tray and timer
// messages. Must run on the UI thread.
func (a *App) initWindow() error {
	a.hInst = winapi.GetModuleHandle()
	wc := winapi.WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(winapi.WNDCLASSEXW{})),
		LpfnWndProc:   trayWndProcPtr,
		HInstance:     a.hInst,
		LpszClassName: trayClassPtr,
	}
	atom, _, err := winapi.ProcRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %w", err)
	}

	hwnd, _, err := winapi.ProcCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(trayClassPtr)),
		uintptr(unsafe.Pointer(winapi.UTF16Ptr("ScreenDescrambler"))),
		uintptr(winapi.WS_POPUP),
		0, 0, 0, 0,
		0, 0, a.hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	a.hwnd = hwnd
	return nil
}

// initTray loads the embedded icon and registers it in the notification area.
func (a *App) initTray() error {
	a.hIcon = a.loadIcon()
	if a.hIcon == 0 {
		return fmt.Errorf("could not load tray icon")
	}
	a.tooltip = appTitle

	nid := winapi.NOTIFYICONDATAW{}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = a.hwnd
	nid.UID = trayIconID
	nid.UFlags = winapi.NIF_MESSAGE | winapi.NIF_ICON | winapi.NIF_TIP
	nid.UCallbackMessage = wmTrayIcon
	nid.HIcon = a.hIcon
	winapi.CopyUTF16(nid.SzTip[:], a.tooltip)

	r, _, err := winapi.ProcShellNotifyIconW.Call(winapi.NIM_ADD, uintptr(unsafe.Pointer(&nid)))
	if r == 0 {
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD): %w", err)
	}
	a.trayAdded = true
	log.Printf("tray icon added (hwnd=%d)", a.hwnd)
	return nil
}

func (a *App) loadIcon() uintptr {
	// LoadImageW wants a file name; materialise the embedded .ico in %TEMP%.
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("screen-descrambler-%d.ico", os.Getpid()))
	if err := os.WriteFile(tmp, iconData, 0o600); err == nil {
		defer os.Remove(tmp)
		cx := winapi.GetSystemMetrics(winapi.SM_CXSMICON)
		cy := winapi.GetSystemMetrics(winapi.SM_CYSMICON)
		if cx <= 0 {
			cx = 32
		}
		if cy <= 0 {
			cy = 32
		}
		p := winapi.UTF16Ptr(tmp)
		h, _, _ := winapi.ProcLoadImageW.Call(0, uintptr(unsafe.Pointer(p)),
			winapi.IMAGE_ICON, uintptr(cx), uintptr(cy), winapi.LR_LOADFROMFILE)
		if h != 0 {
			return h
		}
		p32 := winapi.UTF16Ptr(tmp)
		h, _, _ = winapi.ProcLoadImageW.Call(0, uintptr(unsafe.Pointer(p32)),
			winapi.IMAGE_ICON, 32, 32, winapi.LR_LOADFROMFILE)
		if h != 0 {
			return h
		}
	}
	// Fallback to the stock application icon so the tray entry always exists.
	h, _, _ := winapi.ProcLoadIconW.Call(0, winapi.IDI_APPLICATION)
	return h
}

func (a *App) setTooltip(text string) {
	if a.tooltip == text {
		return
	}
	a.tooltip = text
	if !a.trayAdded || a.hwnd == 0 {
		return
	}
	nid := winapi.NOTIFYICONDATAW{}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = a.hwnd
	nid.UID = trayIconID
	nid.UFlags = winapi.NIF_TIP
	winapi.CopyUTF16(nid.SzTip[:], text)
	winapi.ProcShellNotifyIconW.Call(winapi.NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) removeTray() {
	if !a.trayAdded || a.hwnd == 0 {
		return
	}
	nid := winapi.NOTIFYICONDATAW{}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = a.hwnd
	nid.UID = trayIconID
	winapi.ProcShellNotifyIconW.Call(winapi.NIM_DELETE, uintptr(unsafe.Pointer(&nid)))
	a.trayAdded = false
}

func (a *App) showMenu() {
	hMenu, _, _ := winapi.ProcCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer winapi.ProcDestroyMenu.Call(hMenu)

	appendItem := func(flags uintptr, id uintptr, text string) {
		p := winapi.UTF16Ptr(text)
		winapi.ProcAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	startFlags := uintptr(winapi.MF_STRING)
	if a.monitoring.Load() {
		startFlags |= winapi.MF_GRAYED
	}
	stopFlags := uintptr(winapi.MF_STRING)
	if !a.monitoring.Load() {
		stopFlags |= winapi.MF_GRAYED
	}
	appendItem(startFlags, menuStart, "启动监测")
	appendItem(stopFlags, menuStop, "停止监测")
	appendItem(winapi.MF_SEPARATOR, 0, "")
	appendItem(winapi.MF_STRING, menuExit, "退出")

	var pt winapi.POINT
	winapi.ProcGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Required so that the popup menu closes when clicking elsewhere.
	winapi.ProcSetForegroundWindow.Call(a.hwnd)
	id, _, _ := winapi.ProcTrackPopupMenu.Call(
		hMenu,
		winapi.TPM_RETURNCMD|winapi.TPM_RIGHTBUTTON,
		uintptr(pt.X), uintptr(pt.Y),
		0, a.hwnd, 0,
	)
	winapi.ProcPostMessageW.Call(a.hwnd, winapi.WM_NULL, 0, 0)

	switch id {
	case menuStart:
		a.startMonitoring()
	case menuStop:
		a.stopMonitoring()
	case menuExit:
		a.shutdown()
	}
}

// shutdown is called on the UI thread.
func (a *App) shutdown() {
	// Invalidate pending overlay updates and stop the monitor first.
	a.stopMonitoring()
	a.removeTray()
	winapi.ProcPostQuitMessage.Call(0)
}

func (a *App) updateTray() {
	// Kept for symmetry; tooltip updates go through setTooltip.
}

func trayWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmTrayIcon:
		if currentApp == nil {
			return 0
		}
		switch lparam {
		case winapi.WM_RBUTTONUP, winapi.WM_CONTEXTMENU:
			currentApp.showMenu()
		}
		return 0
	case winapi.WM_TIMER:
		if currentApp != nil && wparam == timerID {
			currentApp.applyPending()
		}
		return 0
	case winapi.WM_CLOSE:
		if currentApp != nil {
			currentApp.shutdown()
		}
		return 0
	case winapi.WM_DESTROY:
		winapi.ProcPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := winapi.ProcDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}
