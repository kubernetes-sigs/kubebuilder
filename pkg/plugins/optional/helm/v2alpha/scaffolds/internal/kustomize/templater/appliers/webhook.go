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
	"fmt"
	"strings"
)

const (
	// WebhookFieldNamespaceSelector is the YAML key for webhook namespaceSelector.
	WebhookFieldNamespaceSelector = "namespaceSelector"
	// WebhookFieldObjectSelector is the YAML key for webhook objectSelector.
	WebhookFieldObjectSelector = "objectSelector"
	// WebhookFieldMatchConditions is the YAML key for webhook matchConditions.
	WebhookFieldMatchConditions = "matchConditions"
	// WebhookFieldTimeoutSeconds is the YAML key for webhook timeoutSeconds.
	WebhookFieldTimeoutSeconds = "timeoutSeconds"

	webhookTimeoutVar  = "$webhookTimeout"
	webhookTimeoutDecl = "{{- " + webhookTimeoutVar + ` := "" }}`
	helmEndDirective   = "{{- end }}"
)

type webhookAdmissionField struct {
	key        string
	valuesPath string
	helmKind   string
}

var webhookAdmissionFields = []webhookAdmissionField{
	{key: WebhookFieldNamespaceSelector, valuesPath: ".Values.webhook.namespaceSelector", helmKind: "map"},
	{key: WebhookFieldObjectSelector, valuesPath: ".Values.webhook.objectSelector", helmKind: "map"},
	{key: WebhookFieldMatchConditions, valuesPath: ".Values.webhook.matchConditions", helmKind: "slice"},
	{key: WebhookFieldTimeoutSeconds, valuesPath: ".Values.webhook.timeoutSeconds"},
}

// TemplateWebhookConfiguration adds optional Helm value templates for admission webhook settings
// (namespaceSelector, objectSelector, matchConditions, and timeoutSeconds) to each webhook entry
// in a ValidatingWebhookConfiguration or MutatingWebhookConfiguration.
//
// Existing config/ fields are preserved. If a Helm value would replace one,
// rendering fails rather than silently dropping the supplied value.
func TemplateWebhookConfiguration(yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)

	webhooksIdx := findTopLevelKey(lines, inBlockScalar, "webhooks:")
	if webhooksIdx < 0 {
		return yamlContent
	}

	entries := findWebhookEntries(lines, inBlockScalar, webhooksIdx)
	if len(entries) == 0 {
		return yamlContent
	}

	if hasWebhookTimeoutValidation(lines, inBlockScalar, webhooksIdx) {
		return yamlContent
	}

	existing := make(map[string]bool)
	for _, entry := range entries {
		for key := range presentWebhookFields(lines, inBlockScalar, entry) {
			existing[key] = true
		}
	}

	result := append([]string{}, lines[:webhooksIdx]...)
	result = append(result, renderWebhookTimeoutValidation()...)
	result = append(result, renderWebhookValuesValidation(existing)...)
	cursor := webhooksIdx

	for _, entry := range entries {
		if entry.isFlowEmpty {
			continue
		}

		// Attach templates directly to the entry body without backing into block scalars.
		insertAt := entry.end
		for insertAt > entry.start && !inBlockScalar[insertAt] && strings.TrimSpace(lines[insertAt]) == "" {
			insertAt--
		}

		present := presentWebhookFields(lines, inBlockScalar, entry)
		snippet := renderMissingWebhookFields(present, entry.fieldIndent)
		if len(snippet) == 0 {
			continue
		}

		// If the entry ends with a blank line inside a keep-chomping block scalar (|+),
		// anchor it so leading {{- directives do not trim the block scalar's trailing newline.
		if inBlockScalar[insertAt] && strings.TrimSpace(lines[insertAt]) == "" {
			result = append(result, lines[cursor:insertAt]...)
			result = append(result, `{{ "" }}`)
			result = append(result, snippet...)
		} else {
			result = append(result, lines[cursor:insertAt+1]...)
			result = append(result, snippet...)
		}

		cursor = insertAt + 1
	}
	result = append(result, lines[cursor:]...)

	return strings.Join(result, "\n")
}

type webhookEntry struct {
	start       int
	end         int
	fieldIndent int
	isFlowEmpty bool
}

// hasWebhookTimeoutValidation reports whether the hoisted $webhookTimeout validation block is already present.
func hasWebhookTimeoutValidation(lines []string, inBlockScalar []bool, webhooksIdx int) bool {
	for i := range webhooksIdx {
		if !inBlockScalar[i] && strings.TrimSpace(lines[i]) == webhookTimeoutDecl {
			return true
		}
	}
	return false
}

// renderWebhookTimeoutValidation returns a single top-level validation block for .Values.webhook.timeoutSeconds.
func renderWebhookTimeoutValidation() []string {
	valuesPath := ".Values.webhook." + WebhookFieldTimeoutSeconds
	return []string{
		webhookTimeoutDecl,
		fmt.Sprintf(
			"{{- if and (hasKey .Values.webhook %q) (not (kindIs \"invalid\" %s)) (ne (toString %s) \"\") }}",
			WebhookFieldTimeoutSeconds, valuesPath, valuesPath,
		),
		fmt.Sprintf("{{- $timeout := %s }}", valuesPath),
		"{{- if not (or (kindIs \"int\" $timeout) (kindIs \"int64\" $timeout) (kindIs \"float64\" $timeout)) }}",
		fmt.Sprintf(
			"{{- fail (printf \"webhook.%s must be an integer between 1 and 30, "+
				"got %%v (%%s)\" $timeout (kindOf $timeout)) }}",
			WebhookFieldTimeoutSeconds,
		),
		helmEndDirective,
		"{{- $timeoutFloat := float64 $timeout }}",
		"{{- if or (lt $timeoutFloat 1.0) (gt $timeoutFloat 30.0) " +
			"(ne (float64 (int64 $timeoutFloat)) $timeoutFloat) }}",
		fmt.Sprintf(
			"{{- fail (printf \"webhook.%s must be an integer between 1 and 30, got %%v\" $timeout) }}",
			WebhookFieldTimeoutSeconds,
		),
		helmEndDirective,
		fmt.Sprintf("{{- %s = printf \"%%d\" (int64 $timeoutFloat) }}", webhookTimeoutVar),
		helmEndDirective,
	}
}

// renderWebhookValuesValidation checks types even for values that Helm would treat as empty.
func renderWebhookValuesValidation(existing map[string]bool) []string {
	var out []string
	for _, field := range webhookAdmissionFields {
		if field.helmKind != "" {
			out = append(out,
				fmt.Sprintf("{{- if and (hasKey .Values.webhook %q) "+
					"(not (kindIs \"invalid\" %s)) (not (kindIs %q %s)) }}",
					field.key, field.valuesPath, field.helmKind, field.valuesPath),
				fmt.Sprintf("{{- fail \"webhook.%s must be a %s\" }}",
					field.key, field.helmKind),
				helmEndDirective,
			)
		}
		if existing[field.key] {
			value := field.valuesPath
			if field.helmKind == "" {
				value = webhookTimeoutVar
			}
			out = append(out,
				fmt.Sprintf("{{- if %s }}", value),
				fmt.Sprintf("{{- fail \"webhook.%s conflicts with a field already defined in config/\" }}",
					field.key),
				helmEndDirective,
			)
		}
	}
	return out
}

// findTopLevelKey returns the index of the first indent-0 line (outside block scalars) matching key.
func findTopLevelKey(lines []string, inBlockScalar []bool, key string) int {
	for i, line := range lines {
		if !inBlockScalar[i] && leadingIndent(line) == 0 && strings.TrimSpace(line) == key {
			return i
		}
	}
	return -1
}

// findWebhookEntries locates each list item under the webhooks: key starting at webhooksIdx.
func findWebhookEntries(lines []string, inBlockScalar []bool, webhooksIdx int) []webhookEntry {
	itemDashIndent := -1
	var starts []int
	endIdx := len(lines)

	for i := webhooksIdx + 1; i < len(lines); i++ {
		if inBlockScalar[i] {
			continue
		}
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		indent := leadingIndent(lines[i])

		if itemDashIndent < 0 {
			if !strings.HasPrefix(trimmed, "- ") {
				return nil
			}
			itemDashIndent = indent
			starts = append(starts, i)
			continue
		}

		if indent < itemDashIndent {
			endIdx = i
			break
		}
		if indent == itemDashIndent {
			if strings.HasPrefix(trimmed, "- ") {
				starts = append(starts, i)
				continue
			}
			endIdx = i
			break
		}
	}

	entries := make([]webhookEntry, 0, len(starts))
	for idx, start := range starts {
		end := endIdx - 1
		if idx+1 < len(starts) {
			end = starts[idx+1] - 1
		}
		trimmedStart := strings.TrimSpace(lines[start])
		entries = append(entries, webhookEntry{
			start:       start,
			end:         end,
			fieldIndent: itemDashIndent + 2,
			isFlowEmpty: trimmedStart == "- {}",
		})
	}
	return entries
}

// presentWebhookFields returns the set of direct child keys present in a single webhook entry.
func presentWebhookFields(lines []string, inBlockScalar []bool, entry webhookEntry) map[string]bool {
	present := make(map[string]bool)

	trimmedStart := strings.TrimSpace(lines[entry.start])
	if afterDash, ok := strings.CutPrefix(trimmedStart, "- "); ok {
		if key, ok := extractMappingKey(strings.TrimSpace(afterDash)); ok {
			present[key] = true
		}
	}

	for i := entry.start + 1; i <= entry.end; i++ {
		if inBlockScalar[i] {
			continue
		}
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "{{") {
			continue
		}
		if leadingIndent(lines[i]) != entry.fieldIndent {
			continue
		}
		if key, ok := extractMappingKey(trimmed); ok {
			present[key] = true
		}
	}
	return present
}

// extractMappingKey extracts a YAML mapping key from a trimmed sigs.k8s.io/yaml line.
func extractMappingKey(trimmed string) (string, bool) {
	key, after, found := strings.Cut(trimmed, ":")
	if !found {
		return "", false
	}
	if after != "" && !strings.HasPrefix(after, " ") {
		return "", false
	}
	key = strings.TrimSpace(key)
	return key, key != ""
}

// renderMissingWebhookFields renders Helm conditional blocks for admission fields absent from an entry.
func renderMissingWebhookFields(present map[string]bool, fieldIndent int) []string {
	indent := strings.Repeat(" ", fieldIndent)
	nestedIndent := fieldIndent + 2

	var out []string
	for _, field := range webhookAdmissionFields {
		if present[field.key] {
			continue
		}
		if field.helmKind == "" {
			out = append(out,
				fmt.Sprintf("%s{{- if %s }}", indent, webhookTimeoutVar),
				fmt.Sprintf("%s%s: {{ %s }}", indent, field.key, webhookTimeoutVar),
				fmt.Sprintf("%s{{- end }}", indent),
			)
		} else {
			out = append(out,
				fmt.Sprintf("%s{{- with %s }}", indent, field.valuesPath),
				fmt.Sprintf("%s%s:", indent, field.key),
				fmt.Sprintf("%s  {{- toYaml . | nindent %d }}", indent, nestedIndent),
				fmt.Sprintf("%s{{- end }}", indent),
			)
		}
	}
	return out
}
