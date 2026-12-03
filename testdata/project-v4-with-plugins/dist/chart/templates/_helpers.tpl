{{/*
Chart name: nameOverride if set, otherwise the name in Chart.yaml. Truncated to 63 characters.
*/}}
{{- define "project-v4-with-plugins.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Prefix of every resource name: fullnameOverride if set, otherwise the release name and the chart
name. When the release name contains the chart name, only the release name is used. Truncated to
63 characters.
*/}}
{{- define "project-v4-with-plugins.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $chartName := default .Chart.Name .Values.nameOverride }}
{{- if contains $chartName .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $chartName | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Release namespace.
*/}}
{{- define "project-v4-with-plugins.namespaceName" -}}
{{- .Release.Namespace }}
{{- end }}

{{/*
Resource name: the full name and the suffix, truncated to 63 characters. The full name is
shortened first, so the suffix stays whole.
Usage: include "project-v4-with-plugins.resourceName" (dict "suffix" "<suffix>" "context" $)
*/}}
{{- define "project-v4-with-plugins.resourceName" -}}
{{- $fullname := include "project-v4-with-plugins.fullname" .context }}
{{- $suffix := .suffix }}
{{- $maxFullnameLength := sub 62 (len $suffix) | int }}
{{- if gt (len $fullname) $maxFullnameLength }}
{{- $fullname = trunc $maxFullnameLength $fullname | trimSuffix "-" }}
{{- end }}
{{- printf "%s-%s" $fullname $suffix | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
ServiceAccount of the manager: the chart's ServiceAccount when serviceAccount.enabled is true,
otherwise serviceAccount.name. Use "default" for the default ServiceAccount of the namespace.
*/}}
{{- define "project-v4-with-plugins.serviceAccountName" -}}
{{- if .Values.serviceAccount.enabled }}
{{- include "project-v4-with-plugins.resourceName" (dict "suffix" "controller-manager" "context" .) }}
{{- else }}
{{- $errorMessage := list
  "serviceAccount.name is required when serviceAccount.enabled is false. Set it to an existing"
  "ServiceAccount, or to \"default\" to use the default ServiceAccount of the namespace" | join " " }}
{{- required $errorMessage .Values.serviceAccount.name }}
{{- end }}
{{- end }}

