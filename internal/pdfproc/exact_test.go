package pdfproc

import (
	"image"
	"strings"
	"testing"
)

func TestExactSingleBytePDFTargetAndFloor(t *testing.T) {
	scan := makeScan(600, 800, 7)

	for _, target := range []int{23456, 23457, 23458} {
		res, err := BuildFromImages([]image.Image{scan}, PageOptions{
			PageSize:      "a4",
			DPI:           150,
			TargetBytes:   target,
			StripMetadata: true,
		})
		if err != nil {
			t.Fatalf("target %d failed: %v", target, err)
		}
		if !res.ExactMatch || !res.InRange || res.SizeBytes != target {
			t.Fatalf("expected exact PDF %d B, got %d B (exact=%v warn=%s)", target, res.SizeBytes, res.ExactMatch, res.Warning)
		}
		rep, err := InspectPDF(res.Data)
		if err != nil || rep.Pages != 1 {
			t.Fatalf("exact PDF failed inspection: err=%v rep=%+v", err, rep)
		}
	}

	// Impossible 0.1 KB (102 B) PDF returns smallest valid PDF and clear honest warning.
	floor, err := BuildFromImages([]image.Image{scan}, PageOptions{
		PageSize:      "a4",
		DPI:           150,
		TargetBytes:   102,
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if floor.InRange || floor.MinAchievableBytes == 0 || !strings.Contains(strings.ToLower(floor.Warning), "minimum") {
		t.Fatalf("expected honest PDF header floor warning, got %+v", floor)
	}
}
