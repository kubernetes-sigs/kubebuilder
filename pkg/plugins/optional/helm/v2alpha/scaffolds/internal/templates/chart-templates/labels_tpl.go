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

// HelmLabels scaffolds _labels.tpl with the helpers that render labels and annotations. It always
// overwrites the file, so the helpers match the templates that call them.
type HelmLabels struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin

	// OutputDir specifies the output directory for the chart
	OutputDir string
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
	f.IfExistsAction = machinery.OverwriteFile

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
Renders, as JSON, the labels that Helm recommends with the values the chart gives them, without the
ones to leave out. The context is the chart's root context, $, which the labels read the release
and chart from. omitHelmLabels lists the Helm labels to leave out, such as one that a selector of
the pods excludes with DoesNotExist. omitHelmLabelsIfValueIn maps a Helm label to the values that a
NotIn requirement excludes, and leaves the label out when its value is one of them.
Usage: include "%[1]s.helmLabels" (dict "context" $ "omitHelmLabels" <list>
  "omitHelmLabelsIfValueIn" <map of lists>) | fromJson
*/}}
{{- define "%[1]s.helmLabels" -}}
{{- $labels := dict
  "app.kubernetes.io/managed-by" .context.Release.Service
  "app.kubernetes.io/name" (include "%[1]s.name" .context)
  "helm.sh/chart" (include "%[1]s.chartNameAndVersion" .context)
  "app.kubernetes.io/instance" .context.Release.Name }}
{{- range $labelKey := .omitHelmLabels | default list }}
{{- $_ := unset $labels $labelKey }}
{{- end }}
{{- range $labelKey, $excludedValues := .omitHelmLabelsIfValueIn | default dict }}
{{- if has (index $labels $labelKey) $excludedValues }}
{{- $_ := unset $labels $labelKey }}
{{- end }}
{{- end }}
{{- toJson $labels }}
{{- end }}

{{/*
Renders the labels of a resource. It starts with the labels that Helm recommends but the ones to
leave out (see helmLabels, which reads context, omitHelmLabels and omitHelmLabelsIfValueIn), then
the labels of the manifest replace and extend them, and then the labels from the values do the same.
A null label of the manifest, such as an action from config/ that returns null, renders as an empty
string, as a selector renders that action, so the selectors keep matching the labels.
Usage: include "%[1]s.mergedLabels" (dict "context" $ "manifest" <map> "values" <map>
  "omitHelmLabels" <list> "omitHelmLabelsIfValueIn" <map of lists>)
*/}}
{{- define "%[1]s.mergedLabels" -}}
{{- $labels := include "%[1]s.helmLabels" . | fromJson }}
{{- range $labelKey, $labelValue := .manifest | default dict }}
{{- $_ := set $labels $labelKey (kindIs "invalid" $labelValue | ternary "" $labelValue) }}
{{- end }}
{{- /* Labels render the same way as annotations, so the annotations helper writes them. */}}
{{- include "%[1]s.mergedAnnotations" (dict "manifest" $labels "values" .values) }}
{{- end }}

{{/*
Renders the annotations of a resource, and the labels for mergedLabels. It starts with the keys of
the manifest, and then the values replace and extend them. A null value is skipped, so a null in
the values keeps the key of the manifest. Every key and value renders as a quoted string, in key
order, so YAML reads it as the exact text. A map or a list fails, as a label or annotation value is
text, and so does a number that does not render as the text set, such as 12345678901234567890 or
1e21, which Helm reads as a float.
Usage: include "%[1]s.mergedAnnotations" (dict "manifest" <map> "values" <map>)
*/}}
{{- define "%[1]s.mergedAnnotations" -}}
{{- $mergedMap := dict }}
{{- range $sourceMap := list .manifest .values }}
{{- range $key, $value := $sourceMap | default dict }}
{{- if or (kindIs "map" $value) (kindIs "slice" $value) }}
{{- $errorMessage := list
  "cannot set the label or annotation %%[1]q to a map or a list, as its value must be text. To set a key"
  "with dots in --set, escape the dots, such as example\\.com/team" | join " " }}
{{- fail (printf $errorMessage $key) }}
{{- end }}
{{- if and (kindIs "float64" $value)
  (or (ge $value 9007199254740992.0) (le $value -9007199254740992.0) (contains "e" (toJson $value))) }}
{{- $errorMessage := list
  "the label or annotation %%q is a number that does not render as the text you set." "Quote the value" | join " " }}
{{- fail (printf $errorMessage $key) }}
{{- end }}
{{- if not (kindIs "invalid" $value) }}
{{- $_ := set $mergedMap $key (kindIs "string" $value | ternary $value (toJson $value)) }}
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
The Deployment selector cannot change, and the Service and NetworkPolicy selectors would stop
matching the pods. A null value is not set.
releaseSelectors lists selectors that select the pods only through the Helm labels, such as
app.kubernetes.io/instance set to a release name. Each is a list of requirements, and its labels
count only when every requirement matches the Helm labels the chart renders on the pods in this
release: context, omitHelmLabels and omitHelmLabelsIfValueIn are as in helmLabels.
Usage: include "%[1]s.failOnSelectorLabels" (dict "values" <map> "selectorKeys" (list "<key>"...)
  "context" $ "releaseSelectors" (list (list (dict "key" <key> "operator" <In|NotIn|Exists|DoesNotExist>
  "values" (list "<value>"...))...)...) "omitHelmLabels" <list> "omitHelmLabelsIfValueIn" <map of lists>)
*/}}
{{- define "%[1]s.failOnSelectorLabels" -}}
{{- $podLabelValues := .values | default dict }}
{{- $selectorKeys := .selectorKeys | default list }}
{{- if .releaseSelectors }}
{{- $helmLabels := include "%[1]s.helmLabels" . | fromJson }}
{{- range $requirements := .releaseSelectors }}
{{- $matches := true }}
{{- range $requirement := $requirements }}
{{- $labelValue := index $helmLabels $requirement.key }}
{{- if eq $requirement.operator "In" }}
{{- $matches = and $matches (has $labelValue $requirement.values) }}
{{- else if eq $requirement.operator "NotIn" }}
{{- $matches = and $matches (not (has $labelValue $requirement.values)) }}
{{- else if eq $requirement.operator "Exists" }}
{{- $matches = and $matches (hasKey $helmLabels $requirement.key) }}
{{- else if eq $requirement.operator "DoesNotExist" }}
{{- $matches = and $matches (not (hasKey $helmLabels $requirement.key)) }}
{{- end }}
{{- end }}
{{- if $matches }}
{{- range $requirement := $requirements }}
{{- $selectorKeys = append $selectorKeys $requirement.key }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- range $selectorKey := $selectorKeys }}
{{- if not (kindIs "invalid" (index $podLabelValues $selectorKey)) }}
{{- $errorMessage := list
  "cannot set %%[1]q in manager.pod.labels because the chart's selectors use this label to find the"
  "manager pods, so the chart sets its value. Remove %%[1]q from manager.pod.labels" | join " " }}
{{- fail (printf $errorMessage $selectorKey) }}
{{- end }}
{{- end }}
{{- end }}`
