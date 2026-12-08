# ADR-0017: Administration of workspaces and templates

- Status: accepted
- Date: 2026-12-08
- Pack: FP-8
- Refines: FP5-F-01, hard rule 2 (CLAUDE.md), RBAC in section 4

## Context

Up to release 0.1.0 the workspace API derives the user and the namespace from the session only
(FP5-F-01, hard rule 5): an admin sees only their own workspaces and can enter, but not manage,
those of others. Templates come from the Helm values or `kubectl`; the web UI may only read them.
FP-8 asks for full management of any workspace, workspaces created for other users, and a
template administration in the UI (decisions of 2026-12-08).

## Decision

**Admin routes.** Admins address another user's workspaces under
`/api/admin/users/{owner}/workspaces/...` and `/api/admin/users/{owner}/volumes/...`. The routes
use the same handlers as `/api/workspaces`: the handlers ask for the owner instead of the session
user, and the owner comes from the path only on routes behind the admin check. All FP-5 rules
(template limits, naming, image rule, dry-run previews, data safety on delete) apply unchanged.
`/api/workspaces` keeps deriving the owner from the session; a `{owner}` never reaches it.
`/api/admin/workspaces` and `/api/admin/events` list and stream all workspaces; the stream shares
the Gateway route of `/api/events` without Envoy's request timeout (ADR-0009). A workspace for
another user is refused while the user is disabled or their namespace does not exist yet.

**Templates.** The web UI may create, update and delete `WorkspaceTemplate` resources (field
manager `ide-webui`). Hard rule 2 grows by this one resource. Templates installed by the chart
carry the label `app.kubernetes.io/managed-by: Helm`; the API refuses to change or delete them
(409) and the UI shows them read-only, so `helm upgrade` never overwrites changes made in the UI.

**Deprecation.** `WorkspaceTemplate` gets `spec.deprecated`. A deprecated template is not offered
for new workspaces or template switches and is refused there (422); existing workspaces keep it.
`GET /api/templates` still lists it, marked as deprecated: the dialogs of the workspaces using it
need its limits, and hiding it in the UI is cosmetic anyway.
A template is deleted only while no workspace refers to it; the check reads the informer cache.
A workspace created in the same moment can still refer to a deleted template. That is harmless:
a `Workspace` carries its image and resources itself (FP2-F-06), and its owner can switch to
another template.

**Audit.** Every admin change to another user's workspace and every template change is logged as
an audit event with the acting admin, the owner and the change (NF-21), like the user
administration.

## Consequences

- The web UI's RBAC grows by `create`, `update`, `patch` and `delete` on `workspacetemplates`.
- One set of handlers serves users and admins, so a fix to a check applies to both; tests cover
  both route families, including a user who tries to reach an admin route (403).
- Templates from the Helm values can only be changed through the values; teams that prefer the UI
  leave `workspaceTemplates` empty and create their templates there.
