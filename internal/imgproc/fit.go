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
	MinBytes         int    // exact minimum target in bytes (overrides MinKB if > 0)
	MaxBytes         int    // exact maximum target in bytes (overrides MaxKB if > 0)
	TargetBytes      int    // exact byte target (highest quality <= TargetBytes, then 1-byte-exact pad)
	DPI              int    // JFIF/pHYs DPI tag (default 96)
	FitMode          string // "cover", "pad", "contain", "stretch"
	Grayscale        bool
	EnhanceSignature bool
	StripMetadata    bool
	AllowDownscale   bool // allow adaptive shrinking below requested bounds if q=1 still > MaxBytes
	QualityMin       int  // minimum JPEG quality floor (default 15, auto-drops to 1 for tight budgets)
}

// FitResult describes the processed output and how constraints were satisfied.
type FitResult struct {
	Data               []byte         `json:"-"`
	Format             string         `json:"format"`
	Width              int            `json:"width"`
	Height             int            `json:"height"`
	DPI                int            `json:"dpi"`
	SizeBytes          int            `json:"size_bytes"`
	Quality            int            `json:"quality,omitempty"`
	Padded             bool           `json:"padded,omitempty"`
	Downscaled         bool           `json:"downscaled,omitempty"`
	AutoGrayscale      bool           `json:"auto_grayscale,omitempty"`
	ExactMatch         bool           `json:"exact_match,omitempty"`
	MinAchievableBytes int            `json:"min_achievable_bytes,omitempty"`
	InRange            bool           `json:"in_range"`
	Warning            string         `json:"warning,omitempty"`
	BeforeMeta         MetadataReport `json:"before_meta"`
	AfterMeta          MetadataReport `json:"after_meta"`
	LeaksWiped         int            `json:"leaks_wiped"`
}

// FitBytes decodes raw image bytes, applies transforms and metadata scrubbing,
// and solves exact [MinBytes, MaxBytes] / TargetBytes constraints.
func FitBytes(input []byte, opts FitOptions) (FitResult, error) {
	img, beforeMeta, err := Decode(input)
	if err != nil {
		return FitResult{}, err
	}
	return FitImageWithMeta(img, beforeMeta, opts)
}

// FitImageWithMeta processes an already-decoded image using FitOptions.
func FitImageWithMeta(img image.Image, beforeMeta MetadataReport, opts FitOptions) (FitResult, error) {
	minBytes := opts.MinBytes
	if minBytes <= 0 && opts.MinKB > 0 {
		minBytes = opts.MinKB * 1024
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 && opts.MaxKB > 0 {
		maxBytes = opts.MaxKB * 1024
	}
	if opts.TargetBytes > 0 {
		minBytes = opts.TargetBytes
		maxBytes = opts.TargetBytes
	}

	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" || format == "auto" {
		if beforeMeta.Format == "png" && maxBytes == 0 && minBytes == 0 {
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
		allowShrink := opts.AllowDownscale || (maxBytes > 0 && maxBytes < 10*1024)
		if maxBytes > 0 && len(out) > maxBytes && allowShrink {
			scaled := work
			for i := 0; i < 16 && len(out) > maxBytes; i++ {
				nw := int(math.Round(float64(scaled.Bounds().Dx()) * 0.80))
				nh := int(math.Round(float64(scaled.Bounds().Dy()) * 0.80))
				if nw < 1 || nh < 1 {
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
		// Allow aggressive perceptual downscaling automatically when user asks for an exact
		// target or an ultra-small budget (< 10 KB), even if allow_downscale wasn't toggled.
		autoShrink := opts.AllowDownscale || opts.TargetBytes > 0 || (maxBytes > 0 && maxBytes < 10*1024)
		out, q, downscaled, autoGray, w, h, err := solveJPEG(work, minBytes, maxBytes, dpi, qMin, opts.StripMetadata, autoShrink, opts.Grayscale)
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
		res.AutoGrayscale = autoGray
		res.Width = w
		res.Height = h
	}

	res.SizeBytes = len(res.Data)
	res.AfterMeta = InspectMetadata(res.Data)
	if len(beforeMeta.Leaks) > len(res.AfterMeta.Leaks) {
		res.LeaksWiped = len(beforeMeta.Leaks) - len(res.AfterMeta.Leaks)
	}
	if opts.TargetBytes > 0 && res.SizeBytes == opts.TargetBytes {
		res.ExactMatch = true
	}
	if maxBytes > 0 && res.SizeBytes > maxBytes {
		res.InRange = false
		res.MinAchievableBytes = res.SizeBytes
		if format == "jpg" && maxBytes < 650 {
			res.Warning = fmt.Sprintf("physical %s header minimum is ~%d B; requested %d B (%.2f KB) is mathematically impossible for any valid %s file — smallest valid file produced",
				strings.ToUpper(format), res.SizeBytes, maxBytes, float64(maxBytes)/1024.0, strings.ToUpper(format))
		} else {
			res.Warning = fmt.Sprintf("output %d B exceeds max %d B (smallest achievable valid %s produced)", res.SizeBytes, maxBytes, strings.ToUpper(format))
		}
	}
	if minBytes > 0 && res.SizeBytes < minBytes {
		res.InRange = false
		res.Warning = fmt.Sprintf("output %d B is below min %d B", res.SizeBytes, minBytes)
	}
	return res, nil
}

// solveJPEG maximizes perceptual quality inside [minBytes, maxBytes]:
//  1. Full resolution, original color, binary-search quality [qMin, 100]
//  2. Full resolution, original color, ultra-low quality [1, qMin-1]
//  3. Progressive smooth area-average downscale (color, then grayscale if ultra-tight)
//     down to 1x1 so even impossible requests like 0.1 KB return the physical format floor.
func solveJPEG(work *image.NRGBA, minBytes, maxBytes, dpi, qMin int, stripMeta, allowDownscale, alreadyGray bool) (data []byte, quality int, downscaled, autoGray bool, w, h int, err error) {
	w, h = work.Bounds().Dx(), work.Bounds().Dy()
	if maxBytes <= 0 && minBytes <= 0 {
		out, e := EncodeJPEG(work, 90, dpi, stripMeta)
		return out, 90, false, false, w, h, e
	}
	if maxBytes <= 0 {
		out, e := EncodeJPEG(work, 100, dpi, stripMeta)
		return out, 100, false, false, w, h, e
	}

	searchRange := func(img *image.NRGBA, loQ, hiQ int) ([]byte, int, bool, error) {
		lo, hi := loQ, hiQ
		var best []byte
		bestQ := loQ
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
			enc, e := EncodeJPEG(img, loQ, dpi, stripMeta)
			return enc, loQ, false, e
		}
		return best, bestQ, true, nil
	}

	// Tier 1: full resolution, crisp quality range [qMin..100].
	out, q, ok, e := searchRange(work, qMin, 100)
	if e != nil {
		return nil, 0, false, false, w, h, e
	}
	if ok {
		return out, q, false, false, w, h, nil
	}

	// Tier 2: full resolution, allow quality down to 1 before shrinking dimensions.
	if qMin > 1 {
		out, q, ok, e = searchRange(work, 1, qMin-1)
		if e != nil {
			return nil, 0, false, false, w, h, e
		}
		if ok {
			return out, q, false, false, w, h, nil
		}
	}

	if !allowDownscale {
		return out, q, false, false, w, h, nil
	}

	// Tier 3: try luminance-only grayscale at full resolution before sacrificing sharpness.
	var grayWork *image.NRGBA
	if !alreadyGray {
		grayWork = ToGrayscale(work)
		if gOut, gQ, gOk, gErr := searchRange(grayWork, 1, 95); gErr == nil && gOk {
			return gOut, gQ, false, true, w, h, nil
		}
	} else {
		grayWork = work
	}

	// Tier 4: progressive smooth area-average downscale all the way down to physical floor.
	scales := []float64{0.85, 0.72, 0.60, 0.50, 0.40, 0.32, 0.25, 0.18, 0.13, 0.09, 0.06, 0.04, 0.02}
	for _, sc := range scales {
		nw := int(math.Round(float64(w) * sc))
		nh := int(math.Round(float64(h) * sc))
		if nw < 1 {
			nw = 1
		}
		if nh < 1 {
			nh = 1
		}
		cur := Resize(work, nw, nh)
		if cOut, cQ, cOk, cErr := searchRange(cur, 1, 95); cErr == nil && cOk {
			return cOut, cQ, true, false, nw, nh, nil
		}
		if !alreadyGray {
			gCur := ToGrayscale(cur)
			if gOut, gQ, gOk, gErr := searchRange(gCur, 1, 95); gErr == nil && gOk {
				return gOut, gQ, true, true, nw, nh, nil
			}
		}
		if nw == 1 && nh == 1 {
			break
		}
	}

	// Absolute physical minimum floor: 1x1 JPEG at q=1.
	tiny := Resize(grayWork, 1, 1)
	floor, fErr := EncodeJPEG(tiny, 1, dpi, stripMeta)
	if fErr != nil {
		return out, q, true, false, w, h, fErr
	}
	return floor, 1, true, !alreadyGray, 1, 1, nil
}
