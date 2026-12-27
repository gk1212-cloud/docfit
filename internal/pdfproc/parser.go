package pdfproc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// PDFReport summarizes structure and privacy-sensitive metadata in a PDF.
type PDFReport struct {
	Format            string            `json:"format"`
	Version           string            `json:"version"`
	SizeBytes         int               `json:"size_bytes"`
	Pages             int               `json:"pages"`
	Images            int               `json:"images"`
	JPEGImages        int               `json:"jpeg_images"`
	Encrypted         bool              `json:"encrypted"`
	HasXMP            bool              `json:"has_xmp"`
	HasInfoDict       bool              `json:"has_info_dict"`
	UsesObjectStreams bool              `json:"uses_object_streams"`
	Tags              map[string]string `json:"tags,omitempty"`
	Leaks             []string          `json:"leaks,omitempty"`
}

type pdfObject struct {
	id         int
	gen        int
	raw        []byte // full bytes between "obj" and "endobj"
	dict       []byte // dictionary header portion (before "stream" if stream object)
	stream     []byte // raw bytes inside stream ... endstream
	hasStream  bool
	isJPEG     bool
	isFlate    bool
	isPage     bool
	isPages    bool
	isCatalog  bool
	isInfo     bool
	isMetadata bool
	isObjStm   bool
	isXRefStm  bool
	fromObjStm bool
}

var (
	rePDFVersion = regexp.MustCompile(`^%PDF-(\d+\.\d+)`)
	reObjStart   = regexp.MustCompile(`(?m)(?:^|[\r\n])(\d+)\s+(\d+)\s+obj\b`)
	reRootRef    = regexp.MustCompile(`/Root\s+(\d+)\s+\d+\s+R`)
	reInfoRef    = regexp.MustCompile(`/Info\s+(\d+)\s+\d+\s+R`)
	reLengthVal  = regexp.MustCompile(`/Length\s+(\d+)\b`)
	reLengthRef  = regexp.MustCompile(`/Length\s+\d+\s+\d+\s+R`)
	reTypePage   = regexp.MustCompile(`/Type\s*/Page\b`)
	reTypePages  = regexp.MustCompile(`/Type\s*/Pages\b`)
	reTypeCat    = regexp.MustCompile(`/Type\s*/Catalog\b`)
	reTypeMeta   = regexp.MustCompile(`/Type\s*/Metadata\b`)
	reTypeImage  = regexp.MustCompile(`/Subtype\s*/Image\b`)
	reFilterDCT  = regexp.MustCompile(`/Filter\s*(?:/DCTDecode\b|\[\s*/DCTDecode\s*\])`)
	reFilterFlat = regexp.MustCompile(`/Filter\s*(?:/FlateDecode\b|\[\s*/FlateDecode\s*\])`)
	reObjStm     = regexp.MustCompile(`/Type\s*/ObjStm\b`)
	reXRefStm    = regexp.MustCompile(`/Type\s*/XRef\b`)
	reObjStmN    = regexp.MustCompile(`/N\s+(\d+)\b`)
	reObjStmF    = regexp.MustCompile(`/First\s+(\d+)\b`)
)

const (
	// MaxPDFBytes caps raw PDF input size processed in memory.
	MaxPDFBytes = 50 << 20 // 50 MB
	// MaxPDFObjectID prevents sparse object-ID bombs (e.g. "999999999 0 obj").
	MaxPDFObjectID = 100_000
	// MaxPDFObjects caps total indirect objects parsed from a single PDF.
	MaxPDFObjects = 25_000
	// MaxDecompressedStreamBytes caps any single zlib-inflated ObjStm or Flate stream.
	MaxDecompressedStreamBytes int64 = 50 << 20 // 50 MB
)

// InspectPDF extracts version, page count, embedded image counts, and metadata leaks.
// Supports both classic PDF 1.4 and modern PDF 1.5–2.0 (/ObjStm + /XRef) files.
func InspectPDF(data []byte) (PDFReport, error) {
	if len(data) > MaxPDFBytes {
		return PDFReport{}, fmt.Errorf("PDF exceeds maximum allowed size (%d MB)", MaxPDFBytes>>20)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return PDFReport{}, fmt.Errorf("not a valid PDF file (missing %%PDF- header)")
	}
	r := PDFReport{
		Format:    "pdf",
		SizeBytes: len(data),
		Tags:      map[string]string{},
	}
	if m := rePDFVersion.FindSubmatch(data[:min(32, len(data))]); len(m) == 2 {
		r.Version = string(m[1])
	}
	if bytes.Contains(data, []byte("/Encrypt")) {
		r.Encrypted = true
	}

	objs, _, infoID := parseObjects(data)
	for _, o := range objs {
		if o.isObjStm {
			r.UsesObjectStreams = true
		}
		if o.isPage {
			r.Pages++
		}
		if reTypeImage.Match(o.dict) {
			r.Images++
			if o.isJPEG {
				r.JPEGImages++
			}
		}
		if o.isMetadata || bytes.Contains(o.dict, []byte("/Metadata")) {
			r.HasXMP = true
		}
		if infoID > 0 && o.id == infoID {
			o.isInfo = true
		}
		if o.isInfo {
			r.HasInfoDict = true
			extractInfoTags(o.dict, r.Tags)
		}
	}
	if r.Pages == 0 {
		r.Pages = len(reTypePage.FindAll(data, -1))
	}
	if !r.HasInfoDict {
		extractInfoTags(data, r.Tags)
		if len(r.Tags) > 0 {
			r.HasInfoDict = true
		}
	}
	if bytes.Contains(data, []byte("<x:xmpmeta")) || bytes.Contains(data, []byte("/Type /Metadata")) || bytes.Contains(data, []byte("/Type/Metadata")) {
		r.HasXMP = true
	}

	for _, k := range []string{"Author", "Creator", "Producer", "Title", "Subject", "Keywords", "CreationDate", "ModDate"} {
		if v, ok := r.Tags[k]; ok && v != "" {
			r.Leaks = append(r.Leaks, fmt.Sprintf("PDF %s: %s", k, v))
		}
	}
	if r.HasXMP {
		r.Leaks = append(r.Leaks, "XMP metadata stream")
	}
	if len(r.Tags) == 0 {
		r.Tags = nil
	}
	return r, nil
}

func extractInfoTags(src []byte, out map[string]string) {
	keys := []string{"Author", "Creator", "Producer", "Title", "Subject", "Keywords", "CreationDate", "ModDate"}
	for _, k := range keys {
		if _, exists := out[k]; exists {
			continue
		}
		// Match literal PDF string (...) handling balanced escapes cleanly.
		pat := regexp.MustCompile(`/` + k + `\s*\(([^)]{1,400})\)`)
		if m := pat.FindSubmatch(src); len(m) == 2 {
			val := strings.TrimSpace(decodePDFString(m[1]))
			if val != "" {
				out[k] = val
			}
		}
	}
}

func decodePDFString(raw []byte) string {
	// Unescape PDF literal string escapes first.
	unesc := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			next := raw[i+1]
			switch next {
			case '(', ')', '\\':
				unesc = append(unesc, next)
			case 'n':
				unesc = append(unesc, ' ')
			case 'r':
				unesc = append(unesc, ' ')
			case 't':
				unesc = append(unesc, ' ')
			default:
				unesc = append(unesc, next)
			}
			i++
			continue
		}
		unesc = append(unesc, raw[i])
	}
	// Decode UTF-16BE BOM (commonly written by Microsoft Word / Acrobat).
	if len(unesc) >= 2 && unesc[0] == 0xFE && unesc[1] == 0xFF {
		body := unesc[2:]
		if len(body)%2 == 1 {
			body = body[:len(body)-1]
		}
		u16 := make([]uint16, len(body)/2)
		for i := range u16 {
			u16[i] = binary.BigEndian.Uint16(body[i*2 : i*2+2])
		}
		return string(utf16.Decode(u16))
	}
	return string(unesc)
}

// parseObjects parses both top-level indirect objects (handling bare \r, \n, \r\n)
// AND unpacks compressed PDF 1.5+ /Type /ObjStm object streams transparently.
func parseObjects(data []byte) (objs []pdfObject, rootID, infoID int) {
	if ms := reRootRef.FindAllSubmatch(data, -1); len(ms) > 0 {
		rootID, _ = strconv.Atoi(string(ms[len(ms)-1][1]))
	}
	if ms := reInfoRef.FindAllSubmatch(data, -1); len(ms) > 0 {
		infoID, _ = strconv.Atoi(string(ms[len(ms)-1][1]))
	}

	seen := make(map[int]int) // id -> index in objs (last definition wins for incremental updates)
	addObj := func(o pdfObject) {
		if o.id <= 0 || o.id > MaxPDFObjectID {
			return
		}
		if infoID > 0 && o.id == infoID {
			o.isInfo = true
		}
		if idx, exists := seen[o.id]; exists {
			objs[idx] = o
		} else if len(objs) < MaxPDFObjects {
			seen[o.id] = len(objs)
			objs = append(objs, o)
		}
	}

	locs := reObjStart.FindAllSubmatchIndex(data, -1)
	streamEndSkip := 0
	for _, loc := range locs {
		if len(objs) >= MaxPDFObjects {
			break
		}
		if loc[0] < streamEndSkip {
			// Skip false "N G obj" matches that happen to appear inside binary streams.
			continue
		}
		id, _ := strconv.Atoi(string(data[loc[2]:loc[3]]))
		if id <= 0 || id > MaxPDFObjectID {
			continue
		}
		gen, _ := strconv.Atoi(string(data[loc[4]:loc[5]]))
		bodyStart := loc[1]
		for bodyStart < len(data) && (data[bodyStart] == '\r' || data[bodyStart] == '\n' || data[bodyStart] == ' ') {
			bodyStart++
		}
		endIdx := bytes.Index(data[bodyStart:], []byte("endobj"))
		if endIdx < 0 {
			continue
		}
		raw := bytes.TrimSpace(data[bodyStart : bodyStart+endIdx])
		o := pdfObject{
			id:  id,
			gen: gen,
			raw: raw,
		}
		if sIdx := indexStreamStart(raw); sIdx >= 0 {
			o.dict = bytes.TrimSpace(raw[:sIdx])
			payloadStart := sIdx + len("stream")
			if payloadStart < len(raw) && raw[payloadStart] == '\r' {
				payloadStart++
			}
			if payloadStart < len(raw) && raw[payloadStart] == '\n' {
				payloadStart++
			}
			var streamBytes []byte
			if lm := reLengthVal.FindSubmatch(o.dict); len(lm) == 2 && !reLengthRef.Match(o.dict) {
				if l, err := strconv.Atoi(string(lm[1])); err == nil && l >= 0 && payloadStart+l <= len(raw) {
					streamBytes = raw[payloadStart : payloadStart+l]
					// Also advance streamEndSkip past this binary payload in the outer file.
					absEnd := bodyStart + payloadStart + l
					if absEnd > streamEndSkip {
						streamEndSkip = absEnd
					}
				}
			}
			if streamBytes == nil {
				eIdx := bytes.LastIndex(raw[payloadStart:], []byte("endstream"))
				if eIdx >= 0 {
					streamBytes = bytes.TrimRight(raw[payloadStart:payloadStart+eIdx], "\r\n")
					absEnd := bodyStart + payloadStart + eIdx
					if absEnd > streamEndSkip {
						streamEndSkip = absEnd
					}
				}
			}
			if streamBytes != nil {
				o.stream = streamBytes
				o.hasStream = true
			}
		} else {
			o.dict = raw
		}

		classifyObject(&o)
		addObj(o)
	}

	// Unpack all /Type /ObjStm streams so callers see EVERY object regardless of PDF version.
	// Snapshot top-level list so appending unpacked objects doesn't mutate iteration.
	topCount := len(objs)
	for i := 0; i < topCount; i++ {
		o := objs[i]
		if !o.isObjStm || !o.hasStream {
			continue
		}
		unpacked, err := unpackObjStm(o)
		if err != nil {
			continue
		}
		for _, sub := range unpacked {
			if len(objs) >= MaxPDFObjects {
				break
			}
			// Top-level incremental updates always override older ObjStm definitions.
			if _, exists := seen[sub.id]; !exists {
				classifyObject(&sub)
				addObj(sub)
			}
		}
	}

	// Ensure /Root is detected even if it lived in an ObjStm or used a different trailer.
	if rootID == 0 {
		for _, o := range objs {
			if o.isCatalog {
				rootID = o.id
				break
			}
		}
	}
	return objs, rootID, infoID
}

func classifyObject(o *pdfObject) {
	o.isPage = reTypePage.Match(o.dict) && !reTypePages.Match(o.dict)
	o.isPages = reTypePages.Match(o.dict)
	o.isCatalog = reTypeCat.Match(o.dict)
	o.isMetadata = reTypeMeta.Match(o.dict)
	o.isObjStm = o.hasStream && reObjStm.Match(o.dict)
	o.isXRefStm = o.hasStream && reXRefStm.Match(o.dict)
	o.isJPEG = o.hasStream && reTypeImage.Match(o.dict) && reFilterDCT.Match(o.dict) &&
		len(o.stream) > 2 && o.stream[0] == 0xFF && o.stream[1] == 0xD8
	o.isFlate = o.hasStream && !o.isObjStm && !o.isXRefStm && reFilterFlat.Match(o.dict) &&
		!bytes.Contains(o.dict, []byte("/DecodeParms"))
}

// unpackObjStm decompresses a PDF 1.5+ /Type /ObjStm FlateDecode stream
// and extracts every embedded indirect object safely.
func unpackObjStm(stm pdfObject) ([]pdfObject, error) {
	nm := reObjStmN.FindSubmatch(stm.dict)
	fm := reObjStmF.FindSubmatch(stm.dict)
	if len(nm) != 2 || len(fm) != 2 {
		return nil, fmt.Errorf("missing /N or /First in ObjStm %d", stm.id)
	}
	n, err := strconv.Atoi(string(nm[1]))
	if err != nil || n <= 0 || n > MaxPDFObjects {
		return nil, fmt.Errorf("invalid /N %q in ObjStm %d", nm[1], stm.id)
	}
	first, err := strconv.Atoi(string(fm[1]))
	if err != nil || first <= 0 {
		return nil, fmt.Errorf("invalid /First %q in ObjStm %d", fm[1], stm.id)
	}

	var decoded []byte
	if reFilterFlat.Match(stm.dict) {
		decoded, err = inflateSafe(stm.stream)
		if err != nil {
			return nil, fmt.Errorf("inflate ObjStm %d: %w", stm.id, err)
		}
	} else {
		decoded = stm.stream
	}
	if first > len(decoded) {
		return nil, fmt.Errorf("ObjStm %d /First exceeds decoded length", stm.id)
	}

	headerTokens := strings.Fields(string(decoded[:first]))
	if len(headerTokens) < n*2 {
		return nil, fmt.Errorf("ObjStm %d truncated header", stm.id)
	}

	type entry struct {
		id  int
		off int
	}
	entries := make([]entry, 0, n)
	for i := 0; i < n; i++ {
		id, e1 := strconv.Atoi(headerTokens[i*2])
		off, e2 := strconv.Atoi(headerTokens[i*2+1])
		if e1 != nil || e2 != nil || id <= 0 || id > MaxPDFObjectID || off < 0 || first+off > len(decoded) {
			continue
		}
		entries = append(entries, entry{id: id, off: first + off})
	}

	out := make([]pdfObject, 0, len(entries))
	for i, e := range entries {
		end := len(decoded)
		if i+1 < len(entries) && entries[i+1].off >= e.off {
			end = entries[i+1].off
		}
		body := bytes.TrimSpace(decoded[e.off:end])
		if len(body) == 0 {
			continue
		}
		out = append(out, pdfObject{
			id:         e.id,
			gen:        0,
			raw:        body,
			dict:       body,
			fromObjStm: true,
		})
	}
	return out, nil
}

func inflateSafe(src []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, MaxDecompressedStreamBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > MaxDecompressedStreamBytes {
		return nil, fmt.Errorf("decompressed stream exceeds safety limit (%d MB)", MaxDecompressedStreamBytes>>20)
	}
	return out, nil
}

func deflateBest(src []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(src); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// indexStreamStart finds the first "stream" keyword followed by CR/LF outside dictionary strings.
func indexStreamStart(raw []byte) int {
	depth := 0
	for i := 0; i < len(raw)-6; i++ {
		switch raw[i] {
		case '(':
			if i == 0 || raw[i-1] != '\\' {
				depth++
			}
		case ')':
			if depth > 0 && (i == 0 || raw[i-1] != '\\') {
				depth--
			}
		case 's':
			if depth == 0 && bytes.HasPrefix(raw[i:], []byte("stream")) {
				next := raw[i+6]
				if next == '\r' || next == '\n' {
					if i >= 3 && bytes.HasPrefix(raw[i-3:], []byte("end")) {
						continue
					}
					return i
				}
			}
		}
	}
	return -1
}
