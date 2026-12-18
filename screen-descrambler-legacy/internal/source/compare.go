package source

import "math"

// BlockGrid is the resolution of the coarse colour signature used to compare
// candidate source images with a screen crop.
const BlockGrid = 16

// BlockSignature is a coarse BlockGrid x BlockGrid RGB average of an image.
// It is cheap to keep cached and lets repeated probes reject unrelated files
// without decoding them again.
type BlockSignature struct {
	vals [BlockGrid * BlockGrid * 3]float32
}

// ComputeBlockSignature builds the coarse signature of a BGRA image.
func ComputeBlockSignature(pix []byte, w, h int) BlockSignature {
	var sig BlockSignature
	for i := range sig.vals {
		sig.vals[i] = -1
	}
	if w <= 0 || h <= 0 || len(pix) < w*h*4 {
		return sig
	}
	for gy := 0; gy < BlockGrid; gy++ {
		y0, y1 := gy*h/BlockGrid, (gy+1)*h/BlockGrid
		if y1 <= y0 {
			continue
		}
		for gx := 0; gx < BlockGrid; gx++ {
			x0, x1 := gx*w/BlockGrid, (gx+1)*w/BlockGrid
			if x1 <= x0 {
				continue
			}
			r, g, b, n := blockMean(pix, w, x0, x1, y0, y1)
			if n == 0 {
				continue
			}
			i := (gy*BlockGrid + gx) * 3
			sig.vals[i] = float32(r)
			sig.vals[i+1] = float32(g)
			sig.vals[i+2] = float32(b)
		}
	}
	return sig
}

// Diff returns the mean absolute per-channel difference between two
// signatures.
func (s BlockSignature) Diff(o BlockSignature) float64 {
	var sum, count float64
	for i := 0; i < len(s.vals); i += 3 {
		if s.vals[i] < 0 || o.vals[i] < 0 {
			continue
		}
		sum += math.Abs(float64(s.vals[i]-o.vals[i])) +
			math.Abs(float64(s.vals[i+1]-o.vals[i+1])) +
			math.Abs(float64(s.vals[i+2]-o.vals[i+2]))
		count += 3
	}
	if count == 0 {
		return math.Inf(1)
	}
	return sum / count
}

// BlockDiff compares two BGRA images by the mean absolute per-channel
// difference of their grid x grid block averages. It tolerates resampling,
// scaling and lossy compression, which makes it suitable for checking whether
// an image file is the one currently shown in a candidate rectangle.
func BlockDiff(a []byte, aw, ah int, b []byte, bw, bh int) float64 {
	if aw <= 0 || ah <= 0 || bw <= 0 || bh <= 0 ||
		len(a) < aw*ah*4 || len(b) < bw*bh*4 {
		return math.Inf(1)
	}
	return ComputeBlockSignature(a, aw, ah).Diff(ComputeBlockSignature(b, bw, bh))
}

// blockMean averages a block, sampling at most blockSample x blockSample
// pixels. Candidate photos can be tens of megapixels; reading every pixel of
// both images just to obtain a 16x16 comparison grid dominated the source
// probe, while the coarse averages barely change for a bounded sample.
const blockSample = 16

func blockMean(pix []byte, w, x0, x1, y0, y1 int) (r, g, b, n float64) {
	bw, bh := x1-x0, y1-y0
	if bw <= 0 || bh <= 0 {
		return 0, 0, 0, 0
	}
	sx := (bw + blockSample - 1) / blockSample
	sy := (bh + blockSample - 1) / blockSample
	if sx < 1 {
		sx = 1
	}
	if sy < 1 {
		sy = 1
	}
	var sr, sg, sb, sn float64
	for y := y0; y < y1; y += sy {
		row := y * w * 4
		for x := x0; x < x1; x += sx {
			i := row + x*4
			sb += float64(pix[i])
			sg += float64(pix[i+1])
			sr += float64(pix[i+2])
			sn++
		}
	}
	if sn == 0 {
		return 0, 0, 0, 0
	}
	return sr / sn, sg / sn, sb / sn, sn
}
