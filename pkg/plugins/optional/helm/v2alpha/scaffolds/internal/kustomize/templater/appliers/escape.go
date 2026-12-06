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

import "strings"

// EscapeExistingTemplateSyntax makes Helm render the {{ text of yamlContent as written.
//
// The content is the kustomize output, where {{ is plain text to Kubernetes, such as the default
// "Branch: {{ .Spec.Branch }}" of a CRD field. Helm would read it as an action and fail, or render
// another value. Each {{ becomes an action that prints {{, so the text after it, with its }}, is
// plain text to Helm too:
//
//	{{ .Field }}  ->  {{ "{{" }} .Field }}
//
// Run it before the steps that add the chart's own actions, which it must not escape.
func EscapeExistingTemplateSyntax(yamlContent string) string {
	return strings.ReplaceAll(yamlContent, "{{", `{{ "{{" }}`)
}

// CollapseBlankLineAfterIf removes unwanted blank lines after {{- if ... }} and before {{- end }}.
// This ensures clean formatting in generated templates by:
//   - Removing blank line immediately after {{- if ... }}
//   - Removing blank line immediately before {{- end }}
func CollapseBlankLineAfterIf(yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	if len(lines) == 0 {
		return yamlContent
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		// If current line is an if, and next line is blank, skip the blank
		if strings.Contains(line, "{{- if ") {
			out = append(out, line)
			if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "" {
				i++ // skip one blank line after if
			}
			continue
		}
		// If current line is blank, and next line is an end, skip the blank
		if strings.TrimSpace(line) == "" && i+1 < len(lines) && strings.Contains(lines[i+1], "{{- end }}") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
