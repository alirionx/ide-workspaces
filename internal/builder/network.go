/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package builder

import (
	"net/netip"
	"slices"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayv1ac "sigs.k8s.io/gateway-api/applyconfiguration/apis/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// Labels Envoy Gateway puts on the proxy pods of a Gateway (verified against Envoy Gateway
// v1.10.0, versions.yaml).
const (
	envoyOwningGatewayName      = "gateway.envoyproxy.io/owning-gateway-name"
	envoyOwningGatewayNamespace = "gateway.envoyproxy.io/owning-gateway-namespace"
)

// Cluster DNS: CoreDNS runs in kube-system with the conventional label k8s-app=kube-dns.
const (
	dnsNamespace = "kube-system"
	dnsLabel     = "k8s-app"
	dnsLabelVal  = "kube-dns"
	dnsPort      = 53
)

// namespaceNameLabel is set by Kubernetes on every namespace.
const namespaceNameLabel = "kubernetes.io/metadata.name"

// GatewayOptions identify the Gateway that serves the workspaces and the base domain of their
// hosts (FP-3).
type GatewayOptions struct {
	// BaseDomain of all hosts, e.g. ide-workspace.appscape.xyz.
	BaseDomain string
	// Name and Namespace of the Gateway (the chart's Gateway in the system namespace).
	Name      string
	Namespace string
}

// HTTPRoute builds the route of a workspace (FP3-F-02): its host on the workspaces listener of the
// Gateway, forwarding to the workspace's Service. The listener's extAuth policy (FP-4) covers it;
// the route carries no security settings of its own (ADR-0001).
func HTTPRoute(ws *idev1alpha1.Workspace, gw GatewayOptions) *gatewayv1ac.HTTPRouteApplyConfiguration {
	return route(ws, gw, naming.HTTPRouteName(ws.Name), naming.WorkspaceHost(ws.Spec.Owner, ws.Name, gw.BaseDomain),
		gatewayv1ac.HTTPRouteRule())
}

// PortsHTTPRoute builds the route of a workspace's port hosts (FP10-F-02, ADR-0024): host names in
// the Gateway API know a wildcard only as a whole label, so the route takes every host below the
// base domain and matches the Host header against the port hosts of exactly this workspace.
// code-server forwards the requests to the port inside the pod.
func PortsHTTPRoute(ws *idev1alpha1.Workspace, gw GatewayOptions) *gatewayv1ac.HTTPRouteApplyConfiguration {
	return route(ws, gw, naming.PortsRouteName(ws.Name), naming.WildcardHost(gw.BaseDomain),
		gatewayv1ac.HTTPRouteRule().
			WithMatches(gatewayv1ac.HTTPRouteMatch().
				WithHeaders(gatewayv1ac.HTTPHeaderMatch().
					WithType(gatewayv1.HeaderMatchRegularExpression).
					WithName("Host").
					WithValue(naming.PortHostPattern(ws.Spec.Owner, ws.Name, gw.BaseDomain)))))
}

// route builds an HTTPRoute of a workspace on the workspaces listener whose rule forwards to the
// workspace's Service.
func route(ws *idev1alpha1.Workspace, gw GatewayOptions, name, host string, rule *gatewayv1ac.HTTPRouteRuleApplyConfiguration) *gatewayv1ac.HTTPRouteApplyConfiguration {
	return gatewayv1ac.HTTPRoute(name, ws.Namespace).
		WithLabels(naming.WorkspaceLabels(ws.Spec.Owner, ws.Name)).
		WithOwnerReferences(ownerReference(ws)).
		WithSpec(gatewayv1ac.HTTPRouteSpec().
			WithParentRefs(ParentRef(gw)).
			WithHostnames(gatewayv1.Hostname(host)).
			WithRules(rule.
				WithBackendRefs(gatewayv1ac.HTTPBackendRef().
					WithName(gatewayv1.ObjectName(naming.ServiceName(ws.Name))).
					WithPort(port))))
}

// ParentRef is the reference of a workspace route to the workspaces listener of the Gateway.
func ParentRef(gw GatewayOptions) *gatewayv1ac.ParentReferenceApplyConfiguration {
	return gatewayv1ac.ParentReference().
		WithGroup(gatewayv1.GroupName).
		WithKind("Gateway").
		WithNamespace(gatewayv1.Namespace(gw.Namespace)).
		WithName(gatewayv1.ObjectName(gw.Name)).
		WithSectionName(naming.WorkspacesListener)
}

// NetworkPolicyInput is everything the NetworkPolicy of a user namespace depends on.
type NetworkPolicyInput struct {
	// Gateway whose Envoy proxies may reach the workspaces.
	Gateway GatewayOptions
	// ProxyNamespace is the namespace the Envoy proxies run in: Envoy Gateway's own namespace by
	// default, the Gateway's namespace in Envoy Gateway's "GatewayNamespace" deployment mode.
	ProxyNamespace string
	// Operator selects the operator's pods, which read when a workspace was last used
	// (FP7-F-09, ADR-0025); without labels they are not admitted.
	Operator PodSelection
	// BlockedCIDRs are the IPv4 and IPv6 ranges workspaces must not reach, such as private
	// ranges, pod and service networks and link-local metadata addresses.
	BlockedCIDRs []netip.Prefix
	// APIServerAddrs are the addresses of the Kubernetes API server (endpoints of
	// default/kubernetes); they are blocked even if they are public.
	APIServerAddrs []netip.Addr
}

// PodSelection selects pods by their labels in one namespace.
type PodSelection struct {
	Namespace string
	Labels    map[string]string
}

// NetworkPolicy builds the policy that isolates a user namespace (FP3-F-06, NF-07): ingress only
// from the Envoy proxies of the Gateway and from the operator to code-server's port; egress only to
// the cluster DNS and to addresses outside the blocked ranges and the API server.
func NetworkPolicy(user *idev1alpha1.WorkspaceUser, in NetworkPolicyInput) *networkingv1ac.NetworkPolicyApplyConfiguration {
	v4, v6 := blockedRanges(in.BlockedCIDRs, in.APIServerAddrs)

	proxies := networkingv1ac.NetworkPolicyPeer().
		WithNamespaceSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{
			namespaceNameLabel: in.ProxyNamespace,
		})).
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{
			envoyOwningGatewayName:      in.Gateway.Name,
			envoyOwningGatewayNamespace: in.Gateway.Namespace,
		}))
	dns := networkingv1ac.NetworkPolicyPeer().
		WithNamespaceSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{namespaceNameLabel: dnsNamespace})).
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{dnsLabel: dnsLabelVal}))

	from := []*networkingv1ac.NetworkPolicyPeerApplyConfiguration{proxies}
	if in.Operator.Namespace != "" && len(in.Operator.Labels) > 0 {
		from = append(from, networkingv1ac.NetworkPolicyPeer().
			WithNamespaceSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{
				namespaceNameLabel: in.Operator.Namespace,
			})).
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(in.Operator.Labels)))
	}

	return networkingv1ac.NetworkPolicy(naming.NetworkPolicyName, naming.Namespace(user.Name)).
		WithLabels(naming.UserLabels(user.Name)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector()).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress).
			WithIngress(networkingv1ac.NetworkPolicyIngressRule().
				WithFrom(from...).
				WithPorts(policyPort(corev1.ProtocolTCP, port))).
			WithEgress(
				networkingv1ac.NetworkPolicyEgressRule().
					WithTo(dns).
					WithPorts(policyPort(corev1.ProtocolUDP, dnsPort), policyPort(corev1.ProtocolTCP, dnsPort)),
				networkingv1ac.NetworkPolicyEgressRule().
					WithTo(
						networkingv1ac.NetworkPolicyPeer().WithIPBlock(ipBlock("0.0.0.0/0", v4)),
						networkingv1ac.NetworkPolicyPeer().WithIPBlock(ipBlock("::/0", v6)),
					),
			))
}

func policyPort(protocol corev1.Protocol, p int) *networkingv1ac.NetworkPolicyPortApplyConfiguration {
	return networkingv1ac.NetworkPolicyPort().WithProtocol(protocol).WithPort(intstr.FromInt(p))
}

func ipBlock(cidr string, except []string) *networkingv1ac.IPBlockApplyConfiguration {
	block := networkingv1ac.IPBlock().WithCIDR(cidr)
	if len(except) > 0 {
		block.WithExcept(except...)
	}
	return block
}

// blockedRanges splits the blocked ranges and API server addresses into IPv4 and IPv6 exceptions:
// the configured ranges in their order, then API server addresses not inside one of them, sorted.
// Duplicates and whole address families (0.0.0.0/0, ::/0, which an exception cannot hold) are
// dropped.
func blockedRanges(cidrs []netip.Prefix, apiServer []netip.Addr) (v4, v6 []string) {
	var prefixes []netip.Prefix
	add := func(p netip.Prefix) {
		p = p.Masked()
		if p.Bits() == 0 || slices.Contains(prefixes, p) {
			return
		}
		prefixes = append(prefixes, p)
	}
	for _, p := range cidrs {
		add(p)
	}
	addrs := slices.Clone(apiServer)
	slices.SortFunc(addrs, func(a, b netip.Addr) int { return a.Compare(b) })
	for _, a := range addrs {
		a = a.Unmap()
		if !slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(a) }) {
			add(netip.PrefixFrom(a, a.BitLen()))
		}
	}
	for _, p := range prefixes {
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	return v4, v6
}
