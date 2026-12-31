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

// Package imagedef holds what ide-workspaces writes into a linked image repository (FP-11,
// ADR-0019): the image definition images/<name>/devcontainer.json, the build workflow and the
// README. Everything here is pure: bytes in, values out, and values in, bytes out.
package imagedef

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Paths in the repository.
const (
	ImagesDir  = "images"
	DefFile    = "devcontainer.json"
	ReadmePath = ImagesDir + "/README.md"
	// RemoteUser is the user of the base image, kept by every built image (hard rule 7).
	RemoteUser = "coder"
	// customizationsKey holds version and description in the customizations of devcontainer.json.
	customizationsKey = "ide-workspaces"
	// vscodeKey holds the extensions and settings, as in any Dev Container (FP16-F-01).
	vscodeKey = "vscode"
)

// Limits of an image definition.
const (
	MaxNameLength        = 63
	MaxDescriptionLength = 500
	MaxFeatures          = 30
	MaxOptions           = 30
	MaxExtensions        = 50
	MaxSettingsLength    = 32 << 10
	MaxTools             = 50
	maxFeatureIDLength   = 256
	maxExtensionLength   = 256
	maxOptionLength      = 1000
)

var (
	// nameRE is an OCI path component, also the directory name.
	nameRE = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
	// versionRE is a plain semantic version, which is also a valid tag.
	versionRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	// featureRE is a Feature in an OCI registry with an optional tag or digest; local Features
	// are not supported (ADR-0029).
	featureRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)+(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})?$`)
	optionRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
	// extensionRE is <publisher>.<name>[@<version>], the identifiers VS Code accepts; editor.js
	// checks the same.
	extensionRE = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9-]*\.[A-Za-z0-9][A-Za-z0-9-]*)(@([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?))?$`)
)

// Feature is a Dev Container Feature with its options (string or boolean values).
type Feature struct {
	ID      string         `json:"id"`
	Options map[string]any `json:"options"`
}

// Definition is an image: a base image, Features, VS Code extensions and settings, command-line
// tools, version and description. Other keys of a file edited by hand are kept as they are.
type Definition struct {
	Name        string    `json:"name"`
	Image       string    `json:"image"`
	Features    []Feature `json:"features"`
	Version     string    `json:"version"`
	Description string    `json:"description"`
	// Extensions are <publisher>.<name>[@<version>] from Open VSX (FP16-F-01).
	Extensions []string `json:"extensions"`
	// Settings are the editor's default settings, a JSON object or empty.
	Settings json.RawMessage `json:"settings"`
	// Tools are the command-line tools (FP19-F-01).
	Tools []Tool `json:"tools"`

	extra               map[string]json.RawMessage
	extraCustomizations map[string]json.RawMessage
	extraOwn            map[string]json.RawMessage
	extraVSCode         map[string]json.RawMessage
}

// ParseExtension splits <publisher>.<name>[@<version>]; the version is empty without one.
func ParseExtension(s string) (id, version string, err error) {
	m := extensionRE.FindStringSubmatch(s)
	if m == nil || len(s) > maxExtensionLength {
		return "", "", fmt.Errorf("%q is not an extension such as redhat.vscode-yaml or redhat.vscode-yaml@1.15.0", s)
	}
	return m[1], m[3], nil
}

// ValidateName checks an image name: lowercase letters, digits and single separators, at most
// 63 characters, as a registry path component.
func ValidateName(name string) error {
	if len(name) > MaxNameLength || !nameRE.MatchString(name) {
		return fmt.Errorf("the image name must be 1-%d lowercase letters or digits, separated by single dots, dashes or underscores", MaxNameLength)
	}
	return nil
}

// Path returns images/<name>/devcontainer.json.
func Path(name string) string { return ImagesDir + "/" + name + "/" + DefFile }

// Parse reads a devcontainer.json; name is the directory name.
func Parse(name string, data []byte) (Definition, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return Definition{}, fmt.Errorf("%s is not plain JSON (comments are not supported here): %w", Path(name), err)
	}
	d := Definition{Name: name, extra: map[string]json.RawMessage{}}
	for key, raw := range top {
		var err error
		switch key {
		case "name", "remoteUser":
			// written by the platform
		case "image":
			err = json.Unmarshal(raw, &d.Image)
		case "features":
			d.Features, err = parseFeatures(raw)
		case "customizations":
			err = d.parseCustomizations(raw)
		default:
			d.extra[key] = raw
		}
		if err != nil {
			return Definition{}, fmt.Errorf("%s: %s: %w", Path(name), key, err)
		}
	}
	return d, nil
}

func parseFeatures(raw json.RawMessage) ([]Feature, error) {
	var m map[string]map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	out := make([]Feature, 0, len(m))
	for id, opts := range m {
		if opts == nil {
			opts = map[string]any{}
		}
		out = append(out, Feature{ID: id, Options: opts})
	}
	slices.SortFunc(out, func(a, b Feature) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (d *Definition) parseCustomizations(raw json.RawMessage) error {
	var c map[string]json.RawMessage
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	d.extraCustomizations = map[string]json.RawMessage{}
	for k, v := range c {
		if k == vscodeKey {
			if err := d.parseVSCode(v); err != nil {
				return err
			}
			continue
		}
		if k != customizationsKey {
			d.extraCustomizations[k] = v
			continue
		}
		var own map[string]json.RawMessage
		if err := json.Unmarshal(v, &own); err != nil {
			return err
		}
		d.extraOwn = map[string]json.RawMessage{}
		for ok, ov := range own {
			var err error
			switch ok {
			case "version":
				err = json.Unmarshal(ov, &d.Version)
			case "description":
				err = json.Unmarshal(ov, &d.Description)
			case "tools":
				d.Tools, err = parseTools(ov)
			default:
				d.extraOwn[ok] = ov
			}
			if err != nil {
				return fmt.Errorf("%s.%s: %w", customizationsKey, ok, err)
			}
		}
	}
	return nil
}

func (d *Definition) parseVSCode(raw json.RawMessage) error {
	var c map[string]json.RawMessage
	if err := json.Unmarshal(raw, &c); err != nil {
		return fmt.Errorf("%s: %w", vscodeKey, err)
	}
	d.extraVSCode = map[string]json.RawMessage{}
	for k, v := range c {
		switch k {
		case "extensions":
			if err := json.Unmarshal(v, &d.Extensions); err != nil {
				return fmt.Errorf("%s.%s: %w", vscodeKey, k, err)
			}
		case "settings":
			d.Settings = v
		default:
			d.extraVSCode[k] = v
		}
	}
	return nil
}

// WithChanges returns a copy of d with the editable fields of c, keeping the hand-made keys of d.
func (d Definition) WithChanges(c Definition) Definition {
	d.Image, d.Features, d.Version, d.Description = c.Image, c.Features, c.Version, c.Description
	d.Extensions, d.Settings, d.Tools = c.Extensions, c.Settings, c.Tools
	return d
}

// Validate checks the editable fields; the base image itself is checked by the caller.
func (d Definition) Validate() error {
	var errs []error
	if err := ValidateName(d.Name); err != nil {
		errs = append(errs, err)
	}
	if strings.TrimSpace(d.Image) == "" {
		errs = append(errs, errors.New("the base image is required"))
	}
	if !versionRE.MatchString(d.Version) {
		errs = append(errs, errors.New("the version must be a semantic version MAJOR.MINOR.PATCH, e.g. 1.0.0"))
	}
	if len(d.Description) > MaxDescriptionLength {
		errs = append(errs, fmt.Errorf("the description has more than %d characters", MaxDescriptionLength))
	}
	if len(d.Features) > MaxFeatures {
		errs = append(errs, fmt.Errorf("an image has at most %d Features", MaxFeatures))
	}
	seen := map[string]bool{}
	for _, f := range d.Features {
		if err := validateFeature(f); err != nil {
			errs = append(errs, err)
		}
		if seen[f.ID] {
			errs = append(errs, fmt.Errorf("the Feature %s is listed twice", f.ID))
		}
		seen[f.ID] = true
	}
	errs = append(errs, d.validateExtensions()...)
	errs = append(errs, validateTools(d.Tools)...)
	if _, err := d.EditorSettings(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (d Definition) validateExtensions() []error {
	var errs []error
	if len(d.Extensions) > MaxExtensions {
		errs = append(errs, fmt.Errorf("an image has at most %d extensions", MaxExtensions))
	}
	seen := map[string]bool{}
	for _, e := range d.Extensions {
		id, _, err := ParseExtension(e)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if key := strings.ToLower(id); seen[key] {
			errs = append(errs, fmt.Errorf("the extension %s is listed twice", id))
		} else {
			seen[key] = true
		}
	}
	return errs
}

// EditorSettings returns the settings, nil without any; they must be one JSON object.
func (d Definition) EditorSettings() (json.RawMessage, error) {
	if len(d.Settings) == 0 {
		return nil, nil
	}
	if len(d.Settings) > MaxSettingsLength {
		return nil, fmt.Errorf("the settings are larger than %d KiB", MaxSettingsLength>>10)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(d.Settings, &m); err != nil {
		return nil, errors.New(`the settings must be a JSON object, e.g. {"editor.formatOnSave": true}`)
	}
	if len(m) == 0 {
		return nil, nil
	}
	return d.Settings, nil
}

// ValidateFeatureID checks the reference of a Feature.
func ValidateFeatureID(id string) error {
	if len(id) > maxFeatureIDLength || !featureRE.MatchString(id) {
		return fmt.Errorf("%q is not a Feature reference such as ghcr.io/devcontainers/features/python:1", id)
	}
	return nil
}

// ValidOptionName tells whether an option of a Feature may have the name.
func ValidOptionName(name string) bool { return optionRE.MatchString(name) }

func validateFeature(f Feature) error {
	if err := ValidateFeatureID(f.ID); err != nil {
		return err
	}
	if len(f.Options) > MaxOptions {
		return fmt.Errorf("the Feature %s has more than %d options", f.ID, MaxOptions)
	}
	for k, v := range f.Options {
		if !ValidOptionName(k) {
			return fmt.Errorf("the Feature %s has an invalid option name %q", f.ID, k)
		}
		switch val := v.(type) {
		case bool:
		case string:
			if len(val) > maxOptionLength {
				return fmt.Errorf("the option %s of %s has more than %d characters", k, f.ID, maxOptionLength)
			}
		default:
			return fmt.Errorf("the option %s of %s must be a string or a boolean", k, f.ID)
		}
	}
	return nil
}

// Render writes the devcontainer.json: the platform's keys first in a fixed order, then the
// hand-made ones sorted, indented by two spaces.
func (d Definition) Render() ([]byte, error) {
	features := map[string]map[string]any{}
	for _, f := range d.Features {
		opts := f.Options
		if opts == nil {
			opts = map[string]any{}
		}
		features[f.ID] = opts
	}
	own := orderedObject{}
	own.add("version", d.Version)
	own.add("description", d.Description)
	if len(d.Tools) > 0 {
		own.add("tools", d.Tools)
	}
	own.addRaw(d.extraOwn)
	custom := orderedObject{}
	custom.add(customizationsKey, own)
	settings, err := d.EditorSettings()
	if err != nil {
		return nil, err
	}
	vscode := orderedObject{}
	if len(d.Extensions) > 0 {
		vscode.add("extensions", d.Extensions)
	}
	if settings != nil {
		vscode.add("settings", settings)
	}
	vscode.addRaw(d.extraVSCode)
	if len(vscode.keys) > 0 {
		custom.add(vscodeKey, vscode)
	}
	custom.addRaw(d.extraCustomizations)

	top := orderedObject{}
	top.add("name", d.Name)
	top.add("image", d.Image)
	top.add("features", features)
	top.add("remoteUser", RemoteUser)
	top.add("customizations", custom)
	top.addRaw(d.extra)

	raw, err := json.Marshal(top)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// orderedObject is a JSON object that keeps the order of its keys.
type orderedObject struct {
	keys   []string
	values []any
}

func (o *orderedObject) add(key string, v any) {
	o.keys = append(o.keys, key)
	o.values = append(o.values, v)
}

func (o *orderedObject) addRaw(m map[string]json.RawMessage) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		o.add(k, m[k])
	}
}

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, err := json.Marshal(o.values[i])
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// CompareVersions compares two versions of the form MAJOR.MINOR.PATCH: -1, 0 or 1. An invalid
// version sorts before every valid one.
func CompareVersions(a, b string) int {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for i := range pa {
		if c := pa[i] - pb[i]; c != 0 {
			if c < 0 {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	if !versionRE.MatchString(v) {
		return out, false
	}
	for i, p := range strings.Split(v, ".") {
		out[i], _ = strconv.Atoi(p)
	}
	return out, true
}
