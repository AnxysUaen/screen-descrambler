// Command screen-descrambler monitors the screen and, when it finds an image
// obfuscated with the "小番茄图片混淆" Hilbert-curve permutation, overlays the
// de-obfuscated image at the same position.
//
// It has no main window: it lives in the Windows notification area (tray). A
// right-click menu can start/stop monitoring or quit.
//
//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/config"
	"screen-descrambler/internal/decrypt"
	"screen-descrambler/internal/detect"
	"screen-descrambler/internal/overlay"
	"screen-descrambler/internal/winapi"
)

const (
	appTitle   = "屏幕解混淆"
	appVersion = "1.1.0"

	timerID = 1
)

type overlayUpdate struct {
	gen     uint64
	visible bool
	x, y    int
	w, h    int
	pixels  []byte
	score   float64
}

// App is the process-wide application state. All UI-thread-only fields are
// touched from the message loop; only the monitoring goroutine reads cfg.
type App struct {
	cfg     config.Config
	cfgPath string
	logFile *os.File

	hInst uintptr
	hwnd  uintptr
	hIcon uintptr

	overlay *overlay.Overlay
	updates chan overlayUpdate

	gen        atomic.Uint64
	monitoring atomic.Bool
	cancel     context.CancelFunc

	trayAdded bool
	tooltip   string
}

var currentApp *App

func main() {
	// A Windows message loop must stay on one OS thread.
	runtime.LockOSThread()

	winapi.SetDPIAware()

	cfg, cfgPath, err := config.Load()
	if err != nil {
		winapi.MessageBox("加载配置失败:\n\n"+err.Error()+"\n\n请检查 "+cfgPath, appTitle+" - 启动失败")
		return
	}

	app := &App{
		cfg:     cfg,
		cfgPath: cfgPath,
		updates: make(chan overlayUpdate, 8),
	}
	currentApp = app
	app.initLogging()

	log.Printf("%s %s starting; config=%s", appTitle, appVersion, cfgPath)
	log.Printf("monitor interval=%dms rounds=%d auto_start=%v threshold=%.2f gap=%d",
		cfg.MonitorIntervalMs, cfg.DecryptRounds, cfg.AutoStart, cfg.DetectThreshold, cfg.SeamRankGap)

	if err := app.initWindow(); err != nil {
		app.fatal("创建消息窗口失败", err)
		return
	}
	ov, err := overlay.New()
	if err != nil {
		app.fatal("创建叠加层失败", err)
		return
	}
	app.overlay = ov
	log.Printf("overlay capture-excluded=%v", ov.CaptureExcluded())

	if err := app.initTray(); err != nil {
		// A common cause in sandboxed/restricted build folders is that Windows
		// starts the executable at Low integrity because the folder (or file)
		// carries a Low mandatory label. Shell_NotifyIcon then fails with
		// ERROR_ACCESS_DENIED and the profile directory is not writable either.
		hint := "\n\n提示：请确认程序不是运行在低完整性（受限/沙盒工作区）目录。若目录被标记为 Low 完整性，Windows 会拒绝注册托盘图标，也会阻止写入用户目录。可将程序复制到普通目录，或执行：\n    icacls <目录或exe路径> /setintegritylevel (OI)(CI)M"
		app.fatal("创建托盘图标失败", fmt.Errorf("%w%s", err, hint))
		return
	}
	winapi.ProcSetTimer.Call(app.hwnd, timerID, 30, 0)

	if cfg.AutoStart {
		app.startMonitoring()
	} else {
		app.setTooltip(appTitle + " - 已停止")
	}

	app.messageLoop()

	app.stopMonitoring()
	app.removeTray()
	if app.overlay != nil {
		app.overlay.Destroy()
	}
	if app.hwnd != 0 {
		winapi.ProcDestroyWindow.Call(app.hwnd)
	}
	if app.hIcon != 0 {
		winapi.ProcDestroyIcon.Call(app.hIcon)
	}
	log.Printf("bye")
	if app.logFile != nil {
		_ = app.logFile.Close()
	}
}

func (a *App) initLogging() {
	dir, err := config.Dir()
	if err != nil {
		log.SetOutput(io.Discard)
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "screen-descrambler.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.SetOutput(io.Discard)
		return
	}
	a.logFile = f
	log.SetOutput(f)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
}

func (a *App) fatal(what string, err error) {
	log.Printf("fatal: %s: %v", what, err)
	winapi.MessageBox(what+":\n\n"+err.Error(), appTitle+" - 启动失败")
}

func (a *App) messageLoop() {
	var msg winapi.MSG
	for {
		r, _, _ := winapi.ProcGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		winapi.ProcTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		winapi.ProcDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// startMonitoring is called on the UI thread.
func (a *App) startMonitoring() {
	if a.monitoring.Load() {
		return
	}
	// Bump the generation so late messages from a previous run are ignored.
	gen := a.gen.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.monitoring.Store(true)
	a.setTooltip(appTitle + " - 监测中")
	log.Printf("monitoring started (gen=%d)", gen)
	go a.monitorLoop(ctx, gen)
}

// stopMonitoring is called on the UI thread.
func (a *App) stopMonitoring() {
	if !a.monitoring.Load() && a.cancel == nil {
		return
	}
	a.gen.Add(1) // invalidate in-flight updates
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.monitoring.Store(false)
	if a.overlay != nil {
		a.overlay.Hide()
	}
	a.setTooltip(appTitle + " - 已停止")
	log.Printf("monitoring stopped")
}

func (a *App) monitorLoop(ctx context.Context, gen uint64) {
	interval := time.Duration(a.cfg.MonitorIntervalMs) * time.Millisecond
	timer := time.NewTimer(0)
	defer timer.Stop()

	cap := capture.New()
	defer cap.Close()

	var shown bool
	var lastRect detect.Rect
	var lastSig uint64
	var lastFrameHash uint64
	haveFrameHash := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		shot, err := cap.Capture()
		if err != nil {
			log.Printf("capture: %v", err)
			timer.Reset(interval)
			continue
		}

		// Capturing is relatively cheap; whole-screen detection is not. If the
		// frame is pixel-identical to the previous scan there is nothing new to
		// detect, so skip the expensive analysis. The overlay itself is excluded
		// from capture (WDA_EXCLUDEFROMCAPTURE), so a shown overlay does not hide
		// the underlying frame from this comparison.
		frameHash := hashBytes(shot.Pixels)
		if haveFrameHash && frameHash == lastFrameHash {
			timer.Reset(interval)
			continue
		}
		lastFrameHash = frameHash
		haveFrameHash = true

		a.scanShot(shot, gen, &shown, &lastRect, &lastSig)
		timer.Reset(interval)
	}
}

// scanShot looks for an obfuscated image in one frame and updates the overlay
// state. It runs on the monitoring goroutine.
func (a *App) scanShot(shot *capture.Screenshot, gen uint64, shown *bool, lastRect *detect.Rect, lastSig *uint64) {
	dets := detect.Find(shot, a.cfg)
	if len(dets) == 0 {
		if *shown {
			a.sendUpdate(overlayUpdate{gen: gen, visible: false})
			*shown = false
			log.Printf("overlay hidden: image no longer detected")
		}
		return
	}

	d := dets[0]
	src := shot.Crop(d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H)
	// Hash the on-screen image rather than the decrypted result: if the image
	// itself is unchanged we can skip unscrambling even when other parts of the
	// screen change and trigger a new detection pass.
	srcSig := hashBytes(src)
	if *shown && d.Rect == *lastRect && srcSig == *lastSig {
		return
	}

	dec, chosenScale, tv := decrypt.Approx(src, d.Rect.W, d.Rect.H,
		a.cfg.DecryptRounds, a.cfg.ScaleCandidates)

	a.sendUpdate(overlayUpdate{
		gen:     gen,
		visible: true,
		x:       shot.OriginX + d.Rect.X,
		y:       shot.OriginY + d.Rect.Y,
		w:       d.Rect.W,
		h:       d.Rect.H,
		pixels:  dec,
		score:   d.Score,
	})
	*shown = true
	*lastRect = d.Rect
	*lastSig = srcSig
	log.Printf("detected rect=(%d,%d %dx%d) score=%.2f path=%.2f seam=%.2f scale=%.2f tv=%.2f",
		d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H, d.Score, d.PathMean, d.SeamMean, chosenScale, tv)
}

// sendUpdate hands an overlay update to the UI thread. If the message loop is
// busy, stale updates are dropped rather than blocking the monitor.
func (a *App) sendUpdate(u overlayUpdate) {
	select {
	case a.updates <- u:
		return
	default:
	}
	select {
	case <-a.updates:
	default:
	}
	select {
	case a.updates <- u:
	default:
	}
}

// applyPending runs on the UI thread: it drains queued overlay updates and
// applies them to the layered window.
func (a *App) applyPending() {
	for {
		select {
		case u := <-a.updates:
			if u.gen != a.gen.Load() {
				continue
			}
			if a.overlay == nil {
				continue
			}
			if !u.visible {
				a.overlay.Hide()
				continue
			}
			if err := a.overlay.Show(u.x, u.y, u.w, u.h, u.pixels); err != nil {
				log.Printf("overlay: %v", err)
			}
		default:
			return
		}
	}
}

// hashBytes is a fast 64-bit FNV-style mixer that consumes eight bytes per
// iteration. It is used both for the frame-change shortcut and for the
// decrypted-image signature that prevents redundant overlay updates.
func hashBytes(b []byte) uint64 {
	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
	)
	h := offset64
	for len(b) >= 8 {
		h ^= binary.LittleEndian.Uint64(b)
		h *= prime64
		b = b[8:]
	}
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return h
}
