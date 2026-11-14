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
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// TemplateNameMatchExpressions makes the matchExpressions requirements on the name label follow the
// chart name, as TemplateHelmLabelValues does for the label. Run it after that applier.
func TemplateNameMatchExpressions(
	detectedPrefix, chartName, yamlContent string, resource *unstructured.Unstructured,
) string {
	// A CRD schema and a PersistentVolumeClaim selector, which selects volumes, select no pods.
	if resource.GetKind() == common.KindCRD || resource.GetKind() == kindPersistentVolumeClaim {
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

// replaceNameRequirements makes the value <name> of each pod selector requirement
// "app.kubernetes.io/name In [...]" or "NotIn [...]" follow the chart name, as the name label does,
// so the requirement still selects or leaves out the same pods. Other values, other operators,
// selectors of nodes or namespaces, and pod affinity terms that select other namespaces stay as
// config/ has them.
func replaceNameRequirements(yamlContent, detectedPrefix, chartName string, ownSelectorFollows bool) string {
	lines := strings.Split(yamlContent, "\n")
	inBlockScalar := blockScalarLines(lines)

	var result strings.Builder
	last := 0
	for _, match := range nameRequirementRegex.FindAllStringSubmatchIndex(yamlContent, -1) {
		lineIndex := strings.Count(yamlContent[:match[0]], "\n")
		if inBlockScalar[lineIndex] || inOtherNamespacesSelector(lines, lineIndex) {
			continue
		}
		selectorKey, selectsPods := podSelectorKey(yamlContent, match[0])
		if !selectsPods || (selectorKey == ownSelectorLine && !ownSelectorFollows) {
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

// podSelectorKeys are the keys whose matchExpressions select pods. Other keys, such as
// namespaceSelector or nodeSelectorTerms, select objects whose labels the chart does not set.
var podSelectorKeys = []string{"selector:", "podSelector:", "labelSelector:"}

// ownSelectorLine is the spec.selector line of the resource itself.
const ownSelectorLine = "  selector:"

// podSelectorKey returns the key line above the matchExpressions of the requirement at offset
// start, and whether it is one of podSelectorKeys.
func podSelectorKey(yamlContent string, start int) (string, bool) {
	lines := strings.Split(yamlContent[:start], "\n")
	lines = lines[:len(lines)-1]
	listIndent := -1
	for lineIndex, line := range slices.Backward(lines) {
		trimmed := strings.TrimSpace(line)
		indent := leadingIndent(line)
		if listIndent < 0 {
			switch trimmed {
			case "matchExpressions:":
				listIndent = indent
			case "- matchExpressions:":
				// A list of terms, such as nodeSelectorTerms, does not select pods.
				return "", false
			}
			continue
		}
		if trimmed == "" || indent >= listIndent {
			continue
		}
		isPodSelector := slices.Contains(podSelectorKeys, strings.TrimPrefix(trimmed, "- "))
		return line, isPodSelector && !underVolumeClaimTemplates(lines, lineIndex)
	}
	return "", false
}

// inOtherNamespacesSelector reports whether lines[index] is in the labelSelector of a pod affinity
// term that has namespaces or a namespaceSelector. Such a term can select pods of other namespaces,
// which the chart does not rename, so its selector stays as config/ has it (see
// termSelectsOtherNamespaces).
func inOtherNamespacesSelector(lines []string, index int) bool {
	// Walk up the parents to the nearest selector. A list item can sit at the indent of its parent key.
	limit := leadingIndent(lines[index])
	if strings.HasPrefix(strings.TrimSpace(lines[index]), "- ") {
		limit++
	}
	for j := index - 1; j >= 0; j-- {
		trimmed := strings.TrimSpace(lines[j])
		indent := leadingIndent(lines[j])
		if isYAMLFiller(trimmed) || indent >= limit {
			continue
		}
		key := strings.TrimPrefix(trimmed, "- ")
		if key == "labelSelector:" {
			return siblingSelectsOtherNamespaces(lines, j)
		}
		if strings.HasSuffix(key, "elector:") {
			// selector, podSelector or namespaceSelector: not the labelSelector of a term.
			return false
		}
		limit = indent
		if strings.HasPrefix(trimmed, "- ") {
			limit = indent + 1
		}
	}
	return false
}

// siblingSelectsOtherNamespaces reports whether the map that holds the key at lines[keyIndex] has a
// non-empty namespaces list or a namespaceSelector, as termSelectsOtherNamespaces checks.
func siblingSelectsOtherNamespaces(lines []string, keyIndex int) bool {
	trimmed := strings.TrimSpace(lines[keyIndex])
	itemStart := strings.HasPrefix(trimmed, "- ")
	siblingIndent := leadingIndent(lines[keyIndex])
	if itemStart {
		siblingIndent += 2
	}
	selectsOtherNamespaces := func(line string) bool {
		key, value, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "- "), ":")
		value = strings.TrimSpace(value)
		if value == "null" {
			return false
		}
		return key == "namespaceSelector" || (key == "namespaces" && value != "[]")
	}
	// isSiblingKey reports whether line is a key of the map. A list item at the key indent is a value
	// of a key, such as namespaces, above it.
	isSiblingKey := func(line string) bool {
		return leadingIndent(line) == siblingIndent && !strings.HasPrefix(strings.TrimSpace(line), "- ")
	}
	// Above the key, up to the list item "- key:" that starts the map, or the parent key.
	for j := keyIndex - 1; j >= 0 && !itemStart; j-- {
		trimmed := strings.TrimSpace(lines[j])
		indent := leadingIndent(lines[j])
		if isYAMLFiller(trimmed) || indent > siblingIndent {
			continue
		}
		if indent == siblingIndent {
			if isSiblingKey(lines[j]) && selectsOtherNamespaces(lines[j]) {
				return true
			}
			continue
		}
		// The list item that starts the map holds its first key.
		if indent == siblingIndent-2 && strings.HasPrefix(trimmed, "- ") && selectsOtherNamespaces(lines[j]) {
			return true
		}
		break
	}
	// Below the key, up to the end of the map.
	for _, line := range lines[keyIndex+1:] {
		trimmed := strings.TrimSpace(line)
		if isYAMLFiller(trimmed) || leadingIndent(line) > siblingIndent {
			continue
		}
		if leadingIndent(line) < siblingIndent {
			break
		}
		if isSiblingKey(line) && selectsOtherNamespaces(line) {
			return true
		}
	}
	return false
}

// isYAMLFiller reports whether the trimmed line is blank, a comment, or a Helm action, which do not
// end a YAML block.
func isYAMLFiller(trimmed string) bool {
	return trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "{{")
}

// kindPersistentVolumeClaim is a claim, whose selector selects volumes.
const kindPersistentVolumeClaim = "PersistentVolumeClaim"

// underVolumeClaimTemplates reports whether the key at lines[keyIndex] is under the
// volumeClaimTemplates of a StatefulSet or the volumeClaimTemplate of an ephemeral volume, whose
// claims select volumes, not pods.
func underVolumeClaimTemplates(lines []string, keyIndex int) bool {
	// Walk up the parents. A list item can sit at the indent of its parent key.
	limit := leadingIndent(lines[keyIndex])
	for j := keyIndex - 1; j >= 0; j-- {
		trimmed := strings.TrimSpace(lines[j])
		indent := leadingIndent(lines[j])
		if trimmed == "" || indent >= limit {
			continue
		}
		if trimmed == "volumeClaimTemplates:" || trimmed == "volumeClaimTemplate:" {
			return true
		}
		limit = indent
		if strings.HasPrefix(trimmed, "- ") {
			limit = indent + 1
		}
	}
	return false
}

// PodSelectorKeys returns the label keys that selectors use to find the pods of deployment: its own
// selector, the name and control-plane labels of its pods, which the NetworkPolicies that the chart
// adds also select (see ChartConverter.ManagerPodSelector), and each selector that matches its pods:
// the selector of a resource in others, such as a Service, a NetworkPolicy peer, or a pod affinity
// term of any of them or of deployment.
// It also returns, as release selectors, the requirements of each of those selectors that would match
// the pods only through Helm labels the pods do not have in config/, such as app.kubernetes.io/instance
// set to a release name. The chart checks them against the labels it renders for the release.
// A value of a name requirement that starts with detectedPrefix follows the chart name, as the chart
// renders it (see TemplateNameMatchExpressions), except in a pod affinity term that selects other
// namespaces, which stays as config/ has it (see podAffinitySelectors).
func PodSelectorKeys(
	deployment *unstructured.Unstructured, others []*unstructured.Unstructured, detectedPrefix, chartName string,
) ([]string, [][]common.LabelRequirement) {
	_, keys := podSelector(deployment)
	podLabels, _, _ := unstructured.NestedStringMap(deployment.Object, "spec", "template", "metadata", "labels")
	for _, key := range []string{common.LabelAppName, common.LabelControlPlane} {
		if _, podsHaveIt := podLabels[key]; podsHaveIt {
			keys = appendMissing(keys, key)
		}
	}
	var releaseSelectors [][]common.LabelRequirement
	collect := func(serviceMap, followsChartName bool, raws []map[string]any) {
		for _, raw := range raws {
			selectorKeys, releaseRequirements := matchingSelectorKeys(podLabels, serviceMap, raw)
			for i, requirement := range releaseRequirements {
				releaseRequirements[i].Values = literalValues(requirement)
				if followsChartName {
					releaseRequirements[i].Values = renderedValues(requirement, detectedPrefix, chartName)
				}
			}
			keys = appendMissing(keys, selectorKeys...)
			if len(releaseRequirements) > 0 {
				releaseSelectors = append(releaseSelectors, releaseRequirements)
			}
		}
	}
	collectAffinity := func(object map[string]any) {
		followed, literal := podAffinitySelectors(object)
		collect(false, true, followed)
		collect(false, false, literal)
	}
	collectAffinity(deployment.Object)
	for _, other := range others {
		if raw := otherPodSelectorField(other); raw != nil {
			collect(other.GetKind() == common.KindService, true, []map[string]any{raw})
		}
		collect(false, true, peerPodSelectors(other))
		collectAffinity(other.Object)
	}
	return keys, releaseSelectors
}

// matchingSelectorKeys returns the label keys of raw when it matches the pods with podLabels. A
// requirement on a Helm label that the pods do not have in config/ is not checked, as the chart adds
// that label at install time with a value it knows only then, such as the release name. When every
// requirement of raw is such a requirement, it returns them instead, for the chart to check.
// serviceMap reads raw as the label map of a Service.
func matchingSelectorKeys(
	podLabels map[string]string, serviceMap bool, raw map[string]any,
) ([]string, []common.LabelRequirement) {
	selector, selectorKeys := parsePodSelector(raw, serviceMap)
	if selector == nil || selector.Empty() {
		return nil, nil
	}
	requirements, _ := selector.Requirements()
	known := labels.NewSelector()
	var deferred []common.LabelRequirement
	for _, requirement := range requirements {
		if _, podsHaveIt := podLabels[requirement.Key()]; podsHaveIt ||
			!slices.Contains(helmLabelKeys, requirement.Key()) {
			known = known.Add(requirement)
			continue
		}
		operator, supported := releaseOperators[requirement.Operator()]
		if !supported {
			return nil, nil
		}
		values := requirement.Values().List()
		// The value of managed-by in the chart depends on config/ and on how the chart renders it, so
		// the check does not compare it: NotIn with no values matches any value, and protects the key.
		if requirement.Key() == common.LabelAppManagedBy && (operator == operatorIn || operator == operatorNotIn) {
			operator, values = operatorNotIn, nil
		}
		deferred = append(deferred, common.LabelRequirement{Key: requirement.Key(), Operator: operator, Values: values})
	}
	if known.Empty() {
		return nil, deferred
	}
	if known.Matches(labels.Set(podLabels)) {
		return selectorKeys, nil
	}
	return nil, nil
}

// renderedValues returns the values of requirement as Helm arguments, as the chart renders them: a
// value of the name label that starts with detectedPrefix follows the chart name, and any other
// value stays as config/ has it.
func renderedValues(requirement common.LabelRequirement, detectedPrefix, chartName string) []string {
	values := literalValues(requirement)
	for i, value := range requirement.Values {
		if suffix, follows := strings.CutPrefix(value, detectedPrefix); follows && requirement.Key == common.LabelAppName {
			values[i] = "(" + common.NameLabelValue(chartName, suffix) + ")"
		}
	}
	return values
}

// literalValues returns the values of requirement as quoted Helm arguments, as config/ has them.
func literalValues(requirement common.LabelRequirement) []string {
	values := make([]string, 0, len(requirement.Values))
	for _, value := range requirement.Values {
		values = append(values, strconv.Quote(value))
	}
	return values
}

// operatorIn and operatorNotIn are operators of the chart's failOnSelectorLabels helper.
const (
	operatorIn    = "In"
	operatorNotIn = "NotIn"
)

// releaseOperators maps the operators of a label selector to the ones the chart's
// failOnSelectorLabels helper checks.
var releaseOperators = map[selection.Operator]string{
	selection.In:           operatorIn,
	selection.Equals:       operatorIn,
	selection.DoubleEquals: operatorIn,
	selection.NotIn:        operatorNotIn,
	selection.NotEquals:    operatorNotIn,
	selection.Exists:       "Exists",
	selection.DoesNotExist: "DoesNotExist",
}

// podAffinitySelectors returns the labelSelector of each pod affinity and anti-affinity term in
// object, required or preferred, and of each topology spread constraint, wherever its pod spec is.
// followed are the selectors of the pods in the namespace of the pod, the release namespace, whose
// name requirements follow the chart name. literal are the selectors of the terms that have
// namespaces or a namespaceSelector, which can select pods of other namespaces that the chart does
// not rename, so they stay as config/ has them (see selectsOtherNamespaces).
func podAffinitySelectors(object map[string]any) (followed, literal []map[string]any) {
	for key, value := range object {
		switch typed := value.(type) {
		case map[string]any:
			if key == "podAffinity" || key == "podAntiAffinity" {
				termsFollowed, termsLiteral := affinityTermSelectors(typed)
				followed = append(followed, termsFollowed...)
				literal = append(literal, termsLiteral...)
				continue
			}
			nestedFollowed, nestedLiteral := podAffinitySelectors(typed)
			followed = append(followed, nestedFollowed...)
			literal = append(literal, nestedLiteral...)
		case []any:
			for _, item := range typed {
				itemMap, isMap := item.(map[string]any)
				if !isMap {
					continue
				}
				if selector, found := itemMap["labelSelector"].(map[string]any); found &&
					key == "topologySpreadConstraints" {
					followed = append(followed, selector)
					continue
				}
				nestedFollowed, nestedLiteral := podAffinitySelectors(itemMap)
				followed = append(followed, nestedFollowed...)
				literal = append(literal, nestedLiteral...)
			}
		}
	}
	return followed, literal
}

// affinityTermSelectors returns the labelSelector of each term of a podAffinity or podAntiAffinity,
// split as podAffinitySelectors does.
func affinityTermSelectors(affinity map[string]any) (followed, literal []map[string]any) {
	required, _ := affinity["requiredDuringSchedulingIgnoredDuringExecution"].([]any)
	preferred, _ := affinity["preferredDuringSchedulingIgnoredDuringExecution"].([]any)
	terms := slices.Clone(required)
	for _, item := range preferred {
		if itemMap, isMap := item.(map[string]any); isMap {
			terms = append(terms, itemMap["podAffinityTerm"])
		}
	}
	for _, term := range terms {
		termMap, isMap := term.(map[string]any)
		if !isMap {
			continue
		}
		raw, isMap := termMap["labelSelector"].(map[string]any)
		switch {
		case !isMap:
		case termSelectsOtherNamespaces(termMap):
			literal = append(literal, raw)
		default:
			followed = append(followed, raw)
		}
	}
	return followed, literal
}

// termSelectsOtherNamespaces reports whether a pod affinity term has a non-empty namespaces list or
// a namespaceSelector, so it may select pods outside the namespace of the pod. An empty list and a
// null selector mean the namespace of the pod.
func termSelectsOtherNamespaces(term map[string]any) bool {
	namespaces, _ := term["namespaces"].([]any)
	return len(namespaces) > 0 || term["namespaceSelector"] != nil
}

// otherPodSelectorField returns the selector of object, unless object is a PersistentVolumeClaim,
// whose selector selects volumes.
func otherPodSelectorField(object *unstructured.Unstructured) map[string]any {
	if object.GetKind() == kindPersistentVolumeClaim {
		return nil
	}
	return podSelectorField(object)
}

// helmLabelKeys are the labels that the chart's mergedLabels helper sets on every resource.
var helmLabelKeys = []string{
	common.LabelHelmChart, common.LabelAppName, common.LabelAppInstance, common.LabelAppManagedBy,
}

// SelectorExcludedHelmLabels returns the Helm labels that a selector of the pods of deployment
// excludes, and that the pods do not have: the selector of deployment, and each selector in others
// that matches the pods in config/, such as the selector of a PodDisruptionBudget, a NetworkPolicy
// peer, or a pod affinity term. Adding such a label to the pods would make the selector stop matching
// them, which Kubernetes rejects for the Deployment selector. A DoesNotExist requirement excludes the
// label always. A NotIn requirement excludes it only when its value is in the list, which the chart
// checks at render time, as the value comes from the release. A NotIn on the name label with the
// project name, which follows the chart name, excludes it always, except in a pod affinity term that
// selects other namespaces, whose project name stays as config/ has it.
func SelectorExcludedHelmLabels(
	deployment *unstructured.Unstructured, others []*unstructured.Unstructured, detectedPrefix string,
) common.OmittedHelmLabels {
	podLabels, _, _ := unstructured.NestedStringMap(deployment.Object, "spec", "template", "metadata", "labels")
	raws, literalRaws := podAffinitySelectors(deployment.Object)
	if raw := podSelectorField(deployment); raw != nil {
		raws = append(raws, raw)
	}
	for _, other := range others {
		if other.GetKind() == common.KindService {
			// A Service selector is a label map, which cannot exclude a label.
			continue
		}
		if raw := otherPodSelectorField(other); raw != nil {
			raws = append(raws, raw)
		}
		raws = append(raws, peerPodSelectors(other)...)
		followed, literal := podAffinitySelectors(other.Object)
		raws = append(raws, followed...)
		literalRaws = append(literalRaws, literal...)
	}
	omitted := common.OmittedHelmLabels{IfValueIn: map[string][]string{}}
	for index, raw := range slices.Concat(raws, literalRaws) {
		// The name values of a literal selector stay as config/ has them, so they do not follow the
		// chart name.
		followsChartName := index < len(raws)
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
			switch {
			case requirement.Operator == metav1.LabelSelectorOpDoesNotExist,
				followsChartName && requirement.Operator == metav1.LabelSelectorOpNotIn &&
					requirement.Key == common.LabelAppName && slices.Contains(requirement.Values, detectedPrefix):
				omitted.Always = appendMissing(omitted.Always, requirement.Key)
			case requirement.Operator == metav1.LabelSelectorOpNotIn:
				omitted.IfValueIn[requirement.Key] = appendMissing(omitted.IfValueIn[requirement.Key], requirement.Values...)
			}
		}
	}
	for _, key := range omitted.Always {
		delete(omitted.IfValueIn, key)
	}
	slices.Sort(omitted.Always)
	if len(omitted.IfValueIn) == 0 {
		omitted.IfValueIn = nil
	}
	return omitted
}

// peerPodSelectors returns the podSelector of each peer in the ingress "from" and egress "to" rules
// of a NetworkPolicy. A peer with only a namespaceSelector selects no pods by label.
func peerPodSelectors(object *unstructured.Unstructured) []map[string]any {
	var selectors []map[string]any
	for _, rule := range [][2]string{{"ingress", "from"}, {"egress", "to"}} {
		// NoCopy, as the objects may hold int values, which a deep copy does not accept.
		rawRules, _, _ := unstructured.NestedFieldNoCopy(object.Object, "spec", rule[0])
		rules, _ := rawRules.([]any)
		for _, ruleItem := range rules {
			ruleMap, isMap := ruleItem.(map[string]any)
			if !isMap {
				continue
			}
			peers, _ := ruleMap[rule[1]].([]any)
			for _, peer := range peers {
				peerMap, isMap := peer.(map[string]any)
				if !isMap {
					continue
				}
				if raw, isMap := peerMap["podSelector"].(map[string]any); isMap {
					selectors = append(selectors, raw)
				}
			}
		}
	}
	return selectors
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

// podSelectorField returns the spec.selector or spec.podSelector map of object, or nil.
func podSelectorField(object *unstructured.Unstructured) map[string]any {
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
		for key, value := range raw {
			text, isString := value.(string)
			if !isString {
				return nil, nil
			}
			matchLabels[key] = text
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
