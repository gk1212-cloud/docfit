package imgproc

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// ApplyOrientation rotates/flips an image upright according to its EXIF orientation tag (1..8).
func ApplyOrientation(src image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var dst *image.NRGBA
	switch orientation {
	case 2: // flip horizontal
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 3: // rotate 180
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 4: // flip vertical
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 5: // transpose
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 6: // rotate 90 CW
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 7: // transverse
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	case 8: // rotate 270 CW
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	default:
		return src
	}
	return dst
}

// ToNRGBA converts any image.Image onto a white background (flattening alpha cleanly).
func ToNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// Resize resizes src to exact dstW x dstH using area averaging when downscaling
// (prevents aliasing on text/signatures) and bilinear interpolation when upscaling.
func Resize(src image.Image, dstW, dstH int) *image.NRGBA {
	if dstW < 1 {
		dstW = 1
	}
	if dstH < 1 {
		dstH = 1
	}
	sb := ToNRGBA(src)
	srcW, srcH := sb.Bounds().Dx(), sb.Bounds().Dy()
	if srcW == dstW && srcH == dstH {
		return sb
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	xScale := float64(srcW) / float64(dstW)
	yScale := float64(srcH) / float64(dstH)

	if xScale >= 1.0 && yScale >= 1.0 {
		// Box/area averaging for crisp downsampling of scanned text and portraits.
		for y := 0; y < dstH; y++ {
			y0 := float64(y) * yScale
			y1 := float64(y+1) * yScale
			iy0 := int(math.Floor(y0))
			iy1 := int(math.Ceil(y1))
			if iy1 > srcH {
				iy1 = srcH
			}
			for x := 0; x < dstW; x++ {
				x0 := float64(x) * xScale
				x1 := float64(x+1) * xScale
				ix0 := int(math.Floor(x0))
				ix1 := int(math.Ceil(x1))
				if ix1 > srcW {
					ix1 = srcW
				}
				var rSum, gSum, bSum, wSum float64
				for sy := iy0; sy < iy1; sy++ {
					wy := math.Min(float64(sy+1), y1) - math.Max(float64(sy), y0)
					if wy <= 0 {
						continue
					}
					rowOff := sy * sb.Stride
					for sx := ix0; sx < ix1; sx++ {
						wx := math.Min(float64(sx+1), x1) - math.Max(float64(sx), x0)
						if wx <= 0 {
							continue
						}
						w := wx * wy
						off := rowOff + sx*4
						rSum += float64(sb.Pix[off]) * w
						gSum += float64(sb.Pix[off+1]) * w
						bSum += float64(sb.Pix[off+2]) * w
						wSum += w
					}
				}
				dOff := y*dst.Stride + x*4
				if wSum > 0 {
					dst.Pix[dOff] = clampByte(rSum / wSum)
					dst.Pix[dOff+1] = clampByte(gSum / wSum)
					dst.Pix[dOff+2] = clampByte(bSum / wSum)
					dst.Pix[dOff+3] = 255
				}
			}
		}
		return dst
	}

	// Bilinear interpolation for upscaling or mixed axes.
	for y := 0; y < dstH; y++ {
		fy := (float64(y)+0.5)*yScale - 0.5
		if fy < 0 {
			fy = 0
		}
		if fy > float64(srcH-1) {
			fy = float64(srcH - 1)
		}
		y0 := int(fy)
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		wy := fy - float64(y0)
		for x := 0; x < dstW; x++ {
			fx := (float64(x)+0.5)*xScale - 0.5
			if fx < 0 {
				fx = 0
			}
			if fx > float64(srcW-1) {
				fx = float64(srcW - 1)
			}
			x0 := int(fx)
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			wx := fx - float64(x0)

			o00 := y0*sb.Stride + x0*4
			o10 := y0*sb.Stride + x1*4
			o01 := y1*sb.Stride + x0*4
			o11 := y1*sb.Stride + x1*4
			dOff := y*dst.Stride + x*4
			for c := 0; c < 3; c++ {
				top := float64(sb.Pix[o00+c])*(1-wx) + float64(sb.Pix[o10+c])*wx
				bot := float64(sb.Pix[o01+c])*(1-wx) + float64(sb.Pix[o11+c])*wx
				dst.Pix[dOff+c] = clampByte(top*(1-wy) + bot*wy)
			}
			dst.Pix[dOff+3] = 255
		}
	}
	return dst
}

// FitImage fits src into targetW x targetH according to mode:
//   - "cover":   scales to fill and center-crops (great for passport photos)
//   - "pad":     scales to fit inside and pads with crisp white (great for signatures)
//   - "contain": scales down/up to fit within targetW x targetH preserving aspect ratio
//   - "stretch": forces exact targetW x targetH without preserving aspect ratio
func FitImage(src image.Image, targetW, targetH int, mode string) *image.NRGBA {
	flat := ToNRGBA(src)
	srcW, srcH := flat.Bounds().Dx(), flat.Bounds().Dy()
	if targetW <= 0 && targetH <= 0 {
		return flat
	}
	if targetW <= 0 {
		targetW = int(math.Round(float64(srcW) * float64(targetH) / float64(srcH)))
	}
	if targetH <= 0 {
		targetH = int(math.Round(float64(srcH) * float64(targetW) / float64(srcW)))
	}
	if targetW < 1 {
		targetW = 1
	}
	if targetH < 1 {
		targetH = 1
	}

	switch mode {
	case "stretch":
		return Resize(flat, targetW, targetH)
	case "cover":
		scale := math.Max(float64(targetW)/float64(srcW), float64(targetH)/float64(srcH))
		nw := int(math.Round(float64(srcW) * scale))
		nh := int(math.Round(float64(srcH) * scale))
		resized := Resize(flat, nw, nh)
		offX := (nw - targetW) / 2
		offY := (nh - targetH) / 2
		dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
		draw.Draw(dst, dst.Bounds(), resized, image.Pt(offX, offY), draw.Src)
		return dst
	case "contain":
		scale := math.Min(float64(targetW)/float64(srcW), float64(targetH)/float64(srcH))
		if scale >= 1.0 {
			return flat
		}
		nw := int(math.Round(float64(srcW) * scale))
		nh := int(math.Round(float64(srcH) * scale))
		return Resize(flat, nw, nh)
	default: // "pad"
		scale := math.Min(float64(targetW)/float64(srcW), float64(targetH)/float64(srcH))
		nw := int(math.Round(float64(srcW) * scale))
		nh := int(math.Round(float64(srcH) * scale))
		resized := Resize(flat, nw, nh)
		dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
		draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
		offX := (targetW - nw) / 2
		offY := (targetH - nh) / 2
		draw.Draw(dst, image.Rect(offX, offY, offX+nw, offY+nh), resized, image.Point{}, draw.Src)
		return dst
	}
}

// ToGrayscale converts an image to luminance grayscale (still NRGBA for uniform encoding).
func ToGrayscale(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for i := 0; i < len(src.Pix); i += 4 {
		y := clampByte(0.299*float64(src.Pix[i]) + 0.587*float64(src.Pix[i+1]) + 0.114*float64(src.Pix[i+2]))
		dst.Pix[i] = y
		dst.Pix[i+1] = y
		dst.Pix[i+2] = y
		dst.Pix[i+3] = 255
	}
	return dst
}

// EnhanceSignature whitens uneven paper/shadow backgrounds and deepens ink strokes
// using a percentile-based background estimate and smooth S-curve contrast stretch.
// Ideal for phone photos of handwritten signatures required by exam/ID portals.
func EnhanceSignature(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	// Compute luminance histogram to find typical paper brightness (80th percentile).
	var hist [256]int
	gray := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*src.Stride + x*4
			l := int(math.Round(0.299*float64(src.Pix[off]) + 0.587*float64(src.Pix[off+1]) + 0.114*float64(src.Pix[off+2])))
			if l < 0 {
				l = 0
			} else if l > 255 {
				l = 255
			}
			gray[y*w+x] = uint8(l)
			hist[l]++
		}
	}
	total := w * h
	whiteCut := float64(percentile(hist, total, 0.72))
	blackCut := float64(percentile(hist, total, 0.03))
	// Ensure sensible contrast window even if signature is on already-white paper.
	if whiteCut < 120 {
		whiteCut = 180
	}
	if whiteCut-blackCut < 40 {
		blackCut = math.Max(0, whiteCut-80)
	}
	// Make paper aggressively crisp white (pull threshold down slightly).
	whitePoint := whiteCut * 0.90
	if whitePoint <= blackCut+10 {
		whitePoint = blackCut + 10
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			l := float64(gray[y*w+x])
			norm := (l - blackCut) / (whitePoint - blackCut)
			if norm < 0 {
				norm = 0
			} else if norm > 1 {
				norm = 1
			}
			// Gentle gamma to deepen ink while keeping anti-aliased edges smooth.
			if norm < 0.75 {
				norm = math.Pow(norm, 1.35)
			} else {
				norm = 1.0
			}
			v := clampByte(norm * 255.0)
			off := y*dst.Stride + x*4
			dst.Pix[off] = v
			dst.Pix[off+1] = v
			dst.Pix[off+2] = v
			dst.Pix[off+3] = 255
		}
	}
	return dst
}

func percentile(hist [256]int, total int, p float64) int {
	target := int(float64(total) * p)
	cum := 0
	for i := 0; i < 256; i++ {
		cum += hist[i]
		if cum >= target {
			return i
		}
	}
	return 255
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}
