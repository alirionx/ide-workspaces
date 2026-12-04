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
	"flag"
	"os"

	// Import all Kubernetes client auth plugins (e.g. OIDC) for local runs against a kubeconfig.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/controller"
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
	// +kubebuilder:scaffold:scheme
}

func main() {
	var metricsAddr, probeAddr string
	var enableLeaderElection, secureMetrics, enableHTTP2 bool
	var storageClass, defaultCPU, defaultMemory string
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
		Cache:                         cache.Options{ByObject: managedOnly()},
	})
	if err != nil {
		setupLog.Error(err, "Failed to create manager")
		os.Exit(1)
	}

	if err := (&controller.WorkspaceUserReconciler{
		Client:     mgr.GetClient(),
		LimitRange: limitRange,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the WorkspaceUser controller")
		os.Exit(1)
	}
	if err := (&controller.WorkspaceReconciler{
		Client:           mgr.GetClient(),
		Recorder:         mgr.GetEventRecorder("ide-operator"),
		StorageClassName: storageClass,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to set up the Workspace controller")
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

// managedOnly limits the cache of the child resource kinds to objects the operator manages, so it
// does not hold every Deployment, Service, volume and namespace of the cluster.
func managedOnly() map[client.Object]cache.ByObject {
	managed := cache.ByObject{Label: labels.SelectorFromSet(labels.Set{naming.LabelManagedBy: naming.ManagedByOperator})}
	return map[client.Object]cache.ByObject{
		&corev1.Namespace{}:             managed,
		&corev1.LimitRange{}:            managed,
		&corev1.PersistentVolumeClaim{}: managed,
		&corev1.Service{}:               managed,
		&appsv1.Deployment{}:            managed,
	}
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
