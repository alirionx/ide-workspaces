{{/* Chart name and version for the helm.sh/chart label. */}}
{{- define "iac-workspaces.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Common labels; $component is "operator" or "webui". */}}
{{- define "iac-workspaces.labels" -}}
helm.sh/chart: {{ include "iac-workspaces.chart" .root }}
app.kubernetes.io/name: iac-workspaces
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{- define "iac-workspaces.selectorLabels" -}}
app.kubernetes.io/name: iac-workspaces
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{/* Resource name of a component, e.g. "iac-workspaces-webui". */}}
{{- define "iac-workspaces.name" -}}
{{- printf "%s-%s" .root.Release.Name .component | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "iac-workspaces.image" -}}
{{- printf "%s:%s" .image.repository (.image.tag | default .root.Chart.AppVersion) }}
{{- end }}

{{/* Restricted pod and container security settings shared by both components. */}}
{{- define "iac-workspaces.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- end }}

{{- define "iac-workspaces.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end }}
