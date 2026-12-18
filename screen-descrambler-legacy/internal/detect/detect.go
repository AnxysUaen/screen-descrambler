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
	"runtime"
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
	// numerically unstable, and loose containers that merely surround the real
	// image.
	minSeamContrast = 8.0
	// highConfidenceSeam and highConfidenceScore identify a detection that is
	// safe to accept without trying the remaining background fallbacks.
	highConfidenceSeam  = 45.0
	highConfidenceScore = 2.0
	// minRelaxedSeamContrast is the absolute seam-contrast floor for
	// FindRelaxed. It is lower than minSeamContrast because a suspect only
	// guides the source-file lookup and is verified from the file itself.
	minRelaxedSeamContrast = 3.0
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

const (
	// minDarkFallbackCoverage avoids adding a dark-background pass for a
	// colour that only appears in a handful of pixels.
	minDarkFallbackCoverage = 0.001
	// minFallbackBackgroundCoverage skips a neutral fallback much in the same
	// way: a colour that is not actually present on screen cannot form a
	// useful background segmentation, and running the full-screen pass for it
	// would only produce one huge bogus component that is expensive to test.
	minFallbackBackgroundCoverage = 0.001
	// minExtraBackgroundCoverage filters out incidental colours when extending
	// the background search to arbitrary solid colours.
	minExtraBackgroundCoverage = 0.002
	// maxExtraBackgrounds limits how many additional solid colours are tried
	// when the common backgrounds do not produce a high-confidence detection.
	maxExtraBackgrounds = 5
	// maxTopBins is how many histogram bins are kept for the extra-colour
	// search. It must exceed maxExtraBackgrounds because white/black/dark
	// fallbacks may consume some of the top entries.
	maxTopBins = 24
)

// Find returns all accepted candidates, high-confidence detections first and
// then best score first.
//
// Detection proceeds in stages. First the dominant colour and the common
// neutral fallbacks (white, black, dark grey) are tried. If that produces no
// high-confidence detection, the most frequent other solid colours are tried.
// As a last resort, a background-independent edge/rectangle detector looks for
// a rectangular object in the screenshot; this covers multicoloured or
// patterned backdrops where no single colour can serve as the background.
// Later-stage results are merged with tentative earlier results, and
// high-confidence detections are always ranked first.
func Find(shot *capture.Screenshot, cfg config.Config) []Detection {
	return find(shot, cfg, cfg.DetectThreshold, minSeamContrast)
}

// FindRelaxed is Find with a lowered acceptance threshold. It is meant for
// suspected images whose rectangle may be distorted by viewer scaling, lossy
// rendering or UI chrome. Callers must confirm a relaxed candidate from an
// independent source (for example the image file shown by the window) before
// overlaying anything.
func FindRelaxed(shot *capture.Screenshot, cfg config.Config) []Detection {
	threshold := cfg.RelaxedDetectThreshold
	if !(threshold > 1.0) {
		threshold = config.DefaultRelaxedDetectThreshold
	}
	if threshold > cfg.DetectThreshold {
		threshold = cfg.DetectThreshold
	}
	return find(shot, cfg, threshold, minRelaxedSeamContrast)
}

func find(shot *capture.Screenshot, cfg config.Config, scoreThreshold, minSeam float64) []Detection {
	if shot == nil || shot.W <= 0 || shot.H <= 0 || len(shot.Pixels) < shot.W*shot.H*4 {
		return nil
	}

	stats := sampleBackgrounds(shot)
	primary := primaryBackgrounds(stats, cfg)
	all := tryBackgrounds(shot, cfg, primary, scoreThreshold, minSeam)
	sortDetections(all)
	if hasHighConfidence(all) {
		return all
	}

	extras := extraBackgrounds(stats, primary, cfg)
	if len(extras) > 0 {
		all = mergeDetections(all, tryBackgrounds(shot, cfg, extras, scoreThreshold, minSeam))
		sortDetections(all)
		if hasHighConfidence(all) {
			return all
		}
	}

	if cands := findEdgeCandidates(shot, cfg); len(cands) > 0 {
		all = mergeDetections(all, evaluateCandidates(shot, cfg, cands, scoreThreshold, minSeam))
	}
	sortDetections(all)
	return all
}

// ScoreImage evaluates a standalone top-down BGRA image with the same Hilbert
// fingerprint used for screen candidates. It is used to verify an image file
// read from disk at its native resolution.
func ScoreImage(pixels []byte, w, h int, cfg config.Config) (score, pathMean, seamMean float64) {
	if w < 2 || h < 2 || len(pixels) < w*h*4 {
		return 0, 0, 0
	}
	ms := maskCache.get(w, h, cfg.SeamRankGap)
	shot := &capture.Screenshot{Pixels: pixels, W: w, H: h}
	return evaluate(shot, Rect{W: w, H: h}, ms)
}

// IsObfuscated reports whether the fingerprint metrics pass the strict
// detection thresholds.
func IsObfuscated(score, pathMean, seamMean float64, cfg config.Config) bool {
	return seamMean >= minSeamContrast && score >= cfg.DetectThreshold
}

// primaryBackgrounds returns the dominant colour plus the neutral fallbacks.
func primaryBackgrounds(stats backgroundSamples, cfg config.Config) []bgColor {
	var bgs []bgColor
	// The coverage check applies to the dominant background only; the neutral
	// fallbacks are intentionally independent of it.
	if !(cfg.MinBackgroundCoverage > 0 && stats.dominant.coverage < cfg.MinBackgroundCoverage) {
		bgs = append(bgs, stats.dominant)
	}
	add := func(c bgColor) {
		for _, e := range bgs {
			if colorDistance(e, c) <= cfg.BackgroundTolerance {
				return
			}
		}
		bgs = append(bgs, c)
	}
	// The tool page has a white background. Also try it when another colour
	// dominates the screen (small browser window, desktop visible around it).
	if stats.whiteCoverage >= minFallbackBackgroundCoverage {
		add(white)
	}
	// A blob image opened directly in a browser is often shown on Chrome's
	// dark image-viewer backdrop (around RGB 14,14,14), or on a black page.
	if stats.hasDarkGray {
		add(stats.darkGray)
	}
	if stats.blackCoverage >= minFallbackBackgroundCoverage {
		add(black)
	}
	return bgs
}

// extraBackgrounds returns the most frequent solid colours that are not
// already covered by the primary candidates. This is what makes arbitrary
// solid page backgrounds work when they are not the global dominant colour.
func extraBackgrounds(stats backgroundSamples, primary []bgColor, cfg config.Config) []bgColor {
	var out []bgColor
	for _, c := range stats.topColors {
		if c.coverage < minExtraBackgroundCoverage {
			// topColors is sorted by coverage.
			break
		}
		covered := false
		if colorDistance(c, stats.dominant) <= cfg.BackgroundTolerance {
			covered = true
		}
		if !covered {
			for _, e := range primary {
				if colorDistance(c, e) <= cfg.BackgroundTolerance {
					covered = true
					break
				}
			}
		}
		if !covered {
			for _, e := range out {
				if colorDistance(c, e) <= cfg.BackgroundTolerance {
					covered = true
					break
				}
			}
		}
		if covered {
			continue
		}
		out = append(out, c)
		if len(out) >= maxExtraBackgrounds {
			break
		}
	}
	return out
}

// tryBackgrounds extracts connected components for each background pass, then
// evaluates the resulting rectangles.
func tryBackgrounds(shot *capture.Screenshot, cfg config.Config, bgs []bgColor, scoreThreshold, minSeam float64) []Detection {
	if len(bgs) == 0 {
		return nil
	}
	candLists := make([][]candidate, len(bgs))
	if len(bgs) == 1 {
		candLists[0] = findCandidates(shot, cfg, bgs[0])
	} else {
		var wg sync.WaitGroup
		wg.Add(len(bgs))
		for i := range bgs {
			go func(i int) {
				defer wg.Done()
				candLists[i] = findCandidates(shot, cfg, bgs[i])
			}(i)
		}
		wg.Wait()
	}
	total := 0
	for _, list := range candLists {
		total += len(list)
	}
	all := make([]candidate, 0, total)
	for _, list := range candLists {
		all = append(all, list...)
	}
	return evaluateCandidates(shot, cfg, all, scoreThreshold, minSeam)
}

// Large candidate rectangles are first screened on a sparse subset of edges.
// This rejects bogus "whole content area" candidates from background passes
// cheaply; real hits then get the exact full-resolution score. The step must
// be odd: stepping by 2 samples only one checkerboard parity, which aliases
// with the Hilbert curve and badly underestimates the seam contrast.
const (
	fastEvalMinPixels = 256 * 256
	fastEvalStep      = 3
)

// evaluateCandidates scores candidate rectangles with the Hilbert fingerprint
// and returns the accepted ones, high-confidence first and then best score.
func evaluateCandidates(shot *capture.Screenshot, cfg config.Config, cands []candidate, scoreThreshold, minSeam float64) []Detection {
	var results []Detection
	seen := make(map[Rect]bool)
	for _, c := range cands {
		if seen[c.rect] {
			continue
		}
		seen[c.rect] = true
		ms := maskCache.get(c.rect.W, c.rect.H, cfg.SeamRankGap)
		if int64(c.rect.W)*int64(c.rect.H) >= fastEvalMinPixels {
			// Sampling has some variance, so only reject candidates clearly
			// below the bar; borderline ones get the exact evaluation.
			score, _, seamMean := evaluateStep(shot, c.rect, ms, fastEvalStep)
			if seamMean < minSeam*0.5 || score < scoreThreshold*0.7 {
				continue
			}
		}
		score, pathMean, seamMean := evaluate(shot, c.rect, ms)
		if seamMean >= minSeam && score >= scoreThreshold {
			results = append(results, Detection{
				Rect:     c.rect,
				Score:    score,
				PathMean: pathMean,
				SeamMean: seamMean,
			})
		}
	}
	sortDetections(results)
	return results
}

// mergeDetections combines two already-filtered result sets, removing
// rectangles that appear in both.
func mergeDetections(a, b []Detection) []Detection {
	if len(b) == 0 {
		return a
	}
	if len(a) == 0 {
		return b
	}
	seen := make(map[Rect]bool, len(a))
	out := make([]Detection, 0, len(a)+len(b))
	for _, d := range a {
		seen[d.Rect] = true
		out = append(out, d)
	}
	for _, d := range b {
		if seen[d.Rect] {
			continue
		}
		seen[d.Rect] = true
		out = append(out, d)
	}
	return out
}

func isHighConfidence(d Detection) bool {
	return d.SeamMean >= highConfidenceSeam && d.Score >= highConfidenceScore
}

func hasHighConfidence(dets []Detection) bool {
	for _, d := range dets {
		if isHighConfidence(d) {
			return true
		}
	}
	return false
}

// sortDetections puts accepted high-confidence detections first, then orders
// by fingerprint score. Without the confidence tier, a larger container that
// happens to contain the real image can rank ahead of the image itself.
func sortDetections(results []Detection) {
	sort.SliceStable(results, func(i, j int) bool {
		hi, hj := isHighConfidence(results[i]), isHighConfidence(results[j])
		if hi != hj {
			return hi
		}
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
}

type backgroundSamples struct {
	dominant    bgColor
	darkGray    bgColor
	hasDarkGray bool
	// whiteCoverage and blackCoverage are the shares of sampled pixels near
	// pure white / pure black. They decide whether the neutral fallbacks are
	// worth a full segmentation pass.
	whiteCoverage float64
	blackCoverage float64
	// topColors are the most frequent quantised colours, sorted by coverage.
	// They are used to extend background detection to arbitrary solid colours.
	topColors []bgColor
}

// sampleBackgrounds finds the most common quantised colour (5 bits/channel),
// the most common dark neutral colour (bins 8..71), and the most frequent
// colours overall. Together these cover white, black, dark image-viewer
// backdrops and arbitrary solid-colour pages.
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

	type binRank struct {
		bin   int
		count uint32
	}
	top := make([]binRank, 0, maxTopBins)
	insertTop := func(bin int, count uint32) {
		if len(top) < maxTopBins {
			top = append(top, binRank{bin: bin, count: count})
			for i := len(top) - 1; i > 0 && top[i].count > top[i-1].count; i-- {
				top[i], top[i-1] = top[i-1], top[i]
			}
			return
		}
		if count <= top[len(top)-1].count {
			return
		}
		top[len(top)-1] = binRank{bin: bin, count: count}
		for i := len(top) - 1; i > 0 && top[i].count > top[i-1].count; i-- {
			top[i], top[i-1] = top[i-1], top[i]
		}
	}

	bestDark := -1
	for i := 0; i < bins; i++ {
		n := hist[i]
		if n == 0 {
			continue
		}
		insertTop(i, n)
		rb := (i >> 10) & 31
		gb := (i >> 5) & 31
		bb := i & 31
		if rb >= 1 && rb <= 8 && gb >= 1 && gb <= 8 && bb >= 1 && bb <= 8 {
			if bestDark < 0 || n > hist[bestDark] {
				bestDark = i
			}
		}
	}
	if len(top) == 0 {
		out.dominant = white
		return out
	}
	dominant := top[0]
	out.dominant = binToBG(dominant.bin, float64(dominant.count)/float64(total))
	const whiteBin = (31 << 10) | (31 << 5) | 31
	out.whiteCoverage = float64(hist[whiteBin]) / float64(total)
	out.blackCoverage = float64(hist[0]) / float64(total)
	out.topColors = make([]bgColor, 0, len(top))
	for _, t := range top {
		out.topColors = append(out.topColors, binToBG(t.bin, float64(t.count)/float64(total)))
	}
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

const (
	parallelFillMinPixels = 1 << 18
	maxFillWorkers        = 8
)

// fillMask marks pixels that differ from bg by more than tol. The per-row
// comparison is embarrassingly parallel, so large screens are split into row
// bands; without this the per-pixel distance loop dominates detection time.
func fillMask(mask []uint8, shot *capture.Screenshot, bg bgColor, tol int) {
	w, h := shot.W, shot.H
	workers := 1
	if w*h >= parallelFillMinPixels {
		workers = runtime.GOMAXPROCS(0)
		if workers > maxFillWorkers {
			workers = maxFillWorkers
		}
		if workers > h {
			workers = h
		}
	}
	if workers <= 1 {
		fillMaskRows(mask, shot, bg, tol, 0, h)
		return
	}
	rowsPer := (h + workers - 1) / workers
	var wg sync.WaitGroup
	for y0 := 0; y0 < h; y0 += rowsPer {
		y1 := y0 + rowsPer
		if y1 > h {
			y1 = h
		}
		wg.Add(1)
		go func(y0, y1 int) {
			defer wg.Done()
			fillMaskRows(mask, shot, bg, tol, y0, y1)
		}(y0, y1)
	}
	wg.Wait()
}

func fillMaskRows(mask []uint8, shot *capture.Screenshot, bg bgColor, tol, y0, y1 int) {
	w := shot.W
	for y := y0; y < y1; y++ {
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
	fillMask(mask, shot, bg, cfg.BackgroundTolerance)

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
