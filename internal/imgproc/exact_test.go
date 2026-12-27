package imgproc

import (
	"bytes"
	"image/jpeg"
	"strings"
	"testing"
)

func TestExactSingleByteJPEGTargetsAndFloor(t *testing.T) {
	img := makeNoisyImage(400, 300)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	// Test exact 1-byte hit at odd byte counts (tests both COM and 1..3 byte 0xFF tail).
	for _, target := range []int{12345, 12346, 12347, 12348, 1536} {
		res, err := FitBytes(raw, FitOptions{
			Format:        "jpg",
			TargetBytes:   target,
			DPI:           200,
			StripMetadata: true,
		})
		if err != nil {
			t.Fatalf("target %d failed: %v", target, err)
		}
		if !res.ExactMatch || !res.InRange || res.SizeBytes != target {
			t.Fatalf("expected exact %d B, got %d B (exact=%v, inRange=%v, warn=%s)",
				target, res.SizeBytes, res.ExactMatch, res.InRange, res.Warning)
		}
		if _, err := jpeg.Decode(bytes.NewReader(res.Data)); err != nil {
			t.Fatalf("exact-%d JPEG failed to decode: %v", target, err)
		}
	}

	// Test 0.1 KB (102 B) impossible target: must produce valid smallest JPEG and explain floor honestly.
	res, err := FitBytes(raw, FitOptions{
		Format:        "jpg",
		TargetBytes:   102,
		DPI:           200,
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.InRange || res.MinAchievableBytes == 0 || !strings.Contains(strings.ToLower(res.Warning), "minimum") {
		t.Fatalf("expected honest physical floor warning for 0.1 KB, got %+v", res)
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Data)); err != nil {
		t.Fatalf("floor JPEG must still decode validly: %v", err)
	}
}
