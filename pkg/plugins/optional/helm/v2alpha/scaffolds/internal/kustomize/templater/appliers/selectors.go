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
	"maps"
	"regexp"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// TemplateNameMatchExpressions makes the matchExpressions requirements on the name label follow the
// chart name, as TemplateHelmLabelValues does for the label. Run it after that applier.
func TemplateNameMatchExpressions(
	detectedPrefix, chartName, yamlContent string, resource *unstructured.Unstructured,
) string {
	// A CRD schema selects nothing.
	if resource.GetKind() == common.KindCRD {
		return yamlContent
	}
	// A Deployment selector is immutable, so the workload's own selector follows the chart name only
	// when the name label of its pods does.
	_, isWorkload, _ := unstructured.NestedFieldNoCopy(resource.Object, "spec", "template")
	podLabels, _, _ := unstructured.NestedStringMap(resource.Object, "spec", "template", "metadata", "labels")
	// The name label follows the chart name when it starts with the prefix (see TemplateHelmLabelValues).
	ownSelectorFollows := !isWorkload || strings.HasPrefix(podLabels[common.LabelAppName], detectedPrefix)
	return replaceNameRequirements(yamlContent, detectedPrefix, chartName, ownSelectorFollows)
}

// nameRequirementRegex matches a requirement "app.kubernetes.io/name In [...]" or "NotIn [...]",
// and captures the prefix of its first value.
var nameRequirementRegex = regexp.MustCompile(
	`(?m)^ *- key: app\.kubernetes\.io/name\n *operator: (?:In|NotIn)\n *values:\n( *- )`)

// replaceNameRequirements makes the value <name> of each requirement "app.kubernetes.io/name In [...]"
// or "NotIn [...]" follow the chart name, as the name label does, so the requirement still selects
// or leaves out the same objects. Other values and other operators stay as config/ has them, and so
// does a requirement for which keepsNameOfConfig is true.
func replaceNameRequirements(yamlContent, detectedPrefix, chartName string, ownSelectorFollows bool) string {
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)

	var result strings.Builder
	last := 0
	for _, match := range nameRequirementRegex.FindAllStringSubmatchIndex(yamlContent, -1) {
		lineIndex := strings.Count(yamlContent[:match[0]], "\n")
		parents := parentLines(lines, lineIndex)
		ownSelector := len(parents) > 1 && lines[parents[1]] == ownSelectorLine
		if inBlockScalar[lineIndex] || keepsNameOfConfig(lines, lineIndex) || (ownSelector && !ownSelectorFollows) {
			continue
		}
		itemPrefix := yamlContent[match[2]:match[3]]
		for item := match[2]; strings.HasPrefix(yamlContent[item:], itemPrefix); {
			valueStart := item + len(itemPrefix)
			valueEnd := valueStart + strings.IndexByte(yamlContent[valueStart:], '\n')
			if valueEnd < valueStart {
				valueEnd = len(yamlContent)
			}
			// A suffix, such as <project>-webhook, stays after the chart name, as in the name label.
			if suffix, hasPrefix := strings.CutPrefix(yamlContent[valueStart:valueEnd], detectedPrefix); hasPrefix {
				result.WriteString(yamlContent[last:valueStart])
				result.WriteString("{{ " + common.NameLabelValue(chartName, suffix) + " | quote }}")
				last = valueEnd
			}
			if valueEnd == len(yamlContent) {
				break
			}
			item = valueEnd + 1
		}
	}
	result.WriteString(yamlContent[last:])
	return result.String()
}

// ownSelectorLine is the spec.selector line of the resource itself.
const ownSelectorLine = "  selector:"

// The keys under which the name label keeps the value of config/.
const (
	// volumeClaimTemplatesKey holds the claim templates of a StatefulSet, which Kubernetes does not
	// allow changing.
	volumeClaimTemplatesKey = "volumeClaimTemplates:"
	// volumeClaimTemplateKey holds the claim template of an ephemeral volume.
	volumeClaimTemplateKey = "volumeClaimTemplate:"
	selectorKey            = "selector:"
)

// otherObjectSelectorKeys are the keys whose selectors select namespaces and nodes. The chart does
// not create those objects, so their labels keep the values that config/ selects.
var otherObjectSelectorKeys = []string{"namespaceSelector:", "nodeSelector:", "nodeAffinity:"}

// keepsNameOfConfig reports whether the name label, or the requirement on it, at lines[index] keeps
// the value of config/. It does when it is an annotation, when it is in a claim template of a
// StatefulSet, or when its selector selects objects that the chart does not create: namespaces,
// nodes, or the volumes of a claim. Everywhere else the name follows the chart name, so every
// selector still matches the labels that the chart renders.
func keepsNameOfConfig(lines []string, index int) bool {
	parents := parentLines(lines, index)
	if len(parents) > 0 && strings.TrimSpace(lines[parents[0]]) == common.YamlKeyAnnotations {
		return true
	}
	isClaim := slices.Contains(lines, "kind: "+kindPersistentVolumeClaim)
	child := index
	for position, parent := range parents {
		key, isItem := strings.CutPrefix(strings.TrimSpace(lines[parent]), "- ")
		// The line of a list item stands for the item. Only a deeper line is in its first key.
		inKey := !isItem || leadingIndent(lines[child]) > leadingIndent(lines[parent])+2
		child = parent
		switch {
		case !inKey:
			continue
		case key == volumeClaimTemplatesKey, slices.Contains(otherObjectSelectorKeys, key):
			return true
		case key != selectorKey:
			continue
		case isClaim && lines[parent] == ownSelectorLine:
			return true
		}
		// The selector of the claim of an ephemeral volume.
		if slices.ContainsFunc(parents[position+1:], func(above int) bool {
			return strings.TrimSpace(lines[above]) == volumeClaimTemplateKey
		}) {
			return true
		}
	}
	return false
}

// parentLines returns the index of the line of each key that holds lines[index], from the nearest
// one to the top of the document. The line of a list item stands for the item.
func parentLines(lines []string, index int) []int {
	var parents []int
	child := lines[index]
	for j := index - 1; j >= 0; j-- {
		line := lines[j]
		if isYAMLFiller(strings.TrimSpace(line)) {
			continue
		}
		// A list item can sit at the indent of the key that holds its list.
		isItem := func(text string) bool { return strings.HasPrefix(strings.TrimSpace(text), "- ") }
		indent, childIndent := leadingIndent(line), leadingIndent(child)
		if indent < childIndent || (indent == childIndent && isItem(child) && !isItem(line)) {
			parents = append(parents, j)
			child = line
		}
	}
	return parents
}

// isYAMLFiller reports whether the trimmed line is blank, a comment, or a Helm action, which do not
// end a YAML block.
func isYAMLFiller(trimmed string) bool {
	return trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{")
}

// kindPersistentVolumeClaim is a claim, whose selector selects volumes.
const kindPersistentVolumeClaim = "PersistentVolumeClaim"

// PodSelectorKeys returns the label keys that selectors use to find the pods of deployment: its own
// selector, the name and control-plane labels of its pods, which the NetworkPolicies that the chart
// adds also select (see ChartConverter.ManagerPodSelector), and the selector of each resource in
// others that matches its pods in config/, such as a Service, a NetworkPolicy or a
// PodDisruptionBudget. The chart fails to render when the values set one of them on the pods.
func PodSelectorKeys(deployment *unstructured.Unstructured, others []*unstructured.Unstructured) []string {
	_, keys := podSelector(deployment)
	podLabels, _, _ := unstructured.NestedStringMap(deployment.Object, "spec", "template", "metadata", "labels")
	for _, key := range []string{common.LabelAppName, common.LabelControlPlane} {
		if _, podsHaveIt := podLabels[key]; podsHaveIt {
			keys = appendMissing(keys, key)
		}
	}
	for _, other := range others {
		selector, selectorKeys := podSelector(other)
		if selector != nil && !selector.Empty() && selector.Matches(labels.Set(podLabels)) {
			keys = appendMissing(keys, selectorKeys...)
		}
	}
	return keys
}

// operatorNotIn is the NotIn operator of a label selector requirement.
const operatorNotIn = "NotIn"

// helmLabelKeys are the labels that the chart's mergedLabels helper sets on every resource.
var helmLabelKeys = []string{
	common.LabelHelmChart, common.LabelAppName, common.LabelAppInstance, common.LabelAppManagedBy,
}

// SelectorExcludedHelmLabels returns, sorted, the Helm labels that a selector of the pods of
// deployment excludes with DoesNotExist or NotIn, and that the pods do not have: the selector of
// deployment, and the selector of each resource in others that matches the pods in config/, such as
// a NetworkPolicy or a PodDisruptionBudget. Adding such a label to the pods would make the selector
// stop matching them, which Kubernetes rejects for the Deployment selector, so the chart leaves the
// label out of the pods.
func SelectorExcludedHelmLabels(deployment *unstructured.Unstructured, others []*unstructured.Unstructured) []string {
	podLabels, _, _ := unstructured.NestedStringMap(deployment.Object, "spec", "template", "metadata", "labels")
	var omitted []string
	for _, object := range append([]*unstructured.Unstructured{deployment}, others...) {
		// A Service selector is a label map, which cannot exclude a label.
		raw := podSelectorField(object)
		if raw == nil || object.GetKind() == common.KindService {
			continue
		}
		var labelSelector metav1.LabelSelector
		if runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &labelSelector) != nil {
			continue
		}
		selector, err := metav1.LabelSelectorAsSelector(&labelSelector)
		if err != nil || selector.Empty() || !selector.Matches(labels.Set(podLabels)) {
			continue
		}
		for _, requirement := range labelSelector.MatchExpressions {
			if _, podsHaveIt := podLabels[requirement.Key]; podsHaveIt || !slices.Contains(helmLabelKeys, requirement.Key) {
				continue
			}
			if requirement.Operator == metav1.LabelSelectorOpDoesNotExist ||
				requirement.Operator == metav1.LabelSelectorOpNotIn {
				omitted = appendMissing(omitted, requirement.Key)
			}
		}
	}
	slices.Sort(omitted)
	return omitted
}

// podSelector returns the selector of the pods that object selects, and its label keys. A Service
// selects by a map of labels; other kinds by a label selector under selector or podSelector.
func podSelector(object *unstructured.Unstructured) (labels.Selector, []string) {
	raw := podSelectorField(object)
	if raw == nil {
		return nil, nil
	}
	return parsePodSelector(raw, object.GetKind() == common.KindService)
}

// podSelectorField returns the spec.selector or spec.podSelector map of object, or nil. The selector
// of a PersistentVolumeClaim selects volumes, so it does not count.
func podSelectorField(object *unstructured.Unstructured) map[string]any {
	if object.GetKind() == kindPersistentVolumeClaim {
		return nil
	}
	for _, field := range []string{"selector", "podSelector"} {
		raw, found, _ := unstructured.NestedFieldNoCopy(object.Object, "spec", field)
		if rawMap, isMap := raw.(map[string]any); found && isMap {
			return rawMap
		}
	}
	return nil
}

// parsePodSelector returns raw as a selector, and its label keys. serviceMap reads raw as the label
// map of a Service selector; otherwise raw is a label selector.
func parsePodSelector(raw map[string]any, serviceMap bool) (labels.Selector, []string) {
	if serviceMap {
		matchLabels := make(map[string]string, len(raw))
		// The selector of a Service is a map of strings.
		for key, value := range raw {
			matchLabels[key], _ = value.(string)
		}
		return labels.SelectorFromSet(matchLabels), slices.Sorted(maps.Keys(matchLabels))
	}
	var labelSelector metav1.LabelSelector
	if runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &labelSelector) != nil {
		return nil, nil
	}
	selector, err := metav1.LabelSelectorAsSelector(&labelSelector)
	if err != nil {
		return nil, nil
	}
	keys := slices.Sorted(maps.Keys(labelSelector.MatchLabels))
	for _, requirement := range labelSelector.MatchExpressions {
		keys = appendMissing(keys, requirement.Key)
	}
	return selector, keys
}

// appendMissing appends each of extra that keys does not have yet.
func appendMissing(keys []string, extra ...string) []string {
	for _, key := range extra {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}
