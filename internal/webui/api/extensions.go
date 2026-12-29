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
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
	"github.com/alirionx/ide-workspaces/internal/webui/openvsx"
)

// extensionChecks is the number of extensions looked up at the same time.
const extensionChecks = 8

// ExtensionChecker tells whether the registry of code-server has an extension (FP16-F-04).
type ExtensionChecker interface {
	Check(ctx context.Context, id, version string) openvsx.Result
}

// WithExtensions sets the registry that extensions are checked against.
func (a *ImageRepos) WithExtensions(c ExtensionChecker) *ImageRepos {
	a.extensions = c
	return a
}

// extension looks up one extension for the image dialog (FP16-F-04).
func (a *ImageRepos) extension(w http.ResponseWriter, r *http.Request) {
	entry := r.PathValue("id")
	if v := r.URL.Query().Get("version"); v != "" {
		entry += "@" + v
	}
	id, version, err := imagedef.ParseExtension(entry)
	if err != nil {
		a.writeError(w, "checking an extension", invalidf("%s", err.Error()))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a.extensions.Check(r.Context(), id, version))
}

// checkExtensions refuses extensions that the registry does not have, naming them, and returns
// those that could not be checked (FP16-F-04). The entries are valid.
func (a *ImageRepos) checkExtensions(ctx context.Context, entries []string) (unchecked []string, err error) {
	results := make([]openvsx.Result, len(entries))
	slots := make(chan struct{}, extensionChecks)
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			id, version, _ := imagedef.ParseExtension(e)
			results[i] = a.extensions.Check(ctx, id, version)
		})
	}
	wg.Wait()
	var missing []string
	for i, res := range results {
		switch res.State {
		case openvsx.Missing:
			missing = append(missing, entries[i])
		case openvsx.Unchecked:
			unchecked = append(unchecked, entries[i])
		case openvsx.Found:
		}
	}
	if len(missing) > 0 {
		return nil, invalidf("Open VSX, the extension registry of code-server, does not have %s; remove or replace it", strings.Join(missing, ", "))
	}
	return unchecked, nil
}
