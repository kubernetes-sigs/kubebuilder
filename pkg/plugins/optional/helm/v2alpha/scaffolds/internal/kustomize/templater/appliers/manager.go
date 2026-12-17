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
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// TemplateDeploymentFields applies all Deployment-specific transformations. The text of multi-line
// values is hidden from them, as a line such as "replicas: 3" in an annotation is not a field.
// containerName is the name of the manager container, as ManagerContainerNameOf returns it.
func TemplateDeploymentFields(detectedPrefix, chartName, containerName, yamlContent string) string {
	return withBlockScalarsHidden(yamlContent, func(yamlContent string) string {
		return templateDeploymentFields(detectedPrefix, chartName, containerName, yamlContent)
	})
}

func templateDeploymentFields(detectedPrefix, chartName, containerName, yamlContent string) string {
	yamlContent = templateReplicas(yamlContent)
	yamlContent = templateImageReference(yamlContent, containerName)
	yamlContent = TemplateServiceAccountNameInDeployment(detectedPrefix, chartName, yamlContent)
	yamlContent = templateEnvironmentVariables(yamlContent, containerName)
	yamlContent = templateImagePullSecrets(yamlContent)
	yamlContent = templatePodSecurityContext(yamlContent)
	yamlContent = templateContainerSecurityContext(yamlContent, containerName)
	yamlContent = templateResources(yamlContent, containerName)
	yamlContent = templateSecurityContexts(yamlContent)
	yamlContent = templateVolumeMounts(yamlContent)
	yamlContent = templateVolumes(yamlContent)
	yamlContent = templateControllerManagerArgs(yamlContent, containerName)
	yamlContent = templateBasicWithStatement(
		yamlContent,
		"nodeSelector",
		"spec.template.spec",
		".Values.manager.nodeSelector",
	)
	yamlContent = templateBasicWithStatement(
		yamlContent,
		"affinity",
		"spec.template.spec",
		".Values.manager.affinity",
	)
	yamlContent = templateBasicWithStatement(
		yamlContent,
		"tolerations",
		"spec.template.spec",
		".Values.manager.tolerations",
	)

	// Always emit these conditionals so users can enable them in values.yaml without regenerating.
	yamlContent = templateBasicWithStatement(
		yamlContent,
		"strategy",
		"spec",
		".Values.manager.strategy",
	)
	yamlContent = templatePriorityClassName(yamlContent)
	yamlContent = templateBasicWithStatement(
		yamlContent,
		"topologySpreadConstraints",
		"spec.template.spec",
		".Values.manager.topologySpreadConstraints",
	)
	yamlContent = templateTerminationGracePeriodSeconds(yamlContent)

	// These two values hold selectors of the manager pods, which values.yaml writes as template text,
	// so the name label in them follows nameOverride as it does on the pods.
	for _, key := range []string{"affinity", "topologySpreadConstraints"} {
		yamlContent = strings.Replace(yamlContent, key+": {{ toYaml . |", key+": {{ tpl (toYaml .) $ |", 1)
	}

	return yamlContent
}

func templateReplicas(yamlContent string) string {
	if strings.Contains(yamlContent, ".Values.manager.replicas") {
		return yamlContent
	}
	replicasPattern := regexp.MustCompile(`(?m)^(\s*)replicas:\s*\d+\s*$`)
	return replicasPattern.ReplaceAllString(yamlContent, "${1}replicas: {{ .Values.manager.replicas }}")
}

// TemplateManagerPodValues declares $managerPodValues, the manager.pod values, at the start of the
// pod template's metadata, and makes the chart fail to render when its labels set a label in
// selectorKeys, which selectors use to find the manager pods.
func TemplateManagerPodValues(chartName, yamlContent string, selectorKeys []string) string {
	lines := strings.Split(yamlContent, "\n")
	metadataLine, _ := podTemplateMetadataLine(lines)
	if metadataLine < 0 {
		return yamlContent
	}
	indent := strings.Repeat(" ", leadingIndent(lines[metadataLine])+2)
	declaration := []string{indent + common.ManagerPodValuesDeclaration}
	if len(selectorKeys) > 0 {
		declaration = append(declaration, indent+`{{- include "`+chartName+`.failOnSelectorLabels" (dict "values" `+
			common.ValuesManagerPodLabels+` "selectorKeys" (list `+common.QuotedArguments(selectorKeys)+")) }}")
	}
	lines = slices.Insert(lines, metadataLine+1, declaration...)
	return strings.Join(lines, "\n")
}

// EnsurePodTemplateMetadata adds an empty metadata key to a pod template that has none, as a
// Deployment whose selector only excludes labels may have. The steps that render the manager.pod
// values and check them against the selectors need that key.
func EnsurePodTemplateMetadata(yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")
	if metadataLine, isWorkload := podTemplateMetadataLine(lines); metadataLine >= 0 || !isWorkload {
		return yamlContent
	}
	inBlockScalar := blockScalarLines(lines)
	for i, line := range lines {
		if !inBlockScalar[i] && strings.TrimSpace(line) == common.YamlKeyTemplate {
			metadata := strings.Repeat(" ", leadingIndent(line)+2) + common.YamlKeyMetadata
			return strings.Join(slices.Insert(lines, i+1, metadata), "\n")
		}
	}
	return yamlContent
}

// FailOnExcludedPodName makes the chart fail to render when nameOverride gives the manager pods a
// name label that the selector of deployment excludes with NotIn. In config/ the name of the pods is
// not one of the excluded values, but the chart renders both from the chart name: with nameOverride
// set to sailor-webhook, the pods of a project named sailor get the excluded value sailor-webhook.
// Kubernetes rejects a Deployment whose selector does not match its pods, so the render stops and
// says which name to change.
func FailOnExcludedPodName(
	detectedPrefix, chartName, yamlContent string, deployment *unstructured.Unstructured,
) string {
	podLabels := common.PodTemplateLabels(deployment.Object)
	podSuffix, follows := strings.CutPrefix(podLabels[common.LabelAppName], detectedPrefix)
	if !follows {
		return yamlContent
	}
	expressions, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "selector", "matchExpressions")
	var excluded []string
	for _, expression := range expressions {
		requirement, _ := expression.(map[string]any)
		if requirement["key"] != common.LabelAppName || requirement["operator"] != operatorNotIn {
			continue
		}
		values, _ := requirement["values"].([]any)
		for _, value := range values {
			text, _ := value.(string)
			if suffix, hasPrefix := strings.CutPrefix(text, detectedPrefix); hasPrefix {
				excluded = append(excluded, "("+common.NameLabelValue(chartName, suffix)+")")
			} else {
				excluded = append(excluded, strconv.Quote(text))
			}
		}
	}
	lines := strings.Split(yamlContent, "\n")
	metadataLine, _ := podTemplateMetadataLine(lines)
	if len(excluded) == 0 || metadataLine < 0 {
		return yamlContent
	}
	podName := "(" + common.NameLabelValue(chartName, podSuffix) + ")"
	check := strings.Repeat(" ", leadingIndent(lines[metadataLine])) + "{{- if has " + podName + " (list " +
		strings.Join(excluded, " ") + ") }}{{ fail (printf " + strconv.Quote("cannot name the manager pods %q, "+
		"because the selector of the manager Deployment excludes that value of "+common.LabelAppName+
		". Set another nameOverride") + " " + podName + ") }}{{- end }}"
	return strings.Join(slices.Insert(lines, metadataLine, check), "\n")
}

func templateEnvironmentVariables(yamlContent, containerName string) string {
	managerStartLine, managerEndLine := FindManagerContainerRange(yamlContent, containerName)
	if managerStartLine < 0 {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	for i := range lines {
		if i < managerStartLine || i > managerEndLine {
			continue
		}
		if strings.TrimSpace(lines[i]) != "env:" {
			continue
		}

		indentStr, indentLen := LeadingWhitespace(lines[i])
		end := i + 1
		for ; end < len(lines); end++ {
			trimmed := strings.TrimSpace(lines[end])
			if trimmed == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent < indentLen {
				break
			}
			if lineIndent == indentLen && !strings.HasPrefix(trimmed, "-") {
				break
			}
		}

		nextLine := ""
		if i+1 < len(lines) {
			nextLine = lines[i+1]
		}
		if strings.Contains(nextLine, ".Values.manager.env") || strings.Contains(nextLine, "envOverrides") {
			return yamlContent
		}

		// The items go at the indentation of the key, as in the rest of the manifest
		indentWidth := strconv.Itoa(indentLen)
		// Env list + envOverrides (CLI --set). Secret refs go in env list.
		hasEnv := `{{- if or .Values.manager.env (and (kindIs "map" .Values.manager.envOverrides) ` +
			`(not (empty .Values.manager.envOverrides))) }}`
		block := make([]string, 0, 22)
		block = append(block,
			indentStr+"env:",
			indentStr+hasEnv,
			indentStr+`{{- if .Values.manager.env }}`,
			indentStr+"{{- toYaml .Values.manager.env | nindent "+indentWidth+" }}",
			indentStr+`{{- end }}`,
			indentStr+`{{- if kindIs "map" .Values.manager.envOverrides }}`,
			indentStr+`{{- range $name, $value := .Values.manager.envOverrides }}`,
			indentStr+`- name: {{ $name }}`,
			indentStr+`  value: {{ $value | quote }}`,
			indentStr+`{{ end }}`,
			indentStr+`{{- end }}`,
			indentStr+`{{- else }}`,
			indentStr+"  []",
			indentStr+`{{- end }}`,
		)

		newLines := append([]string{}, lines[:i]...)
		newLines = append(newLines, block...)
		newLines = append(newLines, lines[end:]...)
		return strings.Join(newLines, "\n")
	}

	return yamlContent
}

func templateResources(yamlContent, containerName string) string {
	if !strings.Contains(yamlContent, "resources:") {
		return yamlContent
	}

	managerStartLine, managerEndLine := FindManagerContainerRange(yamlContent, containerName)
	if managerStartLine < 0 {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	for i := range lines {
		if i < managerStartLine || i > managerEndLine {
			continue
		}
		if strings.TrimSpace(lines[i]) != "resources:" {
			continue
		}

		indentStr, indentLen := LeadingWhitespace(lines[i])
		end := i + 1
		for ; end < len(lines); end++ {
			trimmed := strings.TrimSpace(lines[end])
			if trimmed == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent < indentLen {
				break
			}
			if lineIndent == indentLen && !strings.Contains(trimmed, ":") {
				break
			}
			if lineIndent == indentLen && strings.HasSuffix(trimmed, ":") {
				break
			}
		}

		if i+1 < len(lines) && strings.Contains(lines[i+1], ".Values.manager.resources") {
			return yamlContent
		}

		childIndent := indentStr + "  "
		childIndentWidth := strconv.Itoa(len(childIndent))

		block := []string{
			indentStr + "resources:",
			childIndent + "{{- if .Values.manager.resources }}",
			childIndent + "{{- toYaml .Values.manager.resources | nindent " + childIndentWidth + " }}",
			childIndent + "{{- else }}",
			childIndent + "{}",
			childIndent + "{{- end }}",
		}

		newLines := append([]string{}, lines[:i]...)
		newLines = append(newLines, block...)
		newLines = append(newLines, lines[end:]...)
		return strings.Join(newLines, "\n")
	}

	return yamlContent
}

func templateSecurityContexts(yamlContent string) string {
	return yamlContent
}

func templateVolumeMounts(yamlContent string) string {
	return appendToListFromValues(yamlContent, "volumeMounts:", ".Values.manager.extraVolumeMounts")
}

func templateVolumes(yamlContent string) string {
	return appendToListFromValues(yamlContent, "volumes:", ".Values.manager.extraVolumes")
}

// appendToListFromValues injects a values reference into a YAML list field.
// Replaces "key: []" with a conditional template; appends to "key:" with existing items.
func appendToListFromValues(yamlContent string, keyColon string, valuesPath string) string {
	if !strings.Contains(yamlContent, keyColon) {
		return yamlContent
	}
	if strings.Contains(yamlContent, valuesPath) {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	keyEmpty := keyColon + " []"

	for i := range lines {
		trimmed := strings.TrimSpace(lines[i])
		indentStr, indentLen := LeadingWhitespace(lines[i])
		// The items go at the indentation of the key, as in the rest of the manifest
		indentWidth := strconv.Itoa(indentLen)

		if trimmed == keyEmpty {
			block := []string{
				indentStr + keyColon,
				indentStr + "{{- if " + valuesPath + " }}",
				indentStr + "{{- toYaml " + valuesPath + " | nindent " + indentWidth + " }}",
				indentStr + "{{- else }}",
				indentStr + "  []",
				indentStr + "{{- end }}",
			}
			newLines := append([]string{}, lines[:i]...)
			newLines = append(newLines, block...)
			newLines = append(newLines, lines[i+1:]...)
			return strings.Join(newLines, "\n")
		}

		if trimmed != keyColon {
			continue
		}

		end := i + 1
		for ; end < len(lines); end++ {
			tLine := strings.TrimSpace(lines[end])
			if tLine == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent <= indentLen {
				break
			}
		}

		block := []string{
			indentStr + "{{- if " + valuesPath + " }}",
			indentStr + "{{- toYaml " + valuesPath + " | nindent " + indentWidth + " }}",
			indentStr + "{{- end }}",
		}
		newLines := append([]string{}, lines[:end]...)
		newLines = append(newLines, block...)
		newLines = append(newLines, lines[end:]...)
		return strings.Join(newLines, "\n")
	}
	return yamlContent
}

// templateImagePullSecrets injects imagePullSecrets; always emits the block so users can enable it in values.yaml.
func templateImagePullSecrets(yamlContent string) string {
	lines := strings.Split(yamlContent, "\n")

	if strings.Contains(yamlContent, "imagePullSecrets:") {
		for i := range lines {
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), "imagePullSecrets:") {
				continue
			}

			if i+1 < len(lines) && strings.Contains(lines[i+1], ".Values.manager.imagePullSecrets") {
				return yamlContent
			}

			indentStr, indentLen := LeadingWhitespace(lines[i])
			end := i + 1
			for ; end < len(lines); end++ {
				trimmed := strings.TrimSpace(lines[end])
				if trimmed == "" {
					break
				}
				lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
				if lineIndent < indentLen {
					break
				}
				if lineIndent == indentLen && !strings.HasPrefix(trimmed, "-") {
					break
				}
			}

			newLines := append([]string{}, lines[:i]...)
			newLines = append(newLines, imagePullSecretsBlock(indentStr)...)
			newLines = append(newLines, lines[end:]...)
			return strings.Join(newLines, "\n")
		}
	}

	var insertAt int
	foundTemplate := false
	for i := range lines {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == common.YamlKeyTemplate {
			foundTemplate = true
			continue
		}
		if foundTemplate && trimmed == common.YamlKeySpec {
			insertAt = i + 1
			break
		}
	}

	if insertAt == 0 || insertAt >= len(lines) {
		return yamlContent
	}

	_, indentLen := LeadingWhitespace(lines[insertAt])
	indentStr := strings.Repeat(" ", indentLen)

	newLines := append([]string{}, lines[:insertAt]...)
	newLines = append(newLines, imagePullSecretsBlock(indentStr)...)
	newLines = append(newLines, lines[insertAt:]...)
	return strings.Join(newLines, "\n")
}

// imagePullSecretsBlock returns the lines that render imagePullSecrets from the values, with
// the items at the indentation of the key, as in the rest of the manifest.
func imagePullSecretsBlock(indentStr string) []string {
	return []string{
		indentStr + "{{- with .Values.manager.imagePullSecrets }}",
		indentStr + "imagePullSecrets:",
		indentStr + "{{- toYaml . | nindent " + strconv.Itoa(len(indentStr)) + " }}",
		indentStr + "{{- end }}",
	}
}

func templatePodSecurityContext(yamlContent string) string {
	if !strings.Contains(yamlContent, "securityContext:") {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	for i := range lines {
		if strings.TrimSpace(lines[i]) != "securityContext:" {
			continue
		}

		indentStr, indentLen := LeadingWhitespace(lines[i])
		end := i + 1
		for ; end < len(lines); end++ {
			trimmed := strings.TrimSpace(lines[end])
			if trimmed == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent <= indentLen {
				break
			}
		}

		if end >= len(lines) {
			break
		}

		if !strings.HasPrefix(strings.TrimSpace(lines[end]), "serviceAccountName:") {
			continue
		}

		if i+1 < len(lines) && strings.Contains(lines[i+1], ".Values.manager.podSecurityContext") {
			return yamlContent
		}

		childIndent := indentStr + "  "
		childIndentWidth := strconv.Itoa(len(childIndent))

		block := []string{
			indentStr + "securityContext:",
			childIndent + "{{- if .Values.manager.podSecurityContext }}",
			childIndent + "{{- toYaml .Values.manager.podSecurityContext | nindent " + childIndentWidth + " }}",
			childIndent + "{{- else }}",
			childIndent + "{}",
			childIndent + "{{- end }}",
		}

		newLines := append([]string{}, lines[:i]...)
		newLines = append(newLines, block...)
		newLines = append(newLines, lines[end:]...)
		return strings.Join(newLines, "\n")
	}

	return yamlContent
}

func templateContainerSecurityContext(yamlContent, containerName string) string {
	if !strings.Contains(yamlContent, "securityContext:") {
		return yamlContent
	}

	managerStartLine, managerEndLine := FindManagerContainerRange(yamlContent, containerName)
	if managerStartLine < 0 {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	for i := range lines {
		if i < managerStartLine || i > managerEndLine {
			continue
		}
		if strings.TrimSpace(lines[i]) != "securityContext:" {
			continue
		}

		indentStr, indentLen := LeadingWhitespace(lines[i])
		end := i + 1
		for ; end < len(lines); end++ {
			trimmed := strings.TrimSpace(lines[end])
			if trimmed == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent <= indentLen {
				break
			}
		}

		if end >= len(lines) {
			break
		}

		if strings.HasPrefix(strings.TrimSpace(lines[end]), "serviceAccountName:") {
			continue
		}

		lookAheadEnd := min(end+5, len(lines))
		joined := strings.Join(lines[i:lookAheadEnd], "\n")
		if strings.Contains(joined, ".Values.manager.securityContext") {
			return yamlContent
		}

		childIndent := indentStr + "  "
		childIndentWidth := strconv.Itoa(len(childIndent))

		block := []string{
			indentStr + "securityContext:",
			childIndent + "{{- if .Values.manager.securityContext }}",
			childIndent + "{{- toYaml .Values.manager.securityContext | nindent " + childIndentWidth + " }}",
			childIndent + "{{- else }}",
			childIndent + "{}",
			childIndent + "{{- end }}",
		}

		newLines := append([]string{}, lines[:i]...)
		newLines = append(newLines, block...)
		newLines = append(newLines, lines[end:]...)
		return strings.Join(newLines, "\n")
	}

	return yamlContent
}

func templateControllerManagerArgs(yamlContent, containerName string) string {
	managerStartLine, managerEndLine := FindManagerContainerRange(yamlContent, containerName)
	if managerStartLine < 0 || managerEndLine < managerStartLine {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	managerContainerYAML := strings.Join(lines[managerStartLine:managerEndLine+1], "\n")
	if strings.Contains(managerContainerYAML, ".Values.manager.args") {
		return yamlContent
	}

	managerArguments := findManagerArguments(lines, managerStartLine, managerEndLine)
	renderedArguments := renderManagerArguments(managerArguments)

	return replaceManagerArguments(lines, managerEndLine, managerArguments, renderedArguments)
}

// managerArguments describes the existing manager args block and the controller flags
// that must remain under Helm's control.
type managerArguments struct {
	startLine                int
	endLine                  int
	fieldIndent              string
	itemIndent               string
	inlineItemPrefix         string
	metricsBindAddressLine   string
	metricsBindAddressIndent string
	healthProbeBindIndent    string
	webhookPortLine          string
	certificateArgumentLines []string
}

func findManagerArguments(lines []string, managerStartLine, managerEndLine int) managerArguments {
	arguments := managerArguments{startLine: -1, endLine: -1}
	for lineNumber := managerStartLine; lineNumber <= managerEndLine; lineNumber++ {
		trimmedLine := strings.TrimSpace(lines[lineNumber])
		if trimmedLine == "args:" || strings.HasPrefix(trimmedLine, "args: ") {
			arguments.startLine = lineNumber
			arguments.fieldIndent, _ = LeadingWhitespace(lines[lineNumber])
			break
		}
		if !strings.HasPrefix(trimmedLine, "- args:") {
			continue
		}

		arguments.startLine = lineNumber
		dashIndex := strings.Index(lines[lineNumber], "-")
		arguments.inlineItemPrefix = lines[lineNumber][:dashIndex] + "- "
		arguments.itemIndent = lines[lineNumber][:dashIndex] + "  "
		break
	}

	if arguments.startLine < 0 {
		containerIndent, _ := LeadingWhitespace(lines[managerStartLine])
		arguments.fieldIndent = containerIndent + "  "
		arguments.itemIndent = arguments.fieldIndent
		return arguments
	}

	arguments.endLine = arguments.startLine
	for lineNumber := arguments.startLine + 1; lineNumber <= managerEndLine; lineNumber++ {
		trimmedLine := strings.TrimSpace(lines[lineNumber])
		if trimmedLine == "" || !strings.HasPrefix(trimmedLine, "- ") {
			break
		}

		argumentIndent, _ := LeadingWhitespace(lines[lineNumber])
		if arguments.itemIndent == "" {
			arguments.itemIndent = argumentIndent
		}
		if len(argumentIndent) != len(arguments.itemIndent) {
			break
		}

		argumentLine := strings.TrimRight(lines[lineNumber], "\r")
		trimmedArgumentLine := strings.TrimSpace(argumentLine)
		switch {
		case strings.Contains(trimmedArgumentLine, "--metrics-bind-address"):
			arguments.metricsBindAddressLine = argumentLine
			arguments.metricsBindAddressIndent, _ = LeadingWhitespace(argumentLine)
		case strings.Contains(trimmedArgumentLine, "--health-probe-bind-address"):
			// The chart renders this arg from .Values.manager.healthProbeBindAddress.
			arguments.healthProbeBindIndent, _ = LeadingWhitespace(argumentLine)
		case strings.Contains(trimmedArgumentLine, "--webhook-port"):
			arguments.webhookPortLine = argumentLine
		case strings.Contains(trimmedArgumentLine, "--webhook-cert-path"),
			strings.Contains(trimmedArgumentLine, "--metrics-cert-path"):
			arguments.certificateArgumentLines = append(
				arguments.certificateArgumentLines,
				argumentLine,
			)
		}
		arguments.endLine = lineNumber
	}
	if arguments.itemIndent == "" {
		arguments.itemIndent = arguments.fieldIndent + "  "
	}

	return arguments
}

func renderManagerArguments(arguments managerArguments) []string {
	metricsIndent := arguments.metricsBindAddressIndent
	if metricsIndent == "" {
		metricsIndent = arguments.itemIndent
	}
	metricsBindAddressLine := arguments.metricsBindAddressLine
	if metricsBindAddressLine == "" {
		metricsBindAddressLine = arguments.itemIndent + "- --metrics-bind-address=:{{ .Values.metrics.port }}"
	}

	rendered := []string{
		arguments.fieldIndent + "args:",
		metricsIndent + "{{- if .Values.metrics.enabled }}",
		metricsBindAddressLine,
		metricsIndent + "{{- if not .Values.metrics.secure }}",
		metricsIndent + "- --metrics-secure=false",
		metricsIndent + "{{- end }}",
		metricsIndent + "{{- else }}",
		metricsIndent + "# Bind to :0 to disable the controller-runtime managed metrics server",
		metricsIndent + "- --metrics-bind-address=0",
		metricsIndent + "{{- end }}",
	}

	// Always offered, so the address can be set from values.yaml. When the value is
	// empty the chart passes no flag and the manager keeps its own default. "0" turns the
	// server off; toString also matches the number 0 that `--set ...=0` produces.
	healthIndent := arguments.healthProbeBindIndent
	if healthIndent == "" {
		healthIndent = arguments.itemIndent
	}
	rendered = append(rendered,
		healthIndent+"{{- if or .Values.manager.healthProbeBindAddress "+
			"(eq (toString .Values.manager.healthProbeBindAddress) \"0\") }}",
		healthIndent+"- --health-probe-bind-address={{ .Values.manager.healthProbeBindAddress }}",
		healthIndent+"{{- end }}",
	)

	if arguments.webhookPortLine != "" {
		rendered = append(rendered,
			arguments.itemIndent+"{{- if .Values.webhook.enabled }}",
			arguments.webhookPortLine,
			arguments.itemIndent+"{{- else }}",
			arguments.itemIndent+"# Set -1 to disable the webhook server",
			arguments.itemIndent+"- --webhook-port=-1",
			arguments.itemIndent+"{{- end }}",
		)
	}

	rendered = append(rendered,
		arguments.itemIndent+"{{- range .Values.manager.args }}",
		arguments.itemIndent+"- {{ tpl . $ }}",
		arguments.itemIndent+"{{- end }}",
	)

	return append(rendered, arguments.certificateArgumentLines...)
}

func replaceManagerArguments(
	lines []string,
	managerEndLine int,
	arguments managerArguments,
	renderedArgumentLines []string,
) string {
	if arguments.startLine >= 0 {
		if arguments.inlineItemPrefix != "" {
			renderedArgumentLines[0] = arguments.inlineItemPrefix + renderedArgumentLines[0]
		}

		removedLineCount := arguments.endLine - arguments.startLine + 1
		updatedLines := make([]string, 0, len(lines)+len(renderedArgumentLines)-removedLineCount)
		updatedLines = append(updatedLines, lines[:arguments.startLine]...)
		updatedLines = append(updatedLines, renderedArgumentLines...)
		updatedLines = append(updatedLines, lines[arguments.endLine+1:]...)
		return strings.Join(updatedLines, "\n")
	}

	insertionLine := managerEndLine + 1
	if insertionLine == len(lines) && len(lines) > 0 && lines[len(lines)-1] == "" {
		insertionLine--
	}
	updatedLines := make([]string, 0, len(lines)+len(renderedArgumentLines))
	updatedLines = append(updatedLines, lines[:insertionLine]...)
	updatedLines = append(updatedLines, renderedArgumentLines...)
	updatedLines = append(updatedLines, lines[insertionLine:]...)
	return strings.Join(updatedLines, "\n")
}

func templateImageReference(yamlContent, containerName string) string {
	managerStartLine, managerEndLine := FindManagerContainerRange(yamlContent, containerName)
	if managerStartLine < 0 {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	for i := 0; i < len(lines); i++ {
		if i < managerStartLine || i > managerEndLine {
			continue
		}
		// image is the first key of the container when it has no args, command or env before it.
		trimmed := strings.TrimSpace(lines[i])
		itemMarker := ""
		if strings.HasPrefix(trimmed, "- image:") {
			itemMarker, trimmed = "- ", strings.TrimPrefix(trimmed, "- ")
		}
		if !strings.HasPrefix(trimmed, "image:") {
			continue
		}

		if strings.Contains(lines[i], ".Values.manager.image.repository") {
			return yamlContent
		}

		indentStr, indentLen := LeadingWhitespace(lines[i])
		// The keys after the first one of a list item are two spaces deeper than its marker.
		imageIndent := indentStr + itemMarker
		if itemMarker != "" {
			indentStr += "  "
			indentLen += 2
		}

		end := i + 1
		for ; end < len(lines); end++ {
			nextTrimmed := strings.TrimSpace(lines[end])
			if nextTrimmed == "" {
				break
			}
			lineIndent := len(lines[end]) - len(strings.TrimLeft(lines[end], " \t"))
			if lineIndent <= indentLen {
				break
			}
			if lineIndent == indentLen+2 && strings.HasSuffix(nextTrimmed, ":") {
				if strings.Contains(nextTrimmed, "imagePullPolicy") {
					continue
				}
				break
			}
		}

		blockLines := lines[i+1 : end]
		filtered := make([]string, 0, len(blockLines))
		for _, line := range blockLines {
			if strings.Contains(strings.TrimSpace(line), "imagePullPolicy") {
				continue
			}
			filtered = append(filtered, line)
		}
		lines = append(lines[:i+1], append(filtered, lines[end:]...)...)
		end = i + 1 + len(filtered)

		imageLine := imageIndent + "image: \"{{ .Values.manager.image.repository | default \"controller\" }}" +
			"{{- if not (contains \"@\" (.Values.manager.image.repository | default \"controller\")) }}" +
			":{{ .Values.manager.image.tag | default .Chart.AppVersion }}{{- end }}\""
		pullPolicyLineStart := indentStr + "{{- with .Values.manager.image.pullPolicy }}"
		pullPolicyLine := indentStr + "imagePullPolicy: {{ . }}"
		pullPolicyLineEnd := indentStr + "{{- end }}"

		remainder := lines[end:]
		if len(remainder) > 0 && strings.HasPrefix(strings.TrimSpace(remainder[0]), "imagePullPolicy:") {
			remainder = remainder[1:]
		}

		newLines := append([]string{}, lines[:i]...)
		newLines = append(newLines, imageLine, pullPolicyLineStart, pullPolicyLine, pullPolicyLineEnd)
		newLines = append(newLines, remainder...)
		return strings.Join(newLines, "\n")
	}

	return yamlContent
}

// listFields are the fields templated by templateBasicWithStatement whose value is a list
var listFields = map[string]struct{}{
	"tolerations":               {},
	"topologySpreadConstraints": {},
}

// valueIndent returns the indentation of the value of a field whose key is at keyIndent: the
// items of a list go at the indentation of the key, as in the rest of the manifest, and the
// keys of a map two spaces after it.
func valueIndent(key string, keyIndent int) int {
	if _, isList := listFields[key]; isList {
		return keyIndent
	}
	return keyIndent + 2
}

func templateBasicWithStatement(
	yamlContent string,
	key string,
	parentKey string,
	valuePath string,
) string {
	if strings.Contains(yamlContent, valuePath) {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")
	yamlKey := fmt.Sprintf("%s:", key)

	var start, end int
	var indentLen int
	if !strings.Contains(yamlContent, yamlKey) {
		pKeyParts := strings.Split(parentKey, ".")
		pKeyIdx := 0
		pKeyInit := false
		currIndent := 0
		for i := range len(lines) {
			_, lineIndent := LeadingWhitespace(lines[i])
			if pKeyInit && lineIndent <= currIndent {
				return yamlContent
			}
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), pKeyParts[pKeyIdx]) {
				continue
			}

			pKeyIdx++
			pKeyInit = true
			if pKeyIdx >= len(pKeyParts) {
				start = i + 1
				end = start
				break
			}
		}
		_, indentLen = LeadingWhitespace(lines[start])
	} else {
		for i := range len(lines) {
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), yamlKey) {
				continue
			}
			start = i
			end = i + 1
			trimmed := strings.TrimSpace(lines[i])
			if len(trimmed) == len(yamlKey) {
				_, indentLenSearch := LeadingWhitespace(lines[i])
				end = len(lines)
				for j := i + 1; j < len(lines); j++ {
					trimmedJ := strings.TrimSpace(lines[j])
					_, indentLenLine := LeadingWhitespace(lines[j])
					if indentLenLine < indentLenSearch {
						end = j
						break
					}
					if indentLenLine == indentLenSearch && !strings.HasPrefix(trimmedJ, "- ") {
						end = j
						break
					}
				}
			}
			break
		}
		_, indentLen = LeadingWhitespace(lines[start])
	}

	indentStr := strings.Repeat(" ", indentLen)

	var builder strings.Builder
	builder.WriteString(indentStr)
	builder.WriteString("{{- with ")
	builder.WriteString(valuePath)
	builder.WriteString(" }}\n")
	builder.WriteString(indentStr)
	builder.WriteString(yamlKey)
	builder.WriteString(" {{ toYaml . | nindent ")
	builder.WriteString(strconv.Itoa(valueIndent(key, indentLen)))
	builder.WriteString(" }}\n")
	builder.WriteString(indentStr)
	builder.WriteString("{{- end }}\n")

	newBlock := strings.TrimRight(builder.String(), "\n")

	newLines := append([]string{}, lines[:start]...)
	newLines = append(newLines, strings.Split(newBlock, "\n")...)
	newLines = append(newLines, lines[end:]...)
	return strings.Join(newLines, "\n")
}

func templatePriorityClassName(yamlContent string) string {
	if strings.Contains(yamlContent, ".Values.manager.priorityClassName") {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")

	if strings.Contains(yamlContent, "priorityClassName:") {
		pattern := regexp.MustCompile(`(?m)^(\s*)priorityClassName:\s*"?([^"\n]*)"?\s*$`)
		yamlContent = pattern.ReplaceAllString(yamlContent,
			"${1}{{- with .Values.manager.priorityClassName }}\n"+
				"${1}priorityClassName: {{ . | quote }}\n"+
				"${1}{{- end }}")
		return yamlContent
	}

	var insertAt int
	foundTemplate := false
	for i := range lines {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == common.YamlKeyTemplate {
			foundTemplate = true
			continue
		}
		if foundTemplate && trimmed == common.YamlKeySpec {
			insertAt = i + 1
			break
		}
	}

	if insertAt == 0 || insertAt >= len(lines) {
		return yamlContent
	}

	_, indentLen := LeadingWhitespace(lines[insertAt])
	indentStr := strings.Repeat(" ", indentLen)

	block := []string{
		indentStr + "{{- with .Values.manager.priorityClassName }}",
		indentStr + "priorityClassName: {{ . | quote }}",
		indentStr + "{{- end }}",
	}

	newLines := append([]string{}, lines[:insertAt]...)
	newLines = append(newLines, block...)
	newLines = append(newLines, lines[insertAt:]...)
	return strings.Join(newLines, "\n")
}

// templateTerminationGracePeriodSeconds injects terminationGracePeriodSeconds; uses hasKey to allow 0 values.
func templateTerminationGracePeriodSeconds(yamlContent string) string {
	if strings.Contains(yamlContent, ".Values.manager.terminationGracePeriodSeconds") {
		return yamlContent
	}

	lines := strings.Split(yamlContent, "\n")

	if strings.Contains(yamlContent, "terminationGracePeriodSeconds:") {
		pattern := regexp.MustCompile(`(?m)^(\s*)terminationGracePeriodSeconds:\s*\d+\s*$`)
		yamlContent = pattern.ReplaceAllString(yamlContent,
			"${1}{{- if and (hasKey .Values.manager \"terminationGracePeriodSeconds\") "+
				"(ne .Values.manager.terminationGracePeriodSeconds nil) }}\n"+
				"${1}terminationGracePeriodSeconds: {{ .Values.manager.terminationGracePeriodSeconds }}\n"+
				"${1}{{- end }}")
		return yamlContent
	}

	var insertAt int
	for i := range lines {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "serviceAccountName:") {
			insertAt = i + 1
			break
		}
	}

	if insertAt == 0 || insertAt >= len(lines) {
		return yamlContent
	}

	_, indentLen := LeadingWhitespace(lines[insertAt-1])
	indentStr := strings.Repeat(" ", indentLen)

	block := []string{
		indentStr + "{{- if and (hasKey .Values.manager \"terminationGracePeriodSeconds\") " +
			"(ne .Values.manager.terminationGracePeriodSeconds nil) }}",
		indentStr + "terminationGracePeriodSeconds: {{ .Values.manager.terminationGracePeriodSeconds }}",
		indentStr + "{{- end }}",
	}

	newLines := append([]string{}, lines[:insertAt]...)
	newLines = append(newLines, block...)
	newLines = append(newLines, lines[insertAt:]...)
	return strings.Join(newLines, "\n")
}

// MakeContainerArgsConditional makes certificate path args conditional.
func MakeContainerArgsConditional(yamlContent string) string {
	// Make webhook-cert-path arg conditional on certManager.enabled AND webhook.enabled
	if strings.Contains(yamlContent, "--webhook-cert-path") {
		// Match only spaces/tabs for indent to avoid consuming the newline
		webhookArgPattern := regexp.MustCompile(`([ \t]+)-\s*--webhook-cert-path=[^\n]*`)
		yamlContent = webhookArgPattern.ReplaceAllStringFunc(yamlContent, func(match string) string {
			indentMatch := regexp.MustCompile(`^(\s+)`).FindStringSubmatch(match)
			indent := ""
			if len(indentMatch) > 1 {
				indent = indentMatch[1]
			}

			argLine := strings.TrimSpace(match)
			return fmt.Sprintf("%s{{- if and .Values.certManager.enabled .Values.webhook.enabled }}\n%s%s\n%s{{- end }}",
				indent, indent, argLine, indent)
		})
	}

	// Make metrics-cert-path arg conditional on certManager.enabled AND metrics.enabled AND metrics.secure
	if strings.Contains(yamlContent, "--metrics-cert-path") {
		// Match only spaces/tabs for indent to avoid consuming the newline
		metricsArgPattern := regexp.MustCompile(`([ \t]+)-\s*--metrics-cert-path=[^\n]*`)
		yamlContent = metricsArgPattern.ReplaceAllStringFunc(yamlContent, func(match string) string {
			indentMatch := regexp.MustCompile(`^(\s+)`).FindStringSubmatch(match)
			indent := ""
			if len(indentMatch) > 1 {
				indent = indentMatch[1]
			}

			argLine := strings.TrimSpace(match)
			return fmt.Sprintf(
				"%s{{- if and .Values.certManager.enabled .Values.metrics.enabled .Values.metrics.secure }}\n%s%s\n%s{{- end }}",
				indent, indent, argLine, indent)
		})
	}

	return yamlContent
}

// MakeWebhookVolumesConditional makes webhook volumes conditional on certManager.enabled and webhook.enabled.
func MakeWebhookVolumesConditional(yamlContent string) string {
	if strings.Contains(yamlContent, "webhook-certs") && strings.Contains(yamlContent, "secretName: webhook-server-cert") {
		// Match only spaces/tabs for indent to avoid consuming the newline
		volumePattern := regexp.MustCompile(`([ \t]+)-\s*name:\s*webhook-certs[\s\S]*?secretName:\s*webhook-server-cert`)
		yamlContent = volumePattern.ReplaceAllStringFunc(yamlContent, wrapWebhookCertificateBlock)
	}

	return yamlContent
}

// MakeWebhookVolumeMountsConditional makes webhook volume mounts conditional
// on certManager.enabled and webhook.enabled.
func MakeWebhookVolumeMountsConditional(yamlContent string) string {
	webhookCertsPath := "/tmp/k8s-webhook-server/serving-certs"
	if strings.Contains(yamlContent, "webhook-certs") && strings.Contains(yamlContent, webhookCertsPath) {
		// Match only spaces/tabs for indent to avoid consuming the newline
		mountPattern := regexp.MustCompile(
			`([ \t]+)-\s*mountPath:\s*/tmp/k8s-webhook-server/serving-certs[\s\S]*?readOnly:\s*true`)
		yamlContent = mountPattern.ReplaceAllStringFunc(yamlContent, wrapWebhookCertificateBlock)
	}

	return yamlContent
}

// MakeMetricsVolumesConditional wraps metrics volumes with the metrics TLS conditional.
func MakeMetricsVolumesConditional(yamlContent string) string {
	if strings.Contains(yamlContent, "metrics-certs") && strings.Contains(yamlContent, "secretName: metrics-server-cert") {
		// [ \t]+ matches only spaces/tabs so the newline is not consumed by the regexp.
		pattern := regexp.MustCompile(`([ \t]+)-\s*name:\s*metrics-certs[\s\S]*?secretName:\s*metrics-server-cert`)
		yamlContent = wrapWithMetricsTLSConditional(pattern, yamlContent)
	}
	return yamlContent
}

// MakeMetricsVolumeMountsConditional wraps metrics volumeMounts with the metrics TLS conditional.
func MakeMetricsVolumeMountsConditional(yamlContent string) string {
	metricsCertsPath := "/tmp/k8s-metrics-server/metrics-certs"
	if strings.Contains(yamlContent, "metrics-certs") && strings.Contains(yamlContent, metricsCertsPath) {
		// [ \t]+ matches only spaces/tabs so the newline is not consumed by the regexp.
		pattern := regexp.MustCompile(
			`([ \t]+)-\s*mountPath:\s*/tmp/k8s-metrics-server/metrics-certs[\s\S]*?readOnly:\s*true`)
		yamlContent = wrapWithMetricsTLSConditional(pattern, yamlContent)
	}
	return yamlContent
}

func wrapWithMetricsTLSConditional(pattern *regexp.Regexp, yamlContent string) string {
	const metricsCondition = "{{- if and .Values.certManager.enabled .Values.metrics.enabled .Values.metrics.secure }}"
	return pattern.ReplaceAllStringFunc(yamlContent, func(match string) string {
		return wrapBlock(match, metricsCondition)
	})
}
