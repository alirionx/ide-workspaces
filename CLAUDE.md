# CLAUDE.md – ide-workspaces

This file tells Claude Code how to work in this repository. Read it fully before every session.

## What this project is

**ide-workspaces** is a lightweight, self-hosted alternative to Coder on Kubernetes: one `Workspace` custom resource equals exactly one browser-based development environment (code-server with terminal) with its own persistent home. A web UI manages users and workspaces. Kubernetes resources only, no database, no provisioner of its own.

## Source of truth

- **Requirements:** `docs/requirements.md` – the full specification (feature packs FP-0 to FP-6 for release 0.1.0, outlook FP-7 onwards, non-functional requirements, decisions, open questions). Always follow it, and keep it current.
- **Architecture decisions:** `docs/adr/` – one short ADR per decision that refines or deviates from the requirements.
- **Concept draft:** `docs/rough-concept.md` – background only; `docs/requirements.md` wins where they differ.
- If this file and `docs/requirements.md` disagree, `docs/requirements.md` wins. Point out the conflict instead of guessing.

## Working agreements with the user

- Talk to the user in **German**, including selection forms (question, options and descriptions). Everything in the repository (code, comments, docs, ADRs, commit messages, UI texts) is in **English**.
- **Claude commits, the user pushes** (four-eyes principle). Never run `git push`.
- Open questions that need the user's decision are asked as **selection forms** (AskUserQuestion), always with one option marked **(Empfohlen)** first. Record the answer in `docs/requirements.md` (section 8) and, where it refines a requirement, as an ADR.

## How to work: one feature pack at a time

1. Find the current feature pack in the status table below. Never start the next pack before the current one is done.
2. Before starting a pack, read sections 4 and 5 of `docs/requirements.md` and the pack's own section.
3. Make a short plan for the pack and confirm it with the user before writing larger amounts of code.
4. Implement in small, reviewable commits. Write tests alongside the code; for builders, write the golden-file test first.
5. A pack is done only when all MUST acceptance criteria are met and `make lint test` passes.
6. Tick the acceptance criteria in `docs/requirements.md`, update the status table below, and summarize what was done and what was deferred.

### Feature pack status

| Pack | Content | Status |
| --- | --- | --- |
| FP-0 | Project scaffold | done |
| FP-1 | Custom resources and validation | done |
| FP-2 | Operator core and base image | done |
| FP-3 | Gateway, TLS and network isolation | done |
| FP-4 | Users and authentication | done |
| FP-5 | Workspace UI and API | done |
| FP-6 | Release 0.1.0: Helm chart, end-to-end tests, install guide | done |
| FP-8 | Administration in the UI (ADR-0017) | done |
| FP-11 | Image management, stage 1 (ADR-0019) | done |
| FP-12 | Developer extras: Docker inside workspaces, dotfiles, devcontainer.json import (ADR-0020) | done |
| FP-13 | Private Git repositories: Git credentials per user (ADR-0021) | done |
| FP-14 | Backups of home volumes to S3 with restic (ADR-0022) | done |
| FP-16 | Editor extensions and settings in images (ADR-0023) | done |
| FP-10 | Port forwarding for dev servers (ADR-0024) | done |
| FP-7 | Idle shutdown (ADR-0025) | done |
| FP-9 | Limits per user and platform settings (ADR-0026, ADR-0027) | done |
| FP-17 | OIDC in the UI (ADR-0028) | done |
| FP-19 | Command-line tools in images (ADR-0030) | done |
| FP-18 | Feature search in the image dialog (ADR-0029) | done |

Release 0.1.0 = FP-0 to FP-6, release 0.2.0 = all other packs above. FP-15 (image components) was dropped (ADR-0029). Outlook in section 8 of the requirements.

## Architecture in short

```
Browser ──HTTPS──▶ Envoy Gateway ── app.<base domain> ──▶ Web UI (Go backend + embedded Vue SPA)
                        │                                     │ writes WorkspaceUser / Workspace CRs
                        │ *.<base domain>, extAuth → /authz   ▼
                        ▼                                   Operator (Go, controller-runtime)
               Workspace pod (code-server)  ◀── Namespace ws-<user>, NetworkPolicy,
               home on PVC                       PVC, Deployment, Service, HTTPRoute
```

- The backend writes only custom resources (and password Secrets in their own namespace, ADR-0014); the operator owns all other Kubernetes resources.
- One Go module with two binaries (`cmd/operator`, `cmd/webui`) sharing `api/v1alpha1`; the SPA lives in `web/` and is embedded via `go:embed`; one Helm chart in `charts/ide-workspaces`. Go module `github.com/alirionx/ide-workspaces`; repository github.com/alirionx/ide-workspaces (public).

## Tech stack

- Go, kubebuilder / controller-runtime, envtest.
- Backend: Go `net/http` ServeMux (no web framework), `coreos/go-oidc`, controller-runtime client and informers.
- Logging: `log/slog` JSON in the web UI, controller-runtime zap (JSON) in the operator.
- Frontend: Vue 3 (Composition API, `<script setup>`), Vite, TypeScript 6 strict (ADR-0006), Vuetify 4 with `@mdi/js` SVG icons, Pinia, Vue Router, Monaco Editor (read-only YAML), pnpm, Vitest, Playwright.
- Envoy Gateway (Gateway API), cert-manager, code-server.

Do not add new frameworks or large dependencies without asking. The goal is a lean stack.

## Hard rules

1. **No database.** All state lives in custom resources (`ide.appscape.xyz/v1alpha1`) and Secrets. The web UI is stateless and runs with several replicas.
2. **Clear ownership.** The backend writes only `WorkspaceUser`, `Workspace`, `WorkspaceTemplate` (from FP-8, not those of the chart, ADR-0017), `ImageRepository` (from FP-11), password Secrets, the token and pull Secrets of image repositories (ADR-0019) the users' Git credential Secrets (from FP-13, ADR-0021), `WorkspaceBackup` and the users' backup target Secrets (from FP-14, ADR-0022), `PlatformSettings` (from FP-9, ADR-0027), and the OIDC client Secret (from FP-17, ADR-0028); the operator creates and changes all child resources. The exceptions are the web UI deleting retained volumes (ADR-0005) and, from FP-7, the operator setting `spec.running: false` on idle workspaces (ADR-0025).
3. **Pure builders.** Child resources are built by pure functions in `internal/builder` (CR in, objects out), covered by golden-file tests. Reconcilers apply them with server-side apply (field manager `ide-operator`).
4. **Names come from `internal/naming` only.** Never format a namespace, host or resource name anywhere else.
5. **Authorization in the backend.** The user and the namespace always come from the session, never from the client. The single exception are the admin routes under `/api/admin/users/{owner}`, where the owner comes from the path only after the admin check (ADR-0017). Frontend hiding is only cosmetic.
6. **Host-only cookies.** Never set a cookie with a `Domain` attribute; app and workspace sessions follow ADR-0002.
7. **Workspaces stay locked down.** Workspace pods run as UID 1000 without privileges, capabilities or ServiceAccount token; code-server (`--auth none`) is reachable only through the Gateway with extAuth. The single exception is the rootless Docker sidecar of templates with Docker (ADR-0020): still UID 1000 and never privileged, but with seccomp and AppArmor unconfined, unmasked `/proc` and `/dev/net/tun`; the container `ide` itself never changes.
8. **Data safety.** Never delete a home volume without the explicit `delete-data` choice; never shrink storage.
9. **Configuration, not hard-coding.** Base domain, GatewayClass, StorageClass, OIDC settings and registries are Helm values or flags. From FP-9, `PlatformSettings` overrides the default limits, the blocked networks and the container defaults (ADR-0027), and from FP-17 the OIDC settings (ADR-0028).
10. **Secrets stay secret.** Password hashes, client secrets, session keys and tokens never appear in logs, API responses or the frontend. The single exception is the generated backup encryption password, returned once in the response that creates the backup target (ADR-0022).

## Verify, don't guess

Gateway API, Envoy Gateway, cert-manager, kubebuilder and code-server change between releases. Before generating their resources or flags, check the official documentation or CRDs of the pinned version, and record the verified versions in `versions.yaml` (with date and notes), never as a second copy in code. If a requirement turns out to be technically wrong for the current versions, stop, explain the issue and propose an ADR.

## Commands

```bash
make help                 # all targets
make manifests generate   # CRDs and RBAC (synced into the chart), DeepCopy code; never edit generated files
make lint                 # golangci-lint, ESLint, Prettier, vue-tsc, helm lint
make test                 # Go unit and envtest tests, Vitest
make check-generated      # fails if generated files are not committed (CI)
make build                # SPA and both binaries into bin/
make run-webui            # web UI on :8080; `cd web && pnpm dev` for the SPA with hot reload on :5173
make run-operator         # operator against the current kubeconfig
make docker-build         # operator and web UI images
make kind-up / kind-down  # local cluster: Envoy Gateway, cert-manager, local CA, CoreDNS rewrite
make kind-deploy          # build images, load them into kind, install the chart
make test-image-editor    # VS Code extensions and settings in images, in a running code-server (FP-16); with every new code-server version
make test-image-tools     # command-line tools in images (FP-19); with every new mise version, after make tools-list
make tools-list           # list of command-line tools for the mise version in versions.yaml
make test-e2e             # Playwright flows against kind (after kind-deploy); own e2e users only; E2E_OIDC=1 adds the OIDC flow
make dex-up               # Dex with test users at https://app.<base>/dex; switches the web UI to OIDC
make dex-provider         # the same Dex without the switch: set OIDC up on the Settings page (FP-17)
make gitea-up / gitea-down # local Gitea with Actions, runner, repo acme/images and tokens (Secret gitea-test)
make s3-up / s3-down      # local S3 server for backups (bucket and keys: Secret s3-test); before kind-deploy or after
make install              # apply the CRDs to the current cluster
make secrets-scan         # gitleaks over history and working tree; run before handing commits over
make versions-report      # newer versions of all dependencies (Renovate in Docker, read-only) -> docs/versions-report.md
make deps-update          # Go patch and npm in-range updates; the rest by hand (docs/maintenance.md, ADR-0016)
make vulncheck            # govulncheck and pnpm audit --prod
make image-scan           # Trivy over the locally built images (after docker-build docker-build-devbox docker-build-dockerd)
export KUBECONFIG=$PWD/.kube/kind-ide-workspaces.kubeconfig   # the kind cluster has its own kubeconfig
```

Local URLs: `https://app.ide-workspace.127.0.0.1.nip.io` and `https://<user>-<name>.ide-workspace.127.0.0.1.nip.io` (after `make kind-deploy`); trust `.kube/kind-ide-workspaces-ca.crt` in the browser. Pinned versions: `versions.yaml`, read with `hack/version.sh <group>.<entry>`.

The end-to-end test creates its own local users (label `ide.appscape.xyz/e2e`) with `hack/e2e-users` and removes only those, including their namespaces; `name:admin` or `name:image-maintainer` sets the role.

## Conventions

- Requirement IDs (e.g. `FP2-F-11`, `NF-14`) go into commit messages, test names and code comments where code implements a specific requirement.
- Conventional Commits with the pack as scope: `feat(fp2): retain home volumes on deletion (FP2-F-11)`.
- Every reconciler change gets an envtest; every API handler a table-driven unit test.
- UI texts are English only, without an i18n layer; every form field has short help text including its default value.
- Kubernetes API errors are translated into understandable messages; the original error stays expandable.

## Safety while working

- Use the local kind cluster by default. Do not create, change or delete resources in a real cluster, DNS zone or identity provider without asking the user first.
- Tests on kind must never remove what they did not create themselves.
- Never commit secrets, kubeconfigs, Cloudflare tokens or OIDC client secrets.

## Definition of done for every pack

- [ ] All MUST acceptance criteria of the pack are met and ticked in `docs/requirements.md`.
- [ ] `make lint test` passes.
- [ ] New builders have golden-file tests, reconciler changes have envtests.
- [ ] No hard rule above is violated.
- [ ] Deviations are documented as ADRs in `docs/adr/`.
- [ ] The status table in this file is updated.
