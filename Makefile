# ide-workspaces – build, test and local development (FP0-F-05).
# Run `make help` for the list of targets.

# Images; the tag defaults to the Git version, e.g. v0.1.0 or v0.1.0-3-gabc1234-dirty.
REGISTRY ?= ghcr.io/alirionx
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
IMG_OPERATOR ?= $(REGISTRY)/ide-workspaces-operator:$(VERSION)
IMG_WEBUI ?= $(REGISTRY)/ide-workspaces-webui:$(VERSION)
IMG_DEVBOX ?= $(REGISTRY)/ide-workspaces-devbox-base:$(VERSION)
IMG_DOCKERD ?= $(REGISTRY)/ide-workspaces-dockerd:$(VERSION)

YEAR ?= $(shell date +%Y)
CONTAINER_TOOL ?= docker
KIND_CLUSTER ?= ide-workspaces
# The end-to-end test creates and removes its own users in this cluster only.
E2E_KUBECONFIG ?= $(CURDIR)/.kube/kind-ide-workspaces.kubeconfig

LDFLAGS := -s -w \
	-X github.com/alirionx/ide-workspaces/internal/version.Version=$(VERSION) \
	-X github.com/alirionx/ide-workspaces/internal/version.Commit=$(COMMIT)

SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

##@ General

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate CRDs and the operator's RBAC rules, and copy them into the Helm chart.
	"$(CONTROLLER_GEN)" rbac:roleName=ide-workspaces-operator crd paths="./..." \
		output:crd:artifacts:config=config/crd/bases output:rbac:artifacts:config=config/rbac
	hack/sync-chart.sh

.PHONY: generate
generate: controller-gen ## Generate DeepCopy methods.
	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./..."

.PHONY: fmt
fmt: ## Run go fmt.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet.
	go vet ./...

.PHONY: test
test: test-go test-web ## Run all unit tests (Go incl. envtest, Vitest).

.PHONY: test-go
test-go: manifests generate fmt vet setup-envtest ## Run the Go tests, including envtest.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" \
		go test ./... -coverprofile cover.out

.PHONY: test-web
test-web: web-install ## Run the frontend tests (Vitest).
	cd web && pnpm test

.PHONY: test-e2e
test-e2e: web-install ## Run the Playwright end-to-end test against the kind cluster (after kind-deploy).
	go build -o bin/e2e-users ./hack/e2e-users
	cd web && KUBECONFIG=$(E2E_KUBECONFIG) pnpm exec playwright install chromium && \
		KUBECONFIG=$(E2E_KUBECONFIG) pnpm test:e2e

.PHONY: test-image-editor
test-image-editor: web-install ## Check VS Code extensions and settings in images with a running code-server (needs Docker and Open VSX).
	cd web && pnpm exec playwright install chromium
	hack/editor-test/run.sh

.PHONY: test-image-tools
test-image-tools: ## Check command-line tools in images (needs Docker, GitHub and the publishers of the tools).
	hack/tools-test/run.sh

.PHONY: tools-list
tools-list: ## Write the list of command-line tools for the mise version in versions.yaml.
	hack/tools-list.sh

.PHONY: lint
lint: lint-go lint-web lint-helm ## Run all linters.

.PHONY: lint-go
lint-go: golangci-lint ## Run golangci-lint.
	"$(GOLANGCI_LINT)" run

.PHONY: lint-go-fix
lint-go-fix: golangci-lint ## Run golangci-lint and apply fixes.
	"$(GOLANGCI_LINT)" run --fix

.PHONY: lint-web
lint-web: web-install ## Run ESLint, Prettier and vue-tsc on the SPA.
	cd web && pnpm lint && pnpm typecheck

.PHONY: lint-helm
lint-helm: ## Run helm lint on the chart (kind values and a Let's Encrypt setup).
	helm lint --strict charts/ide-workspaces -f hack/kind/values.yaml
	helm lint --strict charts/ide-workspaces -f charts/ide-workspaces/ci/letsencrypt-values.yaml

.PHONY: check-generated
check-generated: manifests generate ## Fail if generated files are not committed (CI).
	@git diff --exit-code -- api config charts || { \
		echo "Generated files are out of date: run 'make manifests generate' and commit the result."; exit 1; }

.PHONY: secrets-scan
secrets-scan: ## Scan the Git history and the working tree for secrets with gitleaks (Docker).
	hack/secrets-scan.sh

.PHONY: versions-report
versions-report: ## Write docs/versions-report.md: newer versions of all dependencies (Renovate in Docker, read-only).
	hack/versions-report.sh

.PHONY: deps-update
deps-update: ## Update Go modules (patch) and npm packages (within their ranges); then run lint, test, e2e.
	hack/deps-update.sh

.PHONY: vulncheck
vulncheck: ## Check Go and npm dependencies for known vulnerabilities (govulncheck, pnpm audit).
	hack/vulncheck.sh

.PHONY: image-scan
image-scan: ## Scan the locally built images for known vulnerabilities (Trivy in Docker).
	hack/image-scan.sh $(IMG_OPERATOR) $(IMG_WEBUI) $(IMG_DEVBOX) $(IMG_DOCKERD)

##@ Build

.PHONY: web-install
web-install: ## Install the SPA's dependencies.
	cd web && pnpm install --frozen-lockfile

.PHONY: web
web: web-install ## Build the SPA into web/dist (embedded into the web UI binary).
	cd web && pnpm build

.PHONY: build
build: web manifests generate fmt vet ## Build both binaries with the SPA embedded.
	go build -ldflags "$(LDFLAGS)" -o bin/operator ./cmd/operator
	go build -ldflags "$(LDFLAGS)" -o bin/webui ./cmd/webui

.PHONY: run-operator
run-operator: manifests generate ## Run the operator against the current kubeconfig.
	go run ./cmd/operator --zap-devel

.PHONY: run-webui
run-webui: ## Run the web UI on :8080 (start `cd web && pnpm dev` for the SPA with hot reload on :5173).
	go run -ldflags "$(LDFLAGS)" ./cmd/webui

.PHONY: docker-build
docker-build: ## Build the operator and web UI images.
	$(CONTAINER_TOOL) build --target operator --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t $(IMG_OPERATOR) .
	$(CONTAINER_TOOL) build --target webui --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t $(IMG_WEBUI) .

.PHONY: docker-push
docker-push: ## Push the operator and web UI images.
	$(CONTAINER_TOOL) push $(IMG_OPERATOR)
	$(CONTAINER_TOOL) push $(IMG_WEBUI)

.PHONY: docker-build-devbox
docker-build-devbox: ## Build the base workspace image (images/devbox-base).
	$(CONTAINER_TOOL) build --build-arg CODE_SERVER_VERSION=$$(hack/version.sh workspace.code-server | sed 's/^v//') \
		-t $(IMG_DEVBOX) images/devbox-base

.PHONY: docker-build-dockerd
docker-build-dockerd: ## Build the Docker sidecar image of workspaces with Docker (images/dockerd).
	$(CONTAINER_TOOL) build -t $(IMG_DOCKERD) images/dockerd

##@ Local cluster
# The kind targets use their own kubeconfig: export KUBECONFIG=.kube/kind-ide-workspaces.kubeconfig

.PHONY: kind-up
kind-up: ## Create the local kind cluster with Envoy Gateway and cert-manager.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/up.sh

.PHONY: kind-down
kind-down: ## Delete the local kind cluster.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/down.sh

.PHONY: kind-deploy
kind-deploy: docker-build docker-build-devbox docker-build-dockerd ## Build all images, load them into kind and install the chart.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/deploy.sh $(IMG_OPERATOR) $(IMG_WEBUI) $(IMG_DEVBOX) $(IMG_DOCKERD)

.PHONY: dex-up
dex-up: ## Install Dex with test users in kind and switch the web UI to OIDC sign-in.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/dex.sh

.PHONY: dex-provider
dex-provider: ## Install Dex with test users in kind without switching the web UI, to set it up on the Settings page (FP-17).
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/dex.sh --provider-only

.PHONY: gitea-up
gitea-up: ## Start a local Gitea with Actions and a runner next to kind, with a test repository and tokens.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/gitea.sh

.PHONY: gitea-down
gitea-down: ## Remove the local Gitea, its runner and their data.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/gitea-down.sh

.PHONY: s3-up
s3-up: ## Start a local S3 server next to kind for backups (FP14-F-14).
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/s3.sh

.PHONY: s3-down
s3-down: ## Remove the local S3 server and the backups in it.
	KIND_CLUSTER=$(KIND_CLUSTER) hack/kind/s3-down.sh

.PHONY: install
install: manifests ## Apply the CRDs to the current cluster.
	@if compgen -G "config/crd/bases/*.yaml" >/dev/null; then kubectl apply --server-side -f config/crd/bases; \
	else echo "No CRDs to install."; fi

.PHONY: uninstall
uninstall: manifests ## Delete the CRDs (and all custom resources) from the current cluster.
	@if compgen -G "config/crd/bases/*.yaml" >/dev/null; then kubectl delete --ignore-not-found -f config/crd/bases; \
	else echo "No CRDs to delete."; fi

##@ Dependencies

LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint

# Tool versions come from versions.yaml (NF-24); setup-envtest and the envtest Kubernetes version
# follow controller-runtime and k8s.io/api in go.mod.
CONTROLLER_TOOLS_VERSION ?= $(shell hack/version.sh tools.controller-tools)
GOLANGCI_LINT_VERSION ?= $(shell hack/version.sh tools.golangci-lint)
ENVTEST_VERSION ?= $(shell go list -m -f '{{.Version}}' sigs.k8s.io/controller-runtime)
ENVTEST_K8S_VERSION ?= $(shell go list -m -f '{{.Version}}' k8s.io/api | sed -E 's/^v?[0-9]+\.([0-9]+).*/1.\1/')

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: envtest ## Download the envtest binaries (API server, etcd) locally if necessary.
	@"$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path >/dev/null

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

# go-install-tool installs a Go tool at a fixed version into ./bin, as a versioned binary with a symlink.
# $1 - target path with name of binary, $2 - package, $3 - version
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOBIN="$(LOCALBIN)" go install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef
