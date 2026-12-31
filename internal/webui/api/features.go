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
	"errors"
	"net/http"
	"strings"

	"github.com/alirionx/ide-workspaces/internal/webui/features"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

// maxQueryLength bounds the text of a search.
const maxQueryLength = 200

// FeatureSearchResponse is the answer of GET /api/features. Without a search text it only tells
// whether the search is switched on.
type FeatureSearchResponse struct {
	Enabled bool `json:"enabled"`
	features.Result
}

// WithFeatures sets the catalog of Dev Container Features.
func (a *ImageRepos) WithFeatures(c *features.Catalog) *ImageRepos {
	a.features = c
	return a
}

// searchFeatures searches the catalog for the image dialog (FP18-F-01, FP18-F-02).
func (a *ImageRepos) searchFeatures(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > maxQueryLength {
		a.writeError(w, "searching Features", invalidf("the search text must not be longer than %d characters", maxQueryLength))
		return
	}
	resp := FeatureSearchResponse{Enabled: a.features.URL != "", Hits: []features.Hit{}}
	if q != "" && resp.Enabled {
		var err error
		if resp.Result, err = a.features.Search(r.Context(), q); err != nil {
			a.writeCatalogError(w, err)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// featureInfo returns one Feature with its options (FP18-F-06).
func (a *ImageRepos) featureInfo(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	f, ok, err := a.features.Get(r.Context(), id)
	switch {
	case errors.Is(err, features.ErrOff):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, err.Error())
	case err != nil:
		a.writeCatalogError(w, err)
	case !ok:
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "the catalog does not have this Feature")
	default:
		httpx.WriteJSON(w, http.StatusOK, f)
	}
}

// writeCatalogError tells why the catalog is not available (FP18-F-12).
func (a *ImageRepos) writeCatalogError(w http.ResponseWriter, err error) {
	resp := httpx.ErrorResponse{Error: err.Error(), Code: httpx.CodeUpstream}
	if e, ok := errors.AsType[*features.LoadError](err); ok {
		resp.Details = e.Detail
	}
	httpx.WriteJSON(w, http.StatusBadGateway, resp)
}
