// Package decrypt implements the inverse of the "小番茄图片混淆" pixel
// permutation.
//
// The page's encryption maps a pixel at Hilbert rank i to rank
// (i + offset) mod N, with offset = round(0.618... * N). Decryption is the
// mirror image: out[rank i] = in[rank i + offset]. Applying decryption k times
// therefore gives out[rank i] = in[rank i + k*offset].
//
// The input is a BGRA buffer (as produced by capture or screen crops) and the
// output is BGRA with alpha forced to 255.
package decrypt

import (
	"screen-descrambler/internal/hilbert"
)

// Unscramble returns a new width*height BGRA buffer with the inverse rotation
// applied rounds times. Source pixels are read from src in the same BGRA
// layout. src must have at least width*height*4 bytes.
func Unscramble(src []byte, width, height, rounds int) []byte {
	n := width * height
	out := make([]byte, n*4)
	if n == 0 || len(src) < n*4 {
		return out
	}
	curve := hilbert.Generate(width, height)
	if len(curve) != n {
		return out
	}
	shift := hilbert.TotalShift(width, height, rounds)

	// Two loops avoid a modulo operation in the hot path.
	for i := 0; i < n-shift; i++ {
		srcPos := curve[i+shift]
		dstPos := curve[i]
		si := (srcPos.Y*width + srcPos.X) * 4
		di := (dstPos.Y*width + dstPos.X) * 4
		out[di] = src[si]
		out[di+1] = src[si+1]
		out[di+2] = src[si+2]
		out[di+3] = 255
	}
	for i := n - shift; i < n; i++ {
		srcPos := curve[i+shift-n]
		dstPos := curve[i]
		si := (srcPos.Y*width + srcPos.X) * 4
		di := (dstPos.Y*width + dstPos.X) * 4
		out[di] = src[si]
		out[di+1] = src[si+1]
		out[di+2] = src[si+2]
		out[di+3] = 255
	}
	return out
}

// Scramble applies the forward rotation (used by tests and for generating
// fixtures). It maps rank i -> rank i + shift.
func Scramble(src []byte, width, height, rounds int) []byte {
	n := width * height
	out := make([]byte, n*4)
	if n == 0 || len(src) < n*4 {
		return out
	}
	curve := hilbert.Generate(width, height)
	if len(curve) != n {
		return out
	}
	shift := hilbert.TotalShift(width, height, rounds)

	for i := 0; i < n; i++ {
		srcPos := curve[i]
		dstPos := curve[(i+shift)%n]
		si := (srcPos.Y*width + srcPos.X) * 4
		di := (dstPos.Y*width + dstPos.X) * 4
		out[di] = src[si]
		out[di+1] = src[si+1]
		out[di+2] = src[si+2]
		out[di+3] = 255
	}
	return out
}
