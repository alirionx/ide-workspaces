# Maintenance: keeping dependencies current

ide-workspaces pins every version it builds with or installs. Updates are a deliberate step,
before every release and otherwise on demand, with local scripts; there is no update bot
([ADR-0016](adr/0016-dependency-updates-with-local-scripts.md)).

## Where versions live

| What | Where | How to change |
| --- | --- | --- |
| Cluster prerequisites, kind, code-server, build and scan tools | [versions.yaml](../versions.yaml) | Edit `version` and `verified`, check the `note`; scripts read it through `hack/version.sh` |
| Go and Go modules | `go.mod` (`go`, `toolchain`) | `make deps-update` (patch), `go get <module>@<version>` (minor, major), then `go mod tidy` |
| Go build image | `Dockerfile` (`GO_IMAGE`) | Together with the `toolchain` line of `go.mod` |
| npm packages, Node, pnpm | `web/package.json`, `web/pnpm-lock.yaml` | `make deps-update` (within ranges), `cd web && pnpm up --latest <package>` (major); never by hand in the lockfile |
| Base images | `Dockerfile`, `images/devbox-base/Dockerfile` (`ARG` lines) | Edit |
| GitHub Actions | `.github/workflows/*.yml` | Edit digest and version comment together |
| The chart and app version | `charts/ide-workspaces/Chart.yaml` | Only for a release |

## 1. Find newer versions and known vulnerabilities

```bash
make versions-report   # Renovate in Docker, read-only; writes docs/versions-report.md
make vulncheck         # govulncheck and pnpm audit --prod
make docker-build docker-build-devbox docker-build-dockerd image-scan   # Trivy over the four images
```

- `make versions-report` uses your `gh` login for GitHub lookups if there is one. Updates released
  less than three days ago are marked in the report; wait for them.
- `make image-scan` fails only for HIGH or CRITICAL findings that have a fixed version. Findings
  in `usr/lib/code-server` belong to code-server's bundle and go away only with a newer
  code-server.

## 2. Decide

| Kind of update | Risk | What it needs |
| --- | --- | --- |
| Patch of Go modules, npm packages, Actions, base images | low | tests (step 4) |
| Minor of npm and Go modules | low to medium | tests; read the changelog for anything with an API we use |
| `k8s.io/*`, controller-runtime, Gateway API | medium | move together: controller-runtime names the `k8s.io/*` minor it supports; envtest follows them; check the CRDs and generated files |
| Envoy Gateway, cert-manager, code-server, kind | medium | the upstream release notes; verify fields and flags against the new version ("Verify, don't guess" in [CLAUDE.md](../CLAUDE.md)) and update `verified` and `note` in `versions.yaml` |
| Any major, a new Kubernetes minor | high | the upstream upgrade guide, a plan, possibly an ADR |

Couplings to keep:

- Renovate caps in [renovate.json](../renovate.json): `typescript` below 6.1 (ADR-0006), Vuetify
  below 5. `dompurify` is overridden in `web/pnpm-workspace.yaml` until `monaco-editor` ships a
  fixed version; drop the override then.
- `go.mod`'s `toolchain` and `GO_IMAGE` in the `Dockerfile` name the same Go version.
- `sigs.k8s.io/gateway-api` in `go.mod` stays on the Gateway API minor of the pinned Envoy Gateway
  (see its `note` in `versions.yaml`); the CRDs in the cluster come from Envoy Gateway, not from us.
- A new code-server version changes the workspace image: check `--auth none`, `--bind-addr`,
  `/healthz` and the settings the image seeds (the `note` in `versions.yaml`), and run
  `make test-image-editor` for the extensions and settings of images (ADR-0023).
- `mise` in `versions.yaml` installs the command-line tools of images (ADR-0030). Change the version
  and both checksums (`SHASUMS256.txt` of the release) together, then run `make tools-list` and
  `make test-image-tools` and look through the diff of `tools.json`: a tool that disappeared can no
  longer be saved in an image. New versions of the tools themselves need no change here. The build
  workflow in linked repositories follows with the next image that is saved.

## 3. Change

- `make deps-update` for Go patch and npm in-range updates.
- Or `/webapp-deps update` in Claude Code (`.webapp-deps.yaml`): patches of the Go modules, the SPA and
  `Dockerfile` in tested groups, one commit each, and a question for every larger step. It leaves
  out `versions.yaml`, GitHub Actions and `images/`.
- Everything else by hand, as in the table above.

## 4. Verify

```bash
make manifests generate check-generated lint test
make kind-up s3-up kind-deploy test-e2e        # for runtime dependencies, images and the chart
```

## 5. Finish

- Run `make versions-report` again and commit the report with the change.
- Write an ADR if an update changes behaviour or needs a workaround.

## Before every release

1. Steps 1 and 2: decide on every newer version and every known vulnerability, so no release goes
   out with known outdated or vulnerable dependencies; record exceptions in the release notes.
2. `make secrets-scan`.
3. Commit `docs/versions-report.md`.
