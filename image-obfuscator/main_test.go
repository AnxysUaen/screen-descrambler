//go:build windows

package main

import (
	"math"
	"testing"

	"image-obfuscator/internal/capture"
	"image-obfuscator/internal/locate"
	"image-obfuscator/internal/obfuscate"
)

func makeImage(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx := float64(x) / float64(w)
			fy := float64(y) / float64(h)
			r := 0.5 + 0.5*math.Sin(fx*7.0)*math.Cos(fy*6.0)
			g := 0.5 + 0.5*math.Sin((fx+fy)*9.0)
			b := 0.5 + 0.5*math.Cos((fx-fy)*8.0)
			if fx > 0.2 && fx < 0.7 && fy > 0.3 && fy < 0.6 {
				r, g, b = 0.9, 0.15, 0.2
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

func scaleBilinear(src []byte, sw, sh, dw, dh int) []byte {
	dst := make([]byte, dw*dh*4)
	sxScale := float64(sw) / float64(dw)
	syScale := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)*syScale - 0.5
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
			fx := (float64(x)+0.5)*sxScale - 0.5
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

func TestLivePipelineScaledInPlace(t *testing.T) {
	const w, h = 480, 300
	const scale = 0.72
	orig := makeImage(w, h)
	obf, pw, ph := obfuscate.Obfuscate(orig, w, h, "k")
	dw := int(math.Round(float64(pw) * scale))
	dh := int(math.Round(float64(ph) * scale))
	scaled := scaleBilinear(obf, pw, ph, dw, dh)

	shot := &capture.Screenshot{W: 900, H: 600, Pixels: make([]byte, 900*600*4)}
	for i := range shot.Pixels {
		shot.Pixels[i] = 255
	}
	const x0, y0 = 140, 110
	for y := 0; y < dh; y++ {
		copy(shot.Pixels[((y0+y)*shot.W+x0)*4:((y0+y)*shot.W+x0+dw)*4], scaled[y*dw*4:(y+1)*dw*4])
	}

	dets := locate.Find(shot)
	if len(dets) == 0 {
		t.Fatal("scaled mosaic not detected")
	}
	d := dets[0]
	wantRect := locate.Rect{X: x0, Y: y0, W: dw, H: dh}
	if d.Rect != wantRect {
		t.Fatalf("detected rect %+v, want %+v", d.Rect, wantRect)
	}
	crop := shot.Crop(d.Rect.X, d.Rect.Y, d.Rect.W, d.Rect.H)
	nx, ny := obfuscate.GridDims(d.Rect.W, d.Rect.H)
	var dec []byte
	best := math.Inf(1)
	for _, candNy := range []int{ny - 1, ny, ny + 1} {
		if candNy < 1 {
			continue
		}
		cand := obfuscate.DescrambleGrid(crop, d.Rect.W, d.Rect.H, "k", nx, candNy)
		r, _, _ := obfuscate.SeamScore(cand, d.Rect.W*4, 0, 0, d.Rect.W, d.Rect.H)
		if r < best {
			best, dec = r, cand
		}
	}
	if len(dec) != dw*dh*4 {
		t.Fatalf("decoded overlay size %d, want %d", len(dec), dw*dh*4)
	}
	if best > verifyRatioMax {
		t.Fatalf("verification ratio %.2f exceeds %.2f", best, verifyRatioMax)
	}
}
