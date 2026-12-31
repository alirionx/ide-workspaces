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

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/features"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
	"github.com/alirionx/ide-workspaces/internal/webui/openvsx"
	"github.com/alirionx/ide-workspaces/internal/webui/registry"
)

// Limits of the image repository requests.
const (
	maxRepoURLLength = 512
	maxBranchLength  = 255
	maxTokenLength   = 4096
	maxUserLength    = 255
	// runsCacheTTL bounds how often one replica asks the provider for workflow runs while the
	// SPA polls a running build (ADR-0019).
	runsCacheTTL = 5 * time.Second
	// runsLimit is the number of recent runs read to attribute builds to images.
	runsLimit = 50
	// commitsLimit is the number of recent commits of an image read to attribute its builds.
	commitsLimit = 20
)

// branchRE matches the CRD's rule for spec.branch.
var branchRE = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// ProviderFactory returns the client of a linked repository; tests replace it with fakes.
type ProviderFactory func(cfg gitprovider.Config) (gitprovider.Provider, error)

// DigestResolver resolves an image tag to the digest of its manifest (FP11-F-06).
type DigestResolver interface {
	Digest(ctx context.Context, image string, creds *registry.Credentials) (string, error)
}

// ImageRepos is the image management API for admins and image maintainers (FP-11, ADR-0019):
// linked repositories, their images, builds and digests. Image definitions, builds and digests
// are read live from the provider and the registry; only the link is a custom resource.
type ImageRepos struct {
	store       *k8s.Store
	auth        *auth.Service
	log         *slog.Logger
	newProvider ProviderFactory
	digests     DigestResolver
	extensions  ExtensionRegistry
	features    *features.Catalog
	// baseImage is the default base image of new images: the devbox base of the release.
	baseImage string
	// http is the client for providers and registries; nil uses their defaults.
	http *http.Client
	runs runsCache
}

// NewImageRepos returns the image management API; baseImage is the default base image of new
// images.
func NewImageRepos(store *k8s.Store, authn *auth.Service, baseImage string, log *slog.Logger) *ImageRepos {
	return &ImageRepos{
		store: store, auth: authn, log: log, baseImage: baseImage,
		newProvider: gitprovider.New, digests: &registry.Client{}, extensions: &openvsx.Client{}, features: &features.Catalog{},
		runs: runsCache{entries: map[string]runsEntry{}},
	}
}

// WithHTTPClient sets the client for providers and registries, e.g. one that trusts the CA of a
// self-hosted Gitea (--image-ca-file).
func (a *ImageRepos) WithHTTPClient(c *http.Client) *ImageRepos {
	a.http = c
	a.digests = &registry.Client{HTTP: c}
	return a
}

// providerConfig is the client configuration of a repository with a token.
func (a *ImageRepos) providerConfig(repo *idev1alpha1.ImageRepository, token string) gitprovider.Config {
	return gitprovider.Config{Provider: repo.Spec.Provider, URL: repo.Spec.URL, Branch: repo.Spec.Branch, Token: token, HTTP: a.http}
}

// Register adds the routes; every one needs an admin or image maintainer (FP11-F-01).
func (a *ImageRepos) Register(mux *http.ServeMux) {
	m := func(h http.HandlerFunc) http.Handler { return a.auth.RequireSession(auth.RequireImageMaintainer(h)) }
	mux.Handle("GET /api/image-repos", m(a.list))
	mux.Handle("POST /api/image-repos", m(a.link))
	mux.Handle("GET /api/image-repos/{repo}", m(a.get))
	mux.Handle("PATCH /api/image-repos/{repo}", m(a.update))
	mux.Handle("DELETE /api/image-repos/{repo}", m(a.unlink))
	mux.Handle("GET /api/image-repos/{repo}/images", m(a.listImages))
	mux.Handle("POST /api/image-repos/{repo}/images", m(a.createImage))
	mux.Handle("GET /api/image-repos/{repo}/images/{image}", m(a.getImage))
	mux.Handle("PUT /api/image-repos/{repo}/images/{image}", m(a.saveImage))
	mux.Handle("DELETE /api/image-repos/{repo}/images/{image}", m(a.deleteImage))
	mux.Handle("GET /api/image-repos/{repo}/images/{image}/builds", m(a.builds))
	mux.Handle("POST /api/image-repos/{repo}/images/{image}/builds", m(a.rebuild))
	mux.Handle("GET /api/image-repos/{repo}/images/{image}/digest", m(a.digest))
	mux.Handle("GET /api/extensions", m(a.searchExtensions))
	mux.Handle("GET /api/extensions/{id}", m(a.extension))
	mux.Handle("GET /api/image-tools", m(a.tools))
	mux.Handle("GET /api/features", m(a.searchFeatures))
	mux.Handle("GET /api/features/info", m(a.featureInfo))
}

// RepoRequest is the body of POST and PATCH /api/image-repos. Tokens are write-only: no response
// ever contains them (FP11-F-02, NF-01). On PATCH, fields left out stay unchanged; name,
// provider and url cannot change.
type RepoRequest struct {
	Name     string  `json:"name"`
	Provider string  `json:"provider"`
	URL      string  `json:"url"`
	Branch   *string `json:"branch"`
	Token    *string `json:"token"`
	// RegistryUser and RegistryToken let a Gitea workflow push (FP11-F-03); GitHub pushes with
	// GITHUB_TOKEN.
	RegistryUser  *string `json:"registryUser"`
	RegistryToken *string `json:"registryToken"`
	// PullUser and PullToken are the optional pull credentials (FP11-F-07).
	PullUser              *string `json:"pullUser"`
	PullToken             *string `json:"pullToken"`
	RemovePullCredentials bool    `json:"removePullCredentials"`
	// DryRun only checks the access.
	DryRun bool `json:"dryRun"`
}

// RepoResponse is a linked repository, without tokens.
type RepoResponse struct {
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	URL          string `json:"url"`
	Branch       string `json:"branch"`
	Registry     string `json:"registry"`
	WorkflowPath string `json:"workflowPath"`
	// PullCredentials tells whether pull credentials are set; their value is never shown.
	PullCredentials bool `json:"pullCredentials"`
	// Templates are the templates that use the repository's images.
	Templates []string        `json:"templates"`
	CreatedAt time.Time       `json:"createdAt,omitzero"`
	Access    *AccessResponse `json:"access,omitempty"`
	// Bootstrap lists the platform's files and what linking did with them.
	Bootstrap []BootstrapResult `json:"bootstrap,omitempty"`
}

// AccessResponse is the result of an access check (FP11-F-02, FP11-F-09).
type AccessResponse struct {
	OK            bool   `json:"ok"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Empty         bool   `json:"empty,omitempty"`
	Private       bool   `json:"private,omitempty"`
	Error         string `json:"error,omitempty"`
	Details       string `json:"details,omitempty"`
	Permission    string `json:"permission,omitempty"`
}

// BootstrapResult is a platform file and whether linking created, updated or kept it.
type BootstrapResult struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Commit string `json:"commit,omitempty"`
	URL    string `json:"url,omitempty"`
}

// Bootstrap actions.
const (
	actionCreated   = "created"
	actionUpdated   = "updated"
	actionUnchanged = "unchanged"
)

// repoAudit logs a change with the acting user (FP11-F-10, NF-21); never with a token.
func (a *ImageRepos) audit(r *http.Request, msg, repo string, kv ...any) {
	args := append([]any{logKeyAudit, true, logKeyUser, username(r), "imageRepository", repo}, kv...)
	a.log.Info(msg, args...)
}

func repoRegistry(repo *idev1alpha1.ImageRepository) string {
	reg, err := gitprovider.Registry(repo.Spec.Provider, repo.Spec.URL)
	if err != nil {
		return ""
	}
	return reg
}

func registryHost(reg string) string {
	host, _, _ := strings.Cut(reg, "/")
	return host
}

func (a *ImageRepos) repoResponse(repo *idev1alpha1.ImageRepository, templates []idev1alpha1.WorkspaceTemplate) RepoResponse {
	resp := RepoResponse{
		Name: repo.Name, Provider: string(repo.Spec.Provider), URL: repo.Spec.URL, Branch: repo.Spec.Branch,
		Registry: repoRegistry(repo), WorkflowPath: gitprovider.WorkflowPath(repo.Spec.Provider),
		PullCredentials: repo.Spec.PullSecretRef != nil, Templates: []string{},
		CreatedAt: repo.CreationTimestamp.UTC(),
	}
	for _, t := range templates {
		if t.Spec.ImageRepository == repo.Name {
			resp.Templates = append(resp.Templates, t.Name)
		}
	}
	slices.Sort(resp.Templates)
	return resp
}

func (a *ImageRepos) list(w http.ResponseWriter, r *http.Request) {
	repos, err := a.store.ListImageRepositories(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the image repositories", err)
		return
	}
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the templates", err)
		return
	}
	out := make([]RepoResponse, 0, len(repos))
	for i := range repos {
		out = append(out, a.repoResponse(&repos[i], templates))
	}
	slices.SortFunc(out, func(x, y RepoResponse) int { return strings.Compare(x.Name, y.Name) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

// repo reads the image repository named in the path; it writes the error response itself.
func (a *ImageRepos) repo(w http.ResponseWriter, r *http.Request) (*idev1alpha1.ImageRepository, bool) {
	name := r.PathValue("repo")
	repo, err := a.store.GetImageRepository(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no image repository named "+name)
		return nil, false
	case err != nil:
		httpx.WriteKubeError(w, a.log, "reading the image repository "+name, err)
		return nil, false
	}
	return repo.DeepCopy(), true
}

// provider returns the client of a linked repository with its stored token.
func (a *ImageRepos) provider(ctx context.Context, repo *idev1alpha1.ImageRepository) (gitprovider.Provider, error) {
	token, err := a.store.ImageRepoToken(ctx, repo.Name)
	if errors.Is(err, k8s.ErrNotFound) {
		return nil, &gitprovider.Error{Kind: gitprovider.KindUnauthorized,
			Message: "the token of the image repository " + repo.Name + " is missing; enter a new token"}
	}
	if err != nil {
		return nil, err
	}
	return a.newProvider(a.providerConfig(repo, token))
}

// get returns a repository with a live access check.
func (a *ImageRepos) get(w http.ResponseWriter, r *http.Request) {
	repo, ok := a.repo(w, r)
	if !ok {
		return
	}
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the templates", err)
		return
	}
	resp := a.repoResponse(repo, templates)
	access := AccessResponse{OK: true}
	p, err := a.provider(r.Context(), repo)
	if err == nil {
		var info gitprovider.Info
		if info, err = p.Check(r.Context()); err == nil {
			access = AccessResponse{OK: true, DefaultBranch: info.DefaultBranch, Empty: info.Empty, Private: info.Private}
		}
	}
	if err != nil {
		access = accessError(err)
	}
	resp.Access = &access
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func accessError(err error) AccessResponse {
	if e, ok := errors.AsType[*gitprovider.Error](err); ok {
		return AccessResponse{Error: e.Message, Details: e.Detail, Permission: e.Permission}
	}
	return AccessResponse{Error: "the access check failed", Details: err.Error()}
}

// validateLink checks the fields of a new link; it trims them in place.
func validateLink(req *RepoRequest) error {
	req.Name, req.URL = strings.TrimSpace(req.Name), strings.TrimSpace(req.URL)
	if err := naming.ValidateImageRepositoryName(req.Name); err != nil {
		return invalidf("%s", strings.TrimPrefix(err.Error(), naming.ErrInvalidName.Error()+": "))
	}
	provider := idev1alpha1.GitProvider(req.Provider)
	if provider != idev1alpha1.ProviderGitHub && provider != idev1alpha1.ProviderGitea {
		return invalidf(`the provider must be "github" or "gitea"`)
	}
	if _, err := gitprovider.ParseURL(req.URL); err != nil || len(req.URL) > maxRepoURLLength {
		return invalidf("the URL must be https://<host>/<owner>/<repository>, without .git")
	}
	if provider == idev1alpha1.ProviderGitHub && !strings.HasPrefix(req.URL, "https://github.com/") {
		return invalidf("a GitHub repository must be on https://github.com/")
	}
	if req.Branch == nil || strings.TrimSpace(*req.Branch) == "" {
		req.Branch = new("main")
	}
	if req.Token == nil {
		return invalidf("the token is required")
	}
	if provider == idev1alpha1.ProviderGitea && (req.RegistryUser == nil || req.RegistryToken == nil) {
		return invalidf("a Gitea repository needs a registry user and token, with which its workflow pushes the images")
	}
	return validateSecrets(provider, req)
}

// validateSecrets checks the branch and the credentials of a link or a change.
func validateSecrets(provider idev1alpha1.GitProvider, req *RepoRequest) error {
	if req.Branch != nil {
		b := strings.TrimSpace(*req.Branch)
		if len(b) > maxBranchLength || !branchRE.MatchString(b) || strings.Contains(b, "..") ||
			strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") {
			return invalidf("the branch must be a plain branch name, e.g. main")
		}
		req.Branch = &b
	}
	for _, f := range []struct {
		name  string
		value *string
		max   int
	}{
		{"token", req.Token, maxTokenLength}, {"registry user", req.RegistryUser, maxUserLength},
		{"registry token", req.RegistryToken, maxTokenLength}, {"pull user", req.PullUser, maxUserLength},
		{"pull token", req.PullToken, maxTokenLength},
	} {
		if f.value == nil {
			continue
		}
		*f.value = strings.TrimSpace(*f.value)
		if *f.value == "" || len(*f.value) > f.max || strings.ContainsAny(*f.value, " \t\r\n") {
			return invalidf("the %s must have 1-%d characters without spaces", f.name, f.max)
		}
	}
	if provider == idev1alpha1.ProviderGitHub && (req.RegistryUser != nil || req.RegistryToken != nil) {
		return invalidf("a GitHub repository needs no registry token: its workflow pushes with GITHUB_TOKEN")
	}
	if (req.RegistryUser == nil) != (req.RegistryToken == nil) {
		return invalidf("set the registry user and the registry token together")
	}
	if (req.PullUser == nil) != (req.PullToken == nil) {
		return invalidf("set the pull user and the pull token together")
	}
	if req.RemovePullCredentials && req.PullUser != nil {
		return invalidf("either set or remove the pull credentials")
	}
	return nil
}

// link links a repository: check, Gitea secrets, bootstrap, resource and Secrets (FP11-F-02,
// FP11-F-03).
func (a *ImageRepos) link(w http.ResponseWriter, r *http.Request) {
	var req RepoRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	what := "linking the image repository " + req.Name
	if err := validateLink(&req); err != nil {
		a.writeError(w, what, err)
		return
	}
	if _, err := a.store.GetImageRepository(r.Context(), req.Name); err == nil {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the name "+req.Name+" is taken by another image repository")
		return
	} else if !errors.Is(err, k8s.ErrNotFound) {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	repo := &idev1alpha1.ImageRepository{
		Name: req.Name,
		Spec: idev1alpha1.ImageRepositorySpec{
			Provider: idev1alpha1.GitProvider(req.Provider), URL: req.URL, Branch: *req.Branch,
			TokenSecretRef: idev1alpha1.SecretReference{Name: naming.ImageRepoTokenSecretName(req.Name)},
		},
	}
	setPullSecretRef(repo, &req)
	p, err := a.newProvider(a.providerConfig(repo, *req.Token))
	if err != nil {
		a.writeError(w, what, invalidf("%s", err.Error()))
		return
	}
	info, err := p.Check(r.Context())
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	resp := a.repoResponse(repo, nil)
	resp.Access = &AccessResponse{OK: true, DefaultBranch: info.DefaultBranch, Empty: info.Empty, Private: info.Private}
	if req.DryRun {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}

	if err := a.setRegistrySecrets(r.Context(), p, &req); err != nil {
		a.writeError(w, what, err)
		return
	}
	if resp.Bootstrap, err = a.bootstrap(r, p, repo); err != nil {
		a.writeError(w, what, err)
		return
	}
	if err := a.store.CreateImageRepository(r.Context(), repo); err != nil {
		if apierrors.IsAlreadyExists(err) {
			httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the name "+req.Name+" is taken by another image repository")
			return
		}
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if err := a.storeSecrets(r.Context(), repo, &req); err != nil {
		// Without its token the link is useless: take it back.
		if derr := a.store.DeleteImageRepository(r.Context(), repo); derr != nil {
			a.log.Error("Could not remove an incomplete image repository", "imageRepository", repo.Name, "error", derr)
		}
		httpx.WriteKubeError(w, a.log, "storing the tokens of the image repository "+repo.Name, err)
		return
	}
	resp.CreatedAt = repo.CreationTimestamp.UTC()
	a.audit(r, "Image repository linked", repo.Name, "provider", repo.Spec.Provider, "url", repo.Spec.URL,
		"branch", repo.Spec.Branch, "pullCredentials", repo.Spec.PullSecretRef != nil, "bootstrap", bootstrapSummary(resp.Bootstrap))
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

// setRegistrySecrets sets the push credentials of a Gitea workflow, if given (FP11-F-03).
func (a *ImageRepos) setRegistrySecrets(ctx context.Context, p gitprovider.Provider, req *RepoRequest) error {
	if req.RegistryUser == nil {
		return nil
	}
	if err := p.SetSecret(ctx, imagedef.SecretRegistryUser, *req.RegistryUser); err != nil {
		return err
	}
	return p.SetSecret(ctx, imagedef.SecretRegistryToken, *req.RegistryToken)
}

// storeSecrets writes the token and the pull credentials of a request, if given.
func (a *ImageRepos) storeSecrets(ctx context.Context, repo *idev1alpha1.ImageRepository, req *RepoRequest) error {
	if req.Token != nil {
		if err := a.store.SetImageRepoToken(ctx, repo, *req.Token); err != nil {
			return err
		}
	}
	switch {
	case req.PullUser != nil:
		return a.store.SetImageRepoPullSecret(ctx, repo, registryHost(repoRegistry(repo)), *req.PullUser, *req.PullToken)
	case req.RemovePullCredentials:
		return a.store.DeleteImageRepoPullSecret(ctx, repo.Name)
	}
	return nil
}

// bootstrap commits the build workflow and the README where they are missing or outdated
// (FP11-F-03).
func (a *ImageRepos) bootstrap(r *http.Request, p gitprovider.Provider, repo *idev1alpha1.ImageRepository) ([]BootstrapResult, error) {
	files, err := imagedef.BootstrapFiles(imagedef.Repo{Provider: repo.Spec.Provider, Branch: repo.Spec.Branch, Registry: repoRegistry(repo)})
	if err != nil {
		return nil, err
	}
	out := make([]BootstrapResult, 0, len(files))
	for _, f := range files {
		current, err := p.GetFile(r.Context(), f.Path)
		switch {
		case gitprovider.KindOf(err) == gitprovider.KindNotFound:
			current = gitprovider.File{}
		case err != nil:
			return out, err
		case bytes.Equal(current.Content, f.Content):
			out = append(out, BootstrapResult{Path: f.Path, Action: actionUnchanged})
			continue
		}
		action, verb := actionCreated, "Add"
		if current.SHA != "" {
			action, verb = actionUpdated, "Update"
		}
		c, err := p.PutFile(r.Context(), f.Path, f.Content, current.SHA, fmt.Sprintf("%s %s (ide-workspaces, by %s)", verb, f.Path, username(r)))
		if err != nil {
			return out, err
		}
		out = append(out, BootstrapResult{Path: f.Path, Action: action, Commit: c.SHA, URL: c.URL})
	}
	return out, nil
}

func bootstrapSummary(results []BootstrapResult) string {
	parts := make([]string, 0, len(results))
	for _, b := range results {
		parts = append(parts, b.Path+" "+b.Action)
	}
	return strings.Join(parts, ", ")
}

// update changes the branch, rotates tokens or sets the pull credentials of a repository.
func (a *ImageRepos) update(w http.ResponseWriter, r *http.Request) {
	var req RepoRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	repo, ok := a.repo(w, r)
	if !ok {
		return
	}
	what := "changing the image repository " + repo.Name
	if req.Name != "" && req.Name != repo.Name || req.Provider != "" && req.Provider != string(repo.Spec.Provider) ||
		req.URL != "" && req.URL != repo.Spec.URL {
		a.writeError(w, what, invalidf("name, provider and URL cannot change; link the repository anew instead"))
		return
	}
	if err := validateSecrets(repo.Spec.Provider, &req); err != nil {
		a.writeError(w, what, err)
		return
	}
	branchChanged := req.Branch != nil && *req.Branch != repo.Spec.Branch
	if branchChanged {
		repo.Spec.Branch = *req.Branch
	}
	token, err := a.requestToken(r, repo, &req)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	p, err := a.newProvider(a.providerConfig(repo, token))
	if err != nil {
		a.writeError(w, what, invalidf("%s", err.Error()))
		return
	}
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the templates", err)
		return
	}
	resp := a.repoResponse(repo, templates)
	if branchChanged || req.Token != nil || req.RegistryUser != nil || req.DryRun {
		info, err := p.Check(r.Context())
		if err != nil {
			a.writeError(w, what, err)
			return
		}
		resp.Access = &AccessResponse{OK: true, DefaultBranch: info.DefaultBranch, Empty: info.Empty, Private: info.Private}
	}
	if req.DryRun {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	if err := a.setRegistrySecrets(r.Context(), p, &req); err != nil {
		a.writeError(w, what, err)
		return
	}
	if branchChanged {
		if resp.Bootstrap, err = a.bootstrap(r, p, repo); err != nil {
			a.writeError(w, what, err)
			return
		}
	}
	setPullSecretRef(repo, &req)
	if err := a.store.UpdateImageRepository(r.Context(), repo); err != nil {
		if apierrors.IsConflict(err) {
			httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the image repository changed in the meantime; reload and try again")
			return
		}
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if err := a.storeSecrets(r.Context(), repo, &req); err != nil {
		httpx.WriteKubeError(w, a.log, "storing the tokens of the image repository "+repo.Name, err)
		return
	}
	a.runs.forget(repo.Name)
	a.audit(r, "Image repository changed", repo.Name, "branch", repo.Spec.Branch, "tokenRotated", req.Token != nil,
		"registryTokenRotated", req.RegistryToken != nil, "pullCredentials", repo.Spec.PullSecretRef != nil,
		"bootstrap", bootstrapSummary(resp.Bootstrap))
	resp.PullCredentials = repo.Spec.PullSecretRef != nil
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// requestToken returns the new token of a change, or the stored one; a missing stored token
// is empty, so that the access check reports it.
func (a *ImageRepos) requestToken(r *http.Request, repo *idev1alpha1.ImageRepository, req *RepoRequest) (string, error) {
	if req.Token != nil {
		return *req.Token, nil
	}
	token, err := a.store.ImageRepoToken(r.Context(), repo.Name)
	if errors.Is(err, k8s.ErrNotFound) {
		return "", nil
	}
	return token, err
}

// setPullSecretRef points the resource at the pull Secret when a change sets or removes it.
func setPullSecretRef(repo *idev1alpha1.ImageRepository, req *RepoRequest) {
	switch {
	case req.PullUser != nil:
		repo.Spec.PullSecretRef = &idev1alpha1.SecretReference{Name: naming.ImageRepoPullSecretName(repo.Name)}
	case req.RemovePullCredentials:
		repo.Spec.PullSecretRef = nil
	}
}

// unlink removes a repository that no template uses, with its Secrets; the Git repository and
// its images stay (FP11-F-08).
func (a *ImageRepos) unlink(w http.ResponseWriter, r *http.Request) {
	repo, ok := a.repo(w, r)
	if !ok {
		return
	}
	what := "unlinking the image repository " + repo.Name
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if used := a.repoResponse(repo, templates).Templates; len(used) > 0 {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, fmt.Sprintf(
			"the templates %s use images of %s; change them first", strings.Join(used, ", "), repo.Name))
		return
	}
	if err := a.store.DeleteImageRepository(r.Context(), repo); err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	a.runs.forget(repo.Name)
	a.audit(r, "Image repository unlinked", repo.Name, "url", repo.Spec.URL)
	w.WriteHeader(http.StatusNoContent)
}

// writeError answers refused values, conflicts and provider errors (FP11-F-09, NF-10).
func (a *ImageRepos) writeError(w http.ResponseWriter, what string, err error) {
	var invalid invalidError
	var conflict conflictError
	var missing notFoundError
	switch {
	case errors.As(err, &missing):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, missing.msg)
	case errors.As(err, &invalid):
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, invalid.msg)
	case errors.As(err, &conflict):
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, conflict.msg)
	default:
		if e, ok := errors.AsType[*gitprovider.Error](err); ok {
			a.writeProviderError(w, what, e)
			return
		}
		httpx.WriteKubeError(w, a.log, what, err)
	}
}

// writeProviderError maps a provider or registry error to a status. The provider's own 401 and
// 403 become 422: they concern the stored token, not the session of the signed-in user.
func (a *ImageRepos) writeProviderError(w http.ResponseWriter, what string, e *gitprovider.Error) {
	status, code := http.StatusBadGateway, httpx.CodeUpstream
	switch e.Kind {
	case gitprovider.KindNotFound:
		status, code = http.StatusNotFound, httpx.CodeNotFound
	case gitprovider.KindConflict:
		status, code = http.StatusConflict, httpx.CodeConflict
	case gitprovider.KindUnauthorized, gitprovider.KindForbidden, gitprovider.KindInvalid, gitprovider.KindUnsupported:
		status, code = http.StatusUnprocessableEntity, httpx.CodeInvalid
	case gitprovider.KindRateLimited:
		status, code = http.StatusTooManyRequests, httpx.CodeRateLimited
		if e.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(e.RetryAfter.Seconds())))
		}
	default:
		a.log.Warn("A provider or registry failed", "action", what, "status", e.Status, "error", e.Message, "details", e.Detail)
	}
	httpx.WriteJSON(w, status, httpx.ErrorResponse{Error: e.Message, Code: code, Details: e.Detail})
}

// runsCache keeps the workflow runs of a repository for a few seconds per replica (ADR-0019).
type runsCache struct {
	mu      sync.Mutex
	entries map[string]runsEntry
}

type runsEntry struct {
	at   time.Time
	runs []gitprovider.Run
}

func (c *runsCache) get(ctx context.Context, repo *idev1alpha1.ImageRepository, p gitprovider.Provider) ([]gitprovider.Run, error) {
	key := repo.Name + "\x00" + repo.Spec.Branch
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Since(e.at) < runsCacheTTL {
		return e.runs, nil
	}
	runs, err := p.Runs(ctx, gitprovider.WorkflowFile, runsLimit)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.entries[key] = runsEntry{at: time.Now(), runs: runs}
	c.mu.Unlock()
	return runs, nil
}

func (c *runsCache) forget(repo string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if strings.HasPrefix(k, repo+"\x00") {
			delete(c.entries, k)
		}
	}
}
