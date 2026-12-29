# ADR-0025: Idle shutdown

- Status: accepted
- Date: 2026-12-29
- Pack: FP-7
- Refines: hard rule 2 (CLAUDE.md), ADR-0007, ADR-0009, ADR-0010, requirements section 4
  "Networking, DNS and TLS", section 5, NF-07

## Context

A workspace nobody uses keeps its CPU and memory reserved, as requests equal limits. FP-7 stops
such workspaces. The home volume stays, so a stop costs a restart, but it ends running processes.

The user decided on 2026-12-29: an open browser tab counts as use, also without input; work that
runs without a browser does not; the template sets a default and an upper bound, and users choose
within them; the address of a stopped workspace shows a page with a start button.

Checked on 2026-12-29 with code-server 4.149.0, in its source and on kind through the Gateway:

- `GET /healthz` returns `lastHeartbeat` in milliseconds, `0` before the first use. Every other
  request sets it, also one to a port host. It is then renewed every 60 seconds while code-server
  has at least one open connection. Requests to `/healthz` do not set it.
- An open tab without input kept it below 60 seconds of age. After the tab was closed it was not
  renewed again, although a process started in the workspace was still running.
- Any open connection counts, so a client that keeps its connection to `/healthz` alive would keep
  a workspace awake that is in use at that moment.
- A pod in the system namespace cannot reach a workspace pod today; an ingress rule for it in the
  user namespace is enough.
- A signed-in browser that opens a stopped workspace gets Envoy's `503` with the text "upstream
  connect error".

## Decision

- **The operator asks code-server.** Once a minute it reads `/healthz` of every running workspace
  that has an idle timeout, at the pod's address. The answer comes from a pod the user controls: no
  redirects, no proxy, a short timeout, a small size limit, and times in the future count as now.
  Every request uses a connection of its own, which it closes. As the heartbeat is renewed only
  every 60 seconds, the operator adds that minute to the timeout, so nothing stops too early.
- **One more ingress rule.** `workspace-isolation` admits the operator's pods to port 8080, next to
  the Envoy proxies. A NetworkPolicy cannot limit this to one path. The operator could enter
  code-server that way, but it already creates the pods in these namespaces.
- **The operator writes `spec.running: false`.** This is its only change to the spec of a
  `Workspace`. Start, backups and the UI then work as after a stop by hand. The write names the
  resource version it is based on, so it never overrides a start or a change made meanwhile.
- **In doubt it keeps running.** If a workspace does not answer, it is not stopped, and the status
  says that its use is unknown.
- **The upper bound of the template always applies**, also to existing workspaces and to those
  written with `kubectl`: the operator takes the smaller of the workspace's timeout and the bound.
  The default is copied at creation, as the other template values are.
- **`/authz` sends browsers to a start page.** For the navigation of a tab to a workspace that is
  not running, it redirects to a page of the app. The page starts the workspace only on a click,
  through the existing API with its CSRF token. `Sec-Fetch-Dest: document` tells navigations from
  other requests, so the `SecurityPolicy` passes this header to `/authz` as well.

## Alternatives

- **`--idle-timeout-seconds` of code-server:** it ends the process, Kubernetes starts the container
  again, and every change of the timeout restarts the workspace.
- **A sidecar that reports the activity:** needs a ServiceAccount token in the pod (against hard
  rule 7) or a way out to the cluster, and one more container per workspace.
- **Counting requests in `/authz`:** it sees a WebSocket only when it opens, not that it is still
  open.
- **`pods/proxy` or `pods/exec` through the API server:** far wider rights for the operator, and
  whether the API server reaches the pod depends on the network plugin.
- **CPU usage as a sign of use:** needs metrics-server and a threshold; a forgotten dev server would
  keep a workspace awake.
- **Only real input counts:** needs an extension of our own in every image, and stops people who
  read or watch a build.
- **Starting on opening the address:** a restored browser window would start workspaces nobody needs.

## Consequences

- Builds, trainings and containers without an open tab end with the workspace. Users raise the
  timeout for them, or switch it off where the template has no upper bound.
- A tab left open keeps its workspace running. A computer that goes to sleep may keep it awake for
  a while, until the broken connection is noticed.
- Users can keep a workspace awake on purpose, e.g. with a script. Idle shutdown saves resources;
  limits per user are FP-9.
- The operator has to run inside the cluster to read the activity; with `make run-operator` no
  workspace is stopped.
- `lastHeartbeat` is not a documented interface: it is tried again with every new version of
  code-server (note in `versions.yaml`).
