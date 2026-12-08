# ADR-0016: Dependency updates with local scripts instead of the Renovate app

- Status: accepted
- Date: 2026-12-08
- Pack: FP-6
- Refines: NF-06, FP0-F-10

## Context

NF-06 asked to keep dependencies current with Renovate. The repository had a `renovate.json`, but
the Renovate GitHub App was never enabled. The user does not want to depend on the hosted app
(decision of 2026-12-08). The sibling project capi-navigator runs Renovate locally instead, as a
read-only lookup that writes a report.

## Decision

Dependencies are updated deliberately, before every release and otherwise on demand, with local
scripts (`docs/maintenance.md`):

- `make versions-report` runs Renovate in a container pinned in `versions.yaml` (`tools.renovate`)
  with `--platform=local` and the repository mounted read-only. It only looks up versions, for
  `versions.yaml`, Go modules, npm packages, base images and GitHub Actions, and writes
  `docs/versions-report.md`. `renovate.json` stays as its configuration (custom manager for
  `versions.yaml`, version caps, minimum release age of three days). No app, no pull requests.
- `make deps-update` applies Go patch updates and npm updates within the ranges of
  `web/package.json`. Minor and major Go updates, `versions.yaml`, Dockerfiles and Actions are
  changed by hand, one decision at a time.
- `make vulncheck` (govulncheck, `pnpm audit --prod`) and `make image-scan` (Trivy over the locally
  built images) find known vulnerabilities. Both run locally only, not in CI (decision of
  2026-12-08). Tool versions are pinned in `versions.yaml`.
- pnpm installs no release younger than three days (`minimumReleaseAge` in
  `web/pnpm-workspace.yaml`), matching `renovate.json`.
- The devbox image runs `apt-get upgrade` at build time, so Debian security fixes arrive with every
  image build.

## Consequences

- Nobody is told about new versions automatically: the report must be run before every release
  (release checklist in `docs/maintenance.md`).
- Updates never arrive as unreviewed pull requests; each one is tested with `make lint test` and
  the end-to-end test.
- Vulnerabilities inside code-server's own bundle can only be fixed by a newer code-server release.
