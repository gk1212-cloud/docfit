VERSION ?= 0.1.0
LDFLAGS := -s -w -X github.com/gk1212-cloud/docfit/internal/cli.Version=$(VERSION)
WASM_EXEC := $(shell go env GOROOT)/lib/wasm/wasm_exec.js

.PHONY: build test vet web release checksums clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/docfit ./cmd/docfit

test:
	go test -v -race ./...

vet:
	go vet ./...

# Builds the 100% offline Android/iOS/Desktop WebAssembly PWA in ./site
web:
	rm -rf site
	mkdir -p site
	cp internal/web/static/* site/
	sed 's/<html lang="en">/<html lang="en" data-mode="wasm">/' internal/web/static/index.html > site/index.html
	cp "$(WASM_EXEC)" site/wasm_exec.js
	GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o site/docfit.wasm ./cmd/docfit-wasm
	@ls -lh site/docfit.wasm

release: web
	rm -rf dist
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/docfit-linux-amd64 ./cmd/docfit
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/docfit-linux-arm64 ./cmd/docfit
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/docfit-darwin-amd64 ./cmd/docfit
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/docfit-darwin-arm64 ./cmd/docfit
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/docfit-windows-amd64.exe ./cmd/docfit
	cp site/docfit.wasm dist/docfit.wasm
	$(MAKE) checksums

checksums:
	cd dist && sha256sum docfit-* docfit.wasm > SHA256SUMS.txt

clean:
	rm -rf bin dist site coverage.out
