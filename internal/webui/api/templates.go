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
	"regexp"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Limits of a template, as in the CRD (api/v1alpha1/workspacetemplate_types.go).
const (
	maxDisplayNameLength = 100
	maxDescriptionLength = 1000
	maxImageLength       = 512
	maxEnvVars           = 64
	maxEnvNameLength     = 128
	maxEnvValueLength    = 4096
)

// managedByHelm is the value of app.kubernetes.io/managed-by on the templates of the chart.
const managedByHelm = "Helm"

var (
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// imageRE accepts [registry[:port]/]path[:tag][@sha256:digest]; the path is lowercase.
	imageRE = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*(:[0-9]+)?/)?` +
		`[a-z0-9]+([._-]+[a-z0-9]+)*(/[a-z0-9]+([._-]+[a-z0-9]+)*)*` +
		`(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[a-f0-9]{64})?$`)
)

// EnvVar is an environment variable of a template.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// AdminTemplateResponse is a template as the template administration shows it (FP8-F-07).
type AdminTemplateResponse struct {
	TemplateResponse
	Env []EnvVar `json:"env"`
	// ImageRepository names the image repository whose pull credentials the image needs (FP11-F-06).
	ImageRepository string `json:"imageRepository,omitempty"`
	// ManagedByHelm marks a template of the chart's values: read-only here (FP8-F-08).
	ManagedByHelm bool `json:"managedByHelm"`
	// Workspaces is the number of workspaces that use the template.
	Workspaces int       `json:"workspaces"`
	CreatedAt  time.Time `json:"createdAt"`
}

// TemplateRequest is the body of POST and PATCH /api/admin/templates. On PATCH, fields left out
// stay unchanged; POST needs name, displayName, image, defaults and limits.
type TemplateRequest struct {
	Name        string     `json:"name"`
	DisplayName *string    `json:"displayName"`
	Description *string    `json:"description"`
	Image       *string    `json:"image"`
	Defaults    *Resources `json:"defaults"`
	Limits      *Resources `json:"limits"`
	Env         *[]EnvVar  `json:"env"`
	Deprecated  *bool      `json:"deprecated"`
	// ImageRepository links the template to an image repository, "" removes the link; "Use in
	// template" sets it with image (FP11-F-06).
	ImageRepository *string `json:"imageRepository"`
	// Docker enables Docker in the template's workspaces with the sidecar's resources; null
	// removes it, and leaving it out keeps it (FP12-F-01).
	Docker DockerField `json:"docker,omitzero"`
	// IdleTimeout stops unused workspaces of the template (FP7-F-01); null removes it, and leaving
	// it out keeps it.
	IdleTimeout IdleTimeoutField `json:"idleTimeout,omitzero"`
}

// IdleTimeout is the idle timeout of a template in minutes; MaxMinutes 0 is no maximum.
type IdleTimeout struct {
	DefaultMinutes int32 `json:"defaultMinutes"`
	MaxMinutes     int32 `json:"maxMinutes,omitempty"`
}

func idleTimeout(t *idev1alpha1.IdleTimeoutSpec) *IdleTimeout {
	if t == nil {
		return nil
	}
	return &IdleTimeout{DefaultMinutes: t.DefaultMinutes, MaxMinutes: ptr.Deref(t.MaxMinutes, 0)}
}

// IdleTimeoutField is the optional, nullable idleTimeout of a template request, like DockerField.
type IdleTimeoutField struct {
	Set   bool
	Value *IdleTimeout
}

// UnmarshalJSON is only called for a field that is present, also for null.
func (f *IdleTimeoutField) UnmarshalJSON(b []byte) error {
	f.Set, f.Value = true, nil
	if string(b) == jsonNull {
		return nil
	}
	f.Value = &IdleTimeout{}
	return json.Unmarshal(b, f.Value)
}

// MarshalJSON writes the value or null; omitzero leaves out a field that is not set.
func (f IdleTimeoutField) MarshalJSON() ([]byte, error) {
	return json.Marshal(f.Value)
}

// spec validates the timeout of a request as the CRD does (FP7-F-01).
func (f IdleTimeoutField) spec() (*idev1alpha1.IdleTimeoutSpec, error) {
	if f.Value == nil {
		return nil, nil
	}
	out := &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: f.Value.DefaultMinutes}
	if err := checkIdleMinutes("the default time without use", out.DefaultMinutes); err != nil {
		return nil, err
	}
	if limit := f.Value.MaxMinutes; limit != 0 {
		if err := checkIdleMinutes("the longest time without use", limit); err != nil {
			return nil, err
		}
		if out.DefaultMinutes > limit {
			return nil, invalidf("the default time without use (%d minutes) exceeds the longest one (%d minutes)",
				out.DefaultMinutes, limit)
		}
		out.MaxMinutes = &limit
	}
	return out, nil
}

// DockerField is the optional, nullable docker of a template request: Set tells a JSON null
// (Value nil) from a field left out.
type DockerField struct {
	Set   bool
	Value *DockerResources
}

// UnmarshalJSON is only called for a field that is present, also for null.
func (f *DockerField) UnmarshalJSON(b []byte) error {
	f.Set, f.Value = true, nil
	if string(b) == jsonNull {
		return nil
	}
	f.Value = &DockerResources{}
	return json.Unmarshal(b, f.Value)
}

// MarshalJSON writes the value or null; omitzero leaves out a field that is not set.
func (f DockerField) MarshalJSON() ([]byte, error) {
	return json.Marshal(f.Value)
}

// auditTemplate logs a template change with the acting admin (NF-21, FP8-F-06).
func (a *Workspaces) auditTemplate(r *http.Request, msg, template string, kv ...any) {
	args := append([]any{logKeyAudit, true, logKeyUser, username(r), "template", template}, kv...)
	a.log.Info(msg, args...)
}

func templateResponse(t *idev1alpha1.WorkspaceTemplate) TemplateResponse {
	return TemplateResponse{
		Name: t.Name, DisplayName: t.Spec.DisplayName, Description: t.Spec.Description, Image: t.Spec.Image,
		Defaults: templateResources(t.Spec.Defaults), Limits: templateResources(t.Spec.Limits),
		Docker: dockerResources(t.Spec.Docker), IdleTimeout: idleTimeout(t.Spec.IdleTimeout),
		Deprecated: t.Spec.Deprecated,
	}
}

func helmManaged(t *idev1alpha1.WorkspaceTemplate) bool {
	return t.Labels[naming.LabelManagedBy] == managedByHelm
}

// templateUsage counts the workspaces of all users per template.
func (a *Workspaces) templateUsage(r *http.Request) (map[string]int, error) {
	list, err := a.store.ListAllWorkspaces(r.Context())
	if err != nil {
		return nil, err
	}
	usage := map[string]int{}
	for _, ws := range list {
		usage[ws.Spec.Template]++
	}
	return usage, nil
}

func (a *Workspaces) adminTemplateResponse(t *idev1alpha1.WorkspaceTemplate, usage map[string]int) AdminTemplateResponse {
	env := make([]EnvVar, 0, len(t.Spec.Env))
	for _, e := range t.Spec.Env {
		env = append(env, EnvVar{Name: e.Name, Value: e.Value})
	}
	return AdminTemplateResponse{
		TemplateResponse: templateResponse(t), Env: env, ImageRepository: t.Spec.ImageRepository,
		ManagedByHelm: helmManaged(t), Workspaces: usage[t.Name], CreatedAt: t.CreationTimestamp.UTC(),
	}
}

// listAdminTemplates lists all templates with source and usage (FP8-F-07).
func (a *Workspaces) listAdminTemplates(w http.ResponseWriter, r *http.Request) {
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the templates", err)
		return
	}
	usage, err := a.templateUsage(r)
	if err != nil {
		httpx.WriteKubeError(w, a.log, "counting the workspaces of the templates", err)
		return
	}
	out := make([]AdminTemplateResponse, 0, len(templates))
	for i := range templates {
		out = append(out, a.adminTemplateResponse(&templates[i], usage))
	}
	slices.SortFunc(out, func(x, y AdminTemplateResponse) int { return strings.Compare(x.Name, y.Name) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

// createTemplate creates a template (FP8-F-07).
func (a *Workspaces) createTemplate(w http.ResponseWriter, r *http.Request) {
	var req TemplateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	what := "creating the template " + req.Name
	if err := naming.ValidateTemplateName(req.Name); err != nil {
		a.writeError(w, what, invalidError{msg: strings.TrimPrefix(err.Error(), naming.ErrInvalidName.Error()+": ")})
		return
	}
	for _, f := range []struct {
		field   string
		missing bool
	}{
		{"displayName", req.DisplayName == nil}, {"image", req.Image == nil},
		{"defaults", req.Defaults == nil}, {"limits", req.Limits == nil},
	} {
		if f.missing {
			a.writeError(w, what, invalidf("%s is required", f.field))
			return
		}
	}
	t := &idev1alpha1.WorkspaceTemplate{Name: req.Name}
	if err := applyTemplateRequest(&t.Spec, &req); err != nil {
		a.writeError(w, what, err)
		return
	}
	if err := a.checkImageRepository(r, t.Spec.ImageRepository); err != nil {
		a.writeError(w, what, err)
		return
	}
	if err := a.store.CreateTemplate(r.Context(), t); err != nil {
		a.writeError(w, what, err)
		return
	}
	a.auditTemplate(r, "Template created", t.Name, "image", t.Spec.Image, "imageRepository", t.Spec.ImageRepository,
		"deprecated", t.Spec.Deprecated, "docker", t.Spec.Docker != nil)
	httpx.WriteJSON(w, http.StatusCreated, a.adminTemplateResponse(t, nil))
}

// adminTemplate reads the template named in the path for a change; it refuses the templates of the
// chart (FP8-F-08) and writes the error response itself.
func (a *Workspaces) adminTemplate(w http.ResponseWriter, r *http.Request, what string) (*idev1alpha1.WorkspaceTemplate, bool) {
	name := r.PathValue("name")
	t, err := a.store.GetTemplate(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no template named "+name)
		return nil, false
	case err != nil:
		httpx.WriteKubeError(w, a.log, what, err)
		return nil, false
	case helmManaged(t):
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict,
			"the template "+name+" is managed by Helm; change it in the values of the chart (workspaceTemplates)")
		return nil, false
	}
	return t.DeepCopy(), true
}

// updateTemplate changes, deprecates or restores a template (FP8-F-07, FP8-F-09).
func (a *Workspaces) updateTemplate(w http.ResponseWriter, r *http.Request) {
	var req TemplateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	what := "changing the template " + r.PathValue("name")
	t, ok := a.adminTemplate(w, r, what)
	if !ok {
		return
	}
	if err := applyTemplateRequest(&t.Spec, &req); err != nil {
		a.writeError(w, what, err)
		return
	}
	if req.ImageRepository != nil {
		if err := a.checkImageRepository(r, t.Spec.ImageRepository); err != nil {
			a.writeError(w, what, err)
			return
		}
	}
	if err := a.store.UpdateTemplate(r.Context(), t); err != nil {
		a.writeError(w, what, err)
		return
	}
	usage, err := a.templateUsage(r)
	if err != nil {
		httpx.WriteKubeError(w, a.log, "counting the workspaces of the template", err)
		return
	}
	a.auditTemplate(r, "Template changed", t.Name, "image", t.Spec.Image, "imageRepository", t.Spec.ImageRepository,
		"deprecated", t.Spec.Deprecated, "docker", t.Spec.Docker != nil)
	httpx.WriteJSON(w, http.StatusOK, a.adminTemplateResponse(t, usage))
}

// deleteTemplate deletes a template that no workspace uses (FP8-F-07, ADR-0017).
func (a *Workspaces) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	what := "deleting the template " + r.PathValue("name")
	t, ok := a.adminTemplate(w, r, what)
	if !ok {
		return
	}
	usage, err := a.templateUsage(r)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if n := usage[t.Name]; n > 0 {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, fmt.Sprintf(
			"the template %s is used by %d workspace(s); deprecate it instead, or switch them to another template first", t.Name, n))
		return
	}
	if err := a.store.DeleteTemplate(r.Context(), t); err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	a.auditTemplate(r, "Template deleted", t.Name)
	w.WriteHeader(http.StatusNoContent)
}

// applyTemplateRequest validates the fields of a request and sets them in spec (FP8-F-07).
func applyTemplateRequest(spec *idev1alpha1.WorkspaceTemplateSpec, req *TemplateRequest) error {
	if req.DisplayName != nil {
		name := strings.TrimSpace(*req.DisplayName)
		if name == "" || len(name) > maxDisplayNameLength {
			return invalidf("the display name must have 1-%d characters", maxDisplayNameLength)
		}
		spec.DisplayName = name
	}
	if req.Description != nil {
		desc := strings.TrimSpace(*req.Description)
		if len(desc) > maxDescriptionLength {
			return invalidf("the description may have at most %d characters", maxDescriptionLength)
		}
		spec.Description = desc
	}
	if req.Image != nil {
		image := strings.TrimSpace(*req.Image)
		if len(image) > maxImageLength || !imageRE.MatchString(image) {
			return invalidf("the image %q is not an image reference, e.g. ghcr.io/org/devbox:1.2.0", image)
		}
		spec.Image = image
	}
	var err error
	if req.Defaults != nil {
		if spec.Defaults, err = templateQuantities("defaults", req.Defaults); err != nil {
			return err
		}
	}
	if req.Limits != nil {
		if spec.Limits, err = templateQuantities("limits", req.Limits); err != nil {
			return err
		}
	}
	if err := checkDefaultsWithinLimits(spec); err != nil {
		return err
	}
	if req.Env != nil {
		if spec.Env, err = templateEnv(*req.Env); err != nil {
			return err
		}
	}
	if req.Deprecated != nil {
		spec.Deprecated = *req.Deprecated
	}
	if req.ImageRepository != nil {
		spec.ImageRepository = strings.TrimSpace(*req.ImageRepository)
	}
	if req.Docker.Set {
		if spec.Docker, err = templateDocker(req.Docker.Value); err != nil {
			return err
		}
	}
	if req.IdleTimeout.Set {
		if spec.IdleTimeout, err = req.IdleTimeout.spec(); err != nil {
			return err
		}
	}
	return nil
}

// templateDocker validates the Docker setting of a template (FP12-F-01): both resources are
// required, as they are the sidecar's requests and limits.
func templateDocker(req *DockerResources) (*idev1alpha1.DockerSpec, error) {
	if req == nil {
		return nil, nil
	}
	out := &idev1alpha1.DockerSpec{}
	for _, f := range []struct {
		field, value string
		into         *resource.Quantity
	}{
		{fieldCPU, req.CPU, &out.CPU}, {fieldMemory, req.Memory, &out.Memory},
	} {
		if strings.TrimSpace(f.value) == "" {
			return nil, invalidf("docker.%s is required", f.field)
		}
		q, err := parseQuantity(f.field, f.value, resource.Quantity{})
		if err != nil {
			return nil, invalidError{msg: "docker." + err.Error()}
		}
		*f.into = q
	}
	return out, nil
}

// checkImageRepository refuses a template that names an image repository that does not exist
// (FP11-F-06).
func (a *Workspaces) checkImageRepository(r *http.Request, name string) error {
	if name == "" {
		return nil
	}
	_, err := a.store.GetImageRepository(r.Context(), name)
	if errors.Is(err, k8s.ErrNotFound) {
		return invalidf("the image repository %s does not exist", name)
	}
	return err
}

func templateQuantities(group string, r *Resources) (idev1alpha1.TemplateResources, error) {
	var out idev1alpha1.TemplateResources
	for _, f := range []struct {
		field, value string
		into         *resource.Quantity
	}{
		{fieldCPU, r.CPU, &out.CPU}, {fieldMemory, r.Memory, &out.Memory}, {fieldStorage, r.Storage, &out.Storage},
	} {
		if strings.TrimSpace(f.value) == "" {
			return out, invalidf("%s.%s is required", group, f.field)
		}
		q, err := parseQuantity(f.field, f.value, resource.Quantity{})
		if err != nil {
			return out, invalidError{msg: group + "." + err.Error()}
		}
		*f.into = q
	}
	return out, nil
}

// checkDefaultsWithinLimits repeats the CRD rule with a readable message.
func checkDefaultsWithinLimits(spec *idev1alpha1.WorkspaceTemplateSpec) error {
	for _, c := range []struct {
		field        string
		value, limit resource.Quantity
	}{
		{fieldCPU, spec.Defaults.CPU, spec.Limits.CPU},
		{fieldMemory, spec.Defaults.Memory, spec.Limits.Memory},
		{fieldStorage, spec.Defaults.Storage, spec.Limits.Storage},
	} {
		if c.value.Cmp(c.limit) > 0 {
			return invalidf("the default %s %s exceeds the limit %s", c.field, c.value.String(), c.limit.String())
		}
	}
	return nil
}

func templateEnv(vars []EnvVar) ([]idev1alpha1.EnvVar, error) {
	if len(vars) > maxEnvVars {
		return nil, invalidf("a template may set at most %d environment variables", maxEnvVars)
	}
	out := make([]idev1alpha1.EnvVar, 0, len(vars))
	seen := map[string]bool{}
	for _, v := range vars {
		name := strings.TrimSpace(v.Name)
		switch {
		case len(name) > maxEnvNameLength || !envNameRE.MatchString(name):
			return nil, invalidf("the environment variable name %q must be letters, digits and underscores, "+
				"not starting with a digit", name)
		case seen[name]:
			return nil, invalidf("the environment variable %s is set twice", name)
		case len(v.Value) > maxEnvValueLength:
			return nil, invalidf("the value of %s may have at most %d characters", name, maxEnvValueLength)
		}
		seen[name] = true
		out = append(out, idev1alpha1.EnvVar{Name: name, Value: v.Value})
	}
	return out, nil
}
