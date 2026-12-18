// Package obfuscate implements a scale-tolerant block-mosaic image
// obfuscation.
//
// The image is split into a normalized NX x NY grid (NX fixed, NY derived from
// the aspect ratio), tiles are permuted, each tile may be mirrored/rotated
// 180 degrees, and a global affine colour transform (channel permutation plus
// optional inversion) is applied. Every step approximately commutes with
// scaling/resampling, so a screenshot of the displayed image can be
// descrambled at whatever size the viewer chose. A key string seeds the
// permutation, tile transforms and colour transform.
//
// Pixel layout is top-down BGRA with 4 bytes per pixel, alpha forced to 255 in
// the output.
package obfuscate

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
)

// GridColumns is the fixed number of tile columns. Rows are derived from the
// aspect ratio so tiles stay roughly square and the grid is identical for an
// image and any uniformly scaled rendition of it.
const GridColumns = 24

const maxGridRows = 256

// dehaloPixels is the border margin ignored when sampling a tile during
// descrambling (see copyTile).
const dehaloPixels = 1.0

// GridDims returns the normalized tile grid for a width x height image.
func GridDims(w, h int) (nx, ny int) {
	nx = GridColumns
	if w <= 0 || h <= 0 {
		return nx, 1
	}
	ny = int(math.Round(float64(nx) * float64(h) / float64(w)))
	if ny < 1 {
		ny = 1
	}
	if ny > maxGridRows {
		ny = maxGridRows
	}
	return nx, ny
}

type rng struct{ s uint64 }

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	z := r.s
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

var channelPerms = [6][3]uint8{
	{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0},
}

type colorLUT struct {
	fwd    [3][256]byte
	fwdSrc [3]uint8 // input channel transformed into output channel c
	inv    [3][256]byte
	invSrc [3]uint8 // scrambled channel holding the value for original channel c
}

func buildColorLUT(perm [3]uint8, invMask uint8) colorLUT {
	var lut colorLUT
	for outCh := 0; outCh < 3; outCh++ {
		srcCh := perm[outCh]
		invert := invMask&(1<<uint(outCh)) != 0
		for v := 0; v < 256; v++ {
			x := byte(v)
			if invert {
				x = 255 - x
			}
			lut.fwd[outCh][v] = x
			lut.inv[srcCh][v] = x
		}
		lut.fwdSrc[outCh] = srcCh
		lut.invSrc[srcCh] = uint8(outCh)
	}
	return lut
}

type params struct {
	nx, ny int
	perm   []int   // scrambled position k <- original tile perm[k]
	flip   []uint8 // bit0 horizontal mirror, bit1 vertical mirror
	lut    colorLUT
}

func derive(key string, nx, ny int) params {
	sum := sha256.Sum256([]byte("block-mosaic-v1\x00" + key))
	r := &rng{s: binary.LittleEndian.Uint64(sum[:8])}
	n := nx * ny
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := r.intn(i + 1)
		perm[i], perm[j] = perm[j], perm[i]
	}
	flip := make([]uint8, n)
	for i := range flip {
		// 8 dihedral transforms: 4 mirrors plus 90-degree transposition.
		flip[i] = uint8(r.next() & 7)
	}
	permIdx := r.intn(len(channelPerms))
	invMask := uint8(r.next() & 7)
	return params{
		nx: nx, ny: ny, perm: perm, flip: flip,
		lut: buildColorLUT(channelPerms[permIdx], invMask),
	}
}

func tileBounds(size, n int) []int {
	b := make([]int, n+1)
	for i := 0; i <= n; i++ {
		b[i] = int(math.Round(float64(i) * float64(size) / float64(n)))
	}
	b[0] = 0
	b[n] = size
	for i := 1; i < n; i++ {
		if b[i] < b[i-1] {
			b[i] = b[i-1]
		}
		if b[i] > size {
			b[i] = size
		}
	}
	return b
}

// PadGrid returns the stable tile grid and padded dimensions for an image of
// size w x h. Images are padded (by edge replication) to square tiles of the
// same pixel size, so every tile can be rotated by 90 degrees and the
// transform is lossless at native resolution.
func PadGrid(w, h int) (nx, ny, pw, ph int) {
	nx = GridColumns
	if w <= 0 || h <= 0 {
		return nx, 1, nx, 1
	}
	ny = int(math.Round(float64(nx) * float64(h) / float64(w)))
	if ny < 1 {
		ny = 1
	}
	if ny > maxGridRows {
		ny = maxGridRows
	}
	tw := (w + nx - 1) / nx
	th := (h + ny - 1) / ny
	tile := tw
	if th > tile {
		tile = th
	}
	if tile < 1 {
		tile = 1
	}
	return nx, ny, nx * tile, ny * tile
}

// Obfuscate applies the forward transform and returns the padded BGRA result
// together with its dimensions. The output dimensions are the input dimensions
// rounded up to exact tile multiples.
func Obfuscate(src []byte, w, h int, key string) ([]byte, int, int) {
	nx, ny, pw, ph := PadGrid(w, h)
	if w <= 0 || h <= 0 || len(src) < w*h*4 {
		return make([]byte, 0), 0, 0
	}
	padded := padEdge(src, w, h, pw, ph)
	return transformGrid(padded, pw, ph, key, nx, ny, true), pw, ph
}

// Descramble returns a new w x h BGRA buffer with the inverse transform.
// src may be at the original resolution (or obfuscated padded resolution) or
// any uniformly scaled rendition of the obfuscated image; the grid is
// normalized, so the same transform applies at every scale.
func Descramble(src []byte, w, h int, key string) []byte {
	nx, ny := GridDims(w, h)
	return transformGrid(src, w, h, key, nx, ny, false)
}

// DescrambleGrid is Descramble with an explicit tile grid; callers can try
// neighbouring ny values when a displayed rectangle's aspect has rounding
// noise.
func DescrambleGrid(src []byte, w, h int, key string, nx, ny int) []byte {
	return transformGrid(src, w, h, key, nx, ny, false)
}

func transformGrid(src []byte, w, h int, key string, nx, ny int, forward bool) []byte {
	if w <= 0 || h <= 0 || len(src) < w*h*4 || nx < 1 || ny < 1 {
		return make([]byte, 0)
	}
	p := derive(key, nx, ny)
	out := make([]byte, w*h*4)

	for ty := 0; ty < ny; ty++ {
		for tx := 0; tx < nx; tx++ {
			k := ty*nx + tx
			if k >= len(p.perm) {
				continue
			}
			var srcTile, dstTile int
			if forward {
				srcTile = p.perm[k]
				dstTile = k
			} else {
				srcTile = k
				dstTile = p.perm[k]
			}
			copyTile(out, w, h, dstTile, srcTile, nx, ny,
				src, w, h, p.flip[k], forward, &p.lut)
		}
	}
	return out
}

// padEdge replicates the right/bottom edge pixels into the padding area.
func padEdge(src []byte, w, h, pw, ph int) []byte {
	if pw == w && ph == h {
		out := make([]byte, len(src))
		copy(out, src)
		return out
	}
	out := make([]byte, pw*ph*4)
	for y := 0; y < ph; y++ {
		sy := y
		if sy >= h {
			sy = h - 1
		}
		srow := sy * w * 4
		drow := y * pw * 4
		for x := 0; x < pw; x++ {
			sx := x
			if sx >= w {
				sx = w - 1
			}
			copy(out[drow+x*4:drow+x*4+4], src[srow+sx*4:srow+sx*4+4])
		}
	}
	return out
}

// copyTile copies source tile srcTile into destination tile dstTile. Tile
// geometry is defined in normalized coordinates; destination pixels are
// assigned by rounded integer bounds, while source sampling uses bilinear
// interpolation at the exact fractional tile position. At native resolution
// (where tiles are exact grid multiples) this degenerates to an exact copy;
// at fractional display scales the subpixel phase stays continuous across
// tile boundaries, so reassembled tiles line up smoothly.
func copyTile(dst []byte, dw, dh, dstTile, srcTile, nx, ny int,
	src []byte, sw, sh int, flips uint8, forward bool, lut *colorLUT) {

	dcx := dstTile % nx
	dcy := dstTile / nx
	dx0 := int(math.Round(float64(dcx) * float64(dw) / float64(nx)))
	dx1 := int(math.Round(float64(dcx+1) * float64(dw) / float64(nx)))
	dy0 := int(math.Round(float64(dcy) * float64(dh) / float64(ny)))
	dy1 := int(math.Round(float64(dcy+1) * float64(dh) / float64(ny)))
	if dx1 <= dx0 || dy1 <= dy0 || dw <= 0 || dh <= 0 || sw <= 0 || sh <= 0 {
		return
	}
	if dx0 < 0 {
		dx0 = 0
	}
	if dy0 < 0 {
		dy0 = 0
	}
	if dx1 > dw {
		dx1 = dw
	}
	if dy1 > dh {
		dy1 = dh
	}

	scx := srcTile % nx
	scy := srcTile / nx
	dbW := float64(dw) / float64(nx)
	dbH := float64(dh) / float64(ny)
	dstX0 := float64(dcx) * dbW
	dstY0 := float64(dcy) * dbH
	srcX0 := float64(scx) * float64(sw) / float64(nx)
	srcY0 := float64(scy) * float64(sh) / float64(ny)
	srcW := float64(sw) / float64(nx)
	srcH := float64(sh) / float64(ny)

	for y := dy0; y < dy1; y++ {
		dv := ((float64(y) + 0.5) - dstY0) / dbH
		drow := (y*dw + dx0) * 4
		for x := dx0; x < dx1; x++ {
			du := ((float64(x) + 0.5) - dstX0) / dbW
			var u, v float64
			if forward {
				u, v = inverseUV(du, dv, flips)
			} else {
				u, v = transformUV(du, dv, flips)
				// Resampling of a scaled displayed image blends neighbouring
				// scrambled tiles into a ~1px halo along every tile border.
				// When the rectangle size is not the native padded size, clamp
				// sampling slightly inside the tile so contaminated edge pixels
				// do not show up as a grid of seams after reassembly.
				if (dw%nx != 0 || dh%ny != 0) && srcW > 4 && srcH > 4 {
					insetX := dehaloPixels / srcW
					if insetX > 0.25 {
						insetX = 0.25
					}
					insetY := dehaloPixels / srcH
					if insetY > 0.25 {
						insetY = 0.25
					}
					if u < insetX {
						u = insetX
					} else if u > 1-insetX {
						u = 1 - insetX
					}
					if v < insetY {
						v = insetY
					} else if v > 1-insetY {
						v = 1 - insetY
					}
				}
			}
			sx := srcX0 + u*srcW - 0.5
			sy := srcY0 + v*srcH - 0.5
			if sx < 0 {
				sx = 0
			}
			if sx > float64(sw-1) {
				sx = float64(sw - 1)
			}
			if sy < 0 {
				sy = 0
			}
			if sy > float64(sh-1) {
				sy = float64(sh - 1)
			}
			x0 := int(sx)
			fx := sx - float64(x0)
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			y0 := int(sy)
			fy := sy - float64(y0)
			y1 := y0 + 1
			if y1 >= sh {
				y1 = sh - 1
			}
			i00 := (y0*sw + x0) * 4
			i01 := (y0*sw + x1) * 4
			i10 := (y1*sw + x0) * 4
			i11 := (y1*sw + x1) * 4
			w00 := (1 - fx) * (1 - fy)
			w01 := fx * (1 - fy)
			w10 := (1 - fx) * fy
			w11 := fx * fy
			di := drow + (x-dx0)*4
			for c := 0; c < 3; c++ {
				var val float64
				if forward {
					sc := int(lut.fwdSrc[c])
					val = float64(src[i00+sc])*w00 + float64(src[i01+sc])*w01 +
						float64(src[i10+sc])*w10 + float64(src[i11+sc])*w11
					dst[di+c] = lut.fwd[c][byte(val+0.5)]
				} else {
					sc := int(lut.invSrc[c])
					val = float64(src[i00+sc])*w00 + float64(src[i01+sc])*w01 +
						float64(src[i10+sc])*w10 + float64(src[i11+sc])*w11
					dst[di+c] = lut.inv[c][byte(val+0.5)]
				}
			}
			dst[di+3] = 255
		}
	}
}

// transformUV applies the forward dihedral orientation (transpose, then
// horizontal/vertical mirror) to a normalized tile coordinate.
func transformUV(u, v float64, code uint8) (float64, float64) {
	if code&4 != 0 {
		u, v = v, u
	}
	if code&1 != 0 {
		u = 1 - u
	}
	if code&2 != 0 {
		v = 1 - v
	}
	return u, v
}

// inverseUV is the inverse of transformUV.
func inverseUV(u, v float64, code uint8) (float64, float64) {
	if code&2 != 0 {
		v = 1 - v
	}
	if code&1 != 0 {
		u = 1 - u
	}
	if code&4 != 0 {
		u, v = v, u
	}
	return u, v
}
