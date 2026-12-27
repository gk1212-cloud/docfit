package imgproc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
)

// Decode decodes JPEG, PNG, GIF, or uncompressed 24/32-bit BMP images,
// automatically applying EXIF orientation so phone photos stand upright.
func Decode(data []byte) (image.Image, MetadataReport, error) {
	meta := InspectMetadata(data)
	var img image.Image
	var err error
	if meta.Format == "bmp" {
		img, err = decodeBMP(data)
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, meta, fmt.Errorf("decode %s image: %w", meta.Format, err)
	}
	if meta.Orientation > 1 {
		img = ApplyOrientation(img, meta.Orientation)
	}
	b := img.Bounds()
	meta.Width = b.Dx()
	meta.Height = b.Dy()
	return img, meta, nil
}

// EncodeJPEG encodes img as baseline JPEG with optional metadata stripping and exact JFIF DPI.
func EncodeJPEG(img image.Image, quality, dpi int, stripMeta bool) ([]byte, error) {
	if quality < 1 {
		quality = 1
	} else if quality > 100 {
		quality = 100
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if stripMeta || dpi > 0 {
		cleaned, err := StripAndSetJPEGDPI(out, dpi)
		if err != nil {
			return nil, err
		}
		out = cleaned
	}
	return out, nil
}

// EncodePNG encodes img as PNG with optional metadata stripping and exact pHYs DPI.
func EncodePNG(img image.Image, dpi int, stripMeta bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if stripMeta || dpi > 0 {
		cleaned, err := StripAndSetPNGDPI(out, dpi)
		if err != nil {
			return nil, err
		}
		out = cleaned
	}
	return out, nil
}

// decodeBMP decodes uncompressed 24-bit and 32-bit BMP files with zero external dependencies.
func decodeBMP(data []byte) (image.Image, error) {
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, fmt.Errorf("invalid BMP header")
	}
	pixelOffset := int(binary.LittleEndian.Uint32(data[10:14]))
	width := int(int32(binary.LittleEndian.Uint32(data[18:22])))
	rawHeight := int(int32(binary.LittleEndian.Uint32(data[22:26])))
	bpp := int(binary.LittleEndian.Uint16(data[28:30]))
	compression := binary.LittleEndian.Uint32(data[30:34])
	if compression != 0 && compression != 3 {
		return nil, fmt.Errorf("unsupported BMP compression %d", compression)
	}
	if bpp != 24 && bpp != 32 {
		return nil, fmt.Errorf("unsupported BMP bit depth %d (supported: 24, 32)", bpp)
	}
	topDown := false
	height := rawHeight
	if height < 0 {
		topDown = true
		height = -height
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid BMP dimensions %dx%d", width, height)
	}
	rowBytes := ((bpp*width + 31) / 32) * 4
	if pixelOffset+rowBytes*height > len(data) {
		return nil, fmt.Errorf("truncated BMP pixel data")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	step := bpp / 8
	for y := 0; y < height; y++ {
		sy := height - 1 - y
		if topDown {
			sy = y
		}
		rowStart := pixelOffset + sy*rowBytes
		for x := 0; x < width; x++ {
			off := rowStart + x*step
			b := data[off]
			g := data[off+1]
			r := data[off+2]
			a := uint8(255)
			if step == 4 {
				a = data[off+3]
				if a == 0 {
					a = 255
				}
			}
			dst.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst, nil
}
