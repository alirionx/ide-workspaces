# ADR-0004: User namespaces reconciled by the operator

- Status: accepted
- Date: 2026-12-04
- Pack: FP-2, FP-3
- Refines: concept draft, section "Web UI and API" (namespace bootstrap by the backend)

## Context

In the concept the web UI backend creates each user namespace with ResourceQuota, LimitRange and
NetworkPolicy on first use. The backend is the component exposed to the internet; it would need
cluster-wide rights on Namespaces and NetworkPolicies, and a compromised backend could remove the
isolation between users.

## Decision

- The operator reconciles each `WorkspaceUser` into its namespace `ws-<username>` with labels, a
  LimitRange and the NetworkPolicies (FP-3); ResourceQuotas follow with FP-9.
- The backend only writes `WorkspaceUser` and `Workspace` resources and has no rights on
  Namespaces, NetworkPolicies, Deployments or Routes.
- Deleting a `WorkspaceUser` is blocked by a finalizer while workspaces or retained volumes exist;
  afterwards the operator deletes the namespace.

## Consequences

- The internet-facing component cannot weaken network isolation.
- Policy drift (e.g. a NetworkPolicy deleted by hand) is repaired by the operator.
- A new user's namespace appears asynchronously; the UI waits for `NamespaceReady` before offering
  to create a workspace.
