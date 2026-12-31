# Security review of release 0.2.0

- Date: 2026-12-31
- Scope: everything added since [0.1.0](security-review-0.1.0.md): administration in the UI (FP-8),
  image management (FP-11, FP-16, FP-18, FP-19), Docker in workspaces and dotfiles (FP-12), Git
  credentials (FP-13), backups (FP-14), ports (FP-10), idle shutdown (FP-7), limits and settings
  (FP-9), single sign-on in the UI (FP-17), and the updated dependencies.
- Method: two independent code reviews against NF-01 to NF-07 and the hard rules (web UI and image
  builds; operator, chart and pods), every finding of severity medium checked against the code before
  fixing; gitleaks, govulncheck, `pnpm audit` and Trivy; the end-to-end test on kind after the fixes;
  an upgrade from 0.1.0 in a cluster of its own.

## Result

No finding of severity high. The three of severity medium are fixed.

Checked without a finding: roles and access to other users' objects, CSRF protection, secrets in
responses and logs, takeover of accounts through OIDC, parsing of port hosts, injection into scripts,
Jobs and workflows, cross-site scripting, privileges of pods, NetworkPolicies between users, and the
rules against losing home volumes.

## Findings

| # | Severity | Requirement | Finding | Resolution |
| --- | --- | --- | --- | --- |
| 1 | medium | NF-05 | A Git server or registry named by an image maintainer could redirect the web UI to addresses inside the cluster, and parts of the answer were shown | Fixed: redirects and token services only on the same host over HTTPS, no foreign bodies in messages (`7988cd9`, ADR-0019) |
| 2 | medium | NF-01 | The build step for command-line tools gave the workflow's token, which may push packages, to an image whose programs a third-party Feature may have replaced | Fixed: tools are downloaded in the image from before the Features (`960df53`, ADR-0030) |
| 3 | medium | availability | A user's bucket could hold any number of snapshots, each imported as a resource that operator and web UI keep in memory | Fixed: the newest 500 per user (`b4a2d70`, ADR-0022) |
| 4 | low | NF-07 | Clearing `backups.allowedCIDRs` left the networks open for backup Jobs | Fixed (`b4a2d70`) |
| 5 | low | NF-01 | Git and backup credentials of a deleted user stayed until the garbage collection | Fixed: deleted with the user (`be18157`) |
| 6 | low | data safety | With more than 200 scheduled backups left after the retention, all of them dropped out of the list; the bucket kept them | Fixed (`b4a2d70`) |
| 7 | info | NF-03 | Links sent by a Git provider were not checked for their scheme | Fixed (`7988cd9`) |
| 8 | low | NF-05 | Several sign-ups at the same moment with one OIDC identity may create several accounts for it | Open; each account is an ordinary one, and admins can delete the surplus |
| 9 | low | NF-05 | Pages of other workspaces can send requests, without reading the answers, to a port host the user has opened | Accepted and documented, ADR-0024 |
| 10 | low | availability | Workspace pods and the Docker sidecar have no limit for ephemeral storage | Open; Docker's data lies in the home volume |
| 11 | low | NF-07 | The default list of blocked networks lacks Azure's platform address `168.63.129.16` and the NAT64 range `64:ff9b::/96` | Documented in the install guide; add them where they apply |
| 12 | info | supply chain | The actions of the generated workflow and the images of restic and the device plugin are pinned by tag, not by digest | Open, as for the base images of 0.1.0 |
| 13 | info | NF-04 | A `Workspace` created with `kubectl` right after its user may be reconciled before the namespace is ready; it is retried | Accepted; the web UI waits for it |
| 14 | info | docs | The RBAC table named a right on `PlatformSettings` that the role does not grant | Fixed (`bac3f74`) |

The accepted risks of [ADR-0015](adr/0015-accepted-risks-of-release-0.1.0.md) still apply.

## Scans

| Scan | Result |
| --- | --- |
| gitleaks (`make secrets-scan`), history and working tree | no leaks |
| govulncheck v1.11.0 | no vulnerabilities |
| `pnpm audit --prod` | no known vulnerabilities |
| `pnpm audit` (dev dependencies) | four advisories in `glob` and `minimatch` below `js-beautify`, used by the tests only; its fixed release 2.1.0 was younger than the three days we wait (`docs/maintenance.md`) |
| Trivy (`make image-scan`), HIGH and CRITICAL with a fix | No CRITICAL. Operator and web UI: none. devbox-base: 35 HIGH, 21 in `tar` of code-server 4.151.0, 7 each in Docker Buildx and Compose. dockerd: 24 HIGH, 14 in Buildx and Compose, 5 in runc, 4 in containerd's programs, 1 in RootlessKit |

The findings in the two workspace images sit in the newest upstream releases of code-server and
Docker of that day; only a newer release of those can fix them. They run as the user of the workspace
inside its own isolation.

## Open items for later packs

- One account per OIDC identity also for parallel sign-ups (finding 8).
- Limits for ephemeral storage (finding 10).
- Digests for actions and images (finding 12), and the open items of 0.1.0.
