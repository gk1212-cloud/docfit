package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerPresetsAndFitAPI(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// GET /api/presets
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/presets", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/presets status %d: %s", rec.Code, rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp == "" {
		t.Fatal("expected CSP header to be set")
	}

	// GET / (embedded index.html)
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("100% Offline")) {
		t.Fatalf("embedded UI check failed: status=%d", rec.Code)
	}

	// POST /api/fit with synthetic PNG
	img := image.NewNRGBA(image.Rect(0, 0, 400, 500))
	for y := 0; y < 500; y++ {
		for x := 0; x < 400; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 255), G: uint8(y % 255), B: 140, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "photo.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.WriteField("format", "jpg")
	_ = mw.WriteField("width", "200")
	_ = mw.WriteField("height", "230")
	_ = mw.WriteField("min_kb", "20")
	_ = mw.WriteField("max_kb", "50")
	_ = mw.WriteField("dpi", "200")
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/fit", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/fit status %d: %s", rec.Code, rec.Body.String())
	}
	var resp fitAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.InRange || resp.Width != 200 || resp.Height != 230 || resp.DPI != 200 {
		t.Fatalf("unexpected /api/fit response: %+v", resp)
	}
}
