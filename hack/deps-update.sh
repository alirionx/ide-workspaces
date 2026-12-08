#!/usr/bin/env bash
# Updates Go modules and npm packages within safe bounds (`make deps-update`, ADR-0016):
#   Go:  patch updates of all modules (go get -u=patch), then go mod tidy. Minor and major updates
#        are single decisions from docs/versions-report.md: go get <module>@<version>.
#   npm: pnpm up within the ranges of web/package.json (minor and patch for ^, patch for ~);
#        pnpm-workspace.yaml holds back releases younger than three days.
# versions.yaml, Dockerfiles and GitHub Actions are changed by hand (docs/maintenance.md).
# Run `make lint test` and the end-to-end test afterwards, then `make versions-report`.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require go pnpm
cd "${ROOT_DIR}"

log "Go modules: patch updates"
go get -u=patch ./...
go mod tidy

log "npm packages: updates within the ranges of web/package.json"
(cd web && pnpm up)

log "Changed files"
git status --short -- go.mod go.sum web/package.json web/pnpm-lock.yaml
