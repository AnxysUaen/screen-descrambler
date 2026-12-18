package decrypt

import (
	"math"
	"sort"
)

const (
	// maxCandidatePixels guards against absurd memory/time use when a
	// candidate scale factor is applied to a large displayed image.
	maxCandidatePixels = 12_000_000
	maxCandidateDim    = 16384

	// If unscrambling at the displayed size already clearly reduces the 2D
	// total variation, the image is most likely shown at native size and the
	// expensive scale search can be skipped.
	nativeTVFactor = 0.85
)

// Approx unscrambles src (BGRA, width x height) and tries to compensate for
// the image being displayed smaller than its original size.
//
// The page's permutation is defined on the original pixel grid; when a browser
// displays the encrypted image as a thumbnail, the curve structure is only
// approximately preserved at the smaller grid. Still, unscrambling at the
// displayed grid already restores a recognisable approximation. In addition,
// this function tries a few candidate original/display ratios (factors), e.g.
// 2.0 for a half-size thumbnail, and returns the candidate whose result has
// the lowest 2D total variation (the smoothest, least scrambled image).
//
// The returned buffer is always at width x height. scale is the winning
// original/display ratio, tv is the resulting total variation.
func Approx(src []byte, width, height, rounds int, factors []float64) (out []byte, scale float64, tv float64) {
	if width <= 0 || height <= 0 || len(src) < width*height*4 {
		out = Unscramble(src, width, height, rounds)
		return out, 1.0, totalVariation(out, width, height)
	}

	inputTV := totalVariation(src, width, height)
	native := Unscramble(src, width, height, rounds)
	nativeTV := totalVariation(native, width, height)

	best := native
	bestTV := nativeTV
	bestFactor := 1.0

	// Native-size images decrypt to a much smoother image; skip the candidate
	// search in that common case.
	if inputTV == 0 || nativeTV <= inputTV*nativeTVFactor {
		return best, bestFactor, bestTV
	}

	cands := candidateFactors(factors)
	seen := make(map[[2]int]bool, len(cands))
	for _, k := range cands {
		if k <= 1.0 {
			continue
		}
		sw := int(math.Round(float64(width) * k))
		sh := int(math.Round(float64(height) * k))
		if sw <= width && sh <= height {
			continue
		}
		if sw < 2 || sh < 2 || sw > maxCandidateDim || sh > maxCandidateDim {
			continue
		}
		if int64(sw)*int64(sh) > maxCandidatePixels {
			continue
		}
		key := [2]int{sw, sh}
		if seen[key] {
			continue
		}
		seen[key] = true

		up := resizeBilinear(src, width, height, sw, sh)
		high := Unscramble(up, sw, sh, rounds)
		cand := resizeArea(high, sw, sh, width, height)
		ctv := totalVariation(cand, width, height)
		if ctv < bestTV {
			best = cand
			bestTV = ctv
			bestFactor = k
		}
	}
	return best, bestFactor, bestTV
}

// candidateFactors returns 1.0 followed by the valid, deduplicated,
// sorted extra factors.
func candidateFactors(in []float64) []float64 {
	out := []float64{1.0}
	seen := map[int]bool{1000: true}
	var extra []float64
	for _, v := range in {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 1.0 || v > 4.0 {
			continue
		}
		key := int(math.Round(v * 1000))
		if key <= 1000 || seen[key] {
			continue
		}
		seen[key] = true
		extra = append(extra, float64(key)/1000)
	}
	sort.Float64s(extra)
	out = append(out, extra...)
	if len(out) > 9 {
		out = out[:9]
	}
	return out
}

// totalVariation returns the average per-channel absolute difference between
// 2D-neighbouring pixels. Lower means a smoother image.
func totalVariation(pix []byte, w, h int) float64 {
	if w < 2 || h < 2 {
		return 0
	}
	stride := w * 4
	var sum uint64
	var n uint64
	for y := 0; y < h; y++ {
		row := y * stride
		for x := 0; x < w-1; x++ {
			i := row + x*4
			sum += uint64(absByteDiff(pix[i], pix[i+4]) +
				absByteDiff(pix[i+1], pix[i+5]) +
				absByteDiff(pix[i+2], pix[i+6]))
			n++
		}
		if y < h-1 {
			next := row + stride
			for x := 0; x < w; x++ {
				i := row + x*4
				sum += uint64(absByteDiff(pix[i], pix[next+x*4]) +
					absByteDiff(pix[i+1], pix[next+x*4+1]) +
					absByteDiff(pix[i+2], pix[next+x*4+2]))
				n++
			}
		}
	}
	if n == 0 {
		return 0
	}
	return float64(sum) / float64(n*3)
}

func absByteDiff(a, b byte) int {
	return absInt(int(a) - int(b))
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampByte(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v + 0.5)
}

// Resize scales a BGRA image to dw x dh. Shrinking uses area averaging and
// enlarging uses bilinear interpolation. Alpha is forced to 255.
func Resize(src []byte, sw, sh, dw, dh int) []byte {
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 || len(src) < sw*sh*4 {
		return nil
	}
	if dw <= sw && dh <= sh {
		return resizeArea(src, sw, sh, dw, dh)
	}
	return resizeBilinear(src, sw, sh, dw, dh)
}

// resizeBilinear scales src (BGRA) to dw x dh using bilinear interpolation.
// It is intended for upsampling (dw >= sw, dh >= sh) but also works otherwise.
func resizeBilinear(src []byte, sw, sh, dw, dh int) []byte {
	dst := make([]byte, dw*dh*4)
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return dst
	}
	if sw == dw && sh == dh {
		copy(dst, src)
		for i := 3; i < len(dst); i += 4 {
			dst[i] = 255
		}
		return dst
	}
	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)*scaleY - 0.5
		y0 := int(math.Floor(fy))
		wy := fy - float64(y0)
		if fy < 0 {
			y0 = 0
			wy = 0
		}
		if y0 >= sh-1 {
			y0 = sh - 1
			wy = 0
		}
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		row0 := y0 * sw * 4
		row1 := y1 * sw * 4
		outRow := y * dw * 4
		for x := 0; x < dw; x++ {
			fx := (float64(x)+0.5)*scaleX - 0.5
			x0 := int(math.Floor(fx))
			wx := fx - float64(x0)
			if fx < 0 {
				x0 = 0
				wx = 0
			}
			if x0 >= sw-1 {
				x0 = sw - 1
				wx = 0
			}
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			i00 := row0 + x0*4
			i01 := row0 + x1*4
			i10 := row1 + x0*4
			i11 := row1 + x1*4
			o := outRow + x*4
			w00 := (1 - wx) * (1 - wy)
			w01 := wx * (1 - wy)
			w10 := (1 - wx) * wy
			w11 := wx * wy
			for c := 0; c < 3; c++ {
				v := float64(src[i00+c])*w00 + float64(src[i01+c])*w01 +
					float64(src[i10+c])*w10 + float64(src[i11+c])*w11
				dst[o+c] = clampByte(v)
			}
			dst[o+3] = 255
		}
	}
	return dst
}

// resizeArea scales src (BGRA) down to dw x dh using exact area averaging. The
// source is assumed to be at least as large as the destination. This avoids
// aliasing when the candidate original grid is larger than the screen grid.
func resizeArea(src []byte, sw, sh, dw, dh int) []byte {
	dst := make([]byte, dw*dh*4)
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return dst
	}
	if sw == dw && sh == dh {
		copy(dst, src)
		for i := 3; i < len(dst); i += 4 {
			dst[i] = 255
		}
		return dst
	}
	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)
	for dy := 0; dy < dh; dy++ {
		y0 := float64(dy) * scaleY
		y1 := y0 + scaleY
		iy0 := int(math.Floor(y0))
		iy1 := int(math.Ceil(y1))
		if iy0 < 0 {
			iy0 = 0
		}
		if iy1 > sh {
			iy1 = sh
		}
		outRow := dy * dw * 4
		for dx := 0; dx < dw; dx++ {
			x0 := float64(dx) * scaleX
			x1 := x0 + scaleX
			ix0 := int(math.Floor(x0))
			ix1 := int(math.Ceil(x1))
			if ix0 < 0 {
				ix0 = 0
			}
			if ix1 > sw {
				ix1 = sw
			}
			var sum [3]float64
			total := 0.0
			for iy := iy0; iy < iy1; iy++ {
				oy0 := math.Max(y0, float64(iy))
				oy1 := math.Min(y1, float64(iy+1))
				if oy1 <= oy0 {
					continue
				}
				wyy := oy1 - oy0
				row := iy * sw * 4
				for ix := ix0; ix < ix1; ix++ {
					ox0 := math.Max(x0, float64(ix))
					ox1 := math.Min(x1, float64(ix+1))
					if ox1 <= ox0 {
						continue
					}
					wt := (ox1 - ox0) * wyy
					i := row + ix*4
					sum[0] += float64(src[i]) * wt
					sum[1] += float64(src[i+1]) * wt
					sum[2] += float64(src[i+2]) * wt
					total += wt
				}
			}
			o := outRow + dx*4
			if total > 0 {
				dst[o] = clampByte(sum[0] / total)
				dst[o+1] = clampByte(sum[1] / total)
				dst[o+2] = clampByte(sum[2] / total)
			}
			dst[o+3] = 255
		}
	}
	return dst
}
