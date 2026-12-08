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

// Command versions-report turns Renovate's file report (--report-type=file) into
// docs/versions-report.md (ADR-0016): every entry of versions.yaml, and every Go module, npm
// package, base image and GitHub Action with a newer version.
//
// Usage: versions-report <renovate report.json> <renovate version> <output.md>
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// Report holds the parts of Renovate's file report the version report uses.
type Report struct {
	Repositories map[string]struct {
		PackageFiles map[string][]struct {
			PackageFile string `json:"packageFile"`
			Deps        []Dep  `json:"deps"`
		} `json:"packageFiles"`
	} `json:"repositories"`
}

// Dep is one dependency Renovate found.
type Dep struct {
	DepName      string `json:"depName"`
	DepType      string `json:"depType"`
	CurrentValue string `json:"currentValue"`
	// LockedVersion is the version in a lockfile (npm), where currentValue is a range.
	LockedVersion string   `json:"lockedVersion"`
	SkipReason    string   `json:"skipReason"`
	Updates       []Update `json:"updates"`
}

// Update is a newer version of a dependency.
type Update struct {
	NewValue            string `json:"newValue"`
	NewVersion          string `json:"newVersion"`
	UpdateType          string `json:"updateType"`
	NewVersionAgeInDays *int   `json:"newVersionAgeInDays"`
	PendingChecks       bool   `json:"pendingChecks"`
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: versions-report <renovate report.json> <renovate version> <output.md>")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1]) //nolint:gosec // G703: a path the calling script passes
	if err != nil {
		fail(err)
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		fail(fmt.Errorf("reading the Renovate report: %w", err))
	}
	out := Render(report, os.Args[2], time.Now().Format(time.DateOnly))
	if err := os.WriteFile(os.Args[3], []byte(out), 0o644); err != nil { //nolint:gosec // a docs file
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "versions-report:", err)
	os.Exit(1)
}

// row is one line of a table.
type row struct {
	file, name, kind, current string
	update                    *Update
}

var rank = map[string]int{"major": 3, "minor": 2, "patch": 1, "digest": 0}

// newest returns the update with the largest step: Renovate lists one per update type.
func newest(updates []Update) *Update {
	if len(updates) == 0 {
		return nil
	}
	u := slices.MaxFunc(updates, func(a, b Update) int { return cmp.Compare(rank[a.UpdateType], rank[b.UpdateType]) })
	return &u
}

// sections maps Renovate's managers to the report's sections, in order.
var sections = []struct{ manager, title, hint string }{
	{"gomod", "Go modules", "`go.mod`: `make deps-update` for patches, `go get <module>@<version>` for the rest"},
	{"npm", "npm packages",
		"`web/package.json`: `make deps-update` within the ranges, `pnpm up --latest <package>` for majors"},
	{"dockerfile", "Base images", "the `ARG` and `FROM` lines of the Dockerfile named"},
	{"github-actions", "GitHub Actions", "the `uses:` line, digest and version comment together"},
}

// Render writes the Markdown report.
func Render(report Report, renovateVersion, date string) string {
	files := map[string][]row{}
	for _, repo := range report.Repositories {
		for manager, list := range repo.PackageFiles {
			for _, f := range list {
				for _, d := range f.Deps {
					if d.SkipReason != "" {
						continue
					}
					current := cmp.Or(d.LockedVersion, d.CurrentValue)
					update := newest(d.Updates)
					if update != nil && (update.NewValue == "" || update.NewValue == d.CurrentValue) {
						// A range that already allows the update: show the version, not the range.
						update.NewValue = update.NewVersion
					}
					files[manager] = append(files[manager], row{
						file: f.PackageFile, name: d.DepName, kind: d.DepType, current: current, update: update,
					})
				}
			}
		}
	}

	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("# Version report")
	w("")
	w("Generated on %s by `make versions-report` (Renovate %s, lookups only). "+
		"How to update: [maintenance.md](maintenance.md).", date, renovateVersion)

	app := files["jsonata"]
	slices.SortFunc(app, func(a, b row) int { return cmp.Compare(a.name, b.name) })
	w("")
	w("## versions.yaml")
	w("")
	w("%d entries, %d with a newer version.", len(app), countUpdates(app))
	w("")
	w("| Entry | Current | Newest | Update |")
	w("| --- | --- | --- | --- |")
	for _, r := range app {
		w("| %s | %s | %s | %s |", cell(r.name), cell(r.current), cell(newValue(r.update)), status(r.update))
	}

	for _, s := range sections {
		rows := outdated(files[s.manager])
		w("")
		w("## %s", s.title)
		w("")
		if len(rows) == 0 {
			w("All %d up to date.", len(dedupe(files[s.manager])))
			continue
		}
		w("%d of %d with a newer version. Change in %s.", len(rows), len(dedupe(files[s.manager])), s.hint)
		w("")
		w("| Name | Type | File | Current | Newest | Update |")
		w("| --- | --- | --- | --- | --- | --- |")
		for _, r := range rows {
			w("| %s | %s | %s | %s | %s | %s |", cell(r.name), cell(r.kind), cell(r.file), cell(r.current),
				cell(newValue(r.update)), status(r.update))
		}
	}
	return b.String()
}

// dedupe keeps one row per file, name and current version (an action used in several jobs).
func dedupe(rows []row) []row {
	seen := map[string]bool{}
	var out []row
	for _, r := range rows {
		key := r.file + "\x00" + r.name + "\x00" + r.current
		if !seen[key] {
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}

// outdated returns the rows with a newer version, majors first, then by name.
func outdated(rows []row) []row {
	var out []row
	for _, r := range dedupe(rows) {
		if r.update != nil {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b row) int {
		return cmp.Or(cmp.Compare(rank[b.update.UpdateType], rank[a.update.UpdateType]), cmp.Compare(a.name, b.name))
	})
	return out
}

func countUpdates(rows []row) int {
	n := 0
	for _, r := range rows {
		if r.update != nil {
			n++
		}
	}
	return n
}

func newValue(u *Update) string {
	switch {
	case u == nil:
		return "–"
	case u.NewValue != "":
		return u.NewValue
	default:
		return u.NewVersion
	}
}

// status names the update type; releases younger than renovate.json's minimumReleaseAge are
// marked, so they wait for their first fixes.
func status(u *Update) string {
	if u == nil {
		return "up to date"
	}
	s := "**" + u.UpdateType + "**"
	if u.PendingChecks {
		age := "recently"
		if u.NewVersionAgeInDays != nil {
			age = fmt.Sprintf("%d days ago", *u.NewVersionAgeInDays)
		}
		s += " (released " + age + "; wait for the minimum release age)"
	}
	return s
}

func cell(v string) string { return strings.ReplaceAll(v, "|", `\|`) }
