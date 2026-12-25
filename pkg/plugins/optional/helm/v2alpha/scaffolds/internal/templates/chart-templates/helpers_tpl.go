/*
Copyright 2025 The Kubernetes Authors.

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

package charttemplates

import (
	"fmt"
	"path/filepath"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

var _ machinery.Template = &HelmHelpers{}

// HelmHelpers scaffolds the _helpers.tpl file for Helm charts
type HelmHelpers struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin

	// OutputDir specifies the output directory for the chart
	OutputDir string
	// Force if true allows overwriting the scaffolded file
	Force bool
}

// SetTemplateDefaults sets the default template configuration
func (f *HelmHelpers) SetTemplateDefaults() error {
	if f.Path == "" {
		outputDir := f.OutputDir
		if outputDir == "" {
			outputDir = common.DefaultOutputDir
		}
		f.Path = filepath.Join(outputDir, "chart", "templates", "_helpers.tpl")
	}

	f.TemplateBody = f.generateHelpersTemplate()

	if f.Force {
		f.IfExistsAction = machinery.OverwriteFile
	} else {
		f.IfExistsAction = machinery.SkipFile
	}

	return nil
}

// generateHelpersTemplate returns the content of _helpers.tpl. Helper names start with the project
// name, so they do not collide when the chart is a dependency of another chart.
func (f *HelmHelpers) generateHelpersTemplate() string {
	content := fmt.Sprintf(helmHelpersTemplate, f.ProjectName) + "\n\n" +
		fmt.Sprintf(webhookTimeoutTemplate, f.ProjectName)
	return "{{`" + content + "`}}\n"
}

const helmHelpersTemplate = `{{/*
Chart name: nameOverride if set, otherwise the name in Chart.yaml. Truncated to 63 characters.
*/}}
{{- define "%[1]s.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Prefix of every resource name: fullnameOverride if set, otherwise the release name and the chart
name. When the release name contains the chart name, only the release name is used. Truncated to
63 characters.
*/}}
{{- define "%[1]s.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $chartName := default .Chart.Name .Values.nameOverride }}
{{- if contains $chartName .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%%s-%%s" .Release.Name $chartName | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Release namespace.
*/}}
{{- define "%[1]s.namespaceName" -}}
{{- .Release.Namespace }}
{{- end }}

{{/*
Resource name: the full name and the suffix, truncated to 63 characters. The full name is
shortened first, so the suffix stays whole.
Usage: include "%[1]s.resourceName" (dict "suffix" "<suffix>" "context" $)
*/}}
{{- define "%[1]s.resourceName" -}}
{{- $fullname := include "%[1]s.fullname" .context }}
{{- $suffix := .suffix }}
{{- $maxFullnameLength := sub 62 (len $suffix) | int }}
{{- if gt (len $fullname) $maxFullnameLength }}
{{- $fullname = trunc $maxFullnameLength $fullname | trimSuffix "-" }}
{{- end }}
{{- printf "%%s-%%s" $fullname $suffix | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
ServiceAccount of the manager: the chart's ServiceAccount when serviceAccount.enabled is true,
otherwise serviceAccount.name. Use "default" for the default ServiceAccount of the namespace.
*/}}
{{- define "%[1]s.serviceAccountName" -}}
{{- if .Values.serviceAccount.enabled }}
{{- include "%[1]s.resourceName" (dict "suffix" "controller-manager" "context" .) }}
{{- else }}
{{- $errorMessage := list
  "serviceAccount.name is required when serviceAccount.enabled is false. Set it to an existing"
  "ServiceAccount, or to \"default\" to use the default ServiceAccount of the namespace" | join " " }}
{{- required $errorMessage .Values.serviceAccount.name }}
{{- end }}
{{- end }}
`

// The admissionregistration.k8s.io/v1 API accepts an integer timeout of 1-30 seconds.
const webhookTimeoutTemplate = `{{- define "%[1]s.webhookTimeout" -}}
{{- if and (hasKey .Values.webhook "timeoutSeconds") (not (kindIs "invalid" .Values.webhook.timeoutSeconds)) -}}
  {{- $timeout := .Values.webhook.timeoutSeconds -}}
  {{- if not (or (kindIs "int" $timeout) (kindIs "int64" $timeout) (kindIs "float64" $timeout)) -}}
    {{- fail (printf "webhook.timeoutSeconds must be an integer between 1 and 30, got %%v (%%s)" ` +
	`$timeout (kindOf $timeout)) -}}
  {{- end -}}
  {{- $value := float64 $timeout -}}
  {{- if or (lt $value 1.0) (gt $value 30.0) (ne (float64 (int64 $value)) $value) -}}
    {{- fail (printf "webhook.timeoutSeconds must be an integer between 1 and 30, got %%v" $timeout) -}}
  {{- end -}}
  {{- printf "%%d" (int64 $value) -}}
{{- end -}}
{{- end -}}`
