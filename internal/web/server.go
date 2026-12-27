// Package web serves docfit's zero-dependency, 100% offline localhost web UI.
// All file processing happens strictly in memory on 127.0.0.1 with zero disk storage.
package web

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gk1212-cloud/docfit/internal/fileproc"
	"github.com/gk1212-cloud/docfit/internal/imgproc"
	"github.com/gk1212-cloud/docfit/internal/pdfproc"
	"github.com/gk1212-cloud/docfit/internal/presets"
)

//go:embed static/*
var staticFS embed.FS

const maxUploadBytes = 50 << 20 // 50 MB in-memory limit

// Server serves the embedded local web interface.
type Server struct {
	mux     *http.ServeMux
	presets []presets.Preset
}

// NewServer constructs a configured local docfit HTTP handler.
func NewServer(customPresets []presets.Preset) (*Server, error) {
	p := customPresets
	if len(p) == 0 {
		p = presets.All()
	}
	s := &Server{
		mux:     http.NewServeMux(),
		presets: p,
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("/", http.FileServer(http.FS(sub)))
	s.mux.HandleFunc("/api/presets", s.handlePresets)
	s.mux.HandleFunc("/api/inspect", s.handleInspect)
	s.mux.HandleFunc("/api/fit", s.handleFit)
	s.mux.HandleFunc("/api/merge", s.handleMerge)
	s.mux.HandleFunc("/api/zip", s.handleZip)
	s.mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "offline": true})
	})
	return s, nil
}

// Handler returns the root http.Handler with strict localhost security headers,
// DNS-rebinding Host validation, and cross-origin CSRF protection.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedHost(r.Host) {
			writeError(w, http.StatusForbidden, "forbidden host header")
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/") {
			if !isSameOrigin(r) {
				writeError(w, http.StatusForbidden, "cross-origin request blocked")
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
		}
		s.mux.ServeHTTP(w, r)
	})
}

func isAllowedHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isSameOrigin(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Same-origin non-browser clients (e.g. curl/tests) omit Origin.
		return true
	}
	originHost := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(origin), "http://"), "https://")
	if idx := strings.IndexByte(originHost, '/'); idx >= 0 {
		originHost = originHost[:idx]
	}
	return originHost == strings.ToLower(r.Host) || isAllowedHost(originHost)
}

func sanitizeFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
		if b.Len() >= 80 {
			break
		}
	}
	out := strings.Trim(b.String(), "._-")
	if out == "" {
		return "document"
	}
	return out
}

// ListenAndServe binds strictly to localhost (127.0.0.1) unless host is explicitly overridden.
func (s *Server) ListenAndServe(host string, port int, onReady func(url string)) error {
	if host == "" {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	url := "http://" + ln.Addr().String()
	if onReady != nil {
		onReady(url)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	return srv.Serve(ln)
}

func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"categories": presets.Categories(),
		"presets":    s.presets,
	})
}

func (s *Server) handleInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "failed to read upload: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "read file failed")
		return
	}
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		rep, err := pdfproc.InspectPDF(data)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"filename": header.Filename, "report": rep})
		return
	}
	if imgRep := imgproc.InspectMetadata(data); imgRep.Format != "unknown" {
		writeJSON(w, http.StatusOK, map[string]any{"filename": header.Filename, "report": imgRep})
		return
	}
	rep, err := fileproc.Inspect(header.Filename, data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"filename": header.Filename, "report": rep})
}

type fitAPIResponse struct {
	Filename           string   `json:"filename"`
	Format             string   `json:"format"`
	MimeType           string   `json:"mime_type"`
	Width              int      `json:"width,omitempty"`
	Height             int      `json:"height,omitempty"`
	Pages              int      `json:"pages,omitempty"`
	DPI                int      `json:"dpi,omitempty"`
	Entries            int      `json:"entries,omitempty"`
	BeforeSize         int      `json:"before_size"`
	AfterSize          int      `json:"after_size"`
	Quality            int      `json:"quality,omitempty"`
	Padded             bool     `json:"padded,omitempty"`
	Downscaled         bool     `json:"downscaled,omitempty"`
	ExactMatch         bool     `json:"exact_match,omitempty"`
	MinAchievableBytes int      `json:"min_achievable_bytes,omitempty"`
	InRange            bool     `json:"in_range"`
	Warning            string   `json:"warning,omitempty"`
	BeforeLeak         []string `json:"before_leaks"`
	AfterLeak          []string `json:"after_leaks"`
	LeaksWiped         int      `json:"leaks_wiped"`
	DataBase64         string   `json:"data_base64"`
}

func (s *Server) handleFit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "failed to read upload: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "read file failed")
		return
	}

	opts := parseFormOptions(r)
	isPDFInput := bytes.HasPrefix(data, []byte("%PDF-"))
	isImgInput := imgproc.InspectMetadata(data).Format != "unknown"
	baseName := sanitizeFilename(header.Filename)

	// Universal fallback: explicit zip/gz, Office OOXML, archives, or ANY other file type.
	if opts.format == "zip" || opts.format == "gz" || opts.format == "gzip" || (!isPDFInput && !isImgInput) {
		res, err := fileproc.Compress(header.Filename, data, fileproc.Options{
			Format:        opts.format,
			MinKB:         opts.minKB,
			MaxKB:         opts.maxKB,
			DPI:           opts.dpi,
			Grayscale:     opts.grayscale,
			StripMetadata: opts.stripMeta,
		})
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		outName := baseName + "-fit." + res.Ext
		if res.Ext == "gz" {
			outName = filepath.Base(header.Filename) + ".gz"
		}
		writeJSON(w, http.StatusOK, fitAPIResponse{
			Filename:   outName,
			Format:     res.Ext,
			MimeType:   res.MimeType,
			Entries:    res.Entries,
			BeforeSize: len(data),
			AfterSize:  res.SizeBytes,
			Quality:    res.Quality,
			Downscaled: res.Downscaled,
			InRange:    res.InRange,
			Warning:    res.Warning,
			BeforeLeak: nonNil(res.BeforeLeaks),
			AfterLeak:  nonNil(res.AfterLeaks),
			LeaksWiped: res.LeaksWiped,
			DataBase64: base64.StdEncoding.EncodeToString(res.Data),
		})
		return
	}

	if isPDFInput {
		res, err := pdfproc.FitPDF(data, pdfproc.FitPDFOptions{
			MinBytes:      opts.minBytes,
			MaxBytes:      opts.maxBytes,
			TargetBytes:   opts.targetBytes,
			DPI:           opts.dpi,
			Grayscale:     opts.grayscale,
			StripMetadata: opts.stripMeta,
		})
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, fitAPIResponse{
			Filename:           baseName + "-fit.pdf",
			Format:             "pdf",
			MimeType:           "application/pdf",
			Pages:              res.AfterMeta.Pages,
			DPI:                opts.dpi,
			BeforeSize:         len(data),
			AfterSize:          res.SizeBytes,
			Quality:            res.Quality,
			Padded:             res.Padded,
			Downscaled:         res.Downscaled,
			ExactMatch:         res.ExactMatch,
			MinAchievableBytes: res.MinAchievableBytes,
			InRange:            res.InRange,
			Warning:            res.Warning,
			BeforeLeak:         nonNil(res.BeforeMeta.Leaks),
			AfterLeak:          nonNil(res.AfterMeta.Leaks),
			LeaksWiped:         res.LeaksWiped,
			DataBase64:         base64.StdEncoding.EncodeToString(res.Data),
		})
		return
	}

	// Image input -> PDF output.
	if opts.format == "pdf" {
		img, beforeMeta, err := imgproc.Decode(data)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		res, err := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
			PageSize:         opts.pageSize,
			DPI:              opts.dpi,
			MinBytes:         opts.minBytes,
			MaxBytes:         opts.maxBytes,
			TargetBytes:      opts.targetBytes,
			Grayscale:        opts.grayscale,
			EnhanceSignature: opts.enhanceSig,
			StripMetadata:    opts.stripMeta,
		})
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, fitAPIResponse{
			Filename:           baseName + "-fit.pdf",
			Format:             "pdf",
			MimeType:           "application/pdf",
			Pages:              res.Pages,
			DPI:                res.DPI,
			BeforeSize:         len(data),
			AfterSize:          res.SizeBytes,
			Quality:            res.Quality,
			Padded:             res.Padded,
			Downscaled:         res.Downscaled,
			ExactMatch:         res.ExactMatch,
			MinAchievableBytes: res.MinAchievableBytes,
			InRange:            res.InRange,
			Warning:            res.Warning,
			BeforeLeak:         nonNil(beforeMeta.Leaks),
			AfterLeak:          []string{},
			LeaksWiped:         len(beforeMeta.Leaks),
			DataBase64:         base64.StdEncoding.EncodeToString(res.Data),
		})
		return
	}

	// Image input -> Image output (JPG/PNG).
	res, err := imgproc.FitBytes(data, imgproc.FitOptions{
		Format:           opts.format,
		Width:            opts.width,
		Height:           opts.height,
		MaxWidth:         opts.maxWidth,
		MaxHeight:        opts.maxHeight,
		MinBytes:         opts.minBytes,
		MaxBytes:         opts.maxBytes,
		TargetBytes:      opts.targetBytes,
		DPI:              opts.dpi,
		FitMode:          opts.fitMode,
		Grayscale:        opts.grayscale,
		EnhanceSignature: opts.enhanceSig,
		StripMetadata:    opts.stripMeta,
		AllowDownscale:   opts.allowDownscale,
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	mime := "image/jpeg"
	ext := "jpg"
	if res.Format == "png" {
		mime = "image/png"
		ext = "png"
	}
	writeJSON(w, http.StatusOK, fitAPIResponse{
		Filename:           baseName + "-fit." + ext,
		Format:             res.Format,
		MimeType:           mime,
		Width:              res.Width,
		Height:             res.Height,
		DPI:                res.DPI,
		BeforeSize:         len(data),
		AfterSize:          res.SizeBytes,
		Quality:            res.Quality,
		Padded:             res.Padded,
		Downscaled:         res.Downscaled,
		ExactMatch:         res.ExactMatch,
		MinAchievableBytes: res.MinAchievableBytes,
		InRange:            res.InRange,
		Warning:            res.Warning,
		BeforeLeak:         nonNil(res.BeforeMeta.Leaks),
		AfterLeak:          nonNil(res.AfterMeta.Leaks),
		LeaksWiped:         res.LeaksWiped,
		DataBase64:         base64.StdEncoding.EncodeToString(res.Data),
	})
}

func (s *Server) handleMerge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "failed to read upload: "+err.Error())
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "upload at least one image or PDF")
		return
	}
	if len(files) > 50 {
		writeError(w, http.StatusBadRequest, "maximum 50 files per merge")
		return
	}
	opts := parseFormOptions(r)

	var totalIn int
	var allPDFs [][]byte
	var allImages []image.Image
	allArePDF := true
	allAreImg := true
	var leaksBefore int

	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "open file failed")
			return
		}
		b, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "read file failed")
			return
		}
		totalIn += len(b)
		if bytes.HasPrefix(b, []byte("%PDF-")) {
			allAreImg = false
			if rep, err := pdfproc.InspectPDF(b); err == nil {
				leaksBefore += len(rep.Leaks)
			}
			allPDFs = append(allPDFs, b)
		} else {
			allArePDF = false
			img, meta, err := imgproc.Decode(b)
			if err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("%s: %s", fh.Filename, err.Error()))
				return
			}
			leaksBefore += len(meta.Leaks)
			allImages = append(allImages, img)
		}
	}

	var out []byte
	var pages int
	var quality int
	var padded, downscaled bool
	inRange := true
	var warning string

	if allAreImg {
		res, err := pdfproc.BuildFromImages(allImages, pdfproc.PageOptions{
			PageSize:         opts.pageSize,
			DPI:              opts.dpi,
			MinKB:            opts.minKB,
			MaxKB:            opts.maxKB,
			Grayscale:        opts.grayscale,
			EnhanceSignature: opts.enhanceSig,
			StripMetadata:    true,
		})
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		out, pages, quality, padded, downscaled, inRange, warning = res.Data, res.Pages, res.Quality, res.Padded, res.Downscaled, res.InRange, res.Warning
	} else {
		// If mixed images + PDFs, turn each image into its own single-page PDF first.
		if !allArePDF {
			var mixed [][]byte
			for _, fh := range files {
				f, _ := fh.Open()
				b, _ := io.ReadAll(f)
				_ = f.Close()
				if bytes.HasPrefix(b, []byte("%PDF-")) {
					mixed = append(mixed, b)
				} else {
					img, _, err := imgproc.Decode(b)
					if err != nil {
						writeError(w, http.StatusBadRequest, err.Error())
						return
					}
					part, err := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
						PageSize:         opts.pageSize,
						DPI:              opts.dpi,
						Grayscale:        opts.grayscale,
						EnhanceSignature: opts.enhanceSig,
						StripMetadata:    true,
					})
					if err != nil {
						writeError(w, http.StatusUnprocessableEntity, err.Error())
						return
					}
					mixed = append(mixed, part.Data)
				}
			}
			allPDFs = mixed
		}
		var err error
		out, pages, err = pdfproc.MergePDFs(allPDFs)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if opts.maxKB > 0 || opts.minKB > 0 {
			res, err := pdfproc.FitPDF(out, pdfproc.FitPDFOptions{
				MinKB:         opts.minKB,
				MaxKB:         opts.maxKB,
				DPI:           opts.dpi,
				Grayscale:     opts.grayscale,
				StripMetadata: true,
			})
			if err != nil {
				writeError(w, http.StatusUnprocessableEntity, err.Error())
				return
			}
			out, quality, padded, downscaled, inRange, warning = res.Data, res.Quality, res.Padded, res.Downscaled, res.InRange, res.Warning
		}
	}

	writeJSON(w, http.StatusOK, fitAPIResponse{
		Filename:   "merged-fit.pdf",
		Format:     "pdf",
		MimeType:   "application/pdf",
		Pages:      pages,
		DPI:        opts.dpi,
		BeforeSize: totalIn,
		AfterSize:  len(out),
		Quality:    quality,
		Padded:     padded,
		Downscaled: downscaled,
		InRange:    inRange,
		Warning:    warning,
		BeforeLeak: []string{},
		AfterLeak:  []string{},
		LeaksWiped: leaksBefore,
		DataBase64: base64.StdEncoding.EncodeToString(out),
	})
}

func (s *Server) handleZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "failed to read upload: "+err.Error())
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "upload at least one file")
		return
	}
	if len(files) > fileproc.MaxArchiveEntries {
		writeError(w, http.StatusBadRequest, "too many files")
		return
	}
	opts := parseFormOptions(r)
	names := make([]string, 0, len(files))
	payloads := make([][]byte, 0, len(files))
	totalIn := 0
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "open file failed")
			return
		}
		b, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "read file failed")
			return
		}
		names = append(names, fh.Filename)
		payloads = append(payloads, b)
		totalIn += len(b)
	}
	res, err := fileproc.PackToZIP(names, payloads, fileproc.Options{MaxKB: opts.maxKB})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, fitAPIResponse{
		Filename:   "docfit-archive.zip",
		Format:     res.Ext,
		MimeType:   res.MimeType,
		Entries:    res.Entries,
		BeforeSize: totalIn,
		AfterSize:  res.SizeBytes,
		InRange:    res.InRange,
		Warning:    res.Warning,
		BeforeLeak: []string{},
		AfterLeak:  []string{},
		DataBase64: base64.StdEncoding.EncodeToString(res.Data),
	})
}

type parsedOpts struct {
	format         string
	width          int
	height         int
	maxWidth       int
	maxHeight      int
	minKB          int
	maxKB          int
	minBytes       int
	maxBytes       int
	targetBytes    int
	dpi            int
	fitMode        string
	pageSize       string
	grayscale      bool
	enhanceSig     bool
	stripMeta      bool
	allowDownscale bool
}

func parseFormOptions(r *http.Request) parsedOpts {
	minKBf := atofSafe(r.FormValue("min_kb"))
	maxKBf := atofSafe(r.FormValue("max_kb"))
	targetKBf := atofSafe(r.FormValue("target_kb"))
	o := parsedOpts{
		format:      strings.ToLower(strings.TrimSpace(r.FormValue("format"))),
		width:       atoiSafe(r.FormValue("width")),
		height:      atoiSafe(r.FormValue("height")),
		maxWidth:    atoiSafe(r.FormValue("max_width")),
		maxHeight:   atoiSafe(r.FormValue("max_height")),
		minKB:       int(minKBf + 0.5),
		maxKB:       int(maxKBf + 0.5),
		minBytes:    int(minKBf*1024 + 0.5),
		maxBytes:    int(maxKBf*1024 + 0.5),
		targetBytes: int(targetKBf*1024 + 0.5),
		dpi:         atoiSafe(r.FormValue("dpi")),
		fitMode:     strings.TrimSpace(r.FormValue("fit_mode")),
		pageSize:    strings.TrimSpace(r.FormValue("page_size")),
		stripMeta:   r.FormValue("strip_metadata") != "false",
	}
	if o.targetBytes > 0 {
		o.minBytes = o.targetBytes
		o.maxBytes = o.targetBytes
		o.maxKB = (o.targetBytes + 1023) / 1024
	}
	o.grayscale = r.FormValue("grayscale") == "true"
	o.enhanceSig = r.FormValue("enhance_signature") == "true"
	o.allowDownscale = r.FormValue("allow_downscale") == "true"
	if o.dpi <= 0 {
		o.dpi = 200
	}
	if o.pageSize == "" {
		o.pageSize = "a4"
	}
	if o.format == "" {
		o.format = "auto"
	}
	return o
}

func atofSafe(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 {
		return 0
	}
	return f
}

func atoiSafe(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	if n < 0 {
		return 0
	}
	return n
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
