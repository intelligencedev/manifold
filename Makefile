SHELL := /bin/bash

# Use system default locations for Go caches (avoid polluting project tmp/)
export GOCACHE := $(shell go env GOCACHE)
export GOMODCACHE := $(shell go env GOMODCACHE)
export GOPATH := $(shell go env GOPATH)

# Binaries are discovered under cmd/*
## Discover cmd/* directories but exclude embedctl\t@echo "Host build complete"

# Build TUI binary for host platform (fast - only rebuild when needed)
BINS := $(shell for d in cmd/*; do if [ -d "$$d" ]; then bn=$$(basename $$d); if [ "$$bn" != "embedctl" ]; then echo $$bn; fi; fi; done)

# Output directory
DIST := dist

# Platforms to build for in cross (Option A: single job builds all platforms)
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

GOLANGCI_LINT_VERSION := v2.12.2
# Match the module's declared Go version: the pinned lint package loader cannot
# decode export data emitted by a newer host compiler (for example Go 1.27).
LINT_GOTOOLCHAIN ?= go$(shell go list -m -f '{{.GoVersion}}')
FORGE_BUILD_TAGS ?= forge
# The Wails CLI has its own module file: it needs over a hundred modules that
# the app does not. Keep its version equal to the one in go.mod.
WAILS := go tool -modfile=tools/wails3.mod wails3
BINDINGS_DIR := web/agentd-ui/src/bindings
DESKTOP_PROJECT_DIR := cmd/manifold-desktop
DESKTOP_MACOS_ARCH ?= arm64
DESKTOP_WINDOWS_ARCH ?= amd64
DESKTOP_PACKAGE_SCRIPT := scripts/release/package-manifold-macos.sh
DESKTOP_ENTITLEMENTS := $(DESKTOP_PROJECT_DIR)/packaging/darwin/Manifold.entitlements
# The native tests build their own instrumented app. Nothing here may ship one.
ifneq ($(findstring desktoptest,$(FORGE_BUILD_TAGS)),)
$(error desktoptest builds must not be packaged: run `make test-desktop-native` instead)
endif
DESKTOP_CGO_LDFLAGS := $(shell go env CGO_LDFLAGS)
ifeq ($(shell go env GOOS),darwin)
DESKTOP_CGO_LDFLAGS += -framework UniformTypeIdentifiers
endif

TEST_PACKAGES := ./...
ifeq ($(shell go env GOOS),linux)
# Linux is checked for portability only. The purego tag lets the Wails packages
# compile without GTK, but the app's main package then cannot link with the race
# detector. macOS and Windows test it.
export GOFLAGS := $(strip $(shell go env GOFLAGS) -tags=purego)
TEST_PACKAGES := $$(go list ./... | grep -v '/cmd/manifold-desktop$$')
endif

.PHONY: all help fmt fmt-check imports-check tidy-check vet lint test test-forge-harness test-extension test-mass modernize modernize-diff ci build cross checksums tools clean build-tui frontend openapi
.PHONY: sonar sonar-up sonar-down sonar-scan
.PHONY: dev dev-backend dev-frontend dev-desktop build-desktop-app build-desktop-app-macos build-desktop-app-windows build-desktop-app-universal package-desktop-dmg package-desktop-windows release-desktop-macos

all: build

help:
	@echo "Available targets:"
	@echo "  make tools              # install dev tools (goimports, golangci-lint)"
	@echo "  make fmt                # format code with gofmt"
	@echo "  make fmt-check          # check formatting"
	@echo "  make imports-check      # check imports with goimports"
	@echo "  make tidy-check         # check that go.mod and go.sum are tidy"
	@echo "  make vet                # run go vet"
	@echo "  make lint               # run golangci-lint"
	@echo "  make test               # run tests with -race and generate coverage.out"
	@echo "  make test-forge-harness # run deterministic Forge harness scenario tests"
	@echo "  make test-extension     # run the Chrome extension's offline tests"
	@echo "  make test-mass          # run deterministic MASS loop tests (internal/mass)"
	@echo "  make test-desktop-native # drive the compiled desktop app in this session"
	@echo "  make modernize-diff     # preview Go modernizer changes"
	@echo "  make modernize          # apply Go modernizer changes"
	@echo "  make sonar-up            # start local SonarQube (http://localhost:19000)"
	@echo "  make sonar-scan          # run SonarScanner against local SonarQube"
	@echo "  make sonar               # alias for sonar-scan"
	@echo "  make sonar-down          # stop local SonarQube stack"
	@echo "  make build              # build developer host platform binaries into $(DIST)/"
	@echo "  make build-manifold     # build standard Manifold binary with Forge backend and embedded frontend"
	@echo "  make build-desktop      # build the desktop app as dist/manifold-desktop, unpackaged"
	@echo "  make bindings           # regenerate the UI's typed calls to native services"
	@echo "  make bindings-check     # check that those calls match the Go services"
	@echo "  make build-desktop-app  # package the native host for the current OS"
	@echo "  make build-desktop-app-windows # package the Windows host as dist/Manifold.exe"
	@echo "  make build-desktop-app-universal # package an arm64 + amd64 macOS app"
	@echo "  make package-desktop-dmg # create a local, ad-hoc signed macOS DMG"
	@echo "  make package-desktop-windows # create a Windows NSIS installer"
	@echo "  make release-desktop-macos # Developer ID sign, notarize, and package a DMG"
	@echo "  make build-manifold-beta # build standard Manifold binary with beta UI links"
	@echo "  make build-agentd       # build Manifold server without refreshing embedded frontend"
	@echo "  make build-agent        # build only the one-shot agent CLI"
	@echo "  make frontend           # install frontend deps, lint, then build Vue.js assets"
	@echo "  make openapi            # generate docs/openapi/openapi.json"
	@echo "  make cross              # build all platforms (tar/zip) into $(DIST)/"
	@echo "  make checksums          # generate SHA256 checksums for artifacts in $(DIST)/"
	@echo "  make ci                 # run the Go, native binding and extension checks that CI runs"
	@echo "  make clean              # clean $(DIST) and coverage.out"
	@echo ""
	@echo "Dev mode (hot-reload frontend + live backend):"
	@echo "  make dev                # start backend + Vite dev server together (HMR, proxied API)"
	@echo "  make dev-backend        # start backend only (dev build, proxies frontend to Vite)"
	@echo "  make dev-frontend       # start Vite dev server only (proxies API to backend)"
	@echo "  make dev-desktop        # run the desktop app with its in-process backend"
	@echo ""
	@echo "Note: Go caches use system defaults (GOCACHE=$(GOCACHE), GOMODCACHE=$(GOMODCACHE))"

# Install developer tools
tools:
	@echo "Installing goimports and golangci-lint..."
	@echo "Installing goimports"
	go install golang.org/x/tools/cmd/goimports
	@echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION)"
	GOFLAGS= go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@echo "Done"

fmt:
	gofmt -w .

fmt-check:
	@unformatted=$$(gofmt -l .) || exit $$?; if [ -n "$$unformatted" ]; then echo "gofmt needs to be run on:"; echo "$$unformatted"; exit 1; fi

imports-check:
	@missing=$$(go tool goimports -l .) || exit $$?; if [ -n "$$missing" ]; then echo "goimports needs to be run on:"; echo "$$missing"; exit 1; fi

tidy-check:
	go mod tidy -diff

vet:
	go vet ./...

lint:
	@if ! command -v golangci-lint >/dev/null 2>&1; then \
		echo "golangci-lint not found; run 'make tools' or install it in CI"; exit 1; \
	fi
	GOTOOLCHAIN=$(LINT_GOTOOLCHAIN) golangci-lint run --timeout=5m
	@echo "Linting the Windows build"
	GOOS=windows CGO_ENABLED=0 GOTOOLCHAIN=$(LINT_GOTOOLCHAIN) golangci-lint run --timeout=5m

test:
	@echo "Running tests with race detector and coverage"
	go test -race -coverprofile=coverage.out $(TEST_PACKAGES)

test-forge-harness:
	@echo "Running deterministic Forge harness scenario tests"
	go test ./internal/agent -run TestForgeHarnessScenarios

# Protocol and permission rules, without a browser.
test-extension:
	cd extensions/browser && node --test tests/*.test.js

test-mass:
	@echo "Running deterministic MASS loop tests"
	go test ./internal/mass/...

modernize-diff:
	go fix -diff ./...

modernize:
	go fix ./...

# Local SonarQube helpers (token created & revoked per scan)
SONAR_COMPOSE_FILE := develop/sonarqube/docker-compose.yml
SONAR_COMPOSE_PROJECT := manifold-sonar
SONAR_ENV_FILE ?= .env

SONAR_PROJECT_SETTINGS := develop/sonarqube/sonar-project.properties

# Non-secret defaults
SONAR_HOST_PORT ?= 19000
SONAR_PROJECT_KEY ?= manifold

sonar-up:
	docker compose -f $(SONAR_COMPOSE_FILE) -p $(SONAR_COMPOSE_PROJECT) up -d

sonar-down:
	docker compose -f $(SONAR_COMPOSE_FILE) -p $(SONAR_COMPOSE_PROJECT) down

sonar-scan: sonar-up
	@set -euo pipefail; \
	set -a; [ -f "$(SONAR_ENV_FILE)" ] && . "./$(SONAR_ENV_FILE)"; set +a; \
	: "$${SONAR_ADMIN_USER:?Set SONAR_ADMIN_USER in $(SONAR_ENV_FILE)}"; \
	: "$${SONAR_ADMIN_PASSWORD:?Set SONAR_ADMIN_PASSWORD in $(SONAR_ENV_FILE)}"; \
	sonar_host_port="$${SONAR_HOST_PORT:-$(SONAR_HOST_PORT)}"; \
	sonar_project_key="$${SONAR_PROJECT_KEY:-$(SONAR_PROJECT_KEY)}"; \
	echo "Waiting for SonarQube status=UP on http://localhost:$${sonar_host_port} ..."; \
	for i in $$(seq 1 90); do \
		if curl -sf "http://localhost:$${sonar_host_port}/api/system/status" | grep -q '"status":"UP"'; then break; fi; \
		sleep 2; \
	done; \
	if ! curl -sf "http://localhost:$${sonar_host_port}/api/system/status" | grep -q '"status":"UP"'; then \
		echo "SonarQube did not reach status=UP in time."; \
		echo "Try: make sonar-down && make sonar-up (and check Docker logs for manifold_sonarqube)."; \
		exit 1; \
	fi; \
	token_name="manifold-local-scan-$$(date +%s)"; \
	tmp_resp="$$(mktemp)"; \
	cleanup() { rm -f "$$tmp_resp"; }; trap cleanup EXIT; \
	http_code=$$(curl -sS -o "$$tmp_resp" -w "%{http_code}" -u "$${SONAR_ADMIN_USER}:$${SONAR_ADMIN_PASSWORD}" -X POST "http://localhost:$${sonar_host_port}/api/user_tokens/generate" --data-urlencode "name=$$token_name" || true); \
	if [ "$$http_code" != "200" ]; then \
		echo "Failed to generate Sonar token (HTTP $$http_code)."; \
		echo "Check SONAR_ADMIN_USER / SONAR_ADMIN_PASSWORD in $(SONAR_ENV_FILE) and that SonarQube is healthy."; \
		echo "Response:"; cat "$$tmp_resp"; \
		exit 1; \
	fi; \
	sonar_token=$$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d.get("token", ""))' "$$tmp_resp"); \
	if [ -z "$$sonar_token" ]; then \
		echo "Token generation succeeded but response did not include a token."; \
		echo "Response:"; cat "$$tmp_resp"; \
		exit 1; \
	fi; \
	docker run --rm --network $(SONAR_COMPOSE_PROJECT)_default -v "$$PWD:/usr/src" -w /usr/src sonarsource/sonar-scanner-cli:latest -Dproject.settings="$(SONAR_PROJECT_SETTINGS)" -Dsonar.host.url=http://sonarqube:9000 -Dsonar.login="$$sonar_token"; \
	curl -sf -u "$${SONAR_ADMIN_USER}:$${SONAR_ADMIN_PASSWORD}" -X POST "http://localhost:$${sonar_host_port}/api/user_tokens/revoke" --data-urlencode "name=$$token_name" >/dev/null || true; \
	echo "Scan submitted. Open http://localhost:$${sonar_host_port}/dashboard?id=$${sonar_project_key}"

sonar: sonar-scan

ci: tidy-check fmt-check imports-check vet lint bindings-check test test-forge-harness test-extension
	@echo "CI checks passed"

# Build binaries for host platform. Builds each cmd/* directory (if present)
build: clean | $(DIST)
	@echo "Building host platform binaries into $(DIST)/"
	for b in $(BINS); do \
		out_name=$$b; \
		if [ "$$b" = "agentd" ]; then out_name=manifold; fi; \
		out=$(DIST)/$$out_name; \
		echo "Building $$b -> $$out"; \
		go build -o "$$out" ./cmd/$$b; \
	done
	@echo "Host build complete"

# Cross compile all platforms and package them into $(DIST)/
# Option A: single job builds all platforms (do not run cross in parallel across jobs)
cross: clean | $(DIST)
	@echo "Cross-building for: $(PLATFORMS)"
	@echo "Note: CGO-dependent binaries will be skipped in cross-compilation if any are added later"
	set -e
	for plat in $(PLATFORMS); do \
		os=$${plat%%/*}; arch=$${plat##*/}; \
		for b in $(BINS); do \
			mkdir -p $(DIST)/$${os}_$${arch}; \
			outname=$${b}; \
			if [ "$$b" = "agentd" ]; then outname=manifold; fi; \
			outfile=$${outname}; \
			if [ "$${os}" = "windows" ]; then outfile=$${outname}.exe; fi; \
			echo "Building $$b for $${os}/$${arch} -> $(DIST)/$${os}_$${arch}/$$outfile"; \
			CGO_ENABLED=0 GOOS=$${os} GOARCH=$${arch} go build -o "$(DIST)/$${os}_$${arch}/$$outfile" ./cmd/$$b; \
		done; \
		# Package per-platform directory
		pushd $(DIST) >/dev/null; \
		if [ "$${os}" = "windows" ]; then \
			zipname="$${os}-$${arch}.zip"; \
			zip -r "$$zipname" "$${os}_$${arch}" >/dev/null; \
			sha256sum "$$zipname" > "$${zipname}.sha256"; \
			echo "Packaged $$zipname"; \
			# remove per-platform dir after packaging
			rm -rf "$${os}_$${arch}"; \
		else \
			tarname="$${os}-$${arch}.tar.gz"; \
			tar -czf "$$tarname" "$${os}_$${arch}"; \
			sha256sum "$$tarname" > "$${tarname}.sha256"; \
			echo "Packaged $$tarname"; \
			rm -rf "$${os}_$${arch}"; \
		fi; \
		popd >/dev/null; \
	done
	@echo "Cross-build complete. Artifacts are in $(DIST)/"

# Generate a combined checksums file sorted for reproducibility
checksums:
	@echo "Generating combined checksums in $(DIST)/checksums.txt"
	@cd $(DIST) && ls -1 | sort | grep -v "checksums.txt" | xargs -I{} sh -c 'if [ -f "{}" ]; then sha256sum "{}"; fi' > checksums.txt
	@echo "Checksums written to $(DIST)/checksums.txt"

# Ensure dist exists
$(DIST):
	@mkdir -p $(DIST)

clean:
	rm -rf $(DIST) coverage.out || true
	@echo "Cleaned"

.PHONY: build-agentd
build-agentd: | $(DIST)
	@echo "Building Manifold server into $(DIST)/"
	@rm -f $(DIST)/agentd
	go build -o $(DIST)/manifold ./cmd/agentd
	@echo "Manifold server build complete"

.PHONY: build-agent
build-agent: | $(DIST)
	@echo "Building agent only into $(DIST)/"
	go build -o $(DIST)/agent ./cmd/agent
	@echo "agent build complete"

FRONTEND_DIR := web/agentd-ui
FRONTEND_SRC_DIST := $(FRONTEND_DIR)/dist
FRONTEND_EMBED_DIR := internal/webui/dist
PNPM := pnpm
FEATURE_GATE ?= stable

# Opens windows and takes keyboard focus. See tests/desktop/README.md.
.PHONY: test-desktop-native
test-desktop-native: frontend
	MANIFOLD_DESKTOP_NATIVE=1 go test -count=1 -timeout 15m -artifacts -outputdir "$(abspath $(DIST))" -run TestNative -v ./tests/desktop

.PHONY: build-manifold build-manifold-beta build-desktop
build-manifold: frontend | $(DIST)
	@echo "Building standard Manifold with Forge backend and embedded frontend using tags '$(FORGE_BUILD_TAGS)' -> $(DIST)/manifold"
	@rm -f $(DIST)/agentd
	go build -tags "$(FORGE_BUILD_TAGS)" -o $(DIST)/manifold ./cmd/agentd
	@echo "Standard Manifold build complete"

build-manifold-beta: FEATURE_GATE := beta
build-manifold-beta: build-manifold

# The UI's typed calls to the services that cmd/manifold-desktop registers.
.PHONY: bindings bindings-check
bindings:
	$(WAILS) generate bindings -ts -i -names -noevents -d "$(abspath $(BINDINGS_DIR))" ./cmd/manifold-desktop

bindings-check:
	@out="$$(mktemp -d)" && trap 'rm -rf "$$out"' EXIT && \
	$(MAKE) --no-print-directory bindings BINDINGS_DIR="$$out/bindings" && \
	diff -r "$(BINDINGS_DIR)" "$$out/bindings" || { echo "Run 'make bindings' and commit the result."; exit 1; }

build-desktop: frontend | $(DIST)
	@echo "Building the desktop app without packaging it -> $(DIST)/manifold-desktop"
	CGO_LDFLAGS="$(DESKTOP_CGO_LDFLAGS)" go build -tags "$(FORGE_BUILD_TAGS),production" -ldflags "-w -s" -o $(DIST)/manifold-desktop ./cmd/manifold-desktop

ifeq ($(OS),Windows_NT)
build-desktop-app: build-desktop-app-windows
else
build-desktop-app: build-desktop-app-macos
endif

# Copy only the reviewed runtime files, never a local Chrome profile or build debris.
.PHONY: package-chrome-extension
package-chrome-extension: | $(DIST)
	@mkdir -p $(DIST)
	@out="$$(mktemp -d "$(abspath $(DIST))/chrome.XXXXXX")" && \
	(cd extensions/browser/connected && zip -q -X "$$out/Manifold-for-Chrome.zip" manifest.json driver.js page.js popup.html popup.js protocol.js worker.js) && \
	mv "$$out/Manifold-for-Chrome.zip" "$(DIST)/Manifold-for-Chrome.zip" && rmdir "$$out"

build-desktop-app-macos: frontend package-chrome-extension | $(DIST)
	scripts/build-desktop-macos.sh "$(DESKTOP_MACOS_ARCH)" "$(FORGE_BUILD_TAGS)"

build-desktop-app-windows: frontend | $(DIST)
	@echo "Packaging Windows application (windows/$(DESKTOP_WINDOWS_ARCH)) -> $(DIST)/Manifold.exe"
	powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build-desktop-windows.ps1 -Architecture "$(DESKTOP_WINDOWS_ARCH)" -FeatureGate "$(FEATURE_GATE)" -BuildTags "$(FORGE_BUILD_TAGS)" -SkipFrontend

build-desktop-app-universal: DESKTOP_MACOS_ARCH := universal
build-desktop-app-universal: build-desktop-app-macos

package-desktop-dmg: build-desktop-app-macos
	$(DESKTOP_PACKAGE_SCRIPT) --local "$(DIST)/Manifold.app" "$(DIST)"

package-desktop-windows: frontend | $(DIST)
	@echo "Packaging Windows installer (windows/$(DESKTOP_WINDOWS_ARCH))"
	powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build-desktop-windows.ps1 -Architecture "$(DESKTOP_WINDOWS_ARCH)" -FeatureGate "$(FEATURE_GATE)" -BuildTags "$(FORGE_BUILD_TAGS)" -Installer -SkipFrontend

release-desktop-macos: build-desktop-app-macos
	$(DESKTOP_PACKAGE_SCRIPT) --release "$(DIST)/Manifold.app" "$(DIST)" "$(DESKTOP_ENTITLEMENTS)"

# Build web UI server
build-webui:
	@echo "Building webui into $(DIST)/"
	go build -o $(DIST)/webui ./cmd/webui

.PHONY: frontend
frontend:
	@if ! command -v $(PNPM) >/dev/null 2>&1; then \
		echo "pnpm not found; install it from https://pnpm.io/"; \
		exit 1; \
	fi
	@echo "Installing frontend dependencies in $(FRONTEND_DIR)"
	cd $(FRONTEND_DIR) && $(PNPM) install --frozen-lockfile
	@echo "Linting frontend in $(FRONTEND_DIR)"
	cd $(FRONTEND_DIR) && $(PNPM) run lint
	@echo "Building frontend in $(FRONTEND_DIR) with feature gate '$(FEATURE_GATE)'"
	cd $(FRONTEND_DIR) && VITE_MANIFOLD_FEATURE_GATE=$(FEATURE_GATE) $(PNPM) run build
	@if [ ! -d "$(FRONTEND_SRC_DIST)" ]; then \
		echo "Frontend build output not found at $(FRONTEND_SRC_DIST)"; \
		exit 1; \
	fi
	rm -rf $(FRONTEND_EMBED_DIR)
	mkdir -p $(FRONTEND_EMBED_DIR)
	cp -R $(FRONTEND_SRC_DIST)/. $(FRONTEND_EMBED_DIR)/
	@echo "Frontend assets copied into $(FRONTEND_EMBED_DIR)"

.PHONY: openapi
openapi:
	go run ./cmd/openapi -out docs/openapi/openapi.json -server http://localhost:32180

# ─── Dev mode ────────────────────────────────────────────────────────────────
# The dev targets run the Go backend and the Vite dev server separately so you
# get full HMR (Hot Module Replacement) while the frontend stays connected to
# the real backend API.
#
# Architecture:
#   • Backend is built with -tags dev which compiles assets_dev.go instead of
#     assets_embed.go.  This avoids needing a pre-built internal/webui/dist —
#     the backend reads frontend files directly from the filesystem.
#   • When FRONTEND_DEV_PROXY is set, the backend reverse-proxies all non-API
#     requests to the Vite dev server (default http://127.0.0.1:5177).
#   • When VITE_DEV_SERVER_PROXY is set, Vite proxies /api, /stt, /audio, /auth
#     requests to the backend (default http://127.0.0.1:32180).
#
# Usage:
#   make dev             # starts both backend and frontend in one shell
#   make dev-backend     # backend only (use if you already have Vite running)
#   make dev-frontend    # frontend only (use if you already have backend running)

VITE_PORT ?= 5177
BACKEND_PORT ?= 32180
VITE_HOST ?= 127.0.0.1
FRONTEND_DEV_PROXY ?= http://$(VITE_HOST):$(VITE_PORT)
VITE_DEV_SERVER_PROXY ?= http://127.0.0.1:$(BACKEND_PORT)

# Start both backend and Vite dev server. Vite is launched first in the
# background, then the backend runs in the foreground. Ctrl-C kills both.
dev:
	@set -e; \
	frontend_pid=""; \
	cleanup() { \
		status=$$?; \
		if [ -n "$$frontend_pid" ]; then \
			kill "$$frontend_pid" 2>/dev/null || true; \
			wait "$$frontend_pid" 2>/dev/null || true; \
		fi; \
		exit "$$status"; \
	}; \
	trap cleanup EXIT INT TERM; \
	$(MAKE) --no-print-directory dev-frontend & \
	frontend_pid=$$!; \
	echo "Waiting for Vite dev server on $(VITE_HOST):$(VITE_PORT)..."; \
	for _ in $$(seq 1 120); do \
		if (echo > /dev/tcp/$(VITE_HOST)/$(VITE_PORT)) >/dev/null 2>&1; then \
			break; \
		fi; \
		if ! kill -0 "$$frontend_pid" 2>/dev/null; then \
			wait "$$frontend_pid"; \
			exit $$?; \
		fi; \
		sleep 0.5; \
	done; \
	if ! (echo > /dev/tcp/$(VITE_HOST)/$(VITE_PORT)) >/dev/null 2>&1; then \
		echo "Vite dev server did not become ready on $(VITE_HOST):$(VITE_PORT)"; \
		exit 1; \
	fi; \
	$(MAKE) --no-print-directory dev-backend

# Backend: dev build + run with frontend dev proxy enabled.
dev-backend: | $(DIST)
	@echo "Building Manifold backend (dev tags) -> $(DIST)/manifold"
	@rm -f $(DIST)/agentd
	go build -tags "dev" -o $(DIST)/manifold ./cmd/agentd
	@echo "Starting backend on :$(BACKEND_PORT) (frontend proxy -> $(FRONTEND_DEV_PROXY))"
	FRONTEND_DEV_PROXY=$(FRONTEND_DEV_PROXY) $(DIST)/manifold

# Frontend: run Vite dev server with API proxy pointing to backend.
dev-frontend:
	@if ! command -v $(PNPM) > /dev/null 2>&1; then \
		echo "pnpm not found; install it from https://pnpm.io/"; \
		exit 1; \
	fi
	@echo "Installing frontend dependencies (if needed)..."
	@cd $(FRONTEND_DIR) && $(PNPM) install --frozen-lockfile 2>/dev/null || $(PNPM) install
	@echo "Starting Vite dev server on :$(VITE_PORT) (API proxy -> $(VITE_DEV_SERVER_PROXY))"
	cd $(FRONTEND_DIR) && VITE_DEV_SERVER_PROXY=$(VITE_DEV_SERVER_PROXY) $(PNPM) run dev --host $(VITE_HOST) --port $(VITE_PORT) --strictPort

dev-desktop: frontend
	@echo "Starting the desktop app with its in-process Manifold backend"
	CGO_LDFLAGS="$(DESKTOP_CGO_LDFLAGS)" go run -tags "$(FORGE_BUILD_TAGS)" ./cmd/manifold-desktop
