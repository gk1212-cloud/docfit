package pdfproc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gk1212-cloud/docfit/internal/imgproc"
)

// FitPDFOptions configures scrubbing and embedded-image/stream compression for existing PDFs.
type FitPDFOptions struct {
	MinKB         int
	MaxKB         int
	MinBytes      int
	MaxBytes      int
	TargetBytes   int
	DPI           int
	Grayscale     bool
	StripMetadata bool
	QualityMin    int
}

// FitPDFResult reports before/after details for a rewritten PDF.
type FitPDFResult struct {
	Data               []byte    `json:"-"`
	SizeBytes          int       `json:"size_bytes"`
	Quality            int       `json:"quality,omitempty"`
	ImagesCompressed   int       `json:"images_compressed"`
	LeaksWiped         int       `json:"leaks_wiped"`
	Padded             bool      `json:"padded,omitempty"`
	Downscaled         bool      `json:"downscaled,omitempty"`
	ExactMatch         bool      `json:"exact_match,omitempty"`
	MinAchievableBytes int       `json:"min_achievable_bytes,omitempty"`
	InRange            bool      `json:"in_range"`
	Warning            string    `json:"warning,omitempty"`
	BeforeMeta         PDFReport `json:"before_meta"`
	AfterMeta          PDFReport `json:"after_meta"`
}

var (
	reMetaRef    = regexp.MustCompile(`/Metadata\s+\d+\s+\d+\s+R`)
	reWidthTag   = regexp.MustCompile(`/Width\s+\d+`)
	reHeightTag  = regexp.MustCompile(`/Height\s+\d+`)
	reColorSpace = regexp.MustCompile(`/ColorSpace\s*/(?:DeviceGray|DeviceRGB|DeviceCMYK)`)
)

// FitPDF scrubs metadata (/Info & /Metadata XMP) and re-encodes embedded JPEG
// images + FlateDecode streams in ANY unencrypted PDF (1.4, 1.5, 1.6, 1.7, 2.0),
// transparently unpacking and (when beneficial) repacking /ObjStm object streams.
func FitPDF(input []byte, opts FitPDFOptions) (FitPDFResult, error) {
	before, err := InspectPDF(input)
	if err != nil {
		return FitPDFResult{}, err
	}
	if before.Encrypted {
		return FitPDFResult{}, fmt.Errorf("PDF is encrypted/password-protected; unlock it before processing")
	}

	objs, rootID, infoID := parseObjects(input)
	if len(objs) == 0 || rootID == 0 {
		return FitPDFResult{}, fmt.Errorf("could not parse PDF object table")
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].id < objs[j].id })

	qMin := opts.QualityMin
	if qMin <= 0 {
		qMin = 15
	}
	dpi := opts.DPI
	if dpi <= 0 {
		dpi = 200
	}

	// Count compressible JPEG images & whether source used ObjStm compression.
	jpegCount := 0
	for _, o := range objs {
		if o.isJPEG {
			jpegCount++
		}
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

	// Write compact PDF 1.5 with /ObjStm + /XRef when the source used ObjStm (e.g. Word/Acrobat/Chrome)
	// and we have many non-stream objects, keeping tagged PDFs smaller than classic PDF 1.4.
	useObjStmOut := before.UsesObjectStreams

	rebuild := func(quality int, scale float64) ([]byte, int, error) {
		type outObj struct {
			id        int
			gen       int
			dict      []byte
			stream    []byte
			hasStream bool
			packable  bool
		}

		maxID := 0
		outObjs := make([]outObj, 0, len(objs))
		compressed := 0

		for _, o := range objs {
			// Always drop old container wrappers (their real objects were unpacked into objs).
			if o.isObjStm || o.isXRefStm {
				continue
			}
			if opts.StripMetadata && (o.id == infoID || o.isInfo || o.isMetadata) {
				continue
			}
			dict := o.dict
			if opts.StripMetadata {
				dict = reMetaRef.ReplaceAll(dict, nil)
			}
			if o.id > maxID {
				maxID = o.id
			}

			if o.isJPEG && quality > 0 {
				img, _, decErr := imgproc.Decode(o.stream)
				if decErr == nil {
					work := imgproc.ToNRGBA(img)
					if scale < 0.999 {
						nw := int(math.Round(float64(work.Bounds().Dx()) * scale))
						nh := int(math.Round(float64(work.Bounds().Dy()) * scale))
						if nw < 1 {
							nw = 1
						}
						if nh < 1 {
							nh = 1
						}
						work = imgproc.Resize(work, nw, nh)
					}
					if opts.Grayscale {
						work = imgproc.ToGrayscale(work)
					}
					newJPEG, encErr := imgproc.EncodeJPEG(work, quality, dpi, true)
					if encErr == nil {
						newDict := updateImageDict(dict, work.Bounds().Dx(), work.Bounds().Dy(), len(newJPEG))
						outObjs = append(outObjs, outObj{id: o.id, gen: o.gen, dict: newDict, stream: newJPEG, hasStream: true})
						compressed++
						continue
					}
				}
			}

			streamData := o.stream
			if o.isFlate && len(o.stream) > 0 {
				if raw, infErr := inflateSafe(o.stream); infErr == nil {
					if best, defErr := deflateBest(raw); defErr == nil && len(best) < len(o.stream) {
						streamData = best
						dict = updateLengthTag(dict, len(best))
					}
				}
			}

			outObjs = append(outObjs, outObj{
				id:        o.id,
				gen:       o.gen,
				dict:      dict,
				stream:    streamData,
				hasStream: o.hasStream,
				packable:  !o.hasStream && o.gen == 0 && !o.isCatalog && !o.isPages && !o.isPage && !o.isInfo,
			})
		}

		// Classic PDF 1.4 writer (used when input had no ObjStm, ensuring maximum compatibility).
		if !useObjStmOut {
			var buf bytes.Buffer
			buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
			offsets := make([]int, maxID+1)
			for _, o := range outObjs {
				offsets[o.id] = buf.Len()
				fmt.Fprintf(&buf, "%d %d obj\n", o.id, o.gen)
				buf.Write(o.dict)
				if o.hasStream {
					buf.WriteString("\nstream\n")
					buf.Write(o.stream)
					buf.WriteString("\nendstream\nendobj\n")
				} else {
					buf.WriteString("\nendobj\n")
				}
			}
			xrefPos := buf.Len()
			fmt.Fprintf(&buf, "xref\n0 %d\n", maxID+1)
			buf.WriteString("0000000000 65535 f \n")
			for id := 1; id <= maxID; id++ {
				if offsets[id] == 0 {
					buf.WriteString("0000000000 65535 f \n")
				} else {
					fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
				}
			}
			fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root %d 0 R", maxID+1, rootID)
			if !opts.StripMetadata && infoID > 0 {
				fmt.Fprintf(&buf, " /Info %d 0 R", infoID)
			}
			fmt.Fprintf(&buf, " >>\nstartxref\n%d\n%%%%EOF\n", xrefPos)
			return buf.Bytes(), compressed, nil
		}

		// PDF 1.5 writer packing non-structural dictionary objects into a fresh /ObjStm
		// with a clean Flate-compressed /XRef stream (keeps tagged Word/Acrobat PDFs compact!).
		var direct []outObj
		var packed []outObj
		for _, o := range outObjs {
			if o.packable {
				packed = append(packed, o)
			} else {
				direct = append(direct, o)
			}
		}

		var buf bytes.Buffer
		buf.WriteString("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")

		// Track xref entries: type 0 (free), 1 (uncompressed offset), 2 (inside ObjStm at index).
		type xrefRec struct {
			typ    byte
			field2 int
			field3 int
		}
		objStmID := 0
		if len(packed) > 0 {
			maxID++
			objStmID = maxID
		}
		xrefID := maxID + 1
		size := xrefID + 1
		recs := make([]xrefRec, size)

		for _, o := range direct {
			recs[o.id] = xrefRec{typ: 1, field2: buf.Len(), field3: o.gen}
			fmt.Fprintf(&buf, "%d %d obj\n", o.id, o.gen)
			buf.Write(o.dict)
			if o.hasStream {
				buf.WriteString("\nstream\n")
				buf.Write(o.stream)
				buf.WriteString("\nendstream\nendobj\n")
			} else {
				buf.WriteString("\nendobj\n")
			}
		}

		if len(packed) > 0 {
			var header bytes.Buffer
			var bodies bytes.Buffer
			for idx, o := range packed {
				fmt.Fprintf(&header, "%d %d ", o.id, bodies.Len())
				bodies.Write(o.dict)
				bodies.WriteByte('\n')
				recs[o.id] = xrefRec{typ: 2, field2: objStmID, field3: idx}
			}
			first := header.Len()
			rawObjStm := append(header.Bytes(), bodies.Bytes()...)
			compObjStm, compErr := deflateBest(rawObjStm)
			recs[objStmID] = xrefRec{typ: 1, field2: buf.Len(), field3: 0}
			if compErr == nil && len(compObjStm) < len(rawObjStm) {
				fmt.Fprintf(&buf, "%d 0 obj\n<</Type/ObjStm/N %d/First %d/Filter/FlateDecode/Length %d>>\nstream\n",
					objStmID, len(packed), first, len(compObjStm))
				buf.Write(compObjStm)
			} else {
				fmt.Fprintf(&buf, "%d 0 obj\n<</Type/ObjStm/N %d/First %d/Length %d>>\nstream\n",
					objStmID, len(packed), first, len(rawObjStm))
				buf.Write(rawObjStm)
			}
			buf.WriteString("\nendstream\nendobj\n")
		}

		xrefPos := buf.Len()
		recs[xrefID] = xrefRec{typ: 1, field2: xrefPos, field3: 0}

		// Encode binary /XRef stream with /W [1 4 2].
		rawXRef := make([]byte, size*7)
		for id := 0; id < size; id++ {
			r := recs[id]
			off := id * 7
			if r.typ == 0 {
				rawXRef[off] = 0
				binary.BigEndian.PutUint32(rawXRef[off+1:off+5], 0)
				binary.BigEndian.PutUint16(rawXRef[off+5:off+7], 65535)
			} else {
				rawXRef[off] = r.typ
				binary.BigEndian.PutUint32(rawXRef[off+1:off+5], uint32(r.field2))
				binary.BigEndian.PutUint16(rawXRef[off+5:off+7], uint16(r.field3))
			}
		}
		compXRef, xrErr := deflateBest(rawXRef)
		infoClause := ""
		if !opts.StripMetadata && infoID > 0 {
			infoClause = fmt.Sprintf("/Info %d 0 R", infoID)
		}
		if xrErr == nil && len(compXRef) < len(rawXRef) {
			fmt.Fprintf(&buf, "%d 0 obj\n<</Type/XRef/Size %d/W[1 4 2]/Root %d 0 R%s/Filter/FlateDecode/Length %d>>\nstream\n",
				xrefID, size, rootID, infoClause, len(compXRef))
			buf.Write(compXRef)
		} else {
			fmt.Fprintf(&buf, "%d 0 obj\n<</Type/XRef/Size %d/W[1 4 2]/Root %d 0 R%s/Length %d>>\nstream\n",
				xrefID, size, rootID, infoClause, len(rawXRef))
			buf.Write(rawXRef)
		}
		fmt.Fprintf(&buf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefPos)
		return buf.Bytes(), compressed, nil
	}

	res := FitPDFResult{
		BeforeMeta: before,
		InRange:    true,
	}

	// If no maxBytes or no embedded JPEGs, just rebuild cleanly (metadata scrubbed + Flate optimized).
	if maxBytes <= 0 || jpegCount == 0 {
		q := 0
		if opts.Grayscale && jpegCount > 0 {
			q = 85
		}
		out, comp, err := rebuild(q, 1.0)
		if err != nil {
			return FitPDFResult{}, err
		}
		if minBytes > 0 && len(out) < minBytes {
			out = padPDFToMinBytes(out, minBytes)
			res.Padded = true
		}
		res.Data = out
		res.ImagesCompressed = comp
		res.Quality = q
		if maxBytes > 0 && len(out) > maxBytes {
			res.InRange = false
			res.MinAchievableBytes = len(out)
			res.Warning = fmt.Sprintf("PDF is %d B (target max %d B); text/fonts are already losslessly compressed with no re-compressible photos", len(out), maxBytes)
		}
	} else {
		scrubbed, _, err := rebuild(0, 1.0)
		if err != nil {
			return FitPDFResult{}, err
		}
		if len(scrubbed) <= maxBytes && !opts.Grayscale {
			res.Data = scrubbed
		} else {
			scales := []float64{1.0, 0.85, 0.72, 0.58, 0.45, 0.35, 0.25, 0.16, 0.10, 0.05}
			var best []byte
			bestQ := qMin
			bestComp := 0
			bestScale := 1.0
			found := false
			for _, sc := range scales {
				qFloor := qMin
				if sc < 0.999 || maxBytes < 10*1024 {
					qFloor = 1
				}
				lowTry, comp, err := rebuild(qFloor, sc)
				if err != nil {
					return FitPDFResult{}, err
				}
				if len(lowTry) > maxBytes {
					best = lowTry
					bestQ = qFloor
					bestComp = comp
					bestScale = sc
					continue
				}
				lo, hi := qFloor, 95
				best = lowTry
				bestQ = qFloor
				bestComp = comp
				bestScale = sc
				found = true
				for lo <= hi {
					mid := (lo + hi) / 2
					cand, c, err := rebuild(mid, sc)
					if err != nil {
						return FitPDFResult{}, err
					}
					if len(cand) <= maxBytes {
						best = cand
						bestQ = mid
						bestComp = c
						lo = mid + 1
					} else {
						hi = mid - 1
					}
				}
				break
			}
			res.Data = best
			res.Quality = bestQ
			res.ImagesCompressed = bestComp
			res.Downscaled = bestScale < 0.999
			if !found || len(best) > maxBytes {
				res.InRange = false
				res.MinAchievableBytes = len(best)
				if maxBytes < 1100 {
					res.Warning = fmt.Sprintf("physical PDF minimum is ~%d B; requested %d B (%.2f KB) is below valid PDF format floor", len(best), maxBytes, float64(maxBytes)/1024.0)
				} else {
					res.Warning = fmt.Sprintf("PDF is %d B (target max %d B)", len(best), maxBytes)
				}
			}
		}
		if minBytes > 0 && len(res.Data) < minBytes {
			res.Data = padPDFToMinBytes(res.Data, minBytes)
			res.Padded = true
		}
	}

	res.SizeBytes = len(res.Data)
	if opts.TargetBytes > 0 && res.SizeBytes == opts.TargetBytes {
		res.ExactMatch = true
	}
	after, err := InspectPDF(res.Data)
	if err == nil {
		res.AfterMeta = after
		if len(before.Leaks) > len(after.Leaks) {
			res.LeaksWiped = len(before.Leaks) - len(after.Leaks)
		}
	}
	return res, nil
}

func updateLengthTag(dict []byte, length int) []byte {
	rep := []byte(fmt.Sprintf("/Length %d", length))
	if reLengthRef.Match(dict) {
		return reLengthRef.ReplaceAll(dict, rep)
	}
	return reLengthVal.ReplaceAll(dict, rep)
}

func updateImageDict(dict []byte, w, h, length int) []byte {
	out := reWidthTag.ReplaceAll(dict, []byte(fmt.Sprintf("/Width %d", w)))
	out = reHeightTag.ReplaceAll(out, []byte(fmt.Sprintf("/Height %d", h)))
	out = updateLengthTag(out, length)
	out = reColorSpace.ReplaceAll(out, []byte("/ColorSpace /DeviceRGB"))
	return out
}

var reIndirectRef = regexp.MustCompile(`\b(\d+)\s+(\d+)\s+R\b`)
var reParentRef = regexp.MustCompile(`/Parent\s+\d+\s+\d+\s+R`)

// MergePDFs merges multiple unencrypted PDFs (both classic PDF 1.4 AND modern
// PDF 1.5–2.0 with /ObjStm) into a single clean, metadata-stripped PDF 1.4.
func MergePDFs(pdfs [][]byte) ([]byte, int, error) {
	if len(pdfs) == 0 {
		return nil, 0, fmt.Errorf("no PDFs provided to merge")
	}
	if len(pdfs) > 100 {
		return nil, 0, fmt.Errorf("too many PDFs to merge (max 100)")
	}
	if len(pdfs) == 1 {
		res, err := FitPDF(pdfs[0], FitPDFOptions{StripMetadata: true})
		if err != nil {
			return nil, 0, err
		}
		return res.Data, res.AfterMeta.Pages, nil
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// Object 1 = Catalog, Object 2 = master Pages node
	nextID := 3
	offsets := map[int]int{}
	var allPageIDs []int

	type mergedObj struct {
		id        int
		dict      []byte
		stream    []byte
		hasStream bool
	}
	var merged []mergedObj

	for idx, pdfBytes := range pdfs {
		rep, err := InspectPDF(pdfBytes)
		if err != nil {
			return nil, 0, fmt.Errorf("pdf #%d: %w", idx+1, err)
		}
		if rep.Encrypted {
			return nil, 0, fmt.Errorf("pdf #%d is encrypted", idx+1)
		}
		objs, _, infoID := parseObjects(pdfBytes)
		idMap := make(map[int]int, len(objs))
		for _, o := range objs {
			if o.isCatalog || o.isPages || o.isInfo || o.id == infoID || o.isMetadata || o.isObjStm || o.isXRefStm {
				continue
			}
			idMap[o.id] = nextID
			nextID++
		}
		for _, o := range objs {
			newID, keep := idMap[o.id]
			if !keep {
				continue
			}
			dict := reMetaRef.ReplaceAll(o.dict, nil)
			dict = remapPDFRefs(dict, idMap)
			if o.isPage {
				if reParentRef.Match(dict) {
					dict = reParentRef.ReplaceAll(dict, []byte("/Parent 2 0 R"))
				} else {
					dict = insertBeforeDictEnd(dict, " /Parent 2 0 R")
				}
				allPageIDs = append(allPageIDs, newID)
			}
			merged = append(merged, mergedObj{
				id:        newID,
				dict:      dict,
				stream:    o.stream,
				hasStream: o.hasStream,
			})
		}
	}

	if len(allPageIDs) == 0 {
		return nil, 0, fmt.Errorf("no mergeable pages found across input PDFs")
	}

	offsets[1] = buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	var kids strings.Builder
	for i, id := range allPageIDs {
		if i > 0 {
			kids.WriteByte(' ')
		}
		fmt.Fprintf(&kids, "%d 0 R", id)
	}
	offsets[2] = buf.Len()
	fmt.Fprintf(&buf, "2 0 obj\n<< /Type /Pages /Count %d /Kids [ %s ] >>\nendobj\n", len(allPageIDs), kids.String())

	for _, o := range merged {
		offsets[o.id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", o.id)
		buf.Write(o.dict)
		if o.hasStream {
			buf.WriteString("\nstream\n")
			buf.Write(o.stream)
			buf.WriteString("\nendstream\nendobj\n")
		} else {
			buf.WriteString("\nendobj\n")
		}
	}

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", nextID)
	buf.WriteString("0000000000 65535 f \n")
	for id := 1; id < nextID; id++ {
		if off, ok := offsets[id]; ok {
			fmt.Fprintf(&buf, "%010d 00000 n \n", off)
		} else {
			buf.WriteString("0000000000 65535 f \n")
		}
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", nextID, xrefPos)
	return buf.Bytes(), len(allPageIDs), nil
}

// remapPDFRefs shifts indirect references (N G R) outside literal string parentheses.
func remapPDFRefs(dict []byte, idMap map[int]int) []byte {
	var out bytes.Buffer
	depth := 0
	i := 0
	for i < len(dict) {
		ch := dict[i]
		if ch == '(' && (i == 0 || dict[i-1] != '\\') {
			depth++
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' && depth > 0 && (i == 0 || dict[i-1] != '\\') {
			depth--
			out.WriteByte(ch)
			i++
			continue
		}
		if depth == 0 && ch >= '0' && ch <= '9' {
			if loc := reIndirectRef.FindSubmatchIndex(dict[i:]); loc != nil && loc[0] == 0 {
				oldID, _ := strconv.Atoi(string(dict[i+loc[2] : i+loc[3]]))
				if newID, ok := idMap[oldID]; ok {
					fmt.Fprintf(&out, "%d 0 R", newID)
				} else {
					out.Write(dict[i : i+loc[1]])
				}
				i += loc[1]
				continue
			}
		}
		out.WriteByte(ch)
		i++
	}
	return out.Bytes()
}

func insertBeforeDictEnd(dict []byte, snippet string) []byte {
	idx := bytes.LastIndex(dict, []byte(">>"))
	if idx < 0 {
		return dict
	}
	out := make([]byte, 0, len(dict)+len(snippet))
	out = append(out, dict[:idx]...)
	out = append(out, snippet...)
	out = append(out, dict[idx:]...)
	return out
}
