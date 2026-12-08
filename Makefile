# bookroom-sdk build and verification entry points. `make help` lists the targets.
GO ?= go

.PHONY: help test race bench lint check

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-16s %s\n", $$1, $$2}'

test: ## run all package tests
	$(GO) test ./...

race: ## run all tests with the race detector
	$(GO) test -race -count=1 ./...

bench: ## run textnorm and relevance throughput/allocation benchmarks
	$(GO) test ./internal/textnorm ./relevance -run '^$$' -bench . -benchmem -benchtime 200ms

lint: ## vet and formatting checks
	$(GO) vet ./...
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo 'run gofmt -w .'; exit 1; }

check: lint race ## everything CI runs
