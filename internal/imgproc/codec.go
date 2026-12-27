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

const (
	// MaxImageBytes caps raw encoded image inputs to prevent memory exhaustion.
	MaxImageBytes = 50 << 20 // 50 MB
	// MaxImageDimension rejects abnormally wide/tall decompression-bomb headers.
	MaxImageDimension = 12000
	// MaxImagePixels caps total decoded pixel count (~64 MP ≈ 256 MB NRGBA max).
	MaxImagePixels int64 = 64_000_000
)

// Decode decodes JPEG, PNG, GIF, or uncompressed 24/32-bit BMP images with
// header bounds checks to block decompression bombs, automatically applying
// EXIF orientation so phone photos stand upright.
func Decode(data []byte) (image.Image, MetadataReport, error) {
	if len(data) == 0 {
		return nil, MetadataReport{}, fmt.Errorf("empty image input")
	}
	if len(data) > MaxImageBytes {
		return nil, MetadataReport{}, fmt.Errorf("image exceeds maximum allowed size (%d MB)", MaxImageBytes>>20)
	}
	meta := InspectMetadata(data)
	var img image.Image
	var err error
	if meta.Format == "bmp" {
		img, err = decodeBMP(data)
	} else {
		// Pre-flight header check before allocating full pixel buffer.
		cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(data))
		if cfgErr != nil {
			return nil, meta, fmt.Errorf("invalid %s image header: %w", meta.Format, cfgErr)
		}
		if err := validateDimensions(cfg.Width, cfg.Height); err != nil {
			return nil, meta, err
		}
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

func validateDimensions(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("invalid image dimensions %dx%d", w, h)
	}
	if w > MaxImageDimension || h > MaxImageDimension {
		return fmt.Errorf("image dimensions %dx%d exceed safety limit (%d px)", w, h, MaxImageDimension)
	}
	if int64(w)*int64(h) > MaxImagePixels {
		return fmt.Errorf("image pixel count %dx%d exceeds safety limit (%d MP)", w, h, MaxImagePixels/1_000_000)
	}
	return nil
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

// decodeBMP decodes uncompressed 24-bit and 32-bit BMP files with overflow-safe
// bounds checking and zero external dependencies.
func decodeBMP(data []byte) (image.Image, error) {
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, fmt.Errorf("invalid BMP header")
	}
	pixelOffset := int64(binary.LittleEndian.Uint32(data[10:14]))
	width := int(int32(binary.LittleEndian.Uint32(data[18:22])))
	rawHeight := int64(int32(binary.LittleEndian.Uint32(data[22:26])))
	bpp := int(binary.LittleEndian.Uint16(data[28:30]))
	compression := binary.LittleEndian.Uint32(data[30:34])
	if compression != 0 && compression != 3 {
		return nil, fmt.Errorf("unsupported BMP compression %d", compression)
	}
	if bpp != 24 && bpp != 32 {
		return nil, fmt.Errorf("unsupported BMP bit depth %d (supported: 24, 32)", bpp)
	}
	if rawHeight == -2147483648 || rawHeight == 0 {
		return nil, fmt.Errorf("invalid BMP height")
	}
	topDown := false
	height := int(rawHeight)
	if rawHeight < 0 {
		topDown = true
		height = int(-rawHeight)
	}
	if err := validateDimensions(width, height); err != nil {
		return nil, err
	}
	rowBytes := ((int64(bpp)*int64(width) + 31) / 32) * 4
	if pixelOffset < 54 || pixelOffset+rowBytes*int64(height) > int64(len(data)) {
		return nil, fmt.Errorf("truncated or invalid BMP pixel data")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	step := int64(bpp / 8)
	for y := 0; y < height; y++ {
		sy := height - 1 - y
		if topDown {
			sy = y
		}
		rowStart := pixelOffset + int64(sy)*rowBytes
		for x := 0; x < width; x++ {
			off := rowStart + int64(x)*step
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
