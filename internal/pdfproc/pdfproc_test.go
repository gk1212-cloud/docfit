package pdfproc

import (
	"bytes"
	"image"
	"image/color"
	"math/rand"
	"testing"
)

func makeScan(w, h int, seed int64) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(seed))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x + rng.Intn(90)) % 256),
				G: uint8((y + rng.Intn(90)) % 256),
				B: uint8((x + y + rng.Intn(90)) % 256),
				A: 255,
			})
		}
	}
	return img
}

func TestBuildFromImagesExactRange(t *testing.T) {
	imgs := []image.Image{makeScan(900, 1200, 1), makeScan(1200, 800, 2)}
	res, err := BuildFromImages(imgs, PageOptions{
		PageSize:      "a4",
		DPI:           150,
		MinKB:         30,
		MaxKB:         120,
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.InRange || res.SizeBytes > 120*1024 || res.SizeBytes < 30*1024 {
		t.Fatalf("PDF out of range [30KB,120KB]: %d B (warn=%s)", res.SizeBytes, res.Warning)
	}
	rep, err := InspectPDF(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pages != 2 || rep.JPEGImages != 2 || len(rep.Leaks) != 0 {
		t.Fatalf("unexpected PDF report: %+v", rep)
	}
}

func TestScrubInfoAndMergePDFs(t *testing.T) {
	// Create a PDF containing an /Info dictionary leak.
	base1, err := BuildFromImages([]image.Image{makeScan(500, 700, 3)}, PageOptions{PageSize: "a4", DPI: 150})
	if err != nil {
		t.Fatal(err)
	}
	base2, err := BuildFromImages([]image.Image{makeScan(500, 700, 4)}, PageOptions{PageSize: "a4", DPI: 150})
	if err != nil {
		t.Fatal(err)
	}

	// Inject a synthetic /Info leak before %%EOF.
	leaked := injectInfoLeak(base1.Data, "Aarav Sharma", "Adobe Acrobat")
	repBefore, err := InspectPDF(leaked)
	if err != nil {
		t.Fatal(err)
	}
	if len(repBefore.Leaks) < 2 {
		t.Fatalf("expected /Info leaks detected, got %+v", repBefore)
	}

	scrubbed, err := FitPDF(leaked, FitPDFOptions{
		MaxKB:         60,
		DPI:           150,
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scrubbed.AfterMeta.Leaks) != 0 {
		t.Fatalf("expected leaks wiped, got %+v", scrubbed.AfterMeta.Leaks)
	}
	if scrubbed.SizeBytes > 60*1024 {
		t.Fatalf("expected compressed PDF <= 60 KB, got %d B", scrubbed.SizeBytes)
	}

	merged, pages, err := MergePDFs([][]byte{leaked, base2.Data})
	if err != nil {
		t.Fatal(err)
	}
	if pages != 2 {
		t.Fatalf("expected 2 merged pages, got %d", pages)
	}
	repMerged, err := InspectPDF(merged)
	if err != nil {
		t.Fatal(err)
	}
	if repMerged.Pages != 2 || len(repMerged.Leaks) != 0 {
		t.Fatalf("expected clean 2-page merged PDF, got %+v", repMerged)
	}
}

func injectInfoLeak(pdf []byte, author, producer string) []byte {
	idx := bytes.LastIndex(pdf, []byte("/Root 1 0 R"))
	if idx < 0 {
		return pdf
	}
	infoObj := []byte("\n99 0 obj\n<< /Author (" + author + ") /Producer (" + producer + ") >>\nendobj\n")
	out := append([]byte{}, pdf...)
	out = bytes.Replace(out, []byte("/Root 1 0 R"), []byte("/Root 1 0 R /Info 99 0 R"), 1)
	xrefIdx := bytes.Index(out, []byte("xref\n"))
	final := make([]byte, 0, len(out)+len(infoObj))
	final = append(final, out[:xrefIdx]...)
	final = append(final, infoObj...)
	final = append(final, out[xrefIdx:]...)
	return final
}
