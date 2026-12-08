#!/usr/bin/env bash
# Known vulnerabilities in the Go and npm dependencies (`make vulncheck`, ADR-0016): govulncheck
# reports only vulnerable code the binaries can reach; pnpm audit covers the SPA's production
# dependencies. Exit code 1 if either finds something.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require go pnpm
cd "${ROOT_DIR}"

status=0
log "govulncheck $(version tools.govulncheck)"
go run "golang.org/x/vuln/cmd/govulncheck@$(version tools.govulncheck)" ./... || status=1
log "pnpm audit (production dependencies of the SPA)"
(cd web && pnpm audit --prod) || status=1
exit "${status}"
