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
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

var defaultContainerPattern = regexp.MustCompile(
	`(?m)^\s*` + regexp.QuoteMeta(common.DefaultContainerAnnotation) + `:\s+(\S+)`,
)

// GetDefaultContainerName returns the name of the manager container, as
// common.ManagerContainerName reads it from the annotations in yamlContent.
func GetDefaultContainerName(yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	podMetadata, isWorkload := podTemplateMetadata(lines)
	if !isWorkload {
		return common.ManagerContainerName(nil, defaultContainerAnnotation(lines))
	}
	// The first metadata in the content is the resource's own, before its spec.
	ownMetadata := childLines(lines, common.YamlKeyMetadata)
	return common.ManagerContainerName(
		defaultContainerAnnotation(childLines(podMetadata, common.YamlKeyAnnotations)),
		defaultContainerAnnotation(childLines(ownMetadata, common.YamlKeyAnnotations)))
}

// defaultContainerAnnotation returns the kubectl.kubernetes.io/default-container entry in lines,
// skipping the text of multi-line values.
func defaultContainerAnnotation(lines []string) map[string]string {
	inBlockScalar := blockScalarLines(lines)
	for i, line := range lines {
		matches := defaultContainerPattern.FindStringSubmatch(line)
		if inBlockScalar[i] || len(matches) < 2 {
			continue
		}
		// Decode the value as YAML, so a quoted name reads without its quotes and "" reads as unset.
		var name string
		if sigsyaml.Unmarshal([]byte(matches[1]), &name) != nil || name == "" {
			return nil
		}
		return map[string]string{common.DefaultContainerAnnotation: name}
	}
	return nil
}

// podTemplateMetadata returns the lines under the "metadata:" key of the pod template, or false
// when there is no pod template.
func podTemplateMetadata(lines []string) ([]string, bool) {
	metadataLine, isWorkload := podTemplateMetadataLine(lines)
	if metadataLine < 0 {
		return nil, isWorkload
	}
	metadataIndent := leadingIndent(lines[metadataLine])
	end := metadataLine + 1
	for end < len(lines) && !closesMetadataBlock(lines[end], metadataIndent) {
		end++
	}
	return lines[metadataLine+1 : end], true
}

// podTemplateMetadataLine returns the index of the direct "metadata:" child of the first
// "template:" key, or -1. It returns false when there is no pod template.
func podTemplateMetadataLine(lines []string) (int, bool) {
	inBlockScalar := blockScalarLines(lines)
	templateIndent, childIndent := -1, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inBlockScalar[i] || trimmed == "" {
			continue
		}
		indent := leadingIndent(line)
		switch {
		case templateIndent < 0:
			if trimmed == common.YamlKeyTemplate {
				templateIndent = indent
			}
		case indent <= templateIndent:
			return -1, true
		default:
			if childIndent < 0 {
				childIndent = indent
			}
			if trimmed == common.YamlKeyMetadata && indent == childIndent {
				return i, true
			}
		}
	}
	return -1, templateIndent >= 0
}

// childLines returns the lines under the first line equal to key, such as "annotations:".
func childLines(lines []string, key string) []string {
	inBlockScalar := blockScalarLines(lines)
	for i, line := range lines {
		if inBlockScalar[i] || strings.TrimSpace(line) != key {
			continue
		}
		keyIndent := leadingIndent(line)
		end := i + 1
		for ; end < len(lines); end++ {
			trimmed := strings.TrimSpace(lines[end])
			indent := leadingIndent(lines[end])
			if !inBlockScalar[end] && trimmed != "" && indent <= keyIndent && !strings.HasPrefix(trimmed, "{{") {
				break
			}
		}
		return lines[i+1 : end]
	}
	return nil
}

// leadingIndent returns the indentation width of line.
func leadingIndent(line string) int {
	_, indent := LeadingWhitespace(line)
	return indent
}

// LeadingWhitespace extracts the leading whitespace from a line.
// Returns the whitespace string and its length in characters.
func LeadingWhitespace(line string) (string, int) {
	trimmed := strings.TrimLeft(line, " \t")
	indentLen := len(line) - len(trimmed)
	return line[:indentLen], indentLen
}

// blockScalarRegex matches a line whose value starts a multi-line block scalar, such as "key: |",
// "key: >-" or "- |2". The first group is set when the scalar is a list item.
var blockScalarRegex = regexp.MustCompile(`(?:(^\s*-)|:)\s+[|>][-+0-9]*\s*$`)

// blockScalarLines reports, for each line, whether it is text inside a multi-line block scalar value:
// a line after "key: |" that is blank or indented deeper than the key. Such lines are not YAML keys.
func blockScalarLines(lines []string) []bool {
	inside := make([]bool, len(lines))
	parentIndent := -1
	for i, line := range lines {
		indent := leadingIndent(line)
		if parentIndent >= 0 && (strings.TrimSpace(line) == "" || indent > parentIndent) {
			inside[i] = true
			continue
		}
		parentIndent = -1
		if match := blockScalarRegex.FindStringSubmatch(line); match != nil {
			if match[1] != "" {
				// "- |": the text sits deeper than the dash.
				parentIndent = indent
			} else {
				// "key: |" or "- key: |": the text sits deeper than the key.
				parentIndent = len(line) - len(strings.TrimLeft(line, " -"))
			}
		}
	}
	return inside
}

// withBlockScalarsHidden runs transform on yamlContent with each line of a multi-line value replaced
// by a placeholder at the same indent, and puts the lines back in the result.
func withBlockScalarsHidden(yamlContent string, transform func(string) string) string {
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)
	var hidden []string
	for i, line := range lines {
		if inBlockScalar[i] && strings.TrimSpace(line) != "" {
			indent, _ := LeadingWhitespace(line)
			lines[i] = indent + "__kubebuilder_hidden_line_" + strconv.Itoa(len(hidden)) + "__"
			hidden = append(hidden, line)
		}
	}
	if len(hidden) == 0 {
		return transform(yamlContent)
	}
	return hiddenLineRegex.ReplaceAllStringFunc(transform(strings.Join(lines, "\n")), func(placeholder string) string {
		index, _ := strconv.Atoi(hiddenLineRegex.FindStringSubmatch(placeholder)[1])
		return hidden[index]
	})
}

// hiddenLineRegex matches a placeholder of withBlockScalarsHidden, with its indent.
var hiddenLineRegex = regexp.MustCompile(`(?m)^[ \t]*__kubebuilder_hidden_line_(\d+)__$`)

// IsManagerDeployment reports whether resource is the controller-manager Deployment.
// Annotation is not checked — any extra Deployment may carry it, causing false positives.
func IsManagerDeployment(resource *unstructured.Unstructured) bool {
	if resource.GetLabels()[common.LabelControlPlane] == common.ControlPlaneManager {
		return true
	}
	if names := ExtractContainerNames(resource); names["manager"] {
		return true
	}
	return strings.Contains(resource.GetName(), common.ControlPlaneManager)
}

// wrapWebhookCertificateBlock wraps a webhook certificate block with its feature conditions.
// Shifts by 2 spaces to align with the child indent used by appendToListFromValues.
func wrapWebhookCertificateBlock(match string) string {
	return wrapBlock(match, "{{- if and .Values.certManager.enabled .Values.webhook.enabled }}")
}

// wrapBlock wraps a YAML block match with the given Helm conditional string.
func wrapBlock(match, condition string) string {
	lines := strings.Split(match, "\n")
	indent, _ := LeadingWhitespace(lines[0])
	childIndent := indent + "  "
	var result strings.Builder
	fmt.Fprintf(&result, "%s%s\n", childIndent, condition)
	for _, line := range lines {
		result.WriteString("  ")
		result.WriteString(line)
		result.WriteByte('\n')
	}
	fmt.Fprintf(&result, "%s{{- end }}", childIndent)
	return result.String()
}

const (
	k8sObjectSpecField     = "spec"
	k8sObjectTemplateField = "template"
	k8sContainersFieldName = "containers"
	k8sObjectMetadataField = "metadata"
)

var (
	podTemplateContainersPath = []string{
		k8sObjectSpecField, k8sObjectTemplateField, k8sObjectSpecField, k8sContainersFieldName,
	}
	podTemplateInitContainersPath = []string{
		k8sObjectSpecField, k8sObjectTemplateField, k8sObjectSpecField, "initContainers",
	}
)

// FindManagerContainerRange returns the 0-based inclusive line range [start, end]
// of the manager container in yamlContent.
// Returns (-1, -1) when not found; callers use this to restrict substitutions to the manager only.
func FindManagerContainerRange(yamlContent string) (int, int) {
	name := GetDefaultContainerName(yamlContent)
	lines := strings.Split(yamlContent, "\n")

	listLine, listIndent := findListField(lines, k8sContainersFieldName+":")
	if listLine < 0 {
		return -1, -1
	}

	itemStart := -1
	itemChildIndent := -1
	found := false

	for i := listLine + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		indent := leadingIndent(lines[i])

		if indent > listIndent {
			if itemStart >= 0 && indent == itemChildIndent && isNameField(trimmed, name) {
				found = true
			}
			continue
		}

		if found {
			return itemStart, i - 1
		}
		if indent < listIndent || !strings.HasPrefix(trimmed, "- ") {
			break
		}
		itemStart = i
		itemChildIndent = indent + 2
		if isNameField(strings.TrimPrefix(trimmed, "- "), name) {
			found = true
		}
	}
	if found {
		return itemStart, len(lines) - 1
	}
	return -1, -1
}

// isNameField reports whether field, a "key: value" line, is the name key with the value name.
// It decodes the value, so name: "123" matches 123: kustomize quotes a name that YAML would read
// as a number or a boolean.
func isNameField(field, name string) bool {
	value, isName := strings.CutPrefix(field, "name:")
	if !isName {
		return false
	}
	var decoded string
	return yaml.Unmarshal([]byte(value), &decoded) == nil && decoded == name
}

func findListField(lines []string, field string) (int, int) {
	for i, line := range lines {
		if strings.TrimSpace(line) == field {
			indent := leadingIndent(line)
			return i, indent
		}
	}
	return -1, -1
}

// ExtractContainerNames returns all container and initContainer names from a Deployment.
func ExtractContainerNames(resource *unstructured.Unstructured) map[string]bool {
	names := map[string]bool{}
	for _, fieldPath := range [][]string{
		podTemplateContainersPath,
		podTemplateInitContainersPath,
	} {
		val, found, err := unstructured.NestedFieldNoCopy(resource.Object, fieldPath...)
		if err != nil || !found {
			continue
		}
		containers, ok := val.([]any)
		if !ok {
			continue
		}
		for _, c := range containers {
			container, ok := c.(map[string]any)
			if !ok {
				continue
			}
			if n, ok := container["name"].(string); ok && n != "" {
				names[n] = true
			}
		}
	}
	return names
}
