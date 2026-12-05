# ADR-0009: Gateway timeouts, access log and network isolation

- Status: accepted
- Date: 2026-12-05
- Pack: FP-3
- Refines: ADR-0001, ADR-0007, requirements section 4 "Networking, DNS and TLS"

## Context

FP-3 turns the Gateway design of ADR-0001 and the hardening of ADR-0007 into Envoy Gateway
resources. Testing them on kind against Envoy Gateway v1.10.0 (Envoy v1.40) showed that several
details differ from what the requirements assumed:

1. **The maximum connection duration does not end WebSockets.** With
   `ClientTrafficPolicy.connection.connectionLimit.maxConnectionDuration: 60s`, an active WebSocket
   stayed open for more than 150 seconds: over HTTP/1.1, Envoy only drains a connection once its
   stream has ended, and an upgraded WebSocket is a single stream that never ends.
   `maxStreamDuration: 60s` closed the same WebSocket after 61 seconds.
2. **Envoy's route timeout cuts long responses.** Without a request timeout, Envoy uses its default
   of 15 seconds for a complete response: a response streamed over 25 seconds was cut after 15.
   Upgraded WebSockets are not affected, but code-server downloads and uploads are.
3. **Envoy closes quiet streams after 5 minutes** (default stream idle timeout), which would drop
   an idle terminal.
4. **Overlapping certificates.** The `app` and `workspaces` listeners share the wildcard
   certificate. Envoy Gateway reports `OverlappingTLSConfig` and restricts ALPN to HTTP/1.1, so a
   browser cannot coalesce an HTTP/2 connection of a workspace host with the app host or another
   workspace host.
5. **The API server can have a public address.** Blocking private ranges does not block a managed
   cluster's API endpoint on a public IP.
6. **Envoy proxy settings live in the GatewayClass.** On kind, the GatewayClass's `EnvoyProxy`
   sets the proxy Service (NodePort, fixed name); production installations may configure their
   own.

## Decision

- **Timeouts of the `workspaces` listener**, all Helm values:
  - `ClientTrafficPolicy` on the listener: `timeout.http.streamIdleTimeout` and
    `timeout.http.idleTimeout` of 1 hour, and `connection.connectionLimit.maxStreamDuration` of
    12 hours. The ADR-0007 "maximum connection duration" is implemented as this maximum stream
    duration: every request and WebSocket ends after 12 hours at the latest and reconnects
    through `/authz`.
  - `BackendTrafficPolicy` on the listener: `timeout.http.requestTimeout: 0s` (no limit for a
    complete response); stalled requests end through the stream idle timeout.
- **HTTP/1.1 only on the shared certificate.** No `ClientTrafficPolicy` enables HTTP/2 on the
  `app` or `workspaces` listener while both use the wildcard certificate; connection coalescing
  would send requests for one host over a connection authorized for another.
- **Access log.** A Gateway-level `EnvoyProxy` (`infrastructure.parametersRef`, `mergeType:
  StrategicMerge`, so the GatewayClass settings stay) writes a JSON access log with
  `%PATH(NQ)%`, the path without the query string, for both listeners. Callback tokens and OIDC
  codes never reach a log; no `Referer` or cookie header is logged.
- **NetworkPolicy `workspace-isolation`** in every user namespace, applied by the operator:
  - ingress only from the Envoy proxy pods of the Gateway (labels
    `gateway.envoyproxy.io/owning-gateway-name` and `-namespace`, in the configurable Envoy
    namespace) to port 8080;
  - egress to CoreDNS (`kube-system`, `k8s-app: kube-dns`) on port 53, and to `0.0.0.0/0` and
    `::/0` except the blocked ranges (default: RFC 1918, CGNAT, loopback, link-local, IPv6 ULA
    and link-local; configurable) and the API server's addresses.
  - The operator reads the API server's addresses from the EndpointSlices of
    `default/kubernetes` and watches them, so a changed endpoint updates every policy (decision of
    2026-12-05). The chart grants read access to EndpointSlices in the namespace `default` only.
- **Certificate and issuer.** The chart requests one certificate for `*.<base domain>` in the
  release namespace from a configurable issuer; with `tls.letsEncrypt.enabled` it creates a
  namespaced ACME `Issuer` with the Cloudflare DNS-01 solver, whose API token Secret lives in the
  release namespace.

## Consequences

- An open terminal reconnects every 12 hours, not only on a connection limit.
- A request without any traffic for an hour ends; a slow but active download does not.
- Browsers open up to six HTTP/1.1 connections per workspace host, which code-server handles.
- The SPA's server-sent events (FP-5) go through the `app` listener, which keeps Envoy's defaults:
  FP-5 needs a policy without request timeout there, and heartbeats within the stream idle
  timeout.
- Workspaces cannot reach other workspaces, cluster services or the Gateway from inside the
  cluster; port forwarding (FP-10) goes through the Gateway from the browser only.
- Clusters whose pod or service networks lie outside the private ranges, or that run NodeLocal
  DNSCache on a link-local address, must adjust the blocked ranges.
