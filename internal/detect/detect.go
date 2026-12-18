// Package detect locates rectangles on a screenshot that were obfuscated with
// the Hilbert-curve rotation.
//
// The detector relies on one fingerprint that is independent of the rotation
// offset: the mean colour jump across 2D pixel edges is strongly correlated
// with the difference of the two pixels' Hilbert ranks. Curve-neighbour edges
// (rank difference 1) are still adjacent in the original image and therefore
// smooth; "seam" edges (large rank difference) join unrelated parts of the
// image and jump.
package detect

import (
	"sort"
	"sync"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/config"
)

// Rect is a rectangle in screenshot coordinates.
type Rect struct {
	X, Y, W, H int
}

// Detection is one accepted candidate.
type Detection struct {
	Rect     Rect
	Score    float64 // seamMean / clamp(pathMean, >=1)
	PathMean float64 // mean colour jump over curve-neighbour edges
	SeamMean float64 // mean colour jump over seam edges
}

const (
	// maxCandidatesPerBackground limits how many large rectangles are tested.
	maxCandidatesPerBackground = 12
	// minFillRatio skips sparse components such as lines of text.
	minFillRatio = 0.15
	// minSeamContrast rejects nearly uniform rectangles where the ratio is
	// numerically unstable.
	minSeamContrast = 3.0
	// minPathMean is the denominator floor used in the score.
	minPathMean = 1.0
	// minEdgeSamples guards against tiny grids.
	minEdgeSamples = 64
)

type bgColor struct {
	r, g, b  byte
	coverage float64
}

var (
	white = bgColor{r: 255, g: 255, b: 255, coverage: 1}
	black = bgColor{r: 0, g: 0, b: 0, coverage: 1}
)

// minDarkFallbackCoverage avoids adding a dark-background pass for a colour
// that only appears in a handful of pixels.
const minDarkFallbackCoverage = 0.001

// Find returns all accepted candidates, best score first.
func Find(shot *capture.Screenshot, cfg config.Config) []Detection {
	if shot == nil || shot.W <= 0 || shot.H <= 0 || len(shot.Pixels) < shot.W*shot.H*4 {
		return nil
	}

	stats := sampleBackgrounds(shot)
	bgs := []bgColor{stats.dominant}
	addBG := func(c bgColor) {
		for _, e := range bgs {
			if colorDistance(e, c) <= cfg.BackgroundTolerance {
				return
			}
		}
		bgs = append(bgs, c)
	}

	// The tool page has a white background. Also try it as a background when
	// another colour dominates the screen (small browser window, desktop
	// visible around it, ...).
	addBG(white)
	// A blob image opened directly in a browser is often shown on Chrome's
	// dark image-viewer backdrop (around RGB 14,14,14), or on a black page.
	// Those backgrounds are neither the global dominant colour nor white, so
	// they need their own candidate passes.
	if stats.hasDarkGray {
		addBG(stats.darkGray)
	}
	addBG(black)

	// The coverage check applies to the dominant background only; the neutral
	// fallbacks are intentionally independent of it.
	passes := make([]bgColor, 0, len(bgs))
	for i, bg := range bgs {
		if i == 0 && cfg.MinBackgroundCoverage > 0 && bg.coverage < cfg.MinBackgroundCoverage {
			continue
		}
		passes = append(passes, bg)
	}
	if len(passes) == 0 {
		return nil
	}

	// The connected-component pass is the expensive part of detection. When
	// several backgrounds are searched, run them concurrently; the scan is
	// read-only with respect to the screenshot.
	candLists := make([][]candidate, len(passes))
	if len(passes) == 1 {
		candLists[0] = findCandidates(shot, cfg, passes[0])
	} else {
		var wg sync.WaitGroup
		wg.Add(len(passes))
		for i := range passes {
			go func(i int) {
				defer wg.Done()
				candLists[i] = findCandidates(shot, cfg, passes[i])
			}(i)
		}
		wg.Wait()
	}

	var results []Detection
	seen := make(map[Rect]bool)
	for _, list := range candLists {
		for _, c := range list {
			if seen[c.rect] {
				continue
			}
			seen[c.rect] = true
			ms := maskCache.get(c.rect.W, c.rect.H, cfg.SeamRankGap)
			score, pathMean, seamMean := evaluate(shot, c.rect, ms)
			if seamMean >= minSeamContrast && score >= cfg.DetectThreshold {
				results = append(results, Detection{
					Rect:     c.rect,
					Score:    score,
					PathMean: pathMean,
					SeamMean: seamMean,
				})
			}
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		ai := results[i].Rect.W * results[i].Rect.H
		aj := results[j].Rect.W * results[j].Rect.H
		if ai != aj {
			return ai > aj
		}
		ri, rj := results[i].Rect, results[j].Rect
		if ri.X != rj.X {
			return ri.X < rj.X
		}
		if ri.Y != rj.Y {
			return ri.Y < rj.Y
		}
		if ri.W != rj.W {
			return ri.W < rj.W
		}
		return ri.H < rj.H
	})
	return results
}

type backgroundSamples struct {
	dominant    bgColor
	darkGray    bgColor
	hasDarkGray bool
}

// sampleBackgrounds finds the most common quantised colour (5 bits/channel),
// and, separately, the most common dark neutral colour (bins 8..71). The
// latter covers image-viewer/dark-theme backdrops that are large but not the
// global dominant colour.
func sampleBackgrounds(shot *capture.Screenshot) backgroundSamples {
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
	var out backgroundSamples
	if total == 0 {
		out.dominant = white
		return out
	}

	best := 0
	bestDark := -1
	for i := 0; i < bins; i++ {
		n := hist[i]
		if n == 0 {
			continue
		}
		if n > hist[best] {
			best = i
		}
		rb := (i >> 10) & 31
		gb := (i >> 5) & 31
		bb := i & 31
		if rb >= 1 && rb <= 8 && gb >= 1 && gb <= 8 && bb >= 1 && bb <= 8 {
			if bestDark < 0 || n > hist[bestDark] {
				bestDark = i
			}
		}
	}
	out.dominant = binToBG(best, float64(hist[best])/float64(total))
	if bestDark >= 0 {
		cov := float64(hist[bestDark]) / float64(total)
		if cov >= minDarkFallbackCoverage {
			out.darkGray = binToBG(bestDark, cov)
			out.hasDarkGray = true
		}
	}
	return out
}

// binToBG converts a 5-bit-per-channel histogram bin into the centre colour of
// that bin.
func binToBG(bin int, coverage float64) bgColor {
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
	return bgColor{r: r, g: g, b: b, coverage: coverage}
}

func colorDistance(a, b bgColor) int {
	return absInt(int(a.r)-int(b.r)) + absInt(int(a.g)-int(b.g)) + absInt(int(a.b)-int(b.b))
}

type candidate struct {
	rect Rect
}

type stackEntry struct {
	x, y int32
}

var (
	maskPool  = sync.Pool{New: func() any { return make([]uint8, 0, 1<<20) }}
	stackPool = sync.Pool{New: func() any { return make([]stackEntry, 0, 4096) }}
)

func acquireMask(n int) []uint8 {
	b := maskPool.Get().([]uint8)
	if cap(b) < n {
		return make([]uint8, n)
	}
	return b[:n]
}

func releaseMask(b []uint8) {
	if cap(b) > 0 {
		maskPool.Put(b[:0])
	}
}

func acquireStack() []stackEntry {
	return stackPool.Get().([]stackEntry)[:0]
}

func releaseStack(s []stackEntry) {
	if cap(s) > 0 {
		stackPool.Put(s[:0])
	}
}

// findCandidates labels non-background pixels and returns the bounding boxes
// of the largest connected components.
//
// This is the hottest path of the monitor. The mask and BFS stack are reused
// via sync.Pool, and the BFS carries x/y coordinates so that it does not need
// an integer division/modulo for every visited pixel.
func findCandidates(shot *capture.Screenshot, cfg config.Config, bg bgColor) []candidate {
	w, h := shot.W, shot.H
	n := w * h
	mask := acquireMask(n)
	defer releaseMask(mask)
	tol := cfg.BackgroundTolerance
	for y := 0; y < h; y++ {
		row := y * w * 4
		out := y * w
		for x := 0; x < w; x++ {
			i := row + x*4
			d := absInt(int(shot.Pixels[i])-int(bg.b)) +
				absInt(int(shot.Pixels[i+1])-int(bg.g)) +
				absInt(int(shot.Pixels[i+2])-int(bg.r))
			if d > tol {
				mask[out+x] = 1
			} else {
				mask[out+x] = 0
			}
		}
	}

	minW, minH := cfg.MinImageWidth, cfg.MinImageHeight
	minPixels := (minW * minH) / 8
	if minPixels < 64 {
		minPixels = 64
	}

	var cands []candidate
	stack := acquireStack()
	defer func() { releaseStack(stack) }()
	for start := 0; start < n; start++ {
		if mask[start] == 0 {
			continue
		}
		sy := start / w
		sx := start - sy*w
		mask[start] = 0
		stack = append(stack[:0], stackEntry{x: int32(sx), y: int32(sy)})
		count := 0
		minx, maxx := w, -1
		miny, maxy := h, -1
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x := int(p.x)
			y := int(p.y)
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

			if y > 0 {
				base := (y - 1) * w
				if x > 0 && mask[base+x-1] != 0 {
					mask[base+x-1] = 0
					stack = append(stack, stackEntry{x: int32(x - 1), y: int32(y - 1)})
				}
				if mask[base+x] != 0 {
					mask[base+x] = 0
					stack = append(stack, stackEntry{x: int32(x), y: int32(y - 1)})
				}
				if x+1 < w && mask[base+x+1] != 0 {
					mask[base+x+1] = 0
					stack = append(stack, stackEntry{x: int32(x + 1), y: int32(y - 1)})
				}
			}
			base := y * w
			if x > 0 && mask[base+x-1] != 0 {
				mask[base+x-1] = 0
				stack = append(stack, stackEntry{x: int32(x - 1), y: int32(y)})
			}
			if x+1 < w && mask[base+x+1] != 0 {
				mask[base+x+1] = 0
				stack = append(stack, stackEntry{x: int32(x + 1), y: int32(y)})
			}
			if y+1 < h {
				base := (y + 1) * w
				if x > 0 && mask[base+x-1] != 0 {
					mask[base+x-1] = 0
					stack = append(stack, stackEntry{x: int32(x - 1), y: int32(y + 1)})
				}
				if mask[base+x] != 0 {
					mask[base+x] = 0
					stack = append(stack, stackEntry{x: int32(x), y: int32(y + 1)})
				}
				if x+1 < w && mask[base+x+1] != 0 {
					mask[base+x+1] = 0
					stack = append(stack, stackEntry{x: int32(x + 1), y: int32(y + 1)})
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
		cands = append(cands, candidate{rect: Rect{X: minx, Y: miny, W: bw, H: bh}})
	}

	sort.SliceStable(cands, func(i, j int) bool {
		ai := cands[i].rect.W * cands[i].rect.H
		aj := cands[j].rect.W * cands[j].rect.H
		if ai != aj {
			return ai > aj
		}
		return cands[i].rect.Y < cands[j].rect.Y
	})
	if len(cands) > maxCandidatesPerBackground {
		cands = cands[:maxCandidatesPerBackground]
	}
	return cands
}
