# Contributing to docfit

Thanks for helping make privacy-first document formatting better!

## High-Impact Contributions
- **New or updated presets:** Add official portal presets in `internal/presets/presets.go` (include a short link/note to the official notification source in your PR description).
- **Zero-dependency rule:** `docfit` intentionally uses **only the Go standard library** so users can audit every line before processing sensitive IDs, passports, and tax documents. PRs should not add external `go.mod` dependencies.
- **Bug reports:** Include the command used, input format/dimensions (never attach real personal IDs!), and output from `docfit inspect <file> --json`.

## Local Development
```bash
go vet ./...
go test -v -race ./...
make build
./bin/docfit serve
```

## Pull Request Checklist
- Keep changes focused and covered by unit tests.
- Run `gofmt -w .` and `go vet ./...`.
- Verify all tests pass across `go test -race ./...`.
