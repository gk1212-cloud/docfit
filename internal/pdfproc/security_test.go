package pdfproc

import (
	"testing"
)

func TestRejectSparseObjectIDBomb(t *testing.T) {
	// Malicious PDF claiming object ID 999999999 must never allocate a giant offset slice.
	evil := []byte("%PDF-1.4\n999999999 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 999999999 0 R >>\n%%EOF\n")
	if _, err := FitPDF(evil, FitPDFOptions{StripMetadata: true}); err == nil {
		t.Fatal("expected sparse high object-ID PDF to be rejected cleanly")
	}
}
