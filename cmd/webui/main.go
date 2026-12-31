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

// Command webui serves the REST API, the extAuth endpoint and the embedded single-page app.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	// Import all Kubernetes client auth plugins (e.g. OIDC) for local runs against a kubeconfig.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/platform"
	"github.com/alirionx/ide-workspaces/internal/version"
	"github.com/alirionx/ide-workspaces/internal/webui/api"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/features"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
	"github.com/alirionx/ide-workspaces/internal/webui/openvsx"
	"github.com/alirionx/ide-workspaces/internal/webui/server"
	"github.com/alirionx/ide-workspaces/web"
)

// envOIDCClientSecret carries the OIDC client secret, from a Kubernetes Secret (never a flag,
// which would show up in the process list).
const envOIDCClientSecret = "OIDC_CLIENT_SECRET" //nolint:gosec // the name of the variable, not a secret

type options struct {
	listenAddr, authzAddr     string
	shutdownTimeout           time.Duration
	baseDomain                string
	systemNamespace           string
	passwordNamespace         string
	pullSecretNamespace       string
	gitCredentialNamespace    string
	backupCredentialNamespace string
	imageBase                 string
	imageCAFile               string
	openVSXURL                string
	featureIndexURL           string
	keysSecret                string
	admin                     auth.InitialAdmin
	extraOrigins              string

	// settings are the Helm values that admins can change in the UI; the operator gets the same.
	settings platform.Flags

	oidcIssuer, oidcClientID, oidcDisplayName, oidcGroupsClaim string
	oidcAllowedDomains, oidcAllowedGroups, oidcCAFile          string
	oidcScopes                                                 string
}

func main() {
	var o options
	flag.StringVar(&o.listenAddr, "listen-address", ":8080", "The address of the app (UI, API, sign-in).")
	flag.StringVar(&o.authzAddr, "authz-listen-address", ":8081",
		"The address of the extAuth endpoint /authz; only the Gateway may reach it (ADR-0010).")
	flag.DurationVar(&o.shutdownTimeout, "shutdown-timeout", 15*time.Second,
		"How long to wait for open requests on shutdown.")
	flag.StringVar(&o.baseDomain, "base-domain", "", "Base domain of the app and workspace hosts (required).")
	flag.StringVar(&o.systemNamespace, "system-namespace", os.Getenv("POD_NAMESPACE"),
		"Namespace of the keys and the initial admin's password; defaults to $POD_NAMESPACE.")
	flag.StringVar(&o.passwordNamespace, "password-namespace", "",
		"Namespace of the users' password Secrets (ADR-0014); defaults to the system namespace.")
	flag.StringVar(&o.pullSecretNamespace, "pull-secret-namespace", "",
		"Namespace of the image repositories' pull Secrets, read by the operator (ADR-0019); "+
			"empty turns private registries off.")
	flag.StringVar(&o.gitCredentialNamespace, "git-credential-namespace", "",
		"Namespace of the users' Git credential Secrets, read by the operator (FP13-F-02, ADR-0021); "+
			"empty turns Git credentials off.")
	flag.StringVar(&o.backupCredentialNamespace, "backup-credential-namespace", "",
		"Namespace of the users' backup target Secrets, read by the operator (FP14-F-01, ADR-0022); "+
			"empty turns backups off.")
	flag.StringVar(&o.imageBase, "image-base", "ghcr.io/alirionx/ide-workspaces-devbox-base:"+version.Version,
		"Default base image of new images in image repositories (FP11-F-04).")
	flag.StringVar(&o.keysSecret, "keys-secret", "ide-workspaces-keys",
		"Secret with the master key of cookies and tokens; created on first start.")
	flag.StringVar(&o.admin.Username, "initial-admin-username", naming.InitialAdminUsername,
		"Username of the initial admin (FP4-F-02).")
	flag.StringVar(&o.admin.Email, "initial-admin-email", "", "Email of the initial admin.")
	flag.StringVar(&o.admin.SecretName, "initial-admin-secret", "ide-workspaces-initial-admin",
		"Secret with the initial admin's password under the key \"password\"; generated when missing.")
	flag.StringVar(&o.extraOrigins, "extra-origins", "",
		"Comma-separated origins accepted for writes besides https://app.<base domain>, e.g. a dev server.")
	flag.StringVar(&o.oidcIssuer, "oidc-issuer", "", "Issuer URL of the OIDC provider; empty turns OIDC sign-in off.")
	flag.StringVar(&o.oidcClientID, "oidc-client-id", "",
		"OIDC client ID; the secret comes from $"+envOIDCClientSecret+".")
	flag.StringVar(&o.oidcDisplayName, "oidc-display-name", "Single sign-on", "Name of the provider on the sign-in page.")
	flag.StringVar(&o.oidcScopes, "oidc-scopes", "",
		"Comma-separated scopes to ask for besides openid; empty asks for email and profile, and for the groups claim "+
			"with --oidc-allowed-groups.")
	flag.StringVar(&o.oidcGroupsClaim, "oidc-groups-claim", "groups",
		"ID token claim with the user's groups, also as a dotted path.")
	flag.StringVar(&o.oidcAllowedDomains, "oidc-allowed-domains", "",
		"Comma-separated email domains that may sign up (verified emails only); empty allows all unless groups are set.")
	flag.StringVar(&o.oidcAllowedGroups, "oidc-allowed-groups", "", "Comma-separated groups that may sign up.")
	flag.StringVar(&o.oidcCAFile, "oidc-ca-file", "", "PEM file with extra CA certificates for the OIDC provider.")
	flag.StringVar(&o.imageCAFile, "image-ca-file", "",
		"PEM file with extra CA certificates for the Git providers and registries of image repositories, "+
			"e.g. of a self-hosted Gitea (FP11-F-02).")
	flag.StringVar(&o.openVSXURL, "open-vsx-url", openvsx.DefaultURL,
		"Registry that is searched for VS Code extensions and that those of images are checked against "+
			"(FP16-F-05, FP16-F-12); empty turns both off.")
	flag.StringVar(&o.featureIndexURL, "feature-index-url", features.DefaultURL,
		"Catalog of Dev Container Features that the image dialog searches (FP18-F-09); empty turns the search off.")
	o.settings.Bind(flag.CommandLine)
	flag.Parse()

	// Structured JSON logs (NF-21).
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	ctrllog.SetLogger(logr.FromSlogHandler(log.Handler()))

	if err := run(o, log); err != nil {
		log.Error("Web UI stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run(o options, log *slog.Logger) error {
	if errs := validation.IsDNS1123Subdomain(o.baseDomain); o.baseDomain == "" || len(errs) > 0 {
		return fmt.Errorf("--base-domain %q is required and must be a DNS name", o.baseDomain)
	}
	if o.systemNamespace == "" {
		return errors.New("--system-namespace (or $POD_NAMESPACE) is required")
	}
	defaults, err := o.settings.Values()
	if err != nil {
		return err
	}
	oidcCfg, err := oidcConfig(o)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	cl, err := k8s.NewCluster(cfg)
	if err != nil {
		return err
	}
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	// Workspace changes feed the event streams of the SPA (FP5-F-10); the template informer is
	// started here so that the first request does not wait for it.
	hub := api.NewHub()
	wsInformer, err := cl.GetCache().GetInformer(ctx, &idev1alpha1.Workspace{})
	if err != nil {
		return err
	}
	if _, err := wsInformer.AddEventHandler(hub.EventHandler()); err != nil {
		return err
	}
	for _, obj := range []client.Object{&idev1alpha1.WorkspaceTemplate{}, &idev1alpha1.ImageRepository{},
		&idev1alpha1.WorkspaceBackup{}, &idev1alpha1.PlatformSettings{}} {
		if _, err := cl.GetCache().GetInformer(ctx, obj); err != nil {
			return err
		}
	}
	go func() {
		if err := cl.Start(ctx); err != nil {
			log.Error("Kubernetes cache stopped", "error", err)
			stop()
		}
	}()
	syncCtx, cancelSync := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelSync()
	if !cl.GetCache().WaitForCacheSync(syncCtx) {
		return errors.New("the Kubernetes cache did not sync")
	}
	store := &k8s.Store{Client: cl.GetClient(), Cache: cl.GetCache(), SystemNamespace: o.systemNamespace,
		PasswordNamespace: o.passwordNamespace, PullSecretNamespace: o.pullSecretNamespace,
		GitCredentialNamespace: o.gitCredentialNamespace, BackupCredentialNamespace: o.backupCredentialNamespace,
		Defaults: defaults,
		Logs:     k8s.ClientsetLogs{Clientset: clientset}}

	codec, err := auth.LoadCodec(ctx, store, o.keysSecret)
	if err != nil {
		return err
	}
	if err := auth.EnsureInitialAdmin(ctx, store, o.admin, log); err != nil {
		// The app still serves existing users; the problem is in the log.
		log.Error("Could not create the initial admin", "error", err)
	}
	svc, err := auth.NewService(auth.Config{
		BaseDomain: o.baseDomain, ExtraOrigins: splitList(o.extraOrigins), OIDC: oidcCfg,
	}, store, codec, log)
	if err != nil {
		return err
	}

	vsxURL, err := openvsx.ParseURL(o.openVSXURL)
	if err != nil {
		return fmt.Errorf("--open-vsx-url: %w", err)
	}
	extensions := &openvsx.Client{URL: vsxURL}
	indexURL, err := features.ParseURL(o.featureIndexURL)
	if err != nil {
		return fmt.Errorf("--feature-index-url: %w", err)
	}
	catalog := &features.Catalog{URL: indexURL, Log: log}
	imageRepos := api.NewImageRepos(store, svc, o.imageBase, log).WithExtensions(extensions).WithFeatures(catalog)
	if o.imageCAFile != "" {
		hc, err := caClient(o.imageCAFile, 20*time.Second)
		if err != nil {
			return fmt.Errorf("--image-ca-file: %w", err)
		}
		imageRepos.WithHTTPClient(hc)
		extensions.HTTP = hc
		catalog.HTTP = hc
	}

	appSrv := &http.Server{
		Addr: o.listenAddr,
		Handler: server.New(web.Dist(), log, server.WithAuth(svc),
			server.WithRoutes(api.NewUsers(store, svc, log), api.NewWorkspaces(store, svc, hub, o.baseDomain, log),
				api.NewGitCredentials(store, svc, log), api.NewBackups(store, svc, log), imageRepos,
				api.NewSettings(store, svc, oidcCfg, o.baseDomain, log))),
		ReadHeaderTimeout: 10 * time.Second,
	}
	// Open event streams would hold up the shutdown until its timeout.
	appSrv.RegisterOnShutdown(hub.Close)
	authzMux := http.NewServeMux()
	authzMux.Handle(auth.AuthzPath+"/", svc.AuthzHandler())
	authzSrv := &http.Server{Addr: o.authzAddr, Handler: authzMux, ReadHeaderTimeout: 5 * time.Second}

	errCh := make(chan error, 2)
	for _, srv := range []*http.Server{appSrv, authzSrv} {
		go func() { errCh <- srv.ListenAndServe() }()
	}
	log.Info("Starting web UI", "address", o.listenAddr, "authz", o.authzAddr, "oidcFromHelm", oidcCfg != nil,
		"version", version.Version, "commit", version.Commit)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	log.Info("Shutting down web UI")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), o.shutdownTimeout)
	defer cancel()
	return errors.Join(appSrv.Shutdown(shutdownCtx), authzSrv.Shutdown(shutdownCtx))
}

// oidcConfig returns the OIDC settings of the Helm values, or nil without them.
func oidcConfig(o options) (*auth.OIDCConfig, error) {
	if o.oidcIssuer == "" {
		return nil, nil
	}
	secret := os.Getenv(envOIDCClientSecret)
	if o.oidcClientID == "" || secret == "" {
		return nil, fmt.Errorf("OIDC needs --oidc-client-id and $%s", envOIDCClientSecret)
	}
	cfg := &auth.OIDCConfig{
		Issuer: o.oidcIssuer, ClientID: o.oidcClientID, ClientSecret: secret,
		DisplayName: o.oidcDisplayName, Scopes: splitList(o.oidcScopes), GroupsClaim: o.oidcGroupsClaim,
		AllowedDomains: splitList(strings.ToLower(o.oidcAllowedDomains)), AllowedGroups: splitList(o.oidcAllowedGroups),
	}
	if o.oidcCAFile != "" {
		pem, err := os.ReadFile(o.oidcCAFile)
		if err != nil {
			return nil, fmt.Errorf("--oidc-ca-file: %w", err)
		}
		if !x509.NewCertPool().AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("--oidc-ca-file: %s holds no PEM certificate", o.oidcCAFile)
		}
		cfg.CACertificate = string(pem)
	}
	return cfg, nil
}

// caClient returns an HTTP client that trusts the system's CAs and those of a PEM file.
func caClient(file string, timeout time.Duration) (*http.Client, error) {
	pem, err := os.ReadFile(file) //nolint:gosec // the path comes from a flag of the operator of the web UI
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", file)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard transport
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: transport, Timeout: timeout}, nil
}

func splitList(s string) []string {
	var out []string
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
