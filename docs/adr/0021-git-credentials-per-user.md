# ADR-0021: Git credentials per user

- Status: accepted
- Date: 2026-12-23
- Pack: FP-13
- Refines: hard rule 2 (CLAUDE.md), requirements section 4 "State storage" and "RBAC", section 5
  "Child resources of a workspace" and "Pod spec", NF-01, NF-04

## Context

Workspaces clone `spec.gitRepo` and the dotfiles repository (FP12-F-07) from public HTTPS URLs
only. Users who work on private repositories clone them by hand in the terminal and store a token
there themselves. FP-13 lets users store Git credentials once and use them in every workspace.

The user decided on 2026-12-23:

- The credentials serve the first clone, the dotfiles and, in the terminal, `git pull` and
  `git push`; they are not limited to the init containers.
- Users store HTTPS tokens per host (for example `github.com`, `gitea.example.com`), several per
  user; no SSH keys.
- Only users manage their own credentials; admins see the hosts, never a token, and cannot change
  them.

## Decision

- **Source Secret.** The web UI stores a user's credentials in one Secret `user-<username>-git` in a
  new namespace, `<release>-git-credentials` by default (chart value `gitCredentials.namespace`,
  flag `--git-credential-namespace` of both binaries). It holds a list of entries with host,
  username, token and the time of the last change. The Secret carries an owner reference to the
  `WorkspaceUser`, so it goes with the user. The chart creates the namespace with the Pod Security
  level `restricted` and keeps it on uninstall, like the password namespace (ADR-0014).
- **Separate namespace.** The password namespace is closed to the operator (ADR-0014, ADR-0019),
  and the pull-secret namespace has a different purpose and readers. In the new namespace the web
  UI may get, create, update and delete Secrets, without list or watch; the operator reads them.
- **Copy into the user namespace.** The `WorkspaceUser` reconciler applies a Secret
  `ws-git-credentials` in `ws-<username>` while the source exists, and deletes it otherwise. A pure
  builder renders the copy: one line per entry in the format of Git's credential store,
  `https://<username>:<token>@<host>`, with username and token percent-encoded. The operator watches
  the source Secrets and maps them to their user by name.
- **Mount in the pod.** Every workspace pod mounts `ws-git-credentials` read-only at
  `/var/run/ide-workspaces/git` in the containers `ide`, `git-clone` and `dotfiles`, as an
  optional Secret volume, so the pod starts without it and its template does not change when a
  user adds or removes credentials. The Docker sidecar does not mount it, so inner containers
  cannot read it. The kubelet updates the mounted file within about a minute, so a new token works
  in running workspaces without a restart.
- **Git configuration by environment.** The three containers get `GIT_CONFIG_COUNT`,
  `GIT_CONFIG_KEY_0=credential.helper` and as `GIT_CONFIG_VALUE_0` a helper that answers only `get`
  from the mounted file through `git credential-store` and ignores `store` and `erase`, as the file
  is read-only. The user's `~/.gitconfig` stays untouched, and helpers configured there are asked
  as well. The builder's `GIT_CONFIG_*` variables replace template variables of the same names.
- **No contact with the host.** The web UI does not check credentials against their host, so it
  sends no requests to addresses that users enter (no SSRF). Users see a failed clone in
  `~/.dotfiles.log` or the pod log of `git-clone` (Diagnostics), as before.
- **No credentials in URLs.** `gitRepo` and `dotfilesRepo` refuse URLs with user information
  (`https://user:token@host/...`), which would end up in plain text in the `Workspace`.

## Consequences

- Hard rule 2 grows by the Git credential Secrets that the web UI writes; the operator reads the
  Git credential namespace and manages `ws-git-credentials` in user namespaces, with its existing
  cluster-wide Secret rights (ADR-0019), its cache extended by the new namespace.
- Running workspaces restart once at the upgrade to FP-13, because the mount and the environment
  change their pod template.
- A token is readable as a file by everything that runs as UID 1000 in the workspace container:
  the user's own processes and extensions. That is the same as a token the user stores in the
  terminal. Admins with workspace access (ADR-0007) can read it there as well; the audit log
  records such access.
- One token per host: repositories on the same host that need different tokens are not supported.
  Git's `credential.useHttpPath` could add per-path entries later.
- Git servers inside the cluster stay unreachable from workspaces (NetworkPolicy, FP3-F-06).
