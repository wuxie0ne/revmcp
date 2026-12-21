.PHONY: web test-web build-native all build build-agent-linux-amd64 build-agent-linux-arm64 build-hub build-hub-linux-amd64 build-hub-linux-arm64 release test test-e2e vet lint verify-static clean

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS := -s -w -X main.version=$(VERSION)
BIN_DIR := bin
HOST_ARCH := $(shell uname -m | sed 's/^x86_64$$/amd64/;s/^aarch64$$/arm64/')
TEST_AGENT := $(CURDIR)/$(BIN_DIR)/revmcp-agent-linux-$(HOST_ARCH)
REVMCP_AGENT_BIN ?= $(TEST_AGENT)

all: build

build: build-hub build-agent-linux-amd64 build-agent-linux-arm64

release: build
	bash scripts/package-release.sh "$(VERSION)"

build-agent-linux-amd64 build-agent-linux-arm64: build-agent-linux-%:
	@mkdir -p $(BIN_DIR)
	cd agent && mise exec -- env CGO_ENABLED=0 GOOS=linux GOARCH=$* \
		go build -trimpath -ldflags="$(LDFLAGS)" -o ../$(BIN_DIR)/revmcp-agent-linux-$* ./cmd/revmcp-agent

web/node_modules/.installed: web/package.json web/package-lock.json mise.toml
	cd web && mise exec -- npm ci --ignore-scripts --no-audit --no-fund
	touch $@

web: web/node_modules/.installed
	cd web && mise exec -- npm run build

build-native: build-hub-linux-$(HOST_ARCH) build-agent-linux-$(HOST_ARCH)

test-web: web build-agent-linux-$(HOST_ARCH)
	cd hub && mise exec -- go build -ldflags="-X main.version=web-test-hub" -o ../$(BIN_DIR)/hub-web-test ./cmd/revmcp-hub
	cd web && REVMCP_AGENT_BIN="$(TEST_AGENT)" REVMCP_HUB_BIN="$(CURDIR)/$(BIN_DIR)/hub-web-test" mise exec -- npm test

build-hub: build-hub-linux-amd64 build-hub-linux-arm64

build-hub-linux-amd64 build-hub-linux-arm64: build-hub-linux-%: web
	@mkdir -p $(BIN_DIR)
	cd hub && mise exec -- env CGO_ENABLED=0 GOOS=linux GOARCH=$* \
		go build -trimpath -ldflags="$(LDFLAGS)" -o ../$(BIN_DIR)/revmcp-hub-linux-$* ./cmd/revmcp-hub
	@# Preserve the original standalone amd64 executable for deployment scripts.
	@if [ "$*" = amd64 ]; then ln -f $(BIN_DIR)/revmcp-hub-linux-amd64 $(BIN_DIR)/revmcp-hub; fi

verify-static: build-agent-linux-amd64 build-agent-linux-arm64
	@set -e; for arch in amd64 arm64; do \
		binary="$(BIN_DIR)/revmcp-agent-linux-$$arch"; \
		headers=$$(LC_ALL=C readelf -l "$$binary"); \
		if echo "$$headers" | grep -Eq '^[[:space:]]*(INTERP|DYNAMIC)[[:space:]]'; then \
			echo "Expected a static ELF binary at $$binary" >&2; exit 1; \
		fi; \
		ls -lh "$$binary"; \
	done

test: web build-agent-linux-$(HOST_ARCH)
	cd proto && mise exec -- go test -race -v ./...
	cd agent && mise exec -- go test -race -v ./...
	cd hub   && REVMCP_AGENT_BIN="$(REVMCP_AGENT_BIN)" mise exec -- go test -race -v ./...

test-e2e: build-agent-linux-$(HOST_ARCH)
	cd hub && REVMCP_AGENT_BIN="$(REVMCP_AGENT_BIN)" mise exec -- go test -race -count=1 -v ./internal/e2e/...

vet: web
	cd proto && mise exec -- go vet ./...
	cd agent && mise exec -- go vet ./...
	cd hub   && mise exec -- go vet ./...

lint: web
	cd proto && mise exec -- golangci-lint run --config ../.golangci.yml ./...
	cd agent && mise exec -- golangci-lint run --config ../.golangci.yml ./...
	cd hub   && mise exec -- golangci-lint run --config ../.golangci.yml ./...

clean:
	rm -rf $(BIN_DIR) hub/internal/console/dist
