// Package fileproc implements zero-dependency, zip-bomb-safe compression and
// inspection for arbitrary files, ZIP archives, GZIP streams, and OOXML Office
// documents (.docx, .pptx, .xlsx) with embedded image re-compression and
// docProps/core.xml metadata scrubbing.
package fileproc

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gk1212-cloud/docfit/internal/imgproc"
)

const (
	// MaxGenericBytes caps raw input size processed in memory.
	MaxGenericBytes = 50 << 20 // 50 MB
	// MaxArchiveEntries prevents archive entry-count bombs.
	MaxArchiveEntries = 2000
	// MaxEntryUncompressed caps any single decompressed ZIP entry.
	MaxEntryUncompressed int64 = 50 << 20 // 50 MB
	// MaxTotalUncompressed caps total decompressed bytes across an entire archive.
	MaxTotalUncompressed int64 = 150 << 20 // 150 MB
)

// Kind identifies the detected generic file container.
type Kind string

const (
	KindDOCX    Kind = "docx"
	KindPPTX    Kind = "pptx"
	KindXLSX    Kind = "xlsx"
	KindZIP     Kind = "zip"
	KindGZIP    Kind = "gz"
	KindGeneric Kind = "file"
)

// Report summarizes an inspected OOXML, archive, or generic file.
type Report struct {
	Format            string            `json:"format"`
	SizeBytes         int               `json:"size_bytes"`
	Entries           int               `json:"entries,omitempty"`
	UncompressedBytes int64             `json:"uncompressed_bytes,omitempty"`
	MediaImages       int               `json:"media_images,omitempty"`
	Tags              map[string]string `json:"tags,omitempty"`
	Leaks             []string          `json:"leaks,omitempty"`
}

// Options configures compression for any file type.
type Options struct {
	Format        string // "auto", "zip", "gz" / "gzip", or preserve OOXML
	MinKB         int
	MaxKB         int
	DPI           int
	Grayscale     bool
	StripMetadata bool
	QualityMin    int
}

// Result reports the outcome of compressing a non-image, non-PDF file.
type Result struct {
	Data             []byte   `json:"-"`
	Ext              string   `json:"format"`
	MimeType         string   `json:"mime_type"`
	SizeBytes        int      `json:"size_bytes"`
	Quality          int      `json:"quality,omitempty"`
	Entries          int      `json:"entries,omitempty"`
	ImagesCompressed int      `json:"images_compressed,omitempty"`
	LeaksWiped       int      `json:"leaks_wiped"`
	Downscaled       bool     `json:"downscaled,omitempty"`
	InRange          bool     `json:"in_range"`
	Warning          string   `json:"warning,omitempty"`
	BeforeLeaks      []string `json:"before_leaks,omitempty"`
	AfterLeaks       []string `json:"after_leaks,omitempty"`
}

// DetectKind classifies non-image, non-PDF inputs by magic bytes and extension.
func DetectKind(filename string, data []byte) Kind {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	if len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B {
		return KindGZIP
	}
	if len(data) >= 4 && bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		switch ext {
		case "docx":
			return KindDOCX
		case "pptx":
			return KindPPTX
		case "xlsx":
			return KindXLSX
		default:
			if zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data))); err == nil {
				for _, f := range zr.File {
					if strings.HasPrefix(f.Name, "word/") {
						return KindDOCX
					}
					if strings.HasPrefix(f.Name, "ppt/") {
						return KindPPTX
					}
					if strings.HasPrefix(f.Name, "xl/") {
						return KindXLSX
					}
				}
			}
			return KindZIP
		}
	}
	return KindGeneric
}

// Inspect analyzes an OOXML, ZIP, GZIP, or arbitrary file safely.
func Inspect(filename string, data []byte) (Report, error) {
	if len(data) > MaxGenericBytes {
		return Report{}, fmt.Errorf("file exceeds safety limit (%d MB)", MaxGenericBytes>>20)
	}
	kind := DetectKind(filename, data)
	rep := Report{
		Format:    string(kind),
		SizeBytes: len(data),
		Tags:      map[string]string{},
	}
	if kind == KindDOCX || kind == KindPPTX || kind == KindXLSX || kind == KindZIP {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return Report{}, fmt.Errorf("invalid archive: %w", err)
		}
		if len(zr.File) > MaxArchiveEntries {
			return Report{}, fmt.Errorf("archive exceeds max entry limit (%d)", MaxArchiveEntries)
		}
		rep.Entries = len(zr.File)
		for _, f := range zr.File {
			rep.UncompressedBytes += int64(f.UncompressedSize64)
			lower := strings.ToLower(f.Name)
			if isMediaImage(lower) {
				rep.MediaImages++
			}
			if lower == "docprops/core.xml" || lower == "docprops/app.xml" {
				if b, err := readZipEntrySafe(f); err == nil {
					extractCoreXMLTags(b, rep.Tags)
				}
			}
		}
	}
	for _, k := range []string{"Creator", "LastModifiedBy", "Title", "Subject", "Company", "Keywords"} {
		if v, ok := rep.Tags[k]; ok && v != "" {
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("Office %s: %s", k, v))
		}
	}
	if len(rep.Tags) == 0 {
		rep.Tags = nil
	}
	return rep, nil
}

// Compress compresses any file:
//   - .docx/.pptx/.xlsx: keeps format intact, strips docProps/core.xml metadata,
//     re-compresses embedded media images to hit maxKB, and repacks with Deflate BestCompression.
//   - .zip: repacks entries with Deflate BestCompression (and optimizes embedded JPEG/PNGs).
//   - any other file (or explicit format=zip/gz): compresses losslessly to .zip or .gz.
func Compress(filename string, data []byte, opts Options) (Result, error) {
	if len(data) == 0 {
		return Result{}, fmt.Errorf("empty file input")
	}
	if len(data) > MaxGenericBytes {
		return Result{}, fmt.Errorf("file exceeds safety limit (%d MB)", MaxGenericBytes>>20)
	}
	kind := DetectKind(filename, data)
	reqFmt := strings.ToLower(strings.TrimSpace(opts.Format))
	if reqFmt == "gzip" {
		reqFmt = "gz"
	}

	// Explicit archive conversion requested for any file.
	if reqFmt == "gz" {
		return compressGZIP(data, opts)
	}
	if reqFmt == "zip" && kind != KindZIP {
		return compressSingleToZIP(filepath.Base(filename), data, opts)
	}

	switch kind {
	case KindDOCX, KindPPTX, KindXLSX, KindZIP:
		return compressArchive(filename, kind, data, opts)
	case KindGZIP:
		return recompressGZIP(data, opts)
	default:
		// Auto mode compresses arbitrary files to universally supported .zip.
		return compressSingleToZIP(filepath.Base(filename), data, opts)
	}
}

// PackToZIP combines multiple arbitrary files into a single Deflate-BestCompression ZIP archive.
func PackToZIP(names []string, payloads [][]byte, opts Options) (Result, error) {
	if len(names) == 0 || len(names) != len(payloads) {
		return Result{}, fmt.Errorf("invalid archive input list")
	}
	if len(names) > MaxArchiveEntries {
		return Result{}, fmt.Errorf("too many files to archive (max %d)", MaxArchiveEntries)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	used := map[string]int{}
	var totalIn int64
	for i, rawName := range names {
		totalIn += int64(len(payloads[i]))
		if totalIn > MaxTotalUncompressed {
			return Result{}, fmt.Errorf("total input size exceeds safety limit (%d MB)", MaxTotalUncompressed>>20)
		}
		clean := safeArchiveName(rawName)
		if count := used[clean]; count > 0 {
			ext := filepath.Ext(clean)
			base := strings.TrimSuffix(clean, ext)
			clean = fmt.Sprintf("%s_%d%s", base, count+1, ext)
		}
		used[safeArchiveName(rawName)]++

		hdr := &zip.FileHeader{Name: clean, Method: zip.Deflate}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return Result{}, err
		}
		if _, err := w.Write(payloads[i]); err != nil {
			return Result{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return Result{}, err
	}
	out := buf.Bytes()
	res := Result{
		Data:      out,
		Ext:       "zip",
		MimeType:  "application/zip",
		SizeBytes: len(out),
		Entries:   len(names),
		InRange:   true,
	}
	if opts.MaxKB > 0 && len(out) > opts.MaxKB*1024 {
		res.InRange = false
		res.Warning = fmt.Sprintf("ZIP is %d B (target max %d B); lossless compression cannot shrink already-compressed files further", len(out), opts.MaxKB*1024)
	}
	return res, nil
}

func compressSingleToZIP(name string, data []byte, opts Options) (Result, error) {
	res, err := PackToZIP([]string{name}, [][]byte{data}, opts)
	if err != nil {
		return Result{}, err
	}
	if res.SizeBytes >= len(data) && res.Warning == "" {
		res.Warning = "file is already compressed or incompressible; lossless ZIP did not reduce size"
	}
	return res, nil
}

func compressGZIP(data []byte, opts Options) (Result, error) {
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return Result{}, err
	}
	if _, err := gw.Write(data); err != nil {
		return Result{}, err
	}
	if err := gw.Close(); err != nil {
		return Result{}, err
	}
	out := buf.Bytes()
	res := Result{
		Data:      out,
		Ext:       "gz",
		MimeType:  "application/gzip",
		SizeBytes: len(out),
		Entries:   1,
		InRange:   true,
	}
	if opts.MaxKB > 0 && len(out) > opts.MaxKB*1024 {
		res.InRange = false
		res.Warning = fmt.Sprintf("GZIP is %d B (target max %d B); lossless compression cannot shrink this file further", len(out), opts.MaxKB*1024)
	} else if len(out) >= len(data) {
		res.Warning = "file is already compressed or incompressible; lossless GZIP did not reduce size"
	}
	return res, nil
}

func recompressGZIP(data []byte, opts Options) (Result, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("invalid gzip stream: %w", err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(io.LimitReader(gr, MaxEntryUncompressed+1))
	if err != nil {
		return Result{}, fmt.Errorf("decompress gzip: %w", err)
	}
	if int64(len(raw)) > MaxEntryUncompressed {
		return Result{}, fmt.Errorf("gzip stream exceeds uncompressed safety limit (%d MB)", MaxEntryUncompressed>>20)
	}
	res, err := compressGZIP(raw, opts)
	if err != nil {
		return Result{}, err
	}
	// If input was already compressed at equal/better level, keep the smaller bytes.
	if len(data) <= len(res.Data) {
		res.Data = data
		res.SizeBytes = len(data)
		if opts.MaxKB > 0 && len(data) > opts.MaxKB*1024 {
			res.InRange = false
			res.Warning = fmt.Sprintf("GZIP is %d B (target max %d B); lossless compression cannot shrink this file further", len(data), opts.MaxKB*1024)
		} else {
			res.InRange = true
			res.Warning = "file is already optimally compressed; kept original GZIP stream"
		}
	}
	return res, nil
}

type archiveEntry struct {
	name    string
	data    []byte
	isDir   bool
	isImage bool
}

func compressArchive(filename string, kind Kind, input []byte, opts Options) (Result, error) {
	beforeRep, err := Inspect(filename, input)
	if err != nil {
		return Result{}, err
	}
	zr, err := zip.NewReader(bytes.NewReader(input), int64(len(input)))
	if err != nil {
		return Result{}, fmt.Errorf("invalid archive: %w", err)
	}
	if len(zr.File) > MaxArchiveEntries {
		return Result{}, fmt.Errorf("archive exceeds max entry limit (%d)", MaxArchiveEntries)
	}

	entries := make([]archiveEntry, 0, len(zr.File))
	var totalUncomp int64
	mediaCount := 0
	for _, f := range zr.File {
		if err := validateZipEntryPath(f.Name); err != nil {
			return Result{}, err
		}
		if f.FileInfo().IsDir() {
			entries = append(entries, archiveEntry{name: f.Name, isDir: true})
			continue
		}
		b, err := readZipEntrySafe(f)
		if err != nil {
			return Result{}, fmt.Errorf("entry %q: %w", f.Name, err)
		}
		totalUncomp += int64(len(b))
		if totalUncomp > MaxTotalUncompressed {
			return Result{}, fmt.Errorf("archive exceeds max uncompressed size (%d MB)", MaxTotalUncompressed>>20)
		}
		if opts.StripMetadata && (strings.EqualFold(f.Name, "docProps/core.xml") || strings.EqualFold(f.Name, "docProps/app.xml")) {
			b = scrubCoreXML(b)
		}
		isImg := isMediaImage(strings.ToLower(f.Name))
		if isImg {
			mediaCount++
		}
		entries = append(entries, archiveEntry{
			name:    f.Name,
			data:    b,
			isImage: isImg,
		})
	}

	qMin := opts.QualityMin
	if qMin <= 0 {
		qMin = 20
	}
	dpi := opts.DPI
	if dpi <= 0 {
		dpi = 150
	}

	repack := func(quality int, scale float64) ([]byte, int, error) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, flate.BestCompression)
		})
		compressedImgs := 0
		for _, e := range entries {
			if e.isDir {
				_, _ = zw.Create(e.name)
				continue
			}
			payload := e.data
			method := zip.Deflate
			if e.isImage && (quality > 0 || opts.StripMetadata || opts.Grayscale) {
				ext := strings.ToLower(filepath.Ext(e.name))
				if quality > 0 && (ext == ".jpg" || ext == ".jpeg" || ext == ".png") {
					if img, _, decErr := imgproc.Decode(e.data); decErr == nil {
						work := imgproc.ToNRGBA(img)
						if scale < 0.999 {
							nw := int(math.Round(float64(work.Bounds().Dx()) * scale))
							nh := int(math.Round(float64(work.Bounds().Dy()) * scale))
							if nw < 64 {
								nw = 64
							}
							if nh < 64 {
								nh = 64
							}
							work = imgproc.Resize(work, nw, nh)
						}
						if opts.Grayscale {
							work = imgproc.ToGrayscale(work)
						}
						var enc []byte
						var encErr error
						if ext == ".png" {
							// Keep PNG extension intact so OOXML Content_Types stays valid.
							enc, encErr = imgproc.EncodePNG(work, dpi, opts.StripMetadata)
						} else {
							enc, encErr = imgproc.EncodeJPEG(work, quality, dpi, opts.StripMetadata)
						}
						if encErr == nil && (len(enc) < len(e.data) || opts.StripMetadata || opts.Grayscale) {
							payload = enc
							compressedImgs++
							if ext == ".jpg" || ext == ".jpeg" {
								method = zip.Store // JPEG is already entropy-coded
							}
						}
					}
				}
			}
			hdr := &zip.FileHeader{Name: e.name, Method: method}
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				return nil, 0, err
			}
			if _, err := w.Write(payload); err != nil {
				return nil, 0, err
			}
		}
		if err := zw.Close(); err != nil {
			return nil, 0, err
		}
		return buf.Bytes(), compressedImgs, nil
	}

	maxBytes := opts.MaxKB * 1024
	var out []byte
	usedQ := 0
	usedImgs := 0
	downscaled := false
	inRange := true
	warning := ""

	if maxBytes <= 0 || mediaCount == 0 {
		q := 0
		if mediaCount > 0 && (opts.Grayscale || opts.StripMetadata) {
			q = 82
		}
		out, usedImgs, err = repack(q, 1.0)
		if err != nil {
			return Result{}, err
		}
		usedQ = q
		if maxBytes > 0 && len(out) > maxBytes {
			inRange = false
			warning = fmt.Sprintf("archive is %d B (target max %d B); no compressible embedded images remain", len(out), maxBytes)
		}
	} else {
		// Check lossless Deflate repack first.
		lossless, _, err := repack(0, 1.0)
		if err != nil {
			return Result{}, err
		}
		if len(lossless) <= maxBytes && !opts.Grayscale {
			out = lossless
		} else {
			scales := []float64{1.0, 0.85, 0.70, 0.55, 0.42}
			found := false
			for _, sc := range scales {
				lowTry, comp, err := repack(qMin, sc)
				if err != nil {
					return Result{}, err
				}
				if len(lowTry) > maxBytes {
					out, usedQ, usedImgs, downscaled = lowTry, qMin, comp, sc < 0.999
					continue
				}
				lo, hi := qMin, 92
				out, usedQ, usedImgs, downscaled = lowTry, qMin, comp, sc < 0.999
				found = true
				for lo <= hi {
					mid := (lo + hi) / 2
					cand, c, err := repack(mid, sc)
					if err != nil {
						return Result{}, err
					}
					if len(cand) <= maxBytes {
						out, usedQ, usedImgs = cand, mid, c
						lo = mid + 1
					} else {
						hi = mid - 1
					}
				}
				break
			}
			if !found || len(out) > maxBytes {
				inRange = false
				warning = fmt.Sprintf("archive is %d B (target max %d B)", len(out), maxBytes)
			}
		}
	}

	afterRep, _ := Inspect(filename, out)
	leaksWiped := 0
	if len(beforeRep.Leaks) > len(afterRep.Leaks) {
		leaksWiped = len(beforeRep.Leaks) - len(afterRep.Leaks)
	}
	return Result{
		Data:             out,
		Ext:              string(kind),
		MimeType:         mimeForKind(kind),
		SizeBytes:        len(out),
		Quality:          usedQ,
		Entries:          len(entries),
		ImagesCompressed: usedImgs,
		LeaksWiped:       leaksWiped,
		Downscaled:       downscaled,
		InRange:          inRange,
		Warning:          warning,
		BeforeLeaks:      beforeRep.Leaks,
		AfterLeaks:       afterRep.Leaks,
	}, nil
}

func readZipEntrySafe(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, MaxEntryUncompressed+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaxEntryUncompressed {
		return nil, fmt.Errorf("entry exceeds uncompressed safety limit (%d MB)", MaxEntryUncompressed>>20)
	}
	return data, nil
}

func validateZipEntryPath(name string) error {
	clean := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || clean == ".." || strings.Contains(clean, "/../") {
		return fmt.Errorf("unsafe archive entry path %q", name)
	}
	return nil
}

func safeArchiveName(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	base = strings.ReplaceAll(base, "\x00", "")
	if base == "" || base == "." || base == ".." {
		return "file"
	}
	return base
}

func isMediaImage(lowerPath string) bool {
	ext := filepath.Ext(lowerPath)
	return ext == ".jpg" || ext == ".jpeg" || ext == ".png"
}

func mimeForKind(k Kind) string {
	switch k {
	case KindDOCX:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case KindPPTX:
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case KindXLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case KindZIP:
		return "application/zip"
	case KindGZIP:
		return "application/gzip"
	default:
		return "application/octet-stream"
	}
}

var coreXMLFields = []struct {
	tag   string
	label string
}{
	{"dc:creator", "Creator"},
	{"cp:lastModifiedBy", "LastModifiedBy"},
	{"dc:title", "Title"},
	{"dc:subject", "Subject"},
	{"cp:keywords", "Keywords"},
	{"Company", "Company"},
}

func extractCoreXMLTags(xmlBytes []byte, out map[string]string) {
	for _, f := range coreXMLFields {
		re := regexp.MustCompile(`<` + regexp.QuoteMeta(f.tag) + `[^>]*>([^<]{1,200})</` + regexp.QuoteMeta(f.tag) + `>`)
		if m := re.FindSubmatch(xmlBytes); len(m) == 2 {
			val := strings.TrimSpace(string(m[1]))
			if val != "" {
				out[f.label] = val
			}
		}
	}
}

func scrubCoreXML(xmlBytes []byte) []byte {
	out := xmlBytes
	for _, f := range coreXMLFields {
		re := regexp.MustCompile(`(<` + regexp.QuoteMeta(f.tag) + `[^>]*>)[^<]*(</` + regexp.QuoteMeta(f.tag) + `>)`)
		out = re.ReplaceAll(out, []byte("${1}${2}"))
	}
	return out
}
