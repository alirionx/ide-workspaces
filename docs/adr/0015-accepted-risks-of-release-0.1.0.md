# ADR-0015: Accepted risks of release 0.1.0

- Status: accepted
- Date: 2026-12-08
- Pack: FP-6
- Refines: requirements section 4 "RBAC" and "Networking, DNS and TLS", NF-04, NF-07, FP6-F-05

## Context

The security review of release 0.1.0 (FP6-F-05) found weaknesses that need either Kubernetes
admission policies, more operator rights or checks against Envoy Gateway internals to close. None
of them can be exploited through the custom resources or the web UI's API: each needs a compromised
operator or web UI pod, rights to label namespaces, or a cluster whose nodes have public addresses.
The user decided on 2026-12-08 to record them for release 0.1.0 instead of closing them.

## Decision

The following risks are accepted for release 0.1.0 and documented in the install guide:

1. **Cluster-wide grants.** The operator may manage PVCs, Deployments, Services and HTTPRoutes in
   every namespace, not only in user namespaces; the web UI may list and delete PVCs and read pods,
   events and logs in every namespace. The code restricts both to `ws-*` namespaces (the operator
   refuses workspaces whose namespace does not match the owner or is not managed by it; the web UI
   deletes only retained volumes of the session's namespace, ADR-0005). A compromised operator pod
   could still create workloads in other namespaces, e.g. `kube-system`. Closing this needs a
   `ValidatingAdmissionPolicy` per service account.
2. **Route attachment by namespace labels.** The `workspaces` listener accepts HTTPRoutes from
   namespaces labelled `app.kubernetes.io/managed-by: ide-operator` with an `ide.appscape.xyz/user`
   label. Whoever may label namespaces can attach routes to `*.<base domain>` and could claim a
   future workspace host. Envoy Gateway's extAuth on the listener still applies to such routes.
3. **Public node addresses.** The NetworkPolicy blocks private, CGNAT, loopback and link-local
   ranges and the API server's addresses, but not node addresses outside these ranges. On clusters
   whose nodes have public addresses, workspaces can reach the kubelet, NodePorts and host-network
   services there. Such clusters add the node addresses to `operator.egressBlockedCIDRs`.
4. **One SecurityPolicy guards all workspaces.** code-server runs with `--auth none`; the only
   access check is the Envoy Gateway `SecurityPolicy` with extAuth on the `workspaces` listener
   (`failOpen: false`). The operator does not check that this policy exists and is accepted. The
   install guide's final check covers it, and so does the end-to-end test.

## Consequences

- Install guide: the check step and the troubleshooting section name the risks and the mitigations
  (`egressBlockedCIDRs`, checking the SecurityPolicy, restricting who may label namespaces).
- Candidates for a later pack: admission policies for both service accounts and for the user
  namespace labels, node addresses in the egress block list (needs read access to nodes), and an
  operator check of the SecurityPolicy before routes are published.
