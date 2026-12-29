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

package v1alpha1_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

const (
	samplesDir = "../../config/samples"
	crdDir     = "../../config/crd/bases"
	expectTag  = "# expect:"
)

// k8s is the client of the envtest API server; nil when KUBEBUILDER_ASSETS is not set.
var k8s client.Client

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Println("KUBEBUILDER_ASSETS is not set: skipping envtest tests (run them with `make test`)")
		return m.Run()
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{crdDir}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "starting envtest:", err)
		return 1
	}
	defer func() { _ = env.Stop() }()

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		panic(err)
	}
	if err := idev1alpha1.AddToScheme(scheme); err != nil {
		panic(err)
	}
	k8s, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating client:", err)
		return 1
	}
	return m.Run()
}

func requireEnvtest(t *testing.T) {
	t.Helper()
	if k8s == nil {
		t.Skip("envtest is not available (KUBEBUILDER_ASSETS is not set)")
	}
}

// ensureNamespace creates a namespace once; envtest runs no namespace controller, so namespaces
// are never deleted between tests.
func ensureNamespace(t *testing.T, name string) {
	t.Helper()
	if name == "" {
		return
	}
	ns := &corev1.Namespace{Name: name}
	if err := k8s.Create(context.Background(), ns); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatalf("creating namespace %s: %v", name, err)
	}
}

type sample struct {
	file   string
	expect string
	obj    *unstructured.Unstructured
}

func readSamples(t *testing.T, dir string) []sample {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no samples in %s: %v", dir, err)
	}
	samples := make([]sample, 0, len(files))
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // sample files from a fixed directory of the repository
		if err != nil {
			t.Fatal(err)
		}
		s := sample{file: filepath.Base(f), obj: &unstructured.Unstructured{}}
		for line := range strings.Lines(string(data)) {
			if after, ok := strings.CutPrefix(line, expectTag); ok {
				s.expect = strings.TrimSpace(after)
			}
		}
		if err := yaml.Unmarshal(data, &s.obj.Object); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		samples = append(samples, s)
	}
	return samples
}

// TestSamples_FP1_F_05 creates every sample: valid ones must be accepted, invalid ones rejected with
// the message named in their "# expect:" line.
func TestSamples_FP1_F_05(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()

	for _, s := range readSamples(t, samplesDir) {
		t.Run("valid/"+s.file, func(t *testing.T) {
			ensureNamespace(t, s.obj.GetNamespace())
			if err := k8s.Create(ctx, s.obj); err != nil {
				t.Fatalf("valid sample rejected: %v", err)
			}
			t.Cleanup(func() { _ = k8s.Delete(ctx, s.obj) })
		})
	}

	for _, s := range readSamples(t, filepath.Join(samplesDir, "invalid")) {
		t.Run("invalid/"+s.file, func(t *testing.T) {
			if s.expect == "" {
				t.Fatalf("invalid sample has no %q line", expectTag)
			}
			ensureNamespace(t, s.obj.GetNamespace())
			err := k8s.Create(ctx, s.obj)
			if err == nil {
				_ = k8s.Delete(ctx, s.obj)
				t.Fatalf("invalid sample accepted, want %q", s.expect)
			}
			if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), s.expect) {
				t.Fatalf("got error %v, want an Invalid error containing %q", err, s.expect)
			}
		})
	}
}

func newWorkspace(name string) *idev1alpha1.Workspace {
	return &idev1alpha1.Workspace{
		Name: name, Namespace: "ws-alice",
		Spec: idev1alpha1.WorkspaceSpec{
			Owner:    "alice",
			Template: "base",
			Image:    "ghcr.io/alirionx/ide-workspaces-devbox-base:latest",
			Running:  true,
			Resources: idev1alpha1.WorkspaceResources{
				CPU:    resource.MustParse("1"),
				Memory: resource.MustParse("2Gi"),
			},
			Storage: resource.MustParse("20Gi"),
		},
	}
}

func createWorkspace(t *testing.T, name string) *idev1alpha1.Workspace {
	t.Helper()
	ctx := context.Background()
	ensureNamespace(t, "ws-alice")
	ws := newWorkspace(name)
	if err := k8s.Create(ctx, ws); err != nil {
		t.Fatalf("creating workspace: %v", err)
	}
	t.Cleanup(func() { _ = k8s.Delete(ctx, ws) })
	return ws
}

// TestWorkspaceUpdates_FP1_F_02 covers the transition rules of a Workspace.
func TestWorkspaceUpdates_FP1_F_02(t *testing.T) {
	requireEnvtest(t)

	tests := []struct {
		name   string
		mutate func(*idev1alpha1.Workspace)
		expect string // empty: the update must succeed
	}{
		{"owner change", func(ws *idev1alpha1.Workspace) { ws.Spec.Owner = "bob" }, "owner is immutable"},
		{"storage shrinks", func(ws *idev1alpha1.Workspace) { ws.Spec.Storage = resource.MustParse("10Gi") },
			"storage can only grow, never shrink"},
		{"storage shrinks by a byte", func(ws *idev1alpha1.Workspace) {
			ws.Spec.Storage = resource.MustParse("21474836479")
		}, "storage can only grow, never shrink"},
		{"storage grows", func(ws *idev1alpha1.Workspace) { ws.Spec.Storage = resource.MustParse("30Gi") }, ""},
		{"storage in other units", func(ws *idev1alpha1.Workspace) {
			ws.Spec.Storage = resource.MustParse("20480Mi")
		}, ""},
		{"stop", func(ws *idev1alpha1.Workspace) { ws.Spec.Running = false }, ""},
		{"restore an existing workspace", func(ws *idev1alpha1.Workspace) {
			ws.Spec.RestoreFrom = &idev1alpha1.RestoreSource{Backup: "web-261227030000"}
		}, "restoreFrom can only be set when the workspace is created"},
		{"backup schedule", func(ws *idev1alpha1.Workspace) {
			ws.Spec.BackupSchedule = &idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupDaily, Hour: 3}
		}, ""},
		{"backup at hour 24", func(ws *idev1alpha1.Workspace) {
			ws.Spec.BackupSchedule = &idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupDaily, Hour: 24}
		}, "should be less than or equal to 23"},
		{"resize", func(ws *idev1alpha1.Workspace) { ws.Spec.Resources.CPU = resource.MustParse("500m") }, ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := createWorkspace(t, fmt.Sprintf("update-%d", i))
			tt.mutate(ws)
			err := k8s.Update(context.Background(), ws)
			switch {
			case tt.expect == "" && err != nil:
				t.Fatalf("update rejected: %v", err)
			case tt.expect != "" && err == nil:
				t.Fatalf("update accepted, want %q", tt.expect)
			case tt.expect != "" && !strings.Contains(err.Error(), tt.expect):
				t.Fatalf("got error %v, want %q", err, tt.expect)
			}
		})
	}
}

// TestWorkspaceDefaults_FP1_F_01 checks that an omitted spec.running defaults to true.
func TestWorkspaceDefaults_FP1_F_01(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	ensureNamespace(t, "ws-alice")

	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": idev1alpha1.GroupVersion.String(),
		"kind":       "Workspace",
		"metadata":   map[string]any{"name": "defaults", "namespace": "ws-alice"},
		"spec": map[string]any{
			"owner": "alice", "template": "base", "image": "img",
			"resources": map[string]any{"cpu": 1, "memory": "1Gi"},
			"storage":   "1Gi",
		},
	}}
	if err := k8s.Create(ctx, obj); err != nil {
		t.Fatalf("creating workspace: %v", err)
	}
	t.Cleanup(func() { _ = k8s.Delete(ctx, obj) })

	ws := &idev1alpha1.Workspace{}
	if err := k8s.Get(ctx, client.ObjectKeyFromObject(obj), ws); err != nil {
		t.Fatal(err)
	}
	if !ws.Spec.Running {
		t.Fatal("spec.running did not default to true")
	}
}

func newLocalUser(name string) *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: name,
		Spec: idev1alpha1.WorkspaceUserSpec{
			Auth: idev1alpha1.UserAuth{
				Type: idev1alpha1.AuthLocal,
				Local: &idev1alpha1.LocalAuth{
					PasswordSecretRef: idev1alpha1.SecretReference{Name: "user-" + name + "-password"},
				},
			},
		},
	}
}

// TestWorkspaceUserUpdates_FP1_F_02 covers defaults and transition rules of a WorkspaceUser.
func TestWorkspaceUserUpdates_FP1_F_02(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()

	user := newLocalUser("frank")
	if err := k8s.Create(ctx, user); err != nil {
		t.Fatalf("creating user: %v", err)
	}
	t.Cleanup(func() { _ = k8s.Delete(ctx, user) })
	if user.Spec.Role != idev1alpha1.RoleUser {
		t.Fatalf("spec.role defaulted to %q, want user", user.Spec.Role)
	}

	changed := user.DeepCopy()
	changed.Spec.Auth = idev1alpha1.UserAuth{
		Type: idev1alpha1.AuthOIDC,
		OIDC: &idev1alpha1.OIDCAuth{Issuer: "https://login.example.org", Subject: "frank"},
	}
	err := k8s.Update(ctx, changed)
	if err == nil || !strings.Contains(err.Error(), "auth.type is immutable") {
		t.Fatalf("changing auth.type: got %v, want %q", err, "auth.type is immutable")
	}

	changed = user.DeepCopy()
	changed.Spec.Role = idev1alpha1.RoleAdmin
	changed.Spec.Disabled = true
	if err := k8s.Update(ctx, changed); err != nil {
		t.Fatalf("changing role and disabled: %v", err)
	}
}

// TestTemplateDeprecated_FP8_F_09 stores spec.deprecated, leaves it false when unset, and refuses
// anything but a boolean.
func TestTemplateDeprecated_FP8_F_09(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()

	template := func(name string, deprecated any) *unstructured.Unstructured {
		spec := map[string]any{
			"displayName": name, "image": "img",
			"defaults": map[string]any{"cpu": "1", "memory": "1Gi", "storage": "1Gi"},
			"limits":   map[string]any{"cpu": "2", "memory": "2Gi", "storage": "2Gi"},
		}
		if deprecated != nil {
			spec["deprecated"] = deprecated
		}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": idev1alpha1.GroupVersion.String(),
			"kind":       "WorkspaceTemplate",
			"metadata":   map[string]any{"name": name},
			"spec":       spec,
		}}
	}

	for _, tt := range []struct {
		name       string
		deprecated any
		want       bool
	}{
		{name: "deprecated-unset", deprecated: nil, want: false},
		{name: "deprecated-true", deprecated: true, want: true},
		{name: "deprecated-false", deprecated: false, want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obj := template(tt.name, tt.deprecated)
			if err := k8s.Create(ctx, obj); err != nil {
				t.Fatalf("creating template: %v", err)
			}
			t.Cleanup(func() { _ = k8s.Delete(ctx, obj) })
			got := &idev1alpha1.WorkspaceTemplate{}
			if err := k8s.Get(ctx, client.ObjectKeyFromObject(obj), got); err != nil {
				t.Fatal(err)
			}
			if got.Spec.Deprecated != tt.want {
				t.Fatalf("spec.deprecated = %v, want %v", got.Spec.Deprecated, tt.want)
			}
		})
	}

	t.Run("not-a-boolean", func(t *testing.T) {
		err := k8s.Create(ctx, template("deprecated-string", "yes"))
		if err == nil || !strings.Contains(err.Error(), "spec.deprecated") {
			t.Fatalf("expected a refusal of spec.deprecated, got %v", err)
		}
	})
}

// TestIdleTimeouts_FP7_F_01 checks the bounds of the timeouts in templates and workspaces.
func TestIdleTimeouts_FP7_F_01(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	ensureNamespace(t, "ws-idle")
	res := map[string]any{"cpu": "1", "memory": "1Gi", "storage": "1Gi"}
	template := func(name string, idle map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": idev1alpha1.GroupVersion.String(), "kind": "WorkspaceTemplate",
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"displayName": name, "image": "img", "defaults": res, "limits": res, "idleTimeout": idle},
		}}
	}
	workspace := func(name string, minutes int64) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": idev1alpha1.GroupVersion.String(), "kind": "Workspace",
			"metadata": map[string]any{"name": name, "namespace": "ws-idle"},
			"spec": map[string]any{"owner": "idle", "template": "t", "image": "img", "storage": "1Gi",
				"resources": map[string]any{"cpu": "1", "memory": "1Gi"}, "idleTimeoutMinutes": minutes},
		}}
	}
	for _, tt := range []struct {
		obj     *unstructured.Unstructured
		wantErr string
	}{
		{obj: template("idle-default", map[string]any{"defaultMinutes": int64(60)})},
		{obj: template("idle-max", map[string]any{"defaultMinutes": int64(60), "maxMinutes": int64(60)})},
		{obj: template("idle-above", map[string]any{"defaultMinutes": int64(61), "maxMinutes": int64(60)}), wantErr: "must not exceed"},
		{obj: template("idle-only-max", map[string]any{"maxMinutes": int64(60)}), wantErr: "defaultMinutes"},
		{obj: template("idle-short", map[string]any{"defaultMinutes": int64(4)}), wantErr: "defaultMinutes"},
		{obj: template("idle-long", map[string]any{"defaultMinutes": int64(60), "maxMinutes": int64(10081)}), wantErr: "maxMinutes"},
		{obj: workspace("shortest", 5)},
		{obj: workspace("longest", 10080)},
		{obj: workspace("zero", 0), wantErr: "idleTimeoutMinutes"},
		{obj: workspace("too-long", 10081), wantErr: "idleTimeoutMinutes"},
	} {
		t.Run(tt.obj.GetName(), func(t *testing.T) {
			err := k8s.Create(ctx, tt.obj)
			if err == nil {
				t.Cleanup(func() { _ = k8s.Delete(ctx, tt.obj) })
			}
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("create = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestImageRepositoryUpdates_FP11_F_01 defaults the branch, keeps provider and URL immutable, and
// lets the branch and the secret references change.
func TestImageRepositoryUpdates_FP11_F_01(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()

	repo := &idev1alpha1.ImageRepository{
		Name: "updates",
		Spec: idev1alpha1.ImageRepositorySpec{
			Provider:       idev1alpha1.ProviderGitHub,
			URL:            "https://github.com/acme/images",
			TokenSecretRef: idev1alpha1.SecretReference{Name: "imagerepo-updates-token"},
		},
	}
	if err := k8s.Create(ctx, repo); err != nil {
		t.Fatalf("creating image repository: %v", err)
	}
	t.Cleanup(func() { _ = k8s.Delete(ctx, repo) })
	if repo.Spec.Branch != "main" {
		t.Fatalf("spec.branch defaulted to %q, want main", repo.Spec.Branch)
	}

	for _, tt := range []struct {
		name   string
		mutate func(*idev1alpha1.ImageRepository)
		want   string // empty: accepted
	}{
		{"provider", func(r *idev1alpha1.ImageRepository) {
			r.Spec.Provider = idev1alpha1.ProviderGitea
			r.Spec.URL = "https://github.com/acme/images"
		}, "provider is immutable"},
		{"url", func(r *idev1alpha1.ImageRepository) { r.Spec.URL = "https://github.com/acme/other" }, "url is immutable"},
		{"branch and secrets", func(r *idev1alpha1.ImageRepository) {
			r.Spec.Branch = "release/1.x"
			r.Spec.TokenSecretRef.Name = "imagerepo-updates-token"
			r.Spec.PullSecretRef = &idev1alpha1.SecretReference{Name: "imagerepo-updates-pull"}
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changed := &idev1alpha1.ImageRepository{}
			if err := k8s.Get(ctx, client.ObjectKeyFromObject(repo), changed); err != nil {
				t.Fatal(err)
			}
			tt.mutate(changed)
			err := k8s.Update(ctx, changed)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("update refused: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestImageMaintainerRole_FP11_F_01 accepts the role image-maintainer.
func TestImageMaintainerRole_FP11_F_01(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	user := newLocalUser("ivy")
	user.Spec.Role = idev1alpha1.RoleImageMaintainer
	if err := k8s.Create(ctx, user); err != nil {
		t.Fatalf("creating an image maintainer: %v", err)
	}
	t.Cleanup(func() { _ = k8s.Delete(ctx, user) })
}

// TestLimitsAndSettings_FP9_F_01 checks the bounds of the limits and of the PlatformSettings.
func TestLimitsAndSettings_FP9_F_01(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	user := func(name string, limits map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": idev1alpha1.GroupVersion.String(), "kind": "WorkspaceUser",
			"metadata": map[string]any{"name": name},
			"spec": map[string]any{"limits": limits, "auth": map[string]any{"type": "local",
				"local": map[string]any{"passwordSecretRef": map[string]any{"name": "user-" + name + "-password"}}}},
		}}
	}
	settings := func(name string, spec map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": idev1alpha1.GroupVersion.String(), "kind": "PlatformSettings",
			"metadata": map[string]any{"name": name}, "spec": spec,
		}}
	}
	blocked := func(cidrs ...any) map[string]any {
		return map[string]any{"egress": map[string]any{"blockedCIDRs": cidrs}}
	}
	for _, tt := range []struct {
		name    string
		obj     *unstructured.Unstructured
		wantErr string
	}{
		{name: "all limits", obj: user("limall", map[string]any{"workspaces": int64(0), "cpu": "8", "memory": "16Gi", "storage": "100Gi"})},
		{name: "no limits", obj: user("limnone", map[string]any{})},
		{name: "negative count", obj: user("limneg", map[string]any{"workspaces": int64(-1)}), wantErr: "workspaces"},
		{name: "count too high", obj: user("limhigh", map[string]any{"workspaces": int64(1001)}), wantErr: "workspaces"},
		{name: "no CPU", obj: user("limcpu", map[string]any{"cpu": "0"}), wantErr: "cpu must be greater than 0"},
		{name: "no storage", obj: user("limstore", map[string]any{"storage": "0"}), wantErr: "storage must be greater than 0"},
		{name: "other name", obj: settings("other", map[string]any{}), wantErr: "named default"},
		{name: "empty settings", obj: settings("default", map[string]any{})},
		{name: "empty list", obj: settings("default", map[string]any{"egress": map[string]any{}})},
		{name: "networks", obj: settings("default", blocked("10.0.0.0/8", "fc00::/7", "192.0.2.1/32"))},
		{name: "duplicate", obj: settings("default", blocked("10.0.0.0/8", "10.0.0.0/8")), wantErr: "Duplicate"},
		{name: "host bits", obj: settings("default", blocked("10.0.0.1/8")), wantErr: "canonical form"},
		{name: "no range", obj: settings("default", blocked("10.0.0.1")), wantErr: "canonical form"},
		{name: "whole family", obj: settings("default", blocked("0.0.0.0/0")), wantErr: "whole address family"},
		{name: "container defaults", obj: settings("default", map[string]any{"containerDefaults": map[string]any{"cpu": "1", "memory": "1Gi"}})},
		{name: "half defaults", obj: settings("default", map[string]any{"containerDefaults": map[string]any{"cpu": "1"}}), wantErr: "memory"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := k8s.Create(ctx, tt.obj)
			if err == nil {
				if derr := k8s.Delete(ctx, tt.obj); derr != nil {
					t.Fatal(derr)
				}
			}
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("create = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
