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
	"errors"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func testCodec(t *testing.T) *Codec {
	t.Helper()
	c, err := NewCodec([]byte(strings.Repeat("k", MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type payload struct {
	User string `json:"u"`
}

func TestCodecRoundTrip_FP4_F_08(t *testing.T) {
	c := testCodec(t)
	sealed, err := c.Seal(PurposeSession, payload{User: "alice"}, testNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "alice") {
		t.Error("the sealed value shows the payload")
	}
	var got payload
	if err := c.Open(PurposeSession, sealed, testNow, &got); err != nil || got.User != "alice" {
		t.Fatalf("Open = %v, %+v", err, got)
	}

	// Another replica with the same master key opens it.
	other := testCodec(t)
	if err := other.Open(PurposeSession, sealed, testNow, &got); err != nil {
		t.Errorf("another codec with the same key: %v", err)
	}
}

func TestCodecRejects_FP4_F_09(t *testing.T) {
	c := testCodec(t)
	sealed, err := c.Seal(PurposeWorkspace, payload{User: "alice"}, testNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := NewCodec([]byte(strings.Repeat("x", MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	flipped := []byte(sealed)
	flipped[len(flipped)/2] ^= 1

	tests := []struct {
		name    string
		codec   *Codec
		purpose Purpose
		value   string
		now     time.Time
		want    error
	}{
		{"expired", c, PurposeWorkspace, sealed, testNow.Add(time.Minute), ErrExpired},
		{"other purpose", c, PurposeSession, sealed, testNow, ErrInvalid},
		{"other key", otherKey, PurposeWorkspace, sealed, testNow, ErrInvalid},
		{"tampered", c, PurposeWorkspace, string(flipped), testNow, ErrInvalid},
		{"garbage", c, PurposeWorkspace, "not-base64!", testNow, ErrInvalid},
		{"too short", c, PurposeWorkspace, "abcd", testNow, ErrInvalid},
		{"empty", c, PurposeWorkspace, "", testNow, ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got payload
			if err := tt.codec.Open(tt.purpose, tt.value, tt.now, &got); !errors.Is(err, tt.want) {
				t.Errorf("Open = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCodecKeyLength(t *testing.T) {
	if _, err := NewCodec([]byte("short")); err == nil {
		t.Error("a short master key was accepted")
	}
	key, err := NewMasterKey()
	if err != nil || len(key) != MasterKeyLength {
		t.Fatalf("NewMasterKey = %d bytes, %v", len(key), err)
	}
	if _, err := testCodec(t).Seal("unknown", payload{}, testNow); err == nil {
		t.Error("an unknown purpose was accepted")
	}
}

func TestPassword_FP4_F_01(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash format: %s", hash)
	}
	if !VerifyPassword(hash, "correct horse battery") {
		t.Error("the right password does not match")
	}
	for _, wrong := range []string{"correct horse batterY", "", strings.Repeat("a", 300)} {
		if VerifyPassword(hash, wrong) {
			t.Errorf("%q matches", wrong)
		}
	}
	other, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if other == hash {
		t.Error("two hashes of the same password are equal (no salt)")
	}
	for _, malformed := range []string{
		"", "plain", "$argon2i$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=18$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=19456,t=2,p=1$!!$aGFzaA",
		"$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$",
	} {
		if VerifyPassword(malformed, "correct horse battery") {
			t.Errorf("malformed hash %q matches", malformed)
		}
	}
}

// TestPasswordHashingBounded checks that argon2id runs in at most maxConcurrentHashes slots, so
// parallel sign-ins cannot exhaust the memory limit (FP6-F-05).
func TestPasswordHashingBounded(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for range maxConcurrentHashes {
		hashSlots <- struct{}{}
	}
	done := make(chan bool)
	go func() { done <- VerifyPassword(hash, "correct horse battery") }()
	select {
	case <-done:
		t.Fatal("VerifyPassword ran although every hash slot was taken")
	case <-time.After(100 * time.Millisecond):
	}
	<-hashSlots
	select {
	case ok := <-done:
		if !ok {
			t.Error("VerifyPassword = false, want true")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("VerifyPassword did not run after a slot was freed")
	}
	for range maxConcurrentHashes - 1 {
		<-hashSlots
	}
}

func TestPasswordPolicy_FP4_F_01(t *testing.T) {
	tests := []struct {
		password string
		ok       bool
	}{
		{"short", false},
		{"elevenchars", false},
		{"twelve chars", true},
		{"äöüäöüäöüäöü", true}, // 12 characters, 24 bytes
		{strings.Repeat("a", 257), false},
	}
	for _, tt := range tests {
		if err := CheckPasswordPolicy(tt.password); (err == nil) != tt.ok {
			t.Errorf("CheckPasswordPolicy(%q) = %v, want ok=%v", tt.password, err, tt.ok)
		}
	}
}

func TestLimiter_FP4_F_14(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	for i := range 3 {
		if !l.Add("1.2.3.4", testNow) {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	if l.Allowed("1.2.3.4", testNow) || l.Add("1.2.3.4", testNow) {
		t.Error("the fourth attempt was allowed")
	}
	if !l.Allowed("5.6.7.8", testNow) {
		t.Error("another key is limited")
	}
	if got := l.RetryAfter("1.2.3.4", testNow.Add(20*time.Second)); got != 40*time.Second {
		t.Errorf("RetryAfter = %v", got)
	}
	if !l.Allowed("1.2.3.4", testNow.Add(time.Minute)) || !l.Add("1.2.3.4", testNow.Add(time.Minute)) {
		t.Error("a new window is still limited")
	}
	l.Reset("1.2.3.4")
	if l.RetryAfter("1.2.3.4", testNow) != 0 {
		t.Error("Reset kept the window")
	}
}

func TestLimiterBoundedMemory(t *testing.T) {
	l := NewLimiter(1, time.Minute)
	for i := range maxLimiterKeys + 10 {
		l.Add(strings.Repeat("k", 1)+string(rune(i)), testNow)
	}
	if len(l.windows) > maxLimiterKeys {
		t.Errorf("%d keys held", len(l.windows))
	}
}

// TestRedirectTargets_FP4_F_16 is the table of ADR-0007: foreign hosts, non-workspace hosts, http
// and protocol-relative paths are refused.
func TestRedirectTargets_FP4_F_16(t *testing.T) {
	const base = "ide.example.org"
	workspace := []struct {
		rd       string
		wantPath string
		ok       bool
	}{
		{"https://alice-backend.ide.example.org/", "/", true},
		{"https://alice-backend.ide.example.org/?folder=/home/coder", "/?folder=/home/coder", true},
		{"https://ALICE-backend.ide.example.org/x", "/x", true},
		{"https://alice-backend.ide.example.org", "/", true},
		{"http://alice-backend.ide.example.org/", "", false},
		{"https://evil.example/", "", false},
		{"https://alice-backend.ide.example.org.evil.example/", "", false},
		{"https://app.ide.example.org/", "", false},
		{"https://a.b.ide.example.org/", "", false},
		{"https://alice-backend.ide.example.org:8443/", "", false},
		{"https://user@alice-backend.ide.example.org/", "", false},
		{"//alice-backend.ide.example.org/", "", false},
		{"/relative", "", false},
		{"javascript:alert(1)", "", false},
		{"https://alice-backend.ide.example.org\\@evil.example/", "", false},
		{"https://alice-backend.ide.example.org/\t/x", "", false},
		{"", "", false},
		{"https://alice-backend.ide.example.org/" + strings.Repeat("a", 3000), "", false},
	}
	for _, tt := range workspace {
		got, err := ParseWorkspaceTarget(tt.rd, base)
		if (err == nil) != tt.ok {
			t.Errorf("ParseWorkspaceTarget(%q) = %+v, %v; want ok=%v", tt.rd, got, err, tt.ok)
			continue
		}
		if tt.ok && (got.Path != tt.wantPath || got.Host != "alice-backend.ide.example.org" ||
			got.Username != "alice" || got.Workspace != "backend") {
			t.Errorf("ParseWorkspaceTarget(%q) = %+v", tt.rd, got)
		}
	}

	callback := []struct {
		rd   string
		want string
		ok   bool
	}{
		{"", "/", true},
		{"/", "/", true},
		{"/?folder=/home/coder/project", "/?folder=/home/coder/project", true},
		{"/a/b#frag", "/a/b#frag", true},
		{"//evil.example", "", false},
		{"/\\evil.example", "", false},
		{"\\\\evil.example", "", false},
		{"https://evil.example/", "", false},
		{"http://alice-backend.ide.example.org/", "", false},
		{"evil.example", "", false},
		{"/\t/evil.example", "", false},
		{"/\n/evil.example", "", false},
		{"javascript:alert(1)", "", false},
	}
	for _, tt := range callback {
		got, err := ParseCallbackPath(tt.rd)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseCallbackPath(%q) = %q, %v; want %q, ok=%v", tt.rd, got, err, tt.want, tt.ok)
		}
	}
}
