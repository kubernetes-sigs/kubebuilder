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
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// helmManagedByLabel is the managed-by label line that Helm sets.
const helmManagedByLabel = common.LabelAppManagedBy + ": {{ .Release.Service | quote }}"

// kustomizeManagedByRegex matches the managed-by label that kustomize sets.
var kustomizeManagedByRegex = regexp.MustCompile(`^( *)app\.kubernetes\.io/managed-by: kustomize$`)

// TemplateHelmLabelValues makes the app.kubernetes.io/name label follow the chart name, and the
// app.kubernetes.io/managed-by label of kustomize become Helm's, in metadata and in selectors, so the
// selectors match the labels that the chart renders, whatever namespace they select. An entry for
// which keepsNameOfConfig is true stays as config/ has it.
func TemplateHelmLabelValues(detectedPrefix, chartName, yamlContent string) string {
	// The name may have a suffix, such as <project>-webhook, which stays after the chart name.
	nameRegex := regexp.MustCompile(`^( *(?:- )?)app\.kubernetes\.io/name: ` + regexp.QuoteMeta(detectedPrefix) + `(\S*)$`)
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)
	for i, line := range lines {
		// Lines of a multi-line value are text, not labels.
		if inBlockScalar[i] {
			continue
		}
		managedByMatch := kustomizeManagedByRegex.MatchString(line)
		match := nameRegex.FindStringSubmatch(line)
		if (!managedByMatch && match == nil) || keepsNameOfConfig(lines, i) {
			continue
		}
		line = kustomizeManagedByRegex.ReplaceAllString(line, "${1}"+helmManagedByLabel)
		if match != nil {
			line = match[1] + common.HelmLabel{
				Key: common.LabelAppName, Value: common.NameLabelValue(chartName, match[2]),
			}.Line()
		}
		lines[i] = line
	}

	return strings.Join(lines, "\n")
}

// mapBlockEnd returns the index of the first line after the map whose header is at headerIndex.
func mapBlockEnd(lines []string, headerIndex int) int {
	headerIndent := leadingIndent(lines[headerIndex])
	end := headerIndex + 1
	for ; end < len(lines); end++ {
		trimmed := strings.TrimSpace(lines[end])
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && leadingIndent(lines[end]) <= headerIndent {
			break
		}
	}
	return end
}

// closesMetadataBlock reports whether line is a YAML key at or above metadataIndent, which ends
// the metadata block. Blank lines, comments and Helm actions do not end it.
func closesMetadataBlock(line string, metadataIndent int) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{") {
		return false
	}
	return leadingIndent(line) <= metadataIndent
}

// isMetadataMapHeader reports whether trimmed is the header for the given metadata map key
// (for example "labels:"), including the inline empty forms "labels: {}" and "labels: null".
// Callers rewrite the header as a plain "labels:", so an empty form never stays as a second key.
func isMetadataMapHeader(trimmed, mapKey string) bool {
	return trimmed == mapKey || trimmed == mapKey+" {}" || trimmed == mapKey+" null"
}

// isMetadataMapChildHeader reports whether line is the mapKey header (labels: or annotations:)
// directly under a metadata: key indented metadataIndent.
func isMetadataMapChildHeader(line, mapKey string, metadataIndent int) bool {
	return leadingIndent(line) == metadataIndent+2 && isMetadataMapHeader(strings.TrimSpace(line), mapKey)
}

// withoutTrailingActions returns lines without the action-only lines at the key indentation at
// their end, such as the "{{- end }}" and "{{- if ... }}" that wrap a neighbor entry.
func withoutTrailingActions(lines []string) []string {
	keyIndent, _ := LeadingWhitespace(lines[0])
	end := len(lines)
	for ; end > 1; end-- {
		indent, _ := LeadingWhitespace(lines[end-1])
		trimmed := strings.TrimSpace(lines[end-1])
		if loc := helmTemplateRegex.FindStringIndex(trimmed); indent != keyIndent || loc == nil ||
			loc[0] != 0 || loc[1] != len(trimmed) {
			break
		}
	}
	return lines[:end]
}

// helmTemplateRegex matches a {{ }} action, including quoted strings containing {{ }}.
var helmTemplateRegex = regexp.MustCompile(`\{\{(?:"(?:[^"\\]|\\.)*"|[^"}]|\}[^}])*\}\}`)

// parseMap parses body as a YAML map, replacing Helm actions with placeholders.
// It returns nil when body is not a map.
func parseMap(body []string) *yaml.Node {
	cleaned := make([]string, 0, len(body))
	for _, line := range body {
		trimmed := strings.TrimSpace(line)
		if loc := helmTemplateRegex.FindStringIndex(trimmed); loc != nil && loc[0] == 0 && loc[1] == len(trimmed) {
			// An action-only line becomes a comment, so the map still parses.
			indent, _ := LeadingWhitespace(line)
			cleaned = append(cleaned, indent+"#")
			continue
		}
		cleaned = append(cleaned, helmTemplateRegex.ReplaceAllString(line, "x"))
	}

	var document yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(cleaned, "\n")), &document); err != nil ||
		len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return document.Content[0]
}

// extractMapKeys returns the keys of the map in body.
func extractMapKeys(body []string) []string {
	mapping := parseMap(body)
	if mapping == nil {
		return nil
	}
	keys := make([]string, 0, len(mapping.Content)/2)
	for i := 0; i < len(mapping.Content); i += 2 {
		keys = append(keys, mapping.Content[i].Value)
	}
	return keys
}

// mapEntry is a YAML map key and the lines body[start:end] it covers.
type mapEntry struct {
	key        string
	start, end int
}

// splitMapEntries splits a block-style YAML map into its entries. It returns false when body is not
// a block-style map. The YAML marshaller writes each key on a line of its own.
func splitMapEntries(body []string) ([]mapEntry, bool) {
	mapping := parseMap(body)
	if mapping == nil || len(mapping.Content) == 0 {
		return nil, false
	}

	entries := make([]mapEntry, 0, len(mapping.Content)/2)
	for i := 0; i < len(mapping.Content); i += 2 {
		entries = append(entries, mapEntry{key: mapping.Content[i].Value, start: mapping.Content[i].Line - 1})
	}
	for i := range entries {
		entries[i].end = len(body)
		if i+1 < len(entries) {
			entries[i].end = entries[i+1].start
		}
	}
	return entries, true
}
