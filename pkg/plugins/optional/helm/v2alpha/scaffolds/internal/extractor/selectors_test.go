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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("the selectors of a value that the chart renders with tpl", func() {
	const (
		nameLabel    = "app.kubernetes.io/name"
		nameTemplate = `{{ include "sailor.name" . }}`
		matchLabels  = "matchLabels"
		expressions  = "matchExpressions"
		project      = "sailor"
	)
	var selectors selectorTemplates

	BeforeEach(func() {
		selectors = selectorTemplates{detectedPrefix: project, chartName: project, managerNamespace: "sailor-system"}
	})

	requirement := func(operator string, values ...any) map[string]any {
		return map[string]any{"key": nameLabel, "operator": operator, "values": values}
	}

	It("makes the name label follow the chart name in both forms of a pod selector", func() {
		Expect(selectors.apply(map[string]any{"labelSelector": map[string]any{
			matchLabels: map[string]any{nameLabel: project, "tier": "deck"},
			expressions: []any{requirement("In", project, "other"), requirement("NotIn", "sailor-webhook")},
		}})).To(Equal(map[string]any{"labelSelector": map[string]any{
			matchLabels: map[string]any{nameLabel: nameTemplate, "tier": "deck"},
			expressions: []any{
				requirement("In", nameTemplate, "other"),
				requirement("NotIn", `{{ print (include "sailor.name" . | trunc 55) "-webhook" }}`),
			},
		}}))
	})

	It("makes the manager namespace of a term follow the release namespace", func() {
		Expect(selectors.apply(map[string]any{"namespaces": []any{"sailor-system", "harbor"}})).To(Equal(
			map[string]any{"namespaces": []any{"{{ .Release.Namespace }}", "harbor"}}))
	})

	DescribeTable("keeps a selector of objects that the chart does not create as config/ has it",
		func(key string) {
			input := map[string]any{key: map[string]any{
				matchLabels: map[string]any{nameLabel: project},
				expressions: []any{requirement("In", project)},
			}}

			Expect(selectors.apply(input)).To(Equal(input))
		},
		Entry("a namespaceSelector, which selects namespaces", "namespaceSelector"),
		Entry("a node affinity, which selects nodes", "nodeAffinity"),
	)

	It("writes {{ from config/ as text, so the chart renders it as written", func() {
		Expect(selectors.apply([]any{map[string]any{"topologyKey": "{{ zone }}"}})).To(Equal(
			[]any{map[string]any{"topologyKey": `{{ "{{" }} zone }}`}}))
	})

	It("does not change the value it reads", func() {
		input := map[string]any{matchLabels: map[string]any{nameLabel: project}}

		selectors.apply(input)

		Expect(input).To(Equal(map[string]any{matchLabels: map[string]any{nameLabel: project}}))
	})
})
