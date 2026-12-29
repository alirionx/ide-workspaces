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
	"fmt"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/idle"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

// maxGitRepoLength matches the CRD's limit of spec.gitRepo and spec.dotfilesRepo.
const maxGitRepoLength = 2048

// Field names of resources in messages and requests.
const (
	fieldCPU     = "cpu"
	fieldMemory  = "memory"
	fieldStorage = "storage"
)

// Keys of audit events (NF-21): logKeyAudit marks the line, logKeyUser names a user.
const (
	logKeyAudit = "audit"
	logKeyUser  = "user"
)

// invalidError is a value the API refuses with 422 before writing (FP5-F-12).
type invalidError struct{ msg string }

func (e invalidError) Error() string { return e.msg }

func invalidf(format string, args ...any) error {
	return invalidError{msg: fmt.Sprintf(format, args...)}
}

// parseQuantity parses a positive quantity of a form field; empty means fallback.
func parseQuantity(field, value string, fallback resource.Quantity) (resource.Quantity, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	q, err := resource.ParseQuantity(strings.TrimSpace(value))
	if err != nil {
		return resource.Quantity{}, invalidf("%s %q is not a quantity, e.g. %s", field, value, examples[field])
	}
	if q.Sign() <= 0 {
		return resource.Quantity{}, invalidf("%s must be greater than 0", field)
	}
	if field != fieldCPU {
		if err := platform.CheckSize(field, q); err != nil {
			return resource.Quantity{}, invalidError{msg: err.Error()}
		}
	}
	return q, nil
}

var examples = map[string]string{fieldCPU: `"2" or "500m"`, fieldMemory: `"4Gi"`, fieldStorage: `"20Gi"`}

// checkLimits checks the resources of a workspace against the limits of its template (FP5-F-12).
func checkLimits(t *idev1alpha1.WorkspaceTemplate, res idev1alpha1.WorkspaceResources, storage resource.Quantity) error {
	limits := t.Spec.Limits
	for _, c := range []struct {
		field        string
		value, limit resource.Quantity
	}{
		{fieldCPU, res.CPU, limits.CPU},
		{fieldMemory, res.Memory, limits.Memory},
		{fieldStorage, storage, limits.Storage},
	} {
		if c.value.Cmp(c.limit) > 0 {
			return invalidf("%s %s exceeds the limit %s of the template %s", c.field, c.value.String(), c.limit.String(), t.Name)
		}
	}
	return nil
}

// checkIdleMinutes checks a time without use against the bounds of the CRDs (FP7-F-01).
func checkIdleMinutes(what string, minutes int32) error {
	if minutes < idle.MinMinutes || minutes > idle.MaxMinutes {
		return invalidf("%s must be %d to %d minutes", what, idle.MinMinutes, idle.MaxMinutes)
	}
	return nil
}

// workspaceIdleTimeout checks the timeout a user chose for a workspace, 0 for none, against its
// template (FP7-F-02); t is nil while the template is missing.
func workspaceIdleTimeout(minutes int32, t *idev1alpha1.WorkspaceTemplate) (*int32, error) {
	limit := idle.Maximum(t)
	if minutes == 0 {
		if limit > 0 {
			return nil, invalidf("the template %s stops every unused workspace after at most %d minutes; "+
				"this cannot be switched off", t.Name, limit)
		}
		return nil, nil
	}
	if err := checkIdleMinutes("the time without use", minutes); err != nil {
		return nil, err
	}
	if limit > 0 && minutes > limit {
		return nil, invalidf("%d minutes without use exceed the maximum %d of the template %s", minutes, limit, t.Name)
	}
	return &minutes, nil
}

// checkGitRepo checks the repository of the first clone: an HTTPS URL without credentials; private
// repositories work with the user's Git credentials (FP13-F-07).
func checkGitRepo(repo string) error {
	return checkRepoURL("Git repository", "https://github.com/org/repo.git", repo)
}

// checkDotfilesRepo checks a dotfiles repository like checkGitRepo (FP12-F-07, FP12-F-08).
func checkDotfilesRepo(repo string) error {
	return checkRepoURL("dotfiles repository", "https://github.com/me/dotfiles.git", repo)
}

// checkRepoURL accepts an empty value or an HTTPS URL without credentials, as the CRDs do: a token
// in the URL would end up in plain text in the Workspace (FP13-F-07, ADR-0021).
func checkRepoURL(what, example, repo string) error {
	if repo == "" {
		return nil
	}
	if len(repo) > maxGitRepoLength {
		return invalidf("the %s URL may have at most %d characters", what, maxGitRepoLength)
	}
	u, err := url.Parse(repo)
	if err != nil || u.Scheme != schemeHTTPS || u.Host == "" || u.Opaque != "" {
		return invalidf("the %s must be an https:// URL, e.g. %s", what, example)
	}
	if u.User != nil {
		return invalidf("the %s URL must not contain credentials; store a token for its host on the Account page instead", what)
	}
	return nil
}

const schemeHTTPS = "https"
