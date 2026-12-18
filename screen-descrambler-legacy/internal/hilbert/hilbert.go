// Package hilbert implements the generalized Hilbert ("gilbert") space-filling
// curve for arbitrary W x H rectangles, as used by the "小番茄图片混淆" page.
//
// It is a faithful port of the JavaScript gilbert2d/generate2d functions. The
// produced list is a Hamiltonian path: it contains every grid cell exactly
// once and consecutive cells are 4-neighbours.
package hilbert

import (
	"image"
	"math"
)

// walk enumerates the cells of the curve in order without materialising an
// intermediate coordinate list. emit is called exactly width*height times.
func walk(width, height int, emit func(x, y int)) {
	var gen func(x, y, ax, ay, bx, by int)
	gen = func(x, y, ax, ay, bx, by int) {
		w := abs(ax + ay)
		h := abs(bx + by)

		dax, day := sign(ax), sign(ay)
		dbx, dby := sign(bx), sign(by)

		if h == 1 {
			for i := 0; i < w; i++ {
				emit(x, y)
				x += dax
				y += day
			}
			return
		}
		if w == 1 {
			for i := 0; i < h; i++ {
				emit(x, y)
				x += dbx
				y += dby
			}
			return
		}

		ax2 := floorDiv2(ax)
		ay2 := floorDiv2(ay)
		bx2 := floorDiv2(bx)
		by2 := floorDiv2(by)

		w2 := abs(ax2 + ay2)
		h2 := abs(bx2 + by2)

		if 2*w > 3*h {
			if (w2%2) != 0 && w > 2 {
				// Prefer even steps.
				ax2 += dax
				ay2 += day
			}
			// Long case: split in two parts only.
			gen(x, y, ax2, ay2, bx, by)
			gen(x+ax2, y+ay2, ax-ax2, ay-ay2, bx, by)
		} else {
			if (h2%2) != 0 && h > 2 {
				// Prefer even steps.
				bx2 += dbx
				by2 += dby
			}
			// Standard case: one step up, one long horizontal, one step down.
			gen(x, y, bx2, by2, ax2, ay2)
			gen(x+bx2, y+by2, ax, ay, bx-bx2, by-by2)
			gen(x+(ax-dax)+(bx2-dbx), y+(ay-day)+(by2-dby),
				-bx2, -by2, -(ax - ax2), -(ay - ay2))
		}
	}

	if width >= height {
		gen(0, 0, width, 0, 0, height)
	} else {
		gen(0, 0, 0, height, width, 0)
	}
}

// Generate returns the curve for a width x height grid. The i-th element is
// the grid cell with rank i along the curve.
func Generate(width, height int) []image.Point {
	if width <= 0 || height <= 0 {
		return nil
	}
	coords := make([]image.Point, 0, width*height)
	walk(width, height, func(x, y int) {
		coords = append(coords, image.Pt(x, y))
	})
	return coords
}

// Rank returns a width x height array mapping (x,y) -> rank along the curve.
// Entry y*width+x is the rank of cell (x,y).
func Rank(width, height int) []int32 {
	if width <= 0 || height <= 0 {
		return nil
	}
	rank := make([]int32, width*height)
	i := int32(0)
	walk(width, height, func(x, y int) {
		rank[y*width+x] = i
		i++
	})
	return rank
}

// Offset returns the rotation used by the page:
//
//	round((sqrt(5)-1)/2 * width * height)
func Offset(width, height int) int {
	n := width * height
	return int(math.Round(((math.Sqrt(5) - 1) / 2) * float64(n)))
}

// TotalShift returns the effective rotation when the inverse rotation is
// applied rounds times. Applying the inverse rotation once shifts by Offset;
// applying it k times shifts by k*Offset modulo the pixel count.
func TotalShift(width, height, rounds int) int {
	n := width * height
	if n == 0 || rounds <= 0 {
		return 0
	}
	return int((int64(rounds) * int64(Offset(width, height))) % int64(n))
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func sign(v int) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	default:
		return 0
	}
}

// floorDiv2 implements floor(v/2), which differs from Go's truncating integer
// division for odd negative values (JS Math.floor semantics).
func floorDiv2(v int) int {
	if v >= 0 {
		return v / 2
	}
	return -((-v + 1) / 2)
}
