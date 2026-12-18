package detect

import (
	"image"
	_ "image/png"
	"math"
	"os"
	"testing"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/config"
	"screen-descrambler/internal/decrypt"
)

func loadScreenshot(t *testing.T, path string) *capture.Screenshot {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	im, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	s := &capture.Screenshot{W: w, H: h, Pixels: make([]byte, w*h*4)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*w + x) * 4
			s.Pixels[i] = byte(bl >> 8)
			s.Pixels[i+1] = byte(g >> 8)
			s.Pixels[i+2] = byte(r >> 8)
			s.Pixels[i+3] = byte(a >> 8)
		}
	}
	return s
}

func whiteCanvas(w, h int) *capture.Screenshot {
	s := &capture.Screenshot{W: w, H: h, Pixels: make([]byte, w*h*4)}
	for i := 0; i < len(s.Pixels); i++ {
		s.Pixels[i] = 255
	}
	return s
}

func paste(dst, src *capture.Screenshot, x0, y0 int) {
	for y := 0; y < src.H; y++ {
		copy(dst.Pixels[((y0+y)*dst.W+x0)*4:((y0+y)*dst.W+x0+src.W)*4],
			src.Pixels[(y*src.W)*4:(y*src.W+src.W)*4])
	}
}

func TestFindFixtureScreenshot(t *testing.T) {
	shot := loadScreenshot(t, "../../testdata/screenshot.png")
	cfg := config.Default()
	dets := Find(shot, cfg)
	target := Rect{X: 330, Y: 220, W: 240, H: 160}
	found := false
	for _, d := range dets {
		t.Logf("candidate %+v score=%.2f path=%.2f seam=%.2f", d.Rect, d.Score, d.PathMean, d.SeamMean)
		if d.Rect == target {
			found = true
			if d.Score < cfg.DetectThreshold {
				t.Fatalf("score %.2f below threshold %.2f", d.Score, cfg.DetectThreshold)
			}
		}
	}
	if !found {
		t.Fatalf("expected to find %+v, got %+v", target, dets)
	}
}

func TestFindHalfSizeThumbnailScreenshot(t *testing.T) {
	shot := loadScreenshot(t, "../../testdata/screenshot_half.png")
	cfg := config.Default()
	dets := Find(shot, cfg)
	target := Rect{X: 330, Y: 220, W: 120, H: 80}
	found := false
	for _, d := range dets {
		t.Logf("candidate %+v score=%.2f path=%.2f seam=%.2f", d.Rect, d.Score, d.PathMean, d.SeamMean)
		if d.Rect == target {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected to find half-size thumbnail %+v, got %+v", target, dets)
	}
	// End-to-end: recovered image should prefer the 2x candidate and look
	// reasonably like the original downscaled image.
	src := shot.Crop(target.X, target.Y, target.W, target.H)
	got, scale, tv := decrypt.Approx(src, target.W, target.H, 1, cfg.ScaleCandidates)
	_, _, orig := loadPNGHelper(t, "../../testdata/original_half.png")
	psnr := psnrBGRA(got, orig)
	t.Logf("thumbnail Approx scale=%.2f tv=%.2f PSNR=%.2f dB", scale, tv, psnr)
	if scale != 2.0 {
		t.Fatalf("thumbnail chose scale %.2f, want 2.0", scale)
	}
	if psnr < 18 {
		t.Fatalf("thumbnail recovery PSNR %.2f dB too low", psnr)
	}
}

func loadPNGHelper(t *testing.T, path string) (int, int, []byte) {
	t.Helper()
	shot := loadScreenshot(t, path)
	return shot.W, shot.H, shot.Pixels
}

func psnrBGRA(a, b []byte) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var sum float64
	count := 0
	for i := 0; i+3 < n; i += 4 {
		for c := 0; c < 3; c++ {
			d := float64(a[i+c]) - float64(b[i+c])
			sum += d * d
			count++
		}
	}
	if count == 0 || sum == 0 {
		return 99
	}
	return 10 * math.Log10(255*255/(sum/float64(count)))
}

func TestFindDarkBackgroundScreenshot(t *testing.T) {
	shot := loadScreenshot(t, "../../testdata/screenshot_dark.png")
	dets := Find(shot, config.Default())
	target := Rect{X: 330, Y: 220, W: 240, H: 160}
	found := false
	for _, d := range dets {
		t.Logf("dark-bg candidate %+v score=%.2f path=%.2f seam=%.2f", d.Rect, d.Score, d.PathMean, d.SeamMean)
		if d.Rect == target {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected to find %+v on a dark (14,14,14) backdrop, got %+v", target, dets)
	}
}

func TestFindBlackBackgroundHalfSize(t *testing.T) {
	shot := loadScreenshot(t, "../../testdata/screenshot_black.png")
	cfg := config.Default()
	dets := Find(shot, cfg)
	target := Rect{X: 330, Y: 220, W: 120, H: 80}
	found := false
	for _, d := range dets {
		t.Logf("black-bg candidate %+v score=%.2f path=%.2f seam=%.2f", d.Rect, d.Score, d.PathMean, d.SeamMean)
		if d.Rect == target {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected to find %+v on a black backdrop, got %+v", target, dets)
	}
	src := shot.Crop(target.X, target.Y, target.W, target.H)
	_, scale, _ := decrypt.Approx(src, target.W, target.H, 1, cfg.ScaleCandidates)
	if scale != 2.0 {
		t.Fatalf("half-size black-background image chose scale %.2f, want 2.0", scale)
	}
}

func TestFindDoesNotFlagOriginal(t *testing.T) {
	orig := loadScreenshot(t, "../../testdata/original.png")
	shot := whiteCanvas(500, 420)
	paste(shot, orig, 100, 60)
	dets := Find(shot, config.Default())
	if len(dets) != 0 {
		t.Fatalf("original image was falsely flagged: %+v", dets)
	}
}

func TestFindDoesNotFlagWhiteNoise(t *testing.T) {
	shot := whiteCanvas(320, 240)
	// deterministic pseudo-noise rectangle
	state := uint32(12345)
	for y := 40; y < 200; y++ {
		for x := 60; x < 260; x++ {
			state = state*1664525 + 1013904223
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = byte(state)
			shot.Pixels[i+1] = byte(state >> 8)
			shot.Pixels[i+2] = byte(state >> 16)
			shot.Pixels[i+3] = 255
		}
	}
	dets := Find(shot, config.Default())
	if len(dets) != 0 {
		t.Fatalf("noise rectangle was falsely flagged: %+v", dets)
	}
}

func TestDecryptFromScreenshotRestoresImage(t *testing.T) {
	shot := loadScreenshot(t, "../../testdata/screenshot.png")
	cfg := config.Default()
	dets := Find(shot, cfg)
	if len(dets) == 0 {
		t.Fatal("nothing detected")
	}
	best := dets[0]
	if best.Rect != (Rect{X: 330, Y: 220, W: 240, H: 160}) {
		t.Fatalf("best detection = %+v", best.Rect)
	}
	src := shot.Crop(best.Rect.X, best.Rect.Y, best.Rect.W, best.Rect.H)
	dec := decrypt.Unscramble(src, best.Rect.W, best.Rect.H, 1)

	orig := loadScreenshot(t, "../../testdata/original.png")
	if orig.W != best.Rect.W || orig.H != best.Rect.H {
		t.Fatalf("size mismatch")
	}
	var mse float64
	for i := 0; i < len(dec); i += 4 {
		for c := 0; c < 3; c++ {
			d := float64(dec[i+c]) - float64(orig.Pixels[i+c])
			mse += d * d
		}
	}
	mse /= float64(best.Rect.W * best.Rect.H * 3)
	psnr := 10 * math.Log10(255*255/mse)
	t.Logf("recovered PSNR = %.2f dB", psnr)
	if psnr < 22 {
		t.Fatalf("recovered image too poor: PSNR %.2f dB", psnr)
	}
}

func TestRankGapProfile(t *testing.T) {
	orig := loadScreenshot(t, "../../testdata/original.png")
	enc := loadScreenshot(t, "../../testdata/encrypted.png")
	ro := RankGapProfile(orig, Rect{W: orig.W, H: orig.H})
	re := RankGapProfile(enc, Rect{W: enc.W, H: enc.H})
	t.Logf("original profile: %v", ro)
	t.Logf("encrypted profile: %v", re)
	if re[4] < re[0]*3 {
		t.Fatalf("encrypted profile does not grow with rank gap: %v", re)
	}
	if ro[4] > ro[0]*2 {
		t.Fatalf("original profile unexpectedly grows with rank gap: %v", ro)
	}
}
