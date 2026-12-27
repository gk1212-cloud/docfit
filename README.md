# docfit

> **Stop uploading your Aadhaar, PAN, passport, and mark sheets to sketchy "free PDF compressor" websites.**

`docfit` is a **zero-dependency, 100% offline** single-binary CLI and embedded local web UI that formats photos, signatures, and PDFs to **exact KB ranges, pixel dimensions, and DPI**—while automatically stripping EXIF, GPS, XMP, and PDF metadata leaks.

Built purely with the **Go standard library** (~6.6 MB static binary, zero third-party packages, zero network calls). You can read every single line before trusting it with sensitive identity documents.

![docfit offline local web UI](docs/web-ui.png)

---

## Why `docfit`?

| Pain Point | Random Online Websites | `docfit` |
| --- | --- | --- |
| Privacy (Aadhaar, PAN, Passport, Visa) | Uploaded to unknown cloud servers | **100% local & offline** (in-memory on `127.0.0.1`) |
| Strict **minimum AND maximum** KB limits (e.g. `20–50 KB`) | Usually only compresses *under* max KB | Exact **`[minKB, maxKB]` binary-search solver** |
| Real **DPI headers** (`200 DPI`, `300 DPI`, `600 DPI`) | Often ignored or lost | Writes exact **JFIF `APP0` / PNG `pHYs`** DPI headers |
| Phone photos of signatures on gray paper | Leaves dark shadows & creases | Built-in **`--enhance-signature`** paper whitener |
| Hidden GPS / camera / PDF author metadata | Often kept untouched | **Inspect & strip** automatically by default |
| Portal rules (UPSC, SSC, IBPS, PAN, Visas) | Manual guesswork | **26 built-in presets** + custom JSON support |

---

## Real Terminal Demo

```text
$ docfit inspect passport_raw.png
passport_raw.png
  Format:      PNG
  Size:        769.7 KB (788194 bytes)
  Dimensions:  800 x 1000 px
  Privacy:     3 leak(s) found!
    - Software tag: PhoneCam Pro
    - Author tag: Aarav Sharma
    - Embedded text/comment

$ docfit fit passport_raw.png --preset ssc-photo -o ssc_photo.jpg
[OK] passport_raw.png -> ssc_photo.jpg  (769.7 KB -> 47.9 KB | 276x354 @ 200 DPI, q=90, 3 leak(s) wiped)

$ docfit fit passport_raw.png --preset pan-photo -o pan_photo.jpg
[OK] passport_raw.png -> pan_photo.jpg  (769.7 KB -> 46.4 KB | 213x213 @ 300 DPI, q=98, 3 leak(s) wiped)

$ docfit merge passport_raw.png id_scan.png --max-kb 180 -o application.pdf
[OK] merged 2 file(s) -> application.pdf  (2 pages, 1.66 MB -> 180.0 KB)

$ docfit inspect ssc_photo.jpg
ssc_photo.jpg
  Format:      JPG
  Size:        47.9 KB (49019 bytes)
  Dimensions:  276 x 354 px
  DPI:         200
  Privacy:     clean (no metadata leaks detected)
```

---

## Easy Setup on Every Device

### Android & iOS (Zero App Store, Works Offline!)
`docfit` ships as a **WebAssembly Progressive Web App (PWA)** powered by the exact same Go engine running 100% inside your phone's browser sandbox:
1. Open the hosted GitHub Pages app (`https://gk1212-cloud.github.io/docfit/` once published).
2. **Android (Chrome/Firefox):** Tap `⋮` → **Install app** / **Add to Home screen**.
3. **iOS (Safari):** Tap **Share** → **Add to Home Screen**.
4. Works in **airplane mode** after first load—your photos never leave your phone.

### Linux & macOS (one-line verified install)
```bash
curl -fsSL https://raw.githubusercontent.com/gk1212-cloud/docfit/main/scripts/install.sh | sh
```
> Automatically downloads the right `amd64`/`arm64` static binary and **verifies its SHA-256 checksum** before installing.

### Windows (PowerShell one-line verified install)
```powershell
irm https://raw.githubusercontent.com/gk1212-cloud/docfit/main/scripts/install.ps1 | iex
```
> Automatically verifies `SHA256SUMS.txt` and installs to `%LOCALAPPDATA%\Programs\docfit`.

### Build from source (requires Go 1.24+, zero downloads)

```bash
git clone https://github.com/gk1212-cloud/docfit.git
cd docfit
make build   # static CLI + local web UI in bin/docfit
make web     # offline Android/iOS/browser WASM PWA in site/
```

### Launch the Offline Web UI (Desktop)

```bash
docfit serve
# Opens on http://127.0.0.1:8765 — zero external CDNs, DNS-rebinding & CSRF protected
```

### Common CLI Workflows

```bash
# Format a photo using an exam/visa preset
docfit fit photo.jpg --preset ssc-photo
docfit fit photo.jpg --preset us-visa -o ds160.jpg

# Whiten a phone photo of your signature and fit 10–20 KB
docfit fit sig.jpg --preset ibps-signature --enhance-signature

# Compress Word, PowerPoint & Excel files (.docx / .pptx / .xlsx) to target KB
# Keeps layout & text 100% intact, strips docProps author leaks, re-encodes embedded media
docfit fit deck.pptx --max-kb 2000
docfit fit report.docx --max-kb 500

# Compress ANY other file (CSV, TXT, JSON, LOG, binary...) to ZIP or GZIP
docfit fit records.csv               # creates records-fit.zip (Deflate max)
docfit fit records.csv --format gz   # creates records-fit.gz
docfit zip notes.txt photo.jpg data.csv -o bundle.zip

# Convert scanned ID images into a single A4 PDF under 300 KB
docfit merge front.jpg back.jpg --max-kb 300 -o pan_doc.pdf

# Inspect hidden GPS/camera/PDF metadata before sharing anywhere
docfit inspect document.pdf
docfit inspect passport.jpg --json

# Losslessly strip metadata from images or classic PDFs
docfit scrub resume.pdf photo.jpg -o ./clean/

# Search built-in presets
docfit presets visa
docfit presets upsc
```

---

## Built-in Presets (26 Profiles)

> **Note:** Agencies occasionally revise portal upload rules. Always double-check exact dimensions and file size limits against your latest official notification before submitting.

### India Exams
| ID | Format | Target Size | Dimensions | DPI |
| --- | --- | --- | --- | --- |
| `upsc-photo` | JPG | 20–300 KB | 500×500 | 200 |
| `upsc-signature` | JPG | 20–300 KB | 500×500 | 200 |
| `ssc-photo` | JPG | 20–50 KB | 276×354 | 200 |
| `ssc-signature` | JPG | 10–20 KB | 315×157 | 200 |
| `ibps-photo` | JPG | 20–50 KB | 200×230 | 200 |
| `ibps-signature` | JPG | 10–20 KB | 140×60 | 200 |
| `ibps-thumb` | JPG | 20–50 KB | 240×240 | 200 |
| `neet-photo` | JPG | 10–200 KB | 350×450 | 200 |
| `neet-signature` | JPG | 4–30 KB | 240×80 | 200 |
| `gate-photo` | JPG | 5–1000 KB | 420×540 | 200 |
| `gate-signature` | JPG | 3–300 KB | 420×120 | 200 |

### India IDs & Passport
| ID | Format | Target Size | Dimensions | DPI |
| --- | --- | --- | --- | --- |
| `pan-photo` | JPG | 10–50 KB | 213×213 | 300 |
| `pan-signature` | JPG | 5–50 KB | 400×200 | 600 |
| `pan-doc` | PDF | ≤ 300 KB | A4 | 200 |
| `aadhaar-doc` | PDF | ≤ 2000 KB | A4 | 150 |
| `india-passport` | JPG | 20–300 KB | 630×810 | 300 |
| `india-evisa` | JPG | 10–1000 KB | 600×600 | 300 |

### Global Visas & Passports
| ID | Format | Target Size | Dimensions | DPI |
| --- | --- | --- | --- | --- |
| `us-visa` | JPG | ≤ 240 KB | 600×600 | 300 |
| `schengen-visa` | JPG | ≤ 500 KB | 413×531 | 300 |
| `uk-passport` | JPG | 50–10000 KB | 600×750 | 300 |
| `canada-visa` | JPG | 60–240 KB | 420×540 | 300 |

### General Documents
| ID | Format | Target Size | Dimensions | DPI |
| --- | --- | --- | --- | --- |
| `portal-pdf-100` | PDF | ≤ 100 KB | A4 | 150 |
| `portal-pdf-300` | PDF | ≤ 300 KB | A4 | 200 |
| `resume-pdf` | PDF | ≤ 200 KB | A4 | 150 |
| `email-pdf` | PDF | ≤ 500 KB | A4 | 200 |
| `web-jpg` | JPG | ≤ 150 KB | ≤ 1600×1600 | 72 |

### Custom Presets JSON

Add or override presets using `--presets-file my-presets.json`:

```json
[
  {
    "id": "college-id",
    "name": "University ID Card",
    "category": "General Documents",
    "format": "jpg",
    "width": 300,
    "height": 400,
    "min_kb": 15,
    "max_kb": 60,
    "dpi": 200,
    "fit_mode": "cover",
    "strip_metadata": true
  }
]
```

---

## How It Works

```mermaid
flowchart LR
  Input["Image / PDF Input"] --> Detect["Decode & Inspect\n(EXIF / GPS / XMP / PDF Info)"]
  Detect --> Orient["EXIF Auto-Rotate\n& Area-Average Resize"]
  Orient --> Enhance["Optional Signature\nPaper Whitener / Grayscale"]
  Enhance --> Solve["Binary-Search Quality\nExact [minKB, maxKB] Solver"]
  Solve --> Meta["Scrub Leaks & Inject\nJFIF / pHYs DPI Header"]
  Meta --> Output["Clean JPG / PNG / PDF\n(0 external uploads)"]
```

- **Image engine (`internal/imgproc`):** Pure-Go decoding (JPEG, PNG, GIF, 24/32-bit BMP), EXIF orientation rotation, anti-aliased area-average downscaling, percentile-based signature background whitening, JFIF/PNG `pHYs` DPI header writing, and spec-compliant padding (`COM` / `tEXt`) when ultra-clean signatures fall below a portal's strict minimum KB.
- **PDF engine (`internal/pdfproc`):** Pure-Go PDF 1.4 writer with auto-orientation & joint multi-page exact-KB solving, classic PDF object/metadata inspector & scrubber (`/Info` + XMP `/Metadata`), embedded `/DCTDecode` JPEG re-compression, and multi-PDF object-graph merging.
- **Local Web UI (`internal/web`):** Embedded via `go:embed`, strictly bound to `127.0.0.1` by default, strict Content-Security-Policy headers, zero external assets/CDNs, zero disk persistence.

---

## Cross-Platform Release Builds

```bash
make test     # go test -v -race ./...
make vet      # go vet ./...
make release  # Linux/macOS/Windows static binaries in dist/
```

| Target | Size |
| --- | --- |
| `linux/amd64` | ~6.6 MB |
| `linux/arm64` | ~6.2 MB |
| `darwin/amd64` | ~6.8 MB |
| `darwin/arm64` | ~6.4 MB |
| `windows/amd64` | ~6.8 MB |

---

## Limitations & Roadmap

- **Physical format minimums (information theory):** Requests below a valid file format's mandatory header size (e.g. `0.1 KB` = 102 bytes for a JPEG or PDF, whose minimum valid headers alone exceed ~630 B / ~1 KB) are mathematically impossible in any tool. When requested, `docfit` produces the **smallest valid spec-compliant file** and reports the exact format floor transparently.
- Existing **encrypted/password-protected** PDFs must be unlocked before processing.
- Supports **PDF 1.4 through PDF 2.0** (both classic `xref` tables and modern `/ObjStm` + `/XRef` object streams from Word, Google Docs, Chrome, Acrobat, etc.). Pure-text/vector PDFs without embedded photos are losslessly Flate-recompressed and metadata-scrubbed; if a target KB is below the lossless floor, `docfit` reports that honestly.
- Planned enhancements: manual interactive crop box in the local Web UI, batch ZIP download, WebP decoding, and smart black-box PII redaction rectangles.

---

## Security & Privacy

`docfit` is intentionally hardened to process sensitive identity documents safely:
- **Zero external dependencies** (`go.mod` is pure Go stdlib — zero supply-chain bloat)
- **Decompression-bomb & overflow guards** (pre-flight header dimension checks, `int64` BMP bounds, sparse PDF object-ID caps)
- **Hardened local HTTP server** (loopback `Host` validation, CSRF `Origin`/`Sec-Fetch-Site` checks, `Cache-Control: no-store`, strict CSP, filename sanitization)
- **Private file permissions** (`0600` outputs on POSIX systems) & **SHA-256 verified** `CGO_ENABLED=0 -trimpath` releases

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability reporting process.

## Bugs, Feedback & Preset Requests

The main compressor never sends any data over the network. To report a bug or request a new exam/visa preset (no GitHub account required), use the separate opt-in portal:
- **Public form:** https://docfit-feedback-128171179098.asia-east1.run.app *(never include personal IDs)*
- **GitHub Issues:** https://github.com/gk1212-cloud/docfit/issues

## License

MIT © [gk1212-cloud](https://github.com/gk1212-cloud) — Contributions welcome! See [CONTRIBUTING.md](CONTRIBUTING.md).
