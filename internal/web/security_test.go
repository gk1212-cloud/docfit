package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerSecurityMiddleware(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// 1. DNS rebinding Host header blocked.
	req := httptest.NewRequest(http.MethodGet, "http://evil.example:8765/api/presets", nil)
	req.Host = "evil.example:8765"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Host header, got %d", rec.Code)
	}

	// 2. Cross-origin POST blocked via Origin.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/fit", nil)
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Origin", "https://attacker.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	// 3. Cross-site POST blocked via Sec-Fetch-Site.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/api/merge", nil)
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site Sec-Fetch-Site, got %d", rec.Code)
	}

	// 4. Localhost API sets Cache-Control: no-store and strict headers.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8765/api/presets", nil)
	req.Host = "127.0.0.1:8765"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for localhost, got %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("expected X-Frame-Options: DENY, got %q", got)
	}

	// 5. Filename sanitization strips traversal & control chars.
	if got := sanitizeFilename("../../evil\r\nname (1).jpg"); got != "evilname_1" {
		t.Fatalf("unexpected sanitized filename: %q", got)
	}
}
