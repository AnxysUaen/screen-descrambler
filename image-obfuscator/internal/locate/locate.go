// Package locate finds rectangular obfuscated mosaics on a screen capture.
//
// It segments non-background connected components for a few likely background
// colours, then tests each bounding box with the scale-independent tile-grid
// seam fingerprint from the obfuscate package.
package locate

import (
	"sort"

	"image-obfuscator/internal/capture"
	"image-obfuscator/internal/obfuscate"
)

type Rect struct {
	X, Y, W, H int
}

type Detection struct {
	Rect               Rect
	Ratio              float64
	Boundary, Interior float64
	Strong             float64
}

const (
	minW = 32
	minH = 32
	// maxCandidatesPerBackground bounds how many components are scored.
	maxCandidatesPerBackground = 8
	// bgTol is the allowed sum of absolute RGB channel differences from the
	// background colour.
	bgTol = 24
	// seamRatioThreshold / seamBoundaryThreshold accept a rectangle as an
	// obfuscated mosaic. Normal images have a ratio near 1.
	seamRatioThreshold    = 1.35
	seamBoundaryThreshold = 8.0
	// seamStrongThreshold rejects smooth containers (for example a dark
	// viewer frame or a white canvas that encloses mosaics): only a minority
	// of their boundary samples are strong jumps, while a real mosaic has
	// strong jumps along nearly all of its tile boundaries.
	seamStrongThreshold   = 0.45
	minFillRatio          = 0.15
	minBackgroundCoverage = 0.001
	// maxRefinements bounds the second-pass border-colour segmentation.
	maxRefinements    = 8
	minBorderCoverage = 0.35
)

type bgColor struct {
	r, g, b byte
}

func colorDistance(a, b bgColor) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.r)-int(b.r)) + abs(int(a.g)-int(b.g)) + abs(int(a.b)-int(b.b))
}

// Find returns accepted mosaic candidates, best seam contrast first.
func Find(shot *capture.Screenshot) []Detection {
	if shot == nil || shot.W <= 0 || shot.H <= 0 || len(shot.Pixels) < shot.W*shot.H*4 {
		return nil
	}
	cands := make([]Rect, 0, 32)
	seen := make(map[Rect]bool)
	add := func(r Rect) {
		if r.X < 0 || r.Y < 0 || r.W < minW || r.H < minH ||
			r.X+r.W > shot.W || r.Y+r.H > shot.H {
			return
		}
		if seen[r] {
			return
		}
		seen[r] = true
		cands = append(cands, r)
	}
	for _, c := range sampleBackgrounds(shot) {
		for _, r := range components(shot, c) {
			add(r)
		}
	}
	// A mosaic filling the whole screen has no background to segment against.
	add(Rect{X: 0, Y: 0, W: shot.W, H: shot.H})

	// A viewer window with a dark frame around a mostly light picture merges
	// with the light desktop/editor background in the first pass: only the
	// surrounding frame ring is found. Segment each large candidate again
	// using its own border colour to recover the inner picture rectangle.
	// The same handles multiple viewer windows on screen.
	base := append([]Rect(nil), cands...)
	refined := 0
	fullArea := int64(shot.W) * int64(shot.H)
	for _, r := range base {
		if refined >= maxRefinements {
			break
		}
		area := int64(r.W) * int64(r.H)
		if area >= fullArea*4/5 || r.W < minW*2 || r.H < minH*2 {
			continue
		}
		refined++
		for _, sub := range refineRect(shot, r) {
			add(sub)
		}
	}

	var dets []Detection
	for _, r := range cands {
		ratio, boundary, interior, strong := obfuscate.SeamScoreDetailed(shot.Pixels, shot.W*4, r.X, r.Y, r.W, r.H)
		if ratio >= seamRatioThreshold && boundary >= seamBoundaryThreshold && strong >= seamStrongThreshold {
			dets = append(dets, Detection{Rect: r, Ratio: ratio, Boundary: boundary, Interior: interior, Strong: strong})
		}
	}
	sort.SliceStable(dets, func(i, j int) bool {
		if dets[i].Ratio != dets[j].Ratio {
			return dets[i].Ratio > dets[j].Ratio
		}
		ai := dets[i].Rect.W * dets[i].Rect.H
		aj := dets[j].Rect.W * dets[j].Rect.H
		if ai != aj {
			return ai > aj
		}
		return dets[i].Rect.Y < dets[j].Rect.Y
	})
	// A window-frame candidate can also pass the seam fingerprint when it
	// contains a mosaic. Keep the better-scoring inner rectangle and drop
	// candidates that heavily overlap an already accepted one.
	kept := dets[:0]
	for _, d := range dets {
		dup := false
		for _, k := range kept {
			if overlaps(d.Rect, k.Rect) {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, d)
		}
	}
	return kept
}

func overlaps(a, b Rect) bool {
	x0 := a.X
	if b.X > x0 {
		x0 = b.X
	}
	y0 := a.Y
	if b.Y > y0 {
		y0 = b.Y
	}
	x1 := a.X + a.W
	if b.X+b.W < x1 {
		x1 = b.X + b.W
	}
	y1 := a.Y + a.H
	if b.Y+b.H < y1 {
		y1 = b.Y + b.H
	}
	if x1 <= x0 || y1 <= y0 {
		return false
	}
	inter := int64(x1-x0) * int64(y1-y0)
	areaA := int64(a.W) * int64(a.H)
	areaB := int64(b.W) * int64(b.H)
	minArea := areaA
	if areaB < minArea {
		minArea = areaB
	}
	return inter*2 >= minArea
}

func sampleBackgrounds(shot *capture.Screenshot) []bgColor {
	const bins = 1 << 15
	hist := make([]uint32, bins)
	var total uint64
	for y := 0; y < shot.H; y += 4 {
		row := y * shot.W * 4
		for x := 0; x < shot.W; x += 4 {
			i := row + x*4
			b := shot.Pixels[i]
			g := shot.Pixels[i+1]
			r := shot.Pixels[i+2]
			hist[(int(r>>3)<<10)|(int(g>>3)<<5)|int(b>>3)]++
			total++
		}
	}
	var out []bgColor
	if total == 0 {
		return out
	}
	topBin, topCount := 0, uint32(0)
	darkBin, darkCount := -1, uint32(0)
	for i, n := range hist {
		if n == 0 {
			continue
		}
		if n > topCount {
			topBin, topCount = i, n
		}
		rb := (i >> 10) & 31
		gb := (i >> 5) & 31
		bb := i & 31
		if rb >= 1 && rb <= 8 && gb >= 1 && gb <= 8 && bb >= 1 && bb <= 8 {
			if darkBin < 0 || n > darkCount {
				darkBin, darkCount = i, n
			}
		}
	}
	add := func(c bgColor) {
		for _, e := range out {
			if colorDistance(e, c) <= bgTol {
				return
			}
		}
		out = append(out, c)
	}
	add(binToBG(topBin))
	const whiteBin = (31 << 10) | (31 << 5) | 31
	if float64(hist[whiteBin])/float64(total) >= minBackgroundCoverage {
		add(bgColor{255, 255, 255})
	}
	if darkBin >= 0 && float64(darkCount)/float64(total) >= minBackgroundCoverage {
		add(binToBG(darkBin))
	}
	if float64(hist[0])/float64(total) >= minBackgroundCoverage {
		add(bgColor{0, 0, 0})
	}
	return out
}

func binToBG(bin int) bgColor {
	r := byte(((bin >> 10) & 31) * 8)
	g := byte(((bin >> 5) & 31) * 8)
	b := byte((bin & 31) * 8)
	if r <= 248 {
		r += 4
	} else {
		r = 255
	}
	if g <= 248 {
		g += 4
	} else {
		g = 255
	}
	if b <= 248 {
		b += 4
	} else {
		b = 255
	}
	return bgColor{r: r, g: g, b: b}
}

type stackEntry struct {
	x, y int32
}

func components(shot *capture.Screenshot, bg bgColor) []Rect {
	w, h := shot.W, shot.H
	n := w * h
	mask := make([]uint8, n)
	for y := 0; y < h; y++ {
		row := y * w * 4
		out := y * w
		for x := 0; x < w; x++ {
			i := row + x*4
			d := absDiff(int(shot.Pixels[i]), int(bg.b)) +
				absDiff(int(shot.Pixels[i+1]), int(bg.g)) +
				absDiff(int(shot.Pixels[i+2]), int(bg.r))
			if d > bgTol {
				mask[out+x] = 1
			}
		}
	}

	minPixels := (minW * minH) / 8
	if minPixels < 64 {
		minPixels = 64
	}
	var cands []Rect
	stack := make([]stackEntry, 0, 4096)
	for start := 0; start < n; start++ {
		if mask[start] == 0 {
			continue
		}
		sy := start / w
		sx := start - sy*w
		mask[start] = 0
		stack = append(stack[:0], stackEntry{x: int32(sx), y: int32(sy)})
		count := 0
		minx, maxx, miny, maxy := w, -1, h, -1
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := int(p.x), int(p.y)
			count++
			if x < minx {
				minx = x
			}
			if x > maxx {
				maxx = x
			}
			if y < miny {
				miny = y
			}
			if y > maxy {
				maxy = y
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				base := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					if mask[base+nx] != 0 {
						mask[base+nx] = 0
						stack = append(stack, stackEntry{x: int32(nx), y: int32(ny)})
					}
				}
			}
		}
		bw := maxx - minx + 1
		bh := maxy - miny + 1
		if bw < minW || bh < minH || count < minPixels {
			continue
		}
		if float64(count)/float64(bw*bh) < minFillRatio {
			continue
		}
		cands = append(cands, Rect{X: minx, Y: miny, W: bw, H: bh})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ai := cands[i].W * cands[i].H
		aj := cands[j].W * cands[j].H
		if ai != aj {
			return ai > aj
		}
		return cands[i].Y < cands[j].Y
	})
	if len(cands) > maxCandidatesPerBackground {
		cands = cands[:maxCandidatesPerBackground]
	}
	return cands
}

func absDiff(a, b int) int {
	d := a - b
	if d < 0 {
		return -d
	}
	return d
}

// refineRect segments a candidate rectangle using the dominant colour along
// its border as background. For a window frame ring (dark frame around a
// lighter picture) the inner picture becomes a separate component.
func refineRect(shot *capture.Screenshot, r Rect) []Rect {
	if r.W < minW*2 || r.H < minH*2 {
		return nil
	}
	const bins = 1 << 15
	hist := make([]uint32, bins)
	var total uint64
	stepX := r.W / 128
	if stepX < 1 {
		stepX = 1
	}
	stepY := r.H / 128
	if stepY < 1 {
		stepY = 1
	}
	addPix := func(x, y int) {
		i := ((r.Y+y)*shot.W + (r.X + x)) * 4
		b := shot.Pixels[i]
		g := shot.Pixels[i+1]
		red := shot.Pixels[i+2]
		hist[(int(red>>3)<<10)|(int(g>>3)<<5)|int(b>>3)]++
		total++
	}
	for x := 0; x < r.W; x += stepX {
		addPix(x, 0)
		addPix(x, r.H-1)
	}
	for y := 0; y < r.H; y += stepY {
		addPix(0, y)
		addPix(r.W-1, y)
	}
	if total == 0 {
		return nil
	}
	topBin, topCount := 0, uint32(0)
	for i, n := range hist {
		if n > topCount {
			topBin, topCount = i, n
		}
	}
	if float64(topCount)/float64(total) < minBorderCoverage {
		return nil
	}
	bg := binToBG(topBin)

	w, h := r.W, r.H
	n := w * h
	mask := make([]uint8, n)
	for y := 0; y < h; y++ {
		row := (r.Y+y)*shot.W*4 + r.X*4
		out := y * w
		for x := 0; x < w; x++ {
			i := row + x*4
			d := absDiff(int(shot.Pixels[i]), int(bg.b)) +
				absDiff(int(shot.Pixels[i+1]), int(bg.g)) +
				absDiff(int(shot.Pixels[i+2]), int(bg.r))
			if d > bgTol {
				mask[out+x] = 1
			}
		}
	}

	minPixels := (minW * minH) / 8
	if minPixels < 64 {
		minPixels = 64
	}
	var out []Rect
	stack := make([]stackEntry, 0, 4096)
	for start := 0; start < n; start++ {
		if mask[start] == 0 {
			continue
		}
		sy := start / w
		sx := start - sy*w
		mask[start] = 0
		stack = append(stack[:0], stackEntry{x: int32(sx), y: int32(sy)})
		count := 0
		minx, maxx, miny, maxy := w, -1, h, -1
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := int(p.x), int(p.y)
			count++
			if x < minx {
				minx = x
			}
			if x > maxx {
				maxx = x
			}
			if y < miny {
				miny = y
			}
			if y > maxy {
				maxy = y
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				base := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					if mask[base+nx] != 0 {
						mask[base+nx] = 0
						stack = append(stack, stackEntry{x: int32(nx), y: int32(ny)})
					}
				}
			}
		}
		bw := maxx - minx + 1
		bh := maxy - miny + 1
		if bw < minW || bh < minH || count < minPixels {
			continue
		}
		if float64(count)/float64(bw*bh) < minFillRatio {
			continue
		}
		// Ignore a component that is practically the whole outer rectangle.
		if bw >= w-2 && bh >= h-2 {
			continue
		}
		out = append(out, Rect{X: r.X + minx, Y: r.Y + miny, W: bw, H: bh})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai := out[i].W * out[i].H
		aj := out[j].W * out[j].H
		if ai != aj {
			return ai > aj
		}
		return out[i].Y < out[j].Y
	})
	if len(out) > maxCandidatesPerBackground {
		out = out[:maxCandidatesPerBackground]
	}
	return out
}
