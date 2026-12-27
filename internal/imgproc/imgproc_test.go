package imgproc

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"
)

func makeNoisyImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(42))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*7 + rng.Intn(80)) % 256),
				G: uint8((y*5 + rng.Intn(80)) % 256),
				B: uint8(((x+y)*3 + rng.Intn(80)) % 256),
				A: 255,
			})
		}
	}
	return img
}

func makeSignatureImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Dim off-white paper shadow background.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bg := uint8(195 + (x%40)/2)
			img.SetNRGBA(x, y, color.NRGBA{R: bg, G: bg - 3, B: bg - 6, A: 255})
		}
	}
	// Draw dark ink stroke across center.
	for x := w / 6; x < 5*w/6; x++ {
		y := h/2 + ((x * 3) % 18) - 9
		for dy := -2; dy <= 2; dy++ {
			img.SetNRGBA(x, y+dy, color.NRGBA{R: 35, G: 38, B: 45, A: 255})
		}
	}
	return img
}

// buildEXIFJPEG injects an APP1 EXIF segment containing Make, GPS pointer, and Orientation=6.
func buildEXIFJPEG(t *testing.T, src image.Image) []byte {
	t.Helper()
	var base bytes.Buffer
	if err := jpeg.Encode(&base, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	raw := base.Bytes()

	// Build minimal big-endian TIFF EXIF header with 3 tags: Make, Orientation=6, GPSInfoIFD.
	var tiff bytes.Buffer
	tiff.WriteString("MM")
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0x002A))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(8))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(3)) // 3 entries

	// Entry 1: Make (0x010F), ASCII, count=6 ("Phone\0") -> offset after IFD = 8+2+36+4 = 50
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0x010F))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(2))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(6))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(50))

	// Entry 2: Orientation (0x0112), SHORT, count=1, value=6 (rotate 90 CW)
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0x0112))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(3))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(1))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(6))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0))

	// Entry 3: GPSInfoIFDPointer (0x8825), LONG, count=1
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0x8825))
	_ = binary.Write(&tiff, binary.BigEndian, uint16(4))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(1))
	_ = binary.Write(&tiff, binary.BigEndian, uint32(58))

	_ = binary.Write(&tiff, binary.BigEndian, uint32(0)) // next IFD
	tiff.WriteString("Phone\x00\x00\x00")
	_ = binary.Write(&tiff, binary.BigEndian, uint16(0)) // dummy GPS IFD

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := make([]byte, 4+len(payload))
	seg[0] = 0xFF
	seg[1] = 0xE1
	binary.BigEndian.PutUint16(seg[2:4], uint16(len(payload)+2))
	copy(seg[4:], payload)

	var out bytes.Buffer
	out.Write(raw[:2])
	out.Write(seg)
	out.Write(raw[2:])
	return out.Bytes()
}

func TestInspectAndScrubEXIFAndDPI(t *testing.T) {
	noisy := makeNoisyImage(400, 300)
	withEXIF := buildEXIFJPEG(t, noisy)

	before := InspectMetadata(withEXIF)
	if !before.HasEXIF || !before.HasGPS {
		t.Fatalf("expected EXIF and GPS detected, got %+v", before)
	}
	if before.Tags["Make"] != "Phone" {
		t.Fatalf("expected Make=Phone, got %+v", before.Tags)
	}
	if before.Orientation != 6 {
		t.Fatalf("expected orientation 6, got %d", before.Orientation)
	}

	res, err := FitBytes(withEXIF, FitOptions{
		Format:        "jpg",
		Width:         276,
		Height:        354,
		MinKB:         20,
		MaxKB:         50,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.InRange {
		t.Fatalf("expected result in range [20KB,50KB], got %d bytes (%s)", res.SizeBytes, res.Warning)
	}
	if res.SizeBytes < 20*1024 || res.SizeBytes > 50*1024 {
		t.Fatalf("byte count out of range: %d", res.SizeBytes)
	}
	if res.AfterMeta.HasEXIF || res.AfterMeta.HasGPS || len(res.AfterMeta.Leaks) != 0 {
		t.Fatalf("expected all metadata wiped, got %+v", res.AfterMeta)
	}
	if res.AfterMeta.DPI != 300 {
		t.Fatalf("expected DPI=300 in JFIF header, got %d", res.AfterMeta.DPI)
	}
	if res.LeaksWiped < 2 {
		t.Fatalf("expected >=2 leaks wiped, got %d", res.LeaksWiped)
	}
}

func TestSignatureEnhanceAndMinKBPadding(t *testing.T) {
	sig := makeSignatureImage(300, 120)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sig, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	res, err := FitBytes(buf.Bytes(), FitOptions{
		Format:           "jpg",
		Width:            140,
		Height:           60,
		MinKB:            10,
		MaxKB:            20,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.InRange || res.SizeBytes < 10*1024 || res.SizeBytes > 20*1024 {
		t.Fatalf("signature out of [10KB,20KB]: %d B (padded=%v, warn=%s)", res.SizeBytes, res.Padded, res.Warning)
	}
	// Verify padded JPEG decodes cleanly and background corner is pure white.
	decoded, err := jpeg.Decode(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatalf("output JPEG failed to decode: %v", err)
	}
	r, g, b, _ := decoded.At(2, 2).RGBA()
	if r>>8 < 245 || g>>8 < 245 || b>>8 < 245 {
		t.Fatalf("expected whitened paper background corner, got RGB(%d,%d,%d)", r>>8, g>>8, b>>8)
	}
}

func TestPNGEncodeDPIAndStrip(t *testing.T) {
	img := makeNoisyImage(120, 80)
	encoded, err := EncodePNG(img, 300, true)
	if err != nil {
		t.Fatal(err)
	}
	padded := PadPNGToMinBytes(encoded, 4096)
	if len(padded) < 4096 {
		t.Fatalf("expected padded PNG >= 4096 B, got %d", len(padded))
	}
	meta := InspectMetadata(padded)
	if meta.DPI != 300 {
		t.Fatalf("expected PNG DPI=300, got %d", meta.DPI)
	}
	cleaned, err := StripAndSetPNGDPI(padded, 200)
	if err != nil {
		t.Fatal(err)
	}
	after := InspectMetadata(cleaned)
	if after.DPI != 200 || after.HasComment {
		t.Fatalf("expected DPI=200 and comments stripped, got %+v", after)
	}
}
