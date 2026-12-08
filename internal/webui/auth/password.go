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

package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// MinPasswordLength is the minimum length of a local password in characters (FP4-F-01).
const MinPasswordLength = 12

// maxPasswordLength bounds the work of hashing an attacker-chosen input.
const maxPasswordLength = 256

// argon2id parameters: the OWASP recommendation of 19 MiB memory, two passes, one lane. They are
// stored in every hash, so changing them later keeps old hashes valid.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonSaltLen = 16
	argonKeyLen  = 32
)

// maxConcurrentHashes bounds the argon2id computations running at once in one replica. Each one
// takes argonMemory (19 MiB), and sign-in hashes even for unknown users, so without a bound a
// burst of parallel sign-ins could exceed the web UI's memory limit and end the process, and
// /authz with it (FP6-F-05, NF-03). Further callers wait for a free slot.
const maxConcurrentHashes = 4

var hashSlots = make(chan struct{}, maxConcurrentHashes)

// idKey runs argon2.IDKey in one of the hashSlots.
func idKey(password, salt []byte, passes, memory uint32, threads uint8, keyLen uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(password, salt, passes, memory, threads, keyLen)
}

// ErrPasswordPolicy is wrapped by every error of CheckPasswordPolicy.
var ErrPasswordPolicy = errors.New("password does not meet the policy")

// CheckPasswordPolicy checks a new password: at least MinPasswordLength characters.
func CheckPasswordPolicy(password string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLength:
		return fmt.Errorf("%w: it needs at least %d characters", ErrPasswordPolicy, MinPasswordLength)
	case len(password) > maxPasswordLength:
		return fmt.Errorf("%w: it may have at most %d bytes", ErrPasswordPolicy, maxPasswordLength)
	}
	return nil
}

// HashPassword returns the argon2id hash of a password in the PHC string format,
// $argon2id$v=19$m=…,t=…,p=…$<salt>$<hash>.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := idKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches an argon2id hash of HashPassword. Malformed
// hashes and overlong passwords never match.
func VerifyPassword(hash, password string) bool {
	if len(password) > maxPasswordLength {
		return false
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, passes uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil ||
		memory == 0 || memory > 1024*1024 || passes == 0 || passes > 16 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 128 {
		return false
	}
	got := idKey([]byte(password), salt, passes, memory, threads, uint32(len(want))) //nolint:gosec // bounded above
	return subtle.ConstantTimeCompare(got, want) == 1
}
