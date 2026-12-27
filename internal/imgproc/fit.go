package imgproc

import (
	"fmt"
	"image"
	"math"
	"strings"
)

// FitOptions configures image fitting, enhancement, metadata scrubbing, and exact byte targets.
type FitOptions struct {
	Format           string // "jpg" or "png"
	Width            int    // exact target width (0 = keep/use MaxWidth)
	Height           int    // exact target height (0 = keep/use MaxHeight)
	MaxWidth         int    // upper bound when Width == 0
	MaxHeight        int    // upper bound when Height == 0
	MinKB            int    // minimum target size in KB (1024 bytes)
	MaxKB            int    // maximum target size in KB (1024 bytes)
	DPI              int    // JFIF/pHYs DPI tag (default 96)
	FitMode          string // "cover", "pad", "contain", "stretch"
	Grayscale        bool
	EnhanceSignature bool
	StripMetadata    bool
	AllowDownscale   bool // allow adaptive shrinking below requested bounds if q=15 still > MaxKB
	QualityMin       int  // minimum JPEG quality floor (default 15)
}

// FitResult describes the processed output and how constraints were satisfied.
type FitResult struct {
	Data       []byte         `json:"-"`
	Format     string         `json:"format"`
	Width      int            `json:"width"`
	Height     int            `json:"height"`
	DPI        int            `json:"dpi"`
	SizeBytes  int            `json:"size_bytes"`
	Quality    int            `json:"quality,omitempty"`
	Padded     bool           `json:"padded,omitempty"`
	Downscaled bool           `json:"downscaled,omitempty"`
	InRange    bool           `json:"in_range"`
	Warning    string         `json:"warning,omitempty"`
	BeforeMeta MetadataReport `json:"before_meta"`
	AfterMeta  MetadataReport `json:"after_meta"`
	LeaksWiped int            `json:"leaks_wiped"`
}

// FitBytes decodes raw image bytes, applies transforms and metadata scrubbing,
// and solves exact [MinKB, MaxKB] byte bounds.
func FitBytes(input []byte, opts FitOptions) (FitResult, error) {
	img, beforeMeta, err := Decode(input)
	if err != nil {
		return FitResult{}, err
	}
	return FitImageWithMeta(img, beforeMeta, opts)
}

// FitImageWithMeta processes an already-decoded image using FitOptions.
func FitImageWithMeta(img image.Image, beforeMeta MetadataReport, opts FitOptions) (FitResult, error) {
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" || format == "auto" {
		if beforeMeta.Format == "png" && opts.MaxKB == 0 && opts.MinKB == 0 {
			format = "png"
		} else {
			format = "jpg"
		}
	}
	if format == "jpeg" {
		format = "jpg"
	}
	if format != "jpg" && format != "png" {
		return FitResult{}, fmt.Errorf("unsupported image output format %q", format)
	}
	dpi := opts.DPI
	if dpi <= 0 {
		if beforeMeta.DPI > 0 {
			dpi = beforeMeta.DPI
		} else {
			dpi = 200
		}
	}
	qMin := opts.QualityMin
	if qMin <= 0 {
		qMin = 15
	}
	mode := opts.FitMode
	if mode == "" {
		if opts.Width > 0 && opts.Height > 0 {
			mode = "cover"
		} else {
			mode = "contain"
		}
	}

	if opts.Width > MaxImageDimension || opts.Height > MaxImageDimension || opts.MaxWidth > MaxImageDimension || opts.MaxHeight > MaxImageDimension {
		return FitResult{}, fmt.Errorf("requested dimensions exceed safety limit (%d px)", MaxImageDimension)
	}
	var work *image.NRGBA
	if opts.Width > 0 || opts.Height > 0 {
		work = FitImage(img, opts.Width, opts.Height, mode)
	} else if opts.MaxWidth > 0 || opts.MaxHeight > 0 {
		work = FitImage(img, opts.MaxWidth, opts.MaxHeight, "contain")
	} else {
		work = ToNRGBA(img)
	}

	if opts.EnhanceSignature {
		work = EnhanceSignature(work)
	}
	if opts.Grayscale {
		work = ToGrayscale(work)
	}

	minBytes := opts.MinKB * 1024
	maxBytes := opts.MaxKB * 1024
	res := FitResult{
		Format:     format,
		Width:      work.Bounds().Dx(),
		Height:     work.Bounds().Dy(),
		DPI:        dpi,
		BeforeMeta: beforeMeta,
		InRange:    true,
	}

	if format == "png" {
		out, err := EncodePNG(work, dpi, opts.StripMetadata)
		if err != nil {
			return FitResult{}, err
		}
		if maxBytes > 0 && len(out) > maxBytes && opts.AllowDownscale {
			scaled := work
			for i := 0; i < 8 && len(out) > maxBytes; i++ {
				nw := int(math.Round(float64(scaled.Bounds().Dx()) * 0.85))
				nh := int(math.Round(float64(scaled.Bounds().Dy()) * 0.85))
				if nw < 64 || nh < 64 {
					break
				}
				scaled = Resize(work, nw, nh)
				out, err = EncodePNG(scaled, dpi, opts.StripMetadata)
				if err != nil {
					return FitResult{}, err
				}
				res.Downscaled = true
				res.Width = nw
				res.Height = nh
			}
		}
		if minBytes > 0 && len(out) < minBytes {
			out = PadPNGToMinBytes(out, minBytes)
			res.Padded = true
		}
		res.Data = out
	} else {
		out, q, downscaled, w, h, err := solveJPEG(work, minBytes, maxBytes, dpi, qMin, opts.StripMetadata, opts.AllowDownscale)
		if err != nil {
			return FitResult{}, err
		}
		if minBytes > 0 && len(out) < minBytes {
			out = PadJPEGToMinBytes(out, minBytes)
			res.Padded = true
		}
		res.Data = out
		res.Quality = q
		res.Downscaled = downscaled
		res.Width = w
		res.Height = h
	}

	res.SizeBytes = len(res.Data)
	res.AfterMeta = InspectMetadata(res.Data)
	if len(beforeMeta.Leaks) > len(res.AfterMeta.Leaks) {
		res.LeaksWiped = len(beforeMeta.Leaks) - len(res.AfterMeta.Leaks)
	}
	if maxBytes > 0 && res.SizeBytes > maxBytes {
		res.InRange = false
		res.Warning = fmt.Sprintf("output %d B exceeds max %d B (try enabling downscale or lowering dimensions)", res.SizeBytes, maxBytes)
	}
	if minBytes > 0 && res.SizeBytes < minBytes {
		res.InRange = false
		res.Warning = fmt.Sprintf("output %d B is below min %d B", res.SizeBytes, minBytes)
	}
	return res, nil
}

// solveJPEG binary-searches JPEG quality to pick the HIGHEST quality that fits
// inside [minBytes, maxBytes], optionally downscaling if qMin still exceeds maxBytes.
func solveJPEG(work *image.NRGBA, minBytes, maxBytes, dpi, qMin int, stripMeta, allowDownscale bool) (data []byte, quality int, downscaled bool, w, h int, err error) {
	w, h = work.Bounds().Dx(), work.Bounds().Dy()
	// No size limit: encode crisp high quality.
	if maxBytes <= 0 && minBytes <= 0 {
		out, e := EncodeJPEG(work, 90, dpi, stripMeta)
		return out, 90, false, w, h, e
	}

	// Only a minimum target: encode at max quality; caller pads if still under.
	if maxBytes <= 0 {
		out, e := EncodeJPEG(work, 100, dpi, stripMeta)
		return out, 100, false, w, h, e
	}

	trySearch := func(img *image.NRGBA) ([]byte, int, bool, error) {
		lo, hi := qMin, 100
		var best []byte
		bestQ := qMin
		found := false
		for lo <= hi {
			mid := (lo + hi) / 2
			enc, e := EncodeJPEG(img, mid, dpi, stripMeta)
			if e != nil {
				return nil, 0, false, e
			}
			if len(enc) <= maxBytes {
				best = enc
				bestQ = mid
				found = true
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		if !found {
			// Return qMin attempt so caller knows smallest achievable at current dims.
			enc, e := EncodeJPEG(img, qMin, dpi, stripMeta)
			return enc, qMin, false, e
		}
		return best, bestQ, true, nil
	}

	out, q, ok, e := trySearch(work)
	if e != nil {
		return nil, 0, false, w, h, e
	}
	if ok || !allowDownscale {
		// If below minBytes and max allows higher quality, q=100 was already tried when ok==true.
		return out, q, false, w, h, nil
	}

	// Adaptive downscale fallback while preserving aspect ratio.
	cur := work
	for i := 0; i < 10; i++ {
		nw := int(math.Round(float64(cur.Bounds().Dx()) * 0.85))
		nh := int(math.Round(float64(cur.Bounds().Dy()) * 0.85))
		if nw < 64 || nh < 64 {
			break
		}
		cur = Resize(work, nw, nh)
		out, q, ok, e = trySearch(cur)
		if e != nil {
			return nil, 0, true, nw, nh, e
		}
		w, h = nw, nh
		downscaled = true
		if ok {
			return out, q, true, w, h, nil
		}
	}
	return out, q, downscaled, w, h, nil
}
