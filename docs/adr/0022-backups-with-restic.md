# ADR-0022: Backups of home volumes with restic

- Status: accepted
- Date: 2026-12-26, accepted 2026-12-27
- Pack: FP-14
- Refines: hard rules 2 and 10 (CLAUDE.md), requirements section 4 "State storage", "RBAC" and
  "Networking", section 5, NF-01, NF-04

## Context

Home volumes hold the only copy of a user's work. FP-14 backs them up to S3 as a platform function
(2026-12-08). VolumeSnapshots are no base for it: neither kind nor the RKE2 test cluster serves
the snapshot API, and snapshots stay with the storage provider.

The user decided on 2026-12-26: restic writes the backups; workspaces keep running meanwhile; the
web UI generates the encryption password and shows it once; tests run against a local S3 server,
the acceptance also against a bucket at Infomaniak.

Tried on 2026-12-26 with restic 0.20.0 and versitygw 1.12.0 in local containers, as UID 1000
without capabilities and with a read-only root file system: init, backup, restore of a snapshot's
subfolder into an empty volume (owner, mode and symlinks kept), forget, prune and check work.
Exit codes: 10 no repository, 12 wrong password, 3 a snapshot was written but files were unreadable.

## Decision

- **One restic repository per user** in the user's own bucket and prefix. Workspaces are told
  apart by restic's host name. The operator runs at most one backup Job per user at a time, as
  pruning locks the repository.
- **Jobs in the user namespace.** Each action is a Job `ws-backup-<id>` with the pinned restic
  image, as UID 1000 under Pod Security `restricted`, without ServiceAccount token. A backup mounts the home
  read-only. As home volumes are `ReadWriteOnce`, a Job for a running workspace is bound to its
  node by pod affinity; a stopped workspace that is started during a backup waits for it.
- **Backups are resources.** A namespaced `WorkspaceBackup` is one backup, with phase, snapshot ID,
  size and time in its status. The web UI creates it on demand, the operator on schedule. The Job
  reports through its termination message, so nobody parses logs. Backups outlive their workspace.
- **Credentials** follow ADR-0021: the web UI writes `user-<username>-backup` into the new
  namespace `<release>-backup-credentials`; the operator copies it as `ws-backup-credentials` into
  the user namespace, where only the Jobs use it, never a workspace pod.
- **Encryption password.** The web UI generates it and returns it exactly once, in the response
  that creates the target. This is the single exception to hard rule 10. Whoever loses both the
  cluster and the password loses the backups. An existing repository is connected by entering its
  password; a Job then lists its snapshots and the operator recreates the `WorkspaceBackup`
  resources. That is the way back after losing a cluster.
- **Restore only into a new workspace**, by a Job that runs after the volume is created and before
  the Deployment. A restore never writes to a volume that holds data.
- **Docker data is left out.** `~/.local/share/docker` has files of other UIDs, which UID 1000
  cannot read, and copying a running daemon's data is not consistent. Images can be pulled again;
  **Docker volumes, such as a database in a container, are not backed up**. `~/.cache` is left out too.
- **Network.** The web UI never contacts the S3 endpoint (no SSRF); only the Jobs do, under the
  user namespace's NetworkPolicy. For an S3 server at a private address the chart takes CIDRs that
  an additional NetworkPolicy opens for the backup Jobs only, and a CA certificate.

### Details settled while implementing (2026-12-27)

- restic repeats failed requests for up to 15 minutes. Every Job therefore first opens the
  repository with a limit of 40 seconds, and the operator explains the cause from the message
  restic repeated. A missing bucket is reported, never created.
- A termination message holds 4096 bytes, so a check reports at most 30 snapshots, and the operator
  runs it again for the next page.
- The retention runs in the Job of a scheduled backup, right after it, and only over scheduled
  snapshots; the Job reports which of them are left.
- The bucket's data is deleted only for a `WorkspaceBackup` deleted with the annotation
  `ide.appscape.xyz/delete-data`, which the web UI sets after the user confirmed (hard rule 8).
  Deleting the resource with `kubectl`, removing the target or deleting the user keeps the data.
- Endpoint, bucket and prefix of a target are fixed; another location is a new target. Snapshot IDs
  are kept as their first 16 characters.

### Limits (2026-12-31)

- A bucket is under the control of its user, and every imported snapshot becomes a resource that
  operator and web UI keep in memory. The operator therefore imports the newest 500 backups per user
  at most and says so on the Account page; the rest stays in the bucket (security review of 0.2.0).
- When more than 200 scheduled snapshots remain after the retention, the report has no room for
  them. The Job then names none, and the list stays as it is until the next check.
- Without `backups.allowedCIDRs` the operator deletes the NetworkPolicy of earlier values.

### CA certificate per target (2026-12-28)

- Users enter the CA certificate of a server with a private CA in the target itself. It is trusted in
  addition to the public CAs and `backups.caSecret`, only by the Jobs of this user. Only
  certificates are accepted, so a private key pasted by mistake is never stored.
- Private **addresses** stay the admin's decision (`backups.allowedCIDRs`): opening one lets a user
  reach into the internal network, trusting a CA does not.

## Consequences

- Files being written during a backup may be inconsistent; databases need their own dump.
- Hard rule 2 grows by `WorkspaceBackup` and the backup credential Secrets.
- The credentials can delete the backups; protection against that needs versioning or object lock
  at the S3 provider.
- Deleting a user deletes the credentials and resources, never the data in the bucket.
- Unsaved memory, running processes and the workspace's image are not part of a backup.
