SHELL := /bin/sh

.PHONY: matrix check-capture web parity site capture security

matrix:
	go run ./cmd/runner matrix --require-complete
	python scripts/reference.py

check-capture:
	go run ./cmd/btell check --capture $(CAPTURE)

web:
	cd web && npm ci && npm run build

parity:
	cd web && npm run parity

site: matrix
	cd web && npm run dev

capture:
	python scripts/capture.py

.PHONY: check test lint fmt build tools

check: fmt lint test build

fmt:
	gofumpt -w ./...
	test -z "$$(gofumpt -l ./...)"

lint:
	go vet ./...
	golangci-lint run
	staticcheck ./...

security:
	gosec -quiet ./...
	govulncheck ./...

test:
	go test -race -count=1 ./...

build:
	go build ./...

tools:
	go install mvdan.cc/gofumpt@v0.9.2
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
	go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
	go install github.com/securego/gosec/v2/cmd/gosec@v2.31.0
	go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
