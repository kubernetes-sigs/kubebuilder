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
	"slices"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// This file contains RBAC and ServiceAccount name/enable transformations:
//  - SubstituteRBACValues: Role and RoleBinding name templating
//  - TemplateServiceAccountNameInBindings: SA name in RoleBinding/ClusterRoleBinding subjects
//  - TemplateServiceAccountNameInDeployment: SA name in Deployment spec
//  - TemplateServiceAccount: ServiceAccount orchestration (labels+annotations, name, conditional)
//
// ServiceAccount label/annotation merging lives in labels.go with the rest of the metadata
// helpers.

// SubstituteRBACValues applies RBAC-specific template substitutions.
func SubstituteRBACValues(detectedPrefix, chartName, yamlContent string) string {
	roleRefBlockPattern := regexp.MustCompile(
		`(?s)(roleRef:\s*\n(?:\s+\w+:.*\n)*?)(\s+)name:\s+` +
			regexp.QuoteMeta(detectedPrefix) + `-manager-role`)
	yamlContent = roleRefBlockPattern.ReplaceAllString(
		yamlContent, `${1}${2}name: `+ResourceNameTemplate(chartName, "manager-role"))

	roleRefBlockPatternSimple := regexp.MustCompile(
		`(?s)(roleRef:\s*\n(?:\s+\w+:.*\n)*?)(\s+)name:\s+manager-role`)
	yamlContent = roleRefBlockPatternSimple.ReplaceAllString(
		yamlContent, `${1}${2}name: `+ResourceNameTemplate(chartName, "manager-role"))

	yamlContent = TemplateServiceAccountNameInBindings(detectedPrefix, chartName, yamlContent)

	return yamlContent
}

// TemplateServiceAccountNameInBindings templates SA name in RoleBinding/ClusterRoleBinding subjects.
func TemplateServiceAccountNameInBindings(detectedPrefix, chartName, yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	subjectsLine := slices.Index(lines, "subjects:")
	if subjectsLine < 0 {
		return yamlContent
	}

	for start := subjectsLine + 1; start < len(lines); {
		trimmed := strings.TrimSpace(lines[start])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			start++
			continue
		}
		_, indent := LeadingWhitespace(lines[start])
		if !strings.HasPrefix(trimmed, "- ") {
			break
		}

		end := start + 1
		for end < len(lines) {
			trimmed = strings.TrimSpace(lines[end])
			_, nextIndent := LeadingWhitespace(lines[end])
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && nextIndent <= indent {
				break
			}
			end++
		}
		templateServiceAccountSubject(lines[start:end], detectedPrefix, chartName)
		start = end
	}

	return strings.Join(lines, "\n")
}

// Keep substitutions within one subject because Helm expressions prevent YAML decoding here.
func templateServiceAccountSubject(lines []string, detectedPrefix, chartName string) {
	var kind, name, namespace string
	nameLine := -1
	_, subjectIndent := LeadingWhitespace(lines[0])
	for i, line := range lines {
		field := strings.TrimSpace(line)
		if i == 0 {
			field = strings.TrimPrefix(field, "- ")
		} else if _, indent := LeadingWhitespace(line); indent != subjectIndent+2 {
			continue
		}
		key, value, found := strings.Cut(field, ":")
		if !found {
			continue
		}
		switch key {
		case "kind":
			kind = strings.TrimSpace(value)
		case "name":
			name = strings.TrimSpace(value)
			nameLine = i
		case "namespace":
			namespace = strings.TrimSpace(value)
		}
	}
	// Namespace substitution has already mapped the manager namespace to the release namespace.
	if kind != "ServiceAccount" || nameLine < 0 ||
		(namespace != "" && namespace != `""` && namespace != "null" && namespace != "{{ .Release.Namespace }}") {
		return
	}
	if slices.Contains(managerAccountNames(detectedPrefix, chartName), name) {
		colon := strings.IndexByte(lines[nameLine], ':')
		lines[nameLine] = lines[nameLine][:colon+1] + ` {{ include "` + chartName + `.serviceAccountName" . }}`
	}
}

// managerAccountNames returns the names that the ServiceAccount Kubebuilder scaffolds for the manager
// can have in the content: with and without the resource prefix, and as the chart renders it. The
// chart renders that ServiceAccount with the serviceAccountName helper. A ServiceAccount with another
// name is rendered as any other resource is.
func managerAccountNames(detectedPrefix, chartName string) []string {
	return []string{
		ResourceNameTemplate(chartName, common.ControlPlaneManager),
		detectedPrefix + "-" + common.ControlPlaneManager,
		common.ControlPlaneManager,
	}
}

// TemplateServiceAccountNameInDeployment templates spec.template.spec.serviceAccountName in a
// Deployment, and serviceAccount, the deprecated name of that field, when they name the
// ServiceAccount of the manager. A label or selector with the same key is left unchanged.
func TemplateServiceAccountNameInDeployment(detectedPrefix, chartName, yamlContent string) string {
	managerNames := managerAccountNames(detectedPrefix, chartName)
	lines := strings.Split(yamlContent, "\n")
	for _, field := range []string{"serviceAccountName", "serviceAccount"} {
		index := podSpecFieldIndex(lines, field)
		if index < 0 {
			continue
		}
		_, value, _ := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if !slices.Contains(managerNames, strings.TrimSpace(value)) {
			continue
		}
		indent, _ := LeadingWhitespace(lines[index])
		lines[index] = indent + field + `: {{ include "` + chartName + `.serviceAccountName" . }}`
	}
	return strings.Join(lines, "\n")
}

// podSpecFieldIndex returns the index of the line that sets spec.template.spec.<field>, or -1.
func podSpecFieldIndex(lines []string, field string) int {
	type pathKey struct {
		indent int
		name   string
	}
	var path []pathKey
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{") {
			continue
		}
		_, indent := LeadingWhitespace(line)
		for len(path) > 0 && path[len(path)-1].indent >= indent {
			path = path[:len(path)-1]
		}
		name, _, found := strings.Cut(trimmed, ":")
		if !found || strings.HasPrefix(trimmed, "-") {
			// A list entry is never on the path to a pod spec field.
			path = append(path, pathKey{indent: indent, name: "-"})
			continue
		}
		if name == field && len(path) == 3 &&
			path[0].name == "spec" && path[1].name == "template" && path[2].name == "spec" {
			return i
		}
		path = append(path, pathKey{indent: indent, name: name})
	}
	return -1
}

// TemplateServiceAccount applies all transformations of the ServiceAccount of the manager.
func TemplateServiceAccount(detectedPrefix, chartName, yamlContent string) string {
	yamlContent = TemplateServiceAccountName(detectedPrefix, chartName, yamlContent)
	yamlContent = WrapServiceAccountWithEnabledConditional(yamlContent)
	return yamlContent
}

// TemplateServiceAccountName replaces the metadata name of the ServiceAccount that Kubebuilder
// scaffolds for the manager with the serviceAccountName helper.
func TemplateServiceAccountName(detectedPrefix, chartName, yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	for i, line := range lines {
		// The name is the direct child of the metadata key of the resource.
		value, isName := strings.CutPrefix(line, "  name:")
		if isName && slices.Contains(managerAccountNames(detectedPrefix, chartName), strings.TrimSpace(value)) {
			lines[i] = `  name: {{ include "` + chartName + `.serviceAccountName" . }}`
		}
	}
	return strings.Join(lines, "\n")
}

// WrapServiceAccountWithEnabledConditional wraps SA in serviceAccount.enabled conditional.
func WrapServiceAccountWithEnabledConditional(yamlContent string) string {
	// Ensure yamlContent ends with newline so {{- end }} is on its own line
	if !strings.HasSuffix(yamlContent, "\n") {
		yamlContent += "\n"
	}
	// Create the ServiceAccount only when serviceAccount.enabled is truthy. Plain truthiness matches
	// the serviceAccountName helper and every other section toggle in the chart.
	return "{{- if .Values.serviceAccount.enabled }}\n" + yamlContent + "{{- end }}\n"
}
