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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// renderExpression renders a Helm expression as the value of an annotation, so a test checks the
// string that the chart renders from it.
func renderExpression(expression string, values map[string]any) string {
	rendered, err := renderTemplate("metadata:\n  annotations:\n    {{- include \"test-project.mergedAnnotations\" "+
		"(dict \"manifest\" (dict \"key\" "+expression+")) | nindent 4 }}\n", values)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "expression: %s", expression)
	annotations, _ := stringMap(rawResource(rendered), metadataKey, annotationsField)
	ExpectWithOffset(1, annotations).To(HaveKey("key"), "expression: %s", expression)
	return annotations["key"]
}

// blockLine and secondBlockLine are lines of a block scalar in the entries below.
const (
	blockLine       = "      deck"
	secondBlockLine = "      engine"
)

var _ = Describe("entryExpression", func() {
	DescribeTable("returns the value of an entry as an expression that renders it",
		func(lines []string, wantExpression, wantRendered string) {
			expression, ok := entryExpression(lines)

			Expect(ok).To(BeTrue())
			Expect(expression).To(Equal(wantExpression))
			Expect(renderExpression(expression, nil)).To(Equal(wantRendered))
		},
		Entry("a plain value", []string{"    note: deck"}, `"deck"`, teamDeck),
		Entry("a quoted value", []string{`    note: "deck: engine # night"`},
			`"deck: engine # night"`, "deck: engine # night"),
		Entry("a value that reads as a number", []string{`    note: "007"`}, `"007"`, "007"),
		Entry("an empty value", []string{`    note: ""`}, `""`, ""),
		Entry("one action, without its quote function",
			[]string{`    note: {{ include "test-project.name" . | quote }}`},
			`(include "test-project.name" .)`, testChartName),
		Entry("text and actions, as the inject-ca-from annotation has",
			[]string{`    note: {{ .Release.Namespace }}/{{ include "test-project.name" . }}-serving-cert`},
			"(tpl `{{ .Release.Namespace }}/{{ include \"test-project.name\" . }}-serving-cert` $)",
			"ns/test-project-serving-cert"),
		Entry("text around a value that is not set, which renders as no text, as Helm renders it",
			[]string{`    note: team-{{ .Values.team }}-end`}, "(tpl `team-{{ .Values.team }}-end` $)", "team--end"),
		Entry("an if action, which renders its text only when its condition is true",
			[]string{`    note: '{{ if .Values.onDuty }}on{{ end }}'`}, "(tpl `{{ if .Values.onDuty }}on{{ end }}` $)", ""),
		Entry("template text that the chart escapes", []string{`    note: '{{ "{{ .Spec.Branch }}" }}'`},
			`"{{ .Spec.Branch }}"`, "{{ .Spec.Branch }}"),
		Entry("a carriage return beside an action, which a Go string keeps",
			[]string{`    note: "deck\rcrew {{ .Release.Name }}"`}, `(tpl "deck\rcrew {{ .Release.Name }}" $)`,
			"deck\rcrew captain"),
		Entry("a backtick beside an action, which a Go string keeps",
			[]string{"    note: 'deck`crew {{ .Release.Name }}'"}, "(tpl \"deck`crew {{ .Release.Name }}\" $)",
			"deck`crew captain"),
		Entry("a literal block (|) with an action, which keeps its lines",
			[]string{"    note: |", "      deck {{ .Release.Name }}", secondBlockLine},
			"(tpl `deck {{ .Release.Name }}\nengine\n` $)", "deck captain\nengine\n"),
		Entry("a trim marker beside text, which removes the space before the action",
			[]string{`    note: 'deck {{- .Release.Name }}'`}, "(tpl `deck {{- .Release.Name }}` $)", "deckcaptain"),
		Entry("template text that the chart escapes, beside an action",
			[]string{`    note: '{{ "{{ .Spec.Branch }}" }}-{{ .Release.Name }}'`},
			"(tpl `{{ \"{{ .Spec.Branch }}\" }}-{{ .Release.Name }}` $)", "{{ .Spec.Branch }}-captain"),
		Entry("a literal block (|), which keeps its final line break",
			[]string{"    note: |", blockLine, secondBlockLine}, `"deck\nengine\n"`, "deck\nengine\n"),
		Entry("a strip block (|-), without a final line break",
			[]string{"    note: |-", blockLine, secondBlockLine}, `"deck\nengine"`, "deck\nengine"),
		Entry("a keep block (|+) that ends with a blank line", []string{"    note: |+", blockLine, ""},
			`"deck\n\n"`, "deck\n\n"),
		Entry("text that has the action placeholder", []string{"    note: see __helm_action_0__ here"},
			`"see __helm_action_0__ here"`, "see __helm_action_0__ here"),
		Entry("text that has the action placeholder, beside an action",
			[]string{"    note: __helm_action_0__ {{ .Release.Name }}"},
			"(tpl `__helm_action_0__ {{ .Release.Name }}` $)", "__helm_action_0__ captain"),
		// kustomize writes a value with a tab in double quotes, so YAML cannot read it once the chart
		// escapes its {{, and the placeholders stand for the actions while YAML reads it.
		Entry("escaped template text and the action placeholder in a double-quoted value",
			[]string{`    note: "{{ "{{" }} x }}\t__helm_action_0__"`},
			"(tpl `{{ \"{{\" }} x }}\t__helm_action_0__` $)", "{{ x }}\t__helm_action_0__"),
	)

	It("reads a null value as an empty string, as Kubernetes does", func() {
		expression, ok := entryExpression([]string{"    note: null"})
		Expect(ok).To(BeTrue())
		Expect(expression).To(Equal(`""`))
	})
})

var _ = Describe("an entry with an if action", func() {
	It("renders the text of the if when the values make its condition true", func() {
		expression, ok := entryExpression([]string{`    note: '{{ if .Values.onDuty }}on{{ end }}'`})
		Expect(ok).To(BeTrue())
		Expect(renderExpression(expression, map[string]any{"onDuty": true})).To(Equal("on"))
	})
})

var _ = Describe("manifestEntries", func() {
	It("declares the entries as a variable, and sets an entry that config/ wraps in an if under the same if", func() {
		body := strings.Split(`    {{- if .Values.crd.keep }}
    "helm.sh/resource-policy": keep
    {{- end }}
    crew.testproject.org/team: deck`, "\n")
		entries, ok := manifestEntries(body, nil)
		Expect(ok).To(BeTrue())
		manifest := common.Manifest{Name: "manifestAnnotations", Entries: entries}

		block := common.AnnotationsBlock(testChartName, 2, manifest, "")

		Expect(block[:4]).To(Equal([]string{
			`  {{- $manifestAnnotations := dict "crew.testproject.org/team" "deck" }}`,
			`  {{- if .Values.crd.keep }}`,
			`  {{- $_ := set $manifestAnnotations "helm.sh/resource-policy" "keep" }}`,
			`  {{- end }}`,
		}))
		for keep, want := range map[any]map[string]string{
			true:  {policy: "keep", teamKey: teamDeck},
			false: {teamKey: teamDeck},
			nil:   {teamKey: teamDeck},
		} {
			rendered, err := renderTemplate("metadata:\n"+strings.Join(block, "\n")+"\n",
				map[string]any{crdKey: map[string]any{"keep": keep}})
			Expect(err).NotTo(HaveOccurred())
			annotations, _ := stringMap(rawResource(rendered), metadataKey, annotationsField)
			Expect(annotations).To(Equal(want), "crd.keep=%v", keep)
		}
	})

	It("does not read an if action inside a multi-line value as a condition of the next entries", func() {
		body := strings.Split(`    crew.testproject.org/note: |
      {{ if .Values.showNote }}
      visible{{ end }}
    crew.testproject.org/team: deck`, "\n")
		entries, ok := manifestEntries(body, nil)
		Expect(ok).To(BeTrue())
		Expect(entries).To(HaveLen(2))
		for _, entry := range entries {
			Expect(entry.Condition).To(BeEmpty(), "entry %s", entry.Key)
		}
	})

	It("returns no entries for a block with no entries", func() {
		entries, ok := manifestEntries(nil, nil)
		Expect(ok).To(BeTrue())
		Expect(entries).To(BeEmpty())
	})

	It("reports a map that YAML cannot read", func() {
		_, ok := manifestEntries([]string{`    t00: "unclosed`, `    t01: deck`}, nil)
		Expect(ok).To(BeFalse())
	})

	// The chart can only keep such a map as config/ wrote it, as Kubernetes reads a label or an
	// annotation only as a string. A nested metadata, such as one in the spec of a custom resource,
	// may have a value of another type.
	It("reports a map with a value that is not a string", func() {
		_, ok := manifestEntries([]string{`    size: 3`, `    crew.testproject.org/team: deck`}, nil)
		Expect(ok).To(BeFalse())
	})

	// The chart escapes the {{ of config/, so the key holds an action that prints it.
	It("reports a map with a key that has template text", func() {
		_, ok := manifestEntries([]string{`    '{{ "{{" }} .Release.Name }}/team': deck`}, nil)
		Expect(ok).To(BeFalse())
	})

	DescribeTable("leaves out a label that the labels helper already sets to the same value",
		func(body string, want []common.ManifestEntry) {
			entries, ok := labelEntries(testChartName, strings.Split(body, "\n"))
			Expect(ok).To(BeTrue())
			Expect(entries).To(Equal(want))
		},
		Entry("the managed-by label of Helm and the name label that follows the chart name, beside another label",
			"    app.kubernetes.io/managed-by: {{ .Release.Service | quote }}\n"+
				`    app.kubernetes.io/name: {{ include "test-project.name" . | quote }}`+"\n"+
				"    control-plane: controller-manager",
			[]common.ManifestEntry{{Key: "control-plane", Value: `"controller-manager"`}}),
		Entry("only the managed-by label of Helm and the name label that follows the chart name",
			"    app.kubernetes.io/managed-by: {{ .Release.Service | quote }}\n"+
				`    app.kubernetes.io/name: {{ include "test-project.name" . | quote }}`, nil),
		Entry("a managed-by or name label with another value, which stays",
			"    app.kubernetes.io/managed-by: argocd\n    app.kubernetes.io/name: fleet",
			[]common.ManifestEntry{
				{Key: "app.kubernetes.io/managed-by", Value: `"argocd"`},
				{Key: "app.kubernetes.io/name", Value: `"fleet"`},
			}),
	)
})
