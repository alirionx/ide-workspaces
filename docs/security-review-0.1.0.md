# Security review of release 0.1.0

- Date: 2026-12-08
- Requirement: FP6-F-05 (review against NF-01 to NF-07 and a gitleaks scan)
- Scope: web UI backend (`cmd/webui`, `internal/webui`), operator (`cmd/operator`,
  `internal/controller`, `internal/builder`, `internal/naming`, `api/v1alpha1`), Helm chart,
  container images, CI workflows, dependencies.
- Method: two independent code reviews (web UI; operator, chart, images, CI), checked against
  the code before fixing; gitleaks, govulncheck and `pnpm audit`; the end-to-end test and network
  probes on kind after the fixes. The QA run on the RKE2 test cluster (`versions.yaml`) covered
  network isolation and Pod security of workspaces on a real cluster.

## Result

All requirements pass, NF-04 and NF-07 with the risks accepted in ADR-0015. Every finding of
severity high or medium is fixed or decided:

| Requirement | Verdict | Evidence |
| --- | --- | --- |
| NF-01 Secrets stay secret | pass | No password, hash, token, cookie, OIDC code or client secret in logs or API responses; the Envoy access log drops query strings; failed sign-ins log the username only if it is a valid one |
| NF-02 Workspace pods without privileges | pass | UID/GID 1000, non-root, no privilege escalation, all capabilities dropped, RuntimeDefault seccomp, no ServiceAccount token, PSA `restricted` on user namespaces; `gitRepo` reaches the clone only as a quoted variable after `--` |
| NF-03 CSRF, Origin, CSP, sign-in limits | pass | CSRF token (constant-time) plus exact `Origin` on every write; CSP, `nosniff`, `no-referrer` and now HSTS on every app response; sign-in limits per address and per username and address, with at most four concurrent hashes |
| NF-04 Least-privilege RBAC | pass with accepted risks | Web UI Secrets split off into their own namespace (ADR-0014); cluster-wide operator and PVC grants accepted (ADR-0015); the RBAC table in section 4 now lists every grant |
| NF-05 Authorization in the backend | pass | User and namespace from the session only; admin routes check the current role; template limits, image and storage rules enforced in the API; sessions bound to the user's creation |
| NF-06 Dependencies and gitleaks | pass | Local scripts instead of the Renovate app (ADR-0016): `make versions-report`, `deps-update`, `vulncheck`, `image-scan`, run before every release (`docs/maintenance.md`); gitleaks finds nothing in the history and the working tree |
| NF-07 code-server only through the Gateway with extAuth | pass with accepted risks | ClusterIP service; ingress only from the Gateway's Envoy pods; extAuth on the whole `workspaces` listener with `failOpen: false`; `app` listener only for the release namespace; risks of ADR-0015 items 2 to 4 |

## Findings

| # | Severity | Requirement | Finding | Resolution |
| --- | --- | --- | --- | --- |
| 1 | high | NF-03 | Parallel sign-ins (19 MiB argon2id each, also for unknown users) could exceed the web UI's memory limit and end the process, and `/authz` with it | Fixed: at most four hashes per replica (`d6f8804`) |
| 2 | high | deps | `dompurify` 3.4.17 in `monaco-editor` (SAFE_FOR_TEMPLATES bypass) | Fixed: pnpm override to 3.5.1 (`bb5860a`) |
| 3 | medium | deps | govulncheck: reachable GO-2026-6859 in `net/http` and three in OpenTelemetry and gRPC | Fixed: Go 1.27.4, OpenTelemetry 1.48, gRPC 1.85 (`e6726fc`) |
| 4 | medium | NF-04, data safety | The operator took over an existing foreign `ws-<name>` namespace and deleted it with the user; OIDC sign-up lets anybody pick the name | Fixed: `NamespaceConflict`, no takeover, no deletion, no workspaces in unmanaged namespaces (`df5caf7`) |
| 5 | medium | NF-04, NF-01 | The web UI could read and change every Secret of the system namespace, including the TLS key and the Cloudflare token | Fixed: password Secrets in their own namespace, ADR-0014 (`e09ddaf`) |
| 6 | medium | NF-04 | Operator grants on Deployments, Services, PVCs and HTTPRoutes are cluster-wide | Accepted, ADR-0015 item 1 |
| 7 | low | NF-03 | Failures counted per username let anybody lock out `admin` | Fixed: per username and client address (`372e670`) |
| 8 | low | NF-03 | Any pod could reach the web UI and forge `X-Forwarded-For` or ask `/authz` | Fixed: NetworkPolicy for the web UI (`450abac`) |
| 9 | low | NF-05 | Sessions of a deleted user carried over to a new user of the same name | Fixed: values issued before the user's creation are refused (`372e670`) |
| 10 | low | NF-05 | Callback tokens ignored "sign out everywhere" for up to 60 seconds | Fixed: tokens carry their issue time (`372e670`) |
| 11 | low | NF-05 | `/auth/workspace` revealed whether another user's workspace exists | Fixed: the right is checked first (`372e670`) |
| 12 | low | NF-02 | Workspace Trust was off: a cloned repository could run tasks on opening | Fixed: Workspace Trust on (`9941de3`) |
| 13 | low | NF-04 | The web UI may delete PVCs and read pods, events and logs in every namespace | Accepted, ADR-0015 item 1 |
| 14 | low | NF-07 | Whoever may label namespaces can attach routes to the `workspaces` listener | Accepted, ADR-0015 item 2 |
| 15 | low | NF-07 | Public node addresses are not blocked for workspaces | Accepted and documented, ADR-0015 item 3 |
| 16 | low | NF-07 | Nothing checks that the extAuth SecurityPolicy exists and is accepted | Accepted; check step in the install guide, ADR-0015 item 4 |
| 17 | low | NF-03 | HSTS missing | Fixed (`00b3b97`) |
| 18 | low | chart | `/0` block ranges were dropped silently; a zero stream duration and HTTP origins were accepted | Fixed: refused by schema and operator (`450abac`) |
| 19 | info | CI | Images were pushed on `main` even when the end-to-end test failed | Fixed: pushes wait for e2e (`5d1c64d`) |
| 20 | info | NF-03 | Behind a load balancer that translates source addresses, all clients share one sign-in limit | Documented: `externalTrafficPolicy: Local` (ADR-0011, install guide) |
| 21 | info | NF-05 | A callback URL works in any browser for 60 seconds | Documented in ADR-0011; only the owner can pass on their own URL |
| 22 | info | images | Base images pinned by tag, not digest; the code-server package is downloaded without a checksum | Open, see below |
| 24 | medium | images | code-server's bundled Node packages `tar`, `undici` and `ws` have HIGH findings (Trivy); 4.149.0 fixed the CRITICAL one in `cross-spawn` | Open upstream: update code-server when a release fixes them (`make image-scan` before every release); named in the release notes |
| 23 | info | NF-03 | Timing difference of a few milliseconds between local and unknown users; no limit on SSE streams per user | Open, see below |

## Scans

| Scan | Result |
| --- | --- |
| gitleaks v8.30.1 (`make secrets-scan`), history and working tree | no leaks |
| govulncheck, after the fixes | 0 reachable vulnerabilities (1 in an imported package, not called) |
| `pnpm audit --prod`, after the fixes | no known vulnerabilities |
| `pnpm audit` (dev dependencies) | moderate findings in `glob`/`minimatch` below `@vue/test-utils`; test tooling only, not shipped |
| Trivy 0.77.0 (`make image-scan`), HIGH and CRITICAL with a fix | operator and web UI: none. devbox-base: a Debian `libzstd1` fix (gone since the image runs `apt-get upgrade`, ADR-0016) and 28 findings in code-server 4.146.0's bundled Node packages (`cross-spawn`, `tar`, `undici`, `ws`). With code-server 4.149.0 (release 0.1.0) 27 HIGH findings remain in `tar`, `undici` and `ws`, no CRITICAL |

## Open items for later packs

- Admission policies for the operator's and web UI's service accounts and for the user namespace
  labels; node addresses in the egress block list; an operator check of the SecurityPolicy
  (ADR-0015).
- Digests for base images, a checksum for the code-server package.
- code-server's bundled Node packages (finding 24).
- Constant-time sign-in for local and unknown users, a limit on event streams per user.
