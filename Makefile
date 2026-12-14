SHELL := /bin/bash

# Use system default locations for Go caches (avoid polluting project tmp/)
export GOCACHE := $(shell go env GOCACHE)
export GOMODCACHE := $(shell go env GOMODCACHE)
export GOPATH := $(shell go env GOPATH)

# Output directory
DIST := dist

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

.PHONY: all help fmt fmt-check imports-check tidy-check vet lint test test-adapters test-forge-harness test-extension test-mass modernize modernize-diff ci build tools clean build-tui frontend openapi
.PHONY: sonar sonar-up sonar-down sonar-scan
.PHONY: dev dev-backend dev-frontend dev-desktop build-desktop-app build-desktop-app-macos build-desktop-app-windows build-desktop-app-universal package-desktop-dmg package-desktop-windows release-desktop-macos

# The product is one desktop app, so that is what a bare `make` builds.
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
	@echo "  make test-adapters      # check router and adapter coverage together"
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
	@echo "  make build              # package the desktop app for the current OS (same as build-desktop-app)"
	@echo "  make build-manifold     # build standard Manifold binary with Forge backend and embedded frontend"
	@echo "  make build-desktop      # build the desktop app as dist/manifold-desktop, unpackaged"
	@echo "  make bindings           # regenerate the UI's typed calls to native services"
	@echo "  make bindings-check     # check that those calls match the Go services"
	@echo "  make build-desktop-app  # package the native host for the current OS"
	@echo "  make build-desktop-app-windows # package the Windows host as dist/Manifold.exe"
	@echo "  make build-desktop-app-universal # package an arm64 + amd64 macOS app"
	@echo "  make package-desktop-dmg # create a local, ad-hoc signed macOS DMG"
	@echo "  make package-desktop-windows # create a Windows NSIS installer"
	@echo "  make check-desktop-package # inspect the packaged app; DESKTOP_PACKAGE_START=1 also starts it"
	@echo "  make release-desktop-macos # Developer ID sign, notarize, and package a DMG"
	@echo "  make build-manifold-beta # build standard Manifold binary with beta UI links"
	@echo "  make build-agentd       # build Manifold server without refreshing embedded frontend"
	@echo "  make build-agent        # build only the one-shot agent CLI"
	@echo "  make frontend           # install frontend deps, lint, then build Vue.js assets"
	@echo "  make openapi            # generate docs/openapi/openapi.json"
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
	LC_ALL=C awk -f scripts/package-coverage.awk coverage.out

test-adapters:
	bash scripts/check-adapter-coverage.sh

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

ci: tidy-check fmt-check imports-check vet lint bindings-check test test-adapters test-forge-harness test-extension
	@echo "CI checks passed"

build: build-desktop-app

# Ensure dist exists
$(DIST):
	@mkdir -p $(DIST)

clean:
	rm -rf $(DIST) coverage.out coverage-adapters.out || true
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
	MANIFOLD_TEST_CHROME_ZIP="$$out/Manifold-for-Chrome.zip" go test -count=1 -run '^(TestPackagedChrome|TestVersionedPayload)$$' ./extensions/browser && \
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

# Inspects the packaged app: real UI, bundled skills, Chrome extension, no test
# support. DESKTOP_PACKAGE_START=1 also launches it on an empty temporary home;
# use that only where no other Manifold is running.
ifeq ($(OS),Windows_NT)
DESKTOP_PACKAGE ?= $(DIST)/Manifold.exe
else
DESKTOP_PACKAGE ?= $(DIST)/Manifold.app/Contents/MacOS/Manifold
endif
.PHONY: check-desktop-package
check-desktop-package:
	MANIFOLD_DESKTOP_APP="$(abspath $(DESKTOP_PACKAGE))" MANIFOLD_DESKTOP_START="$(DESKTOP_PACKAGE_START)" \
		go test -count=1 -run 'TestReleaseArtifact' -v ./tests/desktop

release-desktop-macos: build-desktop-app-macos
	$(DESKTOP_PACKAGE_SCRIPT) --release "$(DIST)/Manifold.app" "$(DIST)" "$(DESKTOP_ENTITLEMENTS)"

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
