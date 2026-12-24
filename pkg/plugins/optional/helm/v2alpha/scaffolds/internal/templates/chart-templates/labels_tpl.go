/*
Copyright 2026 The Kubernetes Authors.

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

var _ machinery.Template = &HelmLabels{}

// HelmLabels scaffolds _labels.tpl with the helpers that render labels and annotations.
type HelmLabels struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin

	// OutputDir specifies the output directory for the chart
	OutputDir string

	// Force overwrites an existing _labels.tpl.
	Force bool
}

// SetTemplateDefaults sets the default template configuration
func (f *HelmLabels) SetTemplateDefaults() error {
	if f.Path == "" {
		outputDir := f.OutputDir
		if outputDir == "" {
			outputDir = common.DefaultOutputDir
		}
		f.Path = filepath.Join(outputDir, "chart", "templates", "_labels.tpl")
	}

	// A raw string keeps the Helm actions intact in the chart.
	f.TemplateBody = "{{`" + fmt.Sprintf(helmLabelsTemplate, f.ProjectName) + "`}}\n"
	if f.Force {
		f.IfExistsAction = machinery.OverwriteFile
	} else {
		f.IfExistsAction = machinery.SkipFile
	}

	return nil
}

const helmLabelsTemplate = `{{/*
Renders the value of the helm.sh/chart label: the chart name and version, cut to 63 characters
without the separators at its end, as a label value ends with a letter or a digit.
*/}}
{{- define "%[1]s.chartNameAndVersion" -}}
{{- $value := printf "%%s-%%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 }}
{{- regexReplaceAll "[-_.]+$" $value "" }}
{{- end }}

{{/*
Renders the labels of a resource. It starts with the labels that Helm recommends, without the ones
that omitHelmLabels lists, such as one that a selector of the pods excludes with DoesNotExist or
NotIn. Then the labels of the manifest replace and extend them, and then the labels from the values
do the same. The context is the chart's root context, $, which the Helm labels read the release and
chart from.
Usage: include "%[1]s.mergedLabels" (dict "context" $ "manifest" <map> "values" <map>
  "omitHelmLabels" <list>)
*/}}
{{- define "%[1]s.mergedLabels" -}}
{{- $labels := dict
  "app.kubernetes.io/managed-by" .context.Release.Service
  "app.kubernetes.io/name" (include "%[1]s.name" .context)
  "helm.sh/chart" (include "%[1]s.chartNameAndVersion" .context)
  "app.kubernetes.io/instance" .context.Release.Name }}
{{- range $labelKey := .omitHelmLabels }}
{{- $_ := unset $labels $labelKey }}
{{- end }}
{{- range $labelKey, $labelValue := .manifest }}
{{- $_ := set $labels $labelKey $labelValue }}
{{- end }}
{{- /* Labels render the same way as annotations, so the annotations helper writes them. */}}
{{- include "%[1]s.mergedAnnotations" (dict "manifest" $labels "values" .values) }}
{{- end }}

{{/*
Renders the annotations of a resource, and the labels for mergedLabels. It starts with the keys of
the manifest, and then the values replace and extend them. A null value is skipped, so a null in
the values keeps the key of the manifest. Every key and value renders as a quoted string, in key
order, so YAML reads it as the exact text. A value that is not a string fails, as Kubernetes accepts
only strings: a number or a boolean, which YAML reads from text such as 1.10, 007 or no, would not
render as the text set, and a map or a list is what --set gives for a key whose dots are not escaped.
Usage: include "%[1]s.mergedAnnotations" (dict "manifest" <map> "values" <map>)
*/}}
{{- define "%[1]s.mergedAnnotations" -}}
{{- $mergedMap := dict }}
{{- range $sourceMap := list .manifest .values }}
{{- if and $sourceMap (not (kindIs "map" $sourceMap)) }}
{{- $errorMessage := list
  "labels and annotations must be a map of strings, but got %%s."
  "Set each key, such as --set manager.labels.team=deck" | join " " }}
{{- fail (printf $errorMessage (toJson $sourceMap)) }}
{{- end }}
{{- range $key, $value := $sourceMap }}
{{- if not (or (kindIs "string" $value) (kindIs "invalid" $value)) }}
{{- $errorMessage := list
  "the label or annotation %%[1]q must be a string, but got %%[2]s."
  "Quote the value, or use --set-string."
  "With --set, escape the dots in the key, such as example\\.com/team" | join " " }}
{{- fail (printf $errorMessage $key (toJson $value)) }}
{{- end }}
{{- if kindIs "string" $value }}
{{- $_ := set $mergedMap $key $value }}
{{- end }}
{{- end }}
{{- end }}
{{- $entries := list }}
{{- range $key, $value := $mergedMap }}
{{- $entries = append $entries (printf "%%s: %%s" ($key | quote) ($value | quote)) }}
{{- end }}
{{- join "\n" $entries }}
{{- end }}

{{/*
Fails when manager.pod.labels sets a label that the chart's selectors use to find the manager pods.
The Deployment selector cannot change, and the selectors of other resources that match the manager
pods, such as a Service, NetworkPolicy or PodDisruptionBudget, would stop matching them. A null
value is not set.
Usage: include "%[1]s.failOnSelectorLabels" (dict "values" <map> "selectorKeys" (list "<key>"...))
*/}}
{{- define "%[1]s.failOnSelectorLabels" -}}
{{- $podLabelValues := .values | default dict }}
{{- range $selectorKey := .selectorKeys }}
{{- if not (kindIs "invalid" (index $podLabelValues $selectorKey)) }}
{{- $errorMessage := list
  "manager.pod.labels must not set %%[1]q, because selectors use this label to find the manager pods."
  "Remove it from manager.pod.labels" | join " " }}
{{- fail (printf $errorMessage $selectorKey) }}
{{- end }}
{{- end }}
{{- end }}`
