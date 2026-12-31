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
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

// testStorageClass is the StorageClass the test operator puts on new home volumes.
const testStorageClass = "test-expandable"

// testGateway is the Gateway of the test operator.
// testPullNamespace holds the pull Secrets of image repositories (FP11-F-07).
const testPullNamespace = "ide-pull-secrets"

// testGitNamespace holds the users' Git credential Secrets (FP13-F-05).
const testGitNamespace = "ide-git-credentials"

// testBackupNamespace holds the users' backup target Secrets (FP14-F-01).
const testBackupNamespace = "ide-backup-credentials"

// testDockerImage is the operator's Docker sidecar image (FP12-F-04).
const testDockerImage = "dockerd:test"

// testTunResource is the operator's device resource for /dev/net/tun (FP12-F-03).
const testTunResource = corev1.ResourceName("devic.es/tun")

var testGateway = builder.GatewayOptions{BaseDomain: "ide.example.org", Name: "ide-workspaces", Namespace: "ide-system"}

// testDefaults are the Helm values of the test operator that PlatformSettings can override.
var testDefaults = platform.Values{
	BlockedCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fc00::/7")},
	ContainerDefaults: idev1alpha1.ContainerDefaults{
		CPU: resource.MustParse("500m"), Memory: resource.MustParse("512Mi"),
	},
}

// testNetwork are the NetworkPolicy settings of the test operator.
var testNetwork = builder.NetworkPolicyInput{
	Gateway:        testGateway,
	ProxyNamespace: "envoy-gateway-system",
}

var (
	// k8s talks to the envtest API server directly, without the manager's cache.
	k8s client.Client
	// fixedNow is the time the test operator uses for retained-at annotations.
	fixedNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Println("KUBEBUILDER_ASSETS is not set: skipping envtest tests (run them with `make test`)")
		return m.Run()
	}
	// Operator logs only with TEST_LOG=1, to keep test output readable.
	logOut := io.Discard
	if os.Getenv("TEST_LOG") != "" {
		logOut = os.Stderr
	}
	ctrl.SetLogger(zap.New(zap.UseDevMode(true), zap.WriteTo(logOut)))

	gatewayCRD, err := gatewayAPICRD("httproutes")
	if err != nil {
		fmt.Fprintln(os.Stderr, "locating the Gateway API CRDs:", err)
		return 1
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases"), gatewayCRD},
		ErrorIfCRDPathMissing: true,
	}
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
	if err := gatewayv1.Install(scheme); err != nil {
		panic(err)
	}
	if k8s, err = client.New(cfg, client.Options{Scheme: scheme}); err != nil {
		fmt.Fprintln(os.Stderr, "creating client:", err)
		return 1
	}

	for _, ns := range []string{testPullNamespace, testGitNamespace, testBackupNamespace} {
		if err := k8s.Create(context.Background(), &corev1.Namespace{Name: ns}); err != nil {
			fmt.Fprintln(os.Stderr, "creating namespace", ns, err)
			return 1
		}
	}

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating manager:", err)
		return 1
	}
	if err := (&WorkspaceUserReconciler{
		Client:                 mgr.GetClient(),
		APIReader:              mgr.GetAPIReader(),
		Defaults:               testDefaults,
		Network:                testNetwork,
		PullSecretNamespace:    testPullNamespace,
		GitCredentialNamespace: testGitNamespace,
	}).SetupWithManager(mgr); err != nil {
		fmt.Fprintln(os.Stderr, "setting up WorkspaceUser reconciler:", err)
		return 1
	}
	if err := (&WorkspaceReconciler{
		Client:              mgr.GetClient(),
		Recorder:            mgr.GetEventRecorder("ide-operator"),
		StorageClassName:    testStorageClass,
		Gateway:             testGateway,
		PullSecretNamespace: testPullNamespace,
		DockerImage:         testDockerImage,
		TunResource:         testTunResource,
		Now:                 func() time.Time { return fixedNow },
	}).SetupWithManager(mgr); err != nil {
		fmt.Fprintln(os.Stderr, "setting up Workspace reconciler:", err)
		return 1
	}

	if err := (&BackupReconciler{
		Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), CredentialNamespace: testBackupNamespace,
		Options: testBackupOptions, MaxListed: testMaxListed, Now: backupClock.now,
	}).SetupWithManager(mgr); err != nil {
		fmt.Fprintln(os.Stderr, "setting up backup reconciler:", err)
		return 1
	}

	if err := (&IdleReconciler{
		Client: mgr.GetClient(), Recorder: mgr.GetEventRecorder("ide-operator"), Activity: idleActivity,
		Interval: testIdleInterval, Now: idleClock.now,
	}).SetupWithManager(mgr); err != nil {
		fmt.Fprintln(os.Stderr, "setting up idle reconciler:", err)
		return 1
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if err := mgr.Start(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "manager stopped:", err)
		}
	}()
	return m.Run()
}

// gatewayAPICRD returns the CRD file of a Gateway API kind (standard channel) from the module the
// operator is built with, so envtest and the operator use the same API version.
func gatewayAPICRD(kind string) (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "sigs.k8s.io/gateway-api").Output()
	if err != nil {
		return "", fmt.Errorf("go list: %w", err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "config", "crd", "standard",
		"gateway.networking.k8s.io_"+kind+".yaml"), nil
}

func requireEnvtest(t *testing.T) {
	t.Helper()
	if k8s == nil {
		t.Skip("envtest is not available (KUBEBUILDER_ASSETS is not set)")
	}
}

// eventually retries check until it returns nil or the timeout passes.
func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var err error
	for time.Now().Before(deadline) {
		if err = check(); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s: %v", what, err)
}

// consistently checks that check keeps returning nil for a short while.
func consistently(t *testing.T, what string, check func() error) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := check(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func get(obj client.Object, namespace, name string) error {
	return k8s.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, obj)
}

func newUser(name string) *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: name,
		Spec: idev1alpha1.WorkspaceUserSpec{
			Auth: idev1alpha1.UserAuth{
				Type: idev1alpha1.AuthOIDC,
				OIDC: &idev1alpha1.OIDCAuth{Issuer: "https://login.example.org", Subject: name},
			},
		},
	}
}

func newTemplate(name, image string) *idev1alpha1.WorkspaceTemplate {
	res := idev1alpha1.TemplateResources{
		CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi"), Storage: resource.MustParse("10Gi"),
	}
	return &idev1alpha1.WorkspaceTemplate{
		Name: name,
		Spec: idev1alpha1.WorkspaceTemplateSpec{
			DisplayName: name, Image: image, Defaults: res, Limits: res,
			Env: []idev1alpha1.EnvVar{{Name: "TZ", Value: "Europe/Berlin"}},
		},
	}
}

func newWorkspace(owner, name, template string) *idev1alpha1.Workspace {
	return &idev1alpha1.Workspace{
		Name: name, Namespace: "ws-" + owner,
		Spec: idev1alpha1.WorkspaceSpec{
			Owner: owner, Template: template, Image: "img:1", Running: true,
			Resources: idev1alpha1.WorkspaceResources{CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi")},
			Storage:   resource.MustParse("10Gi"),
		},
	}
}

func create(t *testing.T, obj client.Object) {
	t.Helper()
	if err := k8s.Create(context.Background(), obj); err != nil {
		t.Fatalf("creating %T %s: %v", obj, obj.GetName(), err)
	}
}

// createUser creates a user and waits for its namespace.
func createUser(t *testing.T, name string) *idev1alpha1.WorkspaceUser {
	t.Helper()
	user := newUser(name)
	create(t, user)
	eventually(t, "user namespace ready", func() error {
		if err := get(user, "", name); err != nil {
			return err
		}
		if user.Status.Namespace == "" {
			return fmt.Errorf("status.namespace is empty")
		}
		return nil
	})
	return user
}
