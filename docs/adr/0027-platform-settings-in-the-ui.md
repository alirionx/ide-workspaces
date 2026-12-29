# ADR-0027: Platform settings in the UI

- Status: accepted
- Date: 2026-12-29
- Pack: FP-9
- Refines: hard rules 2 and 9 (CLAUDE.md), ADR-0009, FP3-F-06, requirements sections 4 and 5

## Context

The settings of the platform are Helm values. They reach operator and web UI as flags, so every
change needs access to the cluster and a Helm upgrade. The default limits of FP-9 are a setting
admins change in daily work.

The user decided on 2026-12-29: a **Settings** page for admins; the default limits, the defaults of
containers without resources and the networks workspaces must not reach can be changed there, the
latter completely, also the entries from Helm; OIDC is shown only, and changing it becomes a pack of
its own.

## Decision

- **One custom resource, `PlatformSettings` `default`.** It holds only what admins changed in the UI.
  State stays in custom resources (hard rule 1). The operator watches it and the web UI reads it for
  every check, so changes apply without a restart.
- **Helm gives the starting value, the UI overrides it.** A block in the resource replaces its Helm
  value as a whole, and removing the block brings the Helm value back. The chart never creates or
  changes the resource, so an upgrade does not undo what an admin set. The page always shows which
  of the two applies.
- **The list of blocked networks can be changed completely.** Removing an entry needs a confirmation
  that names what becomes reachable, and every change is logged.
- **The API server stays blocked.** Its addresses are detected and added by the operator and are not
  part of the list.
- **Container defaults** (`operator.limitRange`) can be changed as well. They hardly matter, because
  workspaces and backups set their own resources; the page says so.
- **Shown only:** OIDC, without its client secret.

## Alternatives

- **The UI writes the Helm values:** needs rights on the Helm release and collides with GitOps.
- **A ConfigMap:** no schema, no validation at the API server, and a second way to store state.
- **Entries from Helm stay blocked, and the UI only adds more:** safer, but admins who manage the
  platform in the browser would still need Helm. The user decided against it.
- **Changing OIDC now:** a wrong value locks out all OIDC users, and a new issuer orphans their
  accounts. It needs a connection test and protection of its own (FP-17).

## Consequences

- **Accepted risk** (by the user, 2026-12-29): whoever takes over an admin account can open internal networks and the cloud
  metadata service to all workspaces, which so far needed access to the cluster. Admins can already
  enter every workspace. The log shows such changes, and the isolation between users does not
  depend on the list, as their namespaces admit only the Gateway and the operator.
- A value changed in the UI no longer follows the Helm value. The page and
  `kubectl get platformsettings default -o yaml` show it.
- Whether a newly blocked network also cuts existing connections depends on the network plugin.
