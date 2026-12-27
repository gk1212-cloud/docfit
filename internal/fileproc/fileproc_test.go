package fileproc

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"
)

func makeSyntheticDOCX(t *testing.T, withTraversal bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	coreXML := `<?xml version="1.0"?><cp:coreProperties><dc:creator>Priya Verma</dc:creator><dc:title>Thesis Draft</dc:title></cp:coreProperties>`
	w, _ := zw.Create("docProps/core.xml")
	_, _ = w.Write([]byte(coreXML))

	if withTraversal {
		w2, _ := zw.Create("../../etc/evil.txt")
		_, _ = w2.Write([]byte("nope"))
		_ = zw.Close()
		return buf.Bytes()
	}

	docXML := `<w:document><w:body><w:p><w:r><w:t>Hello docfit universal compressor</w:t></w:r></w:p></w:body></w:document>`
	w, _ = zw.Create("word/document.xml")
	_, _ = w.Write([]byte(docXML))

	// Embed a large noisy JPEG inside word/media/image1.jpg.
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	rng := rand.New(rand.NewSource(99))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x + rng.Intn(120)) % 256),
				G: uint8((y + rng.Intn(120)) % 256),
				B: uint8(((x + y) + rng.Intn(120)) % 256),
				A: 255,
			})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 98}); err != nil {
		t.Fatal(err)
	}
	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "word/media/image1.jpg", Method: zip.Store})
	_, _ = mw.Write(jpg.Bytes())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCompressDOCXMediaAndScrubMetadata(t *testing.T) {
	docx := makeSyntheticDOCX(t, false)
	repBefore, err := Inspect("report.docx", docx)
	if err != nil {
		t.Fatal(err)
	}
	if repBefore.Format != "docx" || repBefore.MediaImages != 1 || len(repBefore.Leaks) < 2 {
		t.Fatalf("unexpected docx inspect report: %+v", repBefore)
	}

	res, err := Compress("report.docx", docx, Options{
		MaxKB:         80,
		DPI:           150,
		StripMetadata: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ext != "docx" || !res.InRange || res.SizeBytes > 80*1024 {
		t.Fatalf("expected compressed docx <= 80KB, got ext=%s size=%d inRange=%v warn=%s",
			res.Ext, res.SizeBytes, res.InRange, res.Warning)
	}
	if res.LeaksWiped < 2 || len(res.AfterLeaks) != 0 {
		t.Fatalf("expected docProps metadata wiped, got wiped=%d after=%+v", res.LeaksWiped, res.AfterLeaks)
	}
}

func TestCompressArbitraryFilesZIPAndGZIP(t *testing.T) {
	// Repetitive CSV compresses dramatically.
	raw := bytes.Repeat([]byte("id,name,city,status\n1,Aarav,Mumbai,verified\n2,Diya,Bengaluru,pending\n"), 500)

	zipRes, err := Compress("records.csv", raw, Options{Format: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if zipRes.Ext != "zip" || zipRes.SizeBytes >= len(raw)/5 {
		t.Fatalf("expected strong ZIP compression, got ext=%s size=%d from %d", zipRes.Ext, zipRes.SizeBytes, len(raw))
	}

	gzRes, err := Compress("records.csv", raw, Options{Format: "gz"})
	if err != nil {
		t.Fatal(err)
	}
	if gzRes.Ext != "gz" || gzRes.SizeBytes >= len(raw)/5 {
		t.Fatalf("expected strong GZIP compression, got ext=%s size=%d from %d", gzRes.Ext, gzRes.SizeBytes, len(raw))
	}

	// PackToZIP handles duplicate names safely.
	bundle, err := PackToZIP([]string{"a.txt", "a.txt"}, [][]byte{[]byte("hello"), []byte("world")}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Entries != 2 {
		t.Fatalf("expected 2 entries in bundle, got %d", bundle.Entries)
	}
}

func TestRejectZipSlipTraversal(t *testing.T) {
	evil := makeSyntheticDOCX(t, true)
	if _, err := Compress("evil.zip", evil, Options{}); err == nil {
		t.Fatal("expected zip-slip traversal entry to be rejected")
	}
}
