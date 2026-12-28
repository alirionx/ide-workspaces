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

// Package backup holds what the web UI and the operator share about backups (FP-14, ADR-0022): a
// user's backup target in the Secret user-<username>-backup and its validation, the schedule, and
// the report a backup Job leaves in its termination message.
package backup

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	// DataKey is the key of the target, as JSON, in the Secret user-<username>-backup.
	DataKey = "target.json"

	maxEndpointLength = 253
	maxPrefixLength   = 200
	maxKeyLength      = 256
	maxPasswordLength = 1024
	maxCALength       = 32 << 10
)

// Keys of the copy ws-backup-credentials, which are the environment of the backup Jobs.
const (
	EnvRepository = "RESTIC_REPOSITORY"
	EnvPassword   = "RESTIC_PASSWORD"
	EnvAccessKey  = "AWS_ACCESS_KEY_ID"
	EnvSecretKey  = "AWS_SECRET_ACCESS_KEY" //nolint:gosec // G101: the name of the variable, not a secret
	EnvRegion     = "AWS_DEFAULT_REGION"
	// EnvCreate is "true" when the check may create a missing repository (FP14-F-03).
	EnvCreate = "BACKUP_CREATE"
	// EnvCA holds extra CA certificates (PEM) for the S3 server (FP14-F-13).
	EnvCA = "BACKUP_CA_PEM"
)

// Target is a user's S3 target with the keys and the encryption password (FP14-F-01, FP14-F-02).
type Target struct {
	// ID identifies the target and stays when the keys change; a new target gets a new ID.
	ID string `json:"id"`
	// Revision changes with every write, so the operator checks the target again.
	Revision string `json:"revision"`
	// Endpoint is https://host[:port].
	Endpoint string `json:"endpoint"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket"`
	Prefix   string `json:"prefix"`
	// CACertificate holds CA certificates (PEM) that signed the endpoint's certificate, trusted in
	// addition to the public ones and those of the chart; empty without a private CA.
	CACertificate string `json:"caCertificate,omitempty"`

	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	Password  string `json:"password"`
	// Create allows creating the repository; false for a target connected with an existing password.
	Create bool `json:"create,omitempty"`

	UpdatedAt time.Time `json:"updatedAt"`
}

var (
	bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)
	prefixPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)
	hostPattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)
)

// Validation errors; their messages are shown to users.
var (
	ErrEndpoint  = errors.New("endpoint must be an https URL without a path, such as https://s3.example.com")
	ErrRegion    = errors.New("region may only have letters, digits, dashes and underscores, at most 64 characters")
	ErrBucket    = errors.New("bucket must be 3-63 lowercase letters, digits, dots or dashes")
	ErrPrefix    = fmt.Errorf("prefix must be names of letters, digits, dots, dashes and underscores separated by /, at most %d characters", maxPrefixLength)
	ErrAccessKey = fmt.Errorf("access key is required, at most %d characters, without spaces", maxKeyLength)
	ErrSecretKey = fmt.Errorf("secret key is required, at most %d characters, without spaces", maxKeyLength)
	ErrCA        = fmt.Errorf("CA certificate must be one or more certificates in PEM format and nothing else, at most %d KiB", maxCALength>>10)
	ErrPassword  = fmt.Errorf("password is required, at most %d characters, without line breaks", maxPasswordLength)
)

// Validate checks a target as FP14-F-01 requires.
func (t Target) Validate() error {
	var errs []error
	if !validEndpoint(t.Endpoint) {
		errs = append(errs, ErrEndpoint)
	}
	if !regionPattern.MatchString(t.Region) {
		errs = append(errs, ErrRegion)
	}
	if !bucketPattern.MatchString(t.Bucket) {
		errs = append(errs, ErrBucket)
	}
	if len(t.Prefix) > maxPrefixLength || !prefixPattern.MatchString(t.Prefix) {
		errs = append(errs, ErrPrefix)
	}
	if !validKey(t.AccessKey) {
		errs = append(errs, ErrAccessKey)
	}
	if !validKey(t.SecretKey) {
		errs = append(errs, ErrSecretKey)
	}
	if t.Password == "" || len(t.Password) > maxPasswordLength || strings.ContainsFunc(t.Password, unicode.IsControl) {
		errs = append(errs, ErrPassword)
	}
	if _, err := NormalizeCA(t.CACertificate); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// NormalizeCA returns the certificates of a PEM text without the comments around them, "" for an
// empty text. Anything but certificates is refused, above all a private key pasted by mistake.
func NormalizeCA(text string) (string, error) {
	if len(text) > maxCALength {
		return "", ErrCA
	}
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	var out strings.Builder
	blocks := 0
	for rest := []byte(text); ; blocks++ {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return "", ErrCA
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "", ErrCA
		}
		out.Write(pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes}))
	}
	// pem.Decode skips damaged blocks; they must not get lost silently.
	if blocks == 0 || strings.Count(text, "-----BEGIN") != blocks {
		return "", ErrCA
	}
	return out.String(), nil
}

func validEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && len(endpoint) <= maxEndpointLength && u.Scheme == "https" && hostPattern.MatchString(u.Host) &&
		endpoint == "https://"+u.Host
}

func validKey(key string) bool {
	return key != "" && len(key) <= maxKeyLength &&
		!strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// SameLocation reports whether two targets point to the same repository.
func (t Target) SameLocation(o Target) bool {
	return t.Endpoint == o.Endpoint && t.Bucket == o.Bucket && t.Prefix == o.Prefix
}

// Repository returns the target as restic writes it.
func (t Target) Repository() string {
	return "s3:" + t.Endpoint + "/" + t.Bucket + "/" + t.Prefix
}

// Environment returns the data of the copy ws-backup-credentials; ca holds the extra CA
// certificates (PEM) of the chart, if any, to which the target's own are added.
func (t Target) Environment(ca []byte) map[string][]byte {
	env := map[string][]byte{
		EnvRepository: []byte(t.Repository()),
		EnvPassword:   []byte(t.Password),
		EnvAccessKey:  []byte(t.AccessKey),
		EnvSecretKey:  []byte(t.SecretKey),
	}
	if t.Region != "" {
		env[EnvRegion] = []byte(t.Region)
	}
	if t.Create {
		env[EnvCreate] = []byte("true")
	}
	if trusted := strings.TrimSpace(string(ca) + "\n" + t.CACertificate); trusted != "" {
		env[EnvCA] = []byte(trusted)
	}
	return env
}

// Redact removes the target's secrets from a text, such as an error of restic (hard rule 10).
func (t Target) Redact(s string) string {
	for _, secret := range []string{t.SecretKey, t.Password, t.AccessKey} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[hidden]")
		}
	}
	return s
}

// Decode reads the target of a Secret's DataKey; it refuses an incomplete one.
func Decode(data []byte) (*Target, error) {
	t := &Target{}
	if err := json.Unmarshal(data, t); err != nil {
		// The JSON error may quote the content.
		return nil, errors.New("the backup target cannot be read")
	}
	if t.ID == "" || t.Revision == "" {
		return nil, errors.New("the backup target is incomplete")
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return t, nil
}

// Encode writes a target for a Secret's DataKey.
func Encode(t *Target) ([]byte, error) {
	return json.Marshal(t) //nolint:gosec // G117: written into a Secret only
}

// NewID returns a random identifier for Target.ID and Target.Revision.
func NewID() string { return strings.ToLower(rand.Text()[:16]) }

// NewPassword returns a random encryption password with at least 128 bits (FP14-F-02).
func NewPassword() string { return rand.Text() }
