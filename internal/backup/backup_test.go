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

package backup

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func target() Target {
	return Target{
		ID: "id1", Revision: "rev1", Endpoint: "https://s3.example.com", Region: "eu-1", Bucket: "backups", Prefix: "alice",
		AccessKey: "AKEXAMPLE", SecretKey: "example-secret", Password: "example-password", Create: true,
		UpdatedAt: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC),
	}
}

func TestTargetValidate_FP14_F_01(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Target)
		want   error
	}{
		{"valid", func(*Target) {}, nil},
		{"port", func(x *Target) { x.Endpoint = "https://s3.example.com:9000" }, nil},
		{"no region", func(x *Target) { x.Region = "" }, nil},
		{"nested prefix", func(x *Target) { x.Prefix = "team/alice_1.0" }, nil},
		{"http", func(x *Target) { x.Endpoint = "http://s3.example.com" }, ErrEndpoint},
		{"path", func(x *Target) { x.Endpoint = "https://s3.example.com/x" }, ErrEndpoint},
		{"slash", func(x *Target) { x.Endpoint = "https://s3.example.com/" }, ErrEndpoint},
		{"userinfo", func(x *Target) { x.Endpoint = "https://a:b@s3.example.com" }, ErrEndpoint},
		{"query", func(x *Target) { x.Endpoint = "https://s3.example.com?x=1" }, ErrEndpoint},
		{"empty endpoint", func(x *Target) { x.Endpoint = "" }, ErrEndpoint},
		{"region", func(x *Target) { x.Region = "eu 1" }, ErrRegion},
		{"bucket", func(x *Target) { x.Bucket = "Bad/Bucket" }, ErrBucket},
		{"short bucket", func(x *Target) { x.Bucket = "ab" }, ErrBucket},
		{"empty prefix", func(x *Target) { x.Prefix = "" }, ErrPrefix},
		{"parent prefix", func(x *Target) { x.Prefix = "a/../b" }, ErrPrefix},
		{"access key", func(x *Target) { x.AccessKey = "a b" }, ErrAccessKey},
		{"secret key", func(x *Target) { x.SecretKey = "" }, ErrSecretKey},
		{"password", func(x *Target) { x.Password = "a\nb" }, ErrPassword},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := target()
			tt.change(&x)
			if err := x.Validate(); !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

// testCA returns a self-signed CA certificate and its private key, both PEM.
func testCA(t *testing.T) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(kind string, b []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))
	}
	return encode("CERTIFICATE", der), encode("PRIVATE KEY", keyDER)
}

func TestNormalizeCA_FP14_F_01(t *testing.T) {
	cert, key := testCA(t)
	for _, tt := range []struct {
		name, in, want string
		ok             bool
	}{
		{"none", " \n", "", true},
		{"one", cert, cert, true},
		{"comments and Windows line ends", "my CA\r\n" + strings.ReplaceAll(cert, "\n", "\r\n") + "\r\nend", cert, true},
		{"two", cert + "\n" + cert, cert + cert, true},
		{"text", "my CA", "", false},
		{"private key", key, "", false},
		{"certificate and private key", cert + key, "", false},
		{"cut off", cert[:len(cert)/2], "", false},
		{"second one cut off", cert + cert[:len(cert)/2], "", false},
		{"not a certificate", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", "", false},
		{"too long", strings.Repeat(cert, maxCALength/len(cert)+1), "", false},
	} {
		got, err := NormalizeCA(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("%s: NormalizeCA = %q, %v", tt.name, got, err)
		}
	}

	// The target's CA is added to the one of the chart.
	x := target()
	x.CACertificate = cert
	if err := x.Validate(); err != nil {
		t.Error(err)
	}
	if got := string(x.Environment([]byte("PEM\n"))[EnvCA]); got != "PEM\n\n"+strings.TrimSpace(cert) {
		t.Errorf("%s = %q", EnvCA, got)
	}
	if got := string(x.Environment(nil)[EnvCA]); got != strings.TrimSpace(cert) {
		t.Errorf("%s without a chart CA = %q", EnvCA, got)
	}
	x.CACertificate = key
	if err := x.Validate(); !errors.Is(err, ErrCA) {
		t.Errorf("Validate with a private key = %v", err)
	}
}

func TestTargetEncoding_FP14_F_01(t *testing.T) {
	x := target()
	data, err := Encode(&x)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data)
	if err != nil || *got != x {
		t.Fatalf("Decode = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "{", "{}", `{"id":"a","revision":"b","endpoint":"http://x"}`} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Errorf("Decode(%q) succeeded", bad)
		}
	}
	env := x.Environment([]byte("PEM"))
	for key, want := range map[string]string{
		EnvRepository: "s3:https://s3.example.com/backups/alice", EnvPassword: "example-password", EnvRegion: "eu-1",
		EnvAccessKey: "AKEXAMPLE", EnvSecretKey: "example-secret", EnvCreate: "true", EnvCA: "PEM",
	} {
		if string(env[key]) != want {
			t.Errorf("%s = %q, want %q", key, env[key], want)
		}
	}
	x.Region, x.Create = "", false
	if env = x.Environment(nil); len(env) != 4 {
		t.Errorf("environment = %v", env)
	}
	if got := x.Redact("a example-secret b example-password c AKEXAMPLE"); got != "a [hidden] b [hidden] c [hidden]" {
		t.Errorf("Redact = %q", got)
	}
	o := x
	o.SecretKey = "other"
	if !x.SameLocation(o) {
		t.Error("other keys are the same location")
	}
	o.Prefix = "other"
	if x.SameLocation(o) {
		t.Error("another prefix is another location")
	}
}

func TestRandom_FP14_F_02(t *testing.T) {
	if a, b := NewPassword(), NewPassword(); a == b || len(a) < 26 {
		t.Fatalf("passwords of length %d and %d", len(a), len(b))
	}
	if a, b := NewID(), NewID(); a == b || len(a) != 16 {
		t.Fatalf("ids %q, %q", a, b)
	}
}

func TestSchedule_FP14_F_07(t *testing.T) {
	daily := idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupDaily, Hour: 3}
	weekly := idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupWeekly, Hour: 3, Weekday: 1}
	m := time.Duration(minute("ws-alice/web")) * time.Minute
	day := func(d int) time.Time { return time.Date(2026, 12, d, 3, 0, 0, 0, time.UTC).Add(m) }
	tests := []struct {
		name     string
		schedule idev1alpha1.BackupSchedule
		at, want time.Time
	}{
		{"later today", daily, day(27).Add(-time.Minute), day(27)},
		{"exactly now is over", daily, day(27), day(28)},
		{"other time zone", daily, day(27).In(time.FixedZone("x", 11*3600)), day(28)},
		// 2026-12-27 is a Sunday.
		{"next Monday", weekly, day(27), day(28)},
		{"a week later", weekly, day(28), time.Date(2027, 1, 4, 3, 0, 0, 0, time.UTC).Add(m)},
	}
	for _, tt := range tests {
		if got := Next(tt.schedule, "ws-alice/web", tt.at); !got.Equal(tt.want) {
			t.Errorf("%s: Next = %v, want %v", tt.name, got, tt.want)
		}
	}
	if !Matches(daily, "ws-alice/web", day(27)) || Matches(weekly, "ws-alice/web", day(27)) ||
		Matches(daily, "ws-alice/web", day(27).Add(time.Hour)) {
		t.Error("Matches does not follow the schedule")
	}
	minutes := map[int]bool{}
	for key := range strings.FieldsSeq("a b c d e f g h i j k l") {
		minutes[minute(key)] = true
	}
	if len(minutes) < 6 {
		t.Errorf("the workspaces start in only %d minutes", len(minutes))
	}
}

func TestParseReport_FP14_F_05(t *testing.T) {
	r := ParseReport("snapshot 506c7576aabbccdd\nsize 1234\nunreadable 2\nkept 506c7576aabbccdd zz 0123456789abcdef\nok\n")
	if !r.Complete || r.Failed || r.SnapshotID != "506c7576aabbccdd" || r.Size != 1234 || r.Unreadable != 2 ||
		!slices.Equal(r.Kept, []string{"506c7576aabbccdd", "0123456789abcdef"}) {
		t.Fatalf("report = %+v", r)
	}
	if r = ParseReport("snapshot ../x\nsize -5\n"); r.Complete || r.SnapshotID != "" || r.Size != 0 || r.Kept != nil {
		t.Fatalf("damaged report = %+v", r)
	}
	r = ParseReport("total 2\nfound 506c7576aabbccdd 2026-12-27T01:26:03.931890223+01:00 scheduled 5 web\n" +
		"found short 2026-12-27T00:26:03Z manual 5 web\nfound 506c7576aabbccdd never manual 5 web\nok")
	want := Snapshot{ID: "506c7576aabbccdd", Time: time.Date(2026, 12, 27, 0, 26, 3, 0, time.UTC), Scheduled: true, Size: 5, Workspace: "web"}
	if r.Total != 2 || len(r.Snapshots) != 1 || r.Snapshots[0] != want {
		t.Fatalf("list = %+v", r)
	}
}

// TestExplain_FP14_F_03 uses messages of restic 0.20.0 against versitygw (2026-12-27).
func TestExplain_FP14_F_03(t *testing.T) {
	const stopped = "\nsignal terminated received, cleaning up\nFatal: unable to open config file: context canceled\ns3:https://s3/b/p"
	tests := []struct{ report, want string }{
		{"failed 10\n", "no backup repository"},
		{"failed 11\n", "locked"},
		{"failed 12\nFatal: wrong password or no key found", "another password"},
		{"failed 90\n", "not empty"},
		{"failed 1\nFatal: create key in repository failed: repository master key and config already initialized", "another password"},
		{"failed 130\nStat(<config/>) returned error, retrying after 10s: Stat: The AWS Access Key Id you provided does not exist in our records." + stopped, "does not know the access key"},
		{"failed 130\nStat: The request signature we calculated does not match the signature you provided." + stopped, "secret key is wrong"},
		{"failed 130\nStat: The specified bucket does not exist." + stopped, "bucket does not exist"},
		{"failed 130\nGet \"https://x/\": dial tcp: lookup x: no such host" + stopped, "name does not exist"},
		{"failed 130\ndial tcp 10.0.0.1:443: i/o timeout" + stopped, "does not answer"},
		{"failed 130\ntls: failed to verify certificate: x509: certificate signed by unknown authority" + stopped, "certificate is not trusted"},
		{"failed 130\nx509: certificate is valid for a.example, not s3.example" + stopped, "another host name"},
		{"failed 130\nx509: certificate has expired or is not yet valid" + stopped, "has expired"},
		// A NetworkPolicy drops the connection: restic is stopped before its first message.
		{"failed 130" + stopped, "does not answer; servers at private addresses"},
		{"failed 1\nfirst\nsomething new", "exit code 1: something new"},
		{"failed 7", "exit code 7"},
		{"failed 1\n" + strings.Repeat("ä", 400), "…"},
	}
	for _, tt := range tests {
		r := ParseReport(tt.report)
		if got := r.Explain(); !r.Failed || !strings.Contains(got, tt.want) {
			t.Errorf("Explain(%q) = %q, want %q", tt.report, got, tt.want)
		}
	}
}
