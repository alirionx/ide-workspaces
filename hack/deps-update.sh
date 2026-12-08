#!/usr/bin/env bash
# Updates Go modules and npm packages within safe bounds (`make deps-update`, ADR-0016):
#   Go:  patch updates of the direct requirements with a release version (go get <module>@patch);
#        indirect modules follow what those require, so modules with pseudo-versions such as
#        k8s.io/kube-openapi never jump ahead of the Kubernetes libraries. Minor and major updates
#        are single decisions from docs/versions-report.md: go get <module>@<version>.
#   npm: pnpm up within the ranges of web/package.json (minor and patch for ^, patch for ~);
#        pnpm-workspace.yaml holds back releases younger than three days.
# versions.yaml, Dockerfiles and GitHub Actions are changed by hand (docs/maintenance.md).
# Run `make lint test` and the end-to-end test afterwards, then `make versions-report`.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require go pnpm
cd "${ROOT_DIR}"

log "Go modules: patch updates of the direct requirements"
mapfile -t modules < <(go list -m -f '{{if not (or .Main .Indirect)}}{{.Path}} {{.Version}}{{end}}' all |
  awk 'NF == 2 && $2 !~ /^v0\.0\.0-/ { print $1 "@patch" }')
go get "${modules[@]}"
go mod tidy

log "npm packages: updates within the ranges of web/package.json"
(cd web && pnpm up)

log "Changed files"
git status --short -- go.mod go.sum web/package.json web/pnpm-lock.yaml
