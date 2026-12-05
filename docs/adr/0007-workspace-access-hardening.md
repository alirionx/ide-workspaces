# ADR-0007: Workspace access hardening

- Status: accepted
- Date: 2026-12-04
- Pack: FP-2, FP-3, FP-4
- Refines: ADR-0002, requirements section 4 "Authentication and authorization"
- Refined by: ADR-0009 (the maximum duration is a stream duration)

## Context

A review of the workspace access flow of ADR-0002 found three gaps:

1. **Open connections survive revocation.** extAuth checks a WebSocket only at the upgrade
   request. Editor and terminal connections then run without a request timeout and with an idle
   timeout of at least one hour. A user who is disabled, or who signs out everywhere, keeps an
   open terminal until the connection drops.
2. **Open redirects.** `/auth/workspace?rd=<URL>` and `/.ide-auth/callback?…&rd=<path>` take a
   redirect target from the request. Unchecked, the app redirects signed-in users (with a fresh
   token) to any host.
3. **Tokens in logs.** The callback token travels in the query string. Envoy's default access log
   records path and query, so tokens would end up in logs (NF-01).

In addition, an admin may open any workspace; such access should be traceable.

## Decision

- **Disabled owners' workspaces stop.** While a workspace's owner has `spec.disabled: true`, the
  operator scales the workspace's Deployment to 0 without changing `spec.running`; the workspace
  shows phase `Stopped` and condition `OwnerActive=False` (reason `OwnerDisabled`). Re-enabling
  the user restores the state given by `spec.running`. Stopping the pod cuts every open
  connection.
- **Maximum connection duration.** The Gateway closes downstream connections on the `workspaces`
  listener after a maximum duration (default 12 hours, matching the cookie lifetime, configurable).
  code-server reconnects on its own, and the new upgrade request passes `/authz` again. This
  covers "sign out everywhere", password changes and a revoked admin role for open connections.
- **Redirect validation.** `/auth/workspace` accepts `rd` only as an `https` URL whose host is a
  workspace host under the base domain that maps to an existing workspace; otherwise it shows an
  error page. The callback accepts `rd` only as an absolute path (starting with a single `/`).
- **No tokens in logs.** The access log of the `workspaces` listener records the path without the
  query string; the backend never logs tokens or cookies.
- **Audit event.** When `/authz` issues a workspace cookie to a user who is not the workspace's
  owner (an admin), it writes a structured log event with user, workspace and owner, once per
  cookie and not per request.

## Consequences

- Disabling a user cuts their access at once, also for open terminals, at the cost of stopping
  their workspaces; data on the home volume is kept.
- "Sign out everywhere" and password changes reach open connections within at most 12 hours
  instead of immediately. Restarting workspaces on every such change was rejected as too
  disruptive.
- Long sessions see a short reconnect every 12 hours.
- The operator watches `WorkspaceUser` for workspace reconciliation, not only for namespaces.
- The exact Envoy Gateway fields for the maximum connection duration and the access log format are
  verified against the pinned version in FP-3 (FP3-F-08). FP-3 found that a maximum connection
  duration does not end HTTP/1.1 WebSockets; it is implemented as a maximum stream duration
  (ADR-0009).
