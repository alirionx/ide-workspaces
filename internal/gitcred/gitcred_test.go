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

package gitcred

import (
	"strings"
	"testing"
	"time"
)

func TestValidateHost_FP13_F_01(t *testing.T) {
	tests := []struct {
		host string
		ok   bool
	}{
		{"github.com", true},
		{"git.example.com:3000", true},
		{"localhost", true},
		{"a-b.c1.example", true},
		{"10.0.0.1:443", true},
		{"", false},
		{"GitHub.com", false},
		{"https://github.com", false},
		{"github.com/org", false},
		{"user@github.com", false},
		{"-github.com", false},
		{"github-.com", false},
		{"github..com", false},
		{"github.com:", false},
		{"github.com:0", false},
		{"github.com:65536", false},
		{"github.com:123456", false},
		{strings.Repeat("a.", 127) + "a", false},
	}
	for _, tt := range tests {
		if err := ValidateHost(tt.host); (err == nil) != tt.ok {
			t.Errorf("ValidateHost(%q) = %v, want ok %v", tt.host, err, tt.ok)
		}
	}
}

func TestValidateUsernameAndToken_FP13_F_01(t *testing.T) {
	users := []struct {
		v  string
		ok bool
	}{
		{"alice", true},
		{"Alice Smith", true},
		{"x-access-token", true},
		{"", false},
		{"a\nb", false},
		{strings.Repeat("a", MaxUsernameLength), true},
		{strings.Repeat("a", MaxUsernameLength+1), false},
	}
	for _, tt := range users {
		if err := ValidateUsername(tt.v); (err == nil) != tt.ok {
			t.Errorf("ValidateUsername(%q) = %v, want ok %v", tt.v, err, tt.ok)
		}
	}
	tokens := []struct {
		v  string
		ok bool
	}{
		{"github_pat_11ABC", true},
		{"p@ss:w/rd?#%", true},
		{"", false},
		{"two words", false},
		{"line\n", false},
		{"tab\t", false},
		{strings.Repeat("t", MaxTokenLength), true},
		{strings.Repeat("t", MaxTokenLength+1), false},
	}
	for _, tt := range tokens {
		if err := ValidateToken(tt.v); (err == nil) != tt.ok {
			t.Errorf("ValidateToken(%q) = %v, want ok %v", tt.v, err, tt.ok)
		}
	}
}

func TestEncodeDecode_FP13_F_02(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	in := []Entry{
		{Host: "gitea.example.com", Username: "bob", Token: "t2", UpdatedAt: at},
		{Host: "github.com", Username: "alice", Token: "t1", UpdatedAt: at},
	}
	data, err := Encode([]Entry{in[1], in[0]})
	if err != nil {
		t.Fatal(err)
	}
	out, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0] != in[0] || out[1] != in[1] {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
	if got, err := Decode(nil); err != nil || got != nil {
		t.Errorf("Decode(nil) = %v, %v", got, err)
	}
	if _, err := Decode([]byte("{")); err == nil {
		t.Error("Decode of broken JSON must fail")
	}
}

func TestStore_FP13_F_05(t *testing.T) {
	//nolint:gosec // G101: test fixtures, not credentials
	got := string(Store([]Entry{
		{Host: "github.com", Username: "alice", Token: "github_pat_1"},
		{Host: "gitea.example.com:3000", Username: "bob smith", Token: "p@ss:w/rd?#%"},
		{Host: "https://bad", Username: "x", Token: "y"},
		{Host: "evil.example", Username: "x", Token: "y\nhttps://a:b@c"},
	}))
	want := "https://bob%20smith:p%40ss%3Aw%2Frd%3F%23%25@gitea.example.com:3000\n" +
		"https://alice:github_pat_1@github.com\n"
	if got != want {
		t.Errorf("Store() =\n%s\nwant\n%s", got, want)
	}
	if got := Store(nil); len(got) != 0 {
		t.Errorf("Store(nil) = %q, want empty", got)
	}
}
