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
	port          = 8080
	uid           = 1000
	healthPath    = "/healthz"

	// EnvWorkspace carries the workspace name into the container (shell prompt).
	EnvWorkspace = "IDE_WORKSPACE"
	envGitRepo   = "GIT_REPO"
)

// Pod Security Admission labels of user namespaces: workspace pods meet the restricted profile.
const (
	podSecurityEnforce        = "pod-security.kubernetes.io/enforce"
	podSecurityEnforceVersion = "pod-security.kubernetes.io/enforce-version"
)

// codeServerArgs is the code-server command line; the image's entrypoint runs it (ADR-0008).
var codeServerArgs = []string{
	"code-server", "--bind-addr", "0.0.0.0:8080", "--auth", "none",
	"--disable-telemetry", "--disable-update-check", projectDir,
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
// namespace holds home volumes and is only deleted by the operator once it is empty.
func Namespace(user *idev1alpha1.WorkspaceUser) *corev1ac.NamespaceApplyConfiguration {
	labels := naming.UserLabels(user.Name)
	labels[podSecurityEnforce] = "restricted"
	labels[podSecurityEnforceVersion] = "latest"
	return corev1ac.Namespace(naming.Namespace(user.Name)).WithLabels(labels)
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
	// OwnerActive is false while the owner is disabled; the workspace is stopped then (ADR-0007).
	OwnerActive bool
	// Env is the environment from the template (or, while the template is missing, the one of the
	// running pod); IDE_WORKSPACE is added by the builder.
	Env []corev1.EnvVar
	// PullSecrets are the image pull Secrets of the pod: the copy of the pull Secret of the
	// template's image repository, if it has pull credentials (FP11-F-07).
	PullSecrets []string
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
		WithSpec(podSpec(ws, in.Env, resources))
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

func podSpec(ws *idev1alpha1.Workspace, env []corev1.EnvVar, resources corev1.ResourceList) *corev1ac.PodSpecApplyConfiguration {
	spec := corev1ac.PodSpec().
		WithHostname(ws.Name).
		WithAutomountServiceAccountToken(false).
		WithEnableServiceLinks(false).
		WithSecurityContext(corev1ac.PodSecurityContext().
			WithRunAsUser(uid).
			WithRunAsGroup(uid).
			WithRunAsNonRoot(true).
			WithFSGroup(uid).
			WithFSGroupChangePolicy(corev1.FSGroupChangeOnRootMismatch).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault))).
		WithVolumes(corev1ac.Volume().
			WithName(homeVolume).
			WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
				WithClaimName(naming.HomePVCName(ws.Name))))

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
			WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
			WithSecurityContext(containerSecurityContext()).
			WithVolumeMounts(homeMount()))
	}

	return spec.WithContainers(corev1ac.Container().
		WithName(ContainerName).
		WithImage(ws.Spec.Image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithArgs(codeServerArgs...).
		WithEnv(containerEnv(ws, env)...).
		WithPorts(corev1ac.ContainerPort().WithName(portName).WithContainerPort(port).WithProtocol(corev1.ProtocolTCP)).
		WithResources(corev1ac.ResourceRequirements().WithRequests(resources).WithLimits(resources)).
		WithSecurityContext(containerSecurityContext()).
		WithReadinessProbe(healthProbe(10, 3)).
		WithLivenessProbe(healthProbe(20, 6)).
		WithVolumeMounts(homeMount()))
}

// containerEnv returns the given environment without IDE_WORKSPACE, followed by IDE_WORKSPACE.
func containerEnv(ws *idev1alpha1.Workspace, env []corev1.EnvVar) []*corev1ac.EnvVarApplyConfiguration {
	out := make([]*corev1ac.EnvVarApplyConfiguration, 0, len(env)+1)
	for _, e := range env {
		if e.Name != EnvWorkspace {
			out = append(out, corev1ac.EnvVar().WithName(e.Name).WithValue(e.Value))
		}
	}
	return append(out, corev1ac.EnvVar().WithName(EnvWorkspace).WithValue(ws.Name))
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
