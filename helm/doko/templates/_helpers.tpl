{{/* Expand the name of the chart. */}}
{{- define "doko.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Fullname of the release resource. */}}
{{- define "doko.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/* Chart name and version as used by the chart label. */}}
{{- define "doko.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Common labels. */}}
{{- define "doko.labels" -}}
helm.sh/chart: {{ include "doko.chart" . }}
{{ include "doko.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/* Selector labels. */}}
{{- define "doko.selectorLabels" -}}
app.kubernetes.io/name: {{ include "doko.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* Name of the service account to use. */}}
{{- define "doko.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "doko.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/* Container port doko listens on, parsed from config.server.listen. */}}
{{- define "doko.listenPort" -}}
{{- $listen := .Values.config.server.listen | toString -}}
{{- $parts := splitList ":" $listen -}}
{{- if or (eq $listen "") (eq (len $parts) 1) -}}
{{- fail "config.server.listen must be in the form 0.0.0.0:PORT inside Kubernetes" -}}
{{- end -}}
{{- last $parts -}}
{{- end -}}

{{/* Image reference for the doko container. */}}
{{- define "doko.image" -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}

{{/*
Validate values; renders to an empty string. Rendered once at the top of the
deployment so `helm template` / `helm install` fail fast with useful messages.
*/}}
{{- define "doko.validate" -}}
{{- if and .Values.cnpg.enabled (not .Values.cnpg.secretName) -}}
{{- fail "cnpg.enabled is true but cnpg.secretName is empty. Set it to the CNPG \"-app\" secret (e.g. \"doko-pg-app\" for a Cluster named \"doko-pg\"), or set cnpg.enabled=false and use database.url instead." -}}
{{- end -}}
{{- if and (not .Values.cnpg.enabled) (not .Values.database.url) -}}
{{- fail "database.url is empty and cnpg is disabled; doko needs a PostgreSQL connection URL." -}}
{{- end -}}
{{- range $name, $p := .Values.persistence -}}
{{- if not $p.mountPath -}}
{{- fail (printf "persistence.%s has no mountPath" $name) -}}
{{- end -}}
{{- if and (not $p.existingClaim) (not $p.size) -}}
{{- fail (printf "persistence.%s needs either existingClaim or size" $name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
