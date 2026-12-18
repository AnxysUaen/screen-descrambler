package hilbert

import "testing"

func TestCurveCoversGridAndIsAdjacent(t *testing.T) {
	sizes := [][2]int{{1, 1}, {1, 7}, {7, 1}, {2, 2}, {2, 3}, {3, 2}, {5, 5}, {8, 8}, {13, 7}, {16, 9}, {17, 31}, {64, 48}}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		c := Generate(w, h)
		if len(c) != w*h {
			t.Fatalf("%dx%d: got %d points, want %d", w, h, len(c), w*h)
		}
		seen := make([]bool, w*h)
		for i, p := range c {
			if p.X < 0 || p.X >= w || p.Y < 0 || p.Y >= h {
				t.Fatalf("%dx%d: point %d out of range: %v", w, h, i, p)
			}
			idx := p.Y*w + p.X
			if seen[idx] {
				t.Fatalf("%dx%d: duplicate point %v", w, h, p)
			}
			seen[idx] = true
			if i > 0 {
				prev := c[i-1]
				if abs(prev.X-p.X)+abs(prev.Y-p.Y) != 1 {
					t.Fatalf("%dx%d: non-adjacent step %v -> %v", w, h, prev, p)
				}
			}
		}
	}
}

func TestRankMatchesGenerate(t *testing.T) {
	w, h := 13, 7
	c := Generate(w, h)
	rank := Rank(w, h)
	for i, p := range c {
		if got := int(rank[p.Y*w+p.X]); got != i {
			t.Fatalf("rank of %v = %d, want %d", p, got, i)
		}
	}
}

func TestOffsetMatchesPage(t *testing.T) {
	// round((sqrt(5)-1)/2 * 240 * 160) = 23733
	if got := Offset(240, 160); got != 23733 {
		t.Fatalf("Offset(240,160) = %d, want 23733", got)
	}
	if got := TotalShift(240, 160, 2); got != (2*23733)%(240*160) {
		t.Fatalf("TotalShift(240,160,2) = %d", got)
	}
}
