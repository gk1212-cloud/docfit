// Package pdfproc implements zero-dependency PDF 1.4 generation from images,
// PDF metadata inspection and scrubbing, embedded JPEG re-compression, and PDF merging.
package pdfproc

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/gk1212-cloud/docfit/internal/imgproc"
)

// PageOptions controls how images are placed into a PDF and target byte bounds.
type PageOptions struct {
	PageSize         string // "a4", "letter", or "fit"
	MarginPt         float64
	DPI              int
	MinKB            int
	MaxKB            int
	MinBytes         int // exact byte minimum (overrides MinKB if > 0)
	MaxBytes         int // exact byte maximum (overrides MaxKB if > 0)
	TargetBytes      int // exact byte target (1-byte precision when physically achievable)
	Grayscale        bool
	EnhanceSignature bool
	StripMetadata    bool
	QualityMin       int
}

// BuildResult summarizes the generated PDF.
type BuildResult struct {
	Data               []byte `json:"-"`
	Pages              int    `json:"pages"`
	SizeBytes          int    `json:"size_bytes"`
	Quality            int    `json:"quality,omitempty"`
	DPI                int    `json:"dpi"`
	Downscaled         bool   `json:"downscaled,omitempty"`
	Padded             bool   `json:"padded,omitempty"`
	ExactMatch         bool   `json:"exact_match,omitempty"`
	MinAchievableBytes int    `json:"min_achievable_bytes,omitempty"`
	InRange            bool   `json:"in_range"`
	Warning            string `json:"warning,omitempty"`
}

const (
	a4WidthPt      = 595.28
	a4HeightPt     = 841.89
	letterWidthPt  = 612.00
	letterHeightPt = 792.00
)

type pdfImage struct {
	jpegBytes []byte
	imgW      int
	imgH      int
	pageW     float64
	pageH     float64
	drawW     float64
	drawH     float64
	drawX     float64
	drawY     float64
}

// BuildFromImages creates a spec-compliant PDF 1.4 containing one page per image,
// solving joint JPEG quality + optional downscale to hit exact [MinBytes, MaxBytes] / TargetBytes.
func BuildFromImages(images []image.Image, opts PageOptions) (BuildResult, error) {
	if len(images) == 0 {
		return BuildResult{}, fmt.Errorf("at least one image is required")
	}
	pageSize := strings.ToLower(strings.TrimSpace(opts.PageSize))
	if pageSize == "" {
		pageSize = "a4"
	}
	dpi := opts.DPI
	if dpi <= 0 {
		dpi = 200
	}
	qMin := opts.QualityMin
	if qMin <= 0 {
		qMin = 15
	}
	margin := opts.MarginPt
	if margin == 0 && pageSize != "fit" {
		margin = 18 // clean ~0.25in margin
	}

	// Prepare normalized base images capped to sensible pixel dimensions for pageSize & DPI.
	bases := make([]*image.NRGBA, len(images))
	for i, src := range images {
		work := imgproc.ToNRGBA(src)
		if opts.EnhanceSignature {
			work = imgproc.EnhanceSignature(work)
		}
		if opts.Grayscale {
			work = imgproc.ToGrayscale(work)
		}
		maxW, maxH := pageMaxPixels(pageSize, dpi, margin, work.Bounds().Dx(), work.Bounds().Dy())
		if maxW > 0 && maxH > 0 {
			work = imgproc.FitImage(work, maxW, maxH, "contain")
		}
		bases[i] = work
	}

	prepareScaled := func(scale float64, forceGray bool) []*image.NRGBA {
		scaled := make([]*image.NRGBA, len(bases))
		for i, base := range bases {
			cur := base
			if scale < 0.999 {
				nw := int(math.Round(float64(base.Bounds().Dx()) * scale))
				nh := int(math.Round(float64(base.Bounds().Dy()) * scale))
				if nw < 1 {
					nw = 1
				}
				if nh < 1 {
					nh = 1
				}
				cur = imgproc.Resize(base, nw, nh)
			}
			if forceGray && !opts.Grayscale {
				cur = imgproc.ToGrayscale(cur)
			}
			scaled[i] = cur
		}
		return scaled
	}

	encodeAll := func(scaled []*image.NRGBA, quality int) ([]byte, error) {
		items := make([]pdfImage, len(scaled))
		for i, cur := range scaled {
			jbytes, err := imgproc.EncodeJPEG(cur, quality, dpi, true)
			if err != nil {
				return nil, err
			}
			iw, ih := cur.Bounds().Dx(), cur.Bounds().Dy()
			pw, ph, dx, dy, dw, dh := layoutPage(pageSize, margin, dpi, iw, ih)
			items[i] = pdfImage{
				jpegBytes: jbytes,
				imgW:      iw,
				imgH:      ih,
				pageW:     pw,
				pageH:     ph,
				drawX:     dx,
				drawY:     dy,
				drawW:     dw,
				drawH:     dh,
			}
		}
		return assembleImagePDF(items), nil
	}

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

	res := BuildResult{
		Pages:   len(bases),
		DPI:     dpi,
		InRange: true,
	}

	if maxBytes <= 0 {
		q := 88
		if minBytes > 0 {
			q = 100
		}
		data, err := encodeAll(prepareScaled(1.0, false), q)
		if err != nil {
			return BuildResult{}, err
		}
		if minBytes > 0 && len(data) < minBytes {
			data = padPDFToMinBytes(data, minBytes)
			res.Padded = true
		}
		res.Data = data
		res.Quality = q
		res.SizeBytes = len(data)
		if opts.TargetBytes > 0 && res.SizeBytes == opts.TargetBytes {
			res.ExactMatch = true
		}
		return res, nil
	}

	// Search quality & scale tiers progressively down to the physical PDF floor.
	scales := []float64{1.0, 0.85, 0.72, 0.60, 0.48, 0.38, 0.30, 0.22, 0.15, 0.10, 0.06, 0.03, 0.01}
	var bestData []byte
	bestQ := qMin
	bestScale := 1.0
	found := false

	for _, sc := range scales {
		qFloor := qMin
		if sc < 0.999 || maxBytes < 10*1024 {
			qFloor = 1
		}
		scaled := prepareScaled(sc, false)
		minTry, err := encodeAll(scaled, qFloor)
		if err != nil {
			return BuildResult{}, err
		}
		if len(minTry) > maxBytes {
			// Also try grayscale at this scale when budget is ultra-tight.
			if maxBytes < 15*1024 {
				gScaled := prepareScaled(sc, true)
				if gTry, gErr := encodeAll(gScaled, 1); gErr == nil && len(gTry) <= maxBytes {
					scaled = gScaled
					minTry = gTry
				} else {
					if bestData == nil || len(gTry) < len(bestData) {
						bestData = gTry
						bestQ = 1
						bestScale = sc
					}
					continue
				}
			} else {
				bestData = minTry
				bestQ = qFloor
				bestScale = sc
				continue
			}
		}
		lo, hi := qFloor, 96
		bestData = minTry
		bestQ = qFloor
		bestScale = sc
		found = true
		for lo <= hi {
			mid := (lo + hi) / 2
			candidate, err := encodeAll(scaled, mid)
			if err != nil {
				return BuildResult{}, err
			}
			if len(candidate) <= maxBytes {
				bestData = candidate
				bestQ = mid
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		break
	}

	if minBytes > 0 && len(bestData) < minBytes {
		bestData = padPDFToMinBytes(bestData, minBytes)
		res.Padded = true
	}

	res.Data = bestData
	res.Quality = bestQ
	res.SizeBytes = len(bestData)
	res.Downscaled = bestScale < 0.999
	if opts.TargetBytes > 0 && res.SizeBytes == opts.TargetBytes {
		res.ExactMatch = true
	}
	if !found || (maxBytes > 0 && len(bestData) > maxBytes) {
		res.InRange = false
		res.MinAchievableBytes = len(bestData)
		if maxBytes < 1100 {
			res.Warning = fmt.Sprintf("physical PDF header + image minimum is ~%d B; requested %d B (%.2f KB) is mathematically impossible for any valid PDF — smallest valid PDF produced", len(bestData), maxBytes, float64(maxBytes)/1024.0)
		} else {
			res.Warning = fmt.Sprintf("PDF is %d B (target max %d B); smallest achievable valid PDF produced", len(bestData), maxBytes)
		}
	}
	if minBytes > 0 && len(bestData) < minBytes {
		res.InRange = false
		res.Warning = fmt.Sprintf("PDF is %d B (target min %d B)", len(bestData), minBytes)
	}
	return res, nil
}

func pageMaxPixels(pageSize string, dpi int, marginPt float64, imgW, imgH int) (int, int) {
	if pageSize == "fit" {
		return imgW, imgH
	}
	pw, ph := a4WidthPt, a4HeightPt
	if pageSize == "letter" {
		pw, ph = letterWidthPt, letterHeightPt
	}
	if imgW > imgH {
		pw, ph = ph, pw
	}
	availW := pw - 2*marginPt
	availH := ph - 2*marginPt
	if availW < 72 {
		availW = pw
	}
	if availH < 72 {
		availH = ph
	}
	maxW := int(math.Round(availW / 72.0 * float64(dpi)))
	maxH := int(math.Round(availH / 72.0 * float64(dpi)))
	if maxW < 400 {
		maxW = 400
	}
	if maxH < 400 {
		maxH = 400
	}
	return maxW, maxH
}

func layoutPage(pageSize string, marginPt float64, dpi, imgW, imgH int) (pw, ph, dx, dy, dw, dh float64) {
	if pageSize == "fit" {
		pw = float64(imgW) * 72.0 / float64(dpi)
		ph = float64(imgH) * 72.0 / float64(dpi)
		return pw, ph, 0, 0, pw, ph
	}
	pw, ph = a4WidthPt, a4HeightPt
	if pageSize == "letter" {
		pw, ph = letterWidthPt, letterHeightPt
	}
	// Auto-orient page to match landscape scans cleanly.
	if imgW > imgH {
		pw, ph = ph, pw
	}
	availW := pw - 2*marginPt
	availH := ph - 2*marginPt
	scale := math.Min(availW/float64(imgW), availH/float64(imgH))
	dw = float64(imgW) * scale
	dh = float64(imgH) * scale
	dx = (pw - dw) / 2.0
	dy = (ph - dh) / 2.0
	return pw, ph, dx, dy, dw, dh
}

// assembleImagePDF writes a clean, metadata-free PDF 1.4 with an exact xref table.
func assembleImagePDF(items []pdfImage) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	// Object layout:
	// 1: Catalog
	// 2: Pages
	// Per page i (0..N-1):
	//   imgObj     = 3 + i*3
	//   contentObj = 4 + i*3
	//   pageObj    = 5 + i*3
	totalObjs := 2 + len(items)*3
	offsets := make([]int, totalObjs+1)

	writeObj := func(id int, body []byte) {
		offsets[id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", id)
		buf.Write(body)
		if len(body) == 0 || body[len(body)-1] != '\n' {
			buf.WriteByte('\n')
		}
		buf.WriteString("endobj\n")
	}

	writeObj(1, []byte("<< /Type /Catalog /Pages 2 0 R >>"))

	var kids strings.Builder
	for i := range items {
		if i > 0 {
			kids.WriteByte(' ')
		}
		fmt.Fprintf(&kids, "%d 0 R", 5+i*3)
	}
	writeObj(2, []byte(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [ %s ] >>", len(items), kids.String())))

	for i, it := range items {
		imgID := 3 + i*3
		cntID := 4 + i*3
		pgID := 5 + i*3

		var imgObj bytes.Buffer
		fmt.Fprintf(&imgObj, "<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n",
			it.imgW, it.imgH, len(it.jpegBytes))
		imgObj.Write(it.jpegBytes)
		imgObj.WriteString("\nendstream")
		writeObj(imgID, imgObj.Bytes())

		cmd := fmt.Sprintf("q\n%.2f 0 0 %.2f %.2f %.2f cm\n/Im0 Do\nQ\n", it.drawW, it.drawH, it.drawX, it.drawY)
		cntObj := fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cmd), cmd)
		writeObj(cntID, []byte(cntObj))

		pgObj := fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [ 0 0 %.2f %.2f ] /Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>",
			it.pageW, it.pageH, imgID, cntID)
		writeObj(pgID, []byte(pgObj))
	}

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", totalObjs+1)
	buf.WriteString("0000000000 65535 f \n")
	for id := 1; id <= totalObjs; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", totalObjs+1, xrefPos)
	return buf.Bytes()
}

// padPDFToMinBytes inserts harmless PDF comment lines immediately before xref
// (updating startxref accurately) so startxref and %%EOF remain adjacent at
// the end of the file per ISO 32000-1 §7.5.5 while hitting minBytes to the exact byte.
func padPDFToMinBytes(data []byte, minBytes int) []byte {
	if len(data) >= minBytes {
		return data
	}
	xrefIdx := bytes.LastIndex(data, []byte("\nxref\n"))
	startXrefMarker := []byte("\nstartxref\n")
	sxIdx := bytes.LastIndex(data, startXrefMarker)
	eofIdx := bytes.LastIndex(data, []byte("\n%%EOF"))
	if xrefIdx < 0 || sxIdx < 0 || eofIdx <= sxIdx {
		// Fallback for unusual PDFs: keep trailing spaces after %%EOF.
		return append(append([]byte{}, data...), bytes.Repeat([]byte{' '}, minBytes-len(data))...)
	}
	insertAt := xrefIdx + 1 // right before "xref\n"; no object offsets change
	oldXrefPos := insertAt
	valStart := sxIdx + len(startXrefMarker)
	oldVal := data[valStart:eofIdx]
	tail := data[eofIdx:]

	needed := minBytes - len(data)
	// Handle rare case where increasing startxref grows its decimal digit count.
	padLen := needed
	for i := 0; i < 4; i++ {
		newVal := []byte(fmt.Sprintf("%d", oldXrefPos+padLen))
		delta := len(newVal) - len(oldVal)
		adjusted := needed - delta
		if adjusted == padLen {
			break
		}
		padLen = adjusted
	}
	if padLen < 0 {
		padLen = 0
	}

	var pad bytes.Buffer
	rem := padLen
	for rem >= 2 {
		chunk := rem - 2 // '%' + '\n'
		if chunk > 120 {
			chunk = 120
		}
		pad.WriteByte('%')
		pad.Write(bytes.Repeat([]byte{' '}, chunk))
		pad.WriteByte('\n')
		rem -= chunk + 2
	}
	newXrefPos := oldXrefPos + pad.Len()
	newVal := []byte(fmt.Sprintf("%d", newXrefPos))

	out := make([]byte, 0, minBytes+4)
	out = append(out, data[:insertAt]...)
	out = append(out, pad.Bytes()...)
	out = append(out, data[insertAt:valStart]...)
	out = append(out, newVal...)
	out = append(out, tail...)
	if len(out) < minBytes {
		// Handles exact 1-byte remainder (e.g. rem == 1) legally after %%EOF.
		out = append(out, bytes.Repeat([]byte{' '}, minBytes-len(out))...)
	}
	return out
}
