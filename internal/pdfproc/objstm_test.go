package pdfproc

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

func buildSyntheticObjStmPDF(t *testing.T) []byte {
	t.Helper()
	// Pack objects 3 (/Page) and 4 (/StructElem) inside compressed ObjStm object 5,
	// with UTF-16BE Producer leak in /Info object 6.
	pageDict := []byte("<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]>>\n")
	structDict := []byte("<</Type/StructElem/S/P/Pg 3 0 R>>\n")
	hdr := fmt.Sprintf("3 0 4 %d ", len(pageDict))
	rawStm := append([]byte(hdr), pageDict...)
	rawStm = append(rawStm, structDict...)

	var comp bytes.Buffer
	zw := zlib.NewWriter(&comp)
	_, _ = zw.Write(rawStm)
	_ = zw.Close()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.5\r\n%\xb5\xb5\xb5\xb5\r\n")
	pdf.WriteString("1 0 obj\r\n<</Type/Catalog/Pages 2 0 R>>\r\nendobj\r\n")
	pdf.WriteString("2 0 obj\r\n<</Type/Pages/Count 1/Kids[3 0 R]>>\r\nendobj\r\n")
	fmt.Fprintf(&pdf, "5 0 obj\r\n<</Type/ObjStm/N 2/First %d/Filter/FlateDecode/Length %d>>\r\nstream\r\n", len(hdr), comp.Len())
	pdf.Write(comp.Bytes())
	pdf.WriteString("\r\nendstream\r\nendobj\r\n")
	// Info with UTF-16BE "Word" producer and Author
	pdf.WriteString("6 0 obj\r\n<</Author(Test Author)/Producer(\xfe\xff\x00W\x00o\x00r\x00d)>>\r\nendobj\r\n")
	pdf.WriteString("trailer\r\n<</Size 7/Root 1 0 R/Info 6 0 R>>\r\nstartxref\r\n0\r\n%%EOF\r\n")
	return pdf.Bytes()
}

func TestPDF15ObjStmInspectScrubAndMerge(t *testing.T) {
	src := buildSyntheticObjStmPDF(t)

	rep, err := InspectPDF(src)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.UsesObjectStreams || rep.Pages != 1 {
		t.Fatalf("expected ObjStm PDF with 1 page, got %+v", rep)
	}
	if rep.Tags["Producer"] != "Word" || rep.Tags["Author"] != "Test Author" {
		t.Fatalf("expected UTF-16BE Producer=Word and Author=Test Author, got %+v", rep.Tags)
	}

	res, err := FitPDF(src, FitPDFOptions{StripMetadata: true})
	if err != nil {
		t.Fatalf("FitPDF failed on PDF 1.5 ObjStm: %v", err)
	}
	if len(res.AfterMeta.Leaks) != 0 || res.AfterMeta.Pages != 1 {
		t.Fatalf("expected clean 1-page PDF after scrub, got %+v", res.AfterMeta)
	}
	if bytes.Contains(res.Data, []byte("Test Author")) {
		t.Fatal("Author metadata leaked into output PDF")
	}

	merged, pages, err := MergePDFs([][]byte{src, src})
	if err != nil {
		t.Fatalf("MergePDFs failed on PDF 1.5 ObjStm: %v", err)
	}
	if pages != 2 {
		t.Fatalf("expected 2 merged pages, got %d", pages)
	}
	mRep, err := InspectPDF(merged)
	if err != nil || mRep.Pages != 2 || len(mRep.Leaks) != 0 {
		t.Fatalf("unexpected merged ObjStm report: err=%v rep=%+v", err, mRep)
	}
	if !strings.HasPrefix(string(res.Data), "%PDF-1.5") {
		t.Fatalf("expected repacked PDF 1.5 output header")
	}
}
