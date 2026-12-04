# ADR-0005: Retained home volumes, reused only on confirmation

- Status: accepted
- Date: 2026-12-04
- Pack: FP-2, FP-5
- Refines: concept draft, section "Operator" (PVC retention on deletion)

## Context

The concept keeps a workspace's PVC when the workspace is deleted without the `delete-data`
annotation, as a safety net. Left as is, these volumes become invisible to users and keep using
storage, and a new workspace with the same name would silently pick up the old data.

## Decision

- Without `ide.appscape.xyz/delete-data: "true"` the operator keeps the PVC, removes nothing from
  it and labels it as retained (with the deletion time).
- The UI lists a user's retained volumes with size and date, and lets the user delete them. This
  is the only case in which the backend deletes a Kubernetes resource other than its own custom
  resources; it checks the retained label and the user's namespace before deleting.
- A new workspace adopts a retained volume of the same name only with
  `ide.appscape.xyz/adopt-volume: "true"`, which the UI sets after the user confirmed reuse.
  Without it the workspace goes to phase `Failed` with condition `VolumeConflict`.

## Consequences

- No data is lost by accident, and no data reappears by surprise.
- Users see and control their storage use.
- The backend needs `delete` on PVCs; the label check in code is the safeguard, covered by tests.
