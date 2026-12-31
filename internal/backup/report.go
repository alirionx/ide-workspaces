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
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Exit codes of restic (checked with 0.20.0).
const (
	exitNoRepository  = 10
	exitLocked        = 11
	exitWrongPassword = 12
	exitInterrupted   = 130
	// exitNotEmpty is the restore script's own code: the volume already holds files.
	exitNotEmpty = 90
)

// PageSize is how many snapshots one Job reports: a termination message holds 4096 bytes.
const PageSize = 30

// MaxListed is how many backups of a user the operator lists at most from a bucket, the newest
// first: every one is a resource that operator and web UI keep in memory (FP14-F-03).
const MaxListed = 500

// Snapshot is a snapshot of ide-workspaces found in a repository (FP14-F-04).
type Snapshot struct {
	ID        string
	Time      time.Time
	Scheduled bool
	Size      int64
	Workspace string
}

// Report is what a backup Job wrote into its termination message: one "key value" line per fact.
// The content of a repository belongs to the user, so everything is parsed as untrusted input.
type Report struct {
	// Complete is false while the message has neither a result nor a failure, e.g. because the
	// container was killed.
	Complete bool
	// SnapshotID and Size describe a written backup; Unreadable counts files left out.
	SnapshotID string
	Size       int64
	Unreadable int
	// Kept lists the scheduled snapshots of the workspace left after the retention; nil when the
	// retention did not run, KeptError says why.
	Kept      []string
	KeptError string
	// Snapshots is one page of the repository's snapshots, Total how many there are.
	Snapshots []Snapshot
	Total     int
	// Failed and Code are set when the Job failed, Detail holds restic's last messages.
	Failed bool
	Code   int
	Detail string
}

var snapshotIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ParseReport reads a termination message; it skips lines it does not understand.
func ParseReport(message string) Report {
	var r Report
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "ok":
			r.Complete = true
		case "snapshot":
			if snapshotIDPattern.MatchString(value) {
				r.SnapshotID = value
			}
		case "size":
			r.Size = nonNegative(value)
		case "unreadable":
			r.Unreadable = int(min(nonNegative(value), 1<<30))
		case "kept":
			r.Kept = []string{}
			for id := range strings.FieldsSeq(value) {
				if snapshotIDPattern.MatchString(id) {
					r.Kept = append(r.Kept, id)
				}
			}
		case "retention-failed":
			r.KeptError = value
		case "total":
			r.Total = int(min(nonNegative(value), 1<<30))
		case "found":
			if s, ok := parseSnapshot(value); ok {
				r.Snapshots = append(r.Snapshots, s)
			}
		case "failed":
			r.Complete, r.Failed = true, true
			r.Code, _ = strconv.Atoi(value)
			r.Detail = strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			return r
		}
	}
	return r
}

// parseSnapshot reads "<id> <time> <manual|scheduled> <size> <host>".
func parseSnapshot(s string) (Snapshot, bool) {
	f := strings.Fields(s)
	if len(f) != 5 || !snapshotIDPattern.MatchString(f[0]) {
		return Snapshot{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, f[1])
	if err != nil {
		return Snapshot{}, false
	}
	return Snapshot{
		ID: f[0], Time: at.UTC().Truncate(time.Second), Scheduled: f[2] == "scheduled",
		Size: nonNegative(f[3]), Workspace: f[4],
	}, true
}

func nonNegative(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// causes maps parts of restic's messages to an explanation (FP14-F-03). restic repeats failed
// requests for minutes, so the scripts stop it and the cause is in the message it repeated.
var causes = []struct{ part, message string }{
	{"wrong password or no key found", msgWrongPassword},
	{"config already initialized", msgWrongPassword},
	{"Access Key Id you provided does not exist", "access denied: the S3 server does not know the access key"},
	{"InvalidAccessKeyId", "access denied: the S3 server does not know the access key"},
	{"request signature we calculated does not match", "access denied: the secret key is wrong"},
	{"SignatureDoesNotMatch", "access denied: the secret key is wrong"},
	{"bucket does not exist", "the bucket does not exist; create it at the S3 provider first"},
	{"NoSuchBucket", "the bucket does not exist; create it at the S3 provider first"},
	{"Access Denied", msgDenied},
	{"AccessDenied", msgDenied},
	{"Forbidden", msgDenied},
	{"no such host", "the endpoint cannot be reached: its name does not exist"},
	{"server misbehaving", "the endpoint cannot be reached: its name cannot be resolved"},
	{"x509:", "the endpoint's certificate is not trusted; if a private CA signed it, add the CA certificate to the target"},
	// These follow "x509:" in the same message, so they win over it.
	{"certificate is valid for", "the endpoint's certificate is for another host name"},
	{"certificate has expired", "the endpoint's certificate has expired or is not valid yet"},
	{"HTTP response to HTTPS client", "the endpoint does not speak https"},
	{"connection refused", "the endpoint cannot be reached: the connection was refused"},
	{"i/o timeout", msgTimeout},
	{"deadline exceeded", msgTimeout},
	{"no route to host", msgTimeout},
	{"network is unreachable", msgTimeout},
	{"no space left on device", "the volume is full"},
}

const (
	msgWrongPassword = "there already is a repository with another password; enter its password to connect it, or choose another prefix"
	msgDenied        = "access denied: the keys may not read and write this bucket"
	msgTimeout       = "the endpoint cannot be reached: it does not answer; servers at private addresses must be allowed by an admin"
	maxDetail        = 300
)

// Explain returns an understandable message for a failed report (FP14-F-03). Unknown causes keep
// the last line of restic; the caller redacts the text.
func (r Report) Explain() string {
	switch r.Code {
	case exitNoRepository:
		return "there is no backup repository in this bucket and prefix"
	case exitWrongPassword:
		return msgWrongPassword
	case exitLocked:
		return "the repository is locked by another process; try again later"
	case exitNotEmpty:
		return "the home volume is not empty; a backup is restored only into a new volume"
	}
	// The scripts end restic when it does not get through; the last cause it named counts.
	best, message := -1, ""
	for _, c := range causes {
		if i := strings.LastIndex(r.Detail, c.part); i > best {
			best, message = i, c.message
		}
	}
	if best >= 0 {
		return message
	}
	// The scripts ended restic before it could name a cause: a firewall or NetworkPolicy drops the
	// connection silently.
	if r.Code == exitInterrupted {
		return msgTimeout
	}
	last := ""
	for line := range strings.SplitSeq(r.Detail, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			last = line
		}
	}
	if last == "" {
		return fmt.Sprintf("restic failed with exit code %d", r.Code)
	}
	if len(last) > maxDetail {
		last = strings.ToValidUTF8(last[:maxDetail], "") + "…"
	}
	return fmt.Sprintf("restic failed with exit code %d: %s", r.Code, last)
}
