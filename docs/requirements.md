# ide-workspaces – Requirements Specification

Dec 4, 2026 · @Daniel Quilitzsch

## 1. About this document

This document specifies **ide-workspaces**, a lightweight, self-hosted platform for browser-based development environments on Kubernetes. It is derived from the concept draft [`rough-concept.md`](rough-concept.md) and the decisions of 2026-12-04 (ADR-0001 to ADR-0005). Where the two disagree, this document wins; the concept draft stays as background, in particular for the image management outlook (FP-11).

**Audience:** software developers, DevOps engineers and site reliability engineers, as well as AI coding agents such as Claude Code. Every feature pack is therefore self-contained, has a unique ID and testable acceptance criteria.

**How to read this document:**

- Requirements carry IDs in the format `FP<n>-<type>-<no>`, e.g. `FP2-F-03` (F = functional), and `NF-<no>` for non-functional requirements.
- **MUST** = mandatory for the feature pack, **SHOULD** = strongly recommended, **MAY** = optional.
- Feature packs are implemented strictly in order, starting with FP-0. A pack is done only when all MUST acceptance criteria are met.
- This document is maintained continuously: decisions go into section 8 (and an ADR where they refine or change a requirement), ticked acceptance criteria stay in place.

### Glossary

| Term | Meaning |
| --- | --- |
| Workspace | One browser-based development environment: a code-server pod with an integrated terminal and its own persistent home volume; one `Workspace` custom resource |
| Workspace template | Admin-maintained blueprint for workspaces (image, default and maximum resources); one `WorkspaceTemplate` custom resource, the equivalent of a Coder template |
| Workspace user | A user of the platform, local (password) or OIDC; one `WorkspaceUser` custom resource |
| Username | The immutable short name of a workspace user; it is part of the user's namespace and of every workspace host |
| User namespace | The namespace `ws-<username>` that holds a user's workspaces and home volumes |
| Home volume | The `PersistentVolumeClaim` mounted at `/home/coder`; the only data that survives a restart |
| Retained volume | A home volume kept after its workspace was deleted without "also delete data" (ADR-0005) |
| Base domain | The configurable DNS zone below which the app and all workspaces live, e.g. `ide-workspace.appscape.xyz` |
| Host ID | The first DNS label of a workspace host: `<username>-<workspace name>` |
| Operator | The controller that reconciles the custom resources into Kubernetes resources |
| Web UI | The backend (REST API, SSE, authentication, `/authz`) together with the embedded single-page app |
| extAuth | Envoy Gateway's external authorization: every request on the workspace listener is checked by the web UI's `/authz` endpoint first |
| code-server | VS Code in the browser (coder/code-server), the editor inside each workspace |

## 2. Background and goals

Teams want reproducible development environments that run in the browser, close to their Kubernetes clusters, without operating a heavyweight platform such as Coder. This platform keeps the moving parts to a minimum: Kubernetes custom resources are the only state, an operator turns them into pods, and a thin web UI lets users manage their workspaces.

### Positioning

- **POS-01** A lightweight, self-hosted alternative to Coder for small to medium teams (target: up to about 100 users and 200 workspaces per cluster, NF-15).
- **POS-02** Kubernetes resources only: no provisioner of its own (no Terraform), no database of its own. The custom resources in the cluster are the single source of truth.
- **POS-03** Everything the platform creates is plain Kubernetes (Namespace, PVC, Deployment, Service, HTTPRoute, NetworkPolicy) and can be inspected with `kubectl`.

### Goals

1. One `Workspace` resource equals exactly one browser-based development environment (code-server with terminal) with its own persistent home.
2. Start and stop workspaces; data in the home volume survives a stop.
3. Each workspace is reachable at its own subdomain `https://<username>-<name>.<base domain>` with a valid TLS certificate.
4. Built-in user management with local users and OpenID Connect sign-in; only the owner and admins can enter a workspace.
5. A web UI to list, create (from templates), start, stop, restart, resize, update, inspect and delete workspaces, with live status.
6. Admin-maintained templates define images and resource bounds.

### Non-goals

- No multi-cluster support
- No database of its own
- No image builds inside the cluster (image management in FP-11 delegates builds to the CI of linked Git repositories)
- No desktop IDE clients (JetBrains Gateway, VS Code Remote SSH); everything runs in the browser
- No multi-tenant billing or cost management

## 3. Roles and user stories

| Role | Can |
| --- | --- |
| User | Manage and enter their own workspaces; change their own password (local users) |
| Image maintainer | Like a user; additionally, from FP-11, manage image repositories and images (FP-11), but not users, other users' workspaces or templates |
| Admin | Additionally manage users (create local users, set roles, disable, reset passwords, delete) and enter any workspace. From FP-8: see and manage all workspaces, create workspaces for users, and manage templates in the UI. From FP-11: everything an image maintainer may, and use built images in templates |

Roles are stored only in the app (ADR-0003); OIDC groups do not grant roles.

### User stories

- **US-01** As a user, I want to sign in with my company identity provider or a local account.
- **US-02** As a new OIDC user, I want to pick my username once on first sign-in, so my workspace URLs are readable.
- **US-03** As a user, I want to create a workspace from a template with a name, CPU, memory, storage and an optional Git repository, and see what will be created before I confirm.
- **US-04** As a user, I want to open my workspace in the browser and work in VS Code with a terminal.
- **US-05** As a user, I want to stop a workspace when I do not need it and start it again later with all files in my home directory intact.
- **US-06** As a user, I want to see the status of my workspaces live, and see events and startup logs when a workspace does not start.
- **US-07** As a user, I want to switch my workspace to a newer template image or another template, and resize it, keeping my home directory.
- **US-08** As a user, I want to delete a workspace and decide whether its data is deleted as well; kept data stays visible to me and can be reused or deleted later.
- **US-09** As an admin, I want to create local users, grant the admin role, disable users and reset passwords.
- **US-10** As an admin, I want to enter a user's workspace to help with a problem.
- **US-11** As an admin or image maintainer, I want to compose workspace images from a base image and ready-made features in the browser, have them built by our Git repository's CI, and offer them in templates, also from a private registry.
- **US-12** As a developer, I want to run Docker inside my workspace where the template allows it, and have my dotfiles applied to new workspaces.
- **US-13** As an admin or image maintainer, I want to import an existing `devcontainer.json` into a workspace image, so I need not re-enter its features.
- **US-14** As a developer, I want to store my Git tokens once, so my workspaces clone private repositories and dotfiles and I can push without entering a token.
- **US-15** As a developer, I want to back up my workspaces to my own S3 bucket and restore them, so I do not lose work with a volume or a cluster.
- **US-16** As an admin or image maintainer, I want to put VS Code extensions and editor settings into a workspace image, so developers start with a ready editor.
- **US-17** As a developer, I want to open the dev server I run in my workspace at its own address, so apps work there as they do on my own machine.
- **US-18** As a user or admin, I want workspaces nobody uses to stop on their own, so they do not occupy CPU and memory, and to start them again with one click.
- **US-19** As an admin, I want to limit how many workspaces a user has and how much CPU, memory and storage they use in total, so nobody occupies the cluster alone; as a user, I want to see what I still have left.
- **US-20** As an admin, I want to see the settings of the platform in the browser, and change the default limits and the networks workspaces must not reach, without a Helm upgrade.
- **US-21** As an admin, I want to set up the sign-in with our identity provider in the browser and test the connection first, so I need no access to the cluster.
- **US-22** As an admin or image maintainer, I want to search for Dev Container Features by name and see their options while I edit an image, so I need not look them up elsewhere.
- **US-23** As an admin or image maintainer, I want to put command-line tools such as `clusterctl`, `oc` or `cf` into a workspace image, so DevOps engineers have them at once and need not download them into every home.

## 4. Architecture and tech stack

```text
Browser ──HTTPS──▶ Envoy Gateway ─── app.<base domain> ─────────▶ Web UI (backend + SPA)
                      │                                              │  ▲
                      │ *.<base domain>                writes CRs    │  │ /authz (extAuth)
                      │   └─ extAuth ─────────────────────────────── │ ─┘
                      ▼                                              ▼
              Workspace pod (code-server)  ◀── Deployment ◀──  Operator ◀── WorkspaceUser,
              home on PVC, ws-<username>       Service, PVC,                 WorkspaceTemplate,
                                               HTTPRoute                     Workspace
```

The web UI writes only `WorkspaceUser`, `Workspace`, from FP-8 `WorkspaceTemplate` and from FP-11 `ImageRepository` resources (plus password, repository token and pull Secrets, ADR-0019, from FP-13 Git credential Secrets, ADR-0021, and from FP-14 `WorkspaceBackup` resources and backup target Secrets, ADR-0022); the operator turns them into namespaces and into a pod with code-server and a home volume per workspace. Envoy Gateway terminates TLS for the app and all workspaces and checks every workspace request against the web UI's `/authz` endpoint.

| Component | Responsibility |
| --- | --- |
| Web UI backend | Local and OIDC sign-in, sessions, user management, REST API, SSE, extAuth endpoint `/authz` |
| Single-page app | Dashboard, wizards, user administration; embedded into the backend binary |
| Operator | Reconciles `WorkspaceUser` into the user namespace with its policies, and `Workspace` into PVC, Deployment, Service and HTTPRoute; status and conditions |
| Workspace pod | code-server with integrated terminal, home on the PVC |
| Envoy Gateway | Gateway API implementation: TLS termination, WebSockets, extAuth (ADR-0001) |
| cert-manager | Wildcard certificate for the base domain (Let's Encrypt with Cloudflare DNS-01 in production, self-signed CA locally) |
| OIDC provider | Optional external identity (any OIDC provider, e.g. Keycloak, Authentik, Entra ID; Dex locally) |

### Tech stack

| Area | Choice | Notes |
| --- | --- | --- |
| Operator | Go, kubebuilder (controller-runtime) | envtest for reconciler tests; server-side apply with field manager `ide-operator` |
| Backend | Go, `net/http` ServeMux (no web framework), `coreos/go-oidc`, controller-runtime client and informers | Shares the CRD types with the operator; field manager `ide-webui` |
| Frontend | Vue 3 (Composition API, `<script setup>`), Vite, TypeScript (strict), Vuetify, Pinia, Vue Router, Monaco Editor | Built with pnpm, embedded into the backend via `go:embed` |
| State | Custom resources and Secrets via the Kubernetes API | No database; reads from the informer cache |
| Live updates | Kubernetes watches forwarded as server-sent events | Same pattern as capi-navigator |
| Workspace image | Debian-based image with code-server, user `coder` (UID/GID 1000) | `images/devbox-base/`, built by CI, pushed to `ghcr.io/alirionx/ide-workspaces-devbox-base` |
| Deployment | Helm chart `charts/ide-workspaces` with CRDs; images `ghcr.io/alirionx/ide-workspaces-webui` and `ghcr.io/alirionx/ide-workspaces-operator` | Non-root, multi-stage builds |
| Local development | kind with a NetworkPolicy-capable CNI, Envoy Gateway, cert-manager (self-signed CA), Dex | Full loop on a laptop |
| Tests | Go unit and golden-file tests, envtest, Vitest, Playwright end-to-end on kind | |
| CI | GitHub Actions: lint, tests, images and chart | |
| Versions | `versions.yaml` holds every pinned version with its verification date | Never a second copy in code |

### Repository layout

```text
.
├── api/v1alpha1/            # WorkspaceUser, WorkspaceTemplate, Workspace types (kubebuilder markers)
├── cmd/
│   ├── operator/main.go
│   └── webui/main.go
├── internal/
│   ├── controller/          # reconcilers for WorkspaceUser and Workspace
│   ├── builder/             # pure builders: CR in, Kubernetes objects out
│   ├── naming/              # usernames, namespaces, hosts, resource names (shared)
│   ├── webui/api/           # REST handlers, SSE, validation
│   ├── webui/auth/          # local and OIDC sign-in, sessions, /authz
│   └── webui/k8s/           # informer cache, Kubernetes access
├── web/                     # Vue 3 + Vuetify SPA (Vite); build output embedded
├── images/devbox-base/      # Dockerfile and entrypoint of the base workspace image
├── config/                  # kubebuilder-generated CRDs, RBAC, samples
├── charts/ide-workspaces/   # Helm chart
├── hack/kind/               # local cluster setup (kind, Envoy Gateway, cert-manager, Dex)
├── docs/                    # requirements, ADRs, architecture, install guide
├── versions.yaml
├── CLAUDE.md
└── Makefile
```

### State storage

| Data | Stored as |
| --- | --- |
| Users, roles, auth source, OIDC link | `WorkspaceUser` (cluster-scoped) |
| Password hashes (argon2id) | Secret `user-<username>-password` in the password namespace `<release>-passwords` (ADR-0014) |
| Session and token keys | Secret in the system namespace, generated on install |
| Templates | `WorkspaceTemplate` (cluster-scoped) |
| Linked image repositories | `ImageRepository` (cluster-scoped); image definitions and build runs stay in the Git repository and its CI (FP-11) |
| Repository tokens | Secret `imagerepo-<name>-token` in the password namespace (ADR-0019) |
| Pull credentials | Secret `imagerepo-<name>-pull` in the pull-secret namespace `<release>-pull-secrets`, copied as `ws-pull-<name>` into user namespaces by the operator (ADR-0019) |
| Git credentials | Secret `user-<username>-git` in the Git credential namespace `<release>-git-credentials`, copied as `ws-git-credentials` into the user namespace by the operator (FP-13, ADR-0021) |
| Backup targets | Secret `user-<username>-backup` in the backup credential namespace `<release>-backup-credentials`, copied as `ws-backup-credentials` into the user namespace by the operator (FP-14, ADR-0022) |
| Settings changed in the UI | `PlatformSettings` `default` (cluster-scoped, FP-9, ADR-0027) |
| OIDC client secret | A Secret of the release namespace named in the Helm values, or, set in the UI, Secret `oidc-client-<random>` in the password namespace (FP-17, ADR-0028) |
| Workspaces | `Workspace` in the user namespace |
| Backups | `WorkspaceBackup` in the user namespace; the data as restic snapshots in the user's S3 bucket (FP-14, ADR-0022) |
| Home directories | PVC `ws-<name>-home` in the user namespace |

The backend keeps no state of its own and runs with at least two replicas (NF-25).

### Naming rules

- **Username:** `^[a-z][a-z0-9]{1,19}$`, 2–20 characters, **no dashes**, so the first dash of a host ID always separates username and workspace name (ADR-0003). Reserved: `app`, `auth`, `api`, `system`, `www`; `admin` is kept for the initial admin and refused at sign-up and in the user administration (ADR-0012).
- **Workspace name:** `^[a-z]([a-z0-9-]{0,34}[a-z0-9])?$`, at most 36 characters, unique per user.
- **Host ID:** `<username>-<workspace name>`, at most 57 characters, so the port prefix (`<port>-`, up to 6 characters, FP-10) still fits into the 63-character DNS label.
- **Hosts:** `app.<base domain>` for the web UI, `<host ID>.<base domain>` for workspaces, `<port>-<host ID>.<base domain>` for port forwards (FP-10). One DNS level only, because a wildcard certificate covers one level.
- **Namespace:** `ws-<username>`.
- **Child resources of a workspace:** `ws-<name>` (Deployment, Service, HTTPRoute), `ws-<name>-home` (PVC), and from FP-10 `ports-<name>` (HTTPRoute of the port hosts).
- **Backups (FP-14):** `WorkspaceBackup` `<workspace>-<12 characters>` (time in UTC, or start of an imported snapshot's ID); Jobs `ws-backup-<backup>`, `ws-forget-<backup>`, `ws-restore-<workspace>`, `ws-backup-check` and `ws-backup-prune`. Their pods carry `ide.appscape.xyz/backup-job`, never the workspace label.
- **Labels:** `app.kubernetes.io/managed-by: ide-operator`, `ide.appscape.xyz/user: <username>`, `ide.appscape.xyz/workspace: <name>`.
- All names are computed in `internal/naming` only.

### Networking, DNS and TLS

- **Gateway:** one `Gateway` in the system namespace (GatewayClass configurable) with an HTTPS listener `app` for `app.<base domain>` and an HTTPS listener `workspaces` for `*.<base domain>`, both with the wildcard certificate; HTTP redirects to HTTPS (ADR-0001).
- **Routes:** one `HTTPRoute` per workspace in the user namespace, attached to the `workspaces` listener; the listener accepts routes only from namespaces labelled as user namespaces.
- **Port hosts (FP-10):** a second `HTTPRoute` per workspace sends `<port>-<host ID>.<base domain>` for every port to code-server, which forwards to the port inside the pod (ADR-0024).
- **extAuth:** one Envoy Gateway `SecurityPolicy` on the `workspaces` listener sends every workspace request to `/authz` first, so a workspace route is never reachable without the check (fail closed).
- **WebSockets and timeouts:** on the `workspaces` listener, no request timeout (Envoy's default of 15 seconds would cut long downloads) and a stream and connection idle timeout of one hour (Envoy's default of 5 minutes would drop a quiet terminal), set through Envoy Gateway policies on the Gateway. A maximum stream duration (default 12 hours, configurable) ends every request and WebSocket, so it passes `/authz` again after reconnecting (ADR-0007); a maximum connection duration would not end an HTTP/1.1 WebSocket (ADR-0009).
- **HTTP/1.1:** both HTTPS listeners share the wildcard certificate; Envoy Gateway then restricts ALPN to HTTP/1.1, which prevents HTTP/2 connection coalescing across hosts. HTTP/2 stays off on them (ADR-0009).
- **Access logs:** a Gateway-level `EnvoyProxy` writes a JSON access log with the path without the query string (`%PATH(NQ)%`) for both listeners, so callback tokens and OIDC codes never reach a log (ADR-0007, ADR-0009).
- **DNS (Cloudflare):** one wildcard record `*.<base domain>` pointing to the gateway's load balancer, DNS only (grey cloud): Cloudflare's free Universal SSL does not cover second-level wildcards when proxied.
- **TLS:** a cert-manager issuer for Let's Encrypt with the Cloudflare DNS-01 solver (an existing `ClusterIssuer`, or a namespaced `Issuer` created by the chart, ADR-0009) (API token scoped to the zone with *Zone:DNS:Edit* and *Zone:Zone:Read*), and one `Certificate` for `*.<base domain>` in the system namespace, used by the Gateway. No certificate copies into user namespaces.
- **NetworkPolicy per user namespace** (`workspace-isolation`): ingress only from the Envoy proxy pods of the Gateway to port 8080; egress to CoreDNS on port 53 and to the internet, denied to other user namespaces, the cluster API, pod and service CIDRs, link-local metadata addresses and configurable private ranges. The operator blocks the API server's addresses from the EndpointSlices of `default/kubernetes` as well, also public ones (ADR-0009). From FP-14, a second policy `backup-jobs` opens configured private ranges with S3 servers for the backup Jobs only (ADR-0022). From FP-7, the operator's pods may reach port 8080 as well, to read when a workspace was last used (ADR-0025).

### Authentication and authorization

The web UI backend is the only OIDC client and also the extAuth endpoint for all workspaces, so the identity provider needs a single redirect URI. Sessions are cut per host (ADR-0002):

1. The app session is an encrypted, signed `__Host-` cookie on `app.<base domain>` only.
2. A user opens `https://alice-backend.<base domain>`. Envoy calls `/authz` with the request's host, path and cookies.
3. Without a valid workspace cookie for this host, `/authz` answers `302` to `https://app.<base domain>/auth/workspace?rd=<original URL>`. There the user signs in if needed; the backend checks that the user may enter the workspace and redirects to `https://alice-backend.<base domain>/.ide-auth/callback?token=<token>&rd=<path>` with a signed token that is bound to this host and valid for at most 60 seconds.
4. The callback request also passes `/authz`, which verifies the token, sets a host-only `__Host-` cookie for this workspace host and redirects to the original path.
5. With a valid workspace cookie, `/authz` returns `200` only if the user is the workspace's owner or an admin, the user is not disabled, and the cookie was issued after the user's `status.sessionsValidAfter`; otherwise `403`.

Redirect targets are validated: `/auth/workspace` accepts `rd` only as an `https` URL of an existing workspace host under the base domain, the callback only an absolute path. extAuth checks a WebSocket only at the upgrade, so revocation also has to reach open connections: while the owner is disabled, the operator scales the owner's workspaces to 0 (open connections end at once); for everything else the maximum connection duration forces a new check. When `/authz` issues a workspace cookie to a non-owner (an admin), it logs an audit event (ADR-0007). From FP-10, port hosts pass the same steps with a cookie of their own per host (ADR-0024). From FP-7, a browser tab that opens a workspace which is not running is sent to a start page of the app, after the same check (ADR-0025).

A cookie that leaks from a workspace pod (the user controls everything on port 8080) is valid only for that one workspace host. Workspace hosts and the app share one site (`appscape.xyz`), so `SameSite` does not protect the API: every write needs a CSRF token and a matching `Origin` (NF-03).

### RBAC (least privilege)

| ServiceAccount | Permissions |
| --- | --- |
| Web UI | `workspaceusers` and its status: all verbs; `workspaces`: all verbs in all namespaces; `workspacetemplates`: read, and from FP-8 create, update, patch and delete (not those of the chart, checked in code, ADR-0017); `imagerepositories`: all verbs (FP-11); `workspacebackups`: all verbs except update (FP-14); Secrets: read and write in the password namespace (passwords, from FP-11 repository tokens and from FP-17 the OIDC client secret) and in the pull-secret namespace; from FP-13 get, create, update and delete in the Git credential namespace (ADR-0021) and from FP-14 in the backup credential namespace (ADR-0022); from FP-9 `platformsettings`: get, list, watch, create, update; and in the system namespace read `<release>-keys` and the initial admin's Secret by name plus create (ADR-0014); Pods, Pod logs, Events, PVCs, StorageClasses: read; PVCs: delete (only retained volumes, checked in code, ADR-0005). No rights on Namespaces, NetworkPolicies, Deployments or Routes |
| Operator | Namespaces, NetworkPolicies, LimitRanges and, from FP-9, ResourceQuotas: manage; PVCs, Deployments, Services, HTTPRoutes in user namespaces: manage (granted cluster-wide, ADR-0015); StorageClasses: read (volume expansion, FP2-F-10); EndpointSlices in `default`: read (API server addresses, FP3-F-06); Pods: read (early failure, ADR-0018); Secrets: manage, to read the pull Secrets in the pull-secret namespace and the Git credential Secrets in the Git credential namespace and to manage the copies `ws-pull-<name>` and `ws-git-credentials` in user namespaces (granted cluster-wide, its cache holds only these, FP-11, FP-13, ADR-0019, ADR-0021), likewise the backup targets and `ws-backup-credentials` (FP-14, ADR-0022); Jobs in user namespaces: manage, and `workspacebackups`: also create and delete, for scheduled and imported backups and the retention (FP-14); custom resources: read, patch (finalizers only, and from FP-7 `spec.running: false` of idle workspaces, ADR-0025), update status and finalizers; Events (`events.k8s.io`): create and patch; Leases and Events in the system namespace (leader election) |
| Workspace pods | No ServiceAccount token mounted |

Users never get cluster credentials.

## 5. Resource model

API group `ide.appscape.xyz`, version `v1alpha1`. The API may change incompatibly until version 1.0; release notes name every change.

### WorkspaceUser (cluster-scoped)

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: WorkspaceUser
metadata:
  name: alice                  # username: immutable, part of namespace and hosts
spec:
  displayName: Alice Example
  email: alice@appscape.xyz
  role: user                   # user | image-maintainer (FP-11) | admin
  disabled: false
  dotfilesRepo: https://github.com/alice/dotfiles.git   # FP-12, optional, set by the user
  limits:                      # FP-9, optional: replaces the default of the installation (ADR-0026)
    workspaces: 5              # each field is optional; a missing one is unlimited
    cpu: "8"                   # total of the running workspaces, with their Docker sidecars
    memory: 16Gi
    storage: 100Gi             # all home volumes, also retained ones
  auth:
    type: oidc                 # local | oidc, immutable (ADR-0003)
    oidc:                      # only for type oidc
      issuer: https://login.appscape.xyz/realms/dev
      subject: 2f1c6a0e-…
    # local:                   # only for type local
    #   passwordSecretRef: { name: user-alice-password }
status:
  namespace: ws-alice
  mustChangePassword: false    # local users only
  sessionsValidAfter: "2026-12-04T09:00:00Z"
  lastLogin: "2026-12-04T09:12:00Z"
  backup:                      # FP-14, state of the backup target, without keys or password
    targetID: k3j5…
    revision: 9x2m…
    phase: Ready               # Checking | Ready | Failed (with message)
  conditions: []               # NamespaceReady
```

### WorkspaceTemplate (cluster-scoped, maintained by admins)

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: WorkspaceTemplate
metadata:
  name: python-dev
spec:
  displayName: Python Development
  description: Python 3.12, uv, Node, kubectl
  image: ghcr.io/appscape/devbox-python:1.0.0@sha256:…   # SHOULD carry a digest
  defaults:
    cpu: "1"
    memory: 2Gi
    storage: 10Gi
  limits:                      # upper bounds a user may choose
    cpu: "4"
    memory: 8Gi
    storage: 50Gi
  deprecated: false            # FP-8: not offered for new workspaces; existing ones keep it
  imageRepository: devboxes    # FP-11, optional: its pull credentials are used for the image
  docker:                      # FP-12, optional: Docker inside workspaces (ADR-0020)
    cpu: "2"                   # the Docker sidecar's CPU and memory, fixed by the template
    memory: 4Gi
  idleTimeout:                 # FP-7, optional: stop unused workspaces (ADR-0025)
    defaultMinutes: 60         # copied into new workspaces
    maxMinutes: 480            # optional upper bound; users cannot exceed it or switch it off
  env:
    - name: TZ
      value: Europe/Berlin
```

Admins maintain templates through the Helm values, with `kubectl`, or from FP-8 in the UI; templates from the Helm values are read-only in the UI (ADR-0017). Every user may use every template that is not deprecated.

### ImageRepository (cluster-scoped, FP-11)

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: ImageRepository
metadata:
  name: devboxes               # template name rules (section 4)
spec:
  provider: github             # github | gitea, immutable
  url: https://github.com/acme/devbox-images   # HTTPS, immutable; the registry follows from it
  branch: main
  tokenSecretRef:              # in the password namespace; written by the web UI
    name: imagerepo-devboxes-token
  pullSecretRef:               # optional, in the pull-secret namespace
    name: imagerepo-devboxes-pull
```

The resource has no status: the registry follows from the URL (`ghcr.io/<owner>` or `<Gitea host>/<owner>`), and image definitions, build runs and digests are read live from the provider and the registry; the resource holds only the link (ADR-0019). The repository name follows `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`, so the derived Secret names stay short.

### Workspace (namespaced)

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: Workspace
metadata:
  name: backend
  namespace: ws-alice
  annotations:                 # set by the web UI when needed
    # ide.appscape.xyz/delete-data: "true"          (ADR-0005)
    # ide.appscape.xyz/adopt-volume: "true"         (ADR-0005)
    # ide.appscape.xyz/restart-requested-at: "…"    (restart)
spec:
  owner: alice                 # WorkspaceUser name, immutable, must match the namespace
  template: python-dev
  image: ghcr.io/appscape/devbox-python:1.0.0@sha256:…   # copied from the template at creation
  running: true
  resources:
    cpu: "2"
    memory: 4Gi
  storage: 20Gi                # grow only, never shrink
  gitRepo: https://github.com/appscape/backend.git        # optional, HTTPS; private with Git credentials from FP-13
  dotfilesRepo: https://github.com/alice/dotfiles.git     # FP-12, optional, from the user's setting
  docker: { cpu: "2", memory: 4Gi }                       # FP-12, copied from the template
  backupSchedule: { frequency: weekly, hour: 3, weekday: 0 }   # FP-14, optional, UTC; daily | weekly
  restoreFrom: { backup: old-261227030000 }               # FP-14, optional, only at creation
  idleTimeoutMinutes: 60       # FP-7, optional, from the template's default; unset: never stops
status:
  phase: Running               # Pending | Restoring (FP-14) | Starting | Running | Stopping | Stopped | Failed
  observedGeneration: 3
  host: alice-backend.ide-workspace.appscape.xyz
  url: https://alice-backend.ide-workspace.appscape.xyz
  updateAvailable: false       # the template now points to another image (from FP-12: or Docker setting)
  backup:                      # FP-14
    nextTime: "2026-12-27T03:17:00Z"
    lastSuccessTime: "2026-12-20T03:17:00Z"
  restore: { phase: Completed }                           # FP-14, only with restoreFrom
  idle:                        # FP-7, only while a timeout applies or after an idle stop
    timeoutMinutes: 60         # the timeout that applies: the workspace's, at most the template's
    lastActivity: "2026-12-29T09:12:00Z"
    # stoppedAt: "2026-12-29T10:13:00Z"         # the operator stopped it; cleared by the next start
    # message: "…"             # why the use is unknown; the workspace keeps running
  conditions: []               # TemplateFound, OwnerActive, VolumeReady, PodReady, RouteReady
```

### PlatformSettings (cluster-scoped, FP-9)

Settings that admins change in the UI (ADR-0027). There is at most one, named `default`; without it, or without a block, the Helm values apply.

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: PlatformSettings
metadata:
  name: default
spec:
  userLimits:                  # optional: replaces the Helm value userLimits as a whole
    workspaces: 5
    cpu: "8"
    memory: 16Gi
    storage: 100Gi
  egress:                      # optional: replaces the Helm value operator.egressBlockedCIDRs as a whole
    blockedCIDRs: [10.0.0.0/8, 172.16.0.0/12, 169.254.0.0/16]
  containerDefaults:           # optional: replaces the Helm value operator.limitRange as a whole
    cpu: 500m
    memory: 512Mi
  oidc:                        # from FP-17, optional: replaces the Helm value webui.oidc as a whole (ADR-0028)
    enabled: true              # false turns OIDC off and keeps the settings
    issuer: https://login.example.org/realms/main
    clientID: ide-workspaces
    clientSecretRef:           # Secret in the password namespace, key client-secret
      name: oidc-client-x7k2p
    displayName: Example SSO   # "Sign in with ..."
    scopes: []                 # empty: openid email profile, plus the groups claim if needed
    groupsClaim: groups
    allowedDomains: [example.org]
    allowedGroups: []
    caCertificate: ""          # optional: PEM of a private CA
```

### WorkspaceBackup (namespaced, FP-14)

```yaml
apiVersion: ide.appscape.xyz/v1alpha1
kind: WorkspaceBackup
metadata:
  name: backend-261227031700
  namespace: ws-alice
  annotations:
    # ide.appscape.xyz/delete-data: "true"        # also delete the snapshot, set by the web UI
spec:                          # immutable
  workspace: backend           # may be deleted since
  trigger: scheduled           # manual | scheduled
  # imported: { snapshotID, time, size }          # set by the operator for a snapshot it found
status:
  phase: Completed             # Pending | Running | Completed | Failed
  snapshotID: 506c7576aabbccdd
  size: 734003200              # bytes
  startTime: "2026-12-27T03:17:02Z"
  endTime: "2026-12-27T03:18:40Z"
  message: ""                  # the failure, or a warning
```

### Validation

- OpenAPI schema plus CEL rules (`x-kubernetes-validations`): name formats of section 4, `spec.owner` and `spec.auth.type` immutable, `spec.storage` grow-only (CEL quantity library), the auth block matching `auth.type`, positive resource quantities.
- Template limits and image rules are enforced by the web UI's API in release 0.1.0; a validating webhook for `kubectl` users stays in the outlook.
- CEL rules in a CRD cannot see `metadata.namespace`, so `spec.owner` matching the namespace `ws-<owner>` is checked by the operator (FP2-F-05) and the web UI's API, not at admission.

### Child resources of a workspace

| Resource | Name | Essentials |
| --- | --- | --- |
| PVC | `ws-<name>-home` | StorageClass from operator configuration, `ReadWriteOnce`, size `spec.storage`; no ownerReference (ADR-0005) |
| Deployment | `ws-<name>` | `replicas: running and owner not disabled ? 1 : 0` (ADR-0007), strategy `Recreate`; ownerReference to the Workspace |
| Service | `ws-<name>` | ClusterIP, port 8080; ownerReference |
| HTTPRoute | `ws-<name>` | host `<username>-<name>.<base domain>`, attached to the `workspaces` listener; ownerReference |
| HTTPRoute | `ports-<name>` | From FP-10: `*.<base domain>` with a match on the `Host` header for `<port>-<host ID>.<base domain>`, attached to the `workspaces` listener, to the same Service; ownerReference (ADR-0024) |
| Secret | `ws-pull-<image repository>` | From FP-11, only while a workspace of the namespace uses a template with that image repository and pull credentials: a copy of its pull Secret, referenced in `imagePullSecrets` (ADR-0019) |
| Secret | `ws-git-credentials` | From FP-13, per user namespace while the user has Git credentials: their copy in Git's credential-store format, mounted read-only into the workspace pods (ADR-0021) |
| Secret | `ws-backup-credentials` | From FP-14, per user namespace while the user has a backup target: the environment of the backup Jobs; no workspace pod uses it (ADR-0022) |
| Job | `ws-backup-…`, `ws-forget-…`, `ws-restore-…` | From FP-14, one at a time per user; the operator deletes each after reading its report (ADR-0022) |
| ResourceQuota | `workspace-limits`, `workspace-running` | From FP-9, per user namespace and only while a limit applies: number of workspaces and storage; CPU and memory of the running workspaces (ADR-0026) |

**Pod spec:**

- Container `ide` runs `spec.image`; the operator sets the args `code-server --bind-addr 0.0.0.0:8080 --auth none --disable-telemetry --disable-update-check /home/coder/project` and keeps the image's entrypoint, which seeds the home first (ADR-0008).
- Resources: requests equal limits, from `spec.resources`.
- `securityContext`: `runAsUser: 1000`, `runAsGroup: 1000`, `runAsNonRoot: true`, `allowPrivilegeEscalation: false`, all capabilities dropped, `seccompProfile: RuntimeDefault`; pod `fsGroup: 1000`; `automountServiceAccountToken: false`.
- The home volume is mounted at `/home/coder`.
- An init container clones `spec.gitRepo` into `/home/coder/project` only while that directory is empty; the URL is passed in an environment variable, never interpolated into a script; a failed clone is logged and does not block the start (ADR-0008).
- Readiness and liveness probes on code-server's `/healthz`.
- Environment from the template's `env`, plus `IDE_WORKSPACE=<workspace name>`; while the template is missing, the operator keeps the environment of the running pod, so deleting a template restarts nothing.
- From FP-12, an init container `dotfiles` applies `spec.dotfilesRepo` once (FP12-F-07), and workspaces with `spec.docker` get `hostUsers: false` and the native sidecar `docker` with rootless `dockerd` (FP12-F-03, ADR-0020). The container `ide` keeps the security context above in both cases.
- From FP-13, the containers `ide`, `git-clone` and `dotfiles` mount the optional Secret `ws-git-credentials` read-only at `/var/run/ide-workspaces/git` and get a read-only Git credential helper through `GIT_CONFIG_*` (FP13-F-06, ADR-0021).
- From FP-10, the args contain `--proxy-domain {{port}}-<host ID>.<base domain>`, and the environment the variable that lets Vite accept hosts of the base domain (FP10-F-03, ADR-0024).

### Workspace image

- One base image with code-server, extended per template; everything a user needs permanently lives in the image, because only `/home/coder` survives a restart.
- Base: `debian:trixie-slim` (Debian 13; pinned in the image's Dockerfile) with code-server from the official release; user `coder` with UID/GID 1000 and home `/home/coder`.
- An entrypoint (`tini -- ide-entrypoint`) seeds `/home/coder` (shell rc files, VS Code settings) once, guarded by a marker file and without overwriting existing files, so user changes are never overwritten (ADR-0008).
- VS Code Workspace Trust stays on: a cloned repository opens in Restricted Mode until the user trusts it, so its tasks and workspace settings do not run code unasked (FP6-F-05, 2026-12-08).
- Tools per template: git, curl, a language toolchain, kubectl/helm as needed; extensions preinstalled at build time.
- From FP-11, further images are composed in a linked Git repository from this base image and Dev Container Features, and built by that repository's CI; they keep the base image's user, entrypoint and code-server.
- From FP-16, such an image may carry VS Code extensions, as built-in extensions of code-server, and default editor settings. Both stay outside the home volume (ADR-0023).
- From FP-19, such an image may carry command-line tools under `/opt/ide-tools`, linked into `/usr/local/bin` (ADR-0030).
- From FP-10, `localhost` prefers IPv4 in the base image, so code-server reaches dev servers that listen on `localhost` only (ADR-0024).

## 6. Feature packs

Release 0.1.0 consists of FP-0 to FP-6, which together cover phases 1 to 4 of the concept draft in full. Each pack ends in a working, tested state with a demo on a local kind cluster.

| Pack | Content | Depends on |
| --- | --- | --- |
| FP-0 | Project scaffold | – |
| FP-1 | Custom resources and validation | FP-0 |
| FP-2 | Operator core and base image | FP-1 |
| FP-3 | Gateway, TLS and network isolation | FP-2 |
| FP-4 | Users and authentication | FP-3 |
| FP-5 | Workspace UI and API | FP-4 |
| FP-6 | Release 0.1.0: Helm chart, end-to-end tests, install guide | FP-5 |
| FP-8 | Administration in the UI | FP-6 |
| FP-11 | Image management, stage 1 | FP-8 |
| FP-12 | Developer extras: Docker inside workspaces, dotfiles, devcontainer.json import | FP-11 |
| FP-13 | Private Git repositories | FP-12 |
| FP-14 | Backups of home volumes to S3 | FP-13 |
| FP-16 | Editor extensions and settings in images | FP-11, FP-12 |
| FP-10 | Port forwarding for dev servers | FP-4, FP-5 |
| FP-7 | Idle shutdown | FP-3, FP-5, FP-8 |
| FP-9 | Limits per user and platform settings | FP-5, FP-8, FP-12, FP-14 |
| FP-17 | OIDC in the UI | FP-4, FP-9 |
| FP-19 | Command-line tools in images | FP-11, FP-16 |
| FP-18 | Feature search | FP-11, FP-12 |

Release 0.2.0 consists of FP-7 to FP-14 and FP-16 to FP-19. After release 0.1.0 the packs follow the order in the decisions (section 8): FP-7 to FP-14 and FP-16 to FP-19 are specified below, the further packs are in the outlook.

### FP-0: Project scaffold

**Goal:** an empty but fully wired repository on which all further packs build.

- **FP0-F-01** MUST set up one Go module `github.com/alirionx/ide-workspaces` with the binaries `cmd/operator` and `cmd/webui`, scaffolded with kubebuilder, sharing `api/v1alpha1`.
- **FP0-F-02** MUST set up the SPA in `web/` (Vue 3, Vite, TypeScript strict, Vuetify, Pinia, Vue Router, pnpm, ESLint, Prettier, Vitest), embedded into the web UI binary via `go:embed`; in development Vite proxies `/api` to the backend.
- **FP0-F-03** MUST provide `/healthz` and `/readyz` on both binaries and `GET /api/health` on the web UI; the SPA shows the base layout (light and dark theme) and calls it.
- **FP0-F-04** MUST provide multi-stage Dockerfiles for the operator and the web UI (non-root, minimal runtime image).
- **FP0-F-05** MUST provide Makefile targets `generate`, `manifests`, `build`, `lint` (golangci-lint, ESLint, Prettier, vue-tsc, helm lint), `test` (Go unit and envtest, Vitest), `web`, `docker-build`, `kind-up`, `kind-down`, `kind-deploy`, `check-generated`.
- **FP0-F-06** MUST provide a GitHub Actions pipeline for lint, tests and image builds; images go to GHCR on `main` and on tags.
- **FP0-F-07** MUST provide `hack/kind/` that creates a kind cluster with a NetworkPolicy-capable CNI, Envoy Gateway and cert-manager with a self-signed CA. The local base domain is `ide-workspace.127.0.0.1.nip.io` (resolves to 127.0.0.1 also for second-level names, checked 2026-12-04; `localtest.me` answers with `::1` first); the gateway is reachable on the host's ports 80 and 443, and CoreDNS rewrites the base domain to the gateway inside the cluster, so pods (e.g. the backend calling the Dex issuer) reach the same URLs as the browser.
- **FP0-F-08** MUST create `versions.yaml` with every pinned version and the date it was verified (kind node image, Envoy Gateway with its Gateway API, cert-manager, Dex, code-server, build tools). Versions with a native home stay there and are not copied: Go and Go modules in `go.mod`, Node, pnpm and npm packages in `web/package.json`, base images in the Dockerfiles.
- **FP0-F-09** MUST provide a Helm chart skeleton `charts/ide-workspaces` that deploys both binaries, with `imagePullSecrets` support (for private registries; the repository and its GHCR packages are public since 2026-12-08); later packs extend it. In kind, images are loaded with `kind load docker-image`.
- **FP0-F-10** SHOULD set up Renovate and a gitleaks secret scan (`make secrets-scan`). Since 2026-12-08 Renovate runs locally only (`make versions-report`, ADR-0016).

**Acceptance criteria**

- [x] `make lint test` passes locally (2026-12-04) and in CI (to be confirmed with the first CI run after the push).
- [x] `make kind-up` creates the local cluster with Envoy Gateway and cert-manager ready (also checked: host ports 80/443 and the CoreDNS rewrite with a temporary Gateway and the local CA).
- [x] `helm install` of the chart into kind starts both binaries; the SPA shows "Backend: OK" (`make kind-deploy`).
- [x] `make docker-build` produces both images.

### FP-1: Custom resources and validation

**Goal:** the three custom resources exist with their validation, and the naming rules are implemented once.

- **FP1-F-01** MUST define `WorkspaceUser`, `WorkspaceTemplate` and `Workspace` as in section 5 with kubebuilder markers, status subresource and printer columns (phase, host, owner, template, age).
- **FP1-F-02** MUST enforce the validation rules of section 5 with OpenAPI and CEL, with readable messages.
- **FP1-F-03** MUST implement `internal/naming` as pure functions: username check and reserved names, username proposal from an email address, namespace, host ID, hosts, child resource names; with table-driven tests.
- **FP1-F-04** MUST ship valid and invalid sample resources in `config/samples`.
- **FP1-F-05** MUST test the validation with envtest: every valid sample is accepted, every invalid one is rejected with the expected message.
- **FP1-F-06** MUST ship the CRDs in the Helm chart.
- **FP1-F-07** MUST record the minimum Kubernetes version (CEL features used) in `versions.yaml`.

**Acceptance criteria**

- [x] `make install` applies the CRDs to kind; the samples are accepted or rejected as specified.
- [x] Changing `spec.owner`, changing `spec.auth.type` and shrinking `spec.storage` are rejected by the API server.
- [x] The naming tests cover reserved names, maximum lengths and the username proposal (e.g. `First.Last@x.org` → `firstlast`).

### FP-2: Operator core and base image

**Goal:** a `Workspace` created with `kubectl` becomes a running code-server with a persistent home.

- **FP2-F-01** MUST reconcile each `WorkspaceUser` into the namespace `ws-<username>` with labels (including the Pod Security Admission profile `restricted`, which workspace pods meet; from FP-12 `privileged` is enforced while the user has a workspace with Docker, ADR-0020) and a LimitRange, and report `NamespaceReady` (ADR-0004).
- **FP2-F-02** MUST block the deletion of a `WorkspaceUser` with a finalizer while the user namespace still holds workspaces or retained volumes (condition with the reason); once it is empty, the operator deletes the namespace.
- **FP2-F-03** MUST stop the workspaces of a disabled owner as in ADR-0007: scale their Deployments to 0 without changing `spec.running`, report phase `Stopped` with condition `OwnerActive=False` (reason `OwnerDisabled`), and restore the state of `spec.running` when the owner is enabled again. This is the operator part of FP4-F-17.
- **FP2-F-04** MUST reconcile each `Workspace` into PVC, Deployment and Service as in section 5, idempotently with server-side apply (field manager `ide-operator`).
- **FP2-F-05** MUST check that `spec.owner` matches the namespace's user and otherwise set phase `Failed`.
- **FP2-F-06** MUST treat a `Workspace` as self-contained: image, resources and storage come from its spec only (the web UI copies them from the template at creation, FP5-F-12). A missing template sets condition `TemplateFound=False` as a warning, and the workspace keeps running its `spec.image`.
- **FP2-F-07** MUST set `status.updateAvailable` when the template's image differs from `spec.image`.
- **FP2-F-08** MUST start and stop via `spec.running` (replicas 1 or 0); restart via the annotation `ide.appscape.xyz/restart-requested-at`, copied into the pod template.
- **FP2-F-09** MUST derive `phase`, `observedGeneration` and the conditions `VolumeReady` and `PodReady` from the child resources; a container that crash-loops, cannot pull its image or has an invalid configuration sets phase `Failed` at once with the kubelet's message (ADR-0018).
- **FP2-F-10** MUST grow the PVC when `spec.storage` grows; if the StorageClass does not allow expansion, set `VolumeReady=False` with a clear reason.
- **FP2-F-11** MUST handle deletion with the finalizer `ide.appscape.xyz/cleanup` as in ADR-0005: delete the PVC only with `ide.appscape.xyz/delete-data: "true"`, otherwise label it as retained; a new workspace adopts a retained volume of the same name only with `ide.appscape.xyz/adopt-volume: "true"`, otherwise phase `Failed` with condition `VolumeConflict`.
- **FP2-F-12** MUST build the pod as in section 5 (security context, command, probes, init container for the Git clone).
- **FP2-F-13** MUST build all child resources in pure functions in `internal/builder` with golden-file tests, and cover the reconcilers with envtest.
- **FP2-F-14** MUST provide the base image `images/devbox-base` (code-server, user `coder`, entrypoint that seeds the home, ADR-0008) and build it in CI.

**Acceptance criteria**

- [x] A sample `Workspace` reaches `Running`; `kubectl port-forward` opens code-server with a working terminal.
- [x] Stop and start keep files in `/home/coder`; restart replaces the pod.
- [x] Deleting without `delete-data` keeps the PVC labelled as retained; a new workspace of the same name fails with `VolumeConflict` until it carries `adopt-volume`, then reuses the data.
- [x] Deleting with `delete-data` removes the PVC.
- [x] Deleting the template leaves the workspace running with `TemplateFound=False`.
- [x] A `WorkspaceUser` with workspaces cannot be deleted; without them its namespace disappears.

### FP-3: Gateway, TLS and network isolation

**Goal:** every workspace is reachable at its own HTTPS host, and workspaces are isolated from each other.

- **FP3-F-01** MUST ship the Gateway with the listeners `app` and `workspaces` as in section 4 (GatewayClass, base domain and certificate from Helm values) and an HTTP-to-HTTPS redirect.
- **FP3-F-02** MUST create the HTTPRoute `ws-<name>` per workspace, write `status.host` and `status.url`, and derive `RouteReady` from the route status.
- **FP3-F-03** MUST let the `workspaces` listener accept routes only from namespaces labelled as user namespaces.
- **FP3-F-04** MUST configure WebSocket-friendly timeouts, no request timeout and the maximum stream duration (section 4, ADR-0007, ADR-0009) through Envoy Gateway policies on the Gateway.
- **FP3-F-05** MUST issue the wildcard certificate with cert-manager: self-signed CA in kind, Let's Encrypt with Cloudflare DNS-01 through Helm values in production.
- **FP3-F-06** MUST reconcile the NetworkPolicies of each user namespace as in section 4 (Envoy namespace and blocked ranges configurable; API server addresses detected).
- **FP3-F-07** MUST NOT expose the `workspaces` listener beyond the local kind cluster until FP-4 adds extAuth (code-server runs with `--auth none`).
- **FP3-F-08** MUST verify the Gateway API and Envoy Gateway resources and fields against the pinned versions and record them in `versions.yaml`.
- **FP3-F-09** MUST configure the access log of the `workspaces` listener to record the path without the query string (ADR-0007).
- **FP3-F-10** MUST let the Helm values set `spec.infrastructure.annotations` of the Gateway, so load balancers such as kube-vip or MetalLB can take a fixed address from the proxy Service.

**Acceptance criteria**

- [x] `https://alice-backend.<base domain>` serves code-server over TLS in kind.
- [x] The terminal stays connected for more than ten minutes without input.
- [x] A pod in `ws-alice` cannot reach a pod in `ws-bob`, the Kubernetes API or `169.254.169.254`, but reaches the internet.
- [x] A route in a namespace without the user-namespace label is not accepted by the listener.
- [x] A request to a workspace host with a query string appears in the access log without the query.

### FP-4: Users and authentication

**Goal:** only signed-in users reach the app, and only owners and admins reach a workspace.

- **FP4-F-01** MUST provide local users: `WorkspaceUser` with `auth.type: local`, argon2id password hash in a Secret in the password namespace (ADR-0014), minimum length 12, change of the own password.
- **FP4-F-02** MUST create the initial admin from a Secret (Helm value) on first start when no admin exists, and force a password change on first sign-in.
- **FP4-F-03** MUST provide OIDC sign-in (authorization code with PKCE; state and nonce in a short-lived cookie); issuer, client ID and client secret come from Helm values and a Secret. OIDC is optional; without it only local sign-in is shown.
- **FP4-F-04** MUST create a `WorkspaceUser` with role `user` on the first OIDC sign-in: the backend proposes a username from the email address, the user confirms or changes it once; it is unique, checked against the naming rules and immutable. The OIDC identity is linked by issuer and subject.
- **FP4-F-05** SHOULD let admins restrict OIDC self sign-up to configured email domains and/or groups; others get a clear refusal.
- **FP4-F-06** MUST keep exactly one auth source per user and never link accounts by email address (ADR-0003).
- **FP4-F-07** MUST manage the admin role only in the app; OIDC groups never grant it.
- **FP4-F-08** MUST keep the app session in an encrypted, signed `__Host-` cookie (HttpOnly, Secure, SameSite=Lax, 12 hours) without a server-side session store, so it works across replicas.
- **FP4-F-09** MUST implement workspace access as in section 4 and ADR-0002: extAuth `SecurityPolicy` on the `workspaces` listener, `/authz`, host-bound one-time tokens of at most 60 seconds, host-only workspace cookies, owner-or-admin check.
- **FP4-F-10** MUST verify early in the pack how Envoy Gateway passes `302` and `Set-Cookie` of a denied extAuth response to the client; if it does not, route `/.ide-auth/` of each workspace host to the backend instead, and record the result in an ADR.
- **FP4-F-11** MUST refuse access for disabled users and for cookies issued before `status.sessionsValidAfter`; sign out everywhere, password changes and disabling set this timestamp.
- **FP4-F-12** MUST provide the user administration for admins: list, create local users, set role, disable and enable, reset password (forces a change), delete (refused while workspaces or retained volumes exist).
- **FP4-F-13** MUST provide `GET /api/me` and the sign-in, sign-out and onboarding pages in the SPA.
- **FP4-F-14** MUST rate-limit sign-in attempts per client address and username.
- **FP4-F-15** SHOULD provide `make dex-up` with Dex and test users in kind.
- **FP4-F-16** MUST validate redirect targets: `rd` of `/auth/workspace` only as an `https` URL of an existing workspace host under the base domain, `rd` of the callback only as an absolute path (ADR-0007).
- **FP4-F-17** MUST stop the workspaces of a disabled owner (ADR-0007); the operator part is implemented in FP-2 (FP2-F-03), FP-4 verifies it end to end together with disabling in the UI.
- **FP4-F-18** MUST log an audit event (user, workspace, owner) when `/authz` issues a workspace cookie to a user who is not the owner, once per cookie (ADR-0007).
- **FP4-F-19** MUST never log callback tokens or cookies in the backend (NF-01).

**Acceptance criteria**

- [x] Unauthenticated calls to `/api/*` (except health and sign-in) return 401.
- [x] The initial admin signs in, must change the password, and creates a local user.
- [x] An OIDC user (Dex) signs in for the first time, picks a username and gets the namespace `ws-<username>`.
- [x] A second user gets 403 on Alice's workspace URL; an admin gets in.
- [x] A workspace cookie copied to another workspace host is refused.
- [x] After disabling a user or "sign out everywhere", the next request to a workspace is refused.
- [x] Unit tests cover `/authz` for owner, admin, stranger, disabled user, expired cookie, wrong host and replayed token.
- [x] Disabling a user closes their open workspace terminal; enabling them again restores the previous running state (envtest for the operator part).
- [x] `rd` values pointing to a foreign host, a non-workspace host, `http`, or a protocol-relative path (`//evil.example`) are refused (table-driven test).
- [x] An admin opening Alice's workspace produces exactly one audit event per cookie.

### FP-5: Workspace UI and API

**Goal:** users manage their workspaces completely in the browser.

- **FP5-F-01** MUST provide the REST API below (JSON, session cookie, CSRF token on writes), deriving the user and the namespace from the session only.
- **FP5-F-02** MUST show a dashboard with the user's workspaces as cards: status, template, image, resources, *Open* button, "Update available" badge.
- **FP5-F-03** MUST provide a create wizard: template, name (live check, host preview), CPU, memory and storage within the template's limits, optional Git repository; before creating, a preview of the resulting `Workspace` (server-side dry run).
- **FP5-F-04** MUST provide start, stop and restart; actions that restart a running workspace ask for confirmation.
- **FP5-F-05** MUST let users change the image: to the template's current image (one click from the badge) or to another template, which sets `spec.template` and `spec.image` and checks the resources against the new limits; with a diff preview.
- **FP5-F-06** MUST let users resize CPU and memory within the template limits, and grow storage; storage growth is disabled with a hint when the StorageClass does not allow expansion; with a diff preview.
- **FP5-F-07** MUST provide **Settings** with the resources (FP5-F-06) and the Git repository for the first clone (hint: only used while the project directory is empty).
- **FP5-F-08** MUST show diagnostics: events of the workspace's pod and PVC, and the last lines of the init container and code-server logs.
- **FP5-F-09** MUST delete with a checkbox "also delete data" (sets `delete-data`), list the user's retained volumes with size and date, delete them, and offer to reuse a retained volume when a workspace of the same name is created (sets `adopt-volume`).
- **FP5-F-10** MUST update lists and status live through server-sent events from informer watches, reconnecting automatically; the `app` listener keeps Envoy's 15-second request timeout, so the event stream needs a policy without request timeout and heartbeats within Envoy's 5-minute stream idle timeout (ADR-0009).
- **FP5-F-11** MUST show a read-only YAML view (Monaco) of the `Workspace`, its home volume and its pods; Deployment, Service and HTTPRoute stay out, as the web UI has no rights on them (ADR-0013).
- **FP5-F-12** MUST copy image, resources and storage from the template (defaults, or the values chosen within the limits) into a new `Workspace`, so the resource is self-contained (FP2-F-06), and MUST validate every write against the template limits, the naming rules and the image rule (only the current image of an existing template) before writing; writes use server-side apply with field manager `ide-webui`.
- **FP5-F-13** MUST translate Kubernetes API errors into understandable messages; the original error stays expandable.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/me` | Current user and role |
| GET | `/api/templates` | List templates |
| GET | `/api/workspaces` | My workspaces |
| POST | `/api/workspaces?dryRun=true` | Create workspace, or preview it |
| GET | `/api/workspaces/{name}` | Details and status |
| PATCH | `/api/workspaces/{name}?dryRun=true` | Change `running`, resources, storage, template and image, settings; or preview the change |
| POST | `/api/workspaces/{name}/restart` | Restart |
| DELETE | `/api/workspaces/{name}?deleteData=true` | Delete |
| GET | `/api/workspaces/{name}/diagnostics` | Events and startup logs |
| GET | `/api/workspaces/{name}/yaml` | YAML of the workspace and its child resources |
| GET | `/api/volumes` | My retained volumes |
| DELETE | `/api/volumes/{name}` | Delete a retained volume |
| GET | `/api/events` | SSE stream of my workspaces' changes |
| GET, POST, PATCH, DELETE | `/api/users[/{name}]` | User administration (admins, FP-4) |
| GET | `/authz` | extAuth endpoint (internal) |

**Acceptance criteria**

- [x] In the browser a user creates a workspace (with preview), opens it, stops, starts and restarts it.
- [x] Resize, image update and template switch work with diff preview and keep `/home/coder`.
- [x] Deleting with and without data behaves as in FP-2; retained volumes are listed, deleted or reused.
- [x] Status changes appear without reload.
- [x] A failing image (e.g. a wrong tag) shows the events in the diagnostics.
- [x] Through the API, a user can neither read nor change another user's workspaces (404), and cannot exceed template limits or set a foreign image (422).

### FP-6: Release 0.1.0

**Goal:** the platform installs on a real cluster from the chart and the documentation.

- **FP6-F-01** MUST complete the Helm chart: CRDs, both deployments (web UI with at least two replicas and a PodDisruptionBudget), least-privilege RBAC as in section 4, Gateway, Envoy Gateway policies, Certificate, optional Let's Encrypt `Issuer` (ADR-0009), initial admin, OIDC settings, sample templates (`workspaceTemplates`), and a `values.schema.json`.
- **FP6-F-02** MUST provide `docs/install.md`: prerequisites (Kubernetes version, Envoy Gateway, cert-manager, StorageClass, NetworkPolicy-capable CNI), Cloudflare DNS and API token, OIDC client setup, initial admin, upgrade notes.
- **FP6-F-03** MUST provide a Playwright end-to-end test of the main flow on kind (sign-in, create, open, stop, start, delete; 403 for a second user), run in CI.
- **FP6-F-04** MUST provide `docs/architecture.md` explaining the flows (reconcile, sign-in, workspace access).
- **FP6-F-05** MUST pass a security review against NF-01 to NF-07 and a gitleaks scan.
- **FP6-F-06** MUST publish version 0.1.0: images on GHCR, chart version 0.1.0, release notes.

**Acceptance criteria**

- [x] The security review against NF-01 to NF-07 and the gitleaks scan pass ([security-review-0.1.0.md](security-review-0.1.0.md), 2026-12-08).
- [x] A fresh install on kind following only `docs/install.md` works end to end (fresh clone of `v0.1.0`, "Trying it on kind" with the published chart and images, main flow passed, 2026-12-08).
- [x] The Playwright test passes in CI (job "End-to-end (kind, Playwright)" on `main` and on the tag `v0.1.0`, 2026-12-08).
- [x] The chart passes `helm lint` and installs with the default values plus base domain and initial admin (`oci://ghcr.io/alirionx/charts/ide-workspaces` 0.1.0, 2026-12-08).

### FP-8: Administration in the UI

**Goal:** admins manage every workspace and the templates in the browser, without `kubectl` (US-09, US-10).

- **FP8-F-01** MUST provide the admin API below. Every route checks the admin role in the backend; the owner comes from the path only on these routes and only after that check. All rules of FP-5 apply unchanged: template limits, naming, image rule, dry-run previews, data safety on delete (ADR-0017).
- **FP8-F-02** MUST show admins a page "All workspaces": a table of the workspaces of all users with owner, name, phase, template, image, resources and age; filters by owner, phase and template, and a text search; live updates through an event stream of all namespaces (as FP5-F-10).
- **FP8-F-03** MUST let admins start, stop, restart, resize, grow storage, change template and image, change settings, delete with or without data, and open diagnostics and the YAML view of any workspace, with the dialogs, previews and confirmations of FP-5.
- **FP8-F-04** MUST let admins create a workspace for another user, choosing the owner in the create wizard; refused with a clear message while the user is disabled or their namespace does not exist yet.
- **FP8-F-05** MUST let admins list and delete the retained volumes of any user, and reuse one when creating a workspace for that user.
- **FP8-F-06** MUST log every admin change to another user's workspace or volume, and every template change, as an audit event with the acting admin, the owner and the change (NF-21).
- **FP8-F-07** MUST provide a template administration: a list with the number of workspaces using each template; create and edit (display name, description, image, defaults, limits, environment variables) with validation (defaults within limits, a valid image reference, names as in section 5); deprecate and restore; delete only while no workspace uses the template.
- **FP8-F-08** MUST show the templates of the Helm values read-only, marked as managed by Helm; the API refuses to change or delete them (409).
- **FP8-F-09** MUST add `spec.deprecated` to `WorkspaceTemplate`: deprecated templates are not offered in the create wizard or for template switches (the template list marks them) and are refused there (422); existing workspaces keep running, stay changeable within the limits, and show a hint that their template is deprecated.
- **FP8-F-10** SHOULD extend the end-to-end test: an admin sees and stops another user's workspace, and creates, deprecates and deletes a template.

Changing a template's image marks the workspaces using it with "Update available" (FP2-F-07); lowered limits do not touch running workspaces, but their next change must fit.

**REST API (admins only)**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/admin/workspaces` | Workspaces of all users, with owner |
| GET | `/api/admin/events` | SSE stream of the changes of all workspaces |
| GET, POST | `/api/admin/users/{owner}/workspaces` | The owner's workspaces; create one for the owner (with `dryRun`) |
| GET, PATCH, DELETE | `/api/admin/users/{owner}/workspaces/{name}` | As `/api/workspaces/{name}`, for the owner |
| POST, GET | `/api/admin/users/{owner}/workspaces/{name}/{restart,diagnostics,yaml}` | As for `/api/workspaces/{name}` |
| GET, DELETE | `/api/admin/users/{owner}/volumes[/{name}]` | The owner's retained volumes |
| GET, POST | `/api/admin/templates` | All templates with source and usage; create |
| PATCH, DELETE | `/api/admin/templates/{name}` | Edit, deprecate, restore; delete while unused |

`GET /api/templates` marks deprecated templates; the create wizard and the template switch hide them, and the API refuses them there (422). They stay listed because the workspaces using them need their limits.

**Acceptance criteria**

- [x] An admin sees the workspaces of two users on "All workspaces", filters them, and status changes appear without reload (acceptance run on kind, 2026-12-09).
- [x] An admin stops, starts, resizes and deletes another user's workspace; each change appears in the audit log with the admin and the owner (acceptance run on kind, 2026-12-09; the audit event now carries the resources as well).
- [x] An admin creates a workspace for another user, who sees it on their dashboard and can open it (end-to-end test `admin-flow.spec.ts`).
- [x] An admin creates, edits, deprecates and deletes a template; a deprecated template is not offered for new workspaces; a template in use cannot be deleted (end-to-end test and acceptance run on kind: hidden in the wizard, 422 on create, 409 on deleting a template in use, 2026-12-09).
- [x] Templates from the Helm values are read-only in the UI and the API (end-to-end test; 409 on PATCH and DELETE on kind, 2026-12-09).
- [x] A user gets 403 on every admin route; table-driven unit tests cover every admin handler (`admin_workspaces_test.go`, `admin_templates_test.go`).

### FP-11: Image management

**Goal:** admins and image maintainers compose workspace images in the browser from the base image and Dev Container Features; the CI of a linked GitHub or Gitea repository builds them, and templates pin the result by digest, also for private registries (US-11). Stage 1 of the concept draft's image management; own components, the impact view and webhooks were dropped, the feature catalog search follows in FP-18 (ADR-0019, ADR-0029).

The Git repository is the source of truth: every save is a commit to the linked branch, and the platform never builds images itself. The web UI reads files, build runs and digests live from the provider and the registry; nothing of it is stored in custom resources.

- **FP11-F-01** MUST add the cluster-scoped `ImageRepository` resource (section 5) and the role `image-maintainer` to `WorkspaceUser`. Admins and image maintainers manage image repositories and images; templates stay with admins (FP-8).
- **FP11-F-02** MUST link a repository: provider (`github` or `gitea`), HTTPS URL, branch and a repository token (GitHub: fine-grained PAT with the repository permissions Contents, Workflows and Actions read and write, Metadata read; Gitea: access token with `write:repository`). The web UI checks the access before it saves, stores the token in a Secret in the password namespace (ADR-0014, ADR-0019) and never returns it. Images go to the provider's registry of the repository owner, derived from the URL: `ghcr.io/<owner>` for GitHub, pushed with the workflow's `GITHUB_TOKEN`; `<Gitea host>/<owner>` for Gitea.
- **FP11-F-03** MUST bootstrap a linked repository: the platform's build workflow (`.github/workflows/ide-images.yaml` or `.gitea/workflows/ide-images.yaml`, marked "managed by ide-workspaces, do not edit") and an `images/README.md`, each committed only when missing or outdated. For Gitea, whose job token cannot push to the package registry, the web UI also sets the repository Actions secrets `IDE_REGISTRY_USER` and `IDE_REGISTRY_TOKEN` from a registry token entered when linking.
- **FP11-F-04** MUST manage images: an image is one file `images/<name>/devcontainer.json` with a base image (default: `ide-workspaces-devbox-base` of the installed release), Dev Container Features with options, `remoteUser: coder`, and `customizations.ide-workspaces` with version and description. List, create, edit and delete images; every save is one commit with a message naming the user, and must raise the semantic version, so a tag is never rebuilt with other content. The dialog has the steps Basics, Features, Tools, Editor and Preview, which open in any order; a step with an error is marked, and the preview needs all of them to be valid. A JSON preview shows the file before saving (NF-09).
- **FP11-F-05** MUST build through the repository's CI: the workflow builds each changed image on a push to the branch, and one image on a manual dispatch, with the devcontainer CLI, and pushes `<registry>/<name>:<version>` plus `:sha-<commit>`. Images saved shortly after each other are all built: no push waits for or replaces the build of another. The UI shows the last builds per image with status, commit and a link to the run, refreshed while a build runs, and offers a rebuild button (workflow dispatch).
- **FP11-F-06** MUST resolve the digest of a built version from the registry (OCI distribution API, with the pull credentials if set) and let admins use it in a template: "Use in template" sets `spec.image` to `<registry>/<name>:<version>@sha256:…` and `spec.imageRepository` of a template that Helm does not manage, with a diff preview; workspaces of the template then show "Update available" (FP2-F-07). The template dialog offers the same: with an image repository chosen, its **Image** field lists the images of the repository with version and build state, and pins the chosen one; a version that is not in the registry is refused, and any other image can still be entered.
- **FP11-F-07** MUST support private registries: an image repository may carry pull credentials (registry user and token, e.g. a GitHub PAT (classic) with `read:packages`, because GHCR accepts no fine-grained tokens), stored by the web UI as a `kubernetes.io/dockerconfigjson` Secret in the pull-secret namespace. The operator copies it into every user namespace with a workspace whose template references the repository, as `ws-pull-<repository>`, sets `imagePullSecrets` on the Deployment, and removes copies that are no longer used (ADR-0019). The template dialog shows the link as an optional field above the image, prefilled when the image is in the registry of exactly one linked repository, and warns when an image in a registry with pull credentials is not linked, or is linked to a repository of another registry.
- **FP11-F-08** MUST unlink a repository only while no template references it (409), and then delete its token and pull Secrets; the Git repository and its images stay untouched.
- **FP11-F-09** MUST translate provider and registry errors into understandable messages (NF-10): missing permission (naming the permission), unknown repository or branch, expired token, rate limit, unreachable host; the original error stays expandable.
- **FP11-F-10** MUST log every change (link, unlink, token rotation, image save or delete, rebuild, use in template) as an audit event (NF-21); tokens and the dockerconfigjson never appear in logs, API responses or the frontend (NF-01).
- **FP11-F-11** MUST provide `make gitea-up` for local tests: Gitea and a runner in Docker next to the kind cluster, a test organisation and repository, and a token, like `make dex-up`; versions in `versions.yaml`.

**REST API (admins and image maintainers)**

| Method | Path | Action |
| --- | --- | --- |
| GET, POST | `/api/image-repos` | Linked repositories (without tokens); link one (checks access, bootstraps, `dryRun` checks only) |
| GET, PATCH, DELETE | `/api/image-repos/{repo}` | One repository with its access check; change the branch, rotate the tokens, set or remove the pull credentials (`dryRun` checks only); unlink while unused |
| GET, POST | `/api/image-repos/{repo}/images` | Images with version and last build; create one |
| GET, PUT, DELETE | `/api/image-repos/{repo}/images/{image}` | The image definition with its blob SHA; save (commit, `dryRun` previews); delete (commit) |
| GET, POST | `/api/image-repos/{repo}/images/{image}/builds` | Recent builds; start a rebuild |
| GET | `/api/image-repos/{repo}/images/{image}/digest?version=` | The pinned reference of a built version |

"Use in template" uses `PATCH /api/admin/templates/{name}` (FP-8) with `image` and `imageRepository`, admins only.

**Acceptance criteria**

- [x] An admin links a GitHub repository with a fine-grained PAT and a Gitea repository with a token; a missing permission is named; the workflow is bootstrapped once.
- [x] An image maintainer creates an image from the base image and two features, sees the JSON preview, saves it, and the build runs in the repository's CI and pushes the image; status and link appear in the UI; the rebuild button starts a new build.
- [x] Saving without a higher version is refused; a concurrent change in Git is detected (blob SHA) and reported.
- [x] An admin uses a built version in a template; a new workspace runs the pinned digest from a private registry through the copied pull secret, and the copy disappears with the last such workspace.
- [x] Tokens and pull credentials appear in no API response, log line or page.
- [x] A user gets 403 on every image route; an image maintainer gets 403 on the admin routes of users, workspaces and templates; table-driven unit tests cover every handler against fake providers and registries.

### FP-12: Developer extras

**Goal:** developers run Docker inside their workspace where a template allows it, and bring their own shell setup with a dotfiles repository (US-12); image maintainers import an existing `devcontainer.json` (US-13). Docker runs as a rootless daemon in a sidecar of a pod with its own user namespace, without privileged containers and without a special runtime (ADR-0020); the workspace container stays as locked down as before. Of the concept draft's devcontainer support, FP-12 imports an existing `devcontainer.json` into an image of FP-11; workspaces do not evaluate a project's `devcontainer.json` (decisions, 2026-12-10).

**Docker inside workspaces**

- **FP12-F-01** MUST add the optional `spec.docker` with `cpu` and `memory` to `WorkspaceTemplate` (section 5): its presence enables Docker for the template's workspaces, and its values are the Docker sidecar's fixed resources (requests equal limits). CEL requires positive quantities. Admins set it in the Helm values (`workspaceTemplates.<name>.docker`) and on the **Templates** page (FP-8).
- **FP12-F-02** MUST copy `spec.docker` into the `Workspace` at creation and on a template switch, like the image, so the workspace stays self-contained. `status.updateAvailable` is also set when the template's Docker setting differs from the workspace's, and applying the update copies both image and Docker setting.
- **FP12-F-03** MUST build the pod of a workspace with `spec.docker` (ADR-0020): `hostUsers: false`; a native sidecar `docker` (init container with `restartPolicy: Always`) from the configured sidecar image, running rootless `dockerd` as UID/GID 1000 with seccomp and AppArmor `Unconfined`, `procMount: Unmasked`, no `privileged`, all capabilities dropped except `SETUID` and `SETGID` with `allowPrivilegeEscalation: true` (for `newuidmap` and `newgidmap`), `/dev/net/tun` as one unit of the extended resource of a device plugin (operator flag `--docker-tun-resource`, default `devic.es/tun`; the chart can install generic-device-plugin, `tunDevicePlugin.enabled`), as Kubernetes refuses a `hostPath` volume of it in pods with their own user namespace, the home volume with Docker's data root `~/.local/share/docker`, resources from `spec.docker`, and a startup probe on its socket; the socket `/run/user/1000/docker.sock` in an `emptyDir` shared with the container `ide`, which gets `DOCKER_HOST` and keeps its security context (section 5). Workspaces without `spec.docker` keep their pod unchanged. Golden-file tests cover both. The user's namespace enforces the Pod Security level `privileged` only while one of the user's workspaces has `spec.docker`, `restricted` otherwise, with `warn` and `audit` always `restricted`; a workspace with Docker waits for that level before its Deployment is applied (`WaitingForPodSecurity`), and a pod refused by admission fails early with `PodCreationFailed` (ADR-0020).
- **FP12-F-04** MUST build and publish the sidecar image `ghcr.io/alirionx/ide-workspaces-dockerd` with the other images: from the pinned `docker:<version>-dind-rootless`, with the sub-UID ranges `1001:64535` and `1:999`, in this order, inside the pod's user namespace (inner UIDs 0–65534, so images with files of `nobody` unpack) and an entrypoint that serves the Unix socket only, never TCP. The chart's value `operator.dockerImage` selects it (operator flag `--docker-image`); the base image is pinned in `images/dockerd/Dockerfile` (container base images are pinned in their Dockerfiles, `versions.yaml` header).
- **FP12-F-05** MUST ship the Docker CLI with the `compose` and `buildx` plugins in the base image `ide-workspaces-devbox-base`, so images built on it in FP-11 have them too.
- **FP12-F-06** MUST treat the sidecar like the workspace container: early failure on a crash loop of the sidecar (ADR-0018), its logs and events in **Diagnostics**, and a hint on the workspace card and in the wizard that the template includes Docker, with its resources.

**Dotfiles**

- **FP12-F-07** MUST apply a dotfiles repository once, at the first start of a workspace with `spec.dotfilesRepo`: an init container `dotfiles` after `git-clone`, with the workspace image and the security context of the container `ide`, clones the repository into `~/.dotfiles` only while that directory does not exist, then runs the first of `install.sh`, `install`, `bootstrap.sh`, `bootstrap`, `script/bootstrap`, `setup.sh`, `setup` and `script/setup` that exists (directly when executable, otherwise with `bash`, without input), or, without any, links the repository's top-level files and directories starting with `.` (except `.git`) into the home, moving files they replace into `~/.dotfiles-backup/`. The image's entrypoint seeds the home first. The output goes to `~/.dotfiles.log`; the clone may take 60 seconds and the script 4 minutes, so the step ends after about 5 minutes at the latest, and a failure never blocks the start (a failed clone is retried at the next start). As for `gitRepo`, the URL is passed in an environment variable, never interpolated into a script, and must be a public HTTPS URL (private repositories in FP-13).
- **FP12-F-08** MUST let users set their dotfiles repository on a new **Account** page (`PATCH /api/me` with `dotfilesRepo`, empty removes it), stored in their `WorkspaceUser` as `spec.dotfilesRepo`. The create wizard prefills it, and the user may change or clear it for that workspace; workspace details show it read-only afterwards, because it is applied only once. Admins creating a workspace for someone else (FP-8) get that user's setting prefilled.

**Import of a devcontainer.json**

- **FP12-F-09** MUST let admins and image maintainers import a `devcontainer.json` into a new image of a linked repository (FP-11): pasted or chosen as a file in the image dialog and read in the browser, so the web UI fetches no URLs. The reader accepts JSON with comments and trailing commas (JSONC, without a new dependency). It prefills the dialog and changes nothing until the user saves through the API of FP11-F-04:
  - `features` with their options, for features referenced as OCI artifacts (`<registry>/<path>:<tag>`);
  - `name` as the suggested image name, adjusted to the naming rules;
  - the base image stays the default of FP11-F-04; the imported `image` is shown as a hint, and the user may enter it by hand;
  - everything else is listed as not imported, with the reason: `build` (Dockerfile builds), local or legacy feature IDs and tarball URLs, lifecycle commands (`onCreateCommand`, `postCreateCommand`, `postStartCommand`, …), `forwardPorts`, `containerEnv` and `remoteEnv`, `mounts`, `runArgs`, `remoteUser` and `containerUser`, and `customizations`.

**Tests and documentation**

- **FP12-F-10** MUST extend the end-to-end test on kind: a workspace of a Docker template runs `docker run` and `docker build`, and its inner containers cannot reach the API server; the dotfiles script is tested against a local repository, including the time limit and a failing install script.
- **FP12-F-11** MUST document in the install guide the node requirements of Docker templates (Kubernetes v1.36 or later, containerd 2.0 or later or CRI-O 1.25 or later, Linux 6.3 or later, ID-mapped mounts on the StorageClass's filesystem, so no NFS) and the accepted risks of ADR-0020, and the dotfiles conventions for users.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| PATCH | `/api/me` | Change the own settings: `dotfilesRepo` |
| POST | `/api/workspaces`, `/api/admin/users/{owner}/workspaces` | Additionally accept `dotfilesRepo`; copy `docker` from the template |
| POST, PATCH | `/api/admin/templates`, `/api/admin/templates/{name}` | Additionally accept `docker` with `cpu` and `memory` (null removes it) |

**Acceptance criteria**

- [x] An admin enables Docker in a template; a user's workspace of that template runs `docker run hello-world`, builds an image, publishes a port inside the workspace and runs `docker compose`, while the container `ide` runs unchanged as UID 1000 without capabilities.
- [x] Inner containers reach the internet but not the API server, the web UI or other user namespaces; `-v /:/host` and `--privileged` give no access to the node.
- [x] Images and volumes survive a restart; deleting the workspace with its data removes them; a template switch turns Docker on and off.
- [x] Workspaces of templates without Docker have the same pod as before (golden files unchanged).
- [x] An image maintainer imports a `devcontainer.json` with comments, features, an `image`, a `build` and lifecycle commands: the dialog takes the features and the name, shows the image as a hint, lists the rest as not imported, and the saved image builds in CI.
- [x] A user sets a dotfiles repository on the Account page; a new workspace applies it once (install script, or links with backups), a failing or hanging script does not block the start, and a restart does not apply it again.
- [x] `make lint test` and the end-to-end test on kind pass; the install guide names the node requirements and risks.

### FP-13: Private Git repositories

**Goal:** users store HTTPS tokens for their Git hosts once; every workspace clones private repositories and dotfiles with them, and `git pull` and `git push` work in the terminal without entering a token (US-14). Only users manage their own credentials; the web UI never returns a token and never contacts the hosts (ADR-0021, the user's choices of 2026-12-23).

**Storing credentials**

- **FP13-F-01** MUST let users manage Git credentials on the **Account** page: a list of host, username and time of the last change; add or replace an entry (host, username, token) and delete it. A host is a lowercase DNS name with an optional port (`github.com`, `gitea.example.com:3000`), without scheme or path; a user has at most 20 entries; username (up to 100 characters) and token (up to 1024 characters, no whitespace) are required, and a replacement needs the token again. Help texts name the needed token permissions (GitHub: fine-grained PAT with Contents read, or read and write for push; Gitea: access token with `read:repository` or `write:repository`).
- **FP13-F-02** MUST store a user's credentials in one Secret `user-<username>-git` in the Git credential namespace `<release>-git-credentials` (chart value `gitCredentials.namespace`, flag `--git-credential-namespace` of both binaries), with an owner reference to the `WorkspaceUser`. The chart creates the namespace with the Pod Security level `restricted` and keeps it on uninstall. The web UI may get, create, update and delete Secrets there, without list or watch; concurrent changes are detected through the resource version (`409`, the UI reloads). The web UI never returns a token, never logs one and does not contact the hosts (ADR-0021).
- **FP13-F-03** MUST show admins, in the user administration (FP-8), the hosts and usernames of a user's credentials, read-only. Admins cannot create, change or delete another user's credentials.
- **FP13-F-04** MUST record every change in the audit log with user, action and host, never the token.

**Using credentials in workspaces**

- **FP13-F-05** MUST copy the source Secret as `ws-git-credentials` into the user's namespace while it exists and delete the copy otherwise, through the `WorkspaceUser` reconciler, which watches the Git credential namespace. A pure builder renders the copy: one line per entry in Git's credential-store format, `https://<username>:<token>@<host>`, with username and token percent-encoded (golden-file test).
- **FP13-F-06** MUST mount `ws-git-credentials` in every workspace pod as an optional, read-only Secret volume at `/var/run/ide-workspaces/git`, in the containers `ide`, `git-clone` and `dotfiles` only, never in the Docker sidecar; and set in these containers `GIT_CONFIG_COUNT=1`, `GIT_CONFIG_KEY_0=credential.helper` and as `GIT_CONFIG_VALUE_0` a helper that answers only `get` from the mounted file (`git credential-store --file …`) and ignores `store` and `erase`. These variables replace template variables of the same names. The pod template does not depend on whether a user has credentials, so adding, replacing or deleting them restarts nothing; a running workspace uses a new token within about a minute (ADR-0021).
- **FP13-F-07** MUST refuse `gitRepo` and `dotfilesRepo` with user information in the URL (`https://user:token@host/...`), in the API (`422`) and in the forms; the help texts of both fields name private repositories with credentials from the Account page.

**Tests and documentation**

- **FP13-F-08** MUST test the helper against a local HTTPS Git server with basic authentication (Go test with `git http-backend`): a clone and a push succeed with the rendered credentials and fail without them, and the helper never writes to the file. The end-to-end test on kind stores credentials on the Account page and checks in the terminal that `git credential fill` returns them for the host and nothing for another host, and that the Docker sidecar has no such file; it deletes them, and the file becomes empty in the running workspace.
- **FP13-F-09** MUST document in the install guide the namespace, the risks of ADR-0021 (the token is readable in the user's workspace, also by admins who open it) and, for users, the token permissions per provider.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/me/git-credentials` | List the own entries: host, username, `updatedAt`, never the token; `enabled` is false while the installation has no Git credential namespace |
| PUT | `/api/me/git-credentials/{host}` | Add or replace an entry: `username`, `token` |
| DELETE | `/api/me/git-credentials/{host}` | Delete an entry |
| GET | `/api/admin/users/{owner}/git-credentials` | Admin: a user's entries, read-only (FP13-F-03) |

**Acceptance criteria**

- [x] A user stores a token for `github.com` on the Account page; a new workspace clones a private repository into `~/project` and applies private dotfiles from the same host, and `git push` works in the terminal without entering anything (acceptance by the user on kind, 2026-12-26).
- [x] Replacing the token takes effect in a running workspace without a restart; deleting it makes the next `git fetch` fail with an authentication error (replacing: acceptance by the user on kind, 2026-12-26; deleting: end-to-end test and Go test of the helper).
- [x] The token appears in no API response, no log of the web UI or operator and no audit event; the Docker sidecar and its inner containers cannot read it (unit tests of the API, end-to-end test on kind, 2026-12-23).
- [x] An admin sees the user's hosts and usernames but cannot change them; another user gets `404` or `403` on everything of that user (unit tests of the API, 2026-12-23).
- [x] A URL with user information is refused for `gitRepo` and `dotfilesRepo`.
- [x] `make lint test` and the end-to-end test on kind pass; the install guide names the namespace and the risks (2026-12-23).

### FP-14: Backups

**Goal:** users back up the home volumes of their workspaces to their own S3 bucket, on demand or on a schedule, and restore a backup into a new workspace, also after losing the cluster (US-15). restic runs in Jobs of the operator (ADR-0022).

**Backup target**

- **FP14-F-01** MUST let users set one S3 target on the **Account** page: endpoint (`https://` only), region, bucket, prefix (default: the username), access key, secret key and optionally the certificate of a private CA (PEM); replace the keys and the CA certificate, and remove the target without touching the bucket. The web UI stores it in `user-<username>-backup` in the namespace `<release>-backup-credentials` (chart value `backups.credentialNamespace`), with the RBAC, ownership and conflict handling of FP13-F-02, and never contacts the endpoint.
- **FP14-F-02** MUST generate a random encryption password for a new target and show it exactly once, with the warning that backups cannot be restored without it after losing the cluster; no other response, log or audit event contains it or the secret key.
- **FP14-F-03** MUST verify a new or changed target with a Job that creates the repository if none exists, and show the result on the Account page with an understandable message (endpoint unreachable, access denied, wrong password). An existing repository is never overwritten: without its password the target is refused.
- **FP14-F-04** MUST let users connect an existing repository by entering its password; its snapshots then appear as backups, the newest 500 at most (ADR-0022).

**Backing up**

- **FP14-F-05** MUST add the namespaced resource `WorkspaceBackup` (`spec`: workspace, trigger `manual` or `scheduled`; `status`: phase `Pending`, `Running`, `Completed`, `Failed`, snapshot ID, size, start and end time, message). The web UI creates it on demand (**Back up now**), the operator on schedule.
- **FP14-F-06** MUST run each backup as a Job as ADR-0022 describes: UID 1000, Pod Security `restricted`, home mounted read-only, on the node of a running workspace, one Job per user at a time, without `~/.local/share/docker` and `~/.cache`, with a time limit (default 2 hours) and configurable resources. Unreadable files lead to `Completed` with a warning. The workspace keeps running; starting a stopped workspace waits for its Job and says so.
- **FP14-F-07** MUST let users set a schedule per workspace: off (default), daily or weekly at a full hour in UTC, spread over that hour. Stopped workspaces are backed up only if they ran since their last backup. A missed run is made up once.
- **FP14-F-08** MUST clean up scheduled backups after each scheduled run (default: 7 daily, 4 weekly, 6 monthly per workspace, chart value) and free their space weekly. Manual backups stay until the user deletes them.
- **FP14-F-09** MUST delete a backup from the bucket when the user deletes it after confirmation. Deleting a workspace keeps its backups.

**Restoring**

- **FP14-F-10** MUST restore a backup into a **new** workspace: from the backup list the create wizard opens with the backup selected, and a home size of at least the backup's size. The operator restores into the new, empty volume before the workspace starts (phase `Restoring`); a failed restore ends in `Failed` with the reason, and no workspace starts with a partial home. Clone and dotfiles steps skip what the backup brought along.

**Interface, operation and tests**

- **FP14-F-11** MUST show a **Backups** page with workspace, time, size, trigger and phase, also of deleted workspaces; the last successful backup on the workspace card, with a warning after a failed one; and name what a backup leaves out, Docker volumes in particular.
- **FP14-F-12** MUST offer admins, read-only, a user's backups with their state; never the keys or the password. Admins cannot start, restore or delete them.
- **FP14-F-13** MUST take from the chart the CIDRs of private S3 servers, opened for backup Jobs only, a CA Secret, the restic image, Job resources and the retention.
- **FP14-F-14** MUST cover the builders with golden files, the reconcilers with envtests, the API with table-driven tests, and extend the end-to-end test on kind with a local S3 server: back up, delete the workspace, restore, compare the files.
- **FP14-F-15** MUST document in the install guide the setup, a restore after losing the cluster, a restore without ide-workspaces with plain restic, and the limits of ADR-0022.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| GET, PUT, DELETE | `/api/me/backup-target` | Read (without secrets), set or remove the target; PUT returns a generated password once |
| GET, POST | `/api/backups` | List the own backups; start one for a workspace |
| DELETE | `/api/backups/{name}` | Delete a backup from the bucket |
| PATCH | `/api/workspaces/{name}` | Additionally accept `backupSchedule` |
| POST | `/api/workspaces` | Additionally accept `restoreFrom` |
| GET | `/api/admin/users/{owner}/backups` | Admin: a user's backups, read-only |

**Acceptance criteria**

- [x] A user sets a target, sees the password once, backs up a running workspace without interruption, deletes the workspace with its data and restores the backup into a new one: files, modes and symlinks are the same.
- [x] Scheduled backups run, are cleaned up by the retention, and leave manual backups alone.
- [x] After removing the target and connecting the repository again with its password, the earlier backups are listed and can be restored.
- [x] Wrong keys, a wrong password and an unreachable endpoint give understandable messages; a failed restore starts no workspace.
- [x] Secret key and password appear in no log, audit event or further response, and no workspace pod mounts them.
- [x] The Jobs meet Pod Security `restricted`, and private addresses are reachable only by them and only when configured.
- [x] The acceptance on RKE2 against a bucket at Infomaniak passes (2026-12-29); `make lint test` and the end-to-end test on kind pass; the install guide is complete.

### FP-16: Editor extensions and settings in images

**Goal:** admins and image maintainers put VS Code extensions and editor settings into an image, by hand or by importing a `devcontainer.json`; workspaces of that image have them at the first start, without a download and without touching what users installed or set themselves (US-16, ADR-0023). Operator, custom resources and running workspaces do not change.

**Image definition**

- **FP16-F-01** MUST store extensions and settings in the standard keys `customizations.vscode.extensions` and `customizations.vscode.settings` of `images/<name>/devcontainer.json`; other keys of `customizations.vscode` are kept. An extension is `<publisher>.<name>` or `<publisher>.<name>@<version>`, at most 50 per image, none twice (upper and lower case are the same); settings are one JSON object of at most 32 KiB.
- **FP16-F-02** MUST offer both in the image dialog: a list of extensions with add and remove, and a JSON field for the settings, each with help text and its default (none). The help text says that extensions come from Open VSX, that settings are defaults which the user's own settings override, that application-wide settings such as proxy, telemetry and Workspace Trust have no effect, and that settings must not hold secrets, as they go into Git and the image.
- **FP16-F-03** MUST take both over when importing a `devcontainer.json` (extends FP12-F-09). Extensions that Open VSX does not have stay in the list, marked, so the user can replace or remove them; entries that exclude an extension (`-<publisher>.<name>`) and other customizations are listed as not imported.

**Check against Open VSX**

- **FP16-F-04** MUST check each extension, and its version if one is given, against Open VSX when it is entered, imported or saved, and show its display name and publisher. A missing extension is marked, and saving it is refused with `422` naming it. If Open VSX does not answer, the dialog says that the check was not possible, and saving stays possible.
- **FP16-F-05** MUST send Open VSX only the ID and the version, or the text of a search (FP16-F-12), through the web UI's backend, with a short time limit; answers to checks are kept in a short in-memory cache. The chart value `imageManagement.openVSXURL` (default `https://open-vsx.org`) sets the address; empty switches the check and the search off.
- **FP16-F-12** MUST offer a search of Open VSX in the image dialog (added 2026-12-31): while typing, it shows up to 30 hits in the order of Open VSX with name, ID, downloads, description and a note if the publisher is not verified. A click adds the extension without a version. Extensions that code-server brings along (publisher `vscode`), deprecated ones and those in the list already are left out. Typing in an ID stays possible, also when Open VSX does not answer, which the dialog says.

**Build**

- **FP16-F-06** MUST install the extensions in the repository's build workflow after the Dev Containers CLI has built the image and before anything is pushed: the named version, otherwise the newest stable one, as built-in extensions of code-server, readable by UID 1000 and without leaving files in the home skeleton. A missing extension fails the build with a message naming it, and no tag is pushed. IDs and settings from the file are validated and never interpolated into a script.
- **FP16-F-07** MUST add the settings as defaults through a generated built-in extension that is loaded last. The user's own settings win.
- **FP16-F-08** MUST build images without extensions and settings as before, and MUST NOT install extensions that only the metadata of a Feature names.
- **FP16-F-09** MUST bring an outdated build workflow and README in the repository up to date before saving an image (extends FP11-F-03), as commits of their own that build nothing, and show this in the save result. If the update fails, the image is not saved.

**Tests and documentation**

- **FP16-F-10** MUST cover the definition, the workflow and the README with golden files, the API with table-driven tests against a fake Open VSX, and the import with Vitest; and provide a script that runs the workflow's install step against the local base image and checks extensions, defaults and ownership in a running code-server.
- **FP16-F-11** MUST document for image maintainers how to add extensions, how to update them (a new image version) and what is missing in Open VSX; for users that they can disable but not update or remove them; and for admins the outbound connection to Open VSX. The entry of code-server in `versions.yaml` says to run the script of FP16-F-10 with every new version.

**REST API (admins and image maintainers)**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/extensions?q=` | Hits of the search in Open VSX; without a text only whether it is switched on; 502 if Open VSX does not answer |
| GET | `/api/extensions/{id}?version=` | Whether Open VSX has the extension: found, missing or not checked, with display name and publisher |
| POST, PUT | `/api/image-repos/{repo}/images`, `/api/image-repos/{repo}/images/{image}` | Additionally accept `extensions` and `settings`; the response names an updated workflow |

**Acceptance criteria**

- [x] An image maintainer imports a `devcontainer.json` with `redhat.vscode-yaml` and `ms-kubernetes-tools.vscode-kubernetes-tools` and settings, saves it, and the build in GitHub and in the local Gitea pushes the image (2026-12-29).
- [x] A new workspace of that image has both extensions (those that need Workspace Trust start once the folder is trusted) and the settings as defaults at the first start; its home holds no copy of them.
- [x] A setting of the user wins over the image; a newer version of an extension in an existing home stays in use, an older one is left in place but not used.
- [x] `ms-python.vscode-pylance` is marked as missing in the dialog and refused on saving; with Open VSX unreachable, saving works and the dialog says that nothing was checked.
- [x] An unknown extension in a file edited by hand fails the build with its name, and no tag is pushed.
- [x] A repository linked before FP-16 gets the new workflow with the first save, and that image contains its extensions.
- [x] Images without extensions and settings build as before; a user gets 403 on the new route.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

### FP-10: Port forwarding

**Goal:** a developer opens a dev server running in the workspace at `https://<port>-<host ID>.<base domain>`, where the app is served at `/` and works without a root path; only the owner and admins get in (US-17, ADR-0024). Nothing has to be declared, and `/proxy/<port>/` keeps working.

**Routing and forwarding**

- **FP10-F-01** MUST compute and parse port hosts in `internal/naming` only: `<port>-<host ID>.<base domain>` with a port from 1 to 65535 without leading zeros. Port 8080 (code-server itself) is not a port host.
- **FP10-F-02** MUST create the HTTPRoute `ports-<name>` per workspace next to `ws-<name>`: `*.<base domain>` on the `workspaces` listener, matching the header `Host` against the port hosts of exactly this workspace, to the workspace's Service. It is removed with the workspace, and `RouteReady` covers both routes.
- **FP10-F-03** MUST start code-server with `--proxy-domain` for the workspace's port hosts and set `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS` to `.<base domain>` in the container `ide`, unless the template sets the variable itself.
- **FP10-F-04** MUST make `localhost` prefer IPv4 in the base image, so servers that listen on `localhost` only are reached.
- **FP10-F-05** MUST NOT change the NetworkPolicy, the Service or the security context of the pod.

**Access**

- **FP10-F-06** MUST check port hosts in `/authz` like the workspace host: owner or admin, enabled, valid session, existing workspace; with the same redirect through the app, a host-only cookie per port host and the audit event for non-owners. A cookie of the workspace host or of another port is not valid there.
- **FP10-F-07** MUST accept port hosts as redirect target of `/auth/workspace` under the same rules as workspace hosts (ADR-0007), and refuse invalid ports and port 8080 with `403`.

**User interface**

- **FP10-F-08** MUST let the PORTS view of VS Code open the port host.
- **FP10-F-09** MUST offer **Open port** in the menu of a running workspace, for users and in "All workspaces" for admins: a dialog with the port (no default; 1 to 65535, not 8080), a preview of the address and a button that opens it in a new tab. The address comes from a template in the API's workspace response.

**Tests and documentation**

- **FP10-F-10** MUST cover the route and the pod with golden files, the reconciler with an envtest, `/authz` and the redirect targets with table-driven tests (other user, disabled owner, cookie of another host, ports 0, 08000, 8080 and 65536), the dialog with Vitest, and the way through the Gateway with the end-to-end test.
- **FP10-F-11** MUST document for users how to open a port, what to do if nothing answers (the server is not running, an older image, a framework's own host check), and that pages calling an API on another port need the dev server's proxy; for admins that running workspaces restart once at the upgrade. The entry of code-server in `versions.yaml` says to try the forwarding again with every new version.

**Not in this pack:** sharing ports with other users or publicly, a separate domain, a list of the ports in use in the web UI, protocols other than HTTP and WebSocket.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/workspaces`, `/api/workspaces/{name}` and the admin routes | Additionally return `portUrlTemplate`, e.g. `https://{port}-alice-backend.<base domain>` |

**Acceptance criteria**

- [x] A FastAPI app started with `uvicorn main:app` (port 8000, without `--root-path`) shows `/docs` at its port host.
- [x] A Vite dev server started with its defaults opens at its port host, and a changed file appears through hot reload, without a change to the project.
- [x] The PORTS view of VS Code (after adding the port there) and **Open port** in the web UI open the port host.
- [x] Without a session the browser goes through the sign-in and ends on the requested path of the port host; another user gets `403`, an admin gets in and an audit event is written.
- [x] A port host whose workspace does not exist, port 8080 and ports above 65535 are refused; one workspace's port host never reaches another workspace (acceptance run on kind, 2026-12-29).
- [x] A published port of a container started with Docker inside the workspace opens at its port host.
- [x] `/proxy/<port>/` works as before; the user namespace's NetworkPolicy and the Service are unchanged.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

### FP-7: Idle shutdown

**Goal:** a workspace nobody uses stops after a time the template and its user set, keeps its home, and is back with one click on its own address (US-18, ADR-0025). Without a setting nothing changes: existing templates and workspaces never stop on their own.

**What counts as use:** an open browser tab with the workspace, also without input, and every request to the workspace or one of its port hosts. Programs, builds and containers that run without an open tab do not count.

**Settings**

- **FP7-F-01** MUST add `spec.idleTimeout` to `WorkspaceTemplate` with `defaultMinutes` (required within the block) and `maxMinutes` (optional), and `spec.idleTimeoutMinutes` to `Workspace`: 5 to 10080 minutes (7 days), the default not above the maximum (CEL).
- **FP7-F-02** MUST copy the template's default into new workspaces unless the user chooses a value. Users may change the timeout at any time, without a restart, and switch it off unless the template has a maximum; the API refuses values above it. A template switch keeps the workspace's value.
- **FP7-F-03** MUST apply the template's maximum in the operator as well: the timeout that applies is the smaller of the workspace's value and the maximum, and the maximum where the workspace has none. A changed maximum applies at once to all workspaces of the template; while the template is missing, only the workspace's value applies.

**Operator**

- **FP7-F-04** MUST read the last use of every running workspace with a timeout once a minute from code-server's `/healthz` at the pod's address, as ADR-0025 describes: a new connection each time that is closed again, no redirects and no proxy, a timeout of 3 seconds, at most 4 KiB read, times in the future treated as now. Slow or silent workspaces MUST NOT delay the reconciliation of others.
- **FP7-F-05** MUST count from the latest of: the last use, the start of the container `ide`, and the first check since a timeout applies. So nobody loses a workspace right after a start or after setting a timeout.
- **FP7-F-06** MUST set `spec.running` to `false` once the timeout has passed, at most two minutes late, based on the resource version it read, so a start or a change made meanwhile wins. It sets `status.idle.stoppedAt`, writes an event and a log entry with user, workspace, timeout and last use.
- **FP7-F-07** MUST NOT stop a workspace whose last use cannot be read; after five failed checks in a row, `status.idle.message` explains it.
- **FP7-F-08** MUST keep `status.idle` as in section 5 and write a moved `lastActivity` at most every five minutes, so open tabs cause few writes and events.
- **FP7-F-09** MUST admit the operator's pods to port 8080 in the NetworkPolicy `workspace-isolation`, selected by namespace and labels from the chart, and nobody else. The pod of a workspace does not change, so the upgrade restarts nothing.

**Start page**

- **FP7-F-10** MUST redirect the navigation of a browser tab (`Sec-Fetch-Dest: document`, `GET`) to a workspace or port host whose workspace is not running to the page `/start/<owner>/<workspace>` of the app: in `/authz` with a valid workspace cookie, in `/auth/workspace` without one, both only after the access check. Every other request is answered as before, and the `SecurityPolicy` passes the header to `/authz`.
- **FP7-F-11** MUST show on that page the workspace, its state and, after an idle stop, when and why it was stopped, with a **Start** button. After the click the page follows the start live and opens the requested address in the same tab as soon as the workspace runs. A failed start shows its reason and the way to the workspace list. Opening the page never starts anything.
- **FP7-F-12** MUST open the editor instead of the port host after a start through a port host, and say that the dev server has to be started again.

**User interface**

- **FP7-F-13** MUST offer **Stop when unused** in the create wizard and in the workspace's settings: Never, 30 minutes, 1, 2, 4, 8 and 24 hours and the current value, limited to the template's maximum, with a help text that names the template's default and says that work without an open tab is ended too. The template dialog gets the default and the maximum, and says that the maximum applies at once.
- **FP7-F-14** MUST show the timeout that applies on the card and in "All workspaces", and for a workspace the operator stopped, when that was and after which time, instead of a plain "Stopped". An unknown last use is shown as a hint. Cards, tables and the workspace response leave out the time of the last use, so nobody's working hours are on display; only the YAML view shows it, as part of the status.

**Tests and documentation**

- **FP7-F-15** MUST cover the NetworkPolicy with golden files; the operator with envtests against a fake `/healthz` and a fake clock (use, no use, tab closed, start without a visit, maximum below the workspace's value, changed maximum, no answer, redirect, oversized and invalid answers, a start at the same moment); `/authz` and the API with table-driven tests; the start page and the fields with Vitest; and the start page through the Gateway with the end-to-end test.
- **FP7-F-16** MUST document for users what counts as use, how to change the time and what happens to running work; for admins the template settings, the new ingress rule and what to check when the last use is unknown. The entry of code-server in `versions.yaml` says to try `lastHeartbeat` again with every new version.

**Not in this pack:** CPU usage or real input as a sign of use, a warning before the stop, schedules such as "stop at 8 p.m.", starting a workspace automatically, deleting workspaces that stay unused.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| POST, PATCH | `/api/workspaces`, `/api/workspaces/{name}` and the admin routes | Additionally accept `idleTimeoutMinutes`; `0` switches it off, left out at creation takes the template's default |
| GET | `/api/workspaces`, `/api/workspaces/{name}` and the admin routes | Additionally return `idleTimeoutMinutes` (0: none) and `idle` with `timeoutMinutes` (the timeout that applies), `stoppedAt`, `stoppedAfterMinutes` and `message` |
| GET, POST, PATCH | `/api/templates` (read), `/api/admin/templates`, `/api/admin/templates/{name}` | Additionally `idleTimeout` with `defaultMinutes` and `maxMinutes` |

**Acceptance criteria**

- [x] A workspace with a timeout of 5 minutes and an open tab without input keeps running for longer than that; after the tab is closed it stops within the timeout plus two minutes, also with a process running in it.
- [x] An open page of a dev server at its port host that keeps a WebSocket open, such as Vite's hot reload, keeps the workspace running.
- [x] A template without the setting and existing workspaces behave as before; the upgrade restarts no workspace.
- [x] A user can neither exceed nor switch off the template's maximum; lowering the maximum reaches a running workspace without a restart.
- [x] Opening the address of a stopped workspace, with and without a session, shows the start page; one click starts it and opens it in the same tab, and the files in the home are there. Another user gets `403`.
- [x] While the operator cannot reach the workspace, nothing is stopped and the hint appears; a pod of another namespace still cannot reach port 8080.
- [x] A start by the user at the moment of the idle stop is not lost (envtest).
- [x] The card names the time and the reason after an idle stop.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

### FP-9: Limits per user and platform settings

**Goal:** an admin limits how many workspaces a user has and how much CPU, memory and storage they use in total (US-19, ADR-0026). Users see what they have left, and get a clear message instead of a workspace that does not start. Admins manage the default limits and the blocked networks on a new **Settings** page (US-20, ADR-0027). Without a setting nothing changes.

**What counts**

| Limit | Counts |
| --- | --- |
| Workspaces | All workspaces of the user, also stopped ones |
| CPU, memory | Running workspaces, with their Docker sidecars. Stopped ones and backup and restore Jobs do not count |
| Storage | The sizes of all home volumes, also those of stopped workspaces and retained ones |

**Settings**

- **FP9-F-01** MUST add `spec.limits` to `WorkspaceUser` with the optional fields `workspaces` (0 to 1000; 0 allows none), `cpu` (greater than 0), `memory` and `storage` (at least 1Mi, so that a forgotten unit is refused instead of limiting to a few bytes; CEL).
- **FP9-F-02** MUST offer the default for all users as the chart value `userLimits` with the same fields, all empty by default, validated by the chart's schema and passed to operator and web UI; admins may override it on the **Settings** page (FP9-F-18). `spec.limits`, if present, replaces the default as a whole: a missing field is then unlimited, and an empty block lifts all limits.
- **FP9-F-03** MUST apply the same rules to every role. Only admins change limits, also their own; users see theirs, but cannot change them. Changes are logged like other user changes.

**Operator**

- **FP9-F-04** MUST reconcile two ResourceQuotas in every user namespace, built by pure builders with names from `internal/naming`: `workspace-limits` with `count/workspaces.ide.appscape.xyz` and `requests.storage`, and `workspace-running` with `requests.cpu` and `requests.memory` for the scope `NotTerminating`. A quota without any limit is removed; a changed limit or default reaches existing users.
- **FP9-F-05** MUST set `activeDeadlineSeconds` on the pods of backup and restore Jobs, not shorter than the Job's own deadline, so the scope leaves them out: a user at the limit can still back up.
- **FP9-F-06** MUST NOT stop, change or delete anything because a limit was lowered. A running workspace keeps running until its pod is replaced.
- **FP9-F-07** MUST report a pod or volume refused by a quota in the workspace's condition as `LimitExceeded`, in plain words: which limit, how much is in use, and what to do. This covers `kubectl`, two requests at the same time, and pods replaced after a limit was lowered.

**Web UI backend**

- **FP9-F-08** MUST calculate limits and use in one shared package (`internal/limits`), used by both binaries. A test compares its CPU and memory of a workspace with the pod the builder creates, with and without Docker.
- **FP9-F-09** MUST check the limits of the **owner**, also when an admin acts, before it writes and in the preview (`dryRun`): creating (all limits, with a reused retained volume counted once), starting and restarting (CPU, memory), growing storage, and every change that replaces the pod of a running workspace, such as resources, template or image with Docker (CPU, memory). It refuses with `409`, the code `limit_exceeded` and a message with limit, use and demand.
- **FP9-F-10** MUST always allow stopping, deleting and changes that touch no limit, also while the user is above a limit. A stopped workspace may be changed beyond the free CPU and memory; the check follows at the start.
- **FP9-F-11** MUST translate a refusal by Kubernetes (`exceeded quota`) into the same code and message, in case two requests pass the check at the same time.

**User interface**

- **FP9-F-12** MUST show users with a limit their use on the **Workspaces** page: workspaces, CPU, memory and storage, each "used of limit", with the share of retained volumes, updated live. Without limits nothing is shown.
- **FP9-F-13** MUST show in the create wizard and in the workspace's **Settings** what is left, and name the limit that stands in the way before the user reaches the preview. If CPU or memory is short, the message says that stopping another workspace helps; for storage it names retained volumes, and for the number of workspaces deleting one.
- **FP9-F-14** MUST show the message of a refused start on the card and on the start page of FP-7.
- **FP9-F-15** MUST let admins see use and limits per user on the **Users** page, and choose between **Default of the installation** and **Own limits**, with fields prefilled from the default. Limits below the current use are allowed, with a warning that running workspaces keep running but may not start again.

**Platform settings**

- **FP9-F-18** MUST add the cluster-scoped `PlatformSettings` as in section 5, with exactly one allowed name, `default` (CEL). Each block replaces its Helm value as a whole, and a missing block means the Helm value. The chart does not create the resource, so a Helm upgrade never overwrites it.
- **FP9-F-19** MUST apply a changed setting in the operator and in all replicas of the web UI without a restart: the operator reconciles the ResourceQuotas, NetworkPolicies and LimitRanges of all users. No workspace restarts.
- **FP9-F-20** MUST validate `egress.blockedCIDRs`: IPv4 and IPv6 ranges in canonical form, no duplicates, at most 100. All entries, also those from Helm, can be changed and removed (the user's choice). The addresses of the API server stay blocked in any case (FP3-F-06); the page says so and does not offer them.
- **FP9-F-21** MUST warn before a range is removed or the list is emptied: the dialog names the ranges that become reachable for all workspaces, points out cloud metadata (`169.254.0.0/16`) and private ranges, and asks for a confirmation of its own.
- **FP9-F-22** MUST offer the page **Settings** to admins only, with the default limits, the blocked networks and the container defaults to change. For each it shows whether the value comes from Helm or was changed here, and what the Helm value is, with **Reset to the Helm value**. The page has the tabs Limits, Networks and Single sign-on; a tab with unsaved input is marked and keeps it.
- **FP9-F-23** MUST let admins change the defaults of containers without resources (`containerDefaults` with `cpu`, greater than 0, and `memory`, at least 1Mi, both required; Helm value `operator.limitRange`). The page says that they hardly matter, as workspaces and backups set their own resources, and that they apply to new containers only.
- **FP9-F-25** MUST show OIDC on that page read-only, with the Helm value to change it: issuer, client ID, display name and the allowed domains and groups. The client secret is never sent, only whether OIDC is on.
- **FP9-F-24** MUST log every change of the settings with the admin, the old and the new value, and refuse with `409` a change based on an outdated version, so two admins do not overwrite each other.

**Tests and documentation**

- **FP9-F-16** MUST cover the quotas with golden files; the operator with envtests (no limit, default, own limits, changed and removed limits, a refused pod, settings that are created, changed, reset and deleted); the API with table-driven tests for every check, including admins acting for others and the settings for non-admins; the UI with Vitest; and create, refusal, stop and start with the end-to-end test against real quotas.
- **FP9-F-17** MUST document for users what counts and how to free something; for admins the chart values, the exceptions, what lowering a limit does, and that limits reserve nothing: their sum may exceed the cluster. For the settings: that the UI wins over Helm until it is reset, how to see this with `kubectl`, and what removing a blocked network means.

**Not in this pack:** limits per role or group, changing OIDC (FP-17) and other Helm values in the UI, limits for GPUs or network traffic, the storage of backups (it is the user's own bucket), queues for waiting workspaces, requests for more by users, and billing.

**REST API**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/me/limits` | Own limits and use: `limits` (a missing field is unlimited), `used`, `retainedStorage` |
| GET | `/api/admin/users/{owner}/limits` | Admin: the same for a user, for dialogs that act for the owner |
| GET | `/api/users`, `/api/users/{username}` | Additionally `limits` (own ones or null), `effectiveLimits` and `used` |
| PATCH | `/api/users/{username}` | Additionally `limits`; `null` returns to the default |
| GET | `/api/admin/settings` | Admin: `userLimits`, `egressBlockedCIDRs` and `containerDefaults`, each with the value that applies, the Helm value and whether it was changed; read-only `oidc`; `version` |
| PATCH | `/api/admin/settings` | Admin: change `userLimits`, `egressBlockedCIDRs` or `containerDefaults` with the `version` read; `null` resets to the Helm value |

**Acceptance criteria**

- [x] Without `userLimits` and `spec.limits` there are no ResourceQuotas, and everything behaves as before; the upgrade restarts no workspace.
- [x] With a default of two workspaces the third is refused with a clear message, in the UI and with `kubectl`; an exception for one user allows it at once.
- [x] A user at the CPU limit cannot start another workspace, sees why, stops one and can then start the other. A workspace with Docker counts with its sidecar.
- [x] A user at the CPU and memory limits can still back up. A restore creates a new workspace and needs room for it like any other.
- [x] Storage: creating and growing beyond the limit is refused; a retained volume counts, and deleting it frees its share (tried on kind; growing, which kind's StorageClass cannot do, on RKE2 on 2026-12-30).
- [x] Lowering a limit below the use stops nothing. A restart is refused beforehand with the reason, so the workspace keeps running.
- [x] An admin who creates or starts a workspace for a user is held to that user's limits.
- [x] A pod that a quota refuses shows the reason on the card.
- [x] A default limit changed on the **Settings** page applies to all users without own limits, without a restart and also after a Helm upgrade; the reset brings the Helm value back.
- [x] A network added on the **Settings** page is no longer reachable from a running workspace, and one removed there, also from Helm's list, is reachable after the confirmation. The API server stays blocked.
- [x] Changed container defaults reach the LimitRange of every user namespace; no workspace restarts.
- [x] The page shows OIDC without the client secret; users who are not admins get `403`.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

### FP-17: OIDC in the UI

**Goal:** an admin sets up the sign-in with an OpenID Connect provider on the **Settings** page, without access to the cluster or a Helm upgrade (US-21, ADR-0028). It works as in the user's project capi-navigator. Installations that set OIDC with Helm keep working unchanged.

**Settings**

- **FP17-F-01** MUST add the block `oidc` to `PlatformSettings` as in section 5: `enabled`, `issuer` (`https` only), `clientID`, `clientSecretRef`, `displayName`, `scopes`, `groupsClaim`, `allowedDomains`, `allowedGroups` and `caCertificate` (PEM). It replaces the Helm value `webui.oidc` as a whole; without it the Helm value applies. With `enabled: true`, CEL requires issuer, client ID and secret reference.
- **FP17-F-02** MUST let admins turn OIDC off without losing the settings, also when it comes from Helm.
- **FP17-F-03** MUST make the scopes configurable, here and as the Helm value `webui.oidc.scopes`. Empty means `openid email profile`, plus the groups claim when groups restrict the sign-up, as before; `openid` is always added. The groups claim may be a URL-like name (Auth0) or a dotted path such as `realm_access.roles` (Keycloak); a claim with exactly that name wins.
- **FP17-F-04** MUST support one provider per installation.

**Client secret**

- **FP17-F-05** MUST store the client secret in a Secret `oidc-client-<random>` in the password namespace, named by `clientSecretRef`. A new secret creates a new Secret; the old one is deleted only after the settings were saved, and the new one if saving fails.
- **FP17-F-06** MUST treat it as write-only: no response, log or audit event contains it; the API only says whether one is set. An empty field keeps the stored one, or takes over the one from Helm, as long as the issuer is unchanged. With another issuer it has to be entered again (ADR-0028).

**Effect**

- **FP17-F-07** MUST apply a change on all replicas without a restart, within seconds. The web UI watches `PlatformSettings` for this and reads the discovery document again when the issuer, the CA or the client changes. The sign-in page shows the button accordingly.
- **FP17-F-08** MUST accept sessions, workspace cookies and callback tokens of OIDC users only while OIDC is on with the issuer the user is linked to; other users are signed out on the next request. Running workspaces keep running. `accounts.google.com` with and without `https://` counts as the same issuer, as in the library.
- **FP17-F-09** MUST refuse a sign-in or sign-up that was started before a change of issuer or client, with the request to sign in again.
- **FP17-F-10** MUST keep the local sign-in in every case; there is no setting to turn it off.

**Test and page**

- **FP17-F-11** MUST offer **Test** next to the issuer: the web UI runs the discovery with the entered issuer and CA and shows the issuer, the scopes and claims on offer and whether PKCE with S256 is supported, or an understandable reason: not reachable, certificate not trusted, no discovery document, another issuer (for example a missing final `/`).
- **FP17-F-12** MUST run the same test when enabled settings are saved with a changed issuer or CA, and refuse to save if it fails.
- **FP17-F-13** MUST limit these requests: `https` only, also after redirects, 10 seconds, 1 MiB, and no content of the answer in messages, so the test does not read internal services. The library puts the body of an error into its message; it only goes to the log, shortened.
- **FP17-F-14** MUST replace the read-only view of FP9-F-25 with a form for admins: the switch, the redirect URI `https://app.<base domain>/auth/oidc/callback` to copy, all fields with help and default, whether the value comes from Helm or was changed here, and **Reset to the Helm value**.
- **FP17-F-15** MUST show a preview with the old and new value of each changed field before saving, the secret only as "replaced". It names the OIDC users who are signed out and cannot sign in after the change (OIDC off or another issuer), and says that they would get a new account at another provider. For another client ID it points out that some providers, such as Entra ID, issue other subjects per client, so that existing users may appear as new ones.
- **FP17-F-16** MUST warn on the page when OIDC is on and no enabled local admin exists, and when neither domains nor groups restrict the sign-up.
- **FP17-F-17** MUST say after saving that client ID, secret and redirect URI are only proven by a sign-in, and to try one in a private window. A failed sign-in logs the reason without codes or tokens.
- **FP17-F-18** MUST log every change like the other settings (FP9-F-24), with the changed fields and never the secret, and refuse a change based on an outdated version with `409`.

**Tests and documentation**

- **FP17-F-19** MUST cover: the CRD rules with envtest; the API with table-driven tests (secret kept, replaced, missing, another issuer, conflict, non-admins); sign-in, sessions and `/authz` across a change against an in-process test provider, with two replicas; the page with Vitest. The end-to-end test signs in through Dex after setting it up on the page. It runs only when `E2E_OIDC=1` is set, because the setting reaches every user of the cluster; CI sets it for its own cluster.
- **FP17-F-20** MUST document the setup on the page with examples for Keycloak, Entra ID, Google and Dex, what turning off or changing the provider means for existing users, how to undo a wrong setting with the local admin or `kubectl`, and the Helm values as the other way.

**Not in this pack:** several providers, roles from groups (ADR-0003), linking existing accounts to another provider, turning the local sign-in off, a required test sign-in, a list of recent sign-ins, groups from the UserInfo endpoint, and signing out at the provider.

**API (changed)**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/admin/settings` | `oidc` like the other settings with value, Helm value and whether it was changed; additionally `clientSecretSet`, `redirectUri`, `localAdmin` and the enabled OIDC users with their issuer, for the preview and the warnings |
| PATCH | `/api/admin/settings` | Additionally `oidc` with the write-only `clientSecret`; `null` resets to the Helm value |
| POST | `/api/admin/settings/oidc/test` | Admin: discovery with `issuer` and `caCertificate`; returns what the provider offers or the reason of the failure |

**Acceptance criteria**

- [x] On an installation without OIDC, an admin enters Dex on the **Settings** page, tests and saves; the button appears on the sign-in page without a restart, and a new user signs up.
- [x] A wrong issuer, an untrusted certificate and an address without a discovery document each give their own message and cannot be saved while OIDC is on.
- [x] Turning OIDC off signs OIDC users out of the web UI and their workspaces, hides the button and stops no workspace; turning it on again needs no new input, and the users have their accounts back.
- [x] Changing the issuer names the affected users in the preview and asks for the secret again.
- [x] An installation with OIDC from Helm behaves as before after the upgrade; a change on the page wins over Helm, also after a Helm upgrade, and the reset brings the Helm value back.
- [x] The client secret appears in no API response, log or audit event.
- [x] The local admin can sign in with every setting.
- [x] `make lint test` and the end-to-end tests pass; the documentation is complete.

### FP-19: Command-line tools in images

**Goal:** admins and image maintainers put command-line tools such as `clusterctl`, `oc`, `cf`, `kubectl` or `helm` into an image from a searchable list, so every workspace of that image has them in the terminal at the first start (US-23, ADR-0030). They are outside the home volume, need no storage there and are not in the backups. Operator, custom resources and running workspaces do not change.

**Image definition**

- **FP19-F-01** MUST store the tools in `customizations.ide-workspaces.tools` of `images/<name>/devcontainer.json`, a list of at most 50 entries in one of three forms:
  - from the list: `{"name": "oc", "version": "4.20"}`;
  - from the releases of a public GitHub repository: `{"name": "tkn", "github": "tektoncd/cli", "version": "0.47.1"}`;
  - from a URL: `{"name": "acme", "url": "https://...", "sha256": "..."}`, a program or an archive with it; the checksum is required.
- **FP19-F-02** MUST accept as version nothing (the newest release), a prefix such as `4.20` (the newest one of it) or an exact version. No name may occur twice.
- **FP19-F-03** MUST check every field against a narrow pattern, in the web UI (`422` naming the entry) and again in the build: no white space, quotes, braces or other characters with a meaning in shell, TOML or mise templates; URLs with `https` only and without credentials.

**Dialog**

- **FP19-F-04** MUST offer a section **Command-line tools** in the image dialog with search, add and remove. The search covers name, aliases, programs and description, so `cluster api` finds `clusterctl` and `tofu` finds `opentofu`; matches in the name come first.
- **FP19-F-05** MUST offer **Own source** for the two other forms, with help text and an example each. It says that the download runs in every workspace of the image and that only trusted sources belong there.
- **FP19-F-06** MUST say that no version means the newest at build time, that an update needs a new image version, that each tool adds up to more than 100 MB to the image, and that languages and tools that are not ready-made programs (e.g. Ansible, Azure CLI) are added as Features.
- **FP19-F-07** MUST take the tools over when a `devcontainer.json` with them is imported (extends FP12-F-09), and show them in the preview like the rest of the file.

**List of tools**

- **FP19-F-08** MUST ship the list with the web UI, generated by a script from the registry of the mise version pinned in `versions.yaml`: only tools with a ready-made program (backends `aqua`, `github`, `gitlab`, `http`), with name, aliases, programs and description. A test fails when the list and the pinned version do not match. The web UI needs no outbound connection for it.
- **FP19-F-09** MUST refuse a name that is not in the list with `422`. An existing image with a name that a newer list no longer has can be opened, and the entry is marked.

**Build**

- **FP19-F-10** MUST install the tools in the layer of FP16-F-06, after the Dev Containers CLI and before anything is pushed, with the pinned mise, whose SHA-256 checksum is checked first. Only the backends of FP19-F-08 are switched on, and reporting to the mise project is switched off.
- **FP19-F-11** MUST put the programs into `/opt/ide-tools`, owned by root and readable by all, and link them into `/usr/local/bin`. mise, its cache, downloads and configuration do not stay in the image, and nothing is written to the home skeleton.
- **FP19-F-12** MUST give a program named like a tool of the list to that tool, also over one from another tool or a Feature (`oc` brings an own `kubectl`); otherwise the first tool of the list wins. Programs of the platform (`ide-entrypoint`, `docker`, `code-server`) are never replaced; a tool that would do so fails the build.
- **FP19-F-13** MUST fail the build with a message naming the tool when it, its version or its program for the architecture is missing, or a checksum is wrong; no tag is pushed. The log lists every tool with its resolved version.
- **FP19-F-14** MUST use the workflow's `GITHUB_TOKEN` for the downloads on GitHub against the limit for anonymous requests, as a build secret that does not end up in the image or its history and that no program of a Feature can read (ADR-0030).
- **FP19-F-15** SHOULD install the bash completions of tools that offer them.
- **FP19-F-16** MUST build images without tools as before. An outdated build workflow and README are updated before saving (FP16-F-09).

**Tests and documentation**

- **FP19-F-17** MUST cover the definition, the workflow and the README with golden files, the API with table-driven tests including attempts to inject shell or template code, the dialog and the import with Vitest; and provide a script that runs the install step against the local base image and checks the programs, their precedence, ownership and that nothing else is left behind.
- **FP19-F-18** MUST document for image maintainers how to add, pin and update tools and own sources, and what belongs into Features instead; for users that an own version in the home stays possible; for admins what the runner downloads from where, and how to update mise.

**Not in this pack:** tools chosen by users in a running workspace, private GitHub repositories and downloads with a sign-in, a list of the available versions in the dialog, a hint about newer versions of tools in existing images, Debian packages.

**REST API (admins and image maintainers)**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/image-tools` | The list of tools with aliases, programs and description |
| POST, PUT | `/api/image-repos/{repo}/images`, `/api/image-repos/{repo}/images/{image}` | Additionally accept `tools` |

**Acceptance criteria**

- [x] An image maintainer finds `clusterctl`, `oc` and `cf` in the dialog, adds them, `oc` with version `4.20`, and saves; the builds in GitHub and in the local Gitea push the image (2026-12-30).
- [x] In a new workspace of that image `clusterctl version`, `oc version --client` and `cf version` run in the terminal at the first start; the home holds nothing of them.
- [x] With `oc` and `kubectl` 1.37 in one image, `kubectl version --client` shows 1.37, whatever their order.
- [x] A tool from a GitHub repository and one from a URL with checksum work; a wrong checksum and an unknown version each fail the build with the name of the tool, and no tag is pushed.
- [x] Entries with shell or template code are refused by the web UI and, in a file edited by hand, by the build, without running anything.
- [x] A repository linked before FP-19 gets the new workflow with the first save; images without tools build as before.
- [x] A user gets 403 on the new route.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

### FP-18: Feature search

**Goal:** admins and image maintainers find Dev Container Features in the image dialog by name and see their options, instead of looking up IDs on containers.dev and typing them in (US-22, ADR-0029). Operator, custom resources, the build workflow and the image definition do not change.

**Search**

- **FP18-F-01** MUST offer **Search** next to **Add** in the Features section of the image dialog, for new and existing images. It searches ID, name, description and keywords; all entered words must occur, upper and lower case are the same.
- **FP18-F-02** MUST show per hit the name, the ID, the description, the publisher, a link to the documentation, and whether it is official (`ghcr.io/devcontainers/features/`) or deprecated. The order is: official before others, matches in ID or name before those in the description only, deprecated last. At most 30 hits are shown, with the total number and the request to narrow the search.
- **FP18-F-03** MUST add a chosen Feature as a row with its major version, e.g. `ghcr.io/devcontainers/features/node:2`, and no options. One that is already in the list, in any version, is marked and not added twice.
- **FP18-F-04** MUST say in the dialog that Features run as root during the image build and that all but the official ones are third-party code.
- **FP18-F-05** MUST mark a Feature that asks for `privileged`, capabilities, security options, mounts, an entrypoint, an init process or lifecycle commands, and name what does not take effect in workspaces. It can still be chosen.

**Options**

- **FP18-F-06** MUST show, for every row whose Feature is in the catalog, its options with description, proposals and default, also for typed-in, imported and existing Features. A click puts an option with its default into the JSON field and keeps what is there; invalid JSON is not changed.
- **FP18-F-07** MUST say when the catalog has another major version than the row, because its options may differ.
- **FP18-F-08** MUST NOT check IDs or options against the catalog when saving: Features outside it stay possible, and the build decides.

**Catalog**

- **FP18-F-09** MUST read the catalog in the web UI's backend from the chart value `imageManagement.featureIndexURL` (default `https://containers.dev/static/devcontainer-index.json`, `https` only); empty turns the search off and hides the button. It uses the CAs of `imageManagement.caSecret`. No search text is sent to the source.
- **FP18-F-10** MUST load it on the first use and at most every 6 hours, once at a time per replica, with 15 seconds and 16 MiB as limits, and keep only the needed fields in memory. If a refresh fails, the old copy stays in use and the next attempt follows after a minute at the earliest.
- **FP18-F-11** MUST skip entries it cannot read instead of failing, and treat all texts as untrusted: shown as plain text, links only with `http` or `https`, opened in a new tab without a referrer.
- **FP18-F-12** MUST say in the search when the catalog cannot be loaded, with the reason (NF-10); typing in an ID and saving work as before.

**Tests and documentation**

- **FP18-F-13** MUST cover the catalog and the API with table-driven tests against a fake source (order, limits, broken entries, failed refresh, switched off, roles), and the dialog with Vitest. No test needs containers.dev.
- **FP18-F-14** MUST document the search, the meaning of the marks, the outbound connection to `containers.dev`, and how to use a mirror or turn it off.

**Not in this pack:** the other parts of the former FP-15 (own components, impact view, webhooks, GitHub App), a form generated from the options, a hint about newer major versions of Features in existing images, private catalogs with a sign-in.

**REST API (admins and image maintainers)**

| Method | Path | Action |
| --- | --- | --- |
| GET | `/api/features?q=` | Hits of the search with the total number, without options |
| GET | `/api/features/info?id=` | One Feature with its options; 404 if the catalog does not have it |

**Acceptance criteria**

- [x] An image maintainer searches for `node`, finds the official Feature first, adds it, takes the option `version` over with a click, changes it to `22` and saves; the image builds (2026-12-31, local Gitea).
- [x] Opening an existing image shows the options of its Features; a Feature outside the catalog has none and can be saved.
- [x] `docker-in-docker` is marked with what does not take effect; a deprecated Feature is marked and comes last.
- [x] With the source unreachable, the search names the reason, and an image can be created with a typed-in ID; with an empty chart value the button is missing.
- [x] A user gets 403 on both routes; no search text leaves the installation.
- [x] `make lint test` and the end-to-end test on kind pass; the documentation is complete.

## 7. Non-functional requirements

These requirements apply to all feature packs and are checked in every pack.

### Security

- **NF-01** MUST keep credentials (password hashes, OIDC client secret, session keys, Cloudflare token, repository tokens, pull credentials and, from FP-13, Git credentials) only in Kubernetes Secrets and never output them, nor session cookies or callback tokens, in logs or API responses.
- **NF-02** MUST run workspace pods without privileges as in section 5 and never mount a ServiceAccount token into them. The Docker sidecar of templates with Docker deviates as ADR-0020 describes (FP-12).
- **NF-03** MUST protect writes with a CSRF token and an `Origin` check, send a content security policy, and rate-limit sign-in.
- **NF-04** MUST grant every component only the RBAC permissions listed in section 4.
- **NF-05** MUST enforce authorization in the backend; hiding controls in the frontend is only cosmetic.
- **NF-06** MUST keep dependencies current with the local scripts of `docs/maintenance.md` (Renovate as a local, read-only lookup, govulncheck, `pnpm audit`, Trivy) before every release, and scan the repository for secrets with gitleaks (ADR-0016).
- **NF-07** MUST NOT expose code-server (`--auth none`) other than through the Gateway with extAuth; the NetworkPolicy admits only the Envoy proxies and, from FP-7, the operator, which reads `/healthz` (ADR-0025).

### Usability

- **NF-08** MUST explain every form field with short help text, including its default value.
- **NF-09** MUST show a preview or diff before every change of a workspace.
- **NF-10** MUST translate API errors into understandable messages with a hint.
- **NF-11** MUST support light and dark mode.
- **NF-12** The UI is English only, without an i18n layer.

### Performance and robustness

- **NF-13** MUST update lists and status through watches, not polling, and re-establish dropped watches automatically.
- **NF-14** `/authz` MUST answer from the informer cache, without calls to the API server, within 10 ms at the 99th percentile.
- **NF-15** SHOULD stay responsive with 100 users and 200 workspaces (page load under 2 seconds).
- **NF-16** MUST reconcile idempotently: reconciling an unchanged resource changes nothing.

### Quality and testing

- **NF-17** MUST cover builders with golden-file tests and reconcilers with envtest.
- **NF-18** MUST cover API handlers with table-driven unit tests; Go line coverage of `internal/` at least 70 %.
- **NF-19** MUST cover frontend stores and components with Vitest where they hold logic.
- **NF-20** SHOULD test the main flows with Playwright on kind.

### Operations and observability

- **NF-21** MUST write structured JSON logs; every mutating action logs who did what on which resource.
- **NF-22** SHOULD expose Prometheus metrics at `/metrics` on both binaries.
- **NF-23** MUST provide liveness and readiness endpoints.
- **NF-24** MUST keep every pinned version in `versions.yaml` with its verification date.
- **NF-25** MUST keep the web UI stateless so it runs with several replicas.

## 8. Outlook, decisions and open questions

### Outlook after release 0.1.0

- **FP-7: Idle shutdown.** Specified in section 6 (ADR-0025).
- **FP-8: Administration in the UI.** Specified in section 6.
- **FP-9: Limits per user and platform settings.** Specified in section 6 (ADR-0026, ADR-0027).
- **FP-10: Port forwarding.** Specified in section 6 (a host per port, ADR-0024). Sharing ports with other users or publicly stays in the outlook; before that, a separate registrable domain has to be looked at again.
- **FP-11: Image management.** Specified in section 6 (stage 1).
- **FP-12: Developer extras.** Specified in section 6 (Docker inside workspaces, dotfiles, import of a `devcontainer.json` into an image).
- **FP-13: Private Git repositories.** Specified in section 6 (Git credentials per user, ADR-0021).
- **FP-14: Backups.** Specified in section 6 (restic to an S3 target per user, ADR-0022).
- **FP-15: Image components.** Dropped on 2026-12-30: no need for own components, an impact view, webhooks or the GitHub App; the catalog search became FP-18 (ADR-0029).
- **FP-16: Editor extensions and settings in images.** Specified in section 6 (ADR-0023).
- **FP-17: OIDC in the UI.** Done, see section 6 (ADR-0028).
- **FP-18: Feature search.** Done, see section 6 (ADR-0029).
- **FP-19: Command-line tools in images.** Done, see section 6 (ADR-0030).
- **Validating webhook** for template limits and images, for resources created with `kubectl`.

### Decisions

| Topic | Decision |
| --- | --- |
| Scope of release 0.1.0 | FP-0 to FP-6, covering phases 1 to 4 of the concept draft in full (2026-12-04) |
| IDE | code-server; the editor is only a component of the image and can be swapped later without changing operator or UI |
| Tech stack | Go with kubebuilder for operator and backend, Vue 3 with Vuetify for the SPA, one repository |
| Gateway | Envoy Gateway with the Gateway API; ingress-nginx is retired (ADR-0001) |
| Session cookies | Host-only: app session on the app host, one cookie per workspace host (ADR-0002) |
| Workspace access hardening | Disabled owners' workspaces are stopped; 12-hour maximum connection duration; validated redirect targets; no query strings in workspace access logs; audit event for admin access (ADR-0007, 2026-12-04) |
| Users | Built-in user management with local and OIDC users as `WorkspaceUser`; username is the stable ID; one auth source per user; admin role only in the app (ADR-0003) |
| User namespaces | Reconciled by the operator from `WorkspaceUser`; the backend has no namespace rights (ADR-0004) |
| Deleted workspaces' data | Home volumes are retained unless "also delete data" is chosen; shown in the UI and reused only on confirmation (ADR-0005) |
| Idle timeout setting | Comes with idle shutdown in FP-7, not in release 0.1.0 |
| Template limits | Enforced by the web UI's API in 0.1.0; webhook in the outlook |
| Template values in a workspace | Copied by the web UI at creation; `spec.resources` and `spec.storage` stay required, the operator never reads template defaults (2026-12-04) |
| Disabled owners in FP-2 | The operator part of ADR-0007 (stop workspaces of disabled owners) is implemented in FP-2 (FP2-F-03) (2026-12-04) |
| Owner matches namespace | Checked by the operator (FP2-F-05) and the web UI's API; no ValidatingAdmissionPolicy (2026-12-04) |
| Initial admin name | `admin` by default; the CRD allows it, the web UI refuses it at sign-up and in the user administration (ADR-0012, 2026-12-06) |
| Initial admin password | Generated by the web UI into the Secret `<release>-initial-admin` unless the Helm values name an existing Secret; changed on first sign-in (2026-12-05) |
| Dex in kind | Served at `https://app.<base domain>/dex` on the `app` listener, installed by `make dex-up` only, not by the chart (2026-12-05) |
| Workspace callback | Runs through extAuth: Envoy Gateway passes `302`, `Location` and `Set-Cookie` of a denied check to the client (ADR-0010, 2026-12-05) |
| Sessions and keys | One master key in the Secret `<release>-keys`, generated by the first replica, with a derived key per purpose; revocation by `status.sessionsValidAfter`, rounded up to the next second; CSRF token in the session plus `Origin` check (ADR-0011, 2026-12-05) |
| Callback tokens | Short-lived (60 seconds) and bound to user and host, not single-use: a replay works only on the same host for the same user (ADR-0002, ADR-0011, 2026-12-05) |
| Password Secrets | In their own namespace `<release>-passwords`; the web UI reads only its keys and the initial admin's Secret in the system namespace, never the TLS key or the Cloudflare token (ADR-0014, 2026-12-08) |
| Dependency updates | Local scripts before every release and on demand, no Renovate app, no update pull requests; vulnerability scans locally only, not in CI (ADR-0016, 2026-12-08) |
| Accepted risks of 0.1.0 | Cluster-wide grants of operator and web UI, route attachment by namespace labels, public node addresses, one SecurityPolicy for all workspaces: documented, not closed (ADR-0015, 2026-12-08) |
| Sign-in limits | Counted in memory per replica: 20 attempts per minute per client address, 10 failures per 15 minutes per username and client address (per username only until 2026-12-08); at most four concurrent password hashes per replica (ADR-0011, 2026-12-05, FP6-F-05) |
| User administration | Admins type initial and reset passwords, which must be changed at the next sign-in; the API never returns a password; admins cannot change their own role, disable or delete themselves (ADR-0011, 2026-12-05) |
| YAML view | `Workspace`, home volume and pods only; the web UI gets no rights on Deployments, Services and HTTPRoutes (ADR-0013, 2026-12-07) |
| Workspace writes | Create for new workspaces, server-side apply for every change; name check and host preview through a dry run; `422` for refused values (ADR-0013, 2026-12-07) |
| API server egress | The operator detects the API server's addresses (EndpointSlices of `default/kubernetes`) and blocks them in every user NetworkPolicy, in addition to the configurable ranges (ADR-0009, 2026-12-05) |
| Resource requests | Requests equal limits in 0.1.0 |
| Git repository for the first clone | Public HTTPS repositories only in 0.1.0; private ones with Git credentials from FP-13 (ADR-0021) |
| Templates | Maintained with `kubectl` or Helm values in 0.1.0; every user may use every template |
| API group | `ide.appscape.xyz` |
| HTTP routing in the backend | `net/http` ServeMux of the standard library, no web framework (2026-12-04) |
| License | Apache-2.0 (2026-12-04) |
| TypeScript | TypeScript 6 for the SPA (ADR-0006) |
| Product name and repository | ide-workspaces (renamed from iac-workspaces on 2026-12-04, before any release), public repository (since 2026-12-08) [github.com/alirionx/ide-workspaces](https://github.com/alirionx/ide-workspaces), Go module `github.com/alirionx/ide-workspaces`, images under `ghcr.io/alirionx/ide-workspaces-*`, chart `ide-workspaces` (2026-12-04) |
| Local base domain | `ide-workspace.127.0.0.1.nip.io` in kind (FP0-F-07) |
| Release distribution | Images and the chart are public on GHCR; the chart is pushed as an OCI artifact to `oci://ghcr.io/alirionx/charts/ide-workspaces` and attached as `.tgz` to the GitHub release; a `v*` tag pushed by the user publishes them (FP6-F-06, 2026-12-08) |
| Release versioning | `version` and `appVersion` in `Chart.yaml` are set to the release version and committed before the tag; CI refuses a tag that does not match or lacks `docs/release-notes/<version>.md`, and publishes only after the end-to-end test (FP6-F-06, 2026-12-08) |
| End-to-end tests in CI | The Playwright test on kind runs on pushes to `main` and on version tags, not on pull requests (FP6-F-03, 2026-12-08) |
| Test cluster for 0.1.0 | kind only; a real cluster follows after the release (2026-12-08) |
| Order after 0.1.0 | FP-8 administration, then FP-12 Docker inside workspaces, then FP-14 backups; FP-7 idle shutdown in between as needed (2026-12-08) |
| Docker inside workspaces | Sysbox `RuntimeClass`, opt-in per template; no privileged containers (FP-12, 2026-12-08). Superseded on 2026-12-10 by ADR-0020, see below |
| Backups of home volumes | Platform function in the UI with an S3 target per user, operator-run backup jobs and restore into a new workspace (FP-14, 2026-12-08) |
| Admin view of workspaces | Own page "All workspaces" with a table and filters; actions reuse the dialogs of FP-5 (FP-8, 2026-12-08) |
| Workspaces for other users | Admins may create workspaces for enabled users, choosing the owner in the wizard (FP-8, 2026-12-08) |
| Templates from Helm and the UI | Templates of the Helm values are read-only in the UI; templates created in the UI are fully editable (FP-8, ADR-0017, 2026-12-08) |
| Retiring templates | `spec.deprecated` hides a template for new workspaces; existing ones keep it; delete only while unused (FP-8, ADR-0017, 2026-12-08) |
| Order after FP-8 | FP-11 image management (stage 1) before FP-12; the user's choice (2026-12-09) |
| Order after FP-11 | FP-12 developer extras next, as planned; FP-15 image components is placed in the order afterwards. The user's choice (2026-12-10) |
| Order after FP-12 | FP-13 private Git repositories before FP-14 backups, as private repositories came up while testing FP-12; FP-14 follows. The user's choice (2026-12-23) |
| Git credentials: use | For the first clone, the dotfiles and `git pull` and `git push` in the terminal, not only for the init containers (FP-13, ADR-0021, the user's choice 2026-12-23) |
| Git credentials: kind | HTTPS tokens per host, several per user; no SSH keys (FP-13, ADR-0021, the user's choice 2026-12-23) |
| Backup tool | restic in Jobs of the operator (FP-14, ADR-0022, the user's choice 2026-12-26) |
| Order after FP-14 | FP-16 editor extensions in images is specified next, once backup and recovery are completely done, including the acceptance on RKE2. The user's choice (2026-12-28) |
| Editor extensions: place | Fixed parts of the image as built-in extensions of code-server; users can disable but not update or remove them; the home is not touched (FP-16, ADR-0023, the user's choice 2026-12-29) |
| Editor extensions: versions | The newest stable version at build time unless the definition names one (FP-16, ADR-0023, the user's choice 2026-12-29) |
| Editor extensions: check | The web UI checks them against Open VSX; if it does not answer, saving stays possible (FP-16, ADR-0023, the user's choice 2026-12-29) |
| Editor settings in images | Included in FP-16, as defaults that the user's own settings override (FP-16, ADR-0023, the user's choice 2026-12-29) |
| Order after FP-16 | FP-10 port forwarding next. The user's choice (2026-12-29) |
| Port forwarding: access | Only the owner and admins, as for the workspace itself; no sharing (FP-10, ADR-0024, the user's choice 2026-12-29) |
| Port forwarding: domain | Under the base domain, no separate domain (FP-10, ADR-0024, the user's choice 2026-12-29) |
| Port forwarding: where | The PORTS view of VS Code and **Open port** in the web UI (FP-10, ADR-0024, the user's choice 2026-12-29) |
| Order after FP-10 | FP-7 idle shutdown next. The user's choice (2026-12-29) |
| Idle shutdown: open tab | An open browser tab counts as use, also without input (FP-7, ADR-0025, the user's choice 2026-12-29) |
| Idle shutdown: work without a browser | Does not count; users raise the timeout or switch it off where the template allows it (FP-7, ADR-0025, the user's choice 2026-12-29) |
| Idle shutdown: who sets it | The template gives a default and an optional maximum, users choose within them; without a setting nothing stops (FP-7, ADR-0025, the user's choice 2026-12-29) |
| Opening a stopped workspace | A page with a start button, no automatic start (FP-7, ADR-0025, the user's choice 2026-12-29) |
| Order after FP-7 | FP-9 limits per user next. The user's choice (2026-12-29) |
| Limits: CPU and memory | Only running workspaces count; stopped ones do not (FP-9, ADR-0026, the user's choice 2026-12-29) |
| Limits: where they are set | A default for everyone in the Helm values or on the **Settings** page, exceptions per user by admins on the **Users** page; without a setting nothing is limited (FP-9, ADR-0026, the user's choice 2026-12-29) |
| Settings page | Part of FP-9: default limits, blocked networks and container defaults can be changed, OIDC is shown; changing OIDC follows as FP-17 (ADR-0027, the user's choice 2026-12-29) |
| Blocked networks | Admins manage the whole list in the UI, also the entries from Helm; only the API server stays blocked in any case. The user accepted the risk of a taken-over admin account (FP-9, ADR-0027, 2026-12-29) |
| Limits: admins | The same rules as for everyone; an admin can change the own limits (FP-9, ADR-0026, the user's choice 2026-12-29) |
| Limits: retained volumes | Count towards the storage, and the UI names their share (FP-9, ADR-0026, the user's choice 2026-12-29) |
| Order after FP-9 | FP-17 OIDC in the UI next. The user's choice (2026-12-30) |
| OIDC in the UI | As in the user's project capi-navigator: one provider, discovery test before saving, preview, write-only secret, a switch that keeps the settings, local sign-in always on, turning it off ends the sessions of OIDC users (FP-17, ADR-0028, the user's choice 2026-12-30) |
| Order after FP-17 | FP-19 command-line tools in images, then FP-18 feature search. The user's choice (2026-12-30) |
| FP-15 image components | Dropped; only the feature search is built, as FP-18. The rest comes back with a concrete need (ADR-0029, the user's choice 2026-12-30) |
| Extension search | In the image dialog, asked live from Open VSX through the backend, so the typed text goes to `open-vsx.org` (FP-16, ADR-0023, the user's choice 2026-12-31) |
| Resources of a workspace | Changed under **Settings** in its menu, without an entry of their own (FP-5, the user's choice 2026-12-31) |
| Long forms | The image dialog in steps and the Settings page in tabs instead of one long form each (FP-9, FP-11, the user's choice 2026-12-31) |
| Options of a Feature | Stay a JSON field, with the catalog's options as help below it and a click to take one over, instead of a generated form (FP-18, ADR-0029, the user's choice 2026-12-30) |
| Features in the search | All of the public catalog, official ones first and marked, the others with their publisher (FP-18, ADR-0029, the user's choice 2026-12-30) |
| Command-line tools | Chosen from a list in the image dialog and installed with mise in the image's build, for DevOps engineers as a main audience; own sources from GitHub releases or a URL with checksum; maintained by admins and image maintainers, not per user (FP-19, ADR-0030, the user's choice 2026-12-30) |
| Backups of running workspaces | The workspace keeps running; files being written may be inconsistent (FP-14, ADR-0022, the user's choice 2026-12-26) |
| Backup encryption password | Generated by the web UI, shown to the user once and stored in the Secret (FP-14, ADR-0022, the user's choice 2026-12-26) |
| Testing backups | A local S3 server on kind, the acceptance on RKE2 against a bucket at Infomaniak (FP-14, the user's choice 2026-12-26) |
| Git credentials: management | Only by the user on the Account page; admins see hosts and usernames, never tokens (FP-13, ADR-0021, the user's choice 2026-12-23) |
| Docker inside workspaces (revised) | Rootless `dockerd` in a native sidecar of a pod with `hostUsers: false`, opt-in per template, instead of Sysbox, which supports Kubernetes v1.32 to v1.35 only and cannot be tested on kind; verified by a spike on kind (FP-12, ADR-0020, 2026-12-10) |
| Docker data | On the home volume under `~/.local/share/docker`: survives restarts, counts against the home size, follows its retention (FP-12, ADR-0020, 2026-12-10) |
| Docker resources | Fixed per template (`spec.docker.cpu`, `memory`), not chosen by users (FP-12, 2026-12-10) |
| Dotfiles repository | Per user on the Account page, prefilled in the wizard and changeable per workspace (FP-12, 2026-12-10) |
| Applying dotfiles | Once at the first start: clone into `~/.dotfiles`, run an install script or link the dotfiles, never block the start (FP-12, 2026-12-10) |
| Pod Security with Docker | Dynamic per user: a user's namespace enforces `privileged` only while one of their workspaces has Docker, `restricted` otherwise; `warn` and `audit` always `restricted`; a Docker workspace waits for the level (FP-12, ADR-0020, the user's choice 2026-12-10) |
| `--privileged` inside workspaces | Accepted that kernels which refuse a writable sysfs in a nested user namespace (7.0 on GitHub's runners) fail privileged inner containers; others work, and the end-to-end test accepts both outcomes (FP-12, ADR-0020, the user's choice 2026-12-21) |
| `/dev/net/tun` for the Docker sidecar | From a device plugin as an extended resource instead of a `hostPath` volume, which real nodes refuse to ID-map; the chart can install generic-device-plugin (FP-12, ADR-0020, the user's choice 2026-12-22) |
| Devcontainer support | First dropped from FP-12, as FP-11 covers Dev Container Features; then, on the same day, narrowed to an import of a `devcontainer.json` into an image of FP-11. Workspaces do not evaluate a project's `devcontainer.json` (FP-12, 2026-12-10) |
| Devcontainer import | Pasted or uploaded and read in the browser, no fetching of URLs by the web UI (no SSRF); features and name are taken, the base image stays ours and the imported image is a hint; the rest is listed as not imported (FP12-F-09, 2026-12-10) |
| Image management stages | Stage 1 (FP-11): link repositories, bootstrap the workflow, edit images from the base image and Dev Container Features, build status, rebuild, use in templates, pull secrets; stage 2 (FP-15): own components, catalog search, impact view, webhooks, GitHub App (ADR-0019, 2026-12-09); stage 2 dropped except for the search (ADR-0029, 2026-12-30) |
| Git providers in FP-11 | GitHub with a fine-grained PAT and Gitea with an access token, behind one interface (ADR-0019, 2026-12-09); the GitHub App was dropped with FP-15 (ADR-0029, 2026-12-30) |
| Build status | The web UI polls the provider's Actions API on demand instead of receiving webhooks, so it works on kind and behind firewalls (ADR-0019, 2026-12-09) |
| Repository tokens | Entered in the UI and stored by the web UI as Secrets in the password namespace, never returned (ADR-0019, 2026-12-09) |
| Private images | Supported in FP-11: pull credentials per image repository, copied by the operator into the user namespaces that need them (ADR-0019, 2026-12-09) |
| Image editors | Admins and the new role `image-maintainer` (ADR-0019, 2026-12-09) |
| Acceptance of FP-11 | GitHub: the empty repository `alirionx/ide-images-test`, created by the user, with its own fine-grained PAT; Gitea: only the local instance of `make gitea-up` with its own test repository. Claude writes only to these repositories; no other Gitea instance is used (2026-12-09) |
| Workspaces that cannot start | The operator reads the pods and fails a workspace at once on a crash loop, an image pull back-off or an invalid configuration, instead of after the 10-minute progress deadline (FP2-F-09, ADR-0018, 2026-12-09) |

### Open questions

- [ ] Which OIDC provider in production (Keycloak, Authentik, Google, Entra ID)? Not blocking: any OIDC provider works.
- [ ] Which cluster and StorageClass (does it allow volume expansion)? Not needed for 0.1.0. A QA run on an RKE2 test cluster at Infomaniak (OpenStack, Calico, Cinder CSI with volume expansion) passed on 2026-12-08: end-to-end test, network isolation and online volume growth; it is not part of CI. The acceptance of FP-12 ran there on 2026-12-23 (RKE2 v1.37.2, Debian 13, Let's Encrypt certificates): all three end-to-end tests pass, Docker with the chart's TUN device plugin; privileged inner containers are refused there (ADR-0020).
- [x] Docker inside workspaces (FP-12)? Yes, with Sysbox, see the decisions (2026-12-08); revised to a rootless sidecar with user namespaces (ADR-0020, 2026-12-10).
- [x] Backups of home volumes (FP-14) before the first productive use? As a platform function with S3 after FP-8 and FP-12, see the decisions (2026-12-08).
- [x] Per-user limits (FP-9)? Yes: number of workspaces, CPU and memory of the running ones, storage; see the decisions (2026-12-29).

### Notes for Claude Code and other coding agents

1. Work on exactly one feature pack at a time, starting with FP-0; begin the next only when all MUST acceptance criteria are met.
2. Read sections 4 and 5 before every pack; they apply to all packs.
3. Keep builders pure and write the golden-file test first.
4. Verify Gateway API, Envoy Gateway, cert-manager, kubebuilder and code-server fields and flags against the pinned versions instead of relying on memory; record them in `versions.yaml`.
5. At the end of each pack run `make lint test`, tick the acceptance criteria here and update the status table in `CLAUDE.md`.
6. Record decisions that refine or deviate from this document as a short ADR under `docs/adr/`.
