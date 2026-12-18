package source

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
)

// ImageSize returns the pixel dimensions of an image file using only its
// header, avoiding a full decode for files that cannot match the candidate
// rectangle's aspect ratio.
func ImageSize(path string) (w, h int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, _, cfgErr := image.DecodeConfig(f)
	if cfgErr == nil {
		return cfg.Width, cfg.Height, nil
	}
	if strings.EqualFold(filepath.Ext(path), ".bmp") {
		data, rerr := os.ReadFile(path)
		if rerr == nil {
			if im, berr := decodeBMP(data); berr == nil {
				return im.W, im.H, nil
			}
		}
	}
	return 0, 0, cfgErr
}

// maxImagePixels rejects absurdly large files before allocating a BGRA buffer.
const maxImagePixels = 40_000_000

// Image is a decoded top-down BGRA image.
type Image struct {
	W, H   int
	Pixels []byte
}

// LoadImage reads an image file into an Image. PNG, JPEG, GIF and the common
// uncompressed BMP variants are supported.
func LoadImage(path string) (*Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		if strings.EqualFold(filepath.Ext(path), ".bmp") {
			if bmp, berr := decodeBMP(data); berr == nil {
				return bmp, nil
			}
		}
		return nil, err
	}
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("source: empty image")
	}
	if int64(w)*int64(h) > maxImagePixels {
		return nil, fmt.Errorf("source: image too large (%dx%d)", w, h)
	}
	pix := make([]byte, w*h*4)
	fastConvert(pix, w, im, b.Min.X, b.Min.Y)
	return &Image{W: w, H: h, Pixels: pix}, nil
}

// fastConvert copies im into a top-down BGRA buffer with opaque alpha. It has
// direct paths for the concrete image types produced by the standard decoders
// and falls back to the generic At accessor otherwise.
func fastConvert(dst []byte, w int, im image.Image, minX, minY int) {
	switch src := im.(type) {
	case *image.NRGBA:
		for y := 0; y < src.Rect.Dy(); y++ {
			start := (src.Rect.Min.Y+y)*src.Stride + src.Rect.Min.X*4
			row := src.Pix[start:]
			out := dst[y*w*4:]
			for x := 0; x < w; x++ {
				i := x * 4
				out[i] = row[i+2]
				out[i+1] = row[i+1]
				out[i+2] = row[i]
				out[i+3] = 255
			}
		}
		return
	case *image.RGBA:
		for y := 0; y < src.Rect.Dy(); y++ {
			start := (src.Rect.Min.Y+y)*src.Stride + src.Rect.Min.X*4
			row := src.Pix[start:]
			out := dst[y*w*4:]
			for x := 0; x < w; x++ {
				i := x * 4
				out[i] = row[i+2]
				out[i+1] = row[i+1]
				out[i+2] = row[i]
				out[i+3] = 255
			}
		}
		return
	}
	b := im.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := im.At(minX+x, minY+y).RGBA()
			i := (y*w + x) * 4
			dst[i] = byte(bl >> 8)
			dst[i+1] = byte(g >> 8)
			dst[i+2] = byte(r >> 8)
			dst[i+3] = 255
		}
	}
}
