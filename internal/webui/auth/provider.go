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

package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"k8s.io/apimachinery/pkg/api/equality"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// Bounds of the requests to a provider (FP17-F-13): an admin enters its address, so the web UI must
// not become a way to read or hang on other services.
const (
	providerTimeout  = 10 * time.Second
	maxProviderBytes = 1 << 20
	maxErrorLength   = 300
)

// OIDCConfig configures sign-in through an OpenID Connect provider (FP4-F-03, FP17-F-01).
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// DisplayName is the provider's name on the sign-in button.
	DisplayName string
	// Scopes to ask for besides openid; empty means email and profile, and the groups claim when
	// AllowedGroups is set (FP17-F-03).
	Scopes []string
	// GroupsClaim names the ID token claim with the user's groups, used for AllowedGroups; also a
	// dotted path such as realm_access.roles.
	GroupsClaim string
	// AllowedDomains and AllowedGroups restrict self sign-up (FP4-F-05): a new user needs a
	// verified email in one of the domains or one of the groups; both empty allows everyone.
	AllowedDomains []string
	AllowedGroups  []string
	// CACertificate holds extra CA certificates (PEM) that may sign the provider's certificate.
	CACertificate string
}

// OIDCConfigFrom returns the settings of the UI without the client secret.
func OIDCConfigFrom(o *idev1alpha1.OIDCSettings) OIDCConfig {
	domains := make([]string, 0, len(o.AllowedDomains))
	for _, d := range o.AllowedDomains {
		domains = append(domains, strings.ToLower(d))
	}
	return OIDCConfig{
		Issuer: o.Issuer, ClientID: o.ClientID, DisplayName: o.DisplayName, Scopes: o.Scopes,
		GroupsClaim: o.GroupsClaim, AllowedDomains: domains, AllowedGroups: o.AllowedGroups,
		CACertificate: o.CACertificate,
	}
}

// OIDCRedirectURL is the only redirect URI of the installation; it never comes from a request.
func OIDCRedirectURL(baseDomain string) string {
	return schemeHTTPS + "://" + naming.AppHost(baseDomain) + "/auth/oidc/callback"
}

// oidcClient discovers the provider lazily, so the web UI starts while the provider is down.
type oidcClient struct {
	cfg         OIDCConfig
	redirectURL string
	// secret reads the client secret when it is not in cfg.
	secret func(context.Context) (string, error)

	mu       sync.Mutex
	http     *http.Client
	provider *oidc.Provider
}

func newOIDCClient(cfg OIDCConfig, baseDomain string) *oidcClient {
	return &oidcClient{cfg: cfg, redirectURL: OIDCRedirectURL(baseDomain)}
}

// key identifies issuer and client; a sign-in started for another one is refused (FP17-F-09).
func (c *oidcClient) key() string { return c.cfg.Issuer + "\n" + c.cfg.ClientID }

// setup returns the OAuth2 configuration, the ID token verifier, and a context for requests to the
// provider. It reads the client secret and discovers the provider on first use.
func (c *oidcClient) setup(ctx context.Context) (context.Context, *oauth2.Config, *oidc.IDTokenVerifier, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http == nil {
		hc, err := providerHTTPClient(c.cfg.Issuer, c.cfg.CACertificate)
		if err != nil {
			return nil, nil, nil, err
		}
		c.http = hc
	}
	ctx = oidc.ClientContext(ctx, c.http)
	if c.cfg.ClientSecret == "" && c.secret != nil {
		secret, err := c.secret(ctx)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("reading the OIDC client secret: %w", err)
		}
		c.cfg.ClientSecret = secret
	}
	if c.provider == nil {
		p, err := oidc.NewProvider(ctx, c.cfg.Issuer)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("discovering the OIDC provider %s: %w", c.cfg.Issuer, shortened(err))
		}
		c.provider = p
	}
	oauth := &oauth2.Config{
		ClientID: c.cfg.ClientID, ClientSecret: c.cfg.ClientSecret, RedirectURL: c.redirectURL,
		Endpoint: c.provider.Endpoint(), Scopes: c.cfg.scopes(),
	}
	return ctx, oauth, c.provider.Verifier(&oidc.Config{ClientID: c.cfg.ClientID}), nil
}

var simpleClaim = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// scopes returns the scopes of the sign-in, always with openid (FP17-F-03).
func (c *OIDCConfig) scopes() []string {
	scopes := []string{oidc.ScopeOpenID}
	if len(c.Scopes) == 0 {
		scopes = append(scopes, "email", "profile")
		// Providers such as Dex send groups only for a scope of that name; a path or URL is none.
		if len(c.AllowedGroups) > 0 && simpleClaim.MatchString(c.GroupsClaim) {
			scopes = append(scopes, c.GroupsClaim)
		}
		return scopes
	}
	for _, s := range c.Scopes {
		if s != oidc.ScopeOpenID {
			scopes = append(scopes, s)
		}
	}
	return scopes
}

// currentOIDC returns the provider that applies, nil while OIDC is off: the settings of the UI,
// otherwise the Helm values (FP17-F-01). It compares the cached settings on every call, so a change
// reaches every replica without a restart (FP17-F-07).
func (s *Service) currentOIDC(ctx context.Context) *oidcClient {
	ps, err := s.store.CachedSettings(ctx)
	s.oidcMu.Lock()
	defer s.oidcMu.Unlock()
	if err != nil {
		s.log.Error("Reading the platform settings; the last OIDC settings stay", "error", err)
		return s.oidc
	}
	var set *idev1alpha1.OIDCSettings
	if ps != nil {
		set = ps.Spec.OIDC
	}
	if equality.Semantic.DeepEqual(set, s.oidcSettings) {
		return s.oidc
	}
	s.oidcSettings = set
	switch {
	case set == nil:
		s.oidc = s.helmOIDC()
	case !set.Enabled:
		s.oidc = nil
	default:
		c := newOIDCClient(OIDCConfigFrom(set), s.cfg.BaseDomain)
		c.secret = func(ctx context.Context) (string, error) { return s.store.OIDCClientSecret(ctx, set.ClientSecretRef) }
		s.oidc = c
	}
	s.log.Info("OIDC settings applied", "enabled", s.oidc != nil, "fromHelm", set == nil)
	return s.oidc
}

func (s *Service) helmOIDC() *oidcClient {
	if s.cfg.OIDC == nil {
		return nil
	}
	return newOIDCClient(*s.cfg.OIDC, s.cfg.BaseDomain)
}

// providerAllows reports whether the user's identity provider is still the one in use; local users
// need none (FP17-F-08).
func (s *Service) providerAllows(ctx context.Context, user *idev1alpha1.WorkspaceUser) bool {
	if user.Spec.Auth.Type != idev1alpha1.AuthOIDC {
		return true
	}
	c := s.currentOIDC(ctx)
	return c != nil && user.Spec.Auth.OIDC != nil && SameIssuer(c.cfg.Issuer, user.Spec.Auth.OIDC.Issuer)
}

// SameIssuer compares two issuers like the OIDC library, which accepts Google's ID tokens with and
// without the scheme.
func SameIssuer(a, b string) bool {
	const google = "accounts.google.com"
	norm := func(s string) string {
		if s == google {
			return schemeHTTPS + "://" + google
		}
		return s
	}
	return norm(a) == norm(b)
}

var errPlainHTTP = errors.New("an address without https")

// providerTransport refuses plain HTTP and cuts off long answers (FP17-F-13).
type providerTransport struct {
	base      http.RoundTripper
	httpsOnly bool
}

func (t providerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.httpsOnly && r.URL.Scheme != schemeHTTPS {
		return nil, errPlainHTTP
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxProviderBytes), resp.Body}
	return resp, nil
}

// providerHTTPClient returns a client that trusts the system's CAs and those of ca. An issuer with
// https allows no plain HTTP, also after a redirect; the chart and the UI accept no other, only the
// flag does, for development.
func providerHTTPClient(issuer, ca string) (*http.Client, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if ca != "" && !pool.AppendCertsFromPEM([]byte(ca)) {
		return nil, errors.New("the CA certificate of the OIDC provider holds no PEM certificate")
	}
	base := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard transport
	base.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{
		Transport: providerTransport{base: base, httpsOnly: strings.HasPrefix(issuer, schemeHTTPS+"://")},
		Timeout:   providerTimeout,
	}, nil
}

// Discovery is what a provider offers (FP17-F-11).
type Discovery struct {
	Issuer string   `json:"issuer"`
	Scopes []string `json:"scopes"`
	Claims []string `json:"claims"`
	// PKCE lists the code challenge methods; many providers support S256 without naming it.
	PKCE []string `json:"pkce"`
}

// Discover reads the discovery document of a provider, as the sign-in does. The error is for
// people and never holds content of the answer (FP17-F-13).
func Discover(ctx context.Context, issuer, ca string) (*Discovery, error) {
	hc, err := providerHTTPClient(issuer, ca)
	if err != nil {
		return nil, err
	}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, hc), issuer)
	if err != nil {
		return nil, discoveryError(issuer, err)
	}
	var doc struct {
		JWKS   string   `json:"jwks_uri"`
		Scopes []string `json:"scopes_supported"`
		Claims []string `json:"claims_supported"`
		PKCE   []string `json:"code_challenge_methods_supported"`
	}
	if err := p.Claims(&doc); err != nil {
		return nil, fmt.Errorf("the discovery document of %s cannot be read", issuer)
	}
	for _, u := range []string{p.Endpoint().AuthURL, p.Endpoint().TokenURL, doc.JWKS} {
		if !strings.HasPrefix(u, schemeHTTPS+"://") {
			return nil, fmt.Errorf("the discovery document of %s lacks the https addresses for the sign-in, tokens or keys", issuer)
		}
	}
	return &Discovery{Issuer: issuer, Scopes: notNil(doc.Scopes), Claims: notNil(doc.Claims), PKCE: notNil(doc.PKCE)}, nil
}

func notNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

var statusPrefix = regexp.MustCompile(`^[0-9]{3} `)

// discoveryError explains a failed discovery. The library puts the body of an error page into its
// message, so only known errors are passed on.
func discoveryError(issuer string, err error) error {
	var (
		mismatch *oidc.IssuerMismatchError
		cert     *tls.CertificateVerificationError
		dns      *net.DNSError
		netErr   net.Error
		op       *net.OpError
	)
	switch {
	case errors.As(err, &mismatch):
		return fmt.Errorf("the provider calls itself %q, not %q; enter its name exactly, including a final /",
			cut(mismatch.Discovered), issuer)
	case errors.As(err, &cert):
		return fmt.Errorf("the certificate of the provider is not trusted: %w; for a private CA enter its CA certificate", cert.Err)
	case errors.Is(err, errPlainHTTP):
		return errors.New("the provider redirects to an address without https")
	case errors.As(err, &dns):
		return fmt.Errorf("the host %s cannot be found", dns.Name)
	case errors.As(err, &netErr) && netErr.Timeout():
		return fmt.Errorf("the provider did not answer within %s", providerTimeout)
	case errors.As(err, &op):
		return fmt.Errorf("the provider cannot be reached: %w", op.Err)
	case statusPrefix.MatchString(err.Error()):
		return fmt.Errorf("there is no discovery document at %s/.well-known/openid-configuration (status %s)",
			strings.TrimSuffix(issuer, "/"), err.Error()[:3])
	}
	return fmt.Errorf("%s/.well-known/openid-configuration is no discovery document", strings.TrimSuffix(issuer, "/"))
}

func cut(s string) string {
	if len(s) > maxErrorLength {
		return s[:maxErrorLength] + "…"
	}
	return s
}

// shortened keeps an error page of a provider from filling the log.
func shortened(err error) error {
	if len(err.Error()) <= maxErrorLength {
		return err
	}
	return errors.New(cut(err.Error()))
}
