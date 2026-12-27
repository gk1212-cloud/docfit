# Security Policy & Architecture

`docfit` is built for sensitive identity documents (passports, visas, national IDs, tax forms, and exam records). Security and minimal attack surface are core design constraints—not afterthoughts.

## Core Security Guarantees

1. **Zero third-party dependencies:** `go.mod` contains **only the Go standard library**. No external supply-chain packages, no npm `node_modules`, no CDN scripts, and no analytics/telemetry SDKs.
2. **Zero outbound network calls:** Neither the CLI nor the WebAssembly build contains `http.Client`, `net.Dial`, or external fetch calls.
3. **100% offline processing:**
   - **Android / iOS / Browser PWA:** Runs inside the browser's WebAssembly sandbox. Files never leave your device memory. The Service Worker caches only the static app shell—never user documents.
   - **CLI / Local Web UI (`docfit serve`):** Binds strictly to loopback (`127.0.0.1`), processes files in RAM, and never writes uploaded documents to disk.
4. **Hardened Local HTTP Server:**
   - **DNS-rebinding protection:** Rejects requests whose `Host` header is not `127.0.0.1`, `localhost`, or `::1`.
   - **CSRF protection:** Blocks cross-origin `POST /api/*` requests via `Origin` and `Sec-Fetch-Site`.
   - **No caching of sensitive responses:** `Cache-Control: no-store` and `Pragma: no-cache` on all `/api/*` endpoints.
   - **Strict headers:** `Content-Security-Policy` (`object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Permissions-Policy`.
   - **Timeouts & size caps:** `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, `MaxHeaderBytes`, and 50 MB upload cap.
   - **Filename sanitization:** Output names strip traversal segments (`../`), quotes, slashes, and control characters.
5. **Input & Parser Hardening:**
   - **Decompression-bomb guard:** Image headers are checked with `image.DecodeConfig` *before* allocating pixel buffers (max `12,000 px` per edge, `64 MP` total).
   - **Integer-overflow guard:** Uncompressed BMP decoding validates dimensions, bit depth, and offsets using `int64` arithmetic.
   - **PDF DoS guards:** Rejects PDFs over 50 MB, ignores sparse object-ID bombs (`> 100,000`), caps parsed objects (`25,000`), and limits merge counts.
   - **Archive / OOXML zip-bomb & zip-slip guards:** Caps entries (`2,000`), caps per-entry (`50 MB`) and total (`150 MB`) decompressed bytes via `io.LimitReader`, and rejects `..` / absolute entry paths.
6. **Private File Permissions:** CLI outputs are created with `0600` (owner read/write only) on POSIX systems so documents formatted on shared computers are not world-readable.
7. **Reproducible, Verifiable Releases:** Binaries are built with `CGO_ENABLED=0 -trimpath` and published with `SHA256SUMS.txt`. Both `scripts/install.sh` and `scripts/install.ps1` verify SHA-256 checksums before installing.

## Supported Versions

| Version | Supported |
| --- | --- |
| `0.1.x` | Yes |

## Reporting a Vulnerability

Please report suspected security vulnerabilities privately via **GitHub Security Advisories** on this repository (do **not** open a public issue with exploit details). Never attach real personal identity documents in reports—use synthetic sample images/PDFs.
