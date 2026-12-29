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
	"bytes"
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/gitcred"
)

// update rewrites the golden files: go test ./internal/builder -update
var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// golden compares obj, serialized as YAML, with testdata/<name>.golden.yaml (FP2-F-13).
func golden(t *testing.T, name string, obj any) {
	t.Helper()
	got, err := yaml.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", name+".golden.yaml")
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) //nolint:gosec // golden files of this package
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file (run with -update and review the diff):\n%s", path, got)
	}
}

func user() *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: "alice", UID: "11111111-1111-1111-1111-111111111111",
		Spec: idev1alpha1.WorkspaceUserSpec{
			Auth: idev1alpha1.UserAuth{
				Type: idev1alpha1.AuthOIDC,
				OIDC: &idev1alpha1.OIDCAuth{Issuer: "https://login.example.org", Subject: "alice"},
			},
		},
	}
}

func workspace() *idev1alpha1.Workspace {
	return &idev1alpha1.Workspace{
		Name: "backend", Namespace: "ws-alice", UID: "22222222-2222-2222-2222-222222222222",
		Spec: idev1alpha1.WorkspaceSpec{
			Owner:    "alice",
			Template: "python-dev",
			Image:    "ghcr.io/example/devbox-python:1.0.0",
			Running:  true,
			Resources: idev1alpha1.WorkspaceResources{
				CPU:    resource.MustParse("2"),
				Memory: resource.MustParse("4Gi"),
			},
			Storage: resource.MustParse("20Gi"),
		},
	}
}

func TestNamespace_FP2_F_01(t *testing.T) {
	golden(t, "namespace", Namespace(user(), false))
}

// TestNamespaceDocker_FP12_F_03 enforces the Pod Security level privileged while the user has a
// workspace with Docker; warn and audit stay restricted (ADR-0020).
func TestNamespaceDocker_FP12_F_03(t *testing.T) {
	golden(t, "namespace-docker", Namespace(user(), true))
}

func TestLimitRange_FP2_F_01(t *testing.T) {
	golden(t, "limitrange", LimitRange(user(), LimitRangeOptions{
		DefaultCPU:    resource.MustParse("500m"),
		DefaultMemory: resource.MustParse("512Mi"),
	}))
}

func TestHomePVC_FP2_F_04(t *testing.T) {
	golden(t, "pvc", HomePVC(workspace(), "fast", resource.MustParse("20Gi")))
	golden(t, "pvc-default-class", HomePVC(workspace(), "", resource.MustParse("30Gi")))
}

func TestService_FP2_F_04(t *testing.T) {
	golden(t, "service", Service(workspace()))
}

func TestDeployment_FP2_F_12(t *testing.T) {
	ws := workspace()
	ws.Spec.GitRepo = "https://github.com/example/backend.git"
	ws.Annotations = map[string]string{idev1alpha1.AnnotationRestartRequestedAt: "2026-12-04T10:00:00Z"}
	env := []corev1.EnvVar{
		{Name: "TZ", Value: "Europe/Berlin"},
		{Name: EnvWorkspace, Value: "stale"},   // from a running pod; replaced by the builder
		{Name: "GIT_CONFIG_COUNT", Value: "2"}, // from the template; replaced (FP13-F-06)
		{Name: "GIT_CONFIG_KEY_1", Value: "user.name"},
		{Name: "GIT_CONFIG_GLOBAL", Value: "/etc/gitconfig-team"}, // kept
	}
	golden(t, "deployment", Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: true, Env: env}))
}

func TestDeploymentStopped_FP2_F_08(t *testing.T) {
	ws := workspace()
	ws.Spec.Running = false
	golden(t, "deployment-stopped", Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: true}))
}

func TestReplicas_FP2_F_03(t *testing.T) {
	tests := []struct {
		running, ownerActive bool
		want                 int32
	}{
		{true, true, 1},
		{false, true, 0},
		{true, false, 0},
		{false, false, 0},
	}
	for _, tt := range tests {
		ws := workspace()
		ws.Spec.Running = tt.running
		if got := Replicas(ws, tt.ownerActive); got != tt.want {
			t.Errorf("Replicas(running=%v, ownerActive=%v) = %d, want %d", tt.running, tt.ownerActive, got, tt.want)
		}
		d := Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: tt.ownerActive})
		if *d.Spec.Replicas != tt.want {
			t.Errorf("Deployment replicas = %d, want %d", *d.Spec.Replicas, tt.want)
		}
	}
}

const baseDomain = "ide.example.org"

func gatewayOptions() GatewayOptions {
	return GatewayOptions{BaseDomain: baseDomain, Name: "ide-workspaces", Namespace: "ide-workspaces-system"}
}

func TestHTTPRoute_FP3_F_02(t *testing.T) {
	golden(t, "httproute", HTTPRoute(workspace(), gatewayOptions()))
}

func TestPortsHTTPRoute_FP10_F_02(t *testing.T) {
	golden(t, "httproute-ports", PortsHTTPRoute(workspace(), gatewayOptions()))
}

// TestViteAllowedHosts_FP10_F_03 checks that the template's own value wins, and that the
// environment of a running pod, used while the template is missing, gives the same environment
// again, so nothing restarts.
func TestViteAllowedHosts_FP10_F_03(t *testing.T) {
	envOf := func(env []corev1.EnvVar) []corev1.EnvVar {
		d := Deployment(workspace(), DeploymentInput{BaseDomain: baseDomain, OwnerActive: true, Env: env})
		out := make([]corev1.EnvVar, 0, len(d.Spec.Template.Spec.Containers[0].Env))
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			out = append(out, corev1.EnvVar{Name: *e.Name, Value: *e.Value})
		}
		return out
	}
	values := func(env []corev1.EnvVar) (out []string) {
		for _, e := range env {
			if e.Name == EnvViteAllowedHosts {
				out = append(out, e.Value)
			}
		}
		return out
	}

	running := envOf([]corev1.EnvVar{{Name: "TZ", Value: "Europe/Berlin"}})
	if got := values(running); !slices.Equal(got, []string{"." + baseDomain}) {
		t.Errorf("default = %q", got)
	}
	if again := envOf(running); !slices.Equal(again, running) {
		t.Errorf("environment of the running pod changes:\n%v\n%v", running, again)
	}
	if got := values(envOf([]corev1.EnvVar{{Name: EnvViteAllowedHosts, Value: "own.example"}})); !slices.Equal(got, []string{"own.example"}) {
		t.Errorf("with a value from the template = %q", got)
	}
}

func TestNetworkPolicy_FP3_F_06(t *testing.T) {
	in := NetworkPolicyInput{
		Gateway:        gatewayOptions(),
		ProxyNamespace: "envoy-gateway-system",
		Operator: PodSelection{Namespace: "ide-workspaces-system", // FP7-F-09
			Labels: map[string]string{"app.kubernetes.io/name": "ide-workspaces", "app.kubernetes.io/component": "operator"}},
		BlockedCIDRs: []netip.Prefix{
			netip.MustParsePrefix("10.0.0.0/8"),
			netip.MustParsePrefix("169.254.0.0/16"),
			netip.MustParsePrefix("fc00::/7"),
			netip.MustParsePrefix("10.0.0.0/8"), // duplicate, dropped
			netip.MustParsePrefix("0.0.0.0/0"),  // would block everything, dropped
		},
		APIServerAddrs: []netip.Addr{
			netip.MustParseAddr("203.0.113.20"),
			netip.MustParseAddr("10.1.2.3"), // inside a blocked range, dropped
			netip.MustParseAddr("2001:db8::1"),
			netip.MustParseAddr("203.0.113.10"),
			netip.MustParseAddr("203.0.113.10"), // duplicate, dropped
		},
	}
	golden(t, "networkpolicy", NetworkPolicy(user(), in))
}

func TestNetworkPolicyWithoutBlockedRanges_FP3_F_06(t *testing.T) {
	golden(t, "networkpolicy-open", NetworkPolicy(user(), NetworkPolicyInput{
		Gateway: gatewayOptions(), ProxyNamespace: "ide-workspaces-system",
	}))
}

// TestDeploymentPullSecret_FP11_F_07 references the copy of an image repository's pull Secret.
func TestDeploymentPullSecret_FP11_F_07(t *testing.T) {
	golden(t, "deployment-pullsecret", Deployment(workspace(), DeploymentInput{
		BaseDomain:  baseDomain,
		OwnerActive: true, PullSecrets: []string{"ws-pull-devboxes"},
	}))
}

// TestPullSecretCopy_FP11_F_07 copies only the registry credentials of the source Secret.
func TestPullSecretCopy_FP11_F_07(t *testing.T) {
	source := &corev1.Secret{
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{
			corev1.DockerConfigJsonKey: []byte(`{"auths":{"ghcr.io":{"auth":"ZXhhbXBsZTpleGFtcGxl"}}}`),
			"extra":                    []byte("not copied"),
		},
	}
	golden(t, "pullsecret", PullSecretCopy("alice", "devboxes", source))
}

// dockerImage and tunResource are the Docker sidecar image and the /dev/net/tun resource of the
// tests.
const (
	dockerImage = "ghcr.io/alirionx/ide-workspaces-dockerd:0.2.0"
	tunResource = corev1.ResourceName("devic.es/tun")
)

// TestDeploymentDotfiles_FP12_F_07 applies a dotfiles repository in an init container that runs
// through the image's entrypoint, after the clone of the Git repository.
func TestDeploymentDotfiles_FP12_F_07(t *testing.T) {
	ws := workspace()
	ws.Spec.GitRepo = "https://github.com/example/backend.git"
	ws.Spec.DotfilesRepo = "https://github.com/alice/dotfiles.git"
	golden(t, "deployment-dotfiles", Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: true, DockerImage: dockerImage, TunResource: tunResource}))
}

// TestDeploymentDocker_FP12_F_03 adds the rootless Docker sidecar, its own user namespace and the
// socket to a workspace with Docker; the sidecar requests /dev/net/tun from a device plugin, and
// the container ide keeps its security context (ADR-0020).
func TestDeploymentDocker_FP12_F_03(t *testing.T) {
	ws := workspace()
	ws.Spec.GitRepo = "https://github.com/example/backend.git"
	ws.Spec.DotfilesRepo = "https://github.com/alice/dotfiles.git"
	ws.Spec.Docker = &idev1alpha1.DockerSpec{CPU: resource.MustParse("2"), Memory: resource.MustParse("4Gi")}
	env := []corev1.EnvVar{
		{Name: "TZ", Value: "Europe/Berlin"},
		{Name: EnvDockerHost, Value: "tcp://elsewhere:2375"}, // from the template; replaced
	}
	golden(t, "deployment-docker", Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: true, Env: env, DockerImage: dockerImage, TunResource: tunResource}))
}

// TestDeploymentWithoutDockerUnchanged_FP12_F_03 keeps the pod of workspaces without Docker as it
// was: the Docker options alone change nothing.
func TestDeploymentWithoutDockerUnchanged_FP12_F_03(t *testing.T) {
	ws := workspace()
	ws.Spec.GitRepo = "https://github.com/example/backend.git"
	ws.Annotations = map[string]string{idev1alpha1.AnnotationRestartRequestedAt: "2026-12-04T10:00:00Z"}
	env := []corev1.EnvVar{
		{Name: "TZ", Value: "Europe/Berlin"},
		{Name: EnvWorkspace, Value: "stale"},
		{Name: "GIT_CONFIG_COUNT", Value: "2"},
		{Name: "GIT_CONFIG_KEY_1", Value: "user.name"},
		{Name: "GIT_CONFIG_GLOBAL", Value: "/etc/gitconfig-team"},
	}
	golden(t, "deployment", Deployment(ws, DeploymentInput{BaseDomain: baseDomain, OwnerActive: true, Env: env, DockerImage: dockerImage, TunResource: tunResource}))
}

// TestGitCredentialsCopy_FP13_F_05 renders a user's Git credentials in the format of Git's
// credential store; invalid entries are left out.
func TestGitCredentialsCopy_FP13_F_05(t *testing.T) {
	golden(t, "gitcredentials", GitCredentialsCopy("alice", []gitcred.Entry{
		{Host: "github.com", Username: "alice", Token: "github_pat_example"}, //nolint:gosec // G101: a test fixture
		{Host: "gitea.example.com:3000", Username: "alice smith", Token: "p@ss:word"},
		{Host: "https://broken", Username: "x", Token: "y"},
	}))
}
