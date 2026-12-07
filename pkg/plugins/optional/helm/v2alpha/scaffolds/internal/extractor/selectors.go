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

package extractor

import (
	"slices"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
)

// otherObjectSelectors are the keys whose selectors select namespaces and nodes. The chart does not
// create those objects, so their labels keep the values that config/ selects.
var otherObjectSelectors = []string{"namespaceSelector", "nodeAffinity"}

// selectorTemplates writes the pod selectors of a value that the chart renders from values.yaml,
// such as the affinity of the manager, as template text, which the chart renders with tpl. The name
// label follows the chart name and the manager namespace follows the release namespace, as they do
// in the templates, so a selector still matches the pods that the chart renders. Any other {{ is
// escaped, so it renders as config/ has it.
type selectorTemplates struct {
	detectedPrefix, chartName, managerNamespace string
}

func (s selectorTemplates) apply(value any) any {
	return s.walk(value, true)
}

// walk returns value with its strings as template text. follows is unset under a selector of objects
// that the chart does not create.
func (s selectorTemplates) walk(value any, follows bool) any {
	switch typed := value.(type) {
	case string:
		return appliers.EscapeExistingTemplateSyntax(typed)
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = s.walk(item, follows)
		}
		return items
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			child = s.walk(child, follows && !slices.Contains(otherObjectSelectors, key))
			switch {
			case !follows:
			case key == "matchLabels":
				s.nameLabel(child)
			case key == "matchExpressions":
				s.nameRequirements(child)
			case key == "namespaces":
				s.replace(child, func(namespace string) (string, bool) {
					return "{{ .Release.Namespace }}", namespace == s.managerNamespace
				})
			}
			result[key] = child
		}
		return result
	}
	return value
}

// name returns the template text of a name label value that starts with the prefix.
func (s selectorTemplates) name(value string) (string, bool) {
	suffix, hasPrefix := strings.CutPrefix(value, s.detectedPrefix)
	return "{{ " + common.NameLabelValue(s.chartName, suffix) + " }}", hasPrefix
}

func (s selectorTemplates) nameLabel(matchLabels any) {
	labels, isMap := matchLabels.(map[string]any)
	if !isMap {
		return
	}
	if value, isString := labels[common.LabelAppName].(string); isString {
		if text, follows := s.name(value); follows {
			labels[common.LabelAppName] = text
		}
	}
}

func (s selectorTemplates) nameRequirements(matchExpressions any) {
	requirements, _ := matchExpressions.([]any)
	for _, item := range requirements {
		requirement, isMap := item.(map[string]any)
		if !isMap || requirement["key"] != common.LabelAppName {
			continue
		}
		if operator := requirement["operator"]; operator == "In" || operator == "NotIn" {
			s.replace(requirement["values"], s.name)
		}
	}
}

// replace sets each string of list for which text reports true to the text it returns.
func (s selectorTemplates) replace(list any, text func(string) (string, bool)) {
	items, _ := list.([]any)
	for i, item := range items {
		if value, isString := item.(string); isString {
			if replaced, ok := text(value); ok {
				items[i] = replaced
			}
		}
	}
}
