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

// Package gitcred holds the format of a user's Git credentials (FP-13, ADR-0021): the entries the
// web UI stores in the Secret user-<username>-git, their validation, and the file in the format of
// Git's credential store that the operator copies into the user namespace.
package gitcred

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// DataKey is the key of the entries, as JSON, in the Secret user-<username>-git.
	DataKey = "credentials.json"
	// StoreKey is the key of the credential-store file in the copy ws-git-credentials.
	StoreKey = "credentials"

	// MaxEntries is the most entries a user may store (FP13-F-01).
	MaxEntries = 20
	// MaxUsernameLength and MaxTokenLength bound username and token (FP13-F-01).
	MaxUsernameLength = 100
	MaxTokenLength    = 1024
	maxHostLength     = 253
)

// Entry is the credential of one host.
type Entry struct {
	// Host is a lowercase DNS name with an optional port, such as github.com or git.example.com:3000.
	Host string `json:"host"`
	// Username is the account name on the host.
	Username string `json:"username"`
	// Token is the access token, used as Git's password.
	Token string `json:"token"`
	// UpdatedAt is the time of the last change.
	UpdatedAt time.Time `json:"updatedAt"`
}

var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*(:[0-9]{1,5})?$`)

// Validation errors; their messages are shown to users.
var (
	ErrHost     = errors.New("host must be a lowercase DNS name with an optional port, such as github.com or git.example.com:3000, without scheme or path")
	ErrUsername = fmt.Errorf("username is required, at most %d characters, without control characters", MaxUsernameLength)
	ErrToken    = fmt.Errorf("token is required, at most %d characters, without spaces", MaxTokenLength)
	ErrTooMany  = fmt.Errorf("at most %d Git credentials per user", MaxEntries)
)

// ValidateHost checks a host as FP13-F-01 requires.
func ValidateHost(host string) error {
	if len(host) > maxHostLength || !hostPattern.MatchString(host) {
		return ErrHost
	}
	if _, port, ok := strings.Cut(host, ":"); ok {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return ErrHost
		}
	}
	return nil
}

// ValidateUsername checks a username as FP13-F-01 requires.
func ValidateUsername(username string) error {
	if username == "" || len(username) > MaxUsernameLength || strings.ContainsFunc(username, unicode.IsControl) {
		return ErrUsername
	}
	return nil
}

// ValidateToken checks a token as FP13-F-01 requires.
func ValidateToken(token string) error {
	if token == "" || len(token) > MaxTokenLength ||
		strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return ErrToken
	}
	return nil
}

// Validate checks an entry.
func (e Entry) Validate() error {
	return errors.Join(ValidateHost(e.Host), ValidateUsername(e.Username), ValidateToken(e.Token))
}

// Decode reads the entries of a Secret's DataKey; empty data yields no entries.
func Decode(data []byte) ([]Entry, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("reading Git credentials: %w", err)
	}
	return entries, nil
}

// Encode writes entries, sorted by host, for a Secret's DataKey.
func Encode(entries []Entry) ([]byte, error) {
	sorted := slices.Clone(entries)
	Sort(sorted)
	return json.Marshal(sorted)
}

// Sort orders entries by host.
func Sort(entries []Entry) {
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Host, b.Host) })
}

// Store renders the entries in the format of Git's credential store, one line per valid entry
// sorted by host: https://<username>:<token>@<host>, with username and token percent-encoded.
// Invalid entries are skipped, so a damaged Secret cannot inject lines into the file.
func Store(entries []Entry) []byte {
	sorted := slices.Clone(entries)
	Sort(sorted)
	var b strings.Builder
	for _, e := range sorted {
		if e.Validate() != nil {
			continue
		}
		u := url.URL{Scheme: "https", User: url.UserPassword(e.Username, e.Token), Host: e.Host}
		b.WriteString(u.String())
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
