# ADR-0024: Port forwarding by host

- Status: accepted
- Date: 2026-12-29
- Pack: FP-10
- Refines: ADR-0002 (closes its option of a separate domain), ADR-0009, requirements section 4
  "Networking, DNS and TLS" and section 5 "Child resources of a workspace"

## Context

code-server offers dev servers at `/proxy/<port>/` and strips that prefix. Apps that build absolute
URLs break there, e.g. FastAPI's `/docs`, which loads `/openapi.json` from the root. A host per port
serves the app at `/`. The host ID has kept room for a port prefix since FP-1.

The user decided on 2026-12-29: only the owner and admins may open a port; the hosts stay under the
base domain; the addresses appear in VS Code and in the web UI.

Tried on 2026-12-29 with code-server 4.149.0 in the base image, Envoy Gateway v1.10.0 on kind and
Vite 8.4.6:

- `--proxy-domain '{{port}}-alice-backend.<base domain>'` makes code-server forward requests for
  such a host to the port, over HTTP and WebSocket. The host is matched as a whole, so other
  workspaces' hosts do not match. The WebSocket of another origin gets `403`. The option also sets
  the address template of the PORTS view, unless `VSCODE_PROXY_URI` is set.
- code-server connects over IPv4 only (`0.0.0.0:<port>`). Servers that listen on `127.0.0.1` are
  reached. Vite listens on `localhost`, which resolved to `::1` only, and was not reached. With
  `precedence ::ffff:0:0/96 100` in `/etc/gai.conf`, `localhost` prefers IPv4 and it works.
- Vite refuses unknown hosts with `403`. With the environment variable
  `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS=.<base domain>` it accepts them; the page and the
  WebSocket of hot reload work without a change to the project.
- Gateway API host names allow a wildcard only as a whole first label. An HTTPRoute for
  `*.<base domain>` with a regular expression on the header `Host` is accepted by Envoy Gateway and
  matches only the hosts of its workspace; the access check still runs before forwarding. Hosts that match no
  route get `404`; routes with an exact host still win.

From code-server's source: port 8080 at such a host would forward to code-server itself, which would
match the same host again, without end.

## Decision

- **Through code-server.** Requests for a port host go to the workspace's Service on port 8080, and
  code-server forwards them inside the pod. NetworkPolicy and Service do not change, and dev servers
  may keep listening on `localhost`.
- **Any port, nothing to declare.** One further HTTPRoute per workspace, `ports-<name>`, matches
  `<port>-<host ID>.<base domain>` for every port. Its prefix differs from `ws-`, because
  `ws-<name>-ports` could be the route of another workspace.
- **Same access check.** `/authz` accepts port hosts and applies the rule of the workspace: owner or
  admin, enabled, valid session. Every port host gets a host-only cookie of its own through the same
  redirect (ADR-0002). Ports outside 1 to 65535 and port 8080 are refused.
- **Same domain.** No separate registrable domain: our session cookies carry the `__Host-` prefix, so
  a dev server can neither read nor overwrite them, and API writes need a CSRF token. Workspaces can
  already serve any page under this domain today.
- **Base image and environment.** The base image prefers IPv4 for `localhost`; the operator sets the
  variable for Vite. A template's own value wins.

## Alternatives

- **A route and a Service port per declared port:** reaches only servers that listen on all
  addresses, needs the ports in the custom resource and a wider NetworkPolicy.
- **`NODE_OPTIONS=--dns-result-order=ipv4first`:** works as well, but only for Node.js, and it is
  lost when a project sets the variable itself.
- **A separate domain:** stronger separation in the browser, but a second wildcard DNS record and
  certificate for every installation. Worth another look before ports can be shared or public.
- **Sharing ports with other users or publicly:** not in this pack.

## Consequences

- Running workspaces restart once at the upgrade to FP-10, because the arguments of code-server
  change.
- The IPv4 preference reaches images built on the new base image only; in older ones, Vite needs
  `--host 127.0.0.1`.
- The first request to a port host has to be a page opened in the browser. A page on one port that
  calls an API on another port needs the dev server's own proxy, as cross-origin requests without a
  cookie are refused, preflight requests included.
- All hosts share one registrable domain, so `SameSite` cookies do not separate them: once a user
  has opened a port host, pages of other workspaces and ports can send requests to it with the
  user's cookie, though not read the answers. A dev server that changes data on a plain request needs
  its own protection against that, as it would on `localhost`.
- Other frameworks with a host check may need the host in their own settings.
- `/proxy/<port>/` keeps working.
- The variable for Vite is not a documented interface, and the forwarding is code-server's; both are
  tried again with new versions (note in `versions.yaml`).
