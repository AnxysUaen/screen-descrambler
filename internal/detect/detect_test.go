package detect

import (
	"fmt"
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

type rgb struct{ r, g, b byte }

func backgroundShot(t *testing.T, bg func(x, y int) rgb) *capture.Screenshot {
	t.Helper()
	shot := whiteCanvas(900, 600)
	for y := 140; y < 560; y++ {
		for x := 200; x < 700; x++ {
			c := bg(x, y)
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = c.b
			shot.Pixels[i+1] = c.g
			shot.Pixels[i+2] = c.r
		}
	}
	enc := loadScreenshot(t, "../../testdata/encrypted.png")
	paste(shot, enc, 330, 220)
	return shot
}

func expectDetected(t *testing.T, shot *capture.Screenshot, target Rect) {
	t.Helper()
	dets := Find(shot, config.Default())
	if len(dets) > 0 && dets[0].Rect == target {
		return
	}
	t.Fatalf("expected %+v first, got %+v", target, dets)
}

func expectEdgeCandidate(t *testing.T, shot *capture.Screenshot, target Rect) {
	t.Helper()
	cands := findEdgeCandidates(shot, config.Default())
	for _, c := range cands {
		if c.rect == target {
			return
		}
	}
	t.Fatalf("edge fallback did not produce %+v (%d candidates)", target, len(cands))
}

func TestFindArbitrarySolidBackgrounds(t *testing.T) {
	cases := []struct {
		name string
		c    rgb
	}{
		{"red", rgb{210, 40, 40}},
		{"green", rgb{40, 180, 70}},
		{"blue", rgb{40, 80, 220}},
		{"yellow", rgb{240, 215, 40}},
		{"magenta", rgb{200, 60, 190}},
		{"cyan", rgb{40, 190, 200}},
		{"orange", rgb{240, 130, 40}},
		{"gray", rgb{128, 128, 128}},
		{"purple", rgb{90, 40, 150}},
		{"brown", rgb{110, 70, 40}},
		{"pink", rgb{250, 150, 190}},
		{"teal", rgb{20, 110, 110}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shot := backgroundShot(t, func(x, y int) rgb { return tc.c })
			expectDetected(t, shot, Rect{X: 330, Y: 220, W: 240, H: 160})
		})
	}
}

func TestFindGradientBackground(t *testing.T) {
	shot := backgroundShot(t, func(x, y int) rgb {
		u := float64(x-200) / 499.0
		v := float64(y-140) / 419.0
		return rgb{
			r: byte(math.Round(30 + 190*u + 20*v)),
			g: byte(math.Round(50 + 100*u + 120*v)),
			b: byte(math.Round(220 - 170*u + 20*v)),
		}
	})
	target := Rect{X: 330, Y: 220, W: 240, H: 160}
	expectEdgeCandidate(t, shot, target)
	expectDetected(t, shot, target)
}

func TestFindPatternedBackground(t *testing.T) {
	shot := backgroundShot(t, func(x, y int) rgb {
		tx := (x - 200) / 7
		ty := (y - 140) / 7
		h := uint32(tx*7919+ty*104729) + 12345
		h ^= h >> 13
		h *= 0x9e3779b1
		h ^= h >> 16
		return rgb{r: byte(h), g: byte(h >> 8), b: byte(h >> 16)}
	})
	target := Rect{X: 330, Y: 220, W: 240, H: 160}
	expectEdgeCandidate(t, shot, target)
	expectDetected(t, shot, target)
}

func tightBackgroundShot(t *testing.T, margin int, c rgb) *capture.Screenshot {
	t.Helper()
	shot := whiteCanvas(900, 600)
	for y := 220 - margin; y < 380+margin; y++ {
		for x := 330 - margin; x < 570+margin; x++ {
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = c.b
			shot.Pixels[i+1] = c.g
			shot.Pixels[i+2] = c.r
		}
	}
	enc := loadScreenshot(t, "../../testdata/encrypted.png")
	paste(shot, enc, 330, 220)
	return shot
}

func TestFindTightSolidBackgrounds(t *testing.T) {
	target := Rect{X: 330, Y: 220, W: 240, H: 160}
	for _, margin := range []int{1, 2, 5, 10, 30} {
		t.Run(fmt.Sprintf("margin%d", margin), func(t *testing.T) {
			shot := tightBackgroundShot(t, margin, rgb{210, 40, 40})
			expectDetected(t, shot, target)
		})
	}
}

func TestFindDoesNotFlagColoredBoxWithoutImage(t *testing.T) {
	shot := whiteCanvas(900, 600)
	for y := 140; y < 560; y++ {
		for x := 200; x < 700; x++ {
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = 40
			shot.Pixels[i+1] = 40
			shot.Pixels[i+2] = 210
		}
	}
	if dets := Find(shot, config.Default()); len(dets) != 0 {
		t.Fatalf("colored box without an image was flagged: %+v", dets)
	}
}

func TestFindDoesNotFlagPatternedBoxWithoutImage(t *testing.T) {
	shot := whiteCanvas(900, 600)
	for y := 140; y < 560; y++ {
		for x := 200; x < 700; x++ {
			tx, ty := (x-200)/7, (y-140)/7
			h := uint32(tx*7919+ty*104729) + 12345
			h ^= h >> 13
			h *= 0x9e3779b1
			h ^= h >> 16
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = byte(h >> 16)
			shot.Pixels[i+1] = byte(h >> 8)
			shot.Pixels[i+2] = byte(h)
		}
	}
	if dets := Find(shot, config.Default()); len(dets) != 0 {
		t.Fatalf("patterned box without an image was flagged: %+v", dets)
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

func TestScoreImage(t *testing.T) {
	cfg := config.Default()
	enc := loadScreenshot(t, "../../testdata/encrypted.png")
	score, pathMean, seamMean := ScoreImage(enc.Pixels, enc.W, enc.H, cfg)
	if !IsObfuscated(score, pathMean, seamMean, cfg) {
		t.Fatalf("encrypted image not accepted: score=%.2f path=%.2f seam=%.2f", score, pathMean, seamMean)
	}
	orig := loadScreenshot(t, "../../testdata/original.png")
	score, pathMean, seamMean = ScoreImage(orig.Pixels, orig.W, orig.H, cfg)
	if IsObfuscated(score, pathMean, seamMean, cfg) {
		t.Fatalf("original image accepted: score=%.2f path=%.2f seam=%.2f", score, pathMean, seamMean)
	}
}

func TestFindRelaxedCandidateWithoutStrictMatch(t *testing.T) {
	enc := loadScreenshot(t, "../../testdata/encrypted.png")
	const dw, dh = 480, 320
	// Blurring the curve fingerprint by rendering the image on a different
	// pixel grid makes the strict threshold miss it, while the relaxed pass
	// still proposes the correct rectangle.
	pix := decrypt.Resize(enc.Pixels, enc.W, enc.H, dw, dh)
	shot := whiteCanvas(900, 600)
	for y := 0; y < dh; y++ {
		copy(shot.Pixels[((180+y)*shot.W+240)*4:((180+y)*shot.W+240+dw)*4],
			pix[y*dw*4:(y+1)*dw*4])
	}
	cfg := config.Default()
	if dets := Find(shot, cfg); len(dets) != 0 {
		t.Fatalf("expected strict detection to miss the resampled image, got %+v", dets)
	}
	dets := FindRelaxed(shot, cfg)
	target := Rect{X: 240, Y: 180, W: dw, H: dh}
	if len(dets) == 0 || dets[0].Rect != target {
		t.Fatalf("FindRelaxed = %+v, want first %+v", dets, target)
	}
}

func TestPrimaryBackgroundsSkipAbsentFallbacks(t *testing.T) {
	stats := sampleBackgrounds(whiteCanvas(32, 32))
	for _, bg := range primaryBackgrounds(stats, config.Default()) {
		if colorDistance(bg, black) == 0 {
			t.Fatalf("black fallback kept for an all-white screen: %+v", bg)
		}
	}
}

func TestFindLargeImageUsesSparsePrefilter(t *testing.T) {
	orig := loadScreenshot(t, "../../testdata/original.png")
	bigOrig := decrypt.Resize(orig.Pixels, orig.W, orig.H, 400, 300)
	enc := decrypt.Scramble(bigOrig, 400, 300, 1)
	shot := whiteCanvas(900, 600)
	const x0, y0 = 200, 120
	for y := 0; y < 300; y++ {
		copy(shot.Pixels[((y0+y)*shot.W+x0)*4:((y0+y)*shot.W+x0+400)*4], enc[y*400*4:(y+1)*400*4])
	}
	dets := Find(shot, config.Default())
	target := Rect{X: x0, Y: y0, W: 400, H: 300}
	if len(dets) == 0 || dets[0].Rect != target {
		t.Fatalf("large image not detected: %+v", dets)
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
