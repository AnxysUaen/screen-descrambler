package locate

import (
	"math"
	"testing"

	"image-obfuscator/internal/capture"
	"image-obfuscator/internal/obfuscate"
)

func smoothImage(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx := float64(x) / float64(w)
			fy := float64(y) / float64(h)
			r := 0.5 + 0.5*math.Sin(fx*6.0)*math.Cos(fy*5.0)
			g := 0.5 + 0.5*math.Sin((fx+fy)*8.0)
			b := 0.5 + 0.5*math.Cos((fx-fy)*7.0)
			i := (y*w + x) * 4
			pix[i] = byte(b * 255)
			pix[i+1] = byte(g * 255)
			pix[i+2] = byte(r * 255)
			pix[i+3] = 255
		}
	}
	return pix
}

func whiteShot(w, h int) *capture.Screenshot {
	pix := make([]byte, w*h*4)
	for i := range pix {
		pix[i] = 255
	}
	return &capture.Screenshot{Pixels: pix, W: w, H: h}
}

func paste(dst *capture.Screenshot, src []byte, sw, sh, x0, y0 int) {
	for y := 0; y < sh; y++ {
		copy(dst.Pixels[((y0+y)*dst.W+x0)*4:((y0+y)*dst.W+x0+sw)*4],
			src[(y*sw)*4:(y+1)*sw*4])
	}
}

func TestFindObfuscatedMosaic(t *testing.T) {
	const iw, ih = 240, 160
	orig := smoothImage(iw, ih)
	obf, pw, ph := obfuscate.Obfuscate(orig, iw, ih, "key")
	shot := whiteShot(800, 600)
	const x0, y0 = 220, 180
	paste(shot, obf, pw, ph, x0, y0)

	dets := Find(shot)
	if len(dets) == 0 {
		t.Fatal("no mosaic detected")
	}
	want := Rect{X: x0, Y: y0, W: pw, H: ph}
	if dets[0].Rect != want {
		t.Fatalf("best detection = %+v, want %+v (all=%+v)", dets[0].Rect, want, dets)
	}
	t.Logf("detected ratio=%.2f boundary=%.1f interior=%.1f", dets[0].Ratio, dets[0].Boundary, dets[0].Interior)
}

func TestFindDoesNotFlagNormalImage(t *testing.T) {
	const iw, ih = 240, 160
	orig := smoothImage(iw, ih)
	shot := whiteShot(800, 600)
	paste(shot, orig, iw, ih, 220, 180)
	if dets := Find(shot); len(dets) != 0 {
		t.Fatalf("normal image was flagged: %+v", dets)
	}
}

func scaleImage(src []byte, sw, sh, dw, dh int) []byte {
	dst := make([]byte, dw*dh*4)
	sxS := float64(sw) / float64(dw)
	syS := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)*syS - 0.5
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
			fx := (float64(x)+0.5)*sxS - 0.5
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

func TestFindMultipleMosaics(t *testing.T) {
	const iw, ih = 480, 300
	orig := smoothImage(iw, ih)
	obf, pw, ph := obfuscate.Obfuscate(orig, iw, ih, "")
	shot := whiteShot(2560, 1440)
	positions := [][2]int{{100, 100}, {900, 400}, {1700, 700}}
	for _, p := range positions {
		paste(shot, obf, pw, ph, p[0], p[1])
	}
	dets := Find(shot)
	if len(dets) != len(positions) {
		t.Fatalf("got %d detections, want %d: %+v", len(dets), len(positions), dets)
	}
	for _, p := range positions {
		want := Rect{X: p[0], Y: p[1], W: pw, H: ph}
		found := false
		for _, d := range dets {
			if d.Rect == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing detection %+v in %+v", want, dets)
		}
	}
}

func TestFindIgnoresCanvasContainingMosaics(t *testing.T) {
	const iw, ih = 480, 300
	orig := smoothImage(iw, ih)
	obf, pw, ph := obfuscate.Obfuscate(orig, iw, ih, "")
	shot := whiteShot(1800, 600)
	paste(shot, obf, pw, ph, 100, 100)
	paste(shot, obf, pw, ph, 1100, 100)
	dets := Find(shot)
	if len(dets) != 2 {
		t.Fatalf("got %d detections, want 2: %+v", len(dets), dets)
	}
	for _, d := range dets {
		if d.Rect.W != pw || d.Rect.H != ph {
			t.Fatalf("unexpected detection rect %+v, want %dx%d", d.Rect, pw, ph)
		}
	}
}

func TestFindDarkFrameAroundLightImage(t *testing.T) {
	shot := whiteShot(2560, 1440)
	for i := 0; i < len(shot.Pixels); i += 4 {
		shot.Pixels[i] = 252
		shot.Pixels[i+1] = 252
		shot.Pixels[i+2] = 252
	}
	const wx, wy, ww, wh = 1324, 100, 1206, 1092
	for y := wy; y < wy+wh; y++ {
		for x := wx; x < wx+ww; x++ {
			i := (y*shot.W + x) * 4
			shot.Pixels[i] = 36
			shot.Pixels[i+1] = 36
			shot.Pixels[i+2] = 36
		}
	}
	orig := smoothImage(1200, 800)
	for i := 0; i < len(orig); i += 4 {
		orig[i] = byte(180 + int(orig[i])/4)
		orig[i+1] = byte(180 + int(orig[i+1])/4)
		orig[i+2] = byte(180 + int(orig[i+2])/4)
	}
	obf, pw, ph := obfuscate.Obfuscate(orig, 1200, 800, "")
	const sw, sh = 804, 536
	scaled := scaleImage(obf, pw, ph, sw, sh)
	ix := wx + (ww-sw)/2
	iy := wy + (wh-sh)/2
	paste(shot, scaled, sw, sh, ix, iy)

	dets := Find(shot)
	want := Rect{X: ix, Y: iy, W: sw, H: sh}
	found := false
	for _, d := range dets {
		if d.Rect == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("inner image %+v not detected; got %+v", want, dets)
	}
}

func TestFindSmallMosaic(t *testing.T) {
	const iw, ih = 480, 300
	orig := smoothImage(iw, ih)
	obf, pw, ph := obfuscate.Obfuscate(orig, iw, ih, "")
	for _, f := range []float64{0.3, 0.2, 0.15} {
		sw := int(math.Round(float64(pw) * f))
		sh := int(math.Round(float64(ph) * f))
		scaled := scaleImage(obf, pw, ph, sw, sh)
		shot := whiteShot(800, 500)
		paste(shot, scaled, sw, sh, 100, 120)
		dets := Find(shot)
		want := Rect{X: 100, Y: 120, W: sw, H: sh}
		found := false
		for _, d := range dets {
			if d.Rect == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("scale %.2f (%dx%d) not detected; got %+v", f, sw, sh, dets)
		}
	}
}

func TestFindObfuscatedOnDarkBackground(t *testing.T) {
	const iw, ih = 240, 160
	orig := smoothImage(iw, ih)
	obf, pw, ph := obfuscate.Obfuscate(orig, iw, ih, "")
	shot := whiteShot(800, 600)
	for i := 0; i < len(shot.Pixels); i += 4 {
		shot.Pixels[i] = 14
		shot.Pixels[i+1] = 14
		shot.Pixels[i+2] = 14
	}
	paste(shot, obf, pw, ph, 220, 180)
	dets := Find(shot)
	if len(dets) == 0 || dets[0].Rect != (Rect{X: 220, Y: 180, W: pw, H: ph}) {
		t.Fatalf("dark background detection failed: %+v", dets)
	}
}
