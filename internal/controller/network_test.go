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

package controller

import (
	"context"
	"fmt"
	"slices"
	"testing"

	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// TestWorkspaceRoute_FP3_F_02 checks the HTTPRoute, status.host and status.url, and RouteReady as
// the Gateway accepts and rejects the route. envtest runs no Gateway, so the test writes the
// route status itself.
func TestWorkspaceRoute_FP3_F_02(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	createUser(t, "routeuser")
	ws := newWorkspace("routeuser", "web", "none")
	create(t, ws)

	route := &gatewayv1.HTTPRoute{}
	eventually(t, "route", func() error { return get(route, "ws-routeuser", "ws-web") })
	if got := route.Spec.Hostnames; !slices.Equal(got, []gatewayv1.Hostname{"routeuser-web.ide.example.org"}) {
		t.Errorf("hostnames = %v", got)
	}
	parent := route.Spec.ParentRefs[0]
	if parent.Name != "ide-workspaces" || *parent.Namespace != "ide-system" || *parent.SectionName != naming.WorkspacesListener {
		t.Errorf("parentRef = %+v", parent)
	}
	if !ownedBy(route, ws) {
		t.Errorf("route is not owned by the workspace: %+v", route.OwnerReferences)
	}

	waitRouteReady := func(status metav1.ConditionStatus, reason string) {
		t.Helper()
		eventually(t, "RouteReady "+reason, func() error {
			if err := get(ws, ws.Namespace, ws.Name); err != nil {
				return err
			}
			c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionRouteReady)
			if c == nil || c.Status != status || c.Reason != reason {
				return fmt.Errorf("condition is %+v", c)
			}
			return nil
		})
	}
	waitRouteReady(metav1.ConditionFalse, idev1alpha1.ReasonRoutePending)
	if ws.Status.Host != "routeuser-web.ide.example.org" || ws.Status.URL != "https://routeuser-web.ide.example.org" {
		t.Errorf("status host/url = %q, %q", ws.Status.Host, ws.Status.URL)
	}

	// The route of the port hosts (FP10-F-02) has to be accepted as well.
	ports := &gatewayv1.HTTPRoute{}
	eventually(t, "route of the port hosts", func() error { return get(ports, "ws-routeuser", "ports-web") })
	if got := ports.Spec.Hostnames; !slices.Equal(got, []gatewayv1.Hostname{"*.ide.example.org"}) {
		t.Errorf("hostnames of the port hosts = %v", got)
	}
	if match := ports.Spec.Rules[0].Matches[0].Headers[0]; match.Value != naming.PortHostPattern("routeuser", "web", "ide.example.org") {
		t.Errorf("match of the port hosts = %+v", match)
	}
	if !ownedBy(ports, ws) {
		t.Errorf("route of the port hosts is not owned by the workspace: %+v", ports.OwnerReferences)
	}
	setRouteStatus(t, ctx, ports, metav1.ConditionFalse, "NotAllowedByListeners")
	setRouteStatus(t, ctx, route, metav1.ConditionTrue, "Accepted")
	waitRouteReady(metav1.ConditionFalse, idev1alpha1.ReasonRouteNotAccepted)
	setRouteStatus(t, ctx, ports, metav1.ConditionTrue, "Accepted")
	waitRouteReady(metav1.ConditionTrue, idev1alpha1.ReasonRouteAccepted)

	setRouteStatus(t, ctx, route, metav1.ConditionFalse, "NotAllowedByListeners")
	waitRouteReady(metav1.ConditionFalse, idev1alpha1.ReasonRouteNotAccepted)
	c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionRouteReady)
	if c.Message == "" {
		t.Error("RouteReady=False has no message")
	}
}

// setRouteStatus writes the status a Gateway controller would write for the test Gateway.
func setRouteStatus(t *testing.T, ctx context.Context, route *gatewayv1.HTTPRoute, accepted metav1.ConditionStatus, reason string) {
	t.Helper()
	eventually(t, "writing route status", func() error {
		if err := get(route, route.Namespace, route.Name); err != nil {
			return err
		}
		now := metav1.Now()
		route.Status.Parents = []gatewayv1.RouteParentStatus{{
			ParentRef:      route.Spec.ParentRefs[0],
			ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
			Conditions: []metav1.Condition{
				{Type: string(gatewayv1.RouteConditionAccepted), Status: accepted, Reason: reason,
					Message: "test", ObservedGeneration: route.Generation, LastTransitionTime: now},
				{Type: string(gatewayv1.RouteConditionResolvedRefs), Status: metav1.ConditionTrue, Reason: "ResolvedRefs",
					ObservedGeneration: route.Generation, LastTransitionTime: now},
			},
		}}
		return k8s.Status().Update(ctx, route)
	})
}

// TestRouteReady_FP3_F_02 covers the evaluation of route status entries.
func TestRouteReady_FP3_F_02(t *testing.T) {
	ref := gatewayv1.ParentReference{
		Name: "ide-workspaces", Namespace: ptr.To(gatewayv1.Namespace("ide-system")),
		SectionName: ptr.To(gatewayv1.SectionName(naming.WorkspacesListener)),
	}
	otherRef := ref
	otherRef.Name = "other"
	cond := func(typ gatewayv1.RouteConditionType, status metav1.ConditionStatus, gen int64) metav1.Condition {
		return metav1.Condition{Type: string(typ), Status: status, Reason: "R", Message: "M", ObservedGeneration: gen}
	}
	tests := []struct {
		name       string
		parents    []gatewayv1.RouteParentStatus
		wantReady  bool
		wantReason string
	}{
		{name: "no status", wantReason: idev1alpha1.ReasonRoutePending},
		{name: "other gateway only", wantReason: idev1alpha1.ReasonRoutePending, parents: []gatewayv1.RouteParentStatus{
			{ParentRef: otherRef, Conditions: []metav1.Condition{cond(gatewayv1.RouteConditionAccepted, metav1.ConditionTrue, 2)}},
		}},
		{name: "stale generation", wantReason: idev1alpha1.ReasonRoutePending, parents: []gatewayv1.RouteParentStatus{
			{ParentRef: ref, Conditions: []metav1.Condition{cond(gatewayv1.RouteConditionAccepted, metav1.ConditionTrue, 1)}},
		}},
		{name: "accepted", wantReady: true, wantReason: idev1alpha1.ReasonRouteAccepted, parents: []gatewayv1.RouteParentStatus{
			{ParentRef: ref, Conditions: []metav1.Condition{
				cond(gatewayv1.RouteConditionAccepted, metav1.ConditionTrue, 2),
				cond(gatewayv1.RouteConditionResolvedRefs, metav1.ConditionTrue, 2),
			}},
		}},
		{name: "rejected", wantReason: idev1alpha1.ReasonRouteNotAccepted, parents: []gatewayv1.RouteParentStatus{
			{ParentRef: ref, Conditions: []metav1.Condition{cond(gatewayv1.RouteConditionAccepted, metav1.ConditionFalse, 2)}},
		}},
		{name: "backend unresolved", wantReason: idev1alpha1.ReasonRouteNotAccepted, parents: []gatewayv1.RouteParentStatus{
			{ParentRef: ref, Conditions: []metav1.Condition{
				cond(gatewayv1.RouteConditionAccepted, metav1.ConditionTrue, 2),
				cond(gatewayv1.RouteConditionResolvedRefs, metav1.ConditionFalse, 2),
			}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route := &gatewayv1.HTTPRoute{}
			route.Generation = 2
			route.Status.Parents = tt.parents
			ready, reason, _ := routeReady(route, testGateway)
			if ready != tt.wantReady || reason != tt.wantReason {
				t.Errorf("routeReady = %v, %q; want %v, %q", ready, reason, tt.wantReady, tt.wantReason)
			}
		})
	}
}

// TestUserNetworkPolicy_FP3_F_06 checks the NetworkPolicy of a user namespace, that a new API
// server address reaches it, and that a deleted policy is restored.
func TestUserNetworkPolicy_FP3_F_06(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	createUser(t, "netuser")

	policy := &networkingv1.NetworkPolicy{}
	eventually(t, "NetworkPolicy", func() error { return get(policy, "ws-netuser", naming.NetworkPolicyName) })
	if len(policy.Spec.PolicyTypes) != 2 {
		t.Errorf("policyTypes = %v, want Ingress and Egress", policy.Spec.PolicyTypes)
	}
	from := policy.Spec.Ingress[0].From[0]
	if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "envoy-gateway-system" ||
		from.PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"] != "ide-workspaces" {
		t.Errorf("ingress peer = %+v", from)
	}

	// An additional address of the API server, as on a cluster with a public endpoint.
	slice := &discoveryv1.EndpointSlice{
		Name: "kubernetes-test", Namespace: "default",
		Labels:      map[string]string{discoveryv1.LabelServiceName: "kubernetes"},
		AddressType: discoveryv1.AddressTypeIPv4,
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"203.0.113.7"}}},
	}
	create(t, slice)
	t.Cleanup(func() { _ = k8s.Delete(ctx, slice) })
	eventually(t, "API server address blocked", func() error {
		if err := get(policy, "ws-netuser", naming.NetworkPolicyName); err != nil {
			return err
		}
		if !slices.Contains(exceptions(policy), "203.0.113.7/32") {
			return fmt.Errorf("exceptions are %v", exceptions(policy))
		}
		return nil
	})
	if !slices.Contains(exceptions(policy), "10.0.0.0/8") || !slices.Contains(exceptions(policy), "fc00::/7") {
		t.Errorf("blocked ranges missing: %v", exceptions(policy))
	}

	if err := k8s.Delete(ctx, policy); err != nil {
		t.Fatal(err)
	}
	eventually(t, "NetworkPolicy restored", func() error {
		restored := &networkingv1.NetworkPolicy{}
		if err := get(restored, "ws-netuser", naming.NetworkPolicyName); err != nil {
			return err
		}
		if restored.UID == policy.UID {
			return fmt.Errorf("still the deleted policy")
		}
		return nil
	})
}

// exceptions returns all ipBlock exceptions of a policy's egress rules.
func exceptions(policy *networkingv1.NetworkPolicy) []string {
	var out []string
	for _, rule := range policy.Spec.Egress {
		for _, peer := range rule.To {
			if peer.IPBlock != nil {
				out = append(out, peer.IPBlock.Except...)
			}
		}
	}
	return out
}
