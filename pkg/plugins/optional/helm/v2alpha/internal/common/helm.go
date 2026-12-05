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

package common

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The values maps that set labels and annotations, as Helm expressions.
const (
	ValuesServiceAccountLabels      = ".Values.serviceAccount.labels"
	ValuesServiceAccountAnnotations = ".Values.serviceAccount.annotations"
	ValuesPrometheusLabels          = ".Values.prometheus.labels"
	ValuesPrometheusAnnotations     = ".Values.prometheus.annotations"
	ValuesCRDLabels                 = ".Values.crd.labels"
	ValuesCRDAnnotations            = ".Values.crd.annotations"
	ValuesManagerLabels             = ".Values.manager.labels"
	ValuesManagerAnnotations        = ".Values.manager.annotations"
	// The manager pod template declares $managerPodValues, as the values may leave out manager.pod.
	ManagerPodValuesDeclaration = "{{- $managerPodValues := .Values.manager.pod | default dict }}"
	ValuesManagerPodLabels      = "$managerPodValues.labels"
	ValuesManagerPodAnnotations = "$managerPodValues.annotations"
)

// NameLabelLine returns the name label line as the chart renders it.
func NameLabelLine(chartName string) string {
	return NameLabel(chartName).Line()
}

// HelmLabel is a label whose value is a Helm expression.
type HelmLabel struct {
	Key, Value string
}

// NameLabel returns the app.kubernetes.io/name label, which follows the chart name.
func NameLabel(chartName string) HelmLabel {
	return HelmLabel{Key: LabelAppName, Value: `include "` + chartName + `.name" .`}
}

// maxLabelValueLength is the limit of a label value.
const maxLabelValueLength = 63

// NameLabelValue returns the value of a name label that follows the chart name, with suffix after it,
// as a Helm expression. The chart name is cut so the value fits in 63 characters, the limit of a
// label value, and the suffix stays whole, so two names with different suffixes stay different.
func NameLabelValue(chartName, suffix string) string {
	value := NameLabel(chartName).Value
	if suffix == "" {
		return value
	}
	nameLength := max(maxLabelValueLength-len(suffix), 1)
	return "print (" + value + " | trunc " + strconv.Itoa(nameLength) + ") " + strconv.Quote(suffix)
}

// Manifest is the labels or annotations that a manifest in config/ sets, which a block declares as
// the Helm variable Name before it passes them to a helper.
type Manifest struct {
	Name    string
	Entries []ManifestEntry
}

// ManifestEntry is one label or annotation of a manifest: its key, its value as a Helm expression,
// and the condition of the "if" action that an earlier step wrapped it in, or empty.
type ManifestEntry struct {
	Key, Value, Condition string
}

// OmittedHelmLabels are the Helm labels that a labels block leaves out: each one in Always, such as
// one that a DoesNotExist requirement excludes, and each key of IfValueIn whose value, as the chart
// renders it, is in its list, as a NotIn requirement excludes that value.
type OmittedHelmLabels struct {
	Always    []string
	IfValueIn map[string][]string
}

// Arguments returns the omitHelmLabels and omitHelmLabelsIfValueIn arguments of the chart's helpers,
// each after a space, for the ones that are set.
func (o OmittedHelmLabels) Arguments() string {
	var arguments string
	if len(o.Always) > 0 {
		arguments += ` "omitHelmLabels" (list ` + QuotedArguments(o.Always) + ")"
	}
	if len(o.IfValueIn) > 0 {
		entries := make([]string, 0, len(o.IfValueIn))
		for _, key := range slices.Sorted(maps.Keys(o.IfValueIn)) {
			entries = append(entries, strconv.Quote(key)+" (list "+QuotedArguments(o.IfValueIn[key])+")")
		}
		arguments += ` "omitHelmLabelsIfValueIn" (dict ` + strings.Join(entries, " ") + ")"
	}
	return arguments
}

// LabelRequirement is a requirement of a label selector: Operator is In, NotIn, Exists or
// DoesNotExist, and Values are the values In and NotIn compare the label with, each a Helm argument:
// a quoted string, or an expression such as the name that follows the chart name.
type LabelRequirement struct {
	Key      string
	Operator string
	Values   []string
}

// ReleaseSelectorsArgument returns selectors as the releaseSelectors argument of the chart's
// failOnSelectorLabels helper: a list of selectors, each a list of requirements.
func ReleaseSelectorsArgument(selectors [][]LabelRequirement) string {
	quotedSelectors := make([]string, 0, len(selectors))
	for _, requirements := range selectors {
		quotedRequirements := make([]string, 0, len(requirements))
		for _, requirement := range requirements {
			quotedRequirements = append(quotedRequirements, `(dict "key" `+strconv.Quote(requirement.Key)+
				` "operator" `+strconv.Quote(requirement.Operator)+
				` "values" (list `+strings.Join(requirement.Values, " ")+"))")
		}
		quotedSelectors = append(quotedSelectors, "(list "+strings.Join(quotedRequirements, " ")+")")
	}
	return "(list " + strings.Join(quotedSelectors, " ") + ")"
}

// LabelsBlock returns a labels block at indent that the chart's mergedLabels helper renders: the Helm
// labels but the omitted ones, replaced and extended by the manifest, and then by the values map at
// valuesPath. The manifest, the values and omitted may be empty.
func LabelsBlock(
	chartName string, indent int, manifest Manifest, valuesPath string, omitted OmittedHelmLabels,
) []string {
	prefix := strings.Repeat(" ", indent)
	return append(manifest.declaration(prefix),
		prefix+YamlKeyLabels,
		prefix+`  {{- include "`+chartName+`.mergedLabels" (dict "context" $`+helperMaps(manifest, valuesPath)+
			omitted.Arguments()+") | nindent "+strconv.Itoa(indent+2)+" }}",
	)
}

// AnnotationsBlock returns an annotations block at indent that the chart's mergedAnnotations helper
// renders: the manifest, replaced and extended by the values map at valuesPath. The block renders
// only when it has an annotation, so it never renders as a null key.
func AnnotationsBlock(chartName string, indent int, manifest Manifest, valuesPath string) []string {
	prefix := strings.Repeat(" ", indent)
	return append(manifest.declaration(prefix),
		prefix+`{{- with include "`+chartName+`.mergedAnnotations" (dict`+helperMaps(manifest, valuesPath)+") }}",
		prefix+YamlKeyAnnotations,
		prefix+"  {{- . | nindent "+strconv.Itoa(indent+2)+" }}",
		prefix+"{{- end }}",
	)
}

// declaration returns the lines that declare the manifest as a dict variable: first the entries
// that are always set, and then each conditional entry under its "if".
func (m Manifest) declaration(prefix string) []string {
	if len(m.Entries) == 0 {
		return nil
	}
	variable := "$" + m.Name
	var unconditionalEntries []string
	for _, entry := range m.Entries {
		if entry.Condition == "" {
			unconditionalEntries = append(unconditionalEntries, strconv.Quote(entry.Key)+" "+entry.Value)
		}
	}
	var lines []string
	switch len(unconditionalEntries) {
	case 0:
		lines = append(lines, prefix+"{{- "+variable+" := dict }}")
	case 1:
		lines = append(lines, prefix+"{{- "+variable+" := dict "+unconditionalEntries[0]+" }}")
	default:
		lines = append(lines, prefix+"{{- "+variable+" := dict")
		for _, entry := range unconditionalEntries[:len(unconditionalEntries)-1] {
			lines = append(lines, prefix+"  "+entry)
		}
		lines = append(lines, prefix+"  "+unconditionalEntries[len(unconditionalEntries)-1]+" }}")
	}
	condition := ""
	for _, entry := range m.Entries {
		if entry.Condition == "" {
			continue
		}
		if entry.Condition != condition {
			if condition != "" {
				lines = append(lines, prefix+"{{- end }}")
			}
			condition = entry.Condition
			lines = append(lines, prefix+"{{- if "+condition+" }}")
		}
		lines = append(lines, prefix+"{{- $_ := set "+variable+" "+strconv.Quote(entry.Key)+" "+entry.Value+" }}")
	}
	if condition != "" {
		lines = append(lines, prefix+"{{- end }}")
	}
	return lines
}

// helperMaps returns the "manifest" and "values" arguments of a labels or annotations helper, each
// after a space, for the ones that are set.
func helperMaps(manifest Manifest, valuesPath string) string {
	var arguments string
	if len(manifest.Entries) > 0 {
		arguments += ` "manifest" $` + manifest.Name
	}
	if valuesPath != "" {
		arguments += ` "values" ` + valuesPath
	}
	return arguments
}

// QuotedArguments returns values as the arguments of a Helm function, each one a quoted string.
func QuotedArguments(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = strconv.Quote(value)
	}
	return strings.Join(quoted, " ")
}

// HelmArgument returns expression as one argument of a Helm function call. A quoted string is
// already one argument; any other expression is put in parentheses, so a pipe such as
// .Values.team|upper applies to the value and not to the call.
func HelmArgument(expression string) string {
	if _, err := strconv.Unquote(expression); err != nil {
		return "(" + expression + ")"
	}
	return expression
}

// Line returns the label as a "key: value" line. The value is quoted, as a name such as "true" or
// "123" is not a string in YAML.
func (l HelmLabel) Line() string {
	return l.Key + ": {{ " + l.Value + " | quote }}"
}
