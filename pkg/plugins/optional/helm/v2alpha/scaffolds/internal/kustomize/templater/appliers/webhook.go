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
	// WebhookFieldTimeoutSeconds is the YAML key for webhook timeoutSeconds.
	WebhookFieldTimeoutSeconds = "timeoutSeconds"

	webhookTimeoutVar = "$webhookTimeout"
	helmEndDirective  = "{{- end }}"
)

// TemplateWebhookConfiguration exposes an optional timeout for admission webhooks.
// A timeout already declared in config/ is preserved; a conflicting Helm value fails rendering.
func TemplateWebhookConfiguration(chartName, yamlContent string) string {
	declaration := fmt.Sprintf(`{{- %s := include "%s.webhookTimeout" . }}`, webhookTimeoutVar, chartName)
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

	if hasWebhookTimeoutValidation(lines, inBlockScalar, webhooksIdx, declaration) {
		return yamlContent
	}

	hasConfiguredTimeout := false
	for i := range entries {
		entries[i].hasTimeout = hasWebhookTimeoutField(lines, inBlockScalar, entries[i])
		hasConfiguredTimeout = hasConfiguredTimeout || entries[i].hasTimeout
	}

	result := append([]string{}, lines[:webhooksIdx]...)
	result = append(result, declaration)
	if hasConfiguredTimeout {
		result = append(result,
			"{{- if "+webhookTimeoutVar+" }}",
			"{{- fail \"webhook.timeoutSeconds conflicts with a field already defined in config/\" }}",
			helmEndDirective,
		)
	}
	cursor := webhooksIdx

	for _, entry := range entries {
		if entry.isFlowEmpty || entry.hasTimeout {
			continue
		}

		// Attach templates directly to the entry body without backing into block scalars.
		insertAt := entry.end
		for insertAt > entry.start && !inBlockScalar[insertAt] && strings.TrimSpace(lines[insertAt]) == "" {
			insertAt--
		}

		snippet := renderWebhookTimeout(entry.fieldIndent)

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
	hasTimeout  bool
}

// hasWebhookTimeoutValidation reports whether the hoisted $webhookTimeout validation block is already present.
func hasWebhookTimeoutValidation(lines []string, inBlockScalar []bool, webhooksIdx int, declaration string) bool {
	for i := range webhooksIdx {
		if !inBlockScalar[i] && strings.TrimSpace(lines[i]) == declaration {
			return true
		}
	}
	return false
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

// hasWebhookTimeoutField reports whether timeoutSeconds is a direct child of the entry.
func hasWebhookTimeoutField(lines []string, inBlockScalar []bool, entry webhookEntry) bool {
	if afterDash, ok := strings.CutPrefix(strings.TrimSpace(lines[entry.start]), "- "); ok {
		if key, ok := extractMappingKey(strings.TrimSpace(afterDash)); ok && key == WebhookFieldTimeoutSeconds {
			return true
		}
	}
	for i := entry.start + 1; i <= entry.end; i++ {
		if inBlockScalar[i] || leadingIndent(lines[i]) != entry.fieldIndent {
			continue
		}
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "{{") {
			continue
		}
		if key, ok := extractMappingKey(trimmed); ok && key == WebhookFieldTimeoutSeconds {
			return true
		}
	}
	return false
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

// renderWebhookTimeout renders the timeout for a webhook without a configured value.
func renderWebhookTimeout(fieldIndent int) []string {
	indent := strings.Repeat(" ", fieldIndent)
	return []string{
		fmt.Sprintf("%s{{- if %s }}", indent, webhookTimeoutVar),
		fmt.Sprintf("%s%s: {{ %s }}", indent, WebhookFieldTimeoutSeconds, webhookTimeoutVar),
		indent + helmEndDirective,
	}
}
