GO := go

.PHONY: build check check-build fmt test vet hooks
build:
	CGO_ENABLED=0 $(GO) build -o bin/helm-diff-mcp ./cmd/helm-diff-mcp

check-build:
	CGO_ENABLED=0 $(GO) build -o /dev/null ./cmd/helm-diff-mcp

fmt:
	@test -z "$$(gofmt -l $$(find . -name '*.go' -not -path './.git/*'))"

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

check: fmt vet test check-build

hooks:
	git config core.hooksPath .githooks
