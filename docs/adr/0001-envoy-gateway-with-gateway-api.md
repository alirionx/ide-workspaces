# ADR-0001: Envoy Gateway with the Gateway API instead of ingress-nginx

- Status: accepted
- Date: 2026-12-04
- Pack: FP-3, FP-4
- Refines: concept draft, sections "Networking, DNS and TLS" and "Authentication and authorization"

## Context

The concept draft builds on ingress-nginx: one Ingress per workspace, forward auth through the
`auth-url` and `auth-signin` annotations, and timeouts through annotations. The Kubernetes
ingress-nginx project was retired; its best-effort maintenance ended in March 2026, so it receives
no releases or security fixes any more. A new platform should not start on it.

The concept also needs the wildcard certificate in every user namespace, because an Ingress can
only reference a TLS Secret in its own namespace. That means copying a Secret into every user
namespace (operator with cluster-wide Secret write access) or running a reflector.

## Decision

- **Envoy Gateway** as the Gateway API implementation; the GatewayClass name is configurable.
- **One Gateway** in the system namespace with two HTTPS listeners: `app` for `app.<base domain>`
  and `workspaces` for `*.<base domain>`. Both use the wildcard certificate, which stays in the
  system namespace. HTTP redirects to HTTPS.
- **One HTTPRoute per workspace** in the user namespace, attached to the `workspaces` listener.
  The listener accepts routes only from namespaces carrying the user-namespace label.
- **extAuth on the listener, not per route:** one `SecurityPolicy` targets the `workspaces`
  listener and sends every request to the web UI's `/authz`. A workspace route is never reachable
  without the check, even if a route is created by mistake (fail closed). No per-workspace
  policies and no cross-namespace references from user namespaces are needed.
- **Timeouts** for WebSockets (no request timeout on upgraded connections, idle timeout of at
  least one hour) through Envoy Gateway traffic policies on the Gateway.
- Exact resource kinds and fields are verified against the pinned Envoy Gateway version and
  recorded in `versions.yaml`; how a denied extAuth response passes `302` and `Set-Cookie` to the
  client is verified early in FP-4 (FP4-F-10).

## Consequences

- No Secret copies into user namespaces; the operator needs no Secret rights there.
- Envoy Gateway and the Gateway API CRDs are prerequisites of the platform, installed by
  `hack/kind/` locally and documented in `docs/install.md`.
- `/authz` must answer browser redirects itself (`302`), instead of relying on ingress-nginx's
  `auth-signin`.
- Traefik or another Gateway API implementation could be supported later, but the extAuth and
  timeout policies are implementation-specific; only Envoy Gateway is tested.
