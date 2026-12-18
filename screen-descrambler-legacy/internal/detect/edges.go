package detect

import (
	"sort"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/config"
)

// Background-independent fallback parameters. These are used only after all
// colour-based background passes failed, to locate a rectangular image on a
// patterned, gradient or otherwise multicoloured backdrop.
const (
	edgeStrengthThreshold = 24   // sum of absolute BGR differences for an edge pixel
	edgeGapMax            = 2    // weak pixels tolerated inside a horizontal border run
	edgeMinDensity        = 0.5  // minimum share of strong edge pixels in a run
	edgeSideThreshold     = 14.0 // average vertical edge strength along a side
	edgeSpanTolerance     = 8    // allowed difference between top/bottom edge spans
	edgeContinuationRun   = 4    // rows of continuing side edge that mark a grid line
	maxEdgeSegments       = 400  // strongest horizontal border runs kept for pairing
	maxEdgeCandidates     = 40   // rectangles passed to the Hilbert fingerprint test
)

type horizontalSegment struct {
	y      int
	x0, x1 int // x1 is exclusive
	energy float64
}

func pixelEdge(pix []byte, i, j int) int {
	return absInt(int(pix[i])-int(pix[j])) +
		absInt(int(pix[i+1])-int(pix[j+1])) +
		absInt(int(pix[i+2])-int(pix[j+2]))
}

// findEdgeCandidates looks for axis-aligned rectangular objects by finding
// long horizontal edge runs, pairing possible top/bottom edges, and requiring
// vertical edges along the two sides. It is deliberately independent of any
// background colour.
func findEdgeCandidates(shot *capture.Screenshot, cfg config.Config) []candidate {
	w, h := shot.W, shot.H
	if w < 4 || h < 4 {
		return nil
	}
	minW, minH := cfg.MinImageWidth, cfg.MinImageHeight
	if minW < 4 {
		minW = 4
	}
	if minH < 4 {
		minH = 4
	}
	minLine := minW
	if minLine < 16 {
		minLine = 16
	}
	stride := w * 4
	pix := shot.Pixels

	// vpref[y*w+x] is the cumulative vertical-edge strength at the boundary
	// between columns x-1 and x, over rows 0..y-1.
	vpref := make([]uint32, (h+1)*w)
	for y := 0; y < h; y++ {
		row := y * stride
		prevRow := y * w
		curRow := (y + 1) * w
		// x == 0 has no left neighbour.
		vpref[curRow] = vpref[prevRow]
		for x := 1; x < w; x++ {
			i := row + x*4
			d := pixelEdge(pix, i, i-4)
			vpref[curRow+x] = vpref[prevRow+x] + uint32(d)
		}
	}

	// Find horizontal border runs on every row boundary.
	segs := make([]horizontalSegment, 0, 256)
	for y := 1; y < h; y++ {
		row := y * stride
		above := row - stride
		runStart := -1
		lastStrong := -1
		strongCount := 0
		var energy uint64
		finish := func() {
			if runStart < 0 {
				return
			}
			end := lastStrong + 1
			length := end - runStart
			if length >= minLine && strongCount >= int(float64(length)*edgeMinDensity) {
				segs = append(segs, horizontalSegment{y: y, x0: runStart, x1: end, energy: float64(energy)})
			}
			runStart = -1
			lastStrong = -1
			strongCount = 0
			energy = 0
		}
		for x := 0; x < w; x++ {
			i := row + x*4
			j := above + x*4
			d := pixelEdge(pix, i, j)
			if d > edgeStrengthThreshold {
				if runStart < 0 {
					runStart = x
				}
				strongCount++
				energy += uint64(d)
				lastStrong = x
			} else if runStart >= 0 && x-lastStrong > edgeGapMax {
				finish()
			}
		}
		finish()

		// Keep memory and pair count bounded on very noisy screens.
		if len(segs) > 4*maxEdgeSegments {
			sort.Slice(segs, func(i, j int) bool {
				return segmentLess(segs[i], segs[j])
			})
			segs = segs[:maxEdgeSegments]
		}
	}
	if len(segs) == 0 {
		return nil
	}
	sort.Slice(segs, func(i, j int) bool {
		return segmentLess(segs[i], segs[j])
	})
	if len(segs) > maxEdgeSegments {
		segs = segs[:maxEdgeSegments]
	}

	// A rectangle border stops at its corners. Background grid lines continue
	// above/below the candidate and would otherwise generate many false
	// rectangles in patterned areas. Only a short window outside the candidate
	// is inspected, which is enough to detect a four-pixel continuation.
	verticalContinues := func(x, start, step int) bool {
		run := 0
		for n := 0; n < 2*edgeContinuationRun; n++ {
			yy := start + n*step
			if yy < 0 || yy >= h {
				break
			}
			i := yy*stride + x*4
			d := pixelEdge(pix, i, i-4)
			if d > edgeStrengthThreshold {
				run++
				if run >= edgeContinuationRun {
					return true
				}
			} else {
				run = 0
			}
		}
		return false
	}

	type scoredRect struct {
		rect  Rect
		score float64
	}
	found := make(map[Rect]float64)
	for i := 0; i < len(segs); i++ {
		a := segs[i]
		for j := i + 1; j < len(segs); j++ {
			b := segs[j]
			yTop, yBottom := a.y, b.y
			if yTop > yBottom {
				yTop, yBottom = yBottom, yTop
			}
			height := yBottom - yTop
			if height < minH {
				continue
			}
			x0, x1 := a.x0, a.x1
			if b.x0 > x0 {
				x0 = b.x0
			}
			if b.x1 < x1 {
				x1 = b.x1
			}
			width := x1 - x0
			if width < minW || x0 <= 0 || x1 >= w {
				continue
			}
			// Top and bottom edges of the same object have nearly the same
			// horizontal span. This rejects pairings of an object edge with a
			// longer background grid line.
			if absInt(a.x0-b.x0) > edgeSpanTolerance || absInt(a.x1-b.x1) > edgeSpanTolerance {
				continue
			}
			topBase := yTop * w
			bottomBase := yBottom * w
			left := int64(vpref[bottomBase+x0] - vpref[topBase+x0])
			right := int64(vpref[bottomBase+x1] - vpref[topBase+x1])
			hf := float64(height)
			if float64(left)/hf < edgeSideThreshold || float64(right)/hf < edgeSideThreshold {
				continue
			}
			if verticalContinues(x0, yTop-1, -1) || verticalContinues(x0, yBottom, 1) ||
				verticalContinues(x1, yTop-1, -1) || verticalContinues(x1, yBottom, 1) {
				continue
			}
			score := a.energy + b.energy + float64(left+right)
			rect := Rect{X: x0, Y: yTop, W: width, H: height}
			if old, ok := found[rect]; !ok || score > old {
				found[rect] = score
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	rects := make([]scoredRect, 0, len(found))
	for r, s := range found {
		rects = append(rects, scoredRect{rect: r, score: s})
	}
	sort.Slice(rects, func(i, j int) bool {
		if rects[i].score != rects[j].score {
			return rects[i].score > rects[j].score
		}
		ri, rj := rects[i].rect, rects[j].rect
		if ri.Y != rj.Y {
			return ri.Y < rj.Y
		}
		if ri.X != rj.X {
			return ri.X < rj.X
		}
		if ri.W != rj.W {
			return ri.W < rj.W
		}
		return ri.H < rj.H
	})
	if len(rects) > maxEdgeCandidates {
		rects = rects[:maxEdgeCandidates]
	}
	out := make([]candidate, len(rects))
	for i, r := range rects {
		out[i] = candidate{rect: r.rect}
	}
	return out
}

func segmentLess(a, b horizontalSegment) bool {
	if a.energy != b.energy {
		return a.energy > b.energy
	}
	return a.x1-a.x0 > b.x1-b.x0
}
