package obfuscate

// SeamScore evaluates how strongly pixels jump across the normalized tile
// grid of a candidate rectangle relative to pixel differences inside tiles.
//
// A scrambled block mosaic has unrelated content on both sides of every grid
// line, so ratio = boundary / interior is well above 1; a normal image is
// around 1. The grid depends only on the rectangle's width/height ratio, so
// the check is scale-independent.
func SeamScore(pix []byte, stride, x0, y0, w, h int) (ratio, boundary, interior float64) {
	ratio, boundary, interior, _ = SeamScoreDetailed(pix, stride, x0, y0, w, h)
	return ratio, boundary, interior
}

// SeamScoreGrid is SeamScore with an explicit tile grid.
func SeamScoreGrid(pix []byte, stride, x0, y0, w, h, nx, ny int) (ratio, boundary, interior float64) {
	ratio, boundary, interior, _ = SeamScoreGridDetailed(pix, stride, x0, y0, w, h, nx, ny)
	return ratio, boundary, interior
}

// boundaryStrongDiff is the per-pixel BGR absolute difference counted as a
// strong tile seam sample.
const boundaryStrongDiff = 16

// SeamScoreDetailed also returns the fraction of boundary samples with a
// colour jump at least boundaryStrongDiff. A real mosaic has strong jumps along
// most tile boundaries, whereas a smooth window frame that merely contains a
// mosaic only has a few samples crossing the picture edge.
func SeamScoreDetailed(pix []byte, stride, x0, y0, w, h int) (ratio, boundary, interior, strong float64) {
	nx, ny := GridDims(w, h)
	return SeamScoreGridDetailed(pix, stride, x0, y0, w, h, nx, ny)
}

// SeamScoreGridDetailed is SeamScoreDetailed with an explicit tile grid.
func SeamScoreGridDetailed(pix []byte, stride, x0, y0, w, h, nx, ny int) (ratio, boundary, interior, strong float64) {
	if w < 8 || h < 8 || nx < 1 || ny < 1 || stride < w*4 {
		return 0, 0, 0, 0
	}
	if x0 < 0 || y0 < 0 || x0+w > stride/4 {
		return 0, 0, 0, 0
	}
	if (y0+h)*stride > len(pix) {
		return 0, 0, 0, 0
	}
	if nx < 2 && ny < 2 {
		return 0, 0, 0, 0
	}

	xb := tileBounds(w, nx)
	yb := tileBounds(h, ny)

	// For every boundary pair compare the colour jump across the tile boundary
	// with the local pixel-to-pixel jump just inside each side of the tile.
	// The local reference makes the metric independent of image contrast,
	// smooth gradients and uniform scaling.
	var bSum, iSum, bN, iN, bStrong uint64
	stepY := h / 200
	if stepY < 1 {
		stepY = 1
	}
	for i := 1; i < nx; i++ {
		off := xb[i]
		if off < 2 || off > w-2 {
			continue
		}
		x := x0 + off
		for y := y0; y < y0+h; y += stepY {
			j := y*stride + x*4
			d := bgrDiff(pix, j-4, j)
			bSum += uint64(d)
			bN++
			if d >= boundaryStrongDiff {
				bStrong++
			}
			iSum += uint64(bgrDiff(pix, j-8, j-4))
			iSum += uint64(bgrDiff(pix, j, j+4))
			iN += 2
		}
	}
	stepX := w / 200
	if stepX < 1 {
		stepX = 1
	}
	for j := 1; j < ny; j++ {
		off := yb[j]
		if off < 2 || off > h-2 {
			continue
		}
		y := y0 + off
		for x := x0; x < x0+w; x += stepX {
			i := y*stride + x*4
			d := bgrDiff(pix, i-stride, i)
			bSum += uint64(d)
			bN++
			if d >= boundaryStrongDiff {
				bStrong++
			}
			iSum += uint64(bgrDiff(pix, i-2*stride, i-stride))
			iSum += uint64(bgrDiff(pix, i, i+stride))
			iN += 2
		}
	}

	if bN == 0 {
		return 0, 0, 0, 0
	}
	boundary = float64(bSum) / float64(bN)
	strong = float64(bStrong) / float64(bN)
	if iN == 0 {
		return 0, boundary, 0, strong
	}
	interior = float64(iSum) / float64(iN)
	if interior < 1 {
		interior = 1
	}
	ratio = boundary / interior
	return ratio, boundary, interior, strong
}

func bgrDiff(pix []byte, i, j int) int {
	d := int(pix[i]) - int(pix[j])
	if d < 0 {
		d = -d
	}
	d2 := int(pix[i+1]) - int(pix[j+1])
	if d2 < 0 {
		d2 = -d2
	}
	d3 := int(pix[i+2]) - int(pix[j+2])
	if d3 < 0 {
		d3 = -d3
	}
	return d + d2 + d3
}
