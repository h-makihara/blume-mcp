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
{{- end }}

{{/*
Selector labels
*/}}
{{- define "blume-mcp.selectorLabels" -}}
app.kubernetes.io/name: {{ include "blume-mcp.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "blume-mcp.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Namespace template
*/}}
{{- define "blume-mcp.namespace" -}}
{{ .Values.namespace }}
{{- end }}

{{/*
Generate instance-specific labels
*/}}
{{- define "blume-mcp.instanceLabels" -}}
app.kubernetes.io/component: mcp-instance
app.kubernetes.io/part-of: blume-mcp
{{- end }}
