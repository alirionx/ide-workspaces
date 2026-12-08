#!/usr/bin/env bash
# Writes docs/versions-report.md (`make versions-report`): newer versions for versions.yaml, Go
# modules, npm packages, base images and GitHub Actions (ADR-0016). Renovate runs locally in a
# pinned container, only looks up versions and sees the repository read-only; it opens no pull
# requests and changes nothing else.
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require docker go

renovate="$(version tools.renovate)"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
chmod 777 "${work}" # Renovate runs as an unprivileged user in the container.

# GitHub lookups need a token against rate limits: the local gh login, for this run only.
if command -v gh >/dev/null && GITHUB_COM_TOKEN="$(gh auth token 2>/dev/null)"; then
  export GITHUB_COM_TOKEN
else
  echo "No gh login: GitHub lookups are rate-limited (run 'gh auth login')." >&2
  unset GITHUB_COM_TOKEN
fi

log "Looking up versions with Renovate ${renovate} (a minute or two)"
docker run --rm \
  -v "${ROOT_DIR}:/usr/src/app:ro" -v "${work}:/out" -w /usr/src/app \
  ${GITHUB_COM_TOKEN:+-e GITHUB_COM_TOKEN} -e LOG_LEVEL=warn \
  "renovate/renovate:${renovate}" --platform=local \
  --enabled-managers=custom.jsonata,gomod,npm,dockerfile,github-actions \
  --report-type=file --report-path=/out/report.json >"${work}/renovate.log" 2>&1 || {
  cat "${work}/renovate.log" >&2
  die "Renovate failed"
}

cd "${ROOT_DIR}"
go run ./hack/versions-report "${work}/report.json" "${renovate}" docs/versions-report.md
log "Wrote docs/versions-report.md"
