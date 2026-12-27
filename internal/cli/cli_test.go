package cli

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "sample.png")
	outPath := filepath.Join(dir, "ready.jpg")
	pdfPath := filepath.Join(dir, "merged.pdf")

	img := image.NewNRGBA(image.Rect(0, 0, 500, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 500; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8((x * 3) % 255), G: uint8((y * 2) % 255), B: 120, A: 255})
		}
	}
	f, err := os.Create(inPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, img)
	_ = f.Close()

	// presets
	var out, errBuf bytes.Buffer
	if code := Run([]string{"presets", "ssc"}, &out, &errBuf); code != 0 {
		t.Fatalf("presets failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "ssc-photo") {
		t.Fatalf("expected ssc-photo in output, got: %s", out.String())
	}

	// fit with trailing flags
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"fit", inPath, "--preset", "ibps-photo", "-o", outPath, "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("fit failed (%d): %s", code, errBuf.String())
	}
	var summary map[string]any
	if err := json.Unmarshal(out.Bytes(), &summary); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, out.String())
	}
	if summary["in_range"] != true {
		t.Fatalf("expected in_range=true, got %+v", summary)
	}

	// inspect
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"inspect", outPath}, &out, &errBuf); code != 0 {
		t.Fatalf("inspect failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "200 x 230") || !strings.Contains(out.String(), "clean") {
		t.Fatalf("unexpected inspect output: %s", out.String())
	}

	// merge
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"merge", inPath, outPath, "--max-kb", "100", "-o", pdfPath}, &out, &errBuf); code != 0 {
		t.Fatalf("merge failed (%d): %s", code, errBuf.String())
	}
	info, err := os.Stat(pdfPath)
	if err != nil || info.Size() > 100*1024 {
		t.Fatalf("merged PDF check failed: err=%v info=%v", err, info)
	}
}
