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

// Package builder turns custom resources into the Kubernetes resources the operator owns
// (FP2-F-13, hard rule 3). Every function is pure: custom resource and options in, server-side
// apply configurations out. The reconcilers apply them with the field manager ide-operator.
package builder

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// FieldManager is the server-side apply field manager of the operator.
const FieldManager = "ide-operator"

// Fixed values of a workspace pod (requirements section 5, ADR-0008).
const (
	// ContainerName is the name of the code-server container.
	ContainerName = "ide"
	cloneName     = "git-clone"
	homeVolume    = "home"
	homeDir       = "/home/coder"
	projectDir    = homeDir + "/project"
	portName      = "http"
	port          = naming.CodeServerPort
	uid           = 1000
	healthPath    = "/healthz"

	// EnvWorkspace carries the workspace name into the container (shell prompt).
	EnvWorkspace = "IDE_WORKSPACE"
	envGitRepo   = "GIT_REPO"
)

// Dotfiles and Docker inside workspaces (FP12-F-03, FP12-F-07, ADR-0020).
const (
	dotfilesName     = "dotfiles"
	envDotfilesRepo  = "DOTFILES_REPO"
	dockerRunVolume  = "docker-run"
	dockerRunDir     = "/run/user/1000"
	dockerSocketPath = dockerRunDir + "/docker.sock"

	// EnvDockerHost points the Docker CLI of the container ide to the sidecar's socket.
	EnvDockerHost = "DOCKER_HOST"
	// EnvViteAllowedHosts lets Vite dev servers accept the port hosts, which they refuse otherwise
	// (FP10-F-03, ADR-0024); a value from the template wins.
	EnvViteAllowedHosts = "__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS"
	// DockerContainerName is the name of the Docker sidecar.
	DockerContainerName = "docker"
)

// Pod Security Admission labels of user namespaces: workspace pods meet the restricted profile.
const (
	podSecurityEnforce        = "pod-security.kubernetes.io/enforce"
	podSecurityEnforceVersion = "pod-security.kubernetes.io/enforce-version"
	podSecurityWarn           = "pod-security.kubernetes.io/warn"
	podSecurityWarnVersion    = "pod-security.kubernetes.io/warn-version"
	podSecurityAudit          = "pod-security.kubernetes.io/audit"
	podSecurityAuditVersion   = "pod-security.kubernetes.io/audit-version"

	// PodSecurityRestricted and PodSecurityPrivileged are Pod Security Standard levels.
	PodSecurityRestricted = "restricted"
	PodSecurityPrivileged = "privileged"
)

// codeServerArgs is the code-server command line; the image's entrypoint runs it (ADR-0008).
// --proxy-domain makes it forward the workspace's port hosts to the port in the pod, and VS Code's
// PORTS view open them (FP10-F-03, FP10-F-08, ADR-0024).
func codeServerArgs(ws *idev1alpha1.Workspace, baseDomain string) []string {
	return []string{
		"code-server", "--bind-addr", "0.0.0.0:8080", "--auth", "none",
		"--disable-telemetry", "--disable-update-check",
		"--proxy-domain", naming.PortProxyDomain(ws.Spec.Owner, ws.Name, baseDomain), projectDir,
	}
}

// cloneScript clones $GIT_REPO into the empty project directory. The URL is never part of the
// script (ADR-0008); a failed clone is logged and the workspace starts anyway.
const cloneScript = `set -u
target=` + projectDir + `
if [ -n "$(ls -A "$target" 2>/dev/null)" ]; then
  echo "$target is not empty, skipping the clone"
  exit 0
fi
mkdir -p "$target"
if timeout 300 git clone --quiet -- "$GIT_REPO" "$target"; then
  echo "cloned $GIT_REPO into $target"
else
  echo "cloning $GIT_REPO failed; the workspace starts without it" >&2
fi
exit 0
`

// dotfilesScript applies $DOTFILES_REPO once (FP12-F-07): it clones it into ~/.dotfiles while that
// does not exist, then runs the first install script it finds, or links the repository's dotfiles
// into the home, moving the files they replace to ~/.dotfiles-backup. It runs through the image's
// entrypoint, so the home is seeded first (ADR-0008). The URL is never part of the script; the
// output goes to ~/.dotfiles.log and the container log; nothing blocks the start: a failed clone is
// tried again at the next start, a failed or hanging install script is not. The clone may take
// 60 seconds, the install script DOTFILES_TIMEOUT seconds (default 240).
const dotfilesScript = `set -u
dir="$HOME/.dotfiles"
log="$HOME/.dotfiles.log"
if [ -e "$dir" ]; then
  echo "$dir exists: the dotfiles were applied before"
  exit 0
fi
apply() {
  echo "applying the dotfiles of $DOTFILES_REPO at $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  if ! timeout -k 5 60 git clone --quiet -- "$DOTFILES_REPO" "$dir"; then
    rm -rf "$dir"
    echo "cloning $DOTFILES_REPO failed; the workspace starts without the dotfiles and tries again at the next start"
    return 0
  fi
  for script in install.sh install bootstrap.sh bootstrap script/bootstrap setup.sh setup script/setup; do
    [ -f "$dir/$script" ] || continue
    if [ -x "$dir/$script" ]; then
      set -- "./$script"
    elif command -v bash >/dev/null 2>&1; then
      set -- bash "./$script"
    else
      set -- sh "./$script"
    fi
    echo "running $script"
    if (cd "$dir" && timeout -k 10 "${DOTFILES_TIMEOUT:-240}" "$@" </dev/null); then
      echo "$script finished"
    else
      echo "$script failed or timed out (exit code $?); the workspace starts anyway"
    fi
    return 0
  done
  echo "no install script found: linking the dotfiles into $HOME"
  backup="$HOME/.dotfiles-backup"
  for path in "$dir"/.[!.]* "$dir"/..?*; do
    [ -e "$path" ] || [ -L "$path" ] || continue
    name="$(basename "$path")"
    [ "$name" = .git ] && continue
    target="$HOME/$name"
    if [ -e "$target" ] || [ -L "$target" ]; then
      if [ -e "$backup/$name" ] || [ -L "$backup/$name" ]; then
        echo "skipping $name: $target and $backup/$name both exist"
        continue
      fi
      mkdir -p "$backup" && mv "$target" "$backup/$name" && echo "moved $target to $backup/$name"
    fi
    ln -s "$path" "$target" && echo "linked $target"
  done
}
apply 2>&1 | tee -a "$log"
exit 0
`

// Options are the operator settings the builders need.
type Options struct {
	// StorageClassName of new home volumes; empty uses the cluster's default StorageClass.
	StorageClassName string
	// LimitRange holds the container defaults of user namespaces.
	LimitRange LimitRangeOptions
}

// LimitRangeOptions are the defaults for containers without resources in a user namespace.
type LimitRangeOptions struct {
	DefaultCPU    resource.Quantity
	DefaultMemory resource.Quantity
}

// Namespace builds the namespace of a user (FP2-F-01, ADR-0004). It has no owner reference: a
// namespace holds home volumes and is only deleted by the operator once it is empty. Its pods meet
// the Pod Security Standard restricted; while the user has a workspace with Docker, whose sidecar
// needs more, the enforced level is privileged, and warn and audit keep reporting what restricted
// would refuse (FP12-F-03, ADR-0020).
func Namespace(user *idev1alpha1.WorkspaceUser, docker bool) *corev1ac.NamespaceApplyConfiguration {
	enforce := PodSecurityRestricted
	if docker {
		enforce = PodSecurityPrivileged
	}
	labels := naming.UserLabels(user.Name)
	const version = "latest"
	labels[podSecurityEnforce] = enforce
	labels[podSecurityEnforceVersion] = version
	labels[podSecurityWarn] = PodSecurityRestricted
	labels[podSecurityWarnVersion] = version
	labels[podSecurityAudit] = PodSecurityRestricted
	labels[podSecurityAuditVersion] = version
	return corev1ac.Namespace(naming.Namespace(user.Name)).WithLabels(labels)
}

// PodSecurityEnforced returns the Pod Security level a namespace enforces, from its labels.
func PodSecurityEnforced(labels map[string]string) string {
	return labels[podSecurityEnforce]
}

// LimitRange builds the LimitRange of a user namespace (FP2-F-01). Workspace containers set their
// own resources; the defaults apply to anything else started in the namespace.
func LimitRange(user *idev1alpha1.WorkspaceUser, opts LimitRangeOptions) *corev1ac.LimitRangeApplyConfiguration {
	defaults := corev1.ResourceList{corev1.ResourceCPU: opts.DefaultCPU, corev1.ResourceMemory: opts.DefaultMemory}
	return corev1ac.LimitRange(naming.LimitRangeName, naming.Namespace(user.Name)).
		WithLabels(naming.UserLabels(user.Name)).
		WithSpec(corev1ac.LimitRangeSpec().WithLimits(
			corev1ac.LimitRangeItem().
				WithType(corev1.LimitTypeContainer).
				WithDefault(defaults).
				WithDefaultRequest(defaults),
		))
}

// LimitsQuota builds the ResourceQuota for the number of workspaces and the storage of a user
// (FP9-F-04, ADR-0026), nil when neither is limited.
func LimitsQuota(user *idev1alpha1.WorkspaceUser, l idev1alpha1.UserLimits) *corev1ac.ResourceQuotaApplyConfiguration {
	hard := corev1.ResourceList{}
	if l.Workspaces != nil {
		hard[limits.CountWorkspaces] = *resource.NewQuantity(int64(*l.Workspaces), resource.DecimalSI)
	}
	if l.Storage != nil {
		hard[corev1.ResourceRequestsStorage] = *l.Storage
	}
	if len(hard) == 0 {
		return nil
	}
	return quota(naming.LimitsQuotaName, user, corev1ac.ResourceQuotaSpec().WithHard(hard))
}

// RunningQuota builds the ResourceQuota for CPU and memory of a user's running workspaces, nil
// when neither is limited. Its scope leaves out pods with a deadline, which are the backup Jobs
// (FP9-F-04, FP9-F-05).
func RunningQuota(user *idev1alpha1.WorkspaceUser, l idev1alpha1.UserLimits) *corev1ac.ResourceQuotaApplyConfiguration {
	hard := corev1.ResourceList{}
	if l.CPU != nil {
		hard[corev1.ResourceRequestsCPU] = *l.CPU
	}
	if l.Memory != nil {
		hard[corev1.ResourceRequestsMemory] = *l.Memory
	}
	if len(hard) == 0 {
		return nil
	}
	return quota(naming.RunningQuotaName, user,
		corev1ac.ResourceQuotaSpec().WithHard(hard).WithScopes(corev1.ResourceQuotaScopeNotTerminating))
}

func quota(name string, user *idev1alpha1.WorkspaceUser, spec *corev1ac.ResourceQuotaSpecApplyConfiguration) *corev1ac.ResourceQuotaApplyConfiguration {
	return corev1ac.ResourceQuota(name, naming.Namespace(user.Name)).
		WithLabels(naming.UserLabels(user.Name)).WithSpec(spec)
}

// HomePVC builds the home volume of a workspace with the given size (FP2-F-04, FP2-F-10). The
// reconciler decides the size: spec.storage, or the current size when it is larger or when the
// StorageClass cannot expand. The PVC has no owner reference, so it survives the workspace
// (ADR-0005).
func HomePVC(ws *idev1alpha1.Workspace, storageClassName string, size resource.Quantity) *corev1ac.PersistentVolumeClaimApplyConfiguration {
	spec := corev1ac.PersistentVolumeClaimSpec().
		WithAccessModes(corev1.ReadWriteOnce).
		WithResources(corev1ac.VolumeResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceStorage: size}))
	if storageClassName != "" {
		spec.WithStorageClassName(storageClassName)
	}
	return corev1ac.PersistentVolumeClaim(naming.HomePVCName(ws.Name), ws.Namespace).
		WithLabels(naming.WorkspaceLabels(ws.Spec.Owner, ws.Name)).
		WithSpec(spec)
}

// DeploymentInput is everything a workspace's Deployment depends on besides the Workspace.
type DeploymentInput struct {
	// BaseDomain of all hosts, for the workspace's port hosts (FP10-F-03).
	BaseDomain string
	// OwnerActive is false while the owner is disabled; the workspace is stopped then (ADR-0007).
	OwnerActive bool
	// Env is the environment from the template (or, while the template is missing, the one of the
	// running pod); IDE_WORKSPACE is added by the builder.
	Env []corev1.EnvVar
	// PullSecrets are the image pull Secrets of the pod: the copy of the pull Secret of the
	// template's image repository, if it has pull credentials (FP11-F-07).
	PullSecrets []string
	// DockerImage is the image of the Docker sidecar of workspaces with spec.docker (FP12-F-04).
	DockerImage string
	// TunResource is the extended resource a device plugin offers for /dev/net/tun, such as
	// devic.es/tun; the Docker sidecar requests one (FP12-F-03, ADR-0020).
	TunResource corev1.ResourceName
}

// Replicas returns 1 when the workspace should run and 0 otherwise (FP2-F-08, FP2-F-03).
func Replicas(ws *idev1alpha1.Workspace, ownerActive bool) int32 {
	if ws.Spec.Running && ownerActive {
		return 1
	}
	return 0
}

// Deployment builds the Deployment of a workspace (FP2-F-04, FP2-F-08, FP2-F-12).
func Deployment(ws *idev1alpha1.Workspace, in DeploymentInput) *appsv1ac.DeploymentApplyConfiguration {
	labels := naming.WorkspaceLabels(ws.Spec.Owner, ws.Name)
	resources := corev1.ResourceList{
		corev1.ResourceCPU:    ws.Spec.Resources.CPU,
		corev1.ResourceMemory: ws.Spec.Resources.Memory,
	}

	template := corev1ac.PodTemplateSpec().
		WithLabels(labels).
		WithSpec(podSpec(ws, in, resources))
	for _, name := range in.PullSecrets {
		template.Spec.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(name))
	}
	if at, ok := ws.Annotations[idev1alpha1.AnnotationRestartRequestedAt]; ok {
		template.WithAnnotations(map[string]string{idev1alpha1.AnnotationRestartRequestedAt: at})
	}

	return appsv1ac.Deployment(naming.DeploymentName(ws.Name), ws.Namespace).
		WithLabels(labels).
		WithOwnerReferences(ownerReference(ws)).
		WithSpec(appsv1ac.DeploymentSpec().
			WithReplicas(Replicas(ws, in.OwnerActive)).
			WithRevisionHistoryLimit(3).
			WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector(ws))).
			WithStrategy(appsv1ac.DeploymentStrategy().WithType("Recreate")).
			WithTemplate(template))
}

func podSpec(ws *idev1alpha1.Workspace, in DeploymentInput, resources corev1.ResourceList) *corev1ac.PodSpecApplyConfiguration {
	spec := corev1ac.PodSpec().
		WithHostname(ws.Name).
		WithAutomountServiceAccountToken(false).
		WithEnableServiceLinks(false).
		WithSecurityContext(podSecurityContext()).
		WithVolumes(
			homeVolumeOf(ws.Name),
			gitCredentialVolume())

	if ws.Spec.GitRepo != "" {
		spec.WithInitContainers(corev1ac.Container().
			WithName(cloneName).
			WithImage(ws.Spec.Image).
			WithImagePullPolicy(corev1.PullIfNotPresent).
			WithCommand("/bin/sh", "-c", cloneScript).
			WithEnv(
				corev1ac.EnvVar().WithName(envGitRepo).WithValue(ws.Spec.GitRepo),
				corev1ac.EnvVar().WithName("GIT_TERMINAL_PROMPT").WithValue("0"),
				corev1ac.EnvVar().WithName("HOME").WithValue(homeDir),
			).
			WithEnv(gitCredentialEnv()...).
			WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
			WithSecurityContext(containerSecurityContext()).
			WithVolumeMounts(homeMount(), gitCredentialMount()))
	}
	if ws.Spec.DotfilesRepo != "" {
		spec.WithInitContainers(dotfilesContainer(ws, resources))
	}

	ide := corev1ac.Container().
		WithName(ContainerName).
		WithImage(ws.Spec.Image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithArgs(codeServerArgs(ws, in.BaseDomain)...).
		WithEnv(containerEnv(ws, in)...).
		WithPorts(corev1ac.ContainerPort().WithName(portName).WithContainerPort(port).WithProtocol(corev1.ProtocolTCP)).
		WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
		WithSecurityContext(containerSecurityContext()).
		WithReadinessProbe(healthProbe(10, 3)).
		WithLivenessProbe(healthProbe(20, 6)).
		WithVolumeMounts(homeMount(), gitCredentialMount())
	if ws.Spec.Docker != nil {
		withDocker(spec, ide, ws.Spec.Docker, in.DockerImage, in.TunResource)
	}
	return spec.WithContainers(ide)
}

// dotfilesContainer applies the dotfiles repository once (FP12-F-07). Unlike the clone, it keeps
// the image's entrypoint, which seeds the home before running the script (ADR-0008).
func dotfilesContainer(ws *idev1alpha1.Workspace, resources corev1.ResourceList) *corev1ac.ContainerApplyConfiguration {
	return corev1ac.Container().
		WithName(dotfilesName).
		WithImage(ws.Spec.Image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithArgs("/bin/sh", "-c", dotfilesScript).
		WithEnv(
			corev1ac.EnvVar().WithName(envDotfilesRepo).WithValue(ws.Spec.DotfilesRepo),
			corev1ac.EnvVar().WithName("GIT_TERMINAL_PROMPT").WithValue("0"),
			corev1ac.EnvVar().WithName("HOME").WithValue(homeDir),
		).
		WithEnv(gitCredentialEnv()...).
		WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
		WithSecurityContext(containerSecurityContext()).
		WithVolumeMounts(homeMount(), gitCredentialMount())
}

// withDocker gives a workspace with Docker its own user namespace and the rootless dockerd sidecar,
// and points the container ide to the sidecar's socket (FP12-F-03, ADR-0020). The sidecar is a
// native sidecar (an init container that keeps running) started after the other init containers;
// its startup probe holds the container ide back until dockerd answers. Its security context is the
// exception of ADR-0020: still UID 1000 and never privileged, but with seccomp and AppArmor
// unconfined, an unmasked /proc, /dev/net/tun for slirp4netns, and the capabilities newuidmap and
// newgidmap need to map the sub-UIDs. /dev/net/tun comes from a device plugin as an extended
// resource: Kubernetes ID-maps every volume of a pod with its own user namespace, which the
// devtmpfs of real nodes refuses for a hostPath volume, while a device is created without it.
func withDocker(spec *corev1ac.PodSpecApplyConfiguration, ide *corev1ac.ContainerApplyConfiguration, docker *idev1alpha1.DockerSpec, image string, tun corev1.ResourceName) {
	resources := corev1.ResourceList{
		corev1.ResourceCPU:    docker.CPU,
		corev1.ResourceMemory: docker.Memory,
		tun:                   resource.MustParse("1"),
	}
	runMount := corev1ac.VolumeMount().WithName(dockerRunVolume).WithMountPath(dockerRunDir)

	spec.WithHostUsers(false).
		WithVolumes(
			corev1ac.Volume().WithName(dockerRunVolume).WithEmptyDir(corev1ac.EmptyDirVolumeSource()),
		).
		WithInitContainers(corev1ac.Container().
			WithName(DockerContainerName).
			WithImage(image).
			WithImagePullPolicy(corev1.PullIfNotPresent).
			WithRestartPolicy(corev1.ContainerRestartPolicyAlways).
			WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
			WithSecurityContext(corev1ac.SecurityContext().
				WithRunAsUser(uid).
				WithRunAsGroup(uid).
				WithRunAsNonRoot(true).
				WithPrivileged(false).
				WithAllowPrivilegeEscalation(true).
				WithCapabilities(corev1ac.Capabilities().WithDrop("ALL").WithAdd("SETUID", "SETGID")).
				WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeUnconfined)).
				WithAppArmorProfile(corev1ac.AppArmorProfile().WithType(corev1.AppArmorProfileTypeUnconfined)).
				WithProcMount(corev1.UnmaskedProcMount)).
			WithStartupProbe(corev1ac.Probe().
				WithExec(corev1ac.ExecAction().WithCommand("docker", "--host", "unix://"+dockerSocketPath, "version")).
				WithPeriodSeconds(2).
				WithTimeoutSeconds(5).
				WithFailureThreshold(90)).
			WithVolumeMounts(homeMount(), runMount))

	ide.WithVolumeMounts(runMount)
	// The environment ends with IDE_WORKSPACE (containerEnv); DOCKER_HOST goes right before it and
	// replaces a value from the template.
	env := make([]corev1ac.EnvVarApplyConfiguration, 0, len(ide.Env)+1)
	for _, e := range ide.Env {
		switch *e.Name {
		case EnvDockerHost:
		case EnvWorkspace:
			env = append(env, *corev1ac.EnvVar().WithName(EnvDockerHost).WithValue("unix://" + dockerSocketPath), e)
		default:
			env = append(env, e)
		}
	}
	ide.Env = env
}

// containerEnv returns the given environment without IDE_WORKSPACE and Git's configuration
// variables, followed by the hosts Vite accepts unless given (FP10-F-03), the Git credential
// helper's variables (FP13-F-06) and IDE_WORKSPACE.
func containerEnv(ws *idev1alpha1.Workspace, in DeploymentInput) []*corev1ac.EnvVarApplyConfiguration {
	git := gitCredentialEnv()
	out := make([]*corev1ac.EnvVarApplyConfiguration, 0, len(in.Env)+len(git)+2)
	vite := false
	for _, e := range in.Env {
		vite = vite || e.Name == EnvViteAllowedHosts
		if e.Name != EnvWorkspace && !isGitConfigEnv(e.Name) {
			out = append(out, corev1ac.EnvVar().WithName(e.Name).WithValue(e.Value))
		}
	}
	if !vite {
		// A leading dot allows every host below the domain.
		out = append(out, corev1ac.EnvVar().WithName(EnvViteAllowedHosts).WithValue("."+in.BaseDomain))
	}
	out = append(out, git...)
	return append(out, corev1ac.EnvVar().WithName(EnvWorkspace).WithValue(ws.Name))
}

func podSecurityContext() *corev1ac.PodSecurityContextApplyConfiguration {
	return corev1ac.PodSecurityContext().
		WithRunAsUser(uid).
		WithRunAsGroup(uid).
		WithRunAsNonRoot(true).
		WithFSGroup(uid).
		WithFSGroupChangePolicy(corev1.FSGroupChangeOnRootMismatch).
		WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault))
}

// homeVolumeOf is the pod volume with the home of a workspace.
func homeVolumeOf(workspace string) *corev1ac.VolumeApplyConfiguration {
	return corev1ac.Volume().
		WithName(homeVolume).
		WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
			WithClaimName(naming.HomePVCName(workspace)))
}

func containerSecurityContext() *corev1ac.SecurityContextApplyConfiguration {
	return corev1ac.SecurityContext().
		WithAllowPrivilegeEscalation(false).
		WithRunAsNonRoot(true).
		WithCapabilities(corev1ac.Capabilities().WithDrop("ALL"))
}

func healthProbe(periodSeconds, failureThreshold int32) *corev1ac.ProbeApplyConfiguration {
	return corev1ac.Probe().
		WithHTTPGet(corev1ac.HTTPGetAction().WithPath(healthPath).WithPort(intstr.FromString(portName))).
		WithPeriodSeconds(periodSeconds).
		WithTimeoutSeconds(5).
		WithFailureThreshold(failureThreshold)
}

func homeMount() *corev1ac.VolumeMountApplyConfiguration {
	return corev1ac.VolumeMount().WithName(homeVolume).WithMountPath(homeDir)
}

// Service builds the ClusterIP Service of a workspace (FP2-F-04).
func Service(ws *idev1alpha1.Workspace) *corev1ac.ServiceApplyConfiguration {
	return corev1ac.Service(naming.ServiceName(ws.Name), ws.Namespace).
		WithLabels(naming.WorkspaceLabels(ws.Spec.Owner, ws.Name)).
		WithOwnerReferences(ownerReference(ws)).
		WithSpec(corev1ac.ServiceSpec().
			WithType(corev1.ServiceTypeClusterIP).
			WithSelector(selector(ws)).
			WithPorts(corev1ac.ServicePort().
				WithName(portName).
				WithPort(port).
				WithTargetPort(intstr.FromString(portName)).
				WithProtocol(corev1.ProtocolTCP)))
}

// selector selects the pod of a workspace; it is immutable in a Deployment, so it holds only the
// workspace label.
func selector(ws *idev1alpha1.Workspace) map[string]string {
	return map[string]string{naming.LabelWorkspace: ws.Name}
}

func ownerReference(ws *idev1alpha1.Workspace) *metav1ac.OwnerReferenceApplyConfiguration {
	return metav1ac.OwnerReference().
		WithAPIVersion(idev1alpha1.GroupVersion.String()).
		WithKind("Workspace").
		WithName(ws.Name).
		WithUID(ws.UID).
		WithController(true).
		WithBlockOwnerDeletion(true)
}
