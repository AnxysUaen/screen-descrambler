package source

import "math"

// BlockDiff compares two BGRA images by the mean absolute per-channel
// difference of their grid x grid block averages. It tolerates resampling,
// scaling and lossy compression, which makes it suitable for checking whether
// an image file is the one currently shown in a candidate rectangle.
func BlockDiff(a []byte, aw, ah int, b []byte, bw, bh int) float64 {
	const grid = 16
	if aw <= 0 || ah <= 0 || bw <= 0 || bh <= 0 ||
		len(a) < aw*ah*4 || len(b) < bw*bh*4 {
		return math.Inf(1)
	}
	var sum, count float64
	for gy := 0; gy < grid; gy++ {
		ay0, ay1 := gy*ah/grid, (gy+1)*ah/grid
		by0, by1 := gy*bh/grid, (gy+1)*bh/grid
		if ay1 <= ay0 || by1 <= by0 {
			continue
		}
		for gx := 0; gx < grid; gx++ {
			ax0, ax1 := gx*aw/grid, (gx+1)*aw/grid
			bx0, bx1 := gx*bw/grid, (gx+1)*bw/grid
			if ax1 <= ax0 || bx1 <= bx0 {
				continue
			}
			ar, ag, ab, an := blockMean(a, aw, ax0, ax1, ay0, ay1)
			br, bg, bb, bn := blockMean(b, bw, bx0, bx1, by0, by1)
			if an == 0 || bn == 0 {
				continue
			}
			sum += math.Abs(ar-br) + math.Abs(ag-bg) + math.Abs(ab-bb)
			count += 3
		}
	}
	if count == 0 {
		return math.Inf(1)
	}
	return sum / count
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
