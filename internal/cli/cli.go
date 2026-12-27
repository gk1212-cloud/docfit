// Package cli implements docfit's command-line interface.
package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/gk1212-cloud/docfit/internal/fileproc"
	"github.com/gk1212-cloud/docfit/internal/imgproc"
	"github.com/gk1212-cloud/docfit/internal/pdfproc"
	"github.com/gk1212-cloud/docfit/internal/presets"
	"github.com/gk1212-cloud/docfit/internal/web"
)

// Version is set at build time via -ldflags when cutting releases.
var Version = "0.1.0"

// Run dispatches CLI arguments and returns a POSIX exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	cmd := strings.ToLower(args[0])
	rest := args[1:]
	switch cmd {
	case "fit":
		return cmdFit(rest, stdout, stderr)
	case "merge":
		return cmdMerge(rest, stdout, stderr)
	case "zip", "archive":
		return cmdZip(rest, stdout, stderr)
	case "inspect":
		return cmdInspect(rest, stdout, stderr)
	case "scrub":
		return cmdScrub(rest, stdout, stderr)
	case "presets", "list":
		return cmdPresets(rest, stdout, stderr)
	case "serve", "ui":
		return cmdServe(rest, stdout, stderr)
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "docfit %s\n", Version)
		return 0
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", cmd)
		printUsage(stderr)
		return 1
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `docfit %s — Zero-upload offline universal file & document compressor

Usage:
  docfit fit <file...> [flags]      Compress ANY file (images, PDF, DOCX/PPTX/XLSX, ZIP, GZ, etc.)
  docfit merge <file...> -o out.pdf Combine images/PDFs into one metadata-free PDF
  docfit zip <file...> -o out.zip   Pack any files into a max-compression ZIP archive
  docfit inspect <file...> [--json] X-ray dimensions, DPI, archive entries & privacy leaks
  docfit scrub <file...> [flags]    Strip EXIF/GPS/XMP/PDF/Office metadata losslessly
  docfit presets [query] [--json]   List or search built-in India & global presets
  docfit serve [--port 8765]        Start the 100%% offline local web UI
  docfit version                    Print version

Examples:
  docfit fit photo.jpg --preset ssc-photo
  docfit fit slides.pptx --max-kb 2000
  docfit fit report.docx --max-kb 500
  docfit fit data.csv --format gz
  docfit zip notes.txt photo.jpg -o bundle.zip
  docfit merge page1.jpg page2.jpg --max-kb 300 -o application.pdf
  docfit inspect passport.jpg
  docfit serve
`, Version)
}

func cmdPresets(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("presets", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	customFile := fs.String("presets-file", "", "load custom JSON presets file")
	args = moveFlagsFirst(args, map[string]bool{"--json": true, "-json": true})
	if err := fs.Parse(args); err != nil {
		return 1
	}

	var list []presets.Preset
	if *customFile != "" {
		var err error
		list, err = presets.LoadCustom(*customFile)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	} else {
		list = presets.All()
	}

	if q := strings.ToLower(strings.TrimSpace(strings.Join(fs.Args(), " "))); q != "" {
		var filtered []presets.Preset
		for _, p := range list {
			hay := strings.ToLower(p.ID + " " + p.Name + " " + string(p.Category) + " " + p.Description)
			if strings.Contains(hay, q) {
				filtered = append(filtered, p)
			}
		}
		list = filtered
	}

	if *asJSON {
		return emitJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No matching presets found.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFMT\tSIZE\tDIMENSIONS\tDPI\tCATEGORY")
	fmt.Fprintln(tw, "--\t---\t----\t----------\t---\t--------")
	for _, p := range list {
		size := "any"
		if p.MinKB > 0 && p.MaxKB > 0 {
			size = fmt.Sprintf("%d-%d KB", p.MinKB, p.MaxKB)
		} else if p.MaxKB > 0 {
			size = fmt.Sprintf("<=%d KB", p.MaxKB)
		} else if p.MinKB > 0 {
			size = fmt.Sprintf(">=%d KB", p.MinKB)
		}
		dims := "-"
		if p.Width > 0 && p.Height > 0 {
			dims = fmt.Sprintf("%dx%d", p.Width, p.Height)
		} else if p.MaxWidth > 0 || p.MaxHeight > 0 {
			dims = fmt.Sprintf("<=%dx%d", p.MaxWidth, p.MaxHeight)
		} else if p.PageSize != "" {
			dims = strings.ToUpper(p.PageSize)
		}
		dpi := "-"
		if p.DPI > 0 {
			dpi = strconv.Itoa(p.DPI)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", p.ID, strings.ToUpper(p.Format), size, dims, dpi, p.Category)
	}
	_ = tw.Flush()
	fmt.Fprintln(stdout, "\nNote: Verify limits against your latest official portal notification before submitting.")
	return 0
}

func cmdInspect(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	args = moveFlagsFirst(args, map[string]bool{"--json": true, "-json": true})
	if err := fs.Parse(args); err != nil {
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(stderr, "usage: docfit inspect <file...> [--json]")
		return 1
	}

	type entry struct {
		File   string `json:"file"`
		Report any    `json:"report"`
	}
	var results []entry
	exitCode := 0

	for _, path := range files {
		data, err := readFileSafe(path)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", path, err)
			exitCode = 1
			continue
		}
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			rep, err := pdfproc.InspectPDF(data)
			if err != nil {
				fmt.Fprintf(stderr, "error inspecting %s: %v\n", path, err)
				exitCode = 1
				continue
			}
			results = append(results, entry{File: path, Report: rep})
			if !*asJSON {
				printPDFReport(stdout, path, rep)
			}
		} else if imgRep := imgproc.InspectMetadata(data); imgRep.Format != "unknown" {
			results = append(results, entry{File: path, Report: imgRep})
			if !*asJSON {
				printImgReport(stdout, path, imgRep)
			}
		} else {
			rep, err := fileproc.Inspect(path, data)
			if err != nil {
				fmt.Fprintf(stderr, "error inspecting %s: %v\n", path, err)
				exitCode = 1
				continue
			}
			results = append(results, entry{File: path, Report: rep})
			if !*asJSON {
				printFileReport(stdout, path, rep)
			}
		}
	}
	if *asJSON {
		var code int
		if len(results) == 1 {
			code = emitJSON(stdout, results[0])
		} else {
			code = emitJSON(stdout, results)
		}
		if code != 0 {
			return code
		}
	}
	return exitCode
}

func printFileReport(w io.Writer, path string, r fileproc.Report) {
	fmt.Fprintf(w, "%s\n", path)
	fmt.Fprintf(w, "  Format:      %s\n", strings.ToUpper(r.Format))
	fmt.Fprintf(w, "  Size:        %s (%d bytes)\n", humanBytes(r.SizeBytes), r.SizeBytes)
	if r.Entries > 0 {
		fmt.Fprintf(w, "  Entries:     %d (%s uncompressed)\n", r.Entries, humanBytes(int(r.UncompressedBytes)))
	}
	if r.MediaImages > 0 {
		fmt.Fprintf(w, "  Media imgs:  %d compressible image(s)\n", r.MediaImages)
	}
	if len(r.Leaks) == 0 {
		fmt.Fprintln(w, "  Privacy:     clean (no metadata leaks detected)")
	} else {
		fmt.Fprintf(w, "  Privacy:     %d leak(s) found!\n", len(r.Leaks))
		for _, l := range r.Leaks {
			fmt.Fprintf(w, "    - %s\n", l)
		}
	}
	fmt.Fprintln(w)
}

func printImgReport(w io.Writer, path string, r imgproc.MetadataReport) {
	fmt.Fprintf(w, "%s\n", path)
	fmt.Fprintf(w, "  Format:      %s\n", strings.ToUpper(r.Format))
	fmt.Fprintf(w, "  Size:        %s (%d bytes)\n", humanBytes(r.SizeBytes), r.SizeBytes)
	fmt.Fprintf(w, "  Dimensions:  %d x %d px\n", r.Width, r.Height)
	if r.DPI > 0 {
		fmt.Fprintf(w, "  DPI:         %d\n", r.DPI)
	}
	if r.Orientation > 1 {
		fmt.Fprintf(w, "  Orientation: EXIF %d (auto-rotated by docfit)\n", r.Orientation)
	}
	if len(r.Leaks) == 0 {
		fmt.Fprintln(w, "  Privacy:     clean (no metadata leaks detected)")
	} else {
		fmt.Fprintf(w, "  Privacy:     %d leak(s) found!\n", len(r.Leaks))
		for _, l := range r.Leaks {
			fmt.Fprintf(w, "    - %s\n", l)
		}
	}
	fmt.Fprintln(w)
}

func printPDFReport(w io.Writer, path string, r pdfproc.PDFReport) {
	fmt.Fprintf(w, "%s\n", path)
	fmt.Fprintf(w, "  Format:      PDF %s\n", r.Version)
	fmt.Fprintf(w, "  Size:        %s (%d bytes)\n", humanBytes(r.SizeBytes), r.SizeBytes)
	fmt.Fprintf(w, "  Pages:       %d\n", r.Pages)
	fmt.Fprintf(w, "  Images:      %d (%d JPEG compressible)\n", r.Images, r.JPEGImages)
	if r.Encrypted {
		fmt.Fprintln(w, "  Encrypted:   yes")
	}
	if r.UsesObjectStreams {
		fmt.Fprintln(w, "  ObjectStm:   yes (PDF 1.5+ compressed xref/objects)")
	}
	if len(r.Leaks) == 0 {
		fmt.Fprintln(w, "  Privacy:     clean (no metadata leaks detected)")
	} else {
		fmt.Fprintf(w, "  Privacy:     %d leak(s) found!\n", len(r.Leaks))
		for _, l := range r.Leaks {
			fmt.Fprintf(w, "    - %s\n", l)
		}
	}
	fmt.Fprintln(w)
}

func cmdFit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	presetID := fs.String("preset", "", "built-in or custom preset ID")
	customFile := fs.String("presets-file", "", "load custom JSON presets file")
	outPath := fs.String("o", "", "output file (single input) or directory (multiple inputs)")
	outAlt := fs.String("out", "", "alias for -o")
	format := fs.String("format", "", "output format: jpg, png, or pdf")
	width := fs.Int("width", -1, "target width in pixels")
	height := fs.Int("height", -1, "target height in pixels")
	maxWidth := fs.Int("max-width", -1, "max width in pixels (contain)")
	maxHeight := fs.Int("max-height", -1, "max height in pixels (contain)")
	minKB := fs.Float64("min-kb", -1, "minimum file size in KB (decimals allowed, e.g. 12.5)")
	maxKB := fs.Float64("max-kb", -1, "maximum file size in KB (decimals allowed, e.g. 0.5 or 49.5)")
	targetKB := fs.Float64("target-kb", 0, "exact target file size in KB (decimals allowed, e.g. 42.5)")
	targetBytesFlag := fs.Int("target-bytes", 0, "exact target file size in bytes")
	dpi := fs.Int("dpi", -1, "DPI metadata header (e.g. 200 or 300)")
	fitMode := fs.String("mode", "", "fit mode: cover, pad, contain, stretch")
	pageSize := fs.String("page", "", "PDF page size: a4, letter, fit")
	grayscale := fs.Bool("grayscale", false, "convert to grayscale")
	enhanceSig := fs.Bool("enhance-signature", false, "whiten paper shadows for crisp signature")
	allowDownscale := fs.Bool("allow-downscale", false, "shrink dimensions if lowest quality exceeds max-kb")
	keepMeta := fs.Bool("keep-meta", false, "keep EXIF/PDF metadata (not recommended)")
	asJSON := fs.Bool("json", false, "output JSON summary")

	boolFlags := map[string]bool{
		"--grayscale": true, "-grayscale": true,
		"--enhance-signature": true, "-enhance-signature": true,
		"--allow-downscale": true, "-allow-downscale": true,
		"--keep-meta": true, "-keep-meta": true,
		"--json": true, "-json": true,
	}
	args = moveFlagsFirst(args, boolFlags)
	if err := fs.Parse(args); err != nil {
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(stderr, "usage: docfit fit <file...> [--preset <id>] [-o out]")
		return 1
	}
	if *outPath == "" && *outAlt != "" {
		*outPath = *outAlt
	}

	// Start from preset if provided.
	var p presets.Preset
	p.StripMetadata = true
	if *presetID != "" {
		var ok bool
		if *customFile != "" {
			all, err := presets.LoadCustom(*customFile)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			for _, cand := range all {
				if strings.EqualFold(cand.ID, *presetID) {
					p, ok = cand, true
					break
				}
			}
		} else {
			p, ok = presets.Get(*presetID)
		}
		if !ok {
			fmt.Fprintf(stderr, "unknown preset %q — run 'docfit presets' to list available options\n", *presetID)
			return 1
		}
	}

	// Explicit flags override preset defaults.
	if *format != "" {
		p.Format = strings.ToLower(*format)
	}
	if *width >= 0 {
		p.Width = *width
	}
	if *height >= 0 {
		p.Height = *height
	}
	if *maxWidth >= 0 {
		p.MaxWidth = *maxWidth
	}
	if *maxHeight >= 0 {
		p.MaxHeight = *maxHeight
	}
	minBytes := p.MinKB * 1024
	maxBytes := p.MaxKB * 1024
	if *minKB >= 0 {
		minBytes = int(*minKB*1024 + 0.5)
	}
	if *maxKB >= 0 {
		maxBytes = int(*maxKB*1024 + 0.5)
	}
	exactBytes := *targetBytesFlag
	if exactBytes <= 0 && *targetKB > 0 {
		exactBytes = int(*targetKB*1024 + 0.5)
	}
	if exactBytes > 0 {
		minBytes = exactBytes
		maxBytes = exactBytes
	}
	// Preserve integer KB fields for existing fileproc fallback.
	if *minKB >= 0 {
		p.MinKB = int(*minKB + 0.5)
	}
	if *maxKB >= 0 {
		p.MaxKB = int(*maxKB + 0.5)
	}
	if exactBytes > 0 {
		p.MaxKB = (exactBytes + 1023) / 1024
	}
	if *dpi >= 0 {
		p.DPI = *dpi
	}
	if *fitMode != "" {
		p.FitMode = *fitMode
	}
	if *pageSize != "" {
		p.PageSize = *pageSize
	}
	if *grayscale {
		p.Grayscale = true
	}
	if *enhanceSig {
		p.EnhanceSignature = true
	}
	if *keepMeta {
		p.StripMetadata = false
	}
	if p.Format == "" {
		p.Format = "auto"
	}

	type itemSummary struct {
		Input      string `json:"input"`
		Output     string `json:"output"`
		Format     string `json:"format"`
		BeforeSize int    `json:"before_size"`
		AfterSize  int    `json:"after_size"`
		Width      int    `json:"width,omitempty"`
		Height     int    `json:"height,omitempty"`
		Pages      int    `json:"pages,omitempty"`
		DPI        int    `json:"dpi,omitempty"`
		Quality    int    `json:"quality,omitempty"`
		LeaksWiped int    `json:"leaks_wiped"`
		Padded     bool   `json:"padded,omitempty"`
		Downscaled bool   `json:"downscaled,omitempty"`
		ExactMatch bool   `json:"exact_match,omitempty"`
		InRange    bool   `json:"in_range"`
		Warning    string `json:"warning,omitempty"`
	}

	var summaries []itemSummary
	exitCode := 0

	for _, inPath := range files {
		inBytes, err := readFileSafe(inPath)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", inPath, err)
			exitCode = 1
			continue
		}
		isPDF := bytes.HasPrefix(inBytes, []byte("%PDF-"))
		isImg := imgproc.InspectMetadata(inBytes).Format != "unknown"
		outFmt := p.Format
		if outFmt == "gzip" {
			outFmt = "gz"
		}
		if outFmt == "auto" {
			if isPDF {
				outFmt = "pdf"
			} else if isImg {
				if strings.EqualFold(filepath.Ext(inPath), ".png") && maxBytes == 0 && minBytes == 0 {
					outFmt = "png"
				} else {
					outFmt = "jpg"
				}
			} else {
				outFmt = string(fileproc.DetectKind(inPath, inBytes))
				if outFmt == "file" {
					outFmt = "zip"
				}
			}
		}
		if outFmt == "jpeg" {
			outFmt = "jpg"
		}

		var outBytes []byte
		s := itemSummary{
			Input:      inPath,
			Format:     outFmt,
			BeforeSize: len(inBytes),
			DPI:        p.DPI,
		}

		if outFmt == "zip" || outFmt == "gz" || (!isPDF && !isImg) {
			res, err := fileproc.Compress(inPath, inBytes, fileproc.Options{
				Format:        p.Format,
				MinKB:         p.MinKB,
				MaxKB:         p.MaxKB,
				DPI:           p.DPI,
				Grayscale:     p.Grayscale,
				StripMetadata: p.StripMetadata,
			})
			if err != nil {
				fmt.Fprintf(stderr, "error processing %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			outBytes = res.Data
			s.Format = res.Ext
			s.AfterSize = res.SizeBytes
			s.Pages = res.Entries
			s.Quality = res.Quality
			s.LeaksWiped = res.LeaksWiped
			s.Downscaled = res.Downscaled
			s.InRange = res.InRange
			s.Warning = res.Warning
		} else if isPDF {
			res, err := pdfproc.FitPDF(inBytes, pdfproc.FitPDFOptions{
				MinBytes:      minBytes,
				MaxBytes:      maxBytes,
				TargetBytes:   exactBytes,
				DPI:           p.DPI,
				Grayscale:     p.Grayscale,
				StripMetadata: p.StripMetadata,
			})
			if err != nil {
				fmt.Fprintf(stderr, "error processing %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			outBytes = res.Data
			s.Format = "pdf"
			s.AfterSize = res.SizeBytes
			s.Pages = res.AfterMeta.Pages
			s.Quality = res.Quality
			s.LeaksWiped = res.LeaksWiped
			s.Padded = res.Padded
			s.Downscaled = res.Downscaled
			s.ExactMatch = res.ExactMatch
			s.InRange = res.InRange
			s.Warning = res.Warning
		} else if outFmt == "pdf" {
			img, meta, err := imgproc.Decode(inBytes)
			if err != nil {
				fmt.Fprintf(stderr, "error decoding %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			res, err := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
				PageSize:         p.PageSize,
				DPI:              p.DPI,
				MinBytes:         minBytes,
				MaxBytes:         maxBytes,
				TargetBytes:      exactBytes,
				Grayscale:        p.Grayscale,
				EnhanceSignature: p.EnhanceSignature,
				StripMetadata:    p.StripMetadata,
			})
			if err != nil {
				fmt.Fprintf(stderr, "error building PDF for %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			outBytes = res.Data
			s.AfterSize = res.SizeBytes
			s.Pages = res.Pages
			s.DPI = res.DPI
			s.Quality = res.Quality
			s.LeaksWiped = len(meta.Leaks)
			s.Padded = res.Padded
			s.Downscaled = res.Downscaled
			s.ExactMatch = res.ExactMatch
			s.InRange = res.InRange
			s.Warning = res.Warning
		} else {
			res, err := imgproc.FitBytes(inBytes, imgproc.FitOptions{
				Format:           outFmt,
				Width:            p.Width,
				Height:           p.Height,
				MaxWidth:         p.MaxWidth,
				MaxHeight:        p.MaxHeight,
				MinBytes:         minBytes,
				MaxBytes:         maxBytes,
				TargetBytes:      exactBytes,
				DPI:              p.DPI,
				FitMode:          p.FitMode,
				Grayscale:        p.Grayscale,
				EnhanceSignature: p.EnhanceSignature,
				StripMetadata:    p.StripMetadata,
				AllowDownscale:   *allowDownscale,
			})
			if err != nil {
				fmt.Fprintf(stderr, "error processing %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			outBytes = res.Data
			s.Format = res.Format
			s.AfterSize = res.SizeBytes
			s.Width = res.Width
			s.Height = res.Height
			s.DPI = res.DPI
			s.Quality = res.Quality
			s.LeaksWiped = res.LeaksWiped
			s.Padded = res.Padded
			s.Downscaled = res.Downscaled
			s.ExactMatch = res.ExactMatch
			s.InRange = res.InRange
			s.Warning = res.Warning
		}

		dst := resolveOutputPath(inPath, *outPath, len(files) > 1, s.Format, p.ID)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			fmt.Fprintf(stderr, "error creating output directory for %s: %v\n", dst, err)
			exitCode = 1
			continue
		}
		if err := os.WriteFile(dst, outBytes, 0o600); err != nil {
			fmt.Fprintf(stderr, "error writing %s: %v\n", dst, err)
			exitCode = 1
			continue
		}
		s.Output = dst
		if !s.InRange && exitCode == 0 {
			exitCode = 2
		}
		summaries = append(summaries, s)

		if !*asJSON {
			status := "OK"
			if !s.InRange {
				status = "WARN"
			}
			detail := ""
			switch s.Format {
			case "pdf":
				detail = fmt.Sprintf("%d pg", s.Pages)
			case "docx", "pptx", "xlsx", "zip", "gz":
				detail = fmt.Sprintf("%d entry/entries", s.Pages)
			default:
				detail = fmt.Sprintf("%dx%d @ %d DPI", s.Width, s.Height, s.DPI)
			}
			if s.Quality > 0 {
				detail += fmt.Sprintf(", q=%d", s.Quality)
			}
			if s.ExactMatch {
				detail += ", exact"
			} else if s.Padded {
				detail += ", padded"
			}
			if s.Downscaled {
				detail += ", downscaled"
			}
			if s.LeaksWiped > 0 {
				detail += fmt.Sprintf(", %d leak(s) wiped", s.LeaksWiped)
			}
			fmt.Fprintf(stdout, "[%s] %s -> %s  (%s -> %s | %s)\n",
				status, inPath, dst, humanBytes(s.BeforeSize), humanBytes(s.AfterSize), detail)
			if s.Warning != "" {
				fmt.Fprintf(stdout, "      warning: %s\n", s.Warning)
			}
		}
	}

	if *asJSON {
		var code int
		if len(summaries) == 1 {
			code = emitJSON(stdout, summaries[0])
		} else {
			code = emitJSON(stdout, summaries)
		}
		if code != 0 {
			return code
		}
	}
	return exitCode
}

func cmdScrub(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scrub", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "", "output file or directory")
	asJSON := fs.Bool("json", false, "output JSON")
	args = moveFlagsFirst(args, map[string]bool{"--json": true, "-json": true})
	if err := fs.Parse(args); err != nil {
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(stderr, "usage: docfit scrub <file...> [-o out]")
		return 1
	}

	var results []map[string]any
	exitCode := 0
	for _, inPath := range files {
		data, err := readFileSafe(inPath)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", inPath, err)
			exitCode = 1
			continue
		}
		var out []byte
		var ext string
		var leaksWiped int
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			res, err := pdfproc.FitPDF(data, pdfproc.FitPDFOptions{StripMetadata: true})
			if err != nil {
				fmt.Fprintf(stderr, "error scrubbing %s: %v\n", inPath, err)
				exitCode = 1
				continue
			}
			out = res.Data
			ext = "pdf"
			leaksWiped = res.LeaksWiped
		} else {
			meta := imgproc.InspectMetadata(data)
			switch meta.Format {
			case "jpg":
				out, err = imgproc.StripAndSetJPEGDPI(data, meta.DPI)
				ext = "jpg"
			case "png":
				out, err = imgproc.StripAndSetPNGDPI(data, meta.DPI)
				ext = "png"
			default:
				kind := fileproc.DetectKind(inPath, data)
				if kind == fileproc.KindDOCX || kind == fileproc.KindPPTX || kind == fileproc.KindXLSX {
					res, compErr := fileproc.Compress(inPath, data, fileproc.Options{StripMetadata: true})
					if compErr != nil {
						fmt.Fprintf(stderr, "error scrubbing %s: %v\n", inPath, compErr)
						exitCode = 1
						continue
					}
					out = res.Data
					ext = res.Ext
					leaksWiped = res.LeaksWiped
					break
				}
				fmt.Fprintf(stderr, "error scrubbing %s: unsupported format %q (use 'docfit fit' to re-encode)\n", inPath, meta.Format)
				exitCode = 1
				continue
			}
			if ext == "jpg" || ext == "png" {
				if err != nil {
					fmt.Fprintf(stderr, "error scrubbing %s: %v\n", inPath, err)
					exitCode = 1
					continue
				}
				after := imgproc.InspectMetadata(out)
				if len(meta.Leaks) > len(after.Leaks) {
					leaksWiped = len(meta.Leaks) - len(after.Leaks)
				}
			}
		}
		dst := resolveOutputPath(inPath, *outPath, len(files) > 1, ext, "scrubbed")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			fmt.Fprintf(stderr, "error creating dir: %v\n", err)
			exitCode = 1
			continue
		}
		if err := os.WriteFile(dst, out, 0o600); err != nil {
			fmt.Fprintf(stderr, "error writing %s: %v\n", dst, err)
			exitCode = 1
			continue
		}
		results = append(results, map[string]any{
			"input":       inPath,
			"output":      dst,
			"before_size": len(data),
			"after_size":  len(out),
			"leaks_wiped": leaksWiped,
		})
		if !*asJSON {
			fmt.Fprintf(stdout, "[OK] %s -> %s  (%s -> %s | %d leak(s) wiped)\n",
				inPath, dst, humanBytes(len(data)), humanBytes(len(out)), leaksWiped)
		}
	}
	if *asJSON {
		if code := emitJSON(stdout, results); code != 0 {
			return code
		}
	}
	return exitCode
}

func cmdMerge(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "merged.pdf", "output PDF path")
	pageSize := fs.String("page", "a4", "PDF page size for images: a4, letter, fit")
	minKB := fs.Int("min-kb", 0, "minimum PDF size in KB")
	maxKB := fs.Int("max-kb", 0, "maximum PDF size in KB")
	dpi := fs.Int("dpi", 200, "target DPI for image pages")
	grayscale := fs.Bool("grayscale", false, "convert pages to grayscale")
	enhanceSig := fs.Bool("enhance-signature", false, "whiten paper background on image pages")

	args = moveFlagsFirst(args, map[string]bool{
		"--grayscale": true, "-grayscale": true,
		"--enhance-signature": true, "-enhance-signature": true,
	})
	if err := fs.Parse(args); err != nil {
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(stderr, "usage: docfit merge <file...> -o merged.pdf [--max-kb 300]")
		return 1
	}

	var totalIn int
	var allImages []image.Image
	var allPDFs [][]byte
	allAreImg := true
	allArePDF := true
	rawInputs := make([][]byte, 0, len(files))

	for _, path := range files {
		b, err := readFileSafe(path)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", path, err)
			return 1
		}
		totalIn += len(b)
		rawInputs = append(rawInputs, b)
		if bytes.HasPrefix(b, []byte("%PDF-")) {
			allAreImg = false
		} else {
			allArePDF = false
		}
	}

	var out []byte
	var pages int
	var err error
	inRange := true
	var warning string

	if allAreImg {
		for i, b := range rawInputs {
			img, _, decErr := imgproc.Decode(b)
			if decErr != nil {
				fmt.Fprintf(stderr, "error decoding %s: %v\n", files[i], decErr)
				return 1
			}
			allImages = append(allImages, img)
		}
		res, buildErr := pdfproc.BuildFromImages(allImages, pdfproc.PageOptions{
			PageSize:         *pageSize,
			DPI:              *dpi,
			MinKB:            *minKB,
			MaxKB:            *maxKB,
			Grayscale:        *grayscale,
			EnhanceSignature: *enhanceSig,
			StripMetadata:    true,
		})
		if buildErr != nil {
			fmt.Fprintf(stderr, "error building PDF: %v\n", buildErr)
			return 1
		}
		out, pages, inRange, warning = res.Data, res.Pages, res.InRange, res.Warning
	} else {
		if allArePDF {
			allPDFs = rawInputs
		} else {
			for i, b := range rawInputs {
				if bytes.HasPrefix(b, []byte("%PDF-")) {
					allPDFs = append(allPDFs, b)
				} else {
					img, _, decErr := imgproc.Decode(b)
					if decErr != nil {
						fmt.Fprintf(stderr, "error decoding %s: %v\n", files[i], decErr)
						return 1
					}
					part, buildErr := pdfproc.BuildFromImages([]image.Image{img}, pdfproc.PageOptions{
						PageSize:         *pageSize,
						DPI:              *dpi,
						Grayscale:        *grayscale,
						EnhanceSignature: *enhanceSig,
						StripMetadata:    true,
					})
					if buildErr != nil {
						fmt.Fprintf(stderr, "error converting %s: %v\n", files[i], buildErr)
						return 1
					}
					allPDFs = append(allPDFs, part.Data)
				}
			}
		}
		out, pages, err = pdfproc.MergePDFs(allPDFs)
		if err != nil {
			fmt.Fprintf(stderr, "error merging PDFs: %v\n", err)
			return 1
		}
		if *maxKB > 0 || *minKB > 0 {
			res, fitErr := pdfproc.FitPDF(out, pdfproc.FitPDFOptions{
				MinKB:         *minKB,
				MaxKB:         *maxKB,
				DPI:           *dpi,
				Grayscale:     *grayscale,
				StripMetadata: true,
			})
			if fitErr != nil {
				fmt.Fprintf(stderr, "error compressing merged PDF: %v\n", fitErr)
				return 1
			}
			out, inRange, warning = res.Data, res.InRange, res.Warning
		}
	}

	if err := os.WriteFile(*outPath, out, 0o600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", *outPath, err)
		return 1
	}
	status := "OK"
	exitCode := 0
	if !inRange {
		status = "WARN"
		exitCode = 2
	}
	fmt.Fprintf(stdout, "[%s] merged %d file(s) -> %s  (%d pages, %s -> %s)\n",
		status, len(files), *outPath, pages, humanBytes(totalIn), humanBytes(len(out)))
	if warning != "" {
		fmt.Fprintf(stdout, "     warning: %s\n", warning)
	}
	return exitCode
}

func cmdZip(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("zip", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "archive.zip", "output ZIP archive path")
	maxKB := fs.Int("max-kb", 0, "optional target max size in KB")
	args = moveFlagsFirst(args, map[string]bool{})
	if err := fs.Parse(args); err != nil {
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(stderr, "usage: docfit zip <file...> -o archive.zip [--max-kb 500]")
		return 1
	}
	names := make([]string, 0, len(files))
	payloads := make([][]byte, 0, len(files))
	totalIn := 0
	for _, p := range files {
		b, err := readFileSafe(p)
		if err != nil {
			fmt.Fprintf(stderr, "error reading %s: %v\n", p, err)
			return 1
		}
		names = append(names, filepath.Base(p))
		payloads = append(payloads, b)
		totalIn += len(b)
	}
	res, err := fileproc.PackToZIP(names, payloads, fileproc.Options{MaxKB: *maxKB})
	if err != nil {
		fmt.Fprintf(stderr, "error creating ZIP: %v\n", err)
		return 1
	}
	if err := os.WriteFile(*outPath, res.Data, 0o600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", *outPath, err)
		return 1
	}
	status := "OK"
	exitCode := 0
	if !res.InRange {
		status = "WARN"
		exitCode = 2
	}
	fmt.Fprintf(stdout, "[%s] archived %d file(s) -> %s  (%s -> %s | Deflate max)\n",
		status, res.Entries, *outPath, humanBytes(totalIn), humanBytes(res.SizeBytes))
	if res.Warning != "" {
		fmt.Fprintf(stdout, "     warning: %s\n", res.Warning)
	}
	return exitCode
}

func cmdServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "127.0.0.1", "bind host (localhost recommended for privacy)")
	port := fs.Int("port", 8765, "bind port (0 for random available port)")
	customFile := fs.String("presets-file", "", "load custom JSON presets file")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	var custom []presets.Preset
	if *customFile != "" {
		var err error
		custom, err = presets.LoadCustom(*customFile)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	}
	srv, err := web.NewServer(custom)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	err = srv.ListenAndServe(*host, *port, func(url string) {
		fmt.Fprintf(stdout, "docfit local UI running at %s\n", url)
		fmt.Fprintln(stdout, "100% offline • all files processed strictly in RAM on this machine.")
		fmt.Fprintln(stdout, "Press Ctrl+C to stop.")
	})
	if err != nil {
		fmt.Fprintf(stderr, "server error: %v\n", err)
		return 1
	}
	return 0
}

func resolveOutputPath(inPath, outFlag string, multi bool, ext, suffix string) string {
	if suffix == "" {
		suffix = "fit"
	}
	base := strings.TrimSuffix(filepath.Base(inPath), filepath.Ext(inPath))
	defaultName := fmt.Sprintf("%s-%s.%s", base, suffix, ext)

	if outFlag == "" {
		return filepath.Join(filepath.Dir(inPath), defaultName)
	}
	if multi {
		return filepath.Join(outFlag, defaultName)
	}
	if info, err := os.Stat(outFlag); err == nil && info.IsDir() {
		return filepath.Join(outFlag, defaultName)
	}
	if strings.HasSuffix(outFlag, string(os.PathSeparator)) || strings.HasSuffix(outFlag, "/") {
		return filepath.Join(outFlag, defaultName)
	}
	return outFlag
}

func humanBytes(b int) string {
	switch {
	case b < 1024:
		return fmt.Sprintf("%d B", b)
	case b < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024.0)
	default:
		return fmt.Sprintf("%.2f MB", float64(b)/(1024.0*1024.0))
	}
}

func emitJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

const maxCLIFileBytes = 100 << 20 // 100 MB safety cap

func readFileSafe(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory")
	}
	if info.Size() > maxCLIFileBytes {
		return nil, fmt.Errorf("file exceeds safety limit (%d MB)", maxCLIFileBytes>>20)
	}
	return os.ReadFile(path)
}

// moveFlagsFirst allows POSIX-style mixed ordering like "docfit fit a.jpg --preset ssc-photo".
func moveFlagsFirst(args []string, boolFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !boolFlags[a] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}
