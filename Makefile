# Local and hosted checks share ci-checks. CI runs cover and race in parallel.
# Written for GNU Make 3.81, the version macOS ships.

.DEFAULT_GOAL := help

GO ?= go
# -trimpath lets build, vet, and pure-memory test cache entries stay portable
# across separate git worktrees on the same machine.
GO_BUILD_FLAGS ?= -trimpath
# ci.yml runs `make vuln`, `make lint`, and `make lint-workflows`, so these are the only version pins.
GOVULNCHECK_VERSION ?= v1.9.0
STATICCHECK_VERSION ?= v0.8.2
ACTIONLINT_VERSION ?= v1.7.12
# Package directories, which leaves out dot-directories such as nested
# worktrees that `gofmt -l .` would descend into.
GO_DIRS = $(shell $(GO) list -e -f '{{.Dir}}' ./... | sed 's|^$(CURDIR)/||')
NODE_TESTS = $(wildcard .github/scripts/*.test.mjs .github/scripts/issue-intake/*.test.mjs .claude/hooks/*.test.mjs apps/desktop/*.test.mjs apps/desktop/web/build/*.test.mjs apps/console/jstest/*.test.mjs apps/site/*.test.mjs deploy/install/*.test.mjs deploy/packaging/*.test.mjs workers/web/*.test.mjs)

# Build identity stamped into internal/buildinfo (GET /api/v1/system). Each
# falls back quietly when git or the .git directory is missing, such as in a
# source tarball: version reads dev and the commit stays empty.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS = -X amdl/internal/buildinfo.Version=$(VERSION) -X amdl/internal/buildinfo.Commit=$(COMMIT) -X amdl/internal/buildinfo.BuildDate=$(BUILD_DATE)

DEV_DIR := data/dev
DEV_LISTEN := 127.0.0.1:18080
DOCKER_IMAGE ?= amdl-backend:dev

.PHONY: help build build-amdl run dev fmt fmt-check vet vet-native vet-cross ci-checks i18n-check tui-web wasm-console desktop-web-app test test-short cover race lint lint-workflows lint-shell lint-release-notes release-notes-draft vuln node-test verify verify-gpu verify-gpu-publish verify-changed check console-e2e upgradecheck docker dist dist-check desktop desktop-web site

help: ## List the targets
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{ printf "  %-13s %s\n", $$1, $$2 }'

build-amdl: ## Compile bin/amdl with the version stamped from git
	$(GO) build $(GO_BUILD_FLAGS) -ldflags "$(LDFLAGS)" -o bin/amdl ./apps/amdl

build: ## Compile every package, then bin/amdl with the version stamped from git
	$(GO) build $(GO_BUILD_FLAGS) ./...
	$(GO) build $(GO_BUILD_FLAGS) -ldflags "$(LDFLAGS)" -o bin/amdl ./apps/amdl

run: ## Run the server with configs/config.yaml
	$(GO) run -ldflags "$(LDFLAGS)" ./apps/amdl serve

dev: ## Run the server in simulate mode on 127.0.0.1:18080 with throwaway SQLite state under data/dev/
	@mkdir -p $(DEV_DIR)
	$(GO) run -ldflags "$(LDFLAGS)" ./apps/amdl serve \
		--listen $(DEV_LISTEN) \
		--db $(DEV_DIR)/amdl.db \
		--config $(DEV_DIR)/config.yaml \
		--hooks $(DEV_DIR)/hooks.yaml \
		--init catalog.language=en-US \
		--init download.downloads_dir=$(DEV_DIR)/downloads \
		--init download.temp_dir=$(DEV_DIR)/tmp \
		--init simulate.enabled=true

fmt: ## Rewrite Go files with gofmt
	@test -n "$(strip $(GO_DIRS))" || { echo "fmt: go list found no packages" >&2; exit 1; }
	gofmt -w $(GO_DIRS)

fmt-check: ## Fail if any Go file is not gofmt-formatted
	@test -n "$(strip $(GO_DIRS))" || { echo "fmt-check: go list found no packages" >&2; exit 1; }
	@out="$$(gofmt -l $(GO_DIRS))"; \
	if [ -n "$$out" ]; then \
		echo "These files are not gofmt-formatted; run make fmt:" >&2; \
		echo "$$out" >&2; \
		exit 1; \
	fi

vet: ## Check native code and cross-OS/wasm targets in parallel
	+@$(MAKE) --no-print-directory -j5 vet-native vet-cross

.PHONY: vet-host vet-mygo vet-windows vet-darwin vet-wasm
vet-native: vet-host vet-mygo
vet-cross: vet-windows vet-darwin vet-wasm

vet-host:
	$(GO) vet $(GO_BUILD_FLAGS) ./...
vet-mygo:
	$(GO) tool mygo vet ./apps/desktop
vet-windows vet-darwin:
	GOOS=$(@:vet-%=%) $(GO) vet $(GO_BUILD_FLAGS) ./internal/... ./apps/amdl/...
vet-wasm:
	GOOS=js GOARCH=wasm $(GO) vet $(GO_BUILD_FLAGS) ./apps/desktop/...

tui-web: ## Build the terminal interface's browser demo into apps/amdl/build/web/
	$(GO) run ./apps/amdl/web/build -out apps/amdl/build/web -ldflags "-s -w $(LDFLAGS)"

# The test layers (CONTRIBUTING.md#tests): unit and integration tests are
# plain `go test`; internal/media/integration and the API consistency rig skip
# under -short; the end-to-end scripts in apps/amdl/testdata/script drive the
# real amdl binary through testscript and run with the rest.
# Set TEST_UI_SPLIT=0 for the single-process UI baseline.
TEST_UI_SPLIT ?= 1
test: ## Run every Go test: unit, integration and the amdl end-to-end scripts
	@GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" TEST_UI_SPLIT="$(TEST_UI_SPLIT)" sh .github/scripts/test-ui-split.sh

.PHONY: media-interop
media-interop: ## Exercise real M4A/FLAC editors and decoders (see docs/media-compatibility.md)
	AMDL_MEDIA_INTEROP=1 $(GO) test -count=1 -v -run '^TestThirdParty' ./internal/media

test-short: ## Run the Go tests without the slow integration ones (-short)
	$(GO) test $(GO_BUILD_FLAGS) -short ./...

# `make cover` counts every package's statements across every test package,
# so tests in internal/media/integration count for internal/media and the
# end-to-end scripts (whose amdl subprocesses write to the same coverage
# directory) count for the packages they reach. The summary is display only,
# with no threshold; one that cannot be built warns and never fails the run.
COVER_DIR = build/cover
COVER_PROFILE = $(COVER_DIR)/coverage.out
GO_TEST_RERUN ?= 0
GO_TEST = $(if $(filter-out 0,$(GO_TEST_RERUN)),node .github/scripts/go-test-rerun.mjs --rerun-fails=$(GO_TEST_RERUN) -- $(GO) test,$(GO) test)
# Set COVER_EXEC= for the single-process UI baseline.
COVER_EXEC ?= -exec='sh "$(CURDIR)/.github/scripts/cover-ui.sh"'

cover: ## Run the Go tests with coverage across packages and print a summary
	@rm -rf build/cover && mkdir -p build/cover/data
	AMDL_TEST_COVERPKG=amdl/... $(GO_TEST) $(COVER_EXEC) -cover -covermode=set -coverpkg=./... ./... -args "-test.gocoverdir=$(CURDIR)/$(COVER_DIR)/data"
	$(GO) tool covdata textfmt -i=$(COVER_DIR)/data -o=$(COVER_PROFILE)
	@summary="$$(sh .github/scripts/cover-summary.sh $(COVER_PROFILE))" \
		&& echo "$$summary" \
		&& { [ -z "$$GITHUB_STEP_SUMMARY" ] || echo "$$summary" >> "$$GITHUB_STEP_SUMMARY"; } \
		|| echo "cover: no coverage summary" >&2

# Run the slower frame-by-frame UI tests in their own CI jobs. The exec
# wrapper shards the root binary and runs each feature package exactly once.
# Set RACE_SHARD=ui:1/2 (root shards 1+3) or ui:2/2 (root shards 2+4 plus all
# UI feature subpackages) to split across two CI runners without overlap.
.PHONY: race-ui
race-ui: ## Run the desktop UI and its feature packages under the race detector
	@case "$(RACE_SHARD)" in \
		""|ui) \
			$(GO_TEST) $(COVER_EXEC) -race -timeout=20m ./apps/desktop/internal/ui/... ;; \
		ui:1/2) \
			UI_SHARD_GROUP=1/2 $(GO_TEST) $(COVER_EXEC) -race -timeout=20m ./apps/desktop/internal/ui ;; \
		ui:2/2) \
			UI_SHARD_GROUP=2/2 $(GO_TEST) $(COVER_EXEC) -race -timeout=20m ./apps/desktop/internal/ui/... ;; \
		*) \
			echo "race-ui: unsupported RACE_SHARD=$(RACE_SHARD) (want '', 'ui', 'ui:1/2', or 'ui:2/2')" >&2; exit 2 ;; \
	esac

# Ordinary shards exclude the separate UI job, golden rendering, and
# tools/repocheck (static checks without concurrent production code).
# A list that comes out empty fails, because an empty list would make
# `go test` run the current directory.
RACE_SKIP = ^amdl/(apps/desktop/internal/(ui(/.*)?|golden)|tools/repocheck)$$
RACE_SHARD ?=

race: $(if $(strip $(RACE_SHARD)),,race-ui) ## Run the Go tests under the race detector (set RACE_SHARD=1/2, api:1/2, or other:1/3)
	@all_pkgs="$$($(GO) list ./... | grep -Ev '$(RACE_SKIP)')" && test -n "$$all_pkgs" || { echo "race: no packages" >&2; exit 1; }; \
	spec="$(RACE_SHARD)"; \
	case "$$spec" in \
		"") \
			echo "$(GO_TEST) -race <ordinary packages>"; \
			$(GO_TEST) -race $$all_pkgs ;; \
		api:*) \
			sub="$${spec#api:}"; \
			regex="$$($(GO) test -race -list '^Test' amdl/internal/api | grep '^Test' | node .github/scripts/race-packages.mjs --tests "$$sub")" && test -n "$$regex" || { echo "race: shard $$spec selected no tests" >&2; exit 1; }; \
			echo "$(GO_TEST) -race <shard $$spec>"; \
			$(GO_TEST) -race -run "$$regex" amdl/internal/api ;; \
		other:*) \
			sub="$${spec#other:}"; \
			pkgs="$$(printf '%s\n' "$$all_pkgs" | grep -vx 'amdl/internal/api' | node .github/scripts/race-packages.mjs "$$sub")" && test -n "$$pkgs" || { echo "race: shard $$spec selected no packages" >&2; exit 1; }; \
			echo "$(GO_TEST) -race <shard $$spec>"; \
			$(GO_TEST) -race $$pkgs ;; \
		*) \
			pkgs="$$(printf '%s\n' "$$all_pkgs" | node .github/scripts/race-packages.mjs "$$spec")" && test -n "$$pkgs" || { echo "race: shard $$spec selected no packages" >&2; exit 1; }; \
			echo "$(GO_TEST) -race <shard $$spec>"; \
			$(GO_TEST) -race $$pkgs ;; \
	esac

lint: ## Run staticcheck (checks in staticcheck.conf)
	$(GO) run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

lint-workflows: ## Lint GitHub Actions workflows and local actions with actionlint (+ inline shellcheck)
	@command -v shellcheck >/dev/null 2>&1 || { echo "lint-workflows: shellcheck is not installed; install shellcheck (e.g. brew install shellcheck or apt-get install shellcheck)" >&2; exit 1; }
	$(GO) run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)

lint-shell: ## Lint all tracked shell scripts with shellcheck
	@command -v shellcheck >/dev/null 2>&1 || { echo "lint-shell: shellcheck is not installed; install shellcheck (e.g. brew install shellcheck or apt-get install shellcheck)" >&2; exit 1; }
	@files="$$(git ls-files '*.sh')"; \
	if [ -z "$$files" ]; then echo "lint-shell: no tracked *.sh files found" >&2; exit 1; fi; \
	git ls-files -z '*.sh' | xargs -0 shellcheck --severity=style

lint-release-notes: ## Lint structured curated release notes in .github/release-notes/ (> v2.7.0)
	@command -v node >/dev/null 2>&1 || { echo "lint-release-notes: node is not installed; install Node.js 26 or newer (CI uses 26)" >&2; exit 1; }
	node .github/scripts/lint-release-notes.mjs

release-notes-draft: ## Generate a structured bilingual release-notes skeleton (VERSION=vX.Y.Z [BASE=vA.B.C])
	@command -v node >/dev/null 2>&1 || { echo "release-notes-draft: node is not installed; install Node.js 26 or newer (CI uses 26)" >&2; exit 1; }
	@case "$(VERSION)" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "usage: make release-notes-draft VERSION=vX.Y.Z [BASE=vA.B.C]" >&2; exit 2 ;; esac
	node .github/scripts/generate-changelog.js --skeleton --tag "$(VERSION)" $(if $(BASE),--base "$(BASE)",) --out ".github/release-notes/$(VERSION).md"

vuln: ## Scan dependencies with govulncheck
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

node-test: ## Run the Node tests for release tooling, the guard hook, console JS, install scripts and the website build
	@command -v node >/dev/null 2>&1 || { echo "node-test: node is not installed; install Node.js 26 or newer (CI uses 26)" >&2; exit 1; }
	@if [ -z "$(strip $(NODE_TESTS))" ]; then echo "node-test: no *.test.mjs files found"; exit 1; fi
	node --test $(NODE_TESTS)

i18n-check: ## Check desktop i18n catalogs for missing keys and placeholder mismatches
	cd apps/desktop && $(GO) tool mygo i18n check

# The developer subset omits packaging, the browser build and the vulnerability scan.
COMMON_CHECKS = vet i18n-check lint
verify: fmt-check $(COMMON_CHECKS) test node-test lint-workflows lint-shell lint-release-notes ## Run local checks, including GPU tests when available
	@GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" node .github/scripts/verify-changed.mjs --gpu-auto $(if $(VERIFY_BASE),--base "$(VERIFY_BASE)",)

.PHONY: verify-gpu verify-gpu-publish gpu-diff
verify-gpu: ## Require hardware GPU motion tests, spatial banding checks, and strict desktop GPU visual diff parity (scoped opt-out: AMDL_GPU_DIFF_ALLOW=<scene-or-tag>)
	@GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" node .github/scripts/verify-changed.mjs --gpu $(if $(VERIFY_BASE),--base "$(VERIFY_BASE)",)

# Compare local hardware-GPU screenshots, layout bounds, and accessibility trees
# against BASE (default: origin/main) without checked-in golden PNG maintenance.
# Set STRICT=1 or STRICT_DESKTOP=1 to fail on any diff; SELF_ONLY=1 skips base.
BASE ?= origin/main
SCENES ?= all
THEME ?= dark
SCALE ?= 1
LOCALE ?= en
IGNORE ?=
MIN_DIFF_COV ?=
gpu-diff: ## Run hardware-GPU visual, layout, accessibility, and coverage diff against BASE (default: origin/main)
	@GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" node .github/scripts/gpu-visual-diff.mjs \
		$(if $(SELF_ONLY),--self-only,--base "$(BASE)") \
		$(if $(HEAD),--head "$(HEAD)",) \
		$(if $(HEAD_DIR),--head-dir "$(HEAD_DIR)",) \
		--scenes "$(SCENES)" --theme "$(THEME)" --scale "$(SCALE)" --locale "$(LOCALE)" \
		$(if $(IGNORE),--ignore "$(IGNORE)",) \
		$(if $(MIN_DIFF_COV),--min-diff-coverage "$(MIN_DIFF_COV)",) \
		$(if $(OUT),--out "$(OUT)",) \
		$(if $(STRICT),--strict,) \
		$(if $(STRICT_DESKTOP),--strict-desktop,)

verify-gpu-publish: ## Verify hardware GPU checks (if needed) and publish "GPU Visual Gate" commit status
	@GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" STATICCHECK_VERSION="$(STATICCHECK_VERSION)" \
		node .github/scripts/gpu-visual-gate.mjs --publish $(SHA)

.PHONY: ci-go-native ci-go-cross ci-go-build ci-go-lint ci-go-checks
ci-go-native: fmt-check build vet-native i18n-check
ci-go-cross:
	+@$(MAKE) --no-print-directory -j4 vet-cross tui-web
ci-go-build: ci-go-native ci-go-cross
ci-go-lint: lint vuln
ci-go-checks: ci-go-build ci-go-lint
ci-checks: ci-go-checks node-test lint-workflows lint-shell lint-release-notes ## Full checks excluding Go test and race

# Change-scoped local gate for ordinary edits: inspects changed files against
# VERIFY_BASE (default: origin/main) plus the working tree and runs only the
# affected vet/staticcheck/Go/Node targets (falling back to `make verify` for
# dependency/build-system changes).
VERIFY_BASE ?=
verify-changed: ## Run only the verify checks affected by changes relative to origin/main
	@command -v node >/dev/null 2>&1 || { echo "verify-changed: node is not installed; run make verify instead" >&2; exit 1; }
	GO="$(GO)" GO_BUILD_FLAGS="$(GO_BUILD_FLAGS)" STATICCHECK_VERSION="$(STATICCHECK_VERSION)" ACTIONLINT_VERSION="$(ACTIONLINT_VERSION)" \
		node .github/scripts/verify-changed.mjs $(if $(VERIFY_BASE),--base "$(VERIFY_BASE)",)

check: ci-checks test race ## Local counterpart to the parallel core CI jobs

# The console's browser tests (apps/console/e2e/README.md): Playwright against
# the real embedded console and the in-memory demo backend. Needs Node.js and
# Chromium (npx playwright install chromium); CI runs them as their own job in
# the Playwright image, where the screenshot baselines are made.
console-e2e: ## Run the console's browser tests (Playwright)
	cd apps/console/e2e && npm ci && GO=$(GO) npm test

# Starts the build on the files the previous release wrote (a server install,
# the embedded backend, a desktop install with a retired guest); see
# tools/upgradecheck/run.sh. Downloads releases with gh. When the newest release
# is a prerelease, runs against both the newest stable release and that
# prerelease so RC cycles still exercise upgrades from the latest stable
# release; set PREV=<tag> to pin a single baseline. CI runs it as its own job
# and the release process before every release candidate, so `make check` leaves
# it out.
# perl's alarm bounds each gh query the same on Linux and macOS, which has no timeout.
PREV ?=

upgradecheck: build-amdl ## Start this build on the previous release's files (needs gh; its own CI job)
	@set -e; \
	tags="$(PREV)"; \
	if [ -z "$$tags" ]; then \
		latest="$$(perl -e 'alarm shift; exec @ARGV' 60 gh release list -L 1 --exclude-drafts --json tagName,isPrerelease -q 'if length > 0 then "\(.[0].tagName) \(.[0].isPrerelease)" else empty end' 2>/dev/null)" || latest=""; \
		set -- $$latest; \
		latest_tag="$${1:-}"; \
		latest_pre="$${2:-}"; \
		test -n "$$latest_tag" || { echo "upgradecheck: no release found (gh release list failed or took over 60 s); set PREV=<tag>" >&2; exit 1; }; \
		tags="$$latest_tag"; \
		if [ "$$latest_pre" = "true" ]; then \
			stable="$$(perl -e 'alarm shift; exec @ARGV' 60 gh release list -L 1 --exclude-drafts --exclude-pre-releases --json tagName -q '.[0].tagName // empty' 2>/dev/null)" || { echo "upgradecheck: failed to query latest stable release; set PREV=<tag>" >&2; exit 1; }; \
			if [ -n "$$stable" ] && [ "$$stable" != "$$latest_tag" ]; then \
				tags="$$stable $$latest_tag"; \
			fi; \
		fi; \
	fi; \
	rc=0; \
	for tag in $$tags; do \
		echo "=== upgradecheck: $$tag ==="; \
		tools/upgradecheck/run.sh "$$tag" bin/amdl || rc=1; \
	done; \
	exit $$rc

docker: ## Build the pure-Go server image locally (single arch, not pushed)
	docker build -f deploy/server/Dockerfile -t $(DOCKER_IMAGE) .

# The platforms the release attaches an amdl binary for. Both modernc.org/sqlite
# and amcore-hiro-go are pure Go, so CGO_ENABLED=0 cross-compiles all six targets.
DIST_TARGETS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

dist: ## Cross-compile amdl for every release platform into dist/, one archive each plus SHA256SUMS
	@rm -rf dist && mkdir -p dist
	@for t in $(DIST_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; name=amdl_$(VERSION)_$${os}_$${arch}; ext=; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		echo "dist: $$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "-s -w $(LDFLAGS)" -o dist/$$name/amdl$$ext ./apps/amdl || exit 1; \
		cp LICENSE README.md dist/$$name/ || exit 1; \
		if [ "$$os" = windows ]; then (cd dist && zip -qr $$name.zip $$name) || exit 1; \
		else tar -C dist -czf dist/$$name.tar.gz $$name || exit 1; fi; \
		rm -rf dist/$$name; \
	done
	@echo "dist: amdl-wasm_$(VERSION)"
	@$(GO) run ./apps/desktop/web/build -out dist/.wasm-stage -archive dist/amdl-wasm_$(VERSION).tar.gz -version "$(VERSION)" -commit "$(COMMIT)" -build-date "$(BUILD_DATE)"
	@rm -rf dist/.wasm-stage
	@echo "dist: amdl-web_$(VERSION)"
	@$(GO) run ./apps/desktop/web/build -mode app -brotli -out dist/.web-stage -archive dist/amdl-web_$(VERSION).tar.gz -version "$(VERSION)" -commit "$(COMMIT)" -build-date "$(BUILD_DATE)"
	@rm -rf dist/.web-stage
	@cd dist && { sha256sum *.tar.gz *.zip 2>/dev/null || shasum -a 256 *.tar.gz *.zip; } > SHA256SUMS

# What a release attaches: six CLI archives, the WebAssembly console archive,
# the standalone browser app dual-WASM archive, SHA256SUMS, amdl.rb and amdl.json.
DIST_FILES = 11

dist-check: ## Build and render the release files as a release does, for a made-up version, and count them
	@$(MAKE) --no-print-directory dist VERSION=v0.0.0-ci
	@node deploy/packaging/render.mjs v0.0.0-ci dist/SHA256SUMS dist
	@n=$$(ls dist | wc -l); if [ $$n -ne $(DIST_FILES) ]; then echo "dist-check: $$n files in dist/, want $(DIST_FILES)"; ls dist; exit 1; fi

# The desktop app's targets, as GOOS/GOARCH pairs or web. MyGo's CLI (the
# go.mod tool) reads apps/desktop/mygo.config.ts, which needs Node.js, and
# writes apps/desktop/build/<os>-<arch>/. Disk images need macOS and the
# Windows installer NSIS; elsewhere the CLI skips them with a note.
DESKTOP_PLATFORMS ?= $(shell $(GO) env GOOS)/$(shell $(GO) env GOARCH)
DESKTOP_MYGO = cd apps/desktop && DESKTOP_VERSION=$(patsubst v%,%,$(VERSION)) MYGO_LDFLAGS="$(LDFLAGS)" $(GO) tool mygo build

desktop: ## Package the desktop app for DESKTOP_PLATFORMS (default: this machine) into apps/desktop/build/
	@rm -rf apps/desktop/resources/windows-* apps/desktop/build/extensions
	@set -e; \
	darwin_arches=""; \
	for p in $$(printf '%s' '$(DESKTOP_PLATFORMS)' | tr ',' ' '); do \
		case "$$p" in \
			windows/*) \
				arch="$${p#windows/}"; \
				mkdir -p "apps/desktop/resources/windows-$$arch/bin"; \
				echo "desktop: building Windows CLI stub (windows/$$arch)"; \
				CGO_ENABLED=0 GOOS=windows GOARCH="$$arch" $(GO) build -trimpath -ldflags "-s -w" \
					-o "apps/desktop/resources/windows-$$arch/bin/amdl.exe" ./apps/desktop/cmd/amdl-stub; \
				;; \
			darwin/*) \
				arch="$${p#darwin/}"; \
				darwin_arches="$${darwin_arches:+$$darwin_arches,}$$arch"; \
				;; \
		esac; \
	done; \
	share_ext=""; \
	if [ -n "$$darwin_arches" ] && [ "$$(uname -s)" = "Darwin" ]; then \
		echo "desktop: building macOS Share Extension ($$darwin_arches)"; \
		apps/desktop/macos/share-extension/build.sh \
			--out apps/desktop/build/extensions/AMDLShareExtension.appex \
			--version "$(patsubst v%,%,$(VERSION))" \
			--arches "$$darwin_arches"; \
		share_ext="build/extensions/AMDLShareExtension.appex"; \
	fi; \
	cd apps/desktop && MACOS_SHARE_EXTENSION="$$share_ext" DESKTOP_VERSION=$(patsubst v%,%,$(VERSION)) MYGO_LDFLAGS="$(LDFLAGS)" $(GO) tool mygo build -platform $(DESKTOP_PLATFORMS)

desktop-web: ## Build the desktop app's browser demo into apps/desktop/build/web/
	$(DESKTOP_MYGO) -platform web

wasm-console: ## Build the production WebAssembly console bundle into build/wasm/ (no Node.js required)
	$(GO) run ./apps/desktop/web/build -out build/wasm -version "$(VERSION)" -commit "$(COMMIT)" -build-date "$(BUILD_DATE)"

desktop-web-app: ## Build the standalone full browser AMDL app bundle (with Wisp + local FS) into build/browser-app/
	$(GO) run ./apps/desktop/web/build -mode app -out build/browser-app -version "$(VERSION)" -commit "$(COMMIT)" -build-date "$(BUILD_DATE)"

# The website as GitHub Pages publishes it (.github/workflows/main.yml): the
# pages, and the Open Graph card, which needs Chrome (apps/site/og.mjs).
SITE_OUT ?= apps/site/dist
SITE_BASE ?= https://amdl.dev/

site: ## Build the website into SITE_OUT (default apps/site/dist/)
	node apps/site/build.mjs --base $(SITE_BASE) --out $(SITE_OUT)
	node apps/site/og.mjs --out $(SITE_OUT)
