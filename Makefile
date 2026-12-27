VERSION ?= 0.1.0
LDFLAGS := -s -w -X github.com/gk1212-cloud/docfit/internal/cli.Version=$(VERSION)

.PHONY: build test vet release clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/docfit ./cmd/docfit

test:
	go test -v -race ./...

vet:
	go vet ./...

release:
	mkdir -p dist
	GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/docfit-linux-amd64 ./cmd/docfit
	GOOS=linux   GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/docfit-linux-arm64 ./cmd/docfit
	GOOS=darwin  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/docfit-darwin-amd64 ./cmd/docfit
	GOOS=darwin  GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/docfit-darwin-arm64 ./cmd/docfit
	GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/docfit-windows-amd64.exe ./cmd/docfit

clean:
	rm -rf bin dist coverage.out
