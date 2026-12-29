{{/* Chart name and version for the helm.sh/chart label. */}}
{{- define "ide-workspaces.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Common labels; $component is "operator" or "webui". */}}
{{- define "ide-workspaces.labels" -}}
helm.sh/chart: {{ include "ide-workspaces.chart" .root }}
app.kubernetes.io/name: ide-workspaces
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{- define "ide-workspaces.selectorLabels" -}}
app.kubernetes.io/name: ide-workspaces
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{/* Resource name of a component, e.g. "ide-workspaces-webui". */}}
{{- define "ide-workspaces.name" -}}
{{- printf "%s-%s" .root.Release.Name .component | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Namespace of the image repositories' pull Secrets (ADR-0019). */}}
{{- define "ide-workspaces.pullSecretNamespace" -}}
{{- .Values.imageManagement.pullSecretNamespace.name | default (printf "%s-pull-secrets" .Release.Name) -}}
{{- end -}}

{{/* Namespace of the users' Git credential Secrets (ADR-0021). */}}
{{- define "ide-workspaces.gitCredentialNamespace" -}}
{{- .Values.gitCredentials.namespace.name | default (printf "%s-git-credentials" .Release.Name) -}}
{{- end -}}

{{/* Namespace of the users' backup target Secrets (ADR-0022). */}}
{{- define "ide-workspaces.backupCredentialNamespace" -}}
{{- .Values.backups.credentialNamespace.name | default (printf "%s-backup-credentials" .Release.Name) -}}
{{- end -}}

{{/* Namespace of the users' password Secrets (ADR-0014). */}}
{{- define "ide-workspaces.passwordNamespace" -}}
{{- .Values.webui.passwordNamespace.name | default (printf "%s-passwords" .Release.Name) -}}
{{- end -}}

{{- define "ide-workspaces.image" -}}
{{- printf "%s:%s" .image.repository (.image.tag | default .root.Chart.AppVersion | toString) }}
{{- end }}

{{/* Settings that admins can change in the UI (FP-9, ADR-0027); operator and web UI get the same. */}}
{{- define "ide-workspaces.settingsArgs" -}}
{{- $limits := dict }}
{{- range $key := list "workspaces" "cpu" "memory" "storage" }}
{{- $value := index $.Values.userLimits $key }}
{{- if not (or (kindIs "invalid" $value) (eq (toString $value) "")) }}
{{- $_ := set $limits $key $value }}
{{- end }}
{{- end -}}
- {{ printf "--user-limits=%s" (toJson $limits) | squote }}
- --egress-blocked-cidrs={{ join "," .Values.operator.egressBlockedCIDRs }}
- --limitrange-default-cpu={{ .Values.operator.limitRange.defaultCPU }}
- --limitrange-default-memory={{ .Values.operator.limitRange.defaultMemory }}
{{- end }}

{{/* Restricted pod and container security settings shared by both components. */}}
{{- define "ide-workspaces.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- end }}

{{- define "ide-workspaces.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end }}
