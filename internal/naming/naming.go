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

// Package naming is the only place where ide-workspaces computes names: usernames, workspace
// names, namespaces, hosts, child resource names and labels (FP1-F-03, requirements section 4
// "Naming rules"). All functions are pure.
package naming

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Patterns and limits of the naming rules. The CRDs in api/v1alpha1 repeat the patterns in their
// CEL rules; a test keeps both in sync.
const (
	// UsernamePattern allows 2-20 lowercase letters and digits starting with a letter. Usernames
	// have no dashes, so the first dash of a host ID always separates username and workspace name.
	UsernamePattern = `^[a-z][a-z0-9]{1,19}$`
	// WorkspaceNamePattern allows 1-36 lowercase letters, digits and dashes, starting with a
	// letter and ending with a letter or digit.
	WorkspaceNamePattern = `^[a-z]([a-z0-9-]{0,34}[a-z0-9])?$`
	// TemplateNamePattern allows a DNS label of 1-63 lowercase letters, digits and dashes,
	// starting and ending with a letter or digit, as the chart's values schema does (FP8-F-07).
	TemplateNamePattern = `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`
	// ImageRepositoryNamePattern allows 1-40 lowercase letters, digits and dashes, starting with a
	// letter and ending with a letter or digit, so the derived Secret names stay short (FP11-F-01).
	ImageRepositoryNamePattern = `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`

	MinUsernameLength      = 2
	MaxUsernameLength      = 20
	MaxWorkspaceNameLength = 36
	// MaxHostIDLength leaves room for a port prefix of up to 6 characters (FP-10) in a 63-character
	// DNS label.
	MaxHostIDLength = MaxUsernameLength + 1 + MaxWorkspaceNameLength

	namespacePrefix = "ws-"
	resourcePrefix  = "ws-"
	homeSuffix      = "-home"
	pullCopyPrefix  = resourcePrefix + "pull-"
	appHostLabel    = "app"
)

// Label keys and values set on every resource the operator creates.
const (
	LabelManagedBy = "app.kubernetes.io/managed-by"
	LabelUser      = "ide.appscape.xyz/user"
	LabelWorkspace = "ide.appscape.xyz/workspace"
	// LabelImageRepository marks the Secrets of an image repository and their copies (FP-11).
	LabelImageRepository = "ide.appscape.xyz/image-repository"
	// LabelBackupJob marks the backup Jobs and their pods with the action (FP-14); their
	// workspace is in LabelBackupWorkspace, never in LabelWorkspace, which selects workspace pods.
	LabelBackupJob       = "ide.appscape.xyz/backup-job"
	LabelBackupWorkspace = "ide.appscape.xyz/backup-workspace" //nolint:gosec // G101: a label, not a credential
	ManagedByOperator    = "ide-operator"
	// ManagedByWebUI marks the Secrets the web UI keeps in the system namespace (password hashes,
	// keys, the initial admin password).
	ManagedByWebUI = "ide-webui"

	// LabelRetained marks a home volume kept after its workspace was deleted (ADR-0005).
	LabelRetained = "ide.appscape.xyz/retained"
	// AnnotationRetainedAt holds the deletion time of the workspace of a retained volume.
	AnnotationRetainedAt = "ide.appscape.xyz/retained-at"
)

// Names of resources in a user namespace that do not belong to a single workspace.
const (
	// LimitRangeName is the LimitRange of every user namespace.
	LimitRangeName = "workspace-defaults"
	// NetworkPolicyName is the NetworkPolicy that isolates every user namespace (FP3-F-06).
	NetworkPolicyName = "workspace-isolation"
	// BackupNetworkPolicyName is the NetworkPolicy that opens private S3 servers for backup Jobs
	// (FP14-F-13).
	BackupNetworkPolicyName = "backup-jobs"
)

// Listener names of the Gateway (requirements section 4 "Networking, DNS and TLS"). The Helm
// chart defines the listeners with these names; a test keeps both in sync.
const (
	// AppListener serves app.<base domain>, the web UI.
	AppListener = "app"
	// WorkspacesListener serves *.<base domain>; every workspace route attaches to it.
	WorkspacesListener = "workspaces"
)

var (
	usernameRE      = regexp.MustCompile(UsernamePattern)
	workspaceNameRE = regexp.MustCompile(WorkspaceNamePattern)
	templateNameRE  = regexp.MustCompile(TemplateNamePattern)
	imageRepoNameRE = regexp.MustCompile(ImageRepositoryNamePattern)

	reservedUsernames = []string{"api", "app", "auth", "system", "www"}
)

// InitialAdminUsername is the default username of the initial admin (FP4-F-02). Only the web UI
// bootstrap may give it (ADR-0012): nobody can choose it at sign-up and no admin can create a user
// with it, so no other user can pose as "admin".
const InitialAdminUsername = "admin"

// ReservedUsernames returns the usernames nobody may take, sorted; the WorkspaceUser CRD refuses
// them.
func ReservedUsernames() []string {
	return slices.Clone(reservedUsernames)
}

// IsReservedUsername reports whether name is reserved.
func IsReservedUsername(name string) bool {
	return slices.Contains(reservedUsernames, name)
}

// ErrInvalidName is wrapped by every error of the validation functions.
var ErrInvalidName = errors.New("invalid name")

// ValidateUsername checks a username against the naming rules, including the reserved names. It
// accepts InitialAdminUsername, which may exist; ValidateNewUsername refuses it.
func ValidateUsername(name string) error {
	if !usernameRE.MatchString(name) {
		return fmt.Errorf("%w: username %q must be %d-%d lowercase letters or digits, starting with a letter",
			ErrInvalidName, name, MinUsernameLength, MaxUsernameLength)
	}
	if IsReservedUsername(name) {
		return fmt.Errorf("%w: username %q is reserved", ErrInvalidName, name)
	}
	return nil
}

// ValidateNewUsername checks a username a person chooses at sign-up or an admin gives a new user:
// ValidateUsername, and InitialAdminUsername is refused as well (ADR-0012).
func ValidateNewUsername(name string) error {
	if err := ValidateUsername(name); err != nil {
		return err
	}
	if name == InitialAdminUsername {
		return fmt.Errorf("%w: username %q is reserved", ErrInvalidName, name)
	}
	return nil
}

// ValidateWorkspaceName checks a workspace name against the naming rules.
func ValidateWorkspaceName(name string) error {
	if !workspaceNameRE.MatchString(name) {
		return fmt.Errorf("%w: workspace name %q must be 1-%d lowercase letters, digits or dashes, "+
			"starting with a letter and ending with a letter or digit", ErrInvalidName, name, MaxWorkspaceNameLength)
	}
	return nil
}

// ValidateTemplateName checks the name of a new workspace template (FP8-F-07).
func ValidateTemplateName(name string) error {
	if !templateNameRE.MatchString(name) {
		return fmt.Errorf("%w: template name %q must be 1-63 lowercase letters, digits or dashes, "+
			"starting and ending with a letter or digit", ErrInvalidName, name)
	}
	return nil
}

// ValidateImageRepositoryName checks the name of a new image repository (FP11-F-01).
func ValidateImageRepositoryName(name string) error {
	if !imageRepoNameRE.MatchString(name) {
		return fmt.Errorf("%w: image repository name %q must be 1-40 lowercase letters, digits or dashes, "+
			"starting with a letter and ending with a letter or digit", ErrInvalidName, name)
	}
	return nil
}

// transliterations maps common non-ASCII letters to ASCII for username proposals.
var transliterations = strings.NewReplacer(
	"ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
	"á", "a", "à", "a", "â", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ñ", "n", "ç", "c",
)

// fallbackUsername is proposed when nothing usable is left of an email address.
const fallbackUsername = "user"

// ProposeUsername derives a valid username from an email address (FP4-F-04): the local part,
// lowercased and transliterated, without characters other than letters and digits and without
// leading digits, cut to the maximum length. Reserved or too short results get the suffix "user".
// The proposal is never checked for uniqueness here; the user confirms or changes it.
func ProposeUsername(email string) string {
	local, _, _ := strings.Cut(email, "@")
	local = transliterations.Replace(strings.ToLower(local))

	var b strings.Builder
	for _, r := range local {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9' && b.Len() > 0:
			b.WriteRune(r)
		}
	}
	name := b.String()

	switch {
	case name == "":
		name = fallbackUsername
	case len(name) < MinUsernameLength || ValidateNewUsername(name) != nil:
		name += fallbackUsername
	}
	if len(name) > MaxUsernameLength {
		name = name[:MaxUsernameLength]
	}
	return name
}

// Namespace returns the namespace of a user: ws-<username>.
func Namespace(username string) string {
	return namespacePrefix + username
}

// UsernameFromNamespace returns the user of a user namespace, and false if ns is no user namespace.
func UsernameFromNamespace(ns string) (string, bool) {
	username, ok := strings.CutPrefix(ns, namespacePrefix)
	if !ok || ValidateUsername(username) != nil {
		return "", false
	}
	return username, true
}

// HostID returns the DNS label of a workspace: <username>-<workspace name>.
func HostID(username, workspace string) string {
	return username + "-" + workspace
}

// ParseHostID splits a host ID at its first dash and validates both parts.
func ParseHostID(hostID string) (username, workspace string, ok bool) {
	username, workspace, found := strings.Cut(hostID, "-")
	if !found || ValidateUsername(username) != nil || ValidateWorkspaceName(workspace) != nil {
		return "", "", false
	}
	return username, workspace, true
}

// AppHost returns the host of the web UI: app.<base domain>.
func AppHost(baseDomain string) string {
	return appHostLabel + "." + baseDomain
}

// WorkspaceHost returns the host of a workspace: <host ID>.<base domain>.
func WorkspaceHost(username, workspace, baseDomain string) string {
	return HostID(username, workspace) + "." + baseDomain
}

// WorkspaceURL returns the URL of a workspace.
func WorkspaceURL(username, workspace, baseDomain string) string {
	return "https://" + WorkspaceHost(username, workspace, baseDomain)
}

// ParseWorkspaceHost returns the user and workspace of a workspace host under baseDomain. It
// accepts exactly one DNS level below the base domain, compares case-insensitively and ignores a
// port; it returns false for the app host and every host that is no valid workspace host.
func ParseWorkspaceHost(host, baseDomain string) (username, workspace string, ok bool) {
	host = strings.ToLower(host)
	host, _, _ = strings.Cut(host, ":")
	label, found := strings.CutSuffix(host, "."+strings.ToLower(baseDomain))
	if !found || baseDomain == "" || strings.Contains(label, ".") {
		return "", "", false
	}
	return ParseHostID(label)
}

// DeploymentName returns the name of a workspace's Deployment: ws-<workspace name>.
func DeploymentName(workspace string) string {
	return resourcePrefix + workspace
}

// ServiceName returns the name of a workspace's Service: ws-<workspace name>.
func ServiceName(workspace string) string {
	return resourcePrefix + workspace
}

// HTTPRouteName returns the name of a workspace's HTTPRoute: ws-<workspace name>.
func HTTPRouteName(workspace string) string {
	return resourcePrefix + workspace
}

// HomePVCName returns the name of a workspace's home volume: ws-<workspace name>-home.
func HomePVCName(workspace string) string {
	return resourcePrefix + workspace + homeSuffix
}

// PasswordSecretName returns the name of a local user's password Secret in the system namespace:
// user-<username>-password.
func PasswordSecretName(username string) string {
	return "user-" + username + "-password"
}

// ImageRepoTokenSecretName returns the name of an image repository's token Secret in the password
// namespace: imagerepo-<name>-token (ADR-0019).
func ImageRepoTokenSecretName(repo string) string {
	return "imagerepo-" + repo + "-token"
}

// ImageRepoPullSecretName returns the name of an image repository's pull Secret in the pull-secret
// namespace: imagerepo-<name>-pull (ADR-0019).
func ImageRepoPullSecretName(repo string) string {
	return "imagerepo-" + repo + "-pull"
}

// PullSecretCopyName returns the name of the operator's copy of a pull Secret in a user namespace:
// ws-pull-<image repository> (FP11-F-07).
func PullSecretCopyName(repo string) string {
	return pullCopyPrefix + repo
}

// RepoFromPullSecretCopy returns the image repository of a pull Secret copy's name, and false for
// any other name.
func RepoFromPullSecretCopy(name string) (string, bool) {
	repo, ok := strings.CutPrefix(name, pullCopyPrefix)
	if !ok || ValidateImageRepositoryName(repo) != nil {
		return "", false
	}
	return repo, true
}

// GitCredentialCopyName is the name of the operator's copy of a user's Git credentials in the
// user namespace (FP13-F-05, ADR-0021).
const GitCredentialCopyName = resourcePrefix + "git-credentials"

const (
	gitCredentialPrefix = "user-"
	gitCredentialSuffix = "-git"
)

// GitCredentialSecretName returns the name of a user's Git credential Secret in the Git credential
// namespace: user-<username>-git (FP13-F-02, ADR-0021).
func GitCredentialSecretName(username string) string {
	return gitCredentialPrefix + username + gitCredentialSuffix
}

// UsernameFromGitCredentialSecret returns the user of a Git credential Secret's name, and false
// for any other name.
func UsernameFromGitCredentialSecret(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, gitCredentialPrefix)
	if !ok {
		return "", false
	}
	username, ok := strings.CutSuffix(rest, gitCredentialSuffix)
	if !ok || ValidateUsername(username) != nil {
		return "", false
	}
	return username, true
}

// BackupCredentialCopyName is the name of the operator's copy of a user's backup target in the
// user namespace, used only by backup Jobs (FP14-F-01, ADR-0022).
const BackupCredentialCopyName = resourcePrefix + "backup-credentials"

const backupCredentialSuffix = "-backup"

// BackupCredentialSecretName returns the name of a user's backup target Secret in the backup
// credential namespace: user-<username>-backup (FP14-F-01, ADR-0022).
func BackupCredentialSecretName(username string) string {
	return gitCredentialPrefix + username + backupCredentialSuffix
}

// UsernameFromBackupCredentialSecret returns the user of a backup target Secret's name, and false
// for any other name.
func UsernameFromBackupCredentialSecret(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, gitCredentialPrefix)
	if !ok {
		return "", false
	}
	username, ok := strings.CutSuffix(rest, backupCredentialSuffix)
	if !ok || ValidateUsername(username) != nil {
		return "", false
	}
	return username, true
}

// Names of the backup Jobs of a user namespace (FP14-F-06). At most one runs at a time.
const (
	BackupCheckJobName = resourcePrefix + "backup-check"
	BackupPruneJobName = resourcePrefix + "backup-prune"
)

// BackupName returns the name of a WorkspaceBackup: <workspace>-<suffix>, where suffix is
// BackupTimeSuffix, or the start of the snapshot ID for an imported backup.
func BackupName(workspace, suffix string) string {
	return workspace + "-" + suffix
}

// backupSuffixLength keeps the names of the backup Jobs within the 63 characters of a label.
const backupSuffixLength = 12

// BackupTimeSuffix returns the name suffix of a backup made at t: yymmddhhmmss in UTC.
func BackupTimeSuffix(t time.Time) string {
	return t.UTC().Format("060102150405")
}

// BackupSnapshotSuffix returns the name suffix of a backup imported from a snapshot.
func BackupSnapshotSuffix(snapshotID string) string {
	return snapshotID[:min(len(snapshotID), backupSuffixLength)]
}

// BackupJobName returns the name of the Job that writes a backup: ws-backup-<backup>.
func BackupJobName(backup string) string {
	return resourcePrefix + "backup-" + backup
}

// ForgetJobName returns the name of the Job that deletes a backup from the bucket:
// ws-forget-<backup>.
func ForgetJobName(backup string) string {
	return resourcePrefix + "forget-" + backup
}

// RestoreJobName returns the name of the Job that restores into a workspace:
// ws-restore-<workspace>.
func RestoreJobName(workspace string) string {
	return resourcePrefix + "restore-" + workspace
}

// UserLabels returns the labels of resources that belong to a user, such as the user namespace.
func UserLabels(username string) map[string]string {
	return map[string]string{
		LabelManagedBy: ManagedByOperator,
		LabelUser:      username,
	}
}

// WorkspaceLabels returns the labels of a workspace's child resources.
func WorkspaceLabels(username, workspace string) map[string]string {
	labels := UserLabels(username)
	labels[LabelWorkspace] = workspace
	return labels
}
