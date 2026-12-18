package source

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// decodeBMP decodes uncompressed BMP files (BI_RGB, 8/24/32 bits per pixel).
// The standard library has no BMP decoder, so minimal support is included here
// to cover screenshots and images saved by common tools.
func decodeBMP(data []byte) (*Image, error) {
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, errors.New("bmp: invalid header")
	}
	pixelOffset := int(binary.LittleEndian.Uint32(data[10:14]))
	dibSize := int(binary.LittleEndian.Uint32(data[14:18]))
	if dibSize < 40 || len(data) < 14+dibSize {
		return nil, errors.New("bmp: unsupported DIB header")
	}
	width := int(int32(binary.LittleEndian.Uint32(data[18:22])))
	height := int(int32(binary.LittleEndian.Uint32(data[22:26])))
	planes := binary.LittleEndian.Uint16(data[26:28])
	bpp := int(binary.LittleEndian.Uint16(data[28:30]))
	compression := binary.LittleEndian.Uint32(data[30:34])
	if width <= 0 || height == 0 || planes != 1 {
		return nil, errors.New("bmp: invalid dimensions")
	}
	if compression != 0 {
		return nil, fmt.Errorf("bmp: unsupported compression %d", compression)
	}
	if bpp != 8 && bpp != 24 && bpp != 32 {
		return nil, fmt.Errorf("bmp: unsupported depth %d", bpp)
	}
	if int64(width)*int64(height) > maxImagePixels {
		return nil, errors.New("bmp: image too large")
	}
	topDown := height < 0
	if height < 0 {
		height = -height
	}
	stride := ((width*bpp + 31) / 32) * 4
	if pixelOffset < 0 || pixelOffset+stride*height > len(data) {
		return nil, errors.New("bmp: truncated pixel data")
	}
	var palette []byte
	if bpp == 8 {
		palOff := 14 + dibSize
		palCount := int(binary.LittleEndian.Uint32(data[46:50]))
		if palCount == 0 {
			palCount = 256
		}
		if palOff+palCount*4 > len(data) {
			return nil, errors.New("bmp: truncated palette")
		}
		palette = data[palOff : palOff+palCount*4]
	}
	pix := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		srcY := y
		if !topDown {
			srcY = height - 1 - y
		}
		row := data[pixelOffset+srcY*stride : pixelOffset+srcY*stride+stride]
		out := pix[y*width*4:]
		for x := 0; x < width; x++ {
			o := x * 4
			switch bpp {
			case 24:
				i := x * 3
				out[o] = row[i]
				out[o+1] = row[i+1]
				out[o+2] = row[i+2]
			case 32:
				i := x * 4
				out[o] = row[i]
				out[o+1] = row[i+1]
				out[o+2] = row[i+2]
			case 8:
				idx := int(row[x]) * 4
				if idx+2 >= len(palette) {
					return nil, errors.New("bmp: palette index out of range")
				}
				out[o] = palette[idx]
				out[o+1] = palette[idx+1]
				out[o+2] = palette[idx+2]
			}
			out[o+3] = 255
		}
	}
	return &Image{W: width, H: height, Pixels: pix}, nil
}
