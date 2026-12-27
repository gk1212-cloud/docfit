package fileproc

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"image"
	"image/color"
	"image/jpeg"
	"io"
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

func TestScrubAppXMLCompany(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte("<w:document/>"))
	cw, _ := zw.Create("docProps/core.xml")
	_, _ = cw.Write([]byte(`<cp:coreProperties><dc:creator>Ravi</dc:creator></cp:coreProperties>`))
	aw, _ := zw.Create("docProps/app.xml")
	_, _ = aw.Write([]byte(`<Properties><Company>Acme Secret Ltd</Company></Properties>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	res, err := Compress("secret.docx", buf.Bytes(), Options{StripMetadata: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AfterLeaks) != 0 || res.LeaksWiped != 2 {
		t.Fatalf("expected both core.xml and app.xml leaks wiped, got wiped=%d after=%+v", res.LeaksWiped, res.AfterLeaks)
	}
	if bytes.Contains(res.Data, []byte("Acme Secret Ltd")) {
		t.Fatal("Company leak survived compression")
	}
}

func TestRecompressGZIPNative(t *testing.T) {
	payload := bytes.Repeat([]byte("2026-12-27 INFO docfit native gzip recompress test\n"), 400)
	var lvl1 bytes.Buffer
	gw, err := gzip.NewWriterLevel(&lvl1, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = gw.Write(payload)
	_ = gw.Close()

	res, err := Compress("logs.txt.gz", lvl1.Bytes(), Options{Format: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ext != "gz" {
		t.Fatalf("expected .gz output in auto mode for GZIP input, got %q", res.Ext)
	}
	if len(res.Data) < 2 || res.Data[0] != 0x1F || res.Data[1] != 0x8B {
		t.Fatalf("expected GZIP magic bytes, got %x", res.Data[:min(4, len(res.Data))])
	}
	gr, err := gzip.NewReader(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatal(err)
	}
	defer gr.Close()
	got, err := io.ReadAll(gr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("GZIP recompress round-trip mismatch")
	}
	if res.SizeBytes > lvl1.Len() {
		t.Fatalf("expected size <= level-1 input (%d), got %d", lvl1.Len(), res.SizeBytes)
	}
}
