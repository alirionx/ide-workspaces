# ADR-0010: The workspace callback runs through extAuth

- Status: accepted
- Date: 2026-12-05
- Pack: FP-4
- Refines: ADR-0002, FP4-F-10

## Context

ADR-0002 lets `/authz` answer the callback `/.ide-auth/callback` on a workspace host with a
redirect that sets the workspace cookie. That only works if Envoy Gateway passes status, `Location`
and `Set-Cookie` of a denied extAuth response to the client. FP4-F-10 asked to verify this early
and, if it does not work, to route `/.ide-auth/` of each workspace host to the backend instead.

A stub authorization service behind a `SecurityPolicy` on the `workspaces` listener, on kind with
Envoy Gateway v1.10.0 (2026-12-05), showed:

- A `302` answer reaches the client with its `Location`, two `Set-Cookie` headers and
  `Cache-Control`; a `403` reaches it with its body.
- A `200` answer lets the request through to code-server, including WebSocket upgrades (`101`).
- The check request goes to `<path>/<original path>?<original query>` (`path: /authz`) with the
  original `Host`. Only `Host`, method, path, `Content-Length` and `Authorization` are sent by
  default; `Cookie` reaches the service only when listed in `headersToExtAuth`. `Upgrade` is sent
  when listed. The request body is not sent.

## Decision

- The callback runs through extAuth as ADR-0002 describes; no route to the backend per workspace
  host.
- The `SecurityPolicy` sets `failOpen: false`, `headersToExtAuth: [cookie]` and
  `http.path: /authz`, and points to a Service port of the web UI that serves only `/authz`
  (port 8081); the app listener never routes to it, so browsers cannot call `/authz` with a host
  of their choice.
- `/authz` never reads a request body and answers every request on its own: `200` to allow, `302`
  to send the browser to the app or to finish the callback, `403` to deny.

## Consequences

- One Service port more on the web UI; no extra routes in user namespaces.
- The workspace cookie also reaches code-server, as every cookie of the host does; it is valid only
  for that host (ADR-0002).
