# Concept Draft: Lightweight Workspace Platform on Kubernetes

Dec 4, 2026 · @Daniel Quilitzsch

## Goal and scope

We build a lightweight, self-hosted alternative to Coder: one `Workspace` custom resource equals exactly one browser-based dev environment (code-server with terminal) with its own persistent home. A web UI manages the workspaces.

**MVP (must):**

- CRDs `Workspace` and `WorkspaceTemplate`; the operator creates PVC, Deployment, Service and Ingress
- Start/stop via `spec.running`; data survives a stop
- Reachable at `https://<id>.ide-workspace.appscape.xyz` with valid TLS
- OIDC login; only the owner (and admins) can enter a workspace
- Web UI: list, create (from template), start, stop, delete, open workspaces

**Later (could):**

- Automatic idle shutdown
- Port forwarding for dev servers (`<port>-<id>.ide-workspace…`)
- Per-user quotas, admin overview of all workspaces
- Dotfiles, Docker-in-Docker, devcontainer support
- Image management: Dockerfiles in linked GitHub/Gitea repos, built by their Actions

**Non-goals:**

- No provisioner of our own (no Terraform), Kubernetes resources only
- No multi-cluster support
- No database of our own: the CRs in the cluster are the single source of truth

## Architecture overview

&#91;embedded content: architecture · components and data flow\]

The web UI only writes `Workspace` CRs; the operator turns each CR into a pod with code-server and a PVC in the user's namespace, and the ingress checks every request against the UI's `/authz` endpoint.

| Component | Responsibility |
| --- | --- |
| Web UI backend | OIDC login, REST API, SSE, forward-auth `/authz`, namespace bootstrap |
| Operator | Reconciles `Workspace` CRs into PVC, Deployment, Service, Ingress; status; idle shutdown |
| Workspace pod | code-server with integrated terminal, home on PVC |
| Ingress controller | TLS termination, WebSockets, forward auth |
| cert-manager | Wildcard certificate via Cloudflare DNS-01 |
| OIDC provider | User identity and admin group |

## CRDs

Two resources in API group `ide.appscape.xyz/v1alpha1`: `WorkspaceTemplate` (cluster-scoped, maintained by admins) defines image and limits; `Workspace` (namespaced) is a user's instance.

**WorkspaceTemplate** – the equivalent of a Coder template, but declarative:

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: WorkspaceTemplate
metadata:
  name: python-dev
spec:
  displayName: Python Development
  description: Python 3.12, uv, Node, kubectl
  image: ghcr.io/appscape/devbox-python:1.0
  defaults:
    cpu: "1"
    memory: 2Gi
    storage: 10Gi
  limits:               # upper bounds a user may choose
    cpu: "4"
    memory: 8Gi
    storage: 50Gi
  env:
    - name: TZ
      value: Europe/Berlin
  idleTimeoutMinutes: 60
```

**Workspace** – one instance = one workspace:

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: Workspace
metadata:
  name: backend               # combined with owner -> host ID
  namespace: ws-alice         # one namespace per user
spec:
  owner: alice@appscape.xyz   # OIDC email, immutable
  template: python-dev
  image: ghcr.io/appscape/devbox-python:1.4.0@sha256:…   # pinned at creation, user may change
  running: true
  resources:
    cpu: "2"
    memory: 4Gi
  storage: 20Gi               # grow only, never shrink
  gitRepo: https://github.com/appscape/backend.git   # optional
status:
  phase: Running              # Pending | Starting | Running | Stopping | Stopped | Failed
  host: alice-backend.ide-workspace.appscape.xyz
  url: https://alice-backend.ide-workspace.appscape.xyz
  lastActivity: "2026-12-04T09:12:00Z"
  updateAvailable: true       # template now points to a newer image
  conditions: []              # standard conditions: PVCReady, PodReady, IngressReady
```

**Validation:** OpenAPI schema plus CEL rules (`x-kubernetes-validations`): `owner` immutable, `storage` grow-only, host ID at most 63 characters. Template limits are enforced by a validating webhook or by the web UI's API.

## Operator

The operator idempotently reconciles each `Workspace` CR into four child resources. All carry the labels `app.kubernetes.io/managed-by: ide-operator` and `ide.appscape.xyz/workspace: <name>`.

**Reconcile flow:**

1. Load the template, apply defaults and limits. The pod always runs `spec.image`; if the template's current image differs, set `status.updateAvailable`. Missing template → phase `Failed` with a condition.
2. Ensure **PVC** `ws-<name>-home` (StorageClass from operator config, `ReadWriteOnce`). A larger `spec.storage` expands the PVC.
3. **Deployment** `ws-<name>` with `replicas: running ? 1 : 0`, strategy `Recreate` (RWO volume).
4. **Service** `ws-<name>` (ClusterIP) pointing at code-server on port 8080.
5. **Ingress** `ws-<name>` with host `<owner-short>-<name>.ide-workspace.appscape.xyz` and the central wildcard certificate.
6. Derive status from pod and ingress state; write `phase`, `url` and conditions.

**Pod spec (essentials):**

- Container `ide`: image from the template; `securityContext` with `runAsUser: 1000`, `runAsNonRoot: true`, `allowPrivilegeEscalation: false`, all capabilities dropped
- `fsGroup: 1000`, `automountServiceAccountToken: false`
- PVC mounted at `/home/coder`
- initContainer `git-clone`: clones `spec.gitRepo` if the target directory is still empty
- No auth sidecar: the ingress enforces access via forward auth (see Auth)
- Readiness probe on code-server's `/healthz`

**Ownership and deletion:**

- Deployment, Service and Ingress get an ownerReference to the CR and disappear with it.
- The PVC gets **no** ownerReference. A finalizer `ide.appscape.xyz/cleanup` deletes it only if the annotation `ide.appscape.xyz/delete-data: "true"` is set. Otherwise it is kept (safety net against accidental deletion).

**Idle shutdown (phase 5):** code-server touches `~/.local/share/code-server/heartbeat` on activity. A small sidecar reports its mtime as an annotation or via an endpoint. The operator sets `running: false` once `lastActivity` is older than `idleTimeoutMinutes`, and requeues running workspaces every 5 minutes.

## Workspace image

One base image with code-server, extended per template; everything a user needs permanently lives in the image, because only `/home/coder` survives a restart.

- **Base:** `codercom/code-server` (Debian) or our own Dockerfile on `debian:bookworm-slim` with code-server installed from the official release
- **User:** `coder` with UID/GID 1000, home `/home/coder`
- **Entrypoint:** `code-server --bind-addr 0.0.0.0:8080 --auth none --disable-telemetry /home/coder/project` – auth is enforced at the ingress, and the NetworkPolicy admits only the ingress controller
- **Terminal:** the integrated VS Code terminal (bash/zsh) runs inside this container on the PVC; no extra component needed
- **Tools per template:** git, curl, a language toolchain, kubectl/helm as needed; preinstalled extensions via `code-server --install-extension` at build time
- **First start:** an entrypoint script seeds `/home/coder` (shell rc, settings.json) only if it is empty, so user changes are never overwritten
- **Images** live in `images/` in the repo and are built by CI and pushed to GHCR

## Networking, DNS and TLS

Each workspace gets its own subdomain under `*.ide-workspace.appscape.xyz`, served by one wildcard certificate; path-based routing is ruled out because all workspaces would share one browser origin (cookies, localStorage, service workers).

| Hostname | Purpose |
| --- | --- |
| `app.ide-workspace.appscape.xyz` | Web UI and API |
| `<owner-short>-<name>.ide-workspace.appscape.xyz` | A workspace (code-server) |
| `<port>-<owner-short>-<name>.ide-workspace.appscape.xyz` | Port forward to a dev server (phase 5) |

- **Single label only:** a wildcard certificate covers one level, so ports are prefixed with a dash, never a nested subdomain.
- **DNS (Cloudflare):** one wildcard record `*.ide-workspace.appscape.xyz` pointing to the ingress load balancer, **DNS only (grey cloud)**. Cloudflare's free Universal SSL does not cover second-level wildcards when proxied.
- **TLS:** cert-manager `ClusterIssuer` for Let's Encrypt with the Cloudflare DNS-01 solver; API token scoped to zone `appscape.xyz` with *Zone:DNS:Edit* and *Zone:Zone:Read*. One `Certificate` for `*.ide-workspace.appscape.xyz` in the operator namespace, referenced by every workspace ingress (copied into user namespaces by the operator, or via a reflector).
- **Ingress controller:** ingress-nginx (or a Gateway API implementation). WebSockets are required; set `proxy-read-timeout` and `proxy-send-timeout` to `3600` so the terminal doesn't drop after 60 s.
- **ID rules:** host labels are lowercase `[a-z0-9-]`, max 63 characters; `<owner-short>` is the email local part, sanitized.
- **NetworkPolicy per user namespace:** ingress only from the ingress controller; egress to the internet allowed, to other `ws-*` namespaces and the cluster API denied.

## Authentication and authorization

The web UI backend is the single OIDC client and also the forward-auth endpoint for every workspace ingress; this needs only one redirect URI at the IdP (many IdPs reject wildcard redirect URIs, which rules out an oauth2-proxy per workspace).

1. User opens `https://alice-backend.ide-workspace.appscape.xyz`.
2. ingress-nginx calls `auth-url` → `http://ide-ui.ide-system.svc/authz` with the original host and the session cookie.
3. No valid session → 401 → redirect via `auth-signin` to `https://app.ide-workspace.appscape.xyz/login?rd=<original URL>` → OIDC login (authorization code + PKCE) → session cookie set for domain `.ide-workspace.appscape.xyz` → back to the workspace.
4. Valid session → backend looks up the `Workspace` by host (informer cache) and returns 200 only if `spec.owner` equals the user's email or the user is in the admin group; otherwise 403.

**Details:**

- **Session cookie:** `HttpOnly`, `Secure`, `SameSite=Lax`, signed and encrypted, 12 h lifetime; claims kept server-side or in the encrypted cookie (email, groups).
- **Identity provider:** any OIDC IdP (e.g. Keycloak, Authentik, Google, Entra ID); configured via issuer URL, client ID and secret in Helm values.
- **Admins:** a configurable OIDC group claim, e.g. `ide-admins`.
- **Reserved names:** `app` and `auth` cannot be used as workspace host IDs.
- **Defense in depth:** code-server runs with `--auth none`, so the NetworkPolicy must admit traffic only from the ingress controller.
- **Kubernetes RBAC:** users never get cluster credentials. Only the UI backend's ServiceAccount may create, update and delete `Workspace` objects; the operator's ServiceAccount manages child resources.

## Web UI and API

The web UI at `https://app.ide-workspace.appscape.xyz` is a thin layer over the Kubernetes API: the backend translates user actions into `Workspace` CR changes and streams status back; it stores nothing of its own.

**User features (MVP):**

- **Dashboard:** my workspaces as cards with status, image, resources, last activity and an *Open* button
- **Create:** pick a template, enter a name, adjust CPU/RAM/storage within the template's limits, optional Git repo
- **Power:** start, stop, restart
- **Change image:** switch to the template's newer image ("Update available" badge, one click) or to an image of another template the user may use; the pod restarts, `/home/coder` is kept
- **Resize:** CPU and RAM within template limits (pod restarts), storage grow-only (online if the StorageClass supports it)
- **Settings:** idle timeout within the template's maximum, Git repo for first clone
- **Diagnostics:** pod events and startup log when a workspace fails to start
- **Delete:** with a checkbox "also delete data" (sets the `delete-data` annotation)
- **Live status** without reload (Server-Sent Events)

Changes that restart a running workspace show a confirmation first. Users can only see and change their own workspaces; the API rejects images that do not belong to a template the user may use.

**Admin features (phase 5):**

- All workspaces of all users, filter by owner and status, stop or delete any workspace
- Manage `WorkspaceTemplate`s (create, edit, deprecate)

**REST API (JSON, session cookie auth, CSRF token on writes):**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/me` | Current user, groups, isAdmin |
| GET | `/api/templates` | List templates |
| GET | `/api/workspaces` | My workspaces (admins: `?all=true`) |
| POST | `/api/workspaces` | Create workspace |
| GET | `/api/workspaces/{name}` | Details and status |
| PATCH | `/api/workspaces/{name}` | Change `running`, resources, storage, image, settings |
| DELETE | `/api/workspaces/{name}?deleteData=true` | Delete |
| GET | `/api/events` | SSE stream of status changes |
| GET | `/authz` | Forward-auth endpoint for the ingress (internal) |
| GET | `/login`, `/callback`, `/logout` | OIDC flow |

**Backend rules:**

- Every request derives the user from the session; the namespace is always `ws-<owner-short>` and is never taken from the client.
- Namespace is created on first use, with ResourceQuota, LimitRange and NetworkPolicy.
- Requests are validated against template limits before writing the CR.
- Reads come from an informer cache, so the UI stays fast and puts no load on the API server.

## Image management

The web UI manages Dockerfiles in a linked Git repository (GitHub or Gitea); that repository's own CI builds and pushes the images, so the platform never builds images itself.

&#91;embedded content: image pipeline · from Dockerfile to workspace\]

Saving a component or image definition in the UI is a Git commit; the CI build reports back via webhook, and an admin pins the built digest in a template.

**Why this design:**

- No build infrastructure or privileged builders in the cluster
- Git history gives review, audit trail and rollback for free
- GitHub Actions and Gitea Actions share the workflow syntax, so one generated workflow serves both (Gitea reads `.gitea/workflows`, falling back to `.github/workflows`)

**New CRD `ImageRepository` (cluster-scoped):**

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: ImageRepository
metadata:
  name: appscape-devboxes
spec:
  provider: github                      # github | gitea
  authType: githubApp                   # githubApp | githubPAT | giteaToken
  url: https://github.com/appscape/devbox-images
  branch: main
  credentialsSecretRef: { name: gh-app-devboxes }   # App private key, PAT or Gitea token
  registry: ghcr.io/appscape            # image prefix
  pullSecretRef: { name: ghcr-pull }    # optional, for private images
  # changes are committed directly to branch
status:
  connected: true
  webhook: Registered
  images:
    - name: python-dev
      version: 1.4.0
      digest: sha256:…
      lastBuild: { status: Succeeded, commit: a1b2c3d, url: https://github.com/…/actions/runs/… }
```

The Git repository stays the source of truth for Dockerfiles; `status.images` is only a cache for the UI.

**Building blocks (components):** images are not hand-written Dockerfiles but a base image plus a list of versioned components such as code-server, gitleaks or helm. Components use the open [Dev Container Features](https://containers.dev/implementors/features/) format, so our own components and the public feature catalog (e.g. `ghcr.io/devcontainers/features/*`) mix freely.

- A component = a folder with `devcontainer-feature.json` (id, version, description, options such as `version`, `installsAfter`) and `install.sh`.
- Own components are published as OCI artifacts to `<registry>/components/<id>:<version>`; saving a component in the UI bumps its version.
- An image = a `devcontainer.json` listing the base and its components with options; the build resolves the install order from `installsAfter`.
- Escape hatch: an optional `Dockerfile` in the image folder for custom steps.
- The operator, not the image, sets the container command (`code-server …`), so components only install binaries.

Example image definition:

```json
{
  "image": "ghcr.io/appscape/base:1",
  "features": {
    "ghcr.io/appscape/components/code-server:4": {},
    "ghcr.io/appscape/components/gitleaks:1": {},
    "ghcr.io/appscape/components/helm:1": { "version": "3.16.2" },
    "ghcr.io/devcontainers/features/python:1": { "version": "3.12" }
  },
  "remoteUser": "coder"
}
```

**Repository layout (bootstrapped by the platform):**

```text
components/
  code-server/devcontainer-feature.json, install.sh
  gitleaks/devcontainer-feature.json, install.sh
  helm/devcontainer-feature.json, install.sh
images/
  base/Dockerfile                    # minimal Debian + user coder (UID 1000)
  python-dev/devcontainer.json       # base + components
  python-dev/image.yaml              # image version, description
.github/workflows/build-images.yml   # managed by the platform, do not edit
```

**Build workflow:** runs on push to `main` and on `workflow_dispatch` (rebuild button), in two steps.

1. Publish changed components with `devcontainer features publish` to `<registry>/components/`.
2. Build every changed image and every image that uses a changed component with `devcontainer build --config images/<name>/devcontainer.json --image-name <registry>/<name>:<version> --push`; also tag `:<git-sha>`. A change to `base` rebuilds all images.

GHCR login uses `GITHUB_TOKEN` with `packages: write`; Gitea uses a registry token stored as a repository secret. The Gitea runner needs Node and Docker for the devcontainer CLI.

**Web UI features:**

- **Link a repository:** GitHub via GitHub App installation or fine-grained PAT, Gitea via URL and scoped access token (repository, package and webhook rights); access is verified, webhook and workflow are installed
- Optionally create a new, empty image repository and bootstrap it
- **Component catalog:** own components plus searchable public Dev Container Features; create and edit own components (metadata form + `install.sh` editor); save = commit to `main` with a version bump
- **Image composer:** pick a base, add components with version and options, see the resolved install order and the generated `devcontainer.json`; optional custom Dockerfile steps; save = commit to `main`
- **Impact view:** which images use a component and which version; updating a component rebuilds those images
- **Image list** per repository with version, last build status, link to the run; rebuild button
- **Use in template:** sets `WorkspaceTemplate.spec.image` to `name:version@digest`

**API additions:**

| Method | Path | Action |
| --- | --- | --- |
| GET / POST | `/api/image-repos` | List / link repositories |
| GET / POST | `/api/image-repos/{repo}/components` | List / create components |
| GET / PUT | `/api/image-repos/{repo}/components/{id}` | Read / commit component (metadata + install script) |
| GET | `/api/catalog/features?q=` | Search public Dev Container Features |
| GET / POST | `/api/image-repos/{repo}/images` | Images with build status / create image |
| GET / PUT | `/api/image-repos/{repo}/images/{image}` | Read / commit image definition |
| POST | `/api/image-repos/{repo}/images/{image}/builds` | Trigger rebuild |
| POST | `/hooks/github`, `/hooks/gitea` | Webhooks, HMAC-verified |

**Rules:**

- Only admins or the group `ide-image-maintainers` may edit Dockerfiles: whatever is in an image runs in every workspace that uses it.
- Templates pin digests, so a rebuild never changes running workspaces; rolling out a new image = updating the template.
- For private images the operator copies the pull secret into each user namespace and sets `imagePullSecrets`.
- Gitea needs an `act_runner` with Docker available; images go to Gitea's package registry.

## Suggested stack and repo layout

One Go monorepo with two binaries (operator, web UI) that share the CRD types; the frontend is embedded into the web UI binary, and one Helm chart deploys everything.

| Area | Suggested | Notes |
| --- | --- | --- |
| Operator | Go, kubebuilder (controller-runtime) | envtest for reconciler tests |
| Backend | Go, Gin, `coreos/go-oidc`, controller-runtime client and informers | Shares CRD types with the operator |
| Datastore | Custom resources stored in etcd via the Kubernetes API, plus Secrets | No database; reads from the informer cache |
| Frontend | Vue 3, Vite, TypeScript, Vuetify, Pinia, Monaco Editor | Embedded into the backend binary via `go:embed` |
| Live updates | Kubernetes watches forwarded as Server-Sent Events | Same pattern as capi-navigator |
| Workspace image | Dev Container Features + devcontainer CLI | See Image management |
| Deployment | Helm chart with CRDs; one image for backend and frontend, one for the operator | Non-root, multi-stage builds |
| Local dev | kind + ingress-nginx + cert-manager (self-signed issuer) | Full loop on a laptop |
| Tests | Go unit + envtest, Vitest for the frontend, Playwright end-to-end on kind |  |
| CI | GitHub Actions: lint, tests, images to GHCR |  |

**UI style:** modeled on [capi-navigator](https://github.com/alirionx/capi-navigator), a Vue 3 + Vuetify UI that also keeps its state in CRDs.

- Light and dark theme
- Live lists with status that update without reload (SSE)
- Wizards for creating workspaces and images, with a preview and diff of the resulting resource before every change
- Read-only YAML view (Monaco) of the underlying custom resources next to each screen
- Event views for diagnostics
- English only; no i18n layer
- All pinned versions in one `versions.yaml`

```text
.
├── api/v1alpha1/            # Workspace, WorkspaceTemplate types (kubebuilder markers)
├── cmd/
│   ├── operator/main.go
│   └── webui/main.go
├── internal/
│   ├── controller/          # Workspace reconciler, builders for PVC/Deployment/Service/Ingress
│   ├── naming/              # host ID, namespace, resource names (shared)
│   ├── webui/api/           # REST handlers, SSE, validation
│   ├── webui/auth/          # OIDC, session, /authz
│   └── webui/k8s/           # informer cache, namespace bootstrap
├── web/                     # Vue 3 + Vuetify SPA (Vite), build output embedded
├── images/devbox-base/      # Dockerfile + entrypoint
├── config/                  # kubebuilder-generated CRDs, RBAC, samples
├── charts/ide-platform/     # Helm chart
├── hack/kind/               # local cluster setup scripts
├── docs/CONCEPT.md          # this document
├── CLAUDE.md                # conventions for Claude Code
└── Makefile
```

**Conventions for Claude Code (go into `CLAUDE.md`):**

- Domain, IdP and StorageClass are configuration (Helm values / flags), never hard-coded.
- Every reconciler change gets an envtest; every API handler a table-driven unit test.
- Builders for child resources are pure functions (CR in, object out) and unit-tested.
- `make generate manifests test lint` must pass before a commit.
- Conventional Commits; one phase per pull request.

## Implementation phases for Claude Code

Build in six phases, one pull request each; every phase ends with a working demo on a local kind cluster.

1. **Scaffold and CRDs**
   - kubebuilder project, `api/v1alpha1` types, CEL validations, sample CRs, Makefile, CI pipeline
   - Done when: `make install` applies the CRDs to kind and the samples are accepted or rejected as specified
2. **Operator core**
   - Reconciler with PVC, Deployment, Service; start/stop via `running`; status and conditions; finalizer with PVC retention
   - Base workspace image with code-server
   - Done when: a sample `Workspace` reaches `Running` and `kubectl port-forward` opens code-server with a working terminal; stop and start keep files in `/home/coder`
3. **Ingress, DNS and TLS**
   - Ingress per workspace with WebSocket timeouts; cert-manager wildcard certificate (self-signed locally, Cloudflare DNS-01 in production); NetworkPolicy
   - Done when: `https://<id>.ide-workspace.<domain>` serves code-server over TLS, terminal stays connected for over 10 minutes
4. **Web UI with auth**
   - OIDC login, session, `/authz` forward auth, REST API, SSE, React dashboard and create dialog, namespace bootstrap
   - Helm chart covering everything
   - Done when: a user logs in, creates, opens, stops and deletes a workspace in the browser; another user gets 403 on that workspace URL
5. **Operations extras**
   - Idle shutdown, admin view, template management, quotas, port forwarding
   - Done when: an idle workspace stops after its timeout and an admin sees and manages all workspaces

6) **Image management**
   - `ImageRepository` CRD, GitHub App and Gitea token integration, repo bootstrap with the generated build workflow, webhooks, component catalog, image composer, "use in template"
   - Done when: an admin links a GitHub and a Gitea repo, edits a Dockerfile in the UI, the image builds and lands in the registry, and a new workspace runs the pinned digest

## Open decisions

- [ ] Which OIDC identity provider (Keycloak, Authentik, Google, Entra ID)?
- [ ] Which cluster and StorageClass (does it support volume expansion)?
- [ ] ingress-nginx or Gateway API (e.g. Envoy Gateway, Traefik)?
- [ ] Cookie scope: a session cookie on `.ide-workspace.appscape.xyz` lets a forwarded dev server set cookies for sibling hosts (cookie tossing). Acceptable, or move port forwards to a separate domain?
- [ ] Should users be able to use Docker inside workspaces (needs Sysbox or a rootless DinD sidecar)?
- [ ] Backups of home volumes (VolumeSnapshots, Velero) needed for the MVP?
- [ ] Limits per user: maximum number of workspaces and total CPU/RAM/storage?

**Decided (2026-12-04):**

- **Git provider auth:** GitHub supports both a GitHub App and a fine-grained PAT; Gitea uses a scoped access token (Gitea has no app concept). Selected per repository via `spec.authType`.
- **Dockerfile changes:** committed directly to `main`; no pull request flow. Running workspaces stay safe because templates pin digests.
- **Registry for Gitea builds:** Gitea's own package registry.
- **IDE: code-server in focus.** Everything must run in the browser, and there is no real alternative: OpenVSCode Server is just another VS Code fork, Eclipse Theia is an IDE framework rather than a product, and JetBrains needs a local desktop client over SSH. Since the editor is only a component in the image, it can still be swapped later without changing the operator or the UI.
