.PHONY: help build ui run test lint docker

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

help: ## Show this help
	@grep -E '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-8s %s\n", $$1, $$2}'

build: ui ## Build the web page and bin/flowforge
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/flowforge ./cmd/flowforge

ui: ## Build only the web page
	cd frontend && npm ci && npm run build

run: ## Start the server on http://localhost:8080
	go run ./cmd/flowforge serve

test: ## Run all tests
	go test -race ./...
	cd frontend && npm test

lint: ## Check Go formatting, go vet and TypeScript types
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	go vet ./...
	cd frontend && npm run type-check

docker: ## Build the Docker image
	docker build --build-arg VERSION=$(VERSION) -t flowforge .
