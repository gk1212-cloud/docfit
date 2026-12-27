package pdfproc

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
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
	isPage     bool
	isPages    bool
	isCatalog  bool
	isInfo     bool
	isMetadata bool
}

var (
	rePDFVersion = regexp.MustCompile(`^%PDF-(\d+\.\d+)`)
	reObjStart   = regexp.MustCompile(`(?m)(?:^|[\r\n])(\d+)\s+(\d+)\s+obj\b`)
	reRootRef    = regexp.MustCompile(`/Root\s+(\d+)\s+\d+\s+R`)
	reInfoRef    = regexp.MustCompile(`/Info\s+(\d+)\s+\d+\s+R`)
	reLengthVal  = regexp.MustCompile(`/Length\s+(\d+)\b`)
	reTypePage   = regexp.MustCompile(`/Type\s*/Page\b`)
	reTypePages  = regexp.MustCompile(`/Type\s*/Pages\b`)
	reTypeCat    = regexp.MustCompile(`/Type\s*/Catalog\b`)
	reTypeMeta   = regexp.MustCompile(`/Type\s*/Metadata\b`)
	reTypeImage  = regexp.MustCompile(`/Subtype\s*/Image\b`)
	reFilterDCT  = regexp.MustCompile(`/Filter\s*(?:/DCTDecode\b|\[\s*/DCTDecode\s*\])`)
	reObjStm     = regexp.MustCompile(`/Type\s*/ObjStm\b`)
)

const (
	// MaxPDFBytes caps raw PDF input size processed in memory.
	MaxPDFBytes = 50 << 20 // 50 MB
	// MaxPDFObjectID prevents sparse object-ID bombs (e.g. "999999999 0 obj").
	MaxPDFObjectID = 100_000
	// MaxPDFObjects caps total indirect objects parsed from a single PDF.
	MaxPDFObjects = 25_000
)

// InspectPDF extracts version, page count, embedded image counts, and metadata leaks.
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

	objs, rootID, infoID := parseObjects(data)
	_ = rootID
	for _, o := range objs {
		if reObjStm.Match(o.dict) {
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
	// Fallback page count from raw bytes for ObjStm PDFs.
	if r.Pages == 0 {
		r.Pages = len(reTypePage.FindAll(data, -1))
	}
	// Fallback info tag detection for inline or unindexed Info dicts.
	if !r.HasInfoDict {
		extractInfoTags(data, r.Tags)
		if len(r.Tags) > 0 {
			r.HasInfoDict = true
		}
	}
	if bytes.Contains(data, []byte("<x:xmpmeta")) || bytes.Contains(data, []byte("/Type /Metadata")) {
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
		pat := regexp.MustCompile(`/` + k + `\s*\(([^)]{1,200})\)`)
		if m := pat.FindSubmatch(src); len(m) == 2 {
			val := strings.TrimSpace(unescapePDFString(string(m[1])))
			if val != "" {
				out[k] = val
			}
		}
	}
}

func unescapePDFString(s string) string {
	r := strings.NewReplacer(`\(`, `(`, `\)`, `)`, `\\`, `\`, `\n`, " ", `\r`, " ")
	return r.Replace(s)
}

func parseObjects(data []byte) (objs []pdfObject, rootID, infoID int) {
	// Parse latest trailer refs (/Root and /Info).
	if ms := reRootRef.FindAllSubmatch(data, -1); len(ms) > 0 {
		rootID, _ = strconv.Atoi(string(ms[len(ms)-1][1]))
	}
	if ms := reInfoRef.FindAllSubmatch(data, -1); len(ms) > 0 {
		infoID, _ = strconv.Atoi(string(ms[len(ms)-1][1]))
	}

	locs := reObjStart.FindAllSubmatchIndex(data, -1)
	seen := make(map[int]int) // id -> index in objs (last definition wins for incremental updates)
	for _, loc := range locs {
		if len(objs) >= MaxPDFObjects {
			break
		}
		id, _ := strconv.Atoi(string(data[loc[2]:loc[3]]))
		if id <= 0 || id > MaxPDFObjectID {
			continue
		}
		gen, _ := strconv.Atoi(string(data[loc[4]:loc[5]]))
		bodyStart := loc[1]
		// Trim single leading newline if present.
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
			eIdx := bytes.LastIndex(raw[payloadStart:], []byte("endstream"))
			if eIdx >= 0 {
				streamBytes := raw[payloadStart : payloadStart+eIdx]
				// Prefer explicit /Length when accurate so binary JPEG trailing bytes stay intact.
				if lm := reLengthVal.FindSubmatch(o.dict); len(lm) == 2 {
					if l, err := strconv.Atoi(string(lm[1])); err == nil && l >= 0 && l <= len(streamBytes) {
						streamBytes = streamBytes[:l]
					}
				} else {
					streamBytes = bytes.TrimRight(streamBytes, "\r\n")
				}
				o.stream = streamBytes
				o.hasStream = true
			}
		} else {
			o.dict = raw
		}

		// Classify object.
		o.isPage = reTypePage.Match(o.dict) && !reTypePages.Match(o.dict)
		o.isPages = reTypePages.Match(o.dict)
		o.isCatalog = reTypeCat.Match(o.dict)
		o.isMetadata = reTypeMeta.Match(o.dict)
		o.isJPEG = o.hasStream && reTypeImage.Match(o.dict) && reFilterDCT.Match(o.dict) &&
			len(o.stream) > 2 && o.stream[0] == 0xFF && o.stream[1] == 0xD8
		if infoID > 0 && o.id == infoID {
			o.isInfo = true
		}

		if idx, exists := seen[id]; exists {
			objs[idx] = o
		} else {
			seen[id] = len(objs)
			objs = append(objs, o)
		}
	}
	return objs, rootID, infoID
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
					// Make sure it's not "endstream".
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
