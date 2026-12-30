# Architecture decision records

One short ADR per decision that deviates from or refines `docs/requirements.md` or the concept draft `docs/rough-concept.md`.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](0001-envoy-gateway-with-gateway-api.md) | Envoy Gateway with the Gateway API instead of ingress-nginx | accepted |
| [0002](0002-host-only-session-cookies.md) | Host-only session cookies per workspace | accepted |
| [0003](0003-built-in-user-management.md) | Built-in user management with local and OIDC users | accepted |
| [0004](0004-user-namespaces-reconciled-by-the-operator.md) | User namespaces reconciled by the operator | accepted |
| [0005](0005-retained-home-volumes.md) | Retained home volumes, reused only on confirmation | accepted |
| [0006](0006-typescript-6-for-the-spa.md) | TypeScript 6 for the SPA | accepted |
| [0007](0007-workspace-access-hardening.md) | Workspace access hardening: revocation, redirects, logs, audit | accepted |
| [0008](0008-workspace-pod-startup.md) | Workspace pod startup: entrypoint seeds, the operator passes arguments | accepted |
| [0009](0009-gateway-timeouts-logs-and-network-isolation.md) | Gateway timeouts, access log and network isolation | accepted |
| [0010](0010-extauth-callback-through-authz.md) | The workspace callback runs through extAuth | accepted |
| [0011](0011-sessions-keys-and-sign-in-limits.md) | Sessions, keys, CSRF and sign-in limits without shared state | accepted |
| [0012](0012-initial-admin-named-admin.md) | The initial admin is named "admin" | accepted |
| [0013](0013-workspace-api-details.md) | Workspace API: creating, previews, YAML view and the event stream | accepted |
| [0014](0014-password-secrets-in-their-own-namespace.md) | Password Secrets in their own namespace | accepted |
| [0015](0015-accepted-risks-of-release-0.1.0.md) | Accepted risks of release 0.1.0 | accepted |
| [0016](0016-dependency-updates-with-local-scripts.md) | Dependency updates with local scripts instead of the Renovate app | accepted |
| [0017](0017-administration-of-workspaces-and-templates.md) | Administration of workspaces and templates | accepted |
| [0018](0018-early-failure-of-workspace-pods.md) | Early failure of workspace pods | accepted |
| [0019](0019-image-management-stage-1.md) | Image management, stage 1 | accepted, stage 2 dropped (ADR-0029) |
| [0020](0020-docker-in-workspaces-with-a-rootless-sidecar.md) | Docker inside workspaces with a rootless sidecar | accepted |
| [0021](0021-git-credentials-per-user.md) | Git credentials per user | accepted |
| [0022](0022-backups-with-restic.md) | Backups of home volumes with restic | accepted |
| [0023](0023-editor-extensions-and-settings-in-images.md) | Editor extensions and settings in images | accepted |
| [0024](0024-port-forwarding-by-host.md) | Port forwarding by host | accepted |
| [0025](0025-idle-shutdown.md) | Idle shutdown | accepted |
| [0026](0026-limits-per-user.md) | Limits per user | accepted |
| [0027](0027-platform-settings-in-the-ui.md) | Platform settings in the UI | accepted |
| [0028](0028-oidc-settings-in-the-ui.md) | OIDC settings in the UI | accepted |
| [0029](0029-feature-search-instead-of-image-components.md) | Feature search instead of image components | accepted |
| [0030](0030-command-line-tools-in-images.md) | Command-line tools in images | accepted |
