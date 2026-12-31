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

// Package registry resolves the digest of an image tag through the OCI distribution API, with
// the registry token flow (Bearer challenge) or basic authentication, so templates can pin built
// images (FP11-F-06). Credentials go only to the registry and its token realm, over HTTPS.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
)

// manifestTypes are the manifest media types the web UI accepts: OCI and Docker, single and
// multi-platform.
var manifestTypes = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

const maxManifestBytes = 4 << 20

// Credentials are the pull credentials of an image repository (FP11-F-07).
type Credentials struct {
	Username string
	Password string
}

// Client resolves digests.
type Client struct {
	// HTTP is the client to use; nil means a client with a 20 second timeout.
	HTTP *http.Client
}

// Ref is a parsed image reference with a tag.
type Ref struct {
	Host       string
	Repository string
	Tag        string
}

// String returns host/repository:tag.
func (r Ref) String() string { return r.Host + "/" + r.Repository + ":" + r.Tag }

var digestRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// ParseRef splits <host>/<repository>:<tag>; the host is required, a digest is not allowed.
func ParseRef(image string) (Ref, error) {
	host, rest, ok := strings.Cut(image, "/")
	if !ok || host == "" || !strings.ContainsAny(host, ".:") || strings.Contains(image, "@") {
		return Ref{}, fmt.Errorf("image must be <registry>/<repository>:<tag>")
	}
	i := strings.LastIndex(rest, ":")
	if i <= 0 || i == len(rest)-1 || strings.Contains(rest[i:], "/") {
		return Ref{}, fmt.Errorf("image must be <registry>/<repository>:<tag>")
	}
	return Ref{Host: host, Repository: rest[:i], Tag: rest[i+1:]}, nil
}

// Digest resolves image (<host>/<repository>:<tag>) to the digest of its manifest, e.g.
// "sha256:…". creds may be nil for public images.
func (c *Client) Digest(ctx context.Context, image string, creds *Credentials) (string, error) {
	ref, err := ParseRef(image)
	if err != nil {
		return "", &gitprovider.Error{Kind: gitprovider.KindInvalid, Message: err.Error()}
	}
	s := session{http: gitprovider.SameHost(c.HTTP), ref: ref, creds: creds}
	manifest := "https://" + ref.Host + "/v2/" + ref.Repository + "/manifests/" + url.PathEscape(ref.Tag)

	resp, err := s.send(ctx, http.MethodHead, manifest)
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		if err := s.authenticate(ctx, resp.Header.Get("WWW-Authenticate")); err != nil {
			return "", err
		}
		if resp, err = s.send(ctx, http.MethodHead, manifest); err != nil {
			return "", err
		}
	}
	if resp.StatusCode == http.StatusOK {
		if d := resp.Header.Get("Docker-Content-Digest"); digestRE.MatchString(d) {
			return d, nil
		}
		// Without the header the digest is the hash of the manifest as served.
		return s.hashManifest(ctx, manifest)
	}
	return "", s.statusError(resp)
}

// session holds the authorization of one Digest call.
type session struct {
	http  *http.Client
	ref   Ref
	creds *Credentials
	// auth is the Authorization header after a challenge.
	auth string
}

func (s *session) send(ctx context.Context, method, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", manifestTypes)
	req.Header.Set("User-Agent", "ide-workspaces")
	if s.auth != "" {
		req.Header.Set("Authorization", s.auth)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, s.transportError(ctx, err)
	}
	if method == http.MethodHead {
		_ = resp.Body.Close()
	}
	return resp, nil
}

func (s *session) hashManifest(ctx context.Context, u string) (string, error) {
	resp, err := s.send(ctx, http.MethodGet, u)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", s.statusError(resp)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(resp.Body, maxManifestBytes)); err != nil {
		return "", s.transportError(ctx, err)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// authenticate answers a challenge: Basic with the credentials, or Bearer with a token from the
// realm, fetched anonymously or with the credentials.
func (s *session) authenticate(ctx context.Context, header string) error {
	scheme, params := parseChallenge(header)
	switch scheme {
	case "basic":
		if s.creds == nil {
			return s.needsCredentials()
		}
		s.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(s.creds.Username+":"+s.creds.Password))
		return nil
	case "bearer":
	default:
		return &gitprovider.Error{Kind: gitprovider.KindOther, Message: fmt.Sprintf("%s asks for an unsupported authentication", s.ref.Host), Detail: header}
	}

	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return &gitprovider.Error{Kind: gitprovider.KindOther, Message: fmt.Sprintf("%s names no HTTPS token service", s.ref.Host), Detail: header}
	}
	// ghcr.io and Gitea issue their tokens themselves; the credentials and the web UI's requests go to
	// no other address (NF-05).
	if !strings.EqualFold(realm.Host, s.ref.Host) {
		return &gitprovider.Error{Kind: gitprovider.KindOther, Message: fmt.Sprintf("%s names a token service on another host, %s", s.ref.Host, realm.Host), Detail: header}
	}
	q := realm.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	q.Set("scope", "repository:"+s.ref.Repository+":pull")
	realm.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ide-workspaces")
	if s.creds != nil {
		req.SetBasicAuth(s.creds.Username, s.creds.Password)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return s.transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return s.statusError(resp)
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return &gitprovider.Error{Kind: gitprovider.KindOther, Message: fmt.Sprintf("the token service of %s sent an unreadable answer", s.ref.Host), Detail: err.Error()}
	}
	t := tok.Token
	if t == "" {
		t = tok.AccessToken
	}
	if t == "" {
		return s.needsCredentials()
	}
	s.auth = "Bearer " + t
	return nil
}

func (s *session) needsCredentials() *gitprovider.Error {
	if s.creds == nil {
		return &gitprovider.Error{Kind: gitprovider.KindUnauthorized, Status: http.StatusUnauthorized, Message: fmt.Sprintf(
			"%s is private; add pull credentials to the image repository", s.ref.Host+"/"+s.ref.Repository)}
	}
	return &gitprovider.Error{Kind: gitprovider.KindUnauthorized, Status: http.StatusUnauthorized, Message: fmt.Sprintf(
		"%s refused the pull credentials: they are wrong, expired or lack read access to %s", s.ref.Host, s.ref.Repository)}
}

func (s *session) statusError(resp *http.Response) error {
	detail := fmt.Sprintf("HTTP %d from %s", resp.StatusCode, resp.Request.URL.Host)
	e := &gitprovider.Error{Status: resp.StatusCode, Detail: detail}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		ne := s.needsCredentials()
		ne.Status, ne.Detail = resp.StatusCode, detail
		return ne
	case http.StatusNotFound:
		e.Kind, e.Message = gitprovider.KindNotFound, fmt.Sprintf("%s is not in the registry; wait until its build has finished", s.ref)
	case http.StatusTooManyRequests:
		e.Kind, e.Message = gitprovider.KindRateLimited, fmt.Sprintf("%s limits the number of requests; try again later", s.ref.Host)
	default:
		e.Kind, e.Message = gitprovider.KindOther, fmt.Sprintf("%s answered with HTTP %d; try again later", s.ref.Host, resp.StatusCode)
	}
	return e
}

func (s *session) transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	detail := err.Error()
	if ue, ok := errors.AsType[*url.Error](err); ok {
		detail = ue.Err.Error()
	}
	return &gitprovider.Error{Kind: gitprovider.KindUnreachable, Detail: detail,
		Message: fmt.Sprintf("the registry %s cannot be reached; check the web UI's outbound HTTPS access", s.ref.Host)}
}

// parseChallenge parses a WWW-Authenticate header such as
// `Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:a/b:pull"`.
func parseChallenge(h string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	params := map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; {
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		key = strings.ToLower(strings.TrimSpace(key))
		var val string
		if strings.HasPrefix(after, `"`) {
			end := strings.Index(after[1:], `"`)
			if end < 0 {
				break
			}
			val, rest = after[1:end+1], after[end+2:]
		} else {
			val, rest, _ = strings.Cut(after, ",")
		}
		params[key] = val
		rest = strings.TrimLeft(rest, ", ")
	}
	return strings.ToLower(scheme), params
}
