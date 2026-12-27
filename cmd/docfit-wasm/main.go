//go:build js && wasm

// docfit-wasm exposes docfit's zero-dependency Go image, PDF, and presets engine
// directly to browsers (Android, iOS, Linux, Windows, macOS) inside WebAssembly.
// All document processing executes 100% locally inside the browser sandbox.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"syscall/js"

	"github.com/gk1212-cloud/docfit/internal/fileproc"
	"github.com/gk1212-cloud/docfit/internal/imgproc"
	"github.com/gk1212-cloud/docfit/internal/pdfproc"
	"github.com/gk1212-cloud/docfit/internal/presets"
)

type wasmOptions struct {
	Format           string  `json:"format"`
	Width            int     `json:"width"`
	Height           int     `json:"height"`
	MaxWidth         int     `json:"max_width"`
	MaxHeight        int     `json:"max_height"`
	MinKB            float64 `json:"min_kb"`
	MaxKB            float64 `json:"max_kb"`
	TargetKB         float64 `json:"target_kb"`
	DPI              int     `json:"dpi"`
	FitMode          string  `json:"fit_mode"`
	PageSize         string  `json:"page_size"`
	Grayscale        bool    `json:"grayscale"`
	EnhanceSignature bool    `json:"enhance_signature"`
	StripMetadata    bool    `json:"strip_metadata"`
	AllowDownscale   bool    `json:"allow_downscale"`
}

type apiResponse struct {
	Error              string   `json:"error,omitempty"`
	Filename           string   `json:"filename,omitempty"`
	Format             string   `json:"format,omitempty"`
	MimeType           string   `json:"mime_type,omitempty"`
	Width              int      `json:"width,omitempty"`
	Height             int      `json:"height,omitempty"`
	Pages              int      `json:"pages,omitempty"`
	DPI                int      `json:"dpi,omitempty"`
	Entries            int      `json:"entries,omitempty"`
	BeforeSize         int      `json:"before_size,omitempty"`
	AfterSize          int      `json:"after_size,omitempty"`
	Quality            int      `json:"quality,omitempty"`
	Padded             bool     `json:"padded,omitempty"`
	Downscaled         bool     `json:"downscaled,omitempty"`
	ExactMatch         bool     `json:"exact_match,omitempty"`
	MinAchievableBytes int      `json:"min_achievable_bytes,omitempty"`
	InRange            bool     `json:"in_range"`
	Warning            string   `json:"warning,omitempty"`
	BeforeLeak         []string `json:"before_leaks,omitempty"`
	AfterLeak          []string `json:"after_leaks,omitempty"`
	LeaksWiped         int      `json:"leaks_wiped"`
	DataBase64         string   `json:"data_base64,omitempty"`
}

func main() {
	js.Global().Set("docfitPresets", js.FuncOf(handlePresets))
	js.Global().Set("docfitFit", js.FuncOf(handleFit))
	js.Global().Set("docfitMerge", js.FuncOf(handleMerge))
	js.Global().Set("docfitZip", js.FuncOf(handleZip))
	js.Global().Set("docfitReady", js.ValueOf(true))
	select {} // keep runtime alive for browser calls
}

func handlePresets(_ js.Value, _ []js.Value) any {
	return marshal(map[string]any{
		"categories": presets.Categories(),
		"presets":    presets.All(),
	})
}

func handleFit(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return errJSON("expected (filename, uint8Array, optionsJSON)")
	}
	filename := args[0].String()
	data := copyJSBytes(args[1])
	var opts wasmOptions
	if err := json.Unmarshal([]byte(args[2].String()), &opts); err != nil {
		return errJSON("invalid options: " + err.Error())
	}
	if opts.DPI <= 0 {
		opts.DPI = 200
	}
	if opts.PageSize == "" {
		opts.PageSize = "a4"
	}
	if opts.Format == "" {
		opts.Format = "auto"
	}
	minBytes := int(opts.MinKB*1024 + 0.5)
	maxBytes := int(opts.MaxKB*1024 + 0.5)
	targetBytes := int(opts.TargetKB*1024 + 0.5)
	if targetBytes > 0 {
		minBytes = targetBytes
		maxBytes = targetBytes
	}
	baseName := sanitizeFilename(filename)
	isPDF := bytes.HasPrefix(data, []byte("%PDF-"))
	isImg := imgproc.InspectMetadata(data).Format != "unknown"
	fmtLower := strings.ToLower(opts.Format)

	if fmtLower == "zip" || fmtLower == "gz" || fmtLower == "gzip" || (!isPDF && !isImg) {
		maxKBInt := int(opts.MaxKB + 0.5)
		if targetBytes > 0 {
			maxKBInt = (targetBytes + 1023) / 1024
		}
		res, err := fileproc.Compress(filename, data, fileproc.Options{
			Format:        fmtLower,
			MinKB:         int(opts.MinKB + 0.5),
			MaxKB:         maxKBInt,
			DPI:           opts.DPI,
			Grayscale:     opts.Grayscale,
			StripMetadata: opts.StripMetadata,
		})
		if err != nil {
			return errJSON(err.Error())
		}
		outName := baseName + "-fit." + res.Ext
		if res.Ext == "gz" {
			outName = filepath.Base(filename) + ".gz"
		}
		return marshal(apiResponse{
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
	}

	if isPDF {
		res, err := pdfproc.FitPDF(data, pdfproc.FitPDFOptions{
			MinBytes:      minBytes,
			MaxBytes:      maxBytes,
			TargetBytes:   targetBytes,
			DPI:           opts.DPI,
			Grayscale:     opts.Grayscale,
			StripMetadata: opts.StripMetadata,
		})
		if err != nil {
			return errJSON(err.Error())
		}
		return marshal(apiResponse{
			Filename:           baseName + "-fit.pdf",
			Format:             "pdf",
			MimeType:           "application/pdf",
			Pages:              res.AfterMeta.Pages,
			DPI:                opts.DPI,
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

	if strings.EqualFold(opts.Format, "pdf") {
		img, beforeMeta, err := imgproc.Decode(data)
		if err != nil {
			return errJSON(err.Error())
		}
		res, err := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
			PageSize:         opts.PageSize,
			DPI:              opts.DPI,
			MinBytes:         minBytes,
			MaxBytes:         maxBytes,
			TargetBytes:      targetBytes,
			Grayscale:        opts.Grayscale,
			EnhanceSignature: opts.EnhanceSignature,
			StripMetadata:    opts.StripMetadata,
		})
		if err != nil {
			return errJSON(err.Error())
		}
		return marshal(apiResponse{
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
	}

	res, err := imgproc.FitBytes(data, imgproc.FitOptions{
		Format:           opts.Format,
		Width:            opts.Width,
		Height:           opts.Height,
		MaxWidth:         opts.MaxWidth,
		MaxHeight:        opts.MaxHeight,
		MinBytes:         minBytes,
		MaxBytes:         maxBytes,
		TargetBytes:      targetBytes,
		DPI:              opts.DPI,
		FitMode:          opts.FitMode,
		Grayscale:        opts.Grayscale,
		EnhanceSignature: opts.EnhanceSignature,
		StripMetadata:    opts.StripMetadata,
		AllowDownscale:   opts.AllowDownscale,
	})
	if err != nil {
		return errJSON(err.Error())
	}
	mime := "image/jpeg"
	ext := "jpg"
	if res.Format == "png" {
		mime = "image/png"
		ext = "png"
	}
	return marshal(apiResponse{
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

func handleMerge(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return errJSON("expected (itemsArray, optionsJSON)")
	}
	arr := args[0]
	n := arr.Length()
	if n == 0 {
		return errJSON("upload at least one image or PDF")
	}
	if n > 50 {
		return errJSON("maximum 50 files per merge")
	}
	var opts wasmOptions
	if err := json.Unmarshal([]byte(args[1].String()), &opts); err != nil {
		return errJSON("invalid options: " + err.Error())
	}
	if opts.DPI <= 0 {
		opts.DPI = 200
	}
	if opts.PageSize == "" {
		opts.PageSize = "a4"
	}

	raws := make([][]byte, 0, n)
	names := make([]string, 0, n)
	totalIn := 0
	allImg, allPDF := true, true
	leaksBefore := 0
	for i := 0; i < n; i++ {
		item := arr.Index(i)
		name := item.Get("name").String()
		b := copyJSBytes(item.Get("bytes"))
		raws = append(raws, b)
		names = append(names, name)
		totalIn += len(b)
		if bytes.HasPrefix(b, []byte("%PDF-")) {
			allImg = false
			if rep, err := pdfproc.InspectPDF(b); err == nil {
				leaksBefore += len(rep.Leaks)
			}
		} else {
			allPDF = false
			leaksBefore += len(imgproc.InspectMetadata(b).Leaks)
		}
	}

	var out []byte
	var pages, quality int
	var padded, downscaled bool
	inRange := true
	var warning string

	mergeMinB := int(opts.MinKB*1024 + 0.5)
	mergeMaxB := int(opts.MaxKB*1024 + 0.5)
	mergeTargetB := int(opts.TargetKB*1024 + 0.5)
	if allImg {
		imgs := make([]image.Image, 0, len(raws))
		for i, b := range raws {
			img, _, err := imgproc.Decode(b)
			if err != nil {
				return errJSON(fmt.Sprintf("%s: %s", names[i], err.Error()))
			}
			imgs = append(imgs, img)
		}
		res, err := pdfproc.BuildFromImages(imgs, pdfproc.PageOptions{
			PageSize:         opts.PageSize,
			DPI:              opts.DPI,
			MinBytes:         mergeMinB,
			MaxBytes:         mergeMaxB,
			TargetBytes:      mergeTargetB,
			Grayscale:        opts.Grayscale,
			EnhanceSignature: opts.EnhanceSignature,
			StripMetadata:    true,
		})
		if err != nil {
			return errJSON(err.Error())
		}
		out, pages, quality, padded, downscaled, inRange, warning = res.Data, res.Pages, res.Quality, res.Padded, res.Downscaled, res.InRange, res.Warning
	} else {
		var pdfs [][]byte
		if allPDF {
			pdfs = raws
		} else {
			for i, b := range raws {
				if bytes.HasPrefix(b, []byte("%PDF-")) {
					pdfs = append(pdfs, b)
				} else {
					img, _, err := imgproc.Decode(b)
					if err != nil {
						return errJSON(fmt.Sprintf("%s: %s", names[i], err.Error()))
					}
					part, err := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
						PageSize:         opts.PageSize,
						DPI:              opts.DPI,
						Grayscale:        opts.Grayscale,
						EnhanceSignature: opts.EnhanceSignature,
						StripMetadata:    true,
					})
					if err != nil {
						return errJSON(err.Error())
					}
					pdfs = append(pdfs, part.Data)
				}
			}
		}
		var err error
		out, pages, err = pdfproc.MergePDFs(pdfs)
		if err != nil {
			return errJSON(err.Error())
		}
		if mergeMaxB > 0 || mergeMinB > 0 || mergeTargetB > 0 {
			res, err := pdfproc.FitPDF(out, pdfproc.FitPDFOptions{
				MinBytes:      mergeMinB,
				MaxBytes:      mergeMaxB,
				TargetBytes:   mergeTargetB,
				DPI:           opts.DPI,
				Grayscale:     opts.Grayscale,
				StripMetadata: true,
			})
			if err != nil {
				return errJSON(err.Error())
			}
			out, quality, padded, downscaled, inRange, warning = res.Data, res.Quality, res.Padded, res.Downscaled, res.InRange, res.Warning
		}
	}

	return marshal(apiResponse{
		Filename:   "merged-fit.pdf",
		Format:     "pdf",
		MimeType:   "application/pdf",
		Pages:      pages,
		DPI:        opts.DPI,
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

func handleZip(_ js.Value, args []js.Value) any {
	if len(args) < 2 {
		return errJSON("expected (itemsArray, optionsJSON)")
	}
	arr := args[0]
	n := arr.Length()
	if n == 0 {
		return errJSON("upload at least one file")
	}
	if n > fileproc.MaxArchiveEntries {
		return errJSON("too many files")
	}
	var opts wasmOptions
	_ = json.Unmarshal([]byte(args[1].String()), &opts)
	names := make([]string, 0, n)
	payloads := make([][]byte, 0, n)
	totalIn := 0
	for i := 0; i < n; i++ {
		item := arr.Index(i)
		b := copyJSBytes(item.Get("bytes"))
		names = append(names, item.Get("name").String())
		payloads = append(payloads, b)
		totalIn += len(b)
	}
	res, err := fileproc.PackToZIP(names, payloads, fileproc.Options{MaxKB: int(opts.MaxKB + 0.5)})
	if err != nil {
		return errJSON(err.Error())
	}
	return marshal(apiResponse{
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

func copyJSBytes(val js.Value) []byte {
	n := val.Get("byteLength").Int()
	if n > imgproc.MaxImageBytes {
		n = imgproc.MaxImageBytes
	}
	buf := make([]byte, n)
	js.CopyBytesToGo(buf, val)
	return buf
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

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func errJSON(msg string) string {
	return marshal(apiResponse{Error: msg, InRange: false})
}

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
