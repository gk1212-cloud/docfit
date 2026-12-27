// Package presets defines built-in document formatting profiles for Indian exams,
// IDs, global passport/visa portals, and general PDF/web optimization.
package presets

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Category groups presets for CLI listing and the local web UI.
type Category string

const (
	CategoryIndiaExams Category = "India Exams"
	CategoryIndiaIDs   Category = "India IDs & Passport"
	CategoryGlobalVisa Category = "Global Visas & Passports"
	CategoryGeneral    Category = "General Documents"
)

// Preset describes exact target constraints for a portal upload.
// Always verify against the latest official notification for critical submissions.
type Preset struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Category         Category `json:"category"`
	Description      string   `json:"description"`
	Format           string   `json:"format"` // "jpg", "png", or "pdf"
	Width            int      `json:"width,omitempty"`
	Height           int      `json:"height,omitempty"`
	MaxWidth         int      `json:"max_width,omitempty"`
	MaxHeight        int      `json:"max_height,omitempty"`
	MinKB            int      `json:"min_kb,omitempty"`
	MaxKB            int      `json:"max_kb,omitempty"`
	DPI              int      `json:"dpi,omitempty"`
	FitMode          string   `json:"fit_mode,omitempty"` // "cover", "contain", "pad", "stretch"
	Grayscale        bool     `json:"grayscale,omitempty"`
	EnhanceSignature bool     `json:"enhance_signature,omitempty"`
	PageSize         string   `json:"page_size,omitempty"` // "a4", "letter", "fit"
	StripMetadata    bool     `json:"strip_metadata"`
	Note             string   `json:"note,omitempty"`
}

var builtins = []Preset{
	// --- India Exams ---
	{
		ID:            "upsc-photo",
		Name:          "UPSC Photo",
		Category:      CategoryIndiaExams,
		Description:   "Passport-style photograph for UPSC CSE / NDA / CDS portals",
		Format:        "jpg",
		Width:         500,
		Height:        500,
		MinKB:         20,
		MaxKB:         300,
		DPI:           200,
		FitMode:       "pad",
		StripMetadata: true,
		Note:          "350×350 to 1000×1000 px allowed; 500×500 centered safely.",
	},
	{
		ID:               "upsc-signature",
		Name:             "UPSC Signature",
		Category:         CategoryIndiaExams,
		Description:      "Clean black-on-white signature scan for UPSC portals",
		Format:           "jpg",
		Width:            500,
		Height:           500,
		MinKB:            20,
		MaxKB:            300,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
		Note:             "Enhance-signature whitens notebook/paper shadows automatically.",
	},
	{
		ID:            "ssc-photo",
		Name:          "SSC Photo",
		Category:      CategoryIndiaExams,
		Description:   "3.5 × 4.5 cm photograph (20–50 KB) for SSC CGL / CHSL / MTS",
		Format:        "jpg",
		Width:         276,
		Height:        354,
		MinKB:         20,
		MaxKB:         50,
		DPI:           200,
		FitMode:       "cover",
		StripMetadata: true,
		Note:          "276×354 px at 200 DPI equals 3.5 × 4.5 cm.",
	},
	{
		ID:               "ssc-signature",
		Name:             "SSC Signature",
		Category:         CategoryIndiaExams,
		Description:      "4.0 × 2.0 cm signature (10–20 KB) for SSC portals",
		Format:           "jpg",
		Width:            315,
		Height:           157,
		MinKB:            10,
		MaxKB:            20,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	},
	{
		ID:            "ibps-photo",
		Name:          "IBPS / Bank Photo",
		Category:      CategoryIndiaExams,
		Description:   "200×230 px photograph (20–50 KB) for IBPS / SBI / RBI exams",
		Format:        "jpg",
		Width:         200,
		Height:        230,
		MinKB:         20,
		MaxKB:         50,
		DPI:           200,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:               "ibps-signature",
		Name:             "IBPS / Bank Signature",
		Category:         CategoryIndiaExams,
		Description:      "140×60 px signature (10–20 KB) for IBPS / SBI / RBI exams",
		Format:           "jpg",
		Width:            140,
		Height:           60,
		MinKB:            10,
		MaxKB:            20,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	},
	{
		ID:            "ibps-thumb",
		Name:          "IBPS Thumb Impression",
		Category:      CategoryIndiaExams,
		Description:   "240×240 px left thumb impression (20–50 KB)",
		Format:        "jpg",
		Width:         240,
		Height:        240,
		MinKB:         20,
		MaxKB:         50,
		DPI:           200,
		FitMode:       "pad",
		StripMetadata: true,
	},
	{
		ID:            "neet-photo",
		Name:          "NEET / NTA Photo",
		Category:      CategoryIndiaExams,
		Description:   "Passport photograph (10–200 KB) for NTA NEET / JEE portals",
		Format:        "jpg",
		Width:         350,
		Height:        450,
		MinKB:         10,
		MaxKB:         200,
		DPI:           200,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:               "neet-signature",
		Name:             "NEET / NTA Signature",
		Category:         CategoryIndiaExams,
		Description:      "Signature scan (4–30 KB) for NTA NEET / JEE portals",
		Format:           "jpg",
		Width:            240,
		Height:           80,
		MinKB:            4,
		MaxKB:            30,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	},
	{
		ID:            "gate-photo",
		Name:          "GATE Photo",
		Category:      CategoryIndiaExams,
		Description:   "3.5 × 4.5 cm portrait (5–1000 KB) for GATE GOAPS",
		Format:        "jpg",
		Width:         420,
		Height:        540,
		MinKB:         5,
		MaxKB:         1000,
		DPI:           200,
		FitMode:       "cover",
		StripMetadata: true,
		Note:          "Fits comfortably inside 240×320..530×690 px limits.",
	},
	{
		ID:               "gate-signature",
		Name:             "GATE Signature",
		Category:         CategoryIndiaExams,
		Description:      "Signature scan (3–300 KB) for GATE GOAPS",
		Format:           "jpg",
		Width:            420,
		Height:           120,
		MinKB:            3,
		MaxKB:            300,
		DPI:              200,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	},

	// --- India IDs & Passport ---
	{
		ID:            "pan-photo",
		Name:          "PAN Card Photo (NSDL/UTIITSL)",
		Category:      CategoryIndiaIDs,
		Description:   "213×213 px square photo at 300 DPI (under 50 KB)",
		Format:        "jpg",
		Width:         213,
		Height:        213,
		MinKB:         10,
		MaxKB:         50,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:               "pan-signature",
		Name:             "PAN Card Signature",
		Category:         CategoryIndiaIDs,
		Description:      "400×200 px signature at 600 DPI (under 50 KB)",
		Format:           "jpg",
		Width:            400,
		Height:           200,
		MinKB:            5,
		MaxKB:            50,
		DPI:              600,
		FitMode:          "pad",
		EnhanceSignature: true,
		StripMetadata:    true,
	},
	{
		ID:            "pan-doc",
		Name:          "PAN Supporting Document PDF",
		Category:      CategoryIndiaIDs,
		Description:   "A4 PDF under 300 KB (200 DPI) for PAN applications",
		Format:        "pdf",
		MaxKB:         300,
		DPI:           200,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "aadhaar-doc",
		Name:          "Aadhaar Update PDF",
		Category:      CategoryIndiaIDs,
		Description:   "A4 PDF under 2 MB with all metadata stripped",
		Format:        "pdf",
		MaxKB:         2000,
		DPI:           150,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "india-passport",
		Name:          "Indian Passport / OCI Photo",
		Category:      CategoryIndiaIDs,
		Description:   "630×810 px portrait at 300 DPI (20–300 KB)",
		Format:        "jpg",
		Width:         630,
		Height:        810,
		MinKB:         20,
		MaxKB:         300,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:            "india-evisa",
		Name:          "India e-Visa Photo",
		Category:      CategoryIndiaIDs,
		Description:   "Square 600×600 px JPEG (10–1000 KB)",
		Format:        "jpg",
		Width:         600,
		Height:        600,
		MinKB:         10,
		MaxKB:         1000,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},

	// --- Global Visas & Passports ---
	{
		ID:            "us-visa",
		Name:          "US Visa (DS-160) Photo",
		Category:      CategoryGlobalVisa,
		Description:   "Square 600×600 px JPEG at 300 DPI (≤ 240 KB)",
		Format:        "jpg",
		Width:         600,
		Height:        600,
		MaxKB:         240,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:            "schengen-visa",
		Name:          "Schengen Visa Photo (35×45 mm)",
		Category:      CategoryGlobalVisa,
		Description:   "413×531 px JPEG at 300 DPI (≤ 500 KB)",
		Format:        "jpg",
		Width:         413,
		Height:        531,
		MaxKB:         500,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:            "uk-passport",
		Name:          "UK Passport Digital Photo",
		Category:      CategoryGlobalVisa,
		Description:   "600×750 px JPEG at 300 DPI (50 KB – 10 MB)",
		Format:        "jpg",
		Width:         600,
		Height:        750,
		MinKB:         50,
		MaxKB:         10000,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},
	{
		ID:            "canada-visa",
		Name:          "Canada Visa / IRCC Photo",
		Category:      CategoryGlobalVisa,
		Description:   "420×540 px JPEG at 300 DPI (60–240 KB)",
		Format:        "jpg",
		Width:         420,
		Height:        540,
		MinKB:         60,
		MaxKB:         240,
		DPI:           300,
		FitMode:       "cover",
		StripMetadata: true,
	},

	// --- General Documents ---
	{
		ID:            "portal-pdf-100",
		Name:          "Portal PDF (≤ 100 KB)",
		Category:      CategoryGeneral,
		Description:   "Ultra-compact A4 PDF under 100 KB for strict upload portals",
		Format:        "pdf",
		MaxKB:         100,
		DPI:           150,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "portal-pdf-300",
		Name:          "Portal PDF (≤ 300 KB)",
		Category:      CategoryGeneral,
		Description:   "Balanced A4 PDF under 300 KB with crisp readability",
		Format:        "pdf",
		MaxKB:         300,
		DPI:           200,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "resume-pdf",
		Name:          "Resume / CV PDF (≤ 200 KB)",
		Category:      CategoryGeneral,
		Description:   "Compact, metadata-scrubbed PDF for ATS & email",
		Format:        "pdf",
		MaxKB:         200,
		DPI:           150,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "email-pdf",
		Name:          "Email-Friendly PDF (≤ 500 KB)",
		Category:      CategoryGeneral,
		Description:   "High-clarity PDF under 500 KB with metadata removed",
		Format:        "pdf",
		MaxKB:         500,
		DPI:           200,
		PageSize:      "a4",
		StripMetadata: true,
	},
	{
		ID:            "web-jpg",
		Name:          "Clean Web JPG (≤ 150 KB)",
		Category:      CategoryGeneral,
		Description:   "Max 1600px wide, EXIF/GPS scrubbed JPEG under 150 KB",
		Format:        "jpg",
		MaxWidth:      1600,
		MaxHeight:     1600,
		MaxKB:         150,
		DPI:           72,
		FitMode:       "contain",
		StripMetadata: true,
	},
}

// All returns a copy of all built-in presets in display order.
func All() []Preset {
	out := make([]Preset, len(builtins))
	copy(out, builtins)
	return out
}

// Get looks up a preset by ID (case-insensitive).
func Get(id string) (Preset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range builtins {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// LoadCustom reads a JSON file containing an array of custom Preset objects
// and merges them with built-ins (custom presets override matching IDs).
func LoadCustom(path string) ([]Preset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read presets file: %w", err)
	}
	var custom []Preset
	if err := json.Unmarshal(data, &custom); err != nil {
		return nil, fmt.Errorf("parse presets file: %w", err)
	}
	byID := make(map[string]Preset, len(builtins)+len(custom))
	order := make([]string, 0, len(builtins)+len(custom))
	for _, p := range builtins {
		byID[p.ID] = p
		order = append(order, p.ID)
	}
	for _, p := range custom {
		if err := Validate(p); err != nil {
			return nil, fmt.Errorf("invalid preset %q: %w", p.ID, err)
		}
		id := strings.ToLower(strings.TrimSpace(p.ID))
		p.ID = id
		if _, exists := byID[id]; !exists {
			order = append(order, id)
		}
		byID[id] = p
	}
	out := make([]Preset, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

// Validate checks a preset's constraints for internal consistency.
func Validate(p Preset) error {
	if strings.TrimSpace(p.ID) == "" {
		return fmt.Errorf("id is required")
	}
	switch strings.ToLower(p.Format) {
	case "jpg", "jpeg", "png", "pdf":
	default:
		return fmt.Errorf("unsupported format %q (use jpg, png, or pdf)", p.Format)
	}
	if p.MinKB < 0 || p.MaxKB < 0 {
		return fmt.Errorf("min_kb and max_kb must be non-negative")
	}
	if p.MinKB > 0 && p.MaxKB > 0 && p.MinKB > p.MaxKB {
		return fmt.Errorf("min_kb (%d) cannot exceed max_kb (%d)", p.MinKB, p.MaxKB)
	}
	if p.Width < 0 || p.Height < 0 || p.MaxWidth < 0 || p.MaxHeight < 0 {
		return fmt.Errorf("dimensions must be non-negative")
	}
	if p.DPI < 0 {
		return fmt.Errorf("dpi must be non-negative")
	}
	return nil
}

// Categories returns sorted unique category labels with built-in ordering.
func Categories() []Category {
	return []Category{
		CategoryIndiaExams,
		CategoryIndiaIDs,
		CategoryGlobalVisa,
		CategoryGeneral,
	}
}

// Search filters presets by query substring matching id, name, category, or description.
func Search(query string) []Preset {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return All()
	}
	var out []Preset
	for _, p := range builtins {
		hay := strings.ToLower(p.ID + " " + p.Name + " " + string(p.Category) + " " + p.Description)
		if strings.Contains(hay, q) {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}
