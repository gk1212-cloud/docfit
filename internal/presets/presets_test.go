package presets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAllBuiltinsValidAndUnique(t *testing.T) {
	all := All()
	if len(all) < 20 {
		t.Fatalf("expected at least 20 presets, got %d", len(all))
	}
	seen := map[string]bool{}
	for _, p := range all {
		if seen[p.ID] {
			t.Fatalf("duplicate preset ID %q", p.ID)
		}
		seen[p.ID] = true
		if err := Validate(p); err != nil {
			t.Fatalf("preset %q invalid: %v", p.ID, err)
		}
		if !p.StripMetadata {
			t.Fatalf("preset %q should strip metadata by default", p.ID)
		}
	}
}

func TestGetAndSearch(t *testing.T) {
	p, ok := Get("SSC-PHOTO")
	if !ok || p.Width != 276 || p.Height != 354 || p.DPI != 200 {
		t.Fatalf("unexpected ssc-photo preset: ok=%v preset=%+v", ok, p)
	}
	results := Search("visa")
	if len(results) < 3 {
		t.Fatalf("expected >=3 visa presets, got %d", len(results))
	}
}

func TestLoadCustomOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "custom.json")
	content := `[
		{"id":"my-college","name":"My College ID","category":"General Documents","format":"jpg","width":300,"height":400,"min_kb":15,"max_kb":40,"dpi":200,"strip_metadata":true},
		{"id":"ssc-photo","name":"SSC Custom","category":"India Exams","format":"jpg","width":280,"height":360,"min_kb":20,"max_kb":50,"dpi":200,"strip_metadata":true}
	]`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	merged, err := LoadCustom(path)
	if err != nil {
		t.Fatal(err)
	}
	foundCustom, overridden := false, false
	for _, p := range merged {
		if p.ID == "my-college" {
			foundCustom = true
		}
		if p.ID == "ssc-photo" && p.Width == 280 {
			overridden = true
		}
	}
	if !foundCustom || !overridden {
		t.Fatalf("expected custom preset and override: foundCustom=%v overridden=%v", foundCustom, overridden)
	}
}
