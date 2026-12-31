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
	"strings"
	"text/template"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
)

// Versions used by the build workflow; versions.yaml (group images) pins them, and a test keeps
// both in step (NF-24).
const (
	CLIVersion         = "0.93.0"
	CheckoutVersion    = "v7.0.1"
	SetupNodeVersion   = "v7.2.0"
	SetupBuildxVersion = "v4.4.1"
)

// RegistrySecrets are the Actions secrets a Gitea repository needs to push (FP11-F-03).
const (
	SecretRegistryUser  = "IDE_REGISTRY_USER"  //nolint:gosec // the name of a secret, not a secret
	SecretRegistryToken = "IDE_REGISTRY_TOKEN" //nolint:gosec // the name of a secret, not a secret
)

var (
	//go:embed workflow.yaml.tmpl
	workflowText string
	//go:embed README.md.tmpl
	readmeText string
	// editorScript adds extensions and settings to an image (FP16-F-06, FP16-F-07), toolsScript
	// command-line tools (FP19-F-10), both through editorDockerfile; the workflow carries all three,
	// so they work with every base image.
	//go:embed editor.js
	editorScript string
	//go:embed tools.js
	toolsScript string
	//go:embed editor.Dockerfile
	editorDockerfile string

	workflowTmpl = template.Must(template.New("workflow").Option("missingkey=error").Parse(workflowText))
	readmeTmpl   = template.Must(template.New("readme").Option("missingkey=error").Parse(readmeText))
)

// Repo describes the linked repository for the generated files.
type Repo struct {
	Provider idev1alpha1.GitProvider
	Branch   string
	// Registry is <registry host>/<owner>.
	Registry string
}

type fileData struct {
	Repo
	GitHub             bool
	BranchJSON         string
	WorkflowPath       string
	CLIVersion         string
	CheckoutVersion    string
	SetupNodeVersion   string
	SetupBuildxVersion string
	EditorScript       string
	ToolsScript        string
	EditorDockerfile   string
}

// indent indents the lines of a file for a block of the workflow; the final newline is dropped.
func indent(text string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = strings.Repeat(" ", 10) + l
		}
	}
	return strings.Join(lines, "\n")
}

func (r Repo) data() fileData {
	branch, _ := json.Marshal(r.Branch)
	return fileData{
		Repo: r, GitHub: r.Provider == idev1alpha1.ProviderGitHub, BranchJSON: string(branch),
		WorkflowPath: gitprovider.WorkflowPath(r.Provider),
		CLIVersion:   CLIVersion, CheckoutVersion: CheckoutVersion,
		SetupNodeVersion: SetupNodeVersion, SetupBuildxVersion: SetupBuildxVersion,
		EditorScript: indent(editorScript), ToolsScript: indent(toolsScript), EditorDockerfile: indent(editorDockerfile),
	}
}

// File is a file the platform keeps in the repository.
type File struct {
	Path    string
	Content []byte
}

// BootstrapFiles returns the build workflow and the README (FP11-F-03).
func BootstrapFiles(r Repo) ([]File, error) {
	var wf, readme bytes.Buffer
	if err := workflowTmpl.Execute(&wf, r.data()); err != nil {
		return nil, err
	}
	if err := readmeTmpl.Execute(&readme, r.data()); err != nil {
		return nil, err
	}
	return []File{
		{Path: gitprovider.WorkflowPath(r.Provider), Content: wf.Bytes()},
		{Path: ReadmePath, Content: readme.Bytes()},
	}, nil
}
