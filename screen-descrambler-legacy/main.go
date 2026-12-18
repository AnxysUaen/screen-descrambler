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
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/config"
	"screen-descrambler/internal/decrypt"
	"screen-descrambler/internal/detect"
	"screen-descrambler/internal/overlay"
	"screen-descrambler/internal/source"
	"screen-descrambler/internal/status"
	"screen-descrambler/internal/winapi"
)

const (
	appTitle   = "屏幕解混淆"
	appVersion = "1.3.0"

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

// sourceOverlay is the result of verifying and decrypting an image file
// recovered for a candidate rectangle.
type sourceOverlay struct {
	ok   bool
	rect detect.Rect // fitted rectangle in screenshot coordinates
	// detectRect and detectSig identify the on-screen detection that produced
	// this source. They can belong to a lower-ranked candidate (probeSource
	// tries several), so the ROI poll must watch this rectangle rather than
	// assuming dets[0] was used.
	detectRect  detect.Rect
	detectSig   uint64
	pixels      []byte
	path        string
	via         string
	score       float64 // candidate score from the screen
	screenPath  float64
	screenSeam  float64
	sourceScore float64
	sourcePath  float64
	sourceSeam  float64
	srcW        int
	srcH        int
}

type sourceProbeKey struct {
	rect detect.Rect
	sig  uint64
}

type sourceProbeEntry struct {
	res sourceOverlay
	at  time.Time
}

// sourceProbeCache remembers recent source-file probes so an animated screen
// elsewhere does not trigger repeated window/registry/image work for the same
// unchanged candidate crop.
type sourceProbeCache struct {
	entries map[sourceProbeKey]sourceProbeEntry
	order   []sourceProbeKey
}

const (
	sourceProbeTTL        = 3 * time.Second
	sourceProbeSuccessTTL = 30 * time.Second
	maxSourceProbeEntries = 8
)

func newSourceProbeCache() *sourceProbeCache {
	return &sourceProbeCache{entries: make(map[sourceProbeKey]sourceProbeEntry)}
}

func (c *sourceProbeCache) get(k sourceProbeKey) (sourceOverlay, bool) {
	e, ok := c.entries[k]
	if !ok {
		return sourceOverlay{}, false
	}
	ttl := sourceProbeTTL
	if e.res.ok {
		ttl = sourceProbeSuccessTTL
	}
	if time.Since(e.at) > ttl {
		return sourceOverlay{}, false
	}
	return e.res, true
}

func (c *sourceProbeCache) put(k sourceProbeKey, res sourceOverlay) {
	if _, ok := c.entries[k]; !ok {
		c.order = append(c.order, k)
	}
	c.entries[k] = sourceProbeEntry{res: res, at: time.Now()}
	for len(c.order) > maxSourceProbeEntries {
		old := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, old)
	}
}

type sourceVerifyKey struct {
	path string
	mod  int64
	size int64
}

type sourceVerifyEntry struct {
	w, h        int
	sig         source.BlockSignature
	haveSig     bool
	haveMetrics bool
	obf         bool
	score       float64
	pathMean    float64
	seamMean    float64
}

// sourceVerifyCache remembers the coarse colour signature and obfuscation
// metrics of candidate files keyed by path, modification time and size. It
// spares repeated expensive image decodes when the same viewer cache entries
// are probed again for a different screen image.
type sourceVerifyCache struct {
	mu      sync.Mutex
	entries map[sourceVerifyKey]sourceVerifyEntry
	order   []sourceVerifyKey
}

const maxSourceVerifyEntries = 256

func newSourceVerifyCache() *sourceVerifyCache {
	return &sourceVerifyCache{entries: make(map[sourceVerifyKey]sourceVerifyEntry)}
}

func (c *sourceVerifyCache) get(k sourceVerifyKey, valid bool) (sourceVerifyEntry, bool) {
	if !valid {
		return sourceVerifyEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	return e, ok
}

func (c *sourceVerifyCache) put(k sourceVerifyKey, e sourceVerifyEntry, valid bool) {
	if !valid {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[k]; !ok {
		c.order = append(c.order, k)
	}
	c.entries[k] = e
	for len(c.order) > maxSourceVerifyEntries {
		old := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, old)
	}
}

// App is the process-wide application state. All UI-thread-only fields are
// touched from the message loop; only the monitoring goroutine reads cfg.
type App struct {
	cfg         config.Config
	cfgPath     string
	logFile     *os.File
	verifyCache *sourceVerifyCache
	esPath      string
	statusWin   *status.Status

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
		cfg:         cfg,
		cfgPath:     cfgPath,
		verifyCache: newSourceVerifyCache(),
		updates:     make(chan overlayUpdate, 8),
	}
	currentApp = app
	app.initLogging()

	log.Printf("%s %s starting; config=%s", appTitle, appVersion, cfgPath)
	log.Printf("monitor interval=%dms poll=%dms rounds=%d auto_start=%v threshold=%.2f gap=%d",
		cfg.MonitorIntervalMs, cfg.ShownPollIntervalMs, cfg.DecryptRounds, cfg.AutoStart, cfg.DetectThreshold, cfg.SeamRankGap)

	app.esPath = source.FindEverythingCLI()
	if app.esPath != "" {
		log.Printf("everything es=%s", app.esPath)
	} else {
		log.Printf("everything es not found")
		msg := "未找到 Everything 命令行工具 es.exe。\n\n按窗口标题文件名全局搜索源文件需要安装 Everything 并下载其命令行接口（es.exe）。\n\n下载页面：\n" +
			source.EverythingDownloadURL + "\n\n是否打开下载页面？"
		if winapi.MessageBoxYesNo(msg, appTitle+" - 缺少 Everything") {
			if err := winapi.OpenURL(source.EverythingDownloadURL); err != nil {
				log.Printf("open download page: %v", err)
			}
		}
	}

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
	if st, err := status.New(); err != nil {
		log.Printf("status window: %v", err)
	} else {
		app.statusWin = st
	}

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
		app.setStatus("已停止监控")
	}

	app.messageLoop()

	app.stopMonitoring()
	app.removeTray()
	if app.statusWin != nil {
		app.statusWin.Destroy()
	}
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
	a.setStatus("监控中 · 准备扫描")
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
	a.setStatus("已停止监控")
	log.Printf("monitoring stopped")
}

func (a *App) setStatus(text string) {
	if a.statusWin != nil {
		a.statusWin.SetText(text)
	}
}

func (a *App) setBusyStatus(text string) {
	if a.statusWin != nil {
		a.statusWin.SetBusy(text)
	}
}

func (a *App) monitorLoop(ctx context.Context, gen uint64) {
	interval := time.Duration(a.cfg.MonitorIntervalMs) * time.Millisecond
	pollInterval := time.Duration(a.cfg.ShownPollIntervalMs) * time.Millisecond
	timer := time.NewTimer(0)
	defer timer.Stop()

	cap := capture.New()
	defer cap.Close()
	roiCap := capture.New()
	defer roiCap.Close()

	var shown bool
	var lastRect detect.Rect
	var lastSig uint64
	var lastOriginX, lastOriginY int
	var polls int
	var lastFrameHash uint64
	haveFrameHash := false
	probeCache := newSourceProbeCache()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		// While an overlay is visible, first poll only the detected rectangle.
		// If its pixels are unchanged the overlay is still valid, so there is
		// no reason to capture or analyze the whole desktop. This makes both
		// steady-state monitoring and noticing that the image was closed much
		// cheaper. A periodic full scan still runs in case a second image
		// appears elsewhere.
		if shown && polls < maxROIPolls {
			region, err := roiCap.CaptureRegion(lastOriginX+lastRect.X, lastOriginY+lastRect.Y,
				lastRect.W, lastRect.H)
			if err == nil && hashBytes(region.Pixels) == lastSig {
				polls++
				timer.Reset(pollInterval)
				continue
			}
		}

		if shown {
			a.setBusyStatus("图片区域已变化 · 正在重新截屏…")
		} else {
			a.setBusyStatus("正在截屏…")
		}
		shot, err := cap.Capture()
		if err != nil {
			log.Printf("capture: %v", err)
			a.setStatus("截屏失败 · 稍后重试")
			timer.Reset(interval)
			continue
		}
		lastOriginX, lastOriginY = shot.OriginX, shot.OriginY

		// Capturing is relatively cheap; whole-screen detection is not. If the
		// frame is pixel-identical to the previous scan there is nothing new to
		// detect, so skip the expensive analysis. The overlay itself is excluded
		// from capture (WDA_EXCLUDEFROMCAPTURE), so a shown overlay does not hide
		// the underlying frame from this comparison.
		frameHash := hashBytes(shot.Pixels)
		if haveFrameHash && frameHash == lastFrameHash {
			polls = 0
			a.setStatus("监控中 · 等待画面变化")
			timer.Reset(interval)
			continue
		}
		lastFrameHash = frameHash
		haveFrameHash = true

		a.scanShot(shot, gen, &shown, &lastRect, &lastSig, probeCache)
		polls = 0
		if shown {
			timer.Reset(pollInterval)
		} else {
			timer.Reset(interval)
		}
	}
}

// maxROIPolls bounds how many consecutive cheap region polls run before a
// full-screen scan is forced, so an overlay that stays put does not hide a
// newly opened image elsewhere forever.
const maxROIPolls = 20

// scanShot looks for an obfuscated image in one frame and updates the overlay
// state. It runs on the monitoring goroutine.
func (a *App) scanShot(shot *capture.Screenshot, gen uint64, shown *bool, lastRect *detect.Rect, lastSig *uint64, cache *sourceProbeCache) {
	a.setBusyStatus("正在识别画面…")
	dets := detect.Find(shot, a.cfg)
	strict := len(dets) > 0
	if !strict && a.cfg.SourceFileLookup {
		a.setBusyStatus("正在识别疑似目标…")
		dets = detect.FindRelaxed(shot, a.cfg)
	}
	if len(dets) == 0 {
		if *shown {
			a.sendUpdate(overlayUpdate{gen: gen, visible: false})
			*shown = false
			log.Printf("overlay hidden: image no longer detected")
		}
		a.setStatus("未检测到目标图片 · 等待变化")
		return
	}

	// The overlay may have been produced from a lower-ranked detection, so look
	// for the recorded rectangle among all current detections instead of only
	// comparing against dets[0].
	if *shown {
		for _, cand := range dets {
			if cand.Rect != *lastRect {
				continue
			}
			crop := shot.Crop(cand.Rect.X, cand.Rect.Y, cand.Rect.W, cand.Rect.H)
			if hashBytes(crop) == *lastSig {
				a.setStatus("已显示叠加层 · 监控中")
				return
			}
			break
		}
	}

	d := dets[0]
	src := shot.Crop(d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H)
	// Hash the on-screen image rather than the decrypted result: if the image
	// itself is unchanged we can skip unscrambling even when other parts of the
	// screen change and trigger a new detection pass.
	srcSig := hashBytes(src)

	probeMs := int64(0)
	if a.cfg.SourceFileLookup {
		key := sourceProbeKey{rect: d.Rect, sig: srcSig}
		res, hit := cache.get(key)
		if !hit {
			a.setBusyStatus("正在查找源文件…")
			start := time.Now()
			res = a.probeSource(shot, dets)
			probeMs = time.Since(start).Milliseconds()
			cache.put(key, res)
		}
		if res.ok {
			a.sendUpdate(overlayUpdate{
				gen:     gen,
				visible: true,
				x:       shot.OriginX + res.rect.X,
				y:       shot.OriginY + res.rect.Y,
				w:       res.rect.W,
				h:       res.rect.H,
				pixels:  res.pixels,
				score:   res.score,
			})
			*shown = true
			*lastRect = res.detectRect
			*lastSig = res.detectSig
			a.setStatus("已显示叠加层 · 监控中")
			log.Printf("detected rect=(%d,%d %dx%d) score=%.2f path=%.2f seam=%.2f source=%s via=%s native=%dx%d overlay=(%d,%d %dx%d) sourceScore=%.2f sourcePath=%.2f sourceSeam=%.2f probe=%dms",
				res.detectRect.X, res.detectRect.Y, res.detectRect.W, res.detectRect.H,
				res.score, res.screenPath, res.screenSeam,
				res.path, res.via, res.srcW, res.srcH,
				res.rect.X, res.rect.Y, res.rect.W, res.rect.H,
				res.sourceScore, res.sourcePath, res.sourceSeam, probeMs)
			return
		}
	}

	if !strict {
		if *shown {
			a.sendUpdate(overlayUpdate{gen: gen, visible: false})
			*shown = false
		}
		log.Printf("suspected rect=(%d,%d %dx%d) score=%.2f path=%.2f seam=%.2f rejected: no verifiable source file probe=%dms",
			d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H, d.Score, d.PathMean, d.SeamMean, probeMs)
		a.setStatus("已排除疑似目标 · 等待变化")
		return
	}

	a.setBusyStatus("正在解混淆画面…")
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
	a.setStatus("已显示叠加层 · 监控中")
	log.Printf("detected rect=(%d,%d %dx%d) score=%.2f path=%.2f seam=%.2f scale=%.2f tv=%.2f",
		d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H, d.Score, d.PathMean, d.SeamMean, chosenScale, tv)
}

// probeSource tries to recover and verify the image file shown by the window
// under the best candidates.
func (a *App) probeSource(shot *capture.Screenshot, dets []detect.Detection) sourceOverlay {
	limit := len(dets)
	if limit > 3 {
		limit = 3
	}
	for i := 0; i < limit; i++ {
		d := dets[i]
		cx := shot.OriginX + d.Rect.X + d.Rect.W/2
		cy := shot.OriginY + d.Rect.Y + d.Rect.H/2
		win, ok := source.FindWindowAt(cx, cy)
		if !ok {
			continue
		}
		crop := shot.Crop(d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H)
		cands := source.Candidates(win)
		specific := make([]source.Candidate, 0, len(cands))
		var fallback []source.Candidate
		for _, c := range cands {
			if c.Fallback {
				fallback = append(fallback, c)
			} else {
				specific = append(specific, c)
			}
		}
		if res, ok := a.trySourceCandidates(specific, d, crop); ok {
			return res
		}
		if a.esPath != "" && len(win.Titles) > 0 {
			a.setBusyStatus("正在用 Everything 搜索文件名…")
		}
		if res, ok := a.trySourceCandidates(source.EverythingCandidates(a.esPath, win), d, crop); ok {
			return res
		}
		// Do not leave the Everything busy label pending while the remaining
		// fallbacks (cache scan, open handles, recent files) run.
		a.setBusyStatus("正在查找源文件…")
		if res, ok := a.trySourceCandidates(source.AppImageCandidates(win, d.Rect.W, d.Rect.H), d, crop); ok {
			return res
		}
		if opens := source.OpenFileCandidates(win); len(opens) > 0 {
			if res, ok := a.trySourceCandidates(opens, d, crop); ok {
				return res
			}
		}
		// Generic recent files are the last resort: they are often unrelated
		// personal images and decoding them is expensive.
		if res, ok := a.trySourceCandidates(fallback, d, crop); ok {
			return res
		}
	}
	return sourceOverlay{}
}

// blockDiffLimit is the largest block-average difference accepted when a
// candidate file was guessed from a cache or recent list rather than named
// explicitly. Matching images measure well below 20; unrelated images are
// typically far above.
const blockDiffLimit = 35.0

func ambiguousVia(via string) bool {
	return via == "app-cache" || via == "recent-unmatched" || via == "everything"
}

const sourceVerifyWorkers = 4

func (a *App) trySourceCandidates(cands []source.Candidate, d detect.Detection, crop []byte) (sourceOverlay, bool) {
	if len(cands) == 0 {
		return sourceOverlay{}, false
	}
	a.setBusyStatus("正在校验源文件…")
	cropSig := source.ComputeBlockSignature(crop, d.Rect.W, d.Rect.H)
	// Verify candidates in small prioritized batches. Decoding a full-size
	// photo is by far the most expensive part of source probing; using several
	// cores turns a multi-candidate miss from seconds into a fraction of one,
	// while batches keep the original candidate priority order.
	for start := 0; start < len(cands); start += sourceVerifyWorkers {
		end := start + sourceVerifyWorkers
		if end > len(cands) {
			end = len(cands)
		}
		batch := cands[start:end]
		out := make([]sourceOverlay, len(batch))
		ok := make([]bool, len(batch))
		var wg sync.WaitGroup
		for i := range batch {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				out[i], ok[i] = a.verifySourceCandidate(batch[i], d, crop, cropSig)
			}(i)
		}
		wg.Wait()
		for i := range batch {
			if ok[i] {
				return out[i], true
			}
		}
	}
	return sourceOverlay{}, false
}

// previewMatches checks a viewer thumbnail against the screen crop using only
// the coarse block signature. Decoding a _720 thumbnail is far cheaper than
// decoding the original multi-megapixel file, so unrelated cache entries are
// rejected here before the full image is touched.
func (a *App) previewMatches(path string, cropSig source.BlockSignature) bool {
	var key sourceVerifyKey
	statOK := false
	if info, err := os.Stat(path); err == nil {
		key = sourceVerifyKey{path: path, mod: info.ModTime().UnixNano(), size: info.Size()}
		statOK = true
	}
	ent, cached := a.verifyCache.get(key, statOK)
	if cached && ent.haveSig {
		return ent.sig.Diff(cropSig) <= blockDiffLimit
	}
	img, err := source.LoadImage(path)
	if err != nil {
		return false
	}
	ent.w, ent.h = img.W, img.H
	ent.sig = source.ComputeBlockSignature(img.Pixels, img.W, img.H)
	ent.haveSig = true
	a.verifyCache.put(key, ent, statOK)
	return ent.sig.Diff(cropSig) <= blockDiffLimit
}

func (a *App) verifySourceCandidate(c source.Candidate, d detect.Detection, crop []byte, cropSig source.BlockSignature) (sourceOverlay, bool) {
	var key sourceVerifyKey
	statOK := false
	if info, err := os.Stat(c.Path); err == nil {
		key = sourceVerifyKey{path: c.Path, mod: info.ModTime().UnixNano(), size: info.Size()}
		statOK = true
	}
	ent, cached := a.verifyCache.get(key, statOK)
	iw, ih := ent.w, ent.h
	if !cached || iw <= 0 || ih <= 0 {
		var err error
		iw, ih, err = source.ImageSize(c.Path)
		if err != nil {
			log.Printf("source: %s (%s): %v", c.Path, c.Via, err)
			return sourceOverlay{}, false
		}
		ent.w, ent.h = iw, ih
	}
	if !aspectCompatible(iw, ih, d.Rect.W, d.Rect.H) {
		return sourceOverlay{}, false
	}
	if ent.haveMetrics && !ent.obf {
		return sourceOverlay{}, false
	}
	ambiguous := ambiguousVia(c.Via)
	if ambiguous && ent.haveSig && ent.sig.Diff(cropSig) > blockDiffLimit {
		// Rejected from the cached signature; do not log every repeat.
		return sourceOverlay{}, false
	}
	if ambiguous && c.PreviewPath != "" && !strings.EqualFold(c.PreviewPath, c.Path) {
		if !a.previewMatches(c.PreviewPath, cropSig) {
			return sourceOverlay{}, false
		}
	}

	img, err := source.LoadImage(c.Path)
	if err != nil {
		log.Printf("source: %s (%s): %v", c.Path, c.Via, err)
		return sourceOverlay{}, false
	}
	if img.W != iw || img.H != ih {
		if !aspectCompatible(img.W, img.H, d.Rect.W, d.Rect.H) {
			return sourceOverlay{}, false
		}
		ent.w, ent.h = img.W, img.H
	}
	if !ent.haveSig {
		ent.sig = source.ComputeBlockSignature(img.Pixels, img.W, img.H)
		ent.haveSig = true
		a.verifyCache.put(key, ent, statOK)
		if ambiguous {
			diff := ent.sig.Diff(cropSig)
			if diff > blockDiffLimit {
				log.Printf("source: %s (%s) does not match the screen crop (diff=%.1f)", c.Path, c.Via, diff)
				return sourceOverlay{}, false
			}
		}
	}
	if !ent.haveMetrics {
		score, pathMean, seamMean := detect.ScoreImage(img.Pixels, img.W, img.H, a.cfg)
		ent.haveMetrics = true
		ent.obf = detect.IsObfuscated(score, pathMean, seamMean, a.cfg)
		ent.score = score
		ent.pathMean = pathMean
		ent.seamMean = seamMean
		a.verifyCache.put(key, ent, statOK)
		if !ent.obf {
			log.Printf("source: %s (%s) is not an obfuscated image (score=%.2f path=%.2f seam=%.2f)",
				c.Path, c.Via, score, pathMean, seamMean)
			return sourceOverlay{}, false
		}
	}
	if !ent.obf {
		return sourceOverlay{}, false
	}
	dec := decrypt.Unscramble(img.Pixels, img.W, img.H, a.cfg.DecryptRounds)
	outRect := fitRect(d.Rect, img.W, img.H)
	pixels := decrypt.Resize(dec, img.W, img.H, outRect.W, outRect.H)
	if len(pixels) < outRect.W*outRect.H*4 {
		return sourceOverlay{}, false
	}
	return sourceOverlay{
		ok:          true,
		rect:        outRect,
		detectRect:  d.Rect,
		detectSig:   hashBytes(crop),
		pixels:      pixels,
		path:        c.Path,
		via:         c.Via,
		score:       d.Score,
		screenPath:  d.PathMean,
		screenSeam:  d.SeamMean,
		sourceScore: ent.score,
		sourcePath:  ent.pathMean,
		sourceSeam:  ent.seamMean,
		srcW:        img.W,
		srcH:        img.H,
	}, true
}

func aspectCompatible(iw, ih, rw, rh int) bool {
	if iw <= 0 || ih <= 0 || rw <= 0 || rh <= 0 {
		return false
	}
	imgAR := float64(iw) / float64(ih)
	rectAR := float64(rw) / float64(rh)
	skew := imgAR - rectAR
	if skew < 0 {
		skew = -skew
	}
	return skew <= rectAR*0.08
}

// fitRect centres an image of size iw x ih inside r while preserving its
// aspect ratio, so small detection border errors do not stretch the overlay.
func fitRect(r detect.Rect, iw, ih int) detect.Rect {
	if iw <= 0 || ih <= 0 || r.W <= 0 || r.H <= 0 {
		return r
	}
	imgAR := float64(iw) / float64(ih)
	rectAR := float64(r.W) / float64(r.H)
	if imgAR > rectAR {
		fw := r.W
		fh := int(math.Round(float64(fw) / imgAR))
		if fh < 1 {
			fh = 1
		}
		if fh > r.H {
			fh = r.H
		}
		return detect.Rect{X: r.X, Y: r.Y + (r.H-fh)/2, W: fw, H: fh}
	}
	fh := r.H
	fw := int(math.Round(float64(fh) * imgAR))
	if fw < 1 {
		fw = 1
	}
	if fw > r.W {
		fw = r.W
	}
	return detect.Rect{X: r.X + (r.W-fw)/2, Y: r.Y, W: fw, H: fh}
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
