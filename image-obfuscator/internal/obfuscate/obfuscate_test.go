package obfuscate

import (
	"math"
	"testing"
)

func testImage(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx := float64(x) / float64(w)
			fy := float64(y) / float64(h)
			r := 0.5 + 0.5*math.Sin(fx*6.0)*math.Cos(fy*5.0)
			g := 0.5 + 0.5*math.Sin((fx+fy)*8.0)
			b := 0.5 + 0.5*math.Cos((fx-fy)*7.0)
			dx, dy := fx-0.5, fy-0.5
			if dx*dx+dy*dy < 0.03 {
				r, g, b = 0.95, 0.2, 0.1
			}
			if fx > 0.15 && fx < 0.35 && fy > 0.6 && fy < 0.85 {
				r, g, b = 0.1, 0.8, 0.3
			}
			i := (y*w + x) * 4
			pix[i] = byte(b * 255)
			pix[i+1] = byte(g * 255)
			pix[i+2] = byte(r * 255)
			pix[i+3] = 255
		}
	}
	return pix
}

func TestRoundTripExact(t *testing.T) {
	const w, h = 320, 200
	orig := testImage(w, h)
	for _, key := range []string{"", "secret-key"} {
		obf, pw, ph := Obfuscate(orig, w, h, key)
		dec := Descramble(obf, pw, ph, key)
		want := padEdge(orig, w, h, pw, ph)
		for i := range want {
			if want[i] != dec[i] {
				t.Fatalf("key %q: byte %d differs: got %d want %d", key, i, dec[i], want[i])
			}
		}
	}
}

func TestSeamScoreSeparatesObfuscated(t *testing.T) {
	const w, h = 320, 200
	orig := testImage(w, h)
	obf, pw, ph := Obfuscate(orig, w, h, "k")
	origRatio, _, origInterior := SeamScore(orig, w*4, 0, 0, w, h)
	obfRatio, obfBoundary, _ := SeamScore(obf, pw*4, 0, 0, pw, ph)
	t.Logf("orig ratio=%.3f interior=%.1f; obf ratio=%.3f boundary=%.1f", origRatio, origInterior, obfRatio, obfBoundary)
	if origRatio > 1.45 {
		t.Fatalf("normal image ratio %.3f too high", origRatio)
	}
	if obfRatio < 2.0 || obfBoundary < 20 {
		t.Fatalf("obfuscated ratio %.3f boundary %.1f too low", obfRatio, obfBoundary)
	}
}

func TestWrongKeyLeavesMosaic(t *testing.T) {
	const w, h = 320, 200
	orig := testImage(w, h)
	obf, pw, ph := Obfuscate(orig, w, h, "correct")
	wrong := Descramble(obf, pw, ph, "wrong")
	ratio, _, _ := SeamScore(wrong, pw*4, 0, 0, pw, ph)
	t.Logf("wrong key ratio=%.3f", ratio)
	if ratio <= 1.45 {
		t.Fatalf("wrong key produced a smooth image (ratio %.3f)", ratio)
	}
}

func TestScaleTolerance(t *testing.T) {
	const w, h = 480, 300
	orig := testImage(w, h)
	for _, f := range []float64{0.6, 0.73, 1.37} {
		obf, pw, ph := Obfuscate(orig, w, h, "scale-key")
		sw := int(math.Round(float64(pw) * f))
		sh := int(math.Round(float64(ph) * f))
		scaledObf := bilinearScale(obf, pw, ph, sw, sh)
		dec := Descramble(scaledObf, sw, sh, "scale-key")
		ratio, _, _ := SeamScore(dec, sw*4, 0, 0, sw, sh)
		want := bilinearScale(padEdge(orig, w, h, pw, ph), pw, ph, sw, sh)
		psnr := psnrBGRA(dec, want)
		t.Logf("scale %.2f decode ratio=%.3f PSNR=%.2f dB", f, ratio, psnr)
		if ratio > 4.5 {
			t.Fatalf("scale %.2f decode still looks like a mosaic: ratio %.3f", f, ratio)
		}
		if psnr < 15 {
			t.Fatalf("scale %.2f decode PSNR %.2f dB too low", f, psnr)
		}
	}
}

func TestDescrambleAcceptsWideTileGrid(t *testing.T) {
	// Very wide images produce few rows; ensure no panic or division issues.
	const w, h = 800, 80
	orig := testImage(w, h)
	obf, pw, ph := Obfuscate(orig, w, h, "")
	dec := Descramble(obf, pw, ph, "")
	want := padEdge(orig, w, h, pw, ph)
	for i := range want {
		if want[i] != dec[i] {
			t.Fatalf("wide image roundtrip mismatch at %d", i)
		}
	}
}

func bilinearScale(src []byte, sw, sh, dw, dh int) []byte {
	dst := make([]byte, dw*dh*4)
	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)*scaleY - 0.5
		y0 := int(math.Floor(fy))
		wy := fy - float64(y0)
		if y0 < 0 {
			y0, wy = 0, 0
		}
		if y0 >= sh-1 {
			y0, wy = sh-1, 0
		}
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		for x := 0; x < dw; x++ {
			fx := (float64(x)+0.5)*scaleX - 0.5
			x0 := int(math.Floor(fx))
			wx := fx - float64(x0)
			if x0 < 0 {
				x0, wx = 0, 0
			}
			if x0 >= sw-1 {
				x0, wx = sw-1, 0
			}
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			i00 := (y0*sw + x0) * 4
			i01 := (y0*sw + x1) * 4
			i10 := (y1*sw + x0) * 4
			i11 := (y1*sw + x1) * 4
			o := (y*dw + x) * 4
			for c := 0; c < 3; c++ {
				v := float64(src[i00+c])*(1-wx)*(1-wy) +
					float64(src[i01+c])*wx*(1-wy) +
					float64(src[i10+c])*(1-wx)*wy +
					float64(src[i11+c])*wx*wy
				dst[o+c] = byte(math.Round(v))
			}
			dst[o+3] = 255
		}
	}
	return dst
}

func psnrBGRA(a, b []byte) float64 {
	var sum float64
	n := 0
	for i := 0; i+2 < len(a) && i+2 < len(b); i += 4 {
		for c := 0; c < 3; c++ {
			d := float64(a[i+c]) - float64(b[i+c])
			sum += d * d
			n++
		}
	}
	if n == 0 || sum == 0 {
		return 99
	}
	return 10 * math.Log10(255*255/(sum/float64(n)))
}
