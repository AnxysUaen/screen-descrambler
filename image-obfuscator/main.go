// Command image-obfuscator obfuscates images with a scale-tolerant block
// mosaic and can descramble them in real time from screen captures.
//
//go:build windows

package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"image-obfuscator/internal/capture"
	"image-obfuscator/internal/locate"
	"image-obfuscator/internal/obfuscate"
	"image-obfuscator/internal/overlay"
	"image-obfuscator/internal/winapi"
)

const (
	maxImagePixels = 40_000_000
	// verifyRatioMax is the largest seam ratio accepted for a descrambled
	// image. A correctly decoded image scores around 1 (up to ~3 after
	// fractional scaling and border de-halo clamping); a wrong key leaves the
	// tile mosaic intact and scores far above 10.
	verifyRatioMax = 8.0
	pollInterval   = 60 * time.Millisecond
)

func main() {
	// Match physical pixels for capture, detection coordinates and the overlay.
	winapi.SetDPIAware()
	fmt.Println("图片分块混淆 / 实时解混淆工具")
	fmt.Println("  1) 批量混淆图片")
	fmt.Println("  2) 实时解混淆叠层")
	reader := bufio.NewReader(os.Stdin)
	choice := prompt(reader, "请选择模式 [1/2]: ")
	switch choice {
	case "1":
		runBatch(reader)
	case "2":
		runLive(reader)
	default:
		fmt.Println("无效选择，退出。")
	}
}

func prompt(r *bufio.Reader, label string) string {
	fmt.Print(label)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return strings.TrimSpace(line)
}

func isImageExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

func runBatch(r *bufio.Reader) {
	in := prompt(r, "输入图片或文件夹路径: ")
	if in == "" {
		fmt.Println("未输入路径。")
		return
	}
	info, err := os.Stat(in)
	if err != nil {
		fmt.Printf("无法访问 %s: %v\n", in, err)
		return
	}
	var files []string
	var defaultOut string
	if info.IsDir() {
		defaultOut = filepath.Join(in, "obfuscated")
		entries, err := os.ReadDir(in)
		if err != nil {
			fmt.Printf("读取目录失败: %v\n", err)
			return
		}
		for _, e := range entries {
			if !e.IsDir() && isImageExt(e.Name()) {
				files = append(files, filepath.Join(in, e.Name()))
			}
		}
	} else {
		defaultOut = filepath.Join(filepath.Dir(in), "obfuscated")
		if isImageExt(in) {
			files = []string{in}
		}
	}
	if len(files) == 0 {
		fmt.Println("未找到支持的图片（png / jpg / jpeg / gif）。")
		return
	}
	outDir := prompt(r, "输出文件夹（留空则 "+defaultOut+"）: ")
	if outDir == "" {
		outDir = defaultOut
	}
	key := prompt(r, "密钥（留空表示不使用密钥）: ")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Printf("创建输出目录失败: %v\n", err)
		return
	}
	fmt.Printf("开始混淆 %d 张图片，密钥: %s\n", len(files), displayKey(key))

	type jobResult struct {
		in, out string
		err     error
	}
	jobs := make(chan string)
	results := make(chan jobResult, len(files))
	workers := runtime.NumCPU()
	if workers > 4 {
		workers = 4
	}
	if workers > len(files) {
		workers = len(files)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for src := range jobs {
				base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)) + ".obf.png"
				dst := filepath.Join(outDir, base)
				results <- jobResult{in: src, out: dst, err: obfuscateFile(src, dst, key)}
			}
		}()
	}
	go func() {
		for _, f := range files {
			jobs <- f
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	ok, failed := 0, 0
	for res := range results {
		if res.err != nil {
			failed++
			fmt.Printf("失败: %s: %v\n", res.in, res.err)
			continue
		}
		ok++
		fmt.Printf("完成: %s -> %s\n", res.in, res.out)
	}
	fmt.Printf("批量混淆完成: 成功 %d，失败 %d\n", ok, failed)
}

func displayKey(key string) string {
	if key == "" {
		return "（无）"
	}
	return "（已设置）"
}

func obfuscateFile(in, out, key string) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return fmt.Errorf("空图片")
	}
	if int64(w)*int64(h) > maxImagePixels {
		return fmt.Errorf("图片过大 (%dx%d)", w, h)
	}
	src := imageToBGRA(img)
	if src == nil {
		return fmt.Errorf("不支持的图片格式")
	}
	dst, pw, ph := obfuscate.Obfuscate(src, w, h, key)
	outImg := bgraToNRGBA(dst, pw, ph)
	outFile, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := png.Encode(outFile, outImg); err != nil {
		outFile.Close()
		return err
	}
	return outFile.Close()
}

func imageToBGRA(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	dst := make([]byte, w*h*4)
	copyRows := func(pix []byte, stride, minX, minY int) {
		for y := 0; y < h; y++ {
			row := (y+minY)*stride + minX*4
			out := dst[y*w*4:]
			for x := 0; x < w; x++ {
				i := row + x*4
				out[x*4] = pix[i+2]
				out[x*4+1] = pix[i+1]
				out[x*4+2] = pix[i]
				out[x*4+3] = 255
			}
		}
	}
	switch src := img.(type) {
	case *image.NRGBA:
		copyRows(src.Pix, src.Stride, b.Min.X-src.Rect.Min.X, b.Min.Y-src.Rect.Min.Y)
		return dst
	case *image.RGBA:
		copyRows(src.Pix, src.Stride, b.Min.X-src.Rect.Min.X, b.Min.Y-src.Rect.Min.Y)
		return dst
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*w + x) * 4
			dst[i] = byte(bl >> 8)
			dst[i+1] = byte(g >> 8)
			dst[i+2] = byte(r >> 8)
			dst[i+3] = 255
		}
	}
	return dst
}

func bgraToNRGBA(pix []byte, w, h int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			o := y*out.Stride + x*4
			out.Pix[o] = pix[i+2]
			out.Pix[o+1] = pix[i+1]
			out.Pix[o+2] = pix[i]
			out.Pix[o+3] = 255
		}
	}
	return out
}

const maxLiveOverlays = 12

type decodeKey struct {
	rect locate.Rect
	sig  uint64
}

type decodeVal struct {
	pixels []byte
	ratio  float64
	ok     bool
}

func decodeBest(crop []byte, r locate.Rect, key string) ([]byte, float64) {
	// Try the aspect-derived row count and its direct neighbours; slight
	// detection border noise can shift the rounded row count by one.
	nx, ny := obfuscate.GridDims(r.W, r.H)
	var dec []byte
	bestRatio := math.Inf(1)
	for _, candNy := range []int{ny - 1, ny, ny + 1} {
		if candNy < 1 {
			continue
		}
		cand := obfuscate.DescrambleGrid(crop, r.W, r.H, key, nx, candNy)
		ratio, _, _ := obfuscate.SeamScore(cand, r.W*4, 0, 0, r.W, r.H)
		if ratio < bestRatio {
			bestRatio = ratio
			dec = cand
		}
	}
	return dec, bestRatio
}

func sameRects(a, b []locate.Rect) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func runLive(r *bufio.Reader) {
	key := prompt(r, "密钥（留空表示不使用密钥）: ")
	fmt.Println("开始实时监测屏幕，按 Ctrl+C 退出。")

	runtime.LockOSThread()
	cap := capture.New()
	defer cap.Close()

	var overlays []*overlay.Overlay
	defer func() {
		for _, ov := range overlays {
			ov.Destroy()
		}
	}()
	ensureOverlay := func(i int) (*overlay.Overlay, error) {
		for len(overlays) <= i {
			ov, err := overlay.New()
			if err != nil {
				return nil, err
			}
			overlays = append(overlays, ov)
		}
		return overlays[i], nil
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)

	var lastHash uint64
	haveHash := false
	shownCount := 0
	warned := false
	var lastRects []locate.Rect
	decodeCache := make(map[decodeKey]decodeVal)

	for {
		select {
		case <-sig:
			fmt.Println("\n已停止监测。")
			return
		default:
		}
		pumpMessages()

		shot, err := cap.Capture()
		if err != nil {
			fmt.Println("截屏失败:", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		h := hashBytes(shot.Pixels)
		if haveHash && h == lastHash {
			time.Sleep(pollInterval)
			continue
		}
		lastHash = h
		haveHash = true

		dets := locate.Find(shot)
		type liveItem struct {
			rect   locate.Rect
			pixels []byte
			detR   float64
			decR   float64
		}
		items := make([]liveItem, 0, len(dets))
		anyRejected := false
		for _, d := range dets {
			if len(items) >= maxLiveOverlays {
				break
			}
			crop := shot.Crop(d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H)
			k := decodeKey{rect: d.Rect, sig: hashBytes(crop)}
			val, hit := decodeCache[k]
			if !hit {
				val.pixels, val.ratio = decodeBest(crop, d.Rect, key)
				val.ok = val.ratio <= verifyRatioMax
				if len(decodeCache) >= 64 {
					decodeCache = make(map[decodeKey]decodeVal)
				}
				decodeCache[k] = val
			}
			if !val.ok {
				anyRejected = true
				continue
			}
			items = append(items, liveItem{
				rect: d.Rect, pixels: val.pixels, detR: d.Ratio, decR: val.ratio,
			})
		}

		if len(items) == 0 {
			if shownCount > 0 {
				for _, ov := range overlays {
					ov.Hide()
				}
				shownCount = 0
				lastRects = nil
				fmt.Println("未检测到目标，已隐藏叠加层。")
			}
			if anyRejected && !warned {
				fmt.Println("检测到疑似混淆区域，但密钥可能不匹配，未显示叠加层。")
				warned = true
			}
			if !anyRejected {
				warned = false
			}
			time.Sleep(pollInterval)
			continue
		}
		warned = false

		shownOK := 0
		for i, item := range items {
			ov, err := ensureOverlay(i)
			if err != nil {
				fmt.Println("创建叠加层失败:", err)
				continue
			}
			if err := ov.Show(shot.OriginX+item.rect.X, shot.OriginY+item.rect.Y,
				item.rect.W, item.rect.H, item.pixels); err != nil {
				fmt.Println("叠加显示失败:", err)
				ov.Hide()
				continue
			}
			shownOK++
		}
		for i := len(items); i < len(overlays); i++ {
			overlays[i].Hide()
		}
		shownCount = shownOK

		rects := make([]locate.Rect, len(items))
		for i := range items {
			rects[i] = items[i].rect
		}
		if !sameRects(lastRects, rects) {
			for _, item := range items {
				fmt.Printf("已解混淆并叠加 rect=(%d,%d %dx%d) 识别接缝比=%.2f 还原后接缝比=%.2f\n",
					item.rect.X, item.rect.Y, item.rect.W, item.rect.H, item.detR, item.decR)
			}
			lastRects = rects
		}
		time.Sleep(pollInterval)
	}
}

func pumpMessages() {
	var msg winapi.MSG
	for {
		r, _, _ := winapi.ProcPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, winapi.PM_REMOVE)
		if r == 0 {
			return
		}
		winapi.ProcTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		winapi.ProcDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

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
