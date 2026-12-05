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

package appliers

import (
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	sigsyaml "sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// MetadataValues are the values maps, as Helm expressions, that a metadata block merges. An empty
// path merges no values. OmittedHelmLabels, when set, are the Helm labels the block leaves out.
type MetadataValues struct {
	Labels, Annotations string
	OmittedHelmLabels   *common.OmittedHelmLabels
}

// TemplateMetadata renders the labels and annotations of the resource's own metadata, of its pod
// template when podValues is set, and of each other nested "metadata:" key with the name label,
// through the chart's helpers. A metadata in a list, such as a volume claim template of a
// StatefulSet, stays as it is, wherever it is in the list item, because Kubernetes does not allow
// changing it. The entries from
// config/ become a manifest variable that the block passes to the helper. An entry that an earlier
// step wrapped in an "if", such as the helm.sh/resource-policy annotation under crd.keep, keeps
// that "if". resourceValues apply to the resource's metadata, and podValues to its pod template. It
// runs last, because other steps read the entries from config/.
func TemplateMetadata(chartName, yamlContent string, resourceValues, podValues MetadataValues) string {
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)
	podMetadataLine, _ := podTemplateMetadataLine(lines)
	result := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if inBlockScalar[i] || strings.TrimSpace(lines[i]) != common.YamlKeyMetadata {
			result = append(result, lines[i])
			continue
		}
		metadataIndent := leadingIndent(lines[i])
		end := i + 1
		for end < len(lines) && (inBlockScalar[end] || !closesMetadataBlock(lines[end], metadataIndent)) {
			end++
		}
		block := lines[i:end]
		switch {
		case metadataIndent == 0:
			result = append(result, templateMetadataBlock(chartName, block, resourceValues, manifestPrefix(lines, i))...)
		case i == podMetadataLine && podValues != (MetadataValues{}):
			result = append(result, templateMetadataBlock(chartName, block, podValues, manifestPrefix(lines, i))...)
		case hasNameLabel(block) && !isListItemKey(lines, i):
			result = append(result, templateMetadataBlock(chartName, block, MetadataValues{}, manifestPrefix(lines, i))...)
		default:
			result = append(result, block...)
		}
		i = end - 1
	}
	return strings.Join(result, "\n")
}

// isListItemKey reports whether the key at line is a key of a list item, such as the metadata of a
// volume claim template written after its apiVersion and kind.
func isListItemKey(lines []string, line int) bool {
	indent := leadingIndent(lines[line])
	for i := line - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{") {
			continue
		}
		if parentIndent := leadingIndent(lines[i]); parentIndent < indent {
			return strings.HasPrefix(trimmed, "- ") && parentIndent+2 == indent
		}
	}
	return false
}

// hasNameLabel reports whether the labels of the metadata block have the name label.
func hasNameLabel(block []string) bool {
	metadataIndent := leadingIndent(block[0])
	for i := 1; i < len(block); i++ {
		if isMetadataMapChildHeader(block[i], common.YamlKeyLabels, metadataIndent) {
			return slices.Contains(extractMapKeys(block[i+1:mapBlockEnd(block, i)]), common.LabelAppName)
		}
	}
	return false
}

// templateMetadataBlock returns the metadata block with its labels and annotations rendered by the
// chart's helpers. It adds the labels, and the annotations when values merge into them. The
// statements at the start of the block, such as the declaration of $managerPodValues, stay first,
// as the labels and annotations read them. A labels or annotations map that it cannot read stays as
// config/ wrote it, with a warning, as the values cannot merge into it.
func templateMetadataBlock(chartName string, block []string, values MetadataValues, manifestPrefix string) []string {
	childIndent := leadingIndent(block[0]) + 2
	result := []string{block[0]}
	manifestLabels := common.Manifest{Name: manifestPrefix + "Labels"}
	manifestAnnotations := common.Manifest{Name: manifestPrefix + "Annotations"}
	hasAnnotations, keepLabels, keepAnnotations := false, false, false
	for i := 1; i < len(block); i++ {
		switch {
		case isMetadataMapChildHeader(block[i], common.YamlKeyLabels, childIndent-2):
			end := mapBlockEnd(block, i)
			var ok bool
			if manifestLabels.Entries, ok = labelEntries(chartName, block[i+1:end]); !ok {
				keepLabels = true
				result = append(result, keptMap(block[i:end])...)
			}
			i = end - 1
		case isMetadataMapChildHeader(block[i], common.YamlKeyAnnotations, childIndent-2):
			end := mapBlockEnd(block, i)
			var ok bool
			if manifestAnnotations.Entries, ok = manifestEntries(block[i+1:end], nil); !ok {
				keepAnnotations = true
				result = append(result, keptMap(block[i:end])...)
			}
			hasAnnotations = true
			i = end - 1
		default:
			result = append(result, block[i])
		}
	}
	var annotations, labels []string
	if keepAnnotations {
		annotations = keptMapGuard(childIndent, values.Annotations)
	}
	if keepLabels {
		labels = keptMapGuard(childIndent, values.Labels)
	}
	if !keepAnnotations && (hasAnnotations || values.Annotations != "") {
		annotations = common.AnnotationsBlock(chartName, childIndent, manifestAnnotations, values.Annotations)
	}
	if !keepLabels {
		omitted := common.OmittedHelmLabels{}
		if values.OmittedHelmLabels != nil {
			omitted = *values.OmittedHelmLabels
		}
		labels = common.LabelsBlock(chartName, childIndent, manifestLabels, values.Labels, omitted)
	}
	statements := 1
	for statements < len(result) && statementLineRegex.MatchString(strings.TrimSpace(result[statements])) {
		statements++
	}
	return slices.Concat(result[:statements], annotations, labels, result[statements:])
}

// keptMap returns the labels or annotations map, header first, as config/ wrote it, and warns that
// the values do not merge into it.
func keptMap(lines []string) []string {
	slog.Warn("unable to read a labels or annotations map from config/. The chart keeps it as it is, "+
		"so the values do not change it. Check its text for Helm template delimiters, {{ or }}",
		"map", strings.TrimSpace(lines[0]), "first entry", strings.TrimSpace(lines[min(1, len(lines)-1)]))
	return lines
}

// keptMapGuard returns a line that fails the render when the values set valuesExpression, as the
// values cannot merge into a map that the chart keeps as config/ wrote it.
func keptMapGuard(indent int, valuesExpression string) []string {
	if valuesExpression == "" {
		return nil
	}
	name := strings.TrimPrefix(strings.Replace(valuesExpression, "$managerPodValues.", "manager.pod.", 1), ".Values.")
	return []string{strings.Repeat(" ", indent) + "{{- if " + valuesExpression + " }}{{ fail " + strconv.Quote(
		"cannot apply "+name+" because a key of this map in config/ has Helm template text, so the chart "+
			"keeps the map as config/ has it. Remove the template text from the key in config/, or unset "+name) +
		" }}{{- end }}"}
}

// manifestPrefix returns the start of the names of the manifest variables of the metadata block at
// line: "podManifest" in a pod template and "jobManifest" in the job template of a CronJob, so a
// resource does not declare its own names again, or else "manifest".
func manifestPrefix(lines []string, line int) string {
	metadataIndent := leadingIndent(lines[line])
	for i := line - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{") {
			continue
		}
		if leadingIndent(lines[i]) < metadataIndent {
			switch strings.TrimPrefix(trimmed, "- ") {
			case common.YamlKeyTemplate:
				return "podManifest"
			case "jobTemplate:":
				return "jobManifest"
			}
			break
		}
	}
	return "manifest"
}

// labelEntries returns the labels in body, without the ones that the labels helper already sets to
// the same value: the name label that follows the chart name, and the managed-by label of Helm.
func labelEntries(chartName string, body []string) ([]common.ManifestEntry, bool) {
	helmValues := map[string]string{
		common.LabelAppName:      common.HelmArgument(common.NameLabel(chartName).Value),
		common.LabelAppManagedBy: common.HelmArgument(".Release.Service"),
	}
	return manifestEntries(body, func(key, value string) bool {
		return helmValues[key] == value
	})
}

// manifestEntries returns the entries of the map in body, but for those that skip reports. An entry
// keeps the condition of the "if" action that an earlier step wrapped it in, so the template sets
// it under the same "if". It returns false when it cannot read an entry.
func manifestEntries(body []string, skip func(key, value string) bool) ([]common.ManifestEntry, bool) {
	entries, ok := splitMapEntries(body)
	if !ok {
		return nil, len(strings.TrimSpace(strings.Join(body, ""))) == 0
	}
	conditions := entryConditions(body)
	var manifest []common.ManifestEntry
	for _, entry := range entries {
		value, ok := entryExpression(withoutTrailingActions(body[entry.start:entry.end]))
		if !ok {
			return nil, false
		}
		if value == "" {
			// A null value is not set.
			continue
		}
		if skip != nil && skip(entry.key, value) {
			continue
		}
		manifest = append(manifest, common.ManifestEntry{Key: entry.key, Value: value, Condition: conditions[entry.start]})
	}
	return manifest, true
}

// entryConditions returns, for each line of body, the condition of the "if" action that wraps it.
func entryConditions(body []string) []string {
	conditions := make([]string, len(body))
	inBlockScalar := blockScalarLines(body)
	condition := ""
	for i, line := range body {
		trimmed := strings.TrimSpace(line)
		if inBlockScalar[i] {
			conditions[i] = condition
			continue
		}
		if action := ifActionRegex.FindStringSubmatch(line); action != nil {
			condition = action[2]
		} else if endActionRegex.MatchString(trimmed) {
			condition = ""
		}
		conditions[i] = condition
	}
	return conditions
}

var (
	// ifActionRegex matches a line that is only an "if" action, and captures its condition.
	ifActionRegex = regexp.MustCompile(`^(\s*)\{\{-? if (.+?) -?\}\}$`)
	// endActionRegex matches an "end" action.
	endActionRegex = regexp.MustCompile(`^\{\{-? end -?\}\}$`)
	// statementLineRegex matches a line that declares a variable or includes a helper.
	statementLineRegex = regexp.MustCompile(`^\{\{-? (\$\w+ :?=|include )`)
	// controlActionRegex matches an action that controls the template, such as {{ if }} or {{ end }},
	// which is not an expression by itself.
	controlActionRegex = regexp.MustCompile(`^\{\{-?\s*(if|else|with|range|end|define|block|template)\b`)
)

// actionPlaceholderPrefix starts the text that stands for an action while YAML reads an entry.
const actionPlaceholderPrefix = "__helm_action_"

// entryExpression returns the value of the map entry in lines as a Helm expression. Text stays a
// string. A value that is one Helm action, such as {{ .Release.Namespace }}, stays that expression,
// so when it renders nil, an annotation is left out and a label renders as an empty string, as a
// selector does. Any other value with actions, such as
// "{{ .Release.Namespace }}/cert" or one with an "if", renders through tpl, as Helm renders the text.
// A number or a boolean keeps its text as a string. A null value returns an empty expression, as
// it is not set. It returns false when YAML cannot read the entry, when its value is a map or a list,
// or when its key has an action, as the chart can only keep such a map as config/ wrote it.
func entryExpression(lines []string) (string, bool) {
	endKey := lines[0][:leadingIndent(lines[0])] + "__kubebuilder_end__: x\n"
	// A quoted or block value is read as YAML reads it, so its escapes, such as '' for a single quote,
	// and its line breaks are decoded before the actions are read.
	var decodedEntry map[string]any
	if sigsyaml.Unmarshal([]byte(strings.Join(lines, "\n")+"\n"+endKey), &decodedEntry) == nil &&
		len(decodedEntry) == 2 {
		delete(decodedEntry, "__kubebuilder_end__")
		for key, decoded := range decodedEntry {
			if value, isString := decoded.(string); isString {
				if helmTemplateRegex.MatchString(key) {
					return "", false
				}
				return stringExpression(value, false), true
			}
		}
	}
	// YAML cannot read a plain value that starts with an action, such as {{ .Release.Name }}, so a
	// placeholder stands for each action while YAML reads the entry.
	// The placeholder that stands for an action must not be text of the entry.
	placeholderPrefix := actionPlaceholderPrefix
	for strings.Contains(strings.Join(lines, "\n"), placeholderPrefix) {
		placeholderPrefix += "_"
	}
	actionPlaceholderRegex := regexp.MustCompile(regexp.QuoteMeta(placeholderPrefix) + `(\d+)__`)
	var actions []string
	// A key after the entry keeps the final line breaks of a "|" or "|+" block in its value, which
	// YAML drops at the end of the input.
	text := strings.Join(lines, "\n") + "\n" + endKey
	text = helmTemplateRegex.ReplaceAllStringFunc(text, func(action string) string {
		actions = append(actions, action)
		return placeholderPrefix + strconv.Itoa(len(actions)-1) + "__"
	})
	var entry map[string]any
	if err := sigsyaml.Unmarshal([]byte(text), &entry); err != nil || len(entry) != 2 {
		return "", false
	}
	delete(entry, "__kubebuilder_end__")
	var value string
	for key, decoded := range entry {
		if strings.Contains(key, placeholderPrefix) {
			return "", false
		}
		switch typed := decoded.(type) {
		case nil:
			return "", true
		case string:
			value = typed
		default:
			scalar, isScalar := scalarValueText(text)
			if !isScalar {
				return "", false
			}
			return strconv.Quote(scalar), true
		}
	}

	// Only the chart writes a plain value that starts with an action, such as the name label, with
	// a final quote function that the helper does not need.
	return stringExpression(actionPlaceholderRegex.ReplaceAllStringFunc(value, func(placeholder string) string {
		index, _ := strconv.Atoi(actionPlaceholderRegex.FindStringSubmatch(placeholder)[1])
		return actions[index]
	}), true), true
}

// stringExpression returns the string value as a Helm expression: text stays a string, a value that
// is one action stays that expression, and any other value with actions renders through tpl.
// withoutQuote drops a final quote function from a value that is one action.
func stringExpression(value string, withoutQuote bool) string {
	actions := helmTemplateRegex.FindAllString(value, -1)
	switch {
	case len(actions) == 0:
		return strconv.Quote(value)
	case len(actions) == 1 && actions[0] == value && !controlActionRegex.MatchString(value):
		return common.HelmArgument(actionExpression(value, withoutQuote))
	}
	// A raw string cannot hold a backtick, and Go templates drop its carriage returns.
	if strings.ContainsAny(value, "`\r") {
		return "(tpl " + strconv.Quote(value) + " $)"
	}
	return "(tpl `" + value + "` $)"
}

// scalarValueText returns the text of the value of the first entry of the map in text, as written,
// such as 1.10 for a number, and whether that value is a scalar.
func scalarValueText(text string) (string, bool) {
	var document yaml.Node
	if yaml.Unmarshal([]byte(text), &document) != nil || len(document.Content) != 1 ||
		len(document.Content[0].Content) < 2 || document.Content[0].Content[1].Kind != yaml.ScalarNode {
		return "", false
	}
	return document.Content[0].Content[1].Value, true
}

// actionExpression returns the expression of a {{ }} action, without its trim markers, and without a
// final quote function when withoutQuote is set, as the helper renders each value as a string.
func actionExpression(action string, withoutQuote bool) string {
	expression := strings.TrimSuffix(strings.TrimPrefix(action, "{{"), "}}")
	expression = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(expression), "-"), "-"))
	if !withoutQuote {
		return expression
	}
	return strings.TrimSpace(strings.TrimSuffix(expression, "| quote"))
}
