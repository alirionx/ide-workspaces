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

package imagedef

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Tool is a command-line tool of an image in one of three forms (FP19-F-01): from the list by its
// name, from the releases of a public GitHub repository, or from a URL with its checksum.
type Tool struct {
	Name string `json:"name"`
	// Version is empty for the newest one, a prefix such as 4.20, or exact.
	Version string `json:"version,omitempty"`
	// GitHub is <owner>/<repository>.
	GitHub string `json:"github,omitempty"`
	// URL is a program or an archive with it; SHA256 is its checksum.
	URL    string `json:"url,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// ListedTool is a tool image maintainers can choose by its name (FP19-F-08).
type ListedTool struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases"`
	Programs    []string `json:"programs"`
	Description string   `json:"description"`
}

// ToolList is the list for one version of mise; `make tools-list` writes both.
type ToolList struct {
	Mise  string       `json:"mise"`
	Tools []ListedTool `json:"tools"`
}

//go:embed tools.json
var toolListJSON []byte

// Tools returns the list of tools that fits the mise of the build workflow.
var Tools = sync.OnceValue(func() ToolList {
	var l ToolList
	if err := json.Unmarshal(toolListJSON, &l); err != nil {
		panic("imagedef: tools.json: " + err.Error()) // a test reads the embedded file
	}
	return l
})

// platformPrograms are needed by the workspace itself; tools.js refuses them, too.
var platformPrograms = []string{"ide-entrypoint", "docker", "code-server", "tini"}

// The same patterns as in tools.js. mise runs templates in its configuration, so braces, quotes and
// white space never get there (FP19-F-03).
var (
	toolNameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	toolVersionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	toolGitHubRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$`)
	toolURLRE     = regexp.MustCompile(`^https://[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?/[A-Za-z0-9._~/%+=&?@:,-]{1,1000}$`)
	toolSHA256RE  = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// parseTools reads the tools of a devcontainer.json; an unknown key is an error, as saving the image
// would lose it.
func parseTools(raw json.RawMessage) ([]Tool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var tools []Tool
	if err := dec.Decode(&tools); err != nil {
		return nil, err
	}
	return tools, nil
}

func (t Tool) validate() error {
	switch {
	case !toolNameRE.MatchString(t.Name):
		return fmt.Errorf("%q is not the name of a tool: use lowercase letters, digits, dots, dashes and underscores", t.Name)
	case slices.Contains(platformPrograms, t.Name):
		return fmt.Errorf("the tool %s would replace a program of the workspace", t.Name)
	case t.Version != "" && (!toolVersionRE.MatchString(t.Version) || t.Version == "system"):
		return fmt.Errorf("the tool %s has an invalid version %q; use e.g. 4.20 or 4.20.3", t.Name, t.Version)
	case t.GitHub != "" && !toolGitHubRE.MatchString(t.GitHub):
		return fmt.Errorf("the tool %s has an invalid GitHub repository %q; use <owner>/<repository>", t.Name, t.GitHub)
	case t.URL == "" && t.SHA256 != "":
		return fmt.Errorf("the tool %s has a checksum but no URL", t.Name)
	case t.URL == "":
		return nil
	case !toolURLRE.MatchString(t.URL):
		return fmt.Errorf("the tool %s has an invalid URL; use an https:// address without credentials, spaces, quotes and braces", t.Name)
	case !toolSHA256RE.MatchString(t.SHA256):
		return fmt.Errorf("the tool %s needs the SHA-256 checksum of its URL: 64 lowercase hex digits", t.Name)
	case t.GitHub != "" || t.Version != "":
		return fmt.Errorf("the tool %s has a URL, so it takes neither a GitHub repository nor a version", t.Name)
	}
	return nil
}

func validateTools(tools []Tool) []error {
	var errs []error
	if len(tools) > MaxTools {
		errs = append(errs, fmt.Errorf("an image has at most %d command-line tools", MaxTools))
	}
	seen := map[string]bool{}
	for _, t := range tools {
		if err := t.validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		repo := strings.ToLower(t.GitHub)
		if seen[t.Name] || (repo != "" && seen[repo]) {
			errs = append(errs, fmt.Errorf("the tool %s is listed twice", t.Name))
		}
		seen[t.Name], seen[repo] = true, true
	}
	return errs
}

// UnlistedTools checks that tools without an own source are in the list (FP19-F-09). It is apart
// from Validate, as only saving needs it: an older image may name a tool the list no longer has.
func UnlistedTools(tools []Tool) error {
	var unknown []string
	for _, t := range tools {
		if t.GitHub == "" && t.URL == "" && !slices.ContainsFunc(Tools().Tools, func(l ListedTool) bool { return l.Name == t.Name }) {
			unknown = append(unknown, t.Name)
		}
	}
	if len(unknown) > 0 {
		return errors.New("the list of command-line tools does not have " + strings.Join(unknown, ", ") +
			"; choose another one, or name its GitHub repository or a URL")
	}
	return nil
}
