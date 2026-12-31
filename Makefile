# Doko — build, test, and development targets.
#
# Prefer running these inside the Nix dev shell for a reproducible toolchain:
#
#   nix develop -c make check
#
# The Postgres integration tests are skipped unless TEST_DATABASE_URL is set
# (see the flake's postgres service or your own database).

BINARY   := doko
BIN_DIR  := bin
DOCS_DIR := docs
GO       ?= go
DOCKER   ?= docker
IMAGE    ?= doko
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
SRC      := ./...

# Doko is CGO-free; enforce it everywhere.
export CGO_ENABLED ?= 0

.PHONY: all build test test-race vet fmt check docs clean db-up db-down db-status dev docker-build docker-push help

all: build ## Build the binary (default)

build: ## Build the doko binary
	@mkdir -p $(BIN_DIR)
	$(GO) build -trimpath -o $(BIN_DIR)/$(BINARY) ./cmd/doko

docker-build: ## Build the container image (tags: latest and VERSION)
	$(DOCKER) build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) -t $(IMAGE):latest .

docker-push: docker-build ## Push the VERSION-tagged image to its registry
	$(DOCKER) push $(IMAGE):$(VERSION)

test: ## Run unit and integration tests
	$(GO) test $(SRC)

test-race: ## Run tests with the race detector
	$(GO) test -race $(SRC)

vet: ## Run go vet
	$(GO) vet $(SRC)

fmt: ## Format all Go sources
	$(GO) fmt $(SRC)

check: fmt vet test ## Full pre-commit gate

docs: ## Build the Sphinx documentation
	$(MAKE) -C $(DOCS_DIR) html

db-up: ## Start local Postgres (init + create db if needed)
	./scripts/db.sh up

db-down: ## Stop local Postgres
	./scripts/db.sh down

db-status: ## Show Postgres status
	./scripts/db.sh status

dev: ## Start Postgres, build, and run the server
	./scripts/dev.sh

clean: ## Remove build artifacts
	rm -rf $(BIN_DIR) $(DOCS_DIR)/_build

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'
