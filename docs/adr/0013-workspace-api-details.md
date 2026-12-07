# ADR-0013: Workspace API: creating, previews, YAML view and the event stream

- Status: accepted
- Date: 2026-12-07
- Pack: FP-5
- Refines: FP5-F-03, FP5-F-10, FP5-F-11, FP5-F-12, requirements section 4 "RBAC"

## Context

FP-5 asks for server-side apply on every write, a live name check with a host preview, a YAML view
of a workspace "and its child resources", and live updates through server-sent events. Some of
these collide with other rules: section 4 gives the web UI no rights on Deployments, Services and
HTTPRoutes, hard rule 4 keeps every name in `internal/naming`, and Envoy's 15-second request
timeout on the `app` listener would cut an event stream.

## Decision

- **Creating uses create, changing uses apply.** A new workspace is written with a plain create
  (field manager `ide-webui`), which fails when the name is taken. Server-side apply would silently
  change an existing workspace of the same name, e.g. from a second browser tab. Every later write
  is a server-side apply of the whole spec and the annotations the web UI manages (`ide-webui`,
  forced).
- **The name check is a dry run.** The wizard sends `POST /api/workspaces?dryRun=true` as the user
  types. The answer carries the host (from `internal/naming`), the manifest as YAML, and a retained
  volume of the same name, if any; errors come back as for a real create. There is no separate
  check endpoint, and the SPA never builds a host itself.
- **Status codes.** Values the API refuses before writing (names, quantities, template limits, the
  image rule, Git URLs) get `422`; a taken name, a retained volume without reuse, a workspace being
  deleted or a restart of a stopped workspace get `409`; another user's workspace gets `404`.
- **Image rule.** A workspace may run the current image of its template or keep the image it has.
  Switching the template always switches to the new template's image.
- **YAML view without Deployment, Service and HTTPRoute.** The view shows the `Workspace`, its home
  volume and its pods. The web UI keeps no rights on Deployments, Services and HTTPRoutes (decision
  of 2026-12-07); `kubectl` shows them to cluster admins.
- **Event stream.** `GET /api/events` sends a `snapshot` on connect, then `upsert` and `delete` per
  workspace, read from the informer cache when the event is sent, so a late event never shows an
  old state; a stream that lags behind gets a new snapshot. A heartbeat every 25 seconds keeps the
  stream within Envoy's stream idle timeout and checks the session; after "sign out everywhere" or
  disabling the stream sends `signout` and closes. The path has an `HTTPRoute` of its own with a
  `BackendTrafficPolicy` without request timeout; the rest of the app keeps Envoy's defaults.
- **Diagnostics** read events and logs from the API server, never from a cache: the events of the
  workspace, its home volume, its Deployment and that Deployment's ReplicaSets and pods (matched
  by name and kind), and the last 100 lines of every container of the newest pod.

## Consequences

- Two writes of one workspace from different tabs: the later one wins, as the web UI forces its
  ownership.
- Changes made with `kubectl` to fields the web UI manages are taken over by the next change in the
  UI.
- Events of a ReplicaSet with a hash shorter than 5 characters are not shown; Kubernetes generates
  longer ones.
