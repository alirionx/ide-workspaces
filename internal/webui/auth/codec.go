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

// Package auth holds the authentication building blocks of the web UI (FP-4): encrypted cookies
// and tokens, password hashes, rate limits, redirect validation, sessions, and the HTTP handlers
// for sign-in and workspace access (ADR-0002, ADR-0003, ADR-0007).
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Purpose separates the kinds of sealed values: each purpose has its own key, derived from the
// master key, so a value sealed for one purpose never opens as another (a workspace cookie is no
// app session, a callback token no workspace cookie).
type Purpose string

// The purposes of the web UI.
const (
	PurposeSession    Purpose = "ide-workspaces app session v1"
	PurposeWorkspace  Purpose = "ide-workspaces workspace cookie v1"
	PurposeCallback   Purpose = "ide-workspaces callback token v1"
	PurposeOIDCState  Purpose = "ide-workspaces oidc state v1"
	PurposeOnboarding Purpose = "ide-workspaces onboarding v1"
)

// MasterKeyLength is the length of the master key in bytes.
const MasterKeyLength = 32

// Errors of Open. Callers treat both the same way (no valid value); the distinction is for logs
// and tests.
var (
	ErrInvalid = errors.New("invalid or tampered value")
	ErrExpired = errors.New("expired value")
)

// Codec seals values into URL-safe strings with AES-256-GCM (authenticated encryption) and opens
// them again. It keeps no state besides the keys, so every replica with the same master key opens
// what another replica sealed (FP4-F-08, NF-25).
type Codec struct {
	keys map[Purpose]cipher.AEAD
}

// NewCodec derives one key per purpose from the master key with HKDF-SHA256.
func NewCodec(master []byte) (*Codec, error) {
	if len(master) != MasterKeyLength {
		return nil, fmt.Errorf("the master key must have %d bytes, not %d", MasterKeyLength, len(master))
	}
	c := &Codec{keys: map[Purpose]cipher.AEAD{}}
	for _, p := range []Purpose{PurposeSession, PurposeWorkspace, PurposeCallback, PurposeOIDCState, PurposeOnboarding} {
		key, err := hkdf.Key(sha256.New, master, nil, string(p), 32)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		c.keys[p] = aead
	}
	return c, nil
}

// envelope carries the expiry next to the payload, so Open can reject expired values for every
// purpose alike.
type envelope struct {
	Expires int64           `json:"exp"`
	Data    json.RawMessage `json:"d"`
}

// Seal encrypts v (as JSON) for a purpose, valid until expires.
func (c *Codec) Seal(p Purpose, v any, expires time.Time) (string, error) {
	aead, ok := c.keys[p]
	if !ok {
		return "", fmt.Errorf("unknown purpose %q", p)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(envelope{Expires: expires.Unix(), Data: data})
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, plain, []byte(p))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open decrypts a value sealed for purpose p into v. It returns ErrInvalid for anything that was
// not sealed with this key and purpose, and ErrExpired once the expiry has passed.
func (c *Codec) Open(p Purpose, s string, now time.Time, v any) error {
	aead, ok := c.keys[p]
	if !ok {
		return fmt.Errorf("unknown purpose %q", p)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return ErrInvalid
	}
	nonce, ciphertext := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ciphertext, []byte(p))
	if err != nil {
		return ErrInvalid
	}
	var env envelope
	if err := json.Unmarshal(plain, &env); err != nil {
		return ErrInvalid
	}
	if now.Unix() >= env.Expires {
		return ErrExpired
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		return ErrInvalid
	}
	return nil
}

// NewMasterKey returns a random master key.
func NewMasterKey() ([]byte, error) {
	key := make([]byte, MasterKeyLength)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// RandomString returns n random bytes, URL-safe base64 encoded: for CSRF tokens, OIDC state,
// nonces and generated passwords.
func RandomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
