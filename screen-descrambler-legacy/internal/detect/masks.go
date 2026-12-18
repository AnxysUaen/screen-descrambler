package detect

import (
	"sync"

	"screen-descrambler/internal/capture"
	"screen-descrambler/internal/hilbert"
)

// maskSet classifies every 2D edge of a w x h grid according to the Hilbert
// rank difference of its two endpoints:
//
//	0 = other (ignored)
//	1 = curve-neighbour edge (rank difference exactly 1)
//	2 = seam edge (rank difference >= gap)
type maskSet struct {
	w, h, gap int
	horiz     []uint8 // len h*(w-1): edge (x,y)-(x+1,y)
	vert      []uint8 // len (h-1)*w: edge (x,y)-(x,y+1)
	size      int64
}

func buildMaskSet(w, h, gap int) *maskSet {
	ms := &maskSet{w: w, h: h, gap: gap}
	if w <= 1 || h <= 1 {
		return ms
	}
	rank := hilbert.Rank(w, h)
	ms.horiz = make([]uint8, h*(w-1))
	ms.vert = make([]uint8, (h-1)*w)
	classify := func(a, b int32) uint8 {
		d := int(a) - int(b)
		if d < 0 {
			d = -d
		}
		if d == 1 {
			return 1
		}
		if d >= gap {
			return 2
		}
		return 0
	}
	for y := 0; y < h; y++ {
		row := rank[y*w : y*w+w]
		out := ms.horiz[y*(w-1) : y*(w-1)+(w-1)]
		for x := 0; x < w-1; x++ {
			out[x] = classify(row[x], row[x+1])
		}
	}
	for y := 0; y < h-1; y++ {
		row := rank[y*w : y*w+w]
		nxt := rank[(y+1)*w : (y+1)*w+w]
		out := ms.vert[y*w : y*w+w]
		for x := 0; x < w; x++ {
			out[x] = classify(row[x], nxt[x])
		}
	}
	ms.size = int64(len(ms.horiz) + len(ms.vert))
	return ms
}

type maskKey struct {
	w, h, gap int
}

// maskCache is a small bounded cache because every scan would otherwise
// rebuild the rank map and masks for the same rectangle size.
type maskCacheStore struct {
	mu       sync.Mutex
	entries  map[maskKey]*maskSet
	order    []maskKey
	bytes    int64
	maxBytes int64
	maxCount int
}

var maskCache = &maskCacheStore{
	entries:  make(map[maskKey]*maskSet),
	maxBytes: 160 << 20,
	maxCount: 12,
}

func (c *maskCacheStore) get(w, h, gap int) *maskSet {
	key := maskKey{w: w, h: h, gap: gap}
	c.mu.Lock()
	if ms, ok := c.entries[key]; ok {
		c.mu.Unlock()
		return ms
	}
	c.mu.Unlock()

	ms := buildMaskSet(w, h, gap)

	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.entries[key]; ok {
		// Another goroutine built the same entry concurrently.
		return old
	}
	c.entries[key] = ms
	c.order = append(c.order, key)
	c.bytes += ms.size
	for (len(c.entries) > c.maxCount || c.bytes > c.maxBytes) && len(c.order) > 1 {
		evict := c.order[0]
		c.order = c.order[1:]
		if e, ok := c.entries[evict]; ok {
			delete(c.entries, evict)
			c.bytes -= e.size
		}
	}
	return ms
}

// evaluate computes the seam/path contrast for rect. It only looks at colour
// data; alpha is ignored.
func evaluate(shot *capture.Screenshot, rect Rect, ms *maskSet) (score, pathMean, seamMean float64) {
	return evaluateStep(shot, rect, ms, 1)
}

// evaluateStep is evaluate with a sampling step over rows and columns. A step
// above 1 inspects only a fraction of the edges and is used as a cheap
// pre-filter for very large candidate rectangles before the exact pass.
func evaluateStep(shot *capture.Screenshot, rect Rect, ms *maskSet, step int) (score, pathMean, seamMean float64) {
	w, h := rect.W, rect.H
	if step < 1 {
		step = 1
	}
	if w < 2 || h < 2 || ms == nil || ms.w != w || ms.h != h {
		return 0, 0, 0
	}
	if rect.X < 0 || rect.Y < 0 || rect.X+w > shot.W || rect.Y+h > shot.H {
		return 0, 0, 0
	}

	pix := shot.Pixels
	stride := shot.W * 4
	var pSum, sSum uint64
	var pN, sN uint64

	for y := 0; y < h; y += step {
		row := (rect.Y+y)*stride + rect.X*4
		hrow := ms.horiz[y*(w-1) : y*(w-1)+(w-1)]
		for x := 0; x < w-1; x += step {
			c := hrow[x]
			if c == 0 {
				continue
			}
			i := row + x*4
			d := absInt(int(pix[i])-int(pix[i+4])) +
				absInt(int(pix[i+1])-int(pix[i+5])) +
				absInt(int(pix[i+2])-int(pix[i+6]))
			if c == 1 {
				pSum += uint64(d)
				pN++
			} else {
				sSum += uint64(d)
				sN++
			}
		}
		if y < h-1 {
			vrow := ms.vert[y*w : y*w+w]
			nrow := row + stride
			for x := 0; x < w; x += step {
				c := vrow[x]
				if c == 0 {
					continue
				}
				i := row + x*4
				j := nrow + x*4
				d := absInt(int(pix[i])-int(pix[j])) +
					absInt(int(pix[i+1])-int(pix[j+1])) +
					absInt(int(pix[i+2])-int(pix[j+2]))
				if c == 1 {
					pSum += uint64(d)
					pN++
				} else {
					sSum += uint64(d)
					sN++
				}
			}
		}
	}

	if pN < minEdgeSamples || sN < minEdgeSamples {
		return 0, 0, 0
	}
	pathMean = float64(pSum) / float64(pN)
	seamMean = float64(sSum) / float64(sN)
	denom := pathMean
	if denom < minPathMean {
		denom = minPathMean
	}
	return seamMean / denom, pathMean, seamMean
}

// RankGapProfile is a debugging helper: it returns the mean colour difference
// grouped by rank-difference bucket for a rectangle. Buckets are:
// 1, 2-3, 4-15, 16-255, >=256.
func RankGapProfile(shot *capture.Screenshot, rect Rect) [5]float64 {
	var sums [5]float64
	var counts [5]float64
	if rect.W < 2 || rect.H < 2 || rect.X < 0 || rect.Y < 0 ||
		rect.X+rect.W > shot.W || rect.Y+rect.H > shot.H {
		return sums
	}
	rank := hilbert.Rank(rect.W, rect.H)
	pix := shot.Pixels
	stride := shot.W * 4
	bucket := func(d int) int {
		switch {
		case d == 1:
			return 0
		case d <= 3:
			return 1
		case d <= 15:
			return 2
		case d <= 255:
			return 3
		default:
			return 4
		}
	}
	add := func(i, j int, d int) {
		b := bucket(d)
		sums[b] += float64(absInt(int(pix[i])-int(pix[j])) +
			absInt(int(pix[i+1])-int(pix[j+1])) +
			absInt(int(pix[i+2])-int(pix[j+2])))
		counts[b]++
	}
	for y := 0; y < rect.H; y++ {
		for x := 0; x < rect.W-1; x++ {
			i := (rect.Y+y)*stride + (rect.X+x)*4
			add(i, i+4, absInt(int(rank[y*rect.W+x])-int(rank[y*rect.W+x+1])))
		}
	}
	for y := 0; y < rect.H-1; y++ {
		for x := 0; x < rect.W; x++ {
			i := (rect.Y+y)*stride + (rect.X+x)*4
			j := i + stride
			add(i, j, absInt(int(rank[y*rect.W+x])-int(rank[(y+1)*rect.W+x])))
		}
	}
	var out [5]float64
	for i := range out {
		if counts[i] > 0 {
			out[i] = sums[i] / counts[i]
		}
	}
	return out
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
