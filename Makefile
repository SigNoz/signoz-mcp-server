
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GOBIN ?= $(shell go env GOBIN)
GOPATH ?= $(shell go env GOPATH)
GO_BIN_DIR ?= $(if $(GOBIN),$(GOBIN),$(GOPATH)/bin)
GOIMPORTS ?= $(shell command -v goimports 2>/dev/null || echo $(GO_BIN_DIR)/goimports)
GOIMPORTS_VERSION ?= v0.48.0
# Keep in sync with GO_LINT in signoz/primus src/make/cmd/go.mk, which the ci / lint job uses.
GOLANGCI_LINT_VERSION ?= v2.12.2
# golangci-lint cannot read a newer Go release's export data, so lint runs on the go.mod
# version, as CI does, whatever Go is installed locally.
LINT_GOTOOLCHAIN ?= go$(shell sed -n 's/^go //p' go.mod)
GOLANGCI_LINT ?= GOTOOLCHAIN=$(LINT_GOTOOLCHAIN) go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
BASE ?= origin/main

# Tracked and untracked Go files, skipping ignored paths such as .claude/worktrees.
GO_FILES = $(wildcard $(shell git ls-files -co --exclude-standard '*.go'))

.PHONY: fmt goimports install-goimports require-goimports build test ci check-fmt lint check-deps check-build test-race \
	check-guardrails mcp-ci-install check-protocol check-conformance check-e2e-style check-repo-docs plan skills-update

fmt:
	@echo "🧹 Running gofmt -s..."
	@gofmt -s -w $(GO_FILES)

goimports: require-goimports
	@echo "📦 Running goimports..."
	@$(GOIMPORTS) -w $(GO_FILES)

install-goimports:
	@go install golang.org/x/tools/cmd/goimports@$(GOIMPORTS_VERSION)

require-goimports:
	@if [ ! -x "$(GOIMPORTS)" ]; then \
		echo "goimports not found at $(GOIMPORTS) or on PATH."; \
		echo "Install it with: make install-goimports"; \
		exit 1; \
	fi

build: fmt goimports
	@echo "🚀 Building ..."
	@go build $(GO_FLAGS) -ldflags "-X github.com/SigNoz/signoz-mcp-server/pkg/version.Version=$(VERSION)" -o bin/signoz-mcp-server ./cmd/server/...

test:
	@echo "🧪 Running all tests..."
	@go test -v ./...

##@ CI

# Everything the PR gate runs except the live e2e suite. Needs Node, uv, goimports, and Chrome.
ci: check-fmt lint check-deps check-build test-race check-guardrails check-protocol check-conformance check-apps check-apps-browser check-e2e-style check-e2e-update check-repo-docs
	@echo "✅ All PR-gate checks passed."

# Read-only: lists files that fmt or goimports would rewrite.
check-fmt: require-goimports
	@echo "🧹 Checking formatting..."
	@out=$$(gofmt -s -l $(GO_FILES); $(GOIMPORTS) -l $(GO_FILES)); \
	if [ -n "$$out" ]; then \
		printf '%s\n' "$$out" | sort -u; \
		echo "$${GITHUB_ACTIONS:+::error::}Go files need formatting. Run 'make fmt goimports' and commit."; \
		exit 1; \
	fi

lint:
	@echo "🔍 Running golangci-lint $(GOLANGCI_LINT_VERSION)..."
	@$(GOLANGCI_LINT) run --timeout 10m0s

check-deps:
	@echo "📦 Checking go.mod/go.sum..."
	@go mod tidy -diff || { echo "$${GITHUB_ACTIONS:+::error::}go.mod/go.sum are not tidy. Run 'go mod tidy' and commit."; exit 1; }
	@go mod verify

check-build:
	@echo "🚀 Building all packages..."
	@go build ./...

test-race:
	@echo "🧪 Running all tests with the race detector..."
	@go test -race -count=1 ./...

check-guardrails:
	@echo "🛡️  Checking guardrail inventory..."
	@LC_ALL=C sort -u guardrails/tests.txt | diff -u guardrails/tests.txt - || { \
		echo "$${GITHUB_ACTIONS:+::error::}guardrails/tests.txt must be sorted and contain no duplicates."; exit 1; }
	@# One verbose run executes the tests and names them, so each test binary links once.
	@output=$$(go test -count=1 -v -run '^TestGuardrail_' ./... 2>&1) || { printf '%s\n' "$$output"; exit 1; }; \
	printf '%s\n' "$$output" | grep '^ok'; \
	actual=$$(printf '%s\n' "$$output" | sed -n 's/^=== RUN   \(TestGuardrail_[^/]*\)$$/\1/p' | LC_ALL=C sort); \
	printf '%s\n' "$$actual" | diff -u guardrails/tests.txt - || { \
		echo "$${GITHUB_ACTIONS:+::error::}Guardrail test inventory changed. Review the change and update guardrails/tests.txt."; exit 1; }; \
	printf 'Ran %s guarded tests.\n' "$$(printf '%s\n' "$$actual" | wc -l | tr -d ' ')"

mcp-ci-install:
	@npm ci --ignore-scripts --no-audit --no-fund --prefix tools/mcp-ci >/dev/null

check-protocol: mcp-ci-install
	@bash -n scripts/test-mcp-protocol.sh
	@scripts/test-mcp-protocol.sh

check-conformance: mcp-ci-install
	@bash -n scripts/test-mcp-conformance.sh
	@scripts/test-mcp-conformance.sh

apps-install:
	@npm ci --ignore-scripts --no-audit --no-fund --prefix $(APPS_DIR) >/dev/null

# Type-checks and tests frontend code, then compares the embedded files with a fresh build.
check-apps: apps-install
	@echo "🖼️  Checking MCP Apps views and connection pages..."
	@npm --prefix $(APPS_DIR) run --silent typecheck
	@npm --prefix $(APPS_DIR) run --silent test >/dev/null || npm --prefix $(APPS_DIR) run --silent test
	@npm --prefix $(APPS_DIR) run --silent build >/dev/null
	@untracked=$$(git ls-files -o --exclude-standard -- $(APPS_ASSETS)); \
	if ! git diff --exit-code --stat -- $(APPS_ASSETS) || [ -n "$$untracked" ]; then \
		printf '%s' "$$untracked"; \
		echo "$${GITHUB_ACTIONS:+::error::}$(APPS_ASSETS) differs from a fresh build. Run 'make apps' and commit the result."; \
		exit 1; \
	fi

# Checks the committed MCP Apps views and the hosted connection pages in headless Chrome.
# Uses the Chrome installed on the machine, or the one CHROME_PATH names; it downloads none.
check-apps-browser: apps-install
	@echo "🖥️  Checking MCP Apps views and hosted pages in Chrome..."
	@npm --prefix $(APPS_DIR) run --silent test:browser

check-e2e-style:
	@echo "🐍 Checking e2e Python style..."
	@cd tests && uv run ruff format --check . && uv run ruff check .

# READY=1 applies the ready-for-review plan rules to plans changed since BASE.
check-repo-docs:
	@go run ./cmd/check-repo-docs $(if $(READY),-ready -base $(BASE))

# Writes plans/YYYY-MM-DD-$(SLUG).md from the template check-repo-docs enforces.
plan: export SLUG := $(SLUG)
plan:
	@test -n "$$SLUG" || { echo "Usage: make plan SLUG=<lowercase-slug>"; exit 1; }
	@go run ./cmd/check-repo-docs -new "$$SLUG"

# Refresh from main or reproduce a reviewed snapshot with AGENT_SKILLS_REF=<full commit>.
skills-update:
	@python3 .github/scripts/update-skills.py
	@go test -count=1 ./internal/mcp-server -run '^TestSkills'

##@ E2E

E2E_FLAGS ?=
# Most e2e tests sleep until seeded telemetry is queryable, so this can exceed the CPU count.
E2E_WORKERS ?= 8
E2E_IMAGE_BUILD = docker build --quiet --file Dockerfile.e2e --tag signoz-mcp-server:e2e .

.PHONY: e2e-update check-e2e-update
e2e-update: ## Pin the latest stable SigNoz backend for the e2e suite.
	@python3 tests/signoz_release.py

check-e2e-update: ## Exercise pre-release pinning without a registry or test stack.
	@cd tests && uv run pytest --noconftest -q test_signoz_release.py

test-e2e: ## Runs the e2e suite against a freshly cast SigNoz, tearing it down afterwards.
	@echo "🧪 Running e2e suite..."
	@cd tests && uv sync && uv run pytest --basetemp=./tmp/ e2e/tests $(E2E_FLAGS)

# Tests marked serial run alone afterwards. Both passes always run, and either one can fail the target.
# pytest exits 5 when E2E_FLAGS leaves a pass without tests, which fails only if both passes are empty.
test-e2e-reuse: export E2E_SKIP_IMAGE_BUILD := 1
test-e2e-reuse: ## Runs the e2e suite in parallel, reusing the cached SigNoz environment.
	@echo "🧪 Running e2e suite (--reuse)..."
	@$(E2E_IMAGE_BUILD)
	@cd tests && uv sync && { \
		uv run pytest --basetemp=./tmp/ --reuse -n $(E2E_WORKERS) -m "not serial" --durations=10 e2e/tests $(E2E_FLAGS); parallel=$$?; \
		uv run pytest --basetemp=./tmp/ --reuse -m serial e2e/tests $(E2E_FLAGS); serial=$$?; \
		case $$parallel in 5) exit $$serial;; 0) [ $$serial -eq 5 ] || exit $$serial;; *) exit $$parallel;; esac; }

setup-e2e-env: ## Brings the e2e environment up and keeps it for --reuse runs.
	@echo "🚀 Setting up the e2e environment..."
	@# Build the server image while SigNoz starts; the fixture's own build then reuses it and reports any failure.
	@$(E2E_IMAGE_BUILD) >/dev/null 2>&1 & \
	(cd tests && uv sync && uv run pytest --basetemp=./tmp/ --reuse e2e/bootstrap/setup.py::test_setup $(E2E_FLAGS)); \
	status=$$?; wait; exit $$status

cleanup-test-e2e: ## Tears down the cached e2e environment.
	@echo "🧹 Tearing down the e2e environment..."
	@cd tests && uv sync && uv run pytest --basetemp=./tmp/ --teardown e2e/bootstrap/setup.py::test_teardown $(E2E_FLAGS)

docs-index:
	@echo "📚 Rebuilding embedded SigNoz docs corpus (fail-loud if signoz.io/docs/sitemap.md is unreachable)..."
	@go run ./cmd/build-docs-index
	@echo "✅ corpus.gob.gz + corpus.manifest.json regenerated. Diff the manifest and commit both files."

##@ MCP Apps views and hosted pages

# The assets in $(APPS_ASSETS) are built from $(APPS_DIR) and embedded in the server binary.
APPS_DIR := mcp-apps
APPS_ASSETS := internal/mcpapps/assets internal/connectui/assets

.PHONY: apps apps-install check-apps check-apps-browser

# Rebuilds the views. Run after changing anything under $(APPS_DIR), and commit the result with it.
apps: apps-install
	@npm --prefix $(APPS_DIR) run --silent build
	@echo "✅ Pages rebuilt in $(APPS_ASSETS). Commit them with the source change."

##@ Generated SigNoz API client

# To refresh the generated client, pin the release commit and run `make gen`.
# Pre-release refreshes the e2e backend separately with `make e2e-update`.
SKAFF_VERSION ?= v0.0.9
SIGNOZ_SPEC_REF ?= ad015a7246f14d888c83111fb81097e2b22359a4
SIGNOZ_SPEC_URL := https://raw.githubusercontent.com/SigNoz/signoz/$(SIGNOZ_SPEC_REF)/docs/api/openapi.yml
SKAFF := bin/skaff-$(SKAFF_VERSION)
APICLIENT_DIR := internal/apiclient
APITYPES_DIR := $(APICLIENT_DIR)/apitypes
SPECGEN := uv run --with pyyaml python -I tools/specgen/specgen.py

.PHONY: gen gen-client gen-spec gen-check

# SigNoz/skaff is private: downloading it needs a gh login that can read the repo.
$(SKAFF):
	@echo ">> Downloading skaff $(SKAFF_VERSION)"
	@mkdir -p bin
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	asset=skaff_$$(go env GOOS)_$$(go env GOARCH) && \
	gh release download $(SKAFF_VERSION) --repo SigNoz/skaff --pattern "$$asset.tar.gz" --dir "$$tmp" && \
	tar -xzf "$$tmp/$$asset.tar.gz" -C "$$tmp" && \
	mv "$$tmp/$$asset/bin/skaff" $@ && chmod +x $@

# Everything derived from the pinned SigNoz spec: the API client (skaff), the dashboard
# input schemas, and the examples resources (tools/specgen). apitypes takes several minutes,
# so this runs per spec or skaff bump, not in `make ci`.
gen: gen-client gen-spec
	@echo "✅ Generated the client, schemas, and examples from SigNoz $(SIGNOZ_SPEC_REF). Commit them with skaff.yml and the version pins."

# skaff names a type file after the type, so a type ending in "Test" (SpanMapperTest) lands in a
# *_test.go file that go build skips; the loop renames those files.
gen-client: $(SKAFF)
	@echo ">> Generating the SigNoz API client from SigNoz $(SIGNOZ_SPEC_REF)"
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	curl -sSfL $(SIGNOZ_SPEC_URL) -o "$$tmp/openapi.yml" && \
	rm -rf $(APITYPES_DIR) $(APICLIENT_DIR)/zz_generated_client.go && \
	$(SKAFF) apitypes --openapi "$$tmp/openapi.yml" --config skaff.yml --output $(APITYPES_DIR) --package apitypes && \
	for f in $(APITYPES_DIR)/*_test.go; do if [ -e "$$f" ]; then mv "$$f" "$${f%_test.go}_test_type.go" || exit 1; fi; done && \
	$(SKAFF) client --openapi "$$tmp/openapi.yml" --config skaff.yml \
		--output $(APICLIENT_DIR)/zz_generated_client.go --package apiclient \
		--apitypes-import github.com/SigNoz/signoz-mcp-server/$(APITYPES_DIR)

# Needs no skaff or gh login: regenerates the dashboard schemas and the examples resources.
gen-spec:
	@echo ">> Generating the dashboard schemas and examples resources from SigNoz $(SIGNOZ_SPEC_REF)"
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	curl -sSfL $(SIGNOZ_SPEC_URL) -o "$$tmp/openapi.yml" && \
	$(SPECGEN) --openapi "$$tmp/openapi.yml" --repo-root .

# Fails when a committed generated file differs from a fresh generation (hand edits or stale output).
GENERATED_PATHS := $(APICLIENT_DIR) internal/handler/tools/schemas pkg/alert/examples.generated.md \
	pkg/views/examples.generated.md pkg/dashboard/examples.generated.md \
	pkg/notificationchannel/examples.generated.md pkg/querybuilder/examples.generated.md
gen-check: gen
	@git diff --exit-code -- $(GENERATED_PATHS) && \
	untracked=$$(git ls-files -o --exclude-standard -- $(GENERATED_PATHS)) && \
	if [ -n "$$untracked" ]; then printf '%s\n' "$$untracked"; echo "Generated files are not committed."; exit 1; fi

.PHONY: bundle
bundle:
	@echo "🚀 Building SigNoz Claude MCP extension..."
	@mkdir -p bundle/server
	@GOOS=darwin GOARCH=arm64 go build -o bundle/server/signoz-mcp-server ./cmd/server/
	@GOOS=windows GOARCH=amd64 go build -o bundle/server/signoz-mcp-server.exe ./cmd/server/
	@# MCPB rejects our resource inventory. Desktop discovers it via resources/list.
	@node -e 'const {resources, ...manifest} = require("./manifest.json"); console.log(JSON.stringify(manifest, null, 2))' > bundle/manifest.json
	@cp ./assets/signoz_icon.png bundle/
	@echo "🧩 Packing MCP bundle..."
	cd bundle && npx --yes @anthropic-ai/mcpb@2.1.2 pack
