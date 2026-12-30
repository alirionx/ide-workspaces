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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
	"github.com/alirionx/ide-workspaces/internal/webui/registry"
)

// maxBuilds is the number of builds shown per image (FP11-F-05).
const maxBuilds = 10

// ImageRequest is the body of POST and PUT on images (FP11-F-04). An empty image means the
// default base image; PUT needs the blob SHA of the version it changes.
type ImageRequest struct {
	Name        string             `json:"name"`
	Image       string             `json:"image"`
	Features    []imagedef.Feature `json:"features"`
	Version     string             `json:"version"`
	Description string             `json:"description"`
	// Extensions and Settings are VS Code's (FP16-F-01); leaving them out removes them.
	Extensions []string        `json:"extensions"`
	Settings   json.RawMessage `json:"settings"`
	// Tools are the command-line tools (FP19-F-01); leaving them out removes them.
	Tools  []imagedef.Tool `json:"tools"`
	SHA    string          `json:"sha"`
	DryRun bool            `json:"dryRun"`
}

// ImageSummary is an image in the list.
type ImageSummary struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Image       string `json:"image,omitempty"`
	Features    int    `json:"features"`
	// Reference is <registry>/<name>, without tag.
	Reference string `json:"reference"`
	// Error tells why the definition cannot be read, e.g. a file edited by hand.
	Error     string         `json:"error,omitempty"`
	LastBuild *BuildResponse `json:"lastBuild,omitempty"`
}

// ImagesResponse lists the images of a repository with the defaults of new ones.
type ImagesResponse struct {
	Images           []ImageSummary `json:"images"`
	Registry         string         `json:"registry"`
	DefaultBaseImage string         `json:"defaultBaseImage"`
}

// ImageResponse is an image definition with its blob SHA (FP11-F-04).
type ImageResponse struct {
	Name        string             `json:"name"`
	Image       string             `json:"image"`
	Features    []imagedef.Feature `json:"features"`
	Version     string             `json:"version"`
	Description string             `json:"description"`
	Extensions  []string           `json:"extensions"`
	Settings    json.RawMessage    `json:"settings"`
	Tools       []imagedef.Tool    `json:"tools"`
	Reference   string             `json:"reference"`
	Path        string             `json:"path"`
	SHA         string             `json:"sha,omitempty"`
	// Content is the devcontainer.json as committed, or as it would be (dry run).
	Content string `json:"content"`
	// Previous is the committed content before a change (dry run of PUT), for the diff preview.
	Previous string `json:"previous,omitempty"`
	Commit   string `json:"commit,omitempty"`
	URL      string `json:"url,omitempty"`
	// UncheckedExtensions could not be checked, because Open VSX did not answer (FP16-F-04).
	UncheckedExtensions []string `json:"uncheckedExtensions,omitempty"`
	// Bootstrap lists the platform's files that saving brought up to date first (FP16-F-09).
	Bootstrap []BootstrapResult `json:"bootstrap,omitempty"`
}

// BuildResponse is a workflow run that built an image (FP11-F-05).
type BuildResponse struct {
	ID      int64     `json:"id"`
	Number  int64     `json:"number"`
	State   string    `json:"state"`
	Event   string    `json:"event"`
	Title   string    `json:"title"`
	Commit  string    `json:"commit"`
	URL     string    `json:"url"`
	Created time.Time `json:"created,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
}

// BuildsResponse lists the recent builds of an image; Running tells the SPA to poll (ADR-0019).
type BuildsResponse struct {
	Builds  []BuildResponse `json:"builds"`
	Running bool            `json:"running"`
}

// DigestResponse is the pinned reference of a built version (FP11-F-06).
type DigestResponse struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
	// Image is <registry>/<name>:<version>@sha256:…, ready for a template.
	Image string `json:"image"`
	// ImageRepository is the repository a template using the image must name.
	ImageRepository string `json:"imageRepository"`
}

// imageTarget is the repository, its client and the image named in the path.
type imageTarget struct {
	repo     *idev1alpha1.ImageRepository
	provider gitprovider.Provider
	registry string
	name     string
}

// target reads the repository and opens its provider; with image, it also checks the image name
// of the path. It writes the error response itself.
func (a *ImageRepos) target(w http.ResponseWriter, r *http.Request, withImage bool) (imageTarget, bool) {
	repo, ok := a.repo(w, r)
	if !ok {
		return imageTarget{}, false
	}
	t := imageTarget{repo: repo, registry: repoRegistry(repo)}
	if withImage {
		t.name = r.PathValue("image")
		if imagedef.ValidateName(t.name) != nil {
			httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no image named "+t.name)
			return imageTarget{}, false
		}
	}
	p, err := a.provider(r.Context(), repo)
	if err != nil {
		a.writeError(w, "opening the image repository "+repo.Name, err)
		return imageTarget{}, false
	}
	t.provider = p
	return t, true
}

func buildResponse(run gitprovider.Run) BuildResponse {
	return BuildResponse{ID: run.ID, Number: run.Number, State: string(run.State), Event: run.Event, Title: run.Title,
		Commit: run.Commit, URL: run.URL, Created: run.Created, Updated: run.Updated}
}

// buildsOf attributes runs to an image: pushes of a commit that changed its directory, and
// manual runs titled "Rebuild <name>" by the workflow's run-name.
func buildsOf(name string, commits []gitprovider.Commit, runs []gitprovider.Run) []BuildResponse {
	shas := map[string]bool{}
	for _, c := range commits {
		shas[c.SHA] = true
	}
	out := []BuildResponse{}
	for _, run := range runs {
		if (run.Event == "push" && shas[run.Commit]) || (run.Event == "workflow_dispatch" && run.Title == "Rebuild "+name) {
			out = append(out, buildResponse(run))
		}
		if len(out) == maxBuilds {
			break
		}
	}
	return out
}

// imageBuilds reads the commits of an image and the cached runs of the repository.
func (a *ImageRepos) imageBuilds(r *http.Request, t imageTarget, name string) ([]BuildResponse, error) {
	runs, err := a.runs.get(r.Context(), t.repo, t.provider)
	if gitprovider.KindOf(err) == gitprovider.KindNotFound {
		return []BuildResponse{}, nil // no workflow yet
	}
	if err != nil {
		return nil, err
	}
	commits, err := t.provider.Commits(r.Context(), imagedef.ImagesDir+"/"+name, commitsLimit)
	if err != nil {
		return nil, err
	}
	return buildsOf(name, commits, runs), nil
}

func (a *ImageRepos) listImages(w http.ResponseWriter, r *http.Request) {
	t, ok := a.target(w, r, false)
	if !ok {
		return
	}
	what := "listing the images of " + t.repo.Name
	resp := ImagesResponse{Images: []ImageSummary{}, Registry: t.registry, DefaultBaseImage: a.baseImage}
	entries, err := t.provider.ListDir(r.Context(), imagedef.ImagesDir)
	if gitprovider.KindOf(err) == gitprovider.KindNotFound {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	for _, e := range entries {
		if e.Type != "dir" || imagedef.ValidateName(e.Name) != nil {
			continue
		}
		s := ImageSummary{Name: e.Name, Reference: t.registry + "/" + e.Name}
		f, err := t.provider.GetFile(r.Context(), imagedef.Path(e.Name))
		switch {
		case gitprovider.KindOf(err) == gitprovider.KindNotFound:
			continue // not an image directory
		case err != nil:
			a.writeError(w, what, err)
			return
		}
		if d, err := imagedef.Parse(e.Name, f.Content); err != nil {
			s.Error = err.Error()
		} else {
			s.Version, s.Description, s.Image, s.Features = d.Version, d.Description, d.Image, len(d.Features)
		}
		builds, err := a.imageBuilds(r, t, e.Name)
		if err != nil {
			a.writeError(w, what, err)
			return
		}
		if len(builds) > 0 {
			s.LastBuild = &builds[0]
		}
		resp.Images = append(resp.Images, s)
	}
	slices.SortFunc(resp.Images, func(x, y ImageSummary) int { return strings.Compare(x.Name, y.Name) })
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// definition builds and checks a definition from a request.
func (a *ImageRepos) definition(name string, req *ImageRequest) (imagedef.Definition, error) {
	d := imagedef.Definition{
		Name: name, Image: strings.TrimSpace(req.Image), Features: req.Features,
		Version: strings.TrimSpace(req.Version), Description: strings.TrimSpace(req.Description),
		Extensions: make([]string, 0, len(req.Extensions)), Settings: req.Settings, Tools: req.Tools,
	}
	for _, e := range req.Extensions {
		d.Extensions = append(d.Extensions, strings.TrimSpace(e))
	}
	if d.Image == "" {
		d.Image = a.baseImage
	}
	if d.Features == nil {
		d.Features = []imagedef.Feature{}
	}
	if err := d.Validate(); err != nil {
		return d, invalidf("%s", strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	if err := imagedef.UnlistedTools(d.Tools); err != nil {
		return d, invalidf("%s", err.Error())
	}
	if len(d.Image) > maxImageLength || !imageRE.MatchString(d.Image) {
		return d, invalidf("the base image %q is not an image reference, e.g. ghcr.io/org/devbox:1.2.0", d.Image)
	}
	return d, nil
}

func (a *ImageRepos) imageResponse(t imageTarget, d imagedef.Definition, content []byte, sha string) ImageResponse {
	features := d.Features
	if features == nil {
		features = []imagedef.Feature{}
	}
	extensions := d.Extensions
	if extensions == nil {
		extensions = []string{}
	}
	tools := d.Tools
	if tools == nil {
		tools = []imagedef.Tool{}
	}
	settings, err := d.EditorSettings()
	if err != nil {
		settings = d.Settings // edited by hand; saving it again names the error
	}
	if settings == nil {
		settings = json.RawMessage("{}")
	}
	return ImageResponse{
		Name: d.Name, Image: d.Image, Features: features, Version: d.Version, Description: d.Description,
		Extensions: extensions, Settings: settings, Tools: tools,
		Reference: t.registry + "/" + d.Name, Path: imagedef.Path(d.Name), SHA: sha, Content: string(content),
	}
}

// refreshWorkflow brings the build workflow and the README up to date before an image is saved, so
// that no old workflow builds it, e.g. without its extensions (FP16-F-09). It returns the files it
// changed; their commits start no build, as the workflow runs on changed images only.
func (a *ImageRepos) refreshWorkflow(r *http.Request, t imageTarget) ([]BootstrapResult, error) {
	results, err := a.bootstrap(r, t.provider, t.repo)
	changed := slices.DeleteFunc(results, func(b BootstrapResult) bool { return b.Action == actionUnchanged })
	if len(changed) > 0 {
		a.audit(r, "Image build workflow updated", t.repo.Name, "bootstrap", bootstrapSummary(changed))
	}
	return changed, err
}

// createImage commits a new image (FP11-F-04); a dry run returns the file without committing.
func (a *ImageRepos) createImage(w http.ResponseWriter, r *http.Request) {
	var req ImageRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	t, ok := a.target(w, r, false)
	if !ok {
		return
	}
	name := strings.TrimSpace(req.Name)
	what := "creating the image " + name
	d, err := a.definition(name, &req)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	content, err := d.Render()
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	_, err = t.provider.GetFile(r.Context(), imagedef.Path(name))
	switch {
	case err == nil:
		a.writeError(w, what, conflictError{msg: "the image " + name + " exists already"})
		return
	case gitprovider.KindOf(err) != gitprovider.KindNotFound:
		a.writeError(w, what, err)
		return
	}
	resp := a.imageResponse(t, d, content, "")
	if resp.UncheckedExtensions, err = a.checkExtensions(r.Context(), d.Extensions); err != nil {
		a.writeError(w, what, err)
		return
	}
	if req.DryRun {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	if resp.Bootstrap, err = a.refreshWorkflow(r, t); err != nil {
		a.writeError(w, what, err)
		return
	}
	c, err := t.provider.PutFile(r.Context(), imagedef.Path(name), content, "",
		fmt.Sprintf("Create image %s %s (by %s)", name, d.Version, username(r)))
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	resp.SHA, resp.Commit, resp.URL = c.FileSHA, c.SHA, c.URL
	a.runs.forget(t.repo.Name)
	a.audit(r, "Image created", t.repo.Name, "image", name, "version", d.Version, "extensions", d.Extensions,
		"tools", toolNames(d.Tools), "commit", c.SHA)
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

// readImage reads and parses the image of the path; it writes the error response itself.
func (a *ImageRepos) readImage(w http.ResponseWriter, r *http.Request, t imageTarget, what string) (gitprovider.File, imagedef.Definition, bool) {
	f, err := t.provider.GetFile(r.Context(), imagedef.Path(t.name))
	if gitprovider.KindOf(err) == gitprovider.KindNotFound {
		a.writeError(w, what, notFoundError{msg: "there is no image named " + t.name + " in " + t.repo.Name})
		return f, imagedef.Definition{}, false
	}
	if err != nil {
		a.writeError(w, what, err)
		return f, imagedef.Definition{}, false
	}
	d, err := imagedef.Parse(t.name, f.Content)
	if err != nil {
		a.writeError(w, what, invalidf("%s", err.Error()))
		return f, d, false
	}
	return f, d, true
}

func (a *ImageRepos) getImage(w http.ResponseWriter, r *http.Request) {
	t, ok := a.target(w, r, true)
	if !ok {
		return
	}
	f, d, ok := a.readImage(w, r, t, "reading the image "+t.name)
	if !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a.imageResponse(t, d, f.Content, f.SHA))
}

// saveImage commits a changed image; the version must rise and the blob SHA must be the one the
// change started from (FP11-F-04).
func (a *ImageRepos) saveImage(w http.ResponseWriter, r *http.Request) {
	var req ImageRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	t, ok := a.target(w, r, true)
	if !ok {
		return
	}
	what := "saving the image " + t.name
	if req.SHA == "" {
		a.writeError(w, what, invalidf("sha is required: the blob SHA of the version the change starts from"))
		return
	}
	changes, err := a.definition(t.name, &req)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	f, current, ok := a.readImage(w, r, t, what)
	if !ok {
		return
	}
	if f.SHA != req.SHA {
		a.writeError(w, what, conflictError{msg: "the image " + t.name + " changed in Git in the meantime; reload it and save again"})
		return
	}
	if imagedef.CompareVersions(changes.Version, current.Version) <= 0 {
		a.writeError(w, what, invalidf("raise the version above %s: a version is built once, so its tag never changes", current.Version))
		return
	}
	d := current.WithChanges(changes)
	content, err := d.Render()
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	resp := a.imageResponse(t, d, content, f.SHA)
	if resp.UncheckedExtensions, err = a.checkExtensions(r.Context(), d.Extensions); err != nil {
		a.writeError(w, what, err)
		return
	}
	if req.DryRun {
		resp.Previous = string(f.Content)
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	if resp.Bootstrap, err = a.refreshWorkflow(r, t); err != nil {
		a.writeError(w, what, err)
		return
	}
	c, err := t.provider.PutFile(r.Context(), imagedef.Path(t.name), content, f.SHA,
		fmt.Sprintf("Update image %s to %s (by %s)", t.name, d.Version, username(r)))
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	resp.SHA, resp.Commit, resp.URL = c.FileSHA, c.SHA, c.URL
	a.runs.forget(t.repo.Name)
	a.audit(r, "Image saved", t.repo.Name, "image", t.name, "version", d.Version, "previousVersion", current.Version,
		"extensions", d.Extensions, "tools", toolNames(d.Tools), "commit", c.SHA)
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// deleteImage commits the deletion of an image; built images stay in the registry (FP11-F-04).
func (a *ImageRepos) deleteImage(w http.ResponseWriter, r *http.Request) {
	t, ok := a.target(w, r, true)
	if !ok {
		return
	}
	what := "deleting the image " + t.name
	sha := r.URL.Query().Get("sha")
	if sha == "" {
		a.writeError(w, what, invalidf("sha is required: the blob SHA of the version to delete"))
		return
	}
	c, err := t.provider.DeleteFile(r.Context(), imagedef.Path(t.name), sha, fmt.Sprintf("Delete image %s (by %s)", t.name, username(r)))
	if gitprovider.KindOf(err) == gitprovider.KindNotFound {
		err = notFoundError{msg: "there is no image named " + t.name + " in " + t.repo.Name}
	}
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	a.audit(r, "Image deleted", t.repo.Name, "image", t.name, "commit", c.SHA)
	w.WriteHeader(http.StatusNoContent)
}

func (a *ImageRepos) builds(w http.ResponseWriter, r *http.Request) {
	t, ok := a.target(w, r, true)
	if !ok {
		return
	}
	builds, err := a.imageBuilds(r, t, t.name)
	if err != nil {
		a.writeError(w, "listing the builds of "+t.name, err)
		return
	}
	resp := BuildsResponse{Builds: builds}
	for _, b := range builds {
		if !gitprovider.RunState(b.State).Done() {
			resp.Running = true
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// rebuild starts the workflow for one image (FP11-F-05).
func (a *ImageRepos) rebuild(w http.ResponseWriter, r *http.Request) {
	t, ok := a.target(w, r, true)
	if !ok {
		return
	}
	what := "starting a build of " + t.name
	if _, _, ok := a.readImage(w, r, t, what); !ok {
		return
	}
	d, err := t.provider.Dispatch(r.Context(), gitprovider.WorkflowFile, map[string]string{"image": t.name})
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	a.runs.forget(t.repo.Name)
	a.audit(r, "Image rebuild started", t.repo.Name, "image", t.name, "run", d.RunID)
	httpx.WriteJSON(w, http.StatusAccepted, d)
}

// digest resolves a built version to a pinned reference, with the pull credentials if set
// (FP11-F-06, FP11-F-07).
func (a *ImageRepos) digest(w http.ResponseWriter, r *http.Request) {
	repo, ok := a.repo(w, r)
	if !ok {
		return
	}
	name := r.PathValue("image")
	what := "resolving the digest of " + name
	version := r.URL.Query().Get("version")
	if imagedef.ValidateName(name) != nil {
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no image named "+name)
		return
	}
	if imagedef.CompareVersions(version, "0.0.0") < 0 {
		a.writeError(w, what, invalidf("version must be a semantic version, e.g. ?version=1.0.0"))
		return
	}
	reg := repoRegistry(repo)
	var creds *registry.Credentials
	if repo.Spec.PullSecretRef != nil {
		user, pass, err := a.store.ImageRepoPullCredentials(r.Context(), repo.Name, registryHost(reg))
		switch {
		case err == nil:
			creds = &registry.Credentials{Username: user, Password: pass}
		case !errors.Is(err, k8s.ErrNotFound):
			httpx.WriteKubeError(w, a.log, what, err)
			return
		}
	}
	ref := reg + "/" + name + ":" + version
	digest, err := a.digests.Digest(r.Context(), ref, creds)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, DigestResponse{Version: version, Digest: digest, Image: ref + "@" + digest, ImageRepository: repo.Name})
}

// toolNames are the tools for the log.
func toolNames(tools []imagedef.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return names
}

// tools returns the list of command-line tools for the image dialog (FP19-F-08).
func (a *ImageRepos) tools(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, imagedef.Tools().Tools)
}
