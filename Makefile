# https://clarkgrubb.com/makefile-style-guide
MAKEFLAGS += --warn-undefined-variables
SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := pre-pr
.DELETE_ON_ERROR:
.SUFFIXES:

lint_modfile=modfiles/golangci-lint/go.mod
vuln_modfile=modfiles/govulncheck/go.mod
gitleaks_modfile=modfiles/gitleaks/go.mod

VERSION ?=
ENFORCE ?=

.PHONY: pre-pr
pre-pr: \
	tidy \
	fix \
	fmt \
	lint \
	test-unit \
	test-cloud \
	vuln \
	vuln-gitleaks \
	secrets \
	shellcheck \
	test-shell \
	test-scripts

.PHONY: agent
agent:
	@mkdir -p vm/agent
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
		-trimpath \
		-buildvcs=false \
		-o vm/agent/xena-agent \
		./cmd/xena-agent

.PHONY: vm-snapshot
vm-snapshot: NAME ?= $(shell date +%Y%m%d-%H%M)
vm-snapshot: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm snapshot $(NAME)

.PHONY: vm-restore
vm-restore: agent
	$(if $(filter command line,$(origin NAME)),,$(error vm-restore needs NAME=snapshot-name))
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm restore $(NAME)

.PHONY: vm
vm: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm build

.PHONY: vm-rebuild
vm-rebuild: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm rebuild

.PHONY: vm-up
vm-up: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm up

.PHONY: vm-scratch
vm-scratch: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm scratch build

.PHONY: vm-scratch-destroy
vm-scratch-destroy: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm scratch destroy

.PHONY: vm-provision
vm-provision: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm provision

.PHONY: bump-claude
bump-claude:
	./scripts/bump.sh claude

.PHONY: bump-dotclaude
bump-dotclaude:
	./scripts/bump.sh dotclaude

.PHONY: vm-update
vm-update: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm update

.PHONY: vm-instructions
vm-instructions: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm instructions $(COMMIT)

.PHONY: vm-ssh
vm-ssh: CMD ?=
vm-ssh: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm ssh $(if $(CMD),-- $(CMD),)

.PHONY: vm-logs
vm-logs: agent
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm logs

.PHONY: vm-copy
vm-copy: DEST ?=
vm-copy: agent
	$(if $(filter command line,$(origin SRC)),,$(error vm-copy needs SRC=path))
	XENA_REPO_CONFIG_DIR=$(CURDIR)/config go run ./cmd/xena vm copy $(SRC) $(DEST)

.PHONY: tidy
tidy:
	@go mod tidy

.PHONY: fix
fix: agent
	@go fix ./...

.PHONY: fmt
fmt:
	@go tool -modfile=$(lint_modfile) golangci-lint fmt --config .golangci.yaml

.PHONY: lint
lint: tidy agent
	@go tool -modfile=$(lint_modfile) golangci-lint run --config .golangci.yaml

.PHONY: lint-version
lint-version:
	@go tool -modfile=$(lint_modfile) golangci-lint --version

.PHONY: test-unit
test-unit: tidy agent
	@go test -v -count=1 -race ./...

.PHONY: test-cloud
test-cloud:
	@python3 -B -m unittest discover \
		-s deploy/cloud/gcp-billing-cap \
		-p 'test_*.py'
	@python3 -B -m unittest discover \
		-s deploy/cloud \
		-p 'test_*.py'

.PHONY: vuln
vuln: tidy agent
	@go tool -modfile=$(vuln_modfile) govulncheck ./...

.PHONY: vuln-gitleaks
vuln-gitleaks:
	@go tool -modfile=$(vuln_modfile) govulncheck \
		-C modfiles/gitleaks \
		github.com/zricethezav/gitleaks/v8

.PHONY: secrets
secrets:
	@go tool -modfile=$(gitleaks_modfile) gitleaks git \
		--redact \
		--no-banner \
		.

.PHONY: shellcheck
shellcheck:
	@git ls-files -z \
		'*.sh' \
		vm/cloud-init/files/gh \
		vm/cloud-init/files/motd-rebuild \
		| xargs -0 -r shellcheck -x

.PHONY: test-shell
test-shell:
	@deploy/desktop/harden_test.sh

.PHONY: test-scripts
test-scripts:
	@./scripts/install_test.sh
	@./scripts/bump_test.sh
	@./scripts/try_test.sh
	@./scripts/trace_exercise_test.sh
	@./scripts/trace_report_test.sh

.PHONY: try
try: agent
	./scripts/try.sh

.PHONY: try-down
try-down:
	./scripts/try.sh down

.PHONY: install
install:
	./scripts/install.sh install $(VERSION)

.PHONY: trace
trace:
	@since=$$(date '+%Y-%m-%d %H:%M:%S'); \
	./scripts/install.sh trace $(if $(ENFORCE),enforce,); \
	./scripts/trace_exercise.sh || echo "exercise stopped early, the report covers what ran"; \
	echo "trace report since $$since:"; \
	./scripts/trace_report.sh "$$since"; \
	echo "run make trace-end to reinstall the latest signed release"

.PHONY: trace-end
trace-end:
	./scripts/install.sh trace-end

.PHONY: release-major
release-major:
	./scripts/release.sh major

.PHONY: release-minor
release-minor:
	./scripts/release.sh minor

.PHONY: release-patch
release-patch:
	./scripts/release.sh patch

.PHONY: rollback
rollback:
	$(if $(filter command line,$(origin VERSION)),,$(error rollback needs VERSION=vX.Y.Z))
	./scripts/install.sh install $(VERSION)

.PHONY: uninstall
uninstall:
	./scripts/uninstall.sh
