{{/*
Expand the name of the chart.
*/}}
{{- define "blume-mcp.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "blume-mcp.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "blume-mcp.labels" -}}
helm.sh/chart: {{ include "blume-mcp.name" . }}-{{ .Chart.Version | replace "+" "_" }}
{{ include "blume-mcp.selectorLabels" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
blume-mcp.openai.example/environment: {{ required "environment is required" .Values.environment }}
{{- end }}

{{/*
Selector labels (standard for release-level identification)
*/}}
{{- define "blume-mcp.selectorLabels" -}}
app.kubernetes.io/name: {{ include "blume-mcp.name" . }}
{{- end }}

{{/*
Instance-specific labels (standard for instance-level identification)
*/}}
{{- define "blume-mcp.instanceLabels" -}}
app.kubernetes.io/component: documentation-mcp
app.kubernetes.io/part-of: blume-mcp-platform
{{- end }}

{{/*
Generate namespace name (derived, not overridable to prevent split-brain)
*/}}
{{- define "blume-mcp.namespace" -}}
{{- printf "blume-mcp-%s" .Values.environment }}
{{- end }}
