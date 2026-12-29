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

// Command operator reconciles the ide-workspaces custom resources into Kubernetes resources.
package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. OIDC) for local runs against a kubeconfig.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/controller"
	"github.com/alirionx/ide-workspaces/internal/idle"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/version"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(idev1alpha1.AddToScheme(scheme))
	utilruntime.Must(gatewayv1.Install(scheme))
	// +kubebuilder:scaffold:scheme
}

func main() {
	var metricsAddr, probeAddr string
	var enableLeaderElection, secureMetrics, enableHTTP2 bool
	var storageClass, defaultCPU, defaultMemory string
	var gateway builder.GatewayOptions
	var backups backupFlags
	var operatorNamespace, operatorPodLabels string
	var proxyNamespace, blockedCIDRs, pullSecretNamespace, gitCredentialNamespace, dockerImage, tunResource string
	flag.StringVar(&gateway.BaseDomain, "base-domain", "",
		"Base domain of the app and workspace hosts, e.g. ide-workspace.example.org (required).")
	flag.StringVar(&gateway.Name, "gateway-name", "ide-workspaces", "Name of the Gateway the workspace routes attach to.")
	flag.StringVar(&gateway.Namespace, "gateway-namespace", "",
		"Namespace of the Gateway (required; the chart's system namespace).")
	flag.StringVar(&proxyNamespace, "envoy-namespace", "envoy-gateway-system",
		"Namespace of the Gateway's Envoy proxy pods, which may reach workspaces "+
			"(Envoy Gateway's namespace, or the Gateway's namespace in its GatewayNamespace mode).")
	flag.StringVar(&operatorNamespace, "operator-namespace", "",
		"Namespace of the operator's own pods, which read when a workspace was last used (FP7-F-09, ADR-0025); "+
			"empty keeps them out of the workspaces, and none is stopped for being idle.")
	flag.StringVar(&operatorPodLabels, "operator-pod-labels", "",
		"Labels that select the operator's pods in --operator-namespace, e.g. app=operator,tier=system.")
	flag.StringVar(&blockedCIDRs, "egress-blocked-cidrs", defaultBlockedCIDRs,
		"Comma-separated IPv4 and IPv6 ranges workspaces must not reach (private ranges, pod and service "+
			"networks, metadata addresses); the API server's addresses are always blocked.")
	flag.StringVar(&pullSecretNamespace, "pull-secret-namespace", "",
		"Namespace of the image repositories' pull Secrets, which are copied into the user namespaces "+
			"that need them (FP11-F-07); empty disables the copies.")
	flag.StringVar(&gitCredentialNamespace, "git-credential-namespace", "",
		"Namespace of the users' Git credential Secrets, which are copied into their namespaces "+
			"(FP13-F-05, ADR-0021); empty disables the copies.")
	flag.StringVar(&backups.credentialNamespace, "backup-credential-namespace", "",
		"Namespace of the users' backup target Secrets, copied into their namespaces for the backup Jobs "+
			"(FP14-F-01, ADR-0022); empty turns backups off.")
	flag.StringVar(&backups.image, "backup-image", "",
		"restic image of the backup Jobs (FP14-F-13); empty turns backups off.")
	flag.StringVar(&backups.resources, "backup-resources",
		`{"requests":{"cpu":"100m","memory":"256Mi"},"limits":{"cpu":"1","memory":"1Gi"}}`,
		"Requests and limits of the backup Jobs, as JSON.")
	flag.DurationVar(&backups.timeout, "backup-timeout", 2*time.Hour, "Time limit of a backup Job.")
	flag.IntVar(&backups.retention.Daily, "backup-keep-daily", 7,
		"Scheduled backups kept per workspace: one for each of the last n days.")
	flag.IntVar(&backups.retention.Weekly, "backup-keep-weekly", 4, "Like --backup-keep-daily, for weeks.")
	flag.IntVar(&backups.retention.Monthly, "backup-keep-monthly", 6, "Like --backup-keep-daily, for months.")
	flag.StringVar(&backups.allowedCIDRs, "backup-allowed-cidrs", "",
		"Comma-separated private ranges with S3 servers, which only the backup Jobs may reach (FP14-F-13).")
	flag.StringVar(&backups.caFile, "backup-ca-file", "", "PEM file with extra CA certificates for S3 servers.")
	flag.StringVar(&dockerImage, "docker-image", "",
		"Image of the rootless Docker sidecar of workspaces whose template enables Docker (FP12-F-04); "+
			"empty makes such workspaces fail with DockerUnavailable.")
	flag.StringVar(&tunResource, "docker-tun-resource", "devic.es/tun",
		"Extended resource of a device plugin that offers /dev/net/tun, which the Docker sidecar requests "+
			"(FP12-F-03, ADR-0020); empty makes workspaces with Docker fail with DockerUnavailable.")
	flag.StringVar(&storageClass, "storage-class", "",
		"StorageClass of new home volumes; empty uses the cluster's default StorageClass.")
	flag.StringVar(&defaultCPU, "limitrange-default-cpu", "500m",
		"Default CPU request and limit of containers without resources in user namespaces (LimitRange).")
	flag.StringVar(&defaultMemory, "limitrange-default-memory", "512Mi",
		"Default memory request and limit of containers without resources in user namespaces (LimitRange).")
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election, so only one operator replica reconciles at a time.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"Serve the metrics endpoint via HTTPS with authentication and authorization.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"Enable HTTP/2 for the metrics server (disabled by default because of the HTTP/2 rapid reset CVEs).")
	// JSON logs by default (NF-21); --zap-devel switches to human-readable logs for local runs.
	opts := zap.Options{Development: false}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	limitRange, err := parseLimitRange(defaultCPU, defaultMemory)
	if err != nil {
		setupLog.Error(err, "Invalid LimitRange flags")
		os.Exit(1)
	}
	if err := validateGateway(gateway); err != nil {
		setupLog.Error(err, "Invalid Gateway flags")
		os.Exit(1)
	}
	blocked, err := parseCIDRs(blockedCIDRs)
	if err != nil {
		setupLog.Error(err, "Invalid --egress-blocked-cidrs")
		os.Exit(1)
	}
	operatorPods, err := parseOperatorPods(operatorNamespace, operatorPodLabels)
	if err != nil {
		setupLog.Error(err, "Invalid operator pod flags")
		os.Exit(1)
	}

	backupOptions, err := backups.options()
	if err != nil {
		setupLog.Error(err, "Invalid backup flags")
		os.Exit(1)
	}

	var tlsOpts []func(*tls.Config)
	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, func(c *tls.Config) { c.NextProtos = []string{"http/1.1"} })
	}

	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}
	if secureMetrics {
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsServerOptions,
		HealthProbeBindAddress:        probeAddr,
		LeaderElection:                enableLeaderElection,
		LeaderElectionID:              "ide-workspaces-operator.ide.appscape.xyz",
		LeaderElectionReleaseOnCancel: true,
		Cache: cache.Options{ByObject: managedOnly(pullSecretNamespace, gitCredentialNamespace,
			backups.credentialNamespace)},
	})
	if err != nil {
		setupLog.Error(err, "Failed to create manager")
		os.Exit(1)
	}

	if err := (&controller.WorkspaceUserReconciler{
		Client:     mgr.GetClient(),
		APIReader:  mgr.GetAPIReader(),
		LimitRange: limitRange,
		Network: builder.NetworkPolicyInput{
			Gateway:        gateway,
			ProxyNamespace: proxyNamespace,
			Operator:       operatorPods,
			BlockedCIDRs:   blocked,
		},
		PullSecretNamespace:    pullSecretNamespace,
		GitCredentialNamespace: gitCredentialNamespace,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the WorkspaceUser controller")
		os.Exit(1)
	}
	if err := (&controller.WorkspaceReconciler{
		Client:              mgr.GetClient(),
		Recorder:            mgr.GetEventRecorder("ide-operator"),
		StorageClassName:    storageClass,
		Gateway:             gateway,
		PullSecretNamespace: pullSecretNamespace,
		DockerImage:         dockerImage,
		TunResource:         corev1.ResourceName(tunResource),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the Workspace controller")
		os.Exit(1)
	}
	if err := (&controller.IdleReconciler{
		Client:   mgr.GetClient(),
		Recorder: mgr.GetEventRecorder("ide-operator"),
		Activity: idle.NewProber(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the idle controller")
		os.Exit(1)
	}
	if err := (&controller.BackupReconciler{
		Client:              mgr.GetClient(),
		APIReader:           mgr.GetAPIReader(),
		Options:             backupOptions,
		CredentialNamespace: backups.credentialNamespace,
		CAFile:              backups.caFile,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the backup controller")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting operator", "version", version.Version, "commit", version.Commit)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Operator stopped with an error")
		os.Exit(1)
	}
}

// defaultBlockedCIDRs are the ranges workspaces must not reach by default (FP3-F-06): private
// ranges (RFC 1918, which usually hold pod, service and node networks), carrier-grade NAT,
// loopback, link-local (cloud metadata at 169.254.169.254) and their IPv6 counterparts.
const defaultBlockedCIDRs = "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,127.0.0.0/8,169.254.0.0/16," +
	"fc00::/7,fe80::/10,::1/128"

// managedOnly limits the cache of the child resource kinds to objects the operator manages, so it
// does not hold every Deployment, Pod, Service, volume and namespace of the cluster. EndpointSlices are
// only read for the API server (namespace default, where the chart grants the right). Secrets are
// the pull Secret, Git credential and backup target copies and, in the given namespaces of their
// sources, every Secret (FP11-F-07, FP13-F-05, FP14-F-01).
func managedOnly(secretNamespaces ...string) map[client.Object]cache.ByObject {
	selector := labels.SelectorFromSet(labels.Set{naming.LabelManagedBy: naming.ManagedByOperator})
	managed := cache.ByObject{Label: selector}
	secrets := cache.ByObject{Namespaces: map[string]cache.Config{cache.AllNamespaces: {LabelSelector: selector}}}
	for _, ns := range secretNamespaces {
		if ns != "" {
			secrets.Namespaces[ns] = cache.Config{}
		}
	}
	return map[client.Object]cache.ByObject{
		&corev1.Secret{}:                secrets,
		&corev1.Namespace{}:             managed,
		&corev1.LimitRange{}:            managed,
		&corev1.PersistentVolumeClaim{}: managed,
		&corev1.Service{}:               managed,
		&appsv1.Deployment{}:            managed,
		&corev1.Pod{}:                   managed,
		&batchv1.Job{}:                  managed,
		&networkingv1.NetworkPolicy{}:   managed,
		&gatewayv1.HTTPRoute{}:          managed,
		&discoveryv1.EndpointSlice{}: {
			Namespaces: map[string]cache.Config{"default": {}},
			Label:      labels.SelectorFromSet(labels.Set{discoveryv1.LabelServiceName: "kubernetes"}),
		},
	}
}

// validateGateway checks the Gateway flags.
func validateGateway(gw builder.GatewayOptions) error {
	if gw.BaseDomain == "" {
		return errors.New("--base-domain is required")
	}
	if errs := validation.IsDNS1123Subdomain(gw.BaseDomain); len(errs) > 0 {
		return fmt.Errorf("--base-domain %q: %s", gw.BaseDomain, strings.Join(errs, "; "))
	}
	if gw.Name == "" || gw.Namespace == "" {
		return errors.New("--gateway-name and --gateway-namespace are required")
	}
	return nil
}

// parseOperatorPods returns the selection of the operator's own pods (FP7-F-09). Without labels it
// would select every pod of the namespace, so both flags are needed or none.
func parseOperatorPods(namespace, podLabels string) (builder.PodSelection, error) {
	if (namespace == "") != (podLabels == "") {
		return builder.PodSelection{}, errors.New("--operator-namespace and --operator-pod-labels belong together")
	}
	if namespace == "" {
		return builder.PodSelection{}, nil
	}
	set, err := labels.ConvertSelectorToLabelsMap(podLabels)
	if err != nil {
		return builder.PodSelection{}, fmt.Errorf("--operator-pod-labels: %w", err)
	}
	return builder.PodSelection{Namespace: namespace, Labels: set}, nil
}

// parseCIDRs parses a comma-separated list of IPv4 and IPv6 ranges.
func parseCIDRs(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for field := range strings.SplitSeq(list, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		p, err := netip.ParsePrefix(field)
		if err != nil {
			return nil, err
		}
		if p.Bits() == 0 {
			// A NetworkPolicy exception cannot hold a whole address family; it would be dropped
			// silently and leave the range open (FP6-F-05).
			return nil, fmt.Errorf("%s covers a whole address family, which a NetworkPolicy exception "+
				"cannot block; list narrower ranges", p)
		}
		out = append(out, p)
	}
	return out, nil
}

// backupFlags are the flags of the backups (FP14-F-13).
type backupFlags struct {
	credentialNamespace, image, resources, allowedCIDRs, caFile string
	timeout                                                     time.Duration
	retention                                                   builder.BackupRetention
}

// options checks the flags and returns the settings of the backup Jobs.
func (f backupFlags) options() (builder.BackupOptions, error) {
	out := builder.BackupOptions{Image: f.image, Timeout: f.timeout, Retention: f.retention}
	dec := json.NewDecoder(strings.NewReader(f.resources))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out.Resources); err != nil {
		return out, fmt.Errorf("--backup-resources: %w", err)
	}
	if f.timeout < time.Minute {
		return out, errors.New("--backup-timeout must be at least one minute")
	}
	keep := f.retention
	if min(keep.Daily, keep.Weekly, keep.Monthly) < 0 || keep.Daily+keep.Weekly+keep.Monthly == 0 {
		return out, errors.New("--backup-keep-daily, -weekly and -monthly must not be negative, " +
			"and one of them must be positive")
	}
	var err error
	if out.AllowedCIDRs, err = parseCIDRs(f.allowedCIDRs); err != nil {
		return out, fmt.Errorf("--backup-allowed-cidrs: %w", err)
	}
	return out, nil
}

func parseLimitRange(cpu, memory string) (builder.LimitRangeOptions, error) {
	c, err := resource.ParseQuantity(cpu)
	if err != nil {
		return builder.LimitRangeOptions{}, err
	}
	m, err := resource.ParseQuantity(memory)
	if err != nil {
		return builder.LimitRangeOptions{}, err
	}
	return builder.LimitRangeOptions{DefaultCPU: c, DefaultMemory: m}, nil
}
