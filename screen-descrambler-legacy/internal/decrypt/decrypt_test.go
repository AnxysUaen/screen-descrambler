package decrypt

import (
	"image"
	_ "image/png"
	"math"
	"os"
	"testing"
)

func loadPNG(t *testing.T, path string) (w, h int, bgra []byte) {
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
	w, h = b.Dx(), b.Dy()
	bgra = make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*w + x) * 4
			bgra[i] = byte(bl >> 8)
			bgra[i+1] = byte(g >> 8)
			bgra[i+2] = byte(r >> 8)
			bgra[i+3] = byte(a >> 8)
		}
	}
	return w, h, bgra
}

func TestFixtureMatchesPageEncryption(t *testing.T) {
	w, h, orig := loadPNG(t, "../../testdata/original.png")
	ew, eh, enc := loadPNG(t, "../../testdata/encrypted.png")
	if w != ew || h != eh {
		t.Fatalf("size mismatch: %dx%d vs %dx%d", w, h, ew, eh)
	}
	got := Scramble(orig, w, h, 1)
	for i := 0; i < len(enc); i += 4 {
		if got[i] != enc[i] || got[i+1] != enc[i+1] || got[i+2] != enc[i+2] {
			t.Fatalf("scrambled pixel %d = (%d,%d,%d), fixture has (%d,%d,%d)",
				i/4, got[i], got[i+1], got[i+2], enc[i], enc[i+1], enc[i+2])
		}
	}
	// And decrypting the fixture gives the original back exactly.
	dec := Unscramble(enc, w, h, 1)
	for i := 0; i < len(orig); i += 4 {
		if dec[i] != orig[i] || dec[i+1] != orig[i+1] || dec[i+2] != orig[i+2] {
			t.Fatalf("decrypted pixel %d differs", i/4)
		}
	}
}

func psnrRGB(a, b []byte) float64 {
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

func TestApproxNative(t *testing.T) {
	w, h, enc := loadPNG(t, "../../testdata/encrypted.png")
	_, _, orig := loadPNG(t, "../../testdata/original.png")
	got, scale, _ := Approx(enc, w, h, 1, []float64{1.0, 1.5, 2.0, 2.5, 3.0})
	if scale != 1.0 {
		t.Fatalf("native image chose scale %v, want 1.0", scale)
	}
	if p := psnrRGB(got, orig); p < 50 {
		t.Fatalf("native image recovery PSNR %.2f dB, want near-lossless", p)
	}
}

func TestApproxHalfSize(t *testing.T) {
	w, h, enc := loadPNG(t, "../../testdata/encrypted_half.png")
	ow, oh, orig := loadPNG(t, "../../testdata/original_half.png")
	if w != ow || h != oh {
		t.Fatalf("size mismatch %dx%d vs %dx%d", w, h, ow, oh)
	}
	native := Unscramble(enc, w, h, 1)
	nativePSNR := psnrRGB(native, orig)
	got, scale, tv := Approx(enc, w, h, 1, []float64{1.0, 1.5, 2.0, 2.5, 3.0})
	gotPSNR := psnrRGB(got, orig)
	t.Logf("native PSNR %.2f dB; Approx scale %.2f TV %.2f PSNR %.2f dB", nativePSNR, scale, tv, gotPSNR)
	if scale != 2.0 {
		t.Fatalf("half-size image chose scale %v, want 2.0", scale)
	}
	if gotPSNR < 18 || gotPSNR <= nativePSNR+2 {
		t.Fatalf("half-size recovery not improved enough: native %.2f dB, approx %.2f dB", nativePSNR, gotPSNR)
	}
}

func TestApproxSixtyPercent(t *testing.T) {
	w, h, enc := loadPNG(t, "../../testdata/encrypted_60.png")
	ow, oh, orig := loadPNG(t, "../../testdata/original_60.png")
	if w != ow || h != oh {
		t.Fatalf("size mismatch %dx%d vs %dx%d", w, h, ow, oh)
	}
	native := Unscramble(enc, w, h, 1)
	nativePSNR := psnrRGB(native, orig)
	got, scale, tv := Approx(enc, w, h, 1, []float64{1.0, 1.5, 2.0, 2.5, 3.0})
	gotPSNR := psnrRGB(got, orig)
	t.Logf("60%% scale: native PSNR %.2f dB; Approx scale %.2f TV %.2f PSNR %.2f dB", nativePSNR, scale, tv, gotPSNR)
	if scale <= 1.0 {
		t.Fatalf("60%%-scale image chose native scale %v", scale)
	}
	if gotPSNR < 18 || gotPSNR <= nativePSNR+1 {
		t.Fatalf("60%%-scale recovery not improved enough: native %.2f dB, approx %.2f dB", nativePSNR, gotPSNR)
	}
}

func TestResize(t *testing.T) {
	w, h, src := loadPNG(t, "../../testdata/original.png")
	for _, sz := range [][2]int{{120, 80}, {360, 240}} {
		out := Resize(src, w, h, sz[0], sz[1])
		if len(out) != sz[0]*sz[1]*4 {
			t.Fatalf("Resize(%d,%d) len = %d", sz[0], sz[1], len(out))
		}
		if out[3] != 255 {
			t.Fatalf("Resize alpha = %d, want 255", out[3])
		}
	}
}

func TestUnscrambleRounds(t *testing.T) {
	w, h := 37, 23
	n := w * h
	src := make([]byte, n*4)
	for i := 0; i < n; i++ {
		src[i*4] = byte(i * 7)
		src[i*4+1] = byte(i * 13)
		src[i*4+2] = byte(i * 29)
		src[i*4+3] = 200
	}
	for _, rounds := range []int{1, 2, 3, 7} {
		enc := Scramble(src, w, h, rounds)
		dec := Unscramble(enc, w, h, rounds)
		for i := 0; i < n*4; i += 4 {
			if dec[i] != src[i] || dec[i+1] != src[i+1] || dec[i+2] != src[i+2] {
				t.Fatalf("rounds=%d: pixel %d not restored", rounds, i/4)
			}
			if dec[i+3] != 255 {
				t.Fatalf("rounds=%d: alpha not forced to 255", rounds)
			}
		}
	}
}
