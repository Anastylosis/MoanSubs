# moansubs – common dev targets.
#
# Run `make help` for the full list.

GO       ?= go
PKGS     := ./...
GOLINT   ?= golangci-lint

# Use bash for all recipes.
SHELL := /bin/bash
# Stricter shell behaviour for every recipe:
#   -u             : error on unset variables (catches typos like $$pas vs $$pass)
#   -o pipefail    : a failing command in a pipe makes the pipe fail
#   -c             : run argument as a command (required when overriding SHELLFLAGS)
.SHELLFLAGS := -u -o pipefail -c

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help.
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z_-]+:.*##/ {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build the moansubs binary into ./moansubs.
	$(GO) build -o moansubs ./cmd/moansubs

.PHONY: plugin
plugin: ## Build the Stash plugin exec binary for Linux, macOS and Windows into ./plugin/dist/.
	# Static binaries: the plugin runs inside whatever container the user's
	# Stash lives in, which may lack a libc the host toolchain assumed.
	mkdir -p plugin/dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w" -o plugin/dist/moansubs-plugin-linux-amd64 ./plugin
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags="-s -w" -o plugin/dist/moansubs-plugin-linux-arm64 ./plugin
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w" -o plugin/dist/moansubs-plugin-darwin-amd64 ./plugin
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build -trimpath -ldflags="-s -w" -o plugin/dist/moansubs-plugin-darwin-arm64 ./plugin
	# windowsgui: Stash does not hide the console of an rpc plugin.
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags="-s -w -H=windowsgui" -o plugin/dist/moansubs-plugin-windows-amd64.exe ./plugin

.PHONY: cove
cove: ## Build the Cove extension ZIP into ./dist-cove/ (needs the .NET 10 SDK).
	scripts/cove-package.sh 0.0.0

.PHONY: cove-test
cove-test: ## Run the Cove extension's tests (needs the .NET 10 SDK).
	cd cove && dotnet test --project tests

.PHONY: test
test: ## Run unit tests with race detector.
	# With DATABASE_URL set, each package gets its own database
	# (internal/testdb), so packages can run in parallel.
	$(GO) test -race -count=1 $(PKGS)

.PHONY: vet
vet: ## go vet on all packages.
	$(GO) vet $(PKGS)

.PHONY: lint
lint: vet ## Run go vet + golangci-lint.
	$(GOLINT) run --timeout=5m

.PHONY: tidy
tidy: ## go mod tidy.
	$(GO) mod tidy

.PHONY: clean
clean: ## Remove built binary and test artifacts.
	rm -f moansubs moansubs.exe coverage.out test-output.txt

.PHONY: docs
docs: ## Build the end-user docs (docs/user) with mkdocs --strict; no Python state committed.
	@if command -v docker >/dev/null 2>&1; then \
	  docker run --rm -v "$(PWD)":/docs squidfunk/mkdocs-material build --strict; \
	else \
	  echo "docker not found, falling back to a throwaway venv" >&2; \
	  python3 -m venv .mkdocs-venv; \
	  .mkdocs-venv/bin/pip install --quiet mkdocs-material; \
	  .mkdocs-venv/bin/mkdocs build --strict; \
	  rm -rf .mkdocs-venv; \
	fi

.PHONY: docker
docker: ## Build the docker image as moansubs:dev with version metadata from git.
	docker build \
	  --build-arg VERSION=$$(git describe --tags --always --dirty) \
	  --build-arg COMMIT=$$(git rev-parse --short HEAD) \
	  --build-arg DATE=$$(date -u +%Y-%m-%dT%H:%M:%SZ) \
	  -t moansubs:dev .
