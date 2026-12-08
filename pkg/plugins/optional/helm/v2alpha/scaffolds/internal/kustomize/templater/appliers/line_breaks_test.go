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
	"text/template"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	sigsyaml "sigs.k8s.io/yaml"
)

var _ = Describe("QuoteValuesWithYAMLLineBreaks", func() {
	// decode reads content as Helm does.
	decode := func(content string) map[string]any {
		var object map[string]any
		ExpectWithOffset(1, sigsyaml.Unmarshal([]byte(content), &object)).To(Succeed(), "content:\n%s", content)
		return object
	}

	DescribeTable("writes each value with a YAML line break on one line, as the same string",
		func(value string) {
			object := map[string]any{k8sObjectMetadataField: map[string]any{
				"annotations": map[string]any{"crew.testproject.org/note": value, "crew.testproject.org/shift": "night"},
				labelsField:   map[string]any{"crew.testproject.org/team": "deck"},
			}, "command": []any{value, "/manager"}}
			content, err := sigsyaml.Marshal(object)
			Expect(err).NotTo(HaveOccurred())

			quoted := QuoteValuesWithYAMLLineBreaks(string(content))

			Expect(quoted).NotTo(ContainSubstring("\u2028"))
			Expect(quoted).NotTo(ContainSubstring("\u2029"))
			Expect(decode(quoted)).To(Equal(object))
			Expect(quoted).To(ContainSubstring("\n    crew.testproject.org/shift: night\n  labels:\n"))
		},
		Entry("a line separator inside one line", "deck\u2028crew"),
		Entry("a paragraph separator and a final space", "deck\u2029crew "),
		Entry("a line feed, then a line separator and an indented word", "start\n\u2028 end"),
		Entry("a final line feed and line separator, which put the next key on the same line",
			"deck crew\n\u2028"),
		Entry("a line separator first, then a line feed", "\u2028\ndeck"),
		Entry("a single quote and a line separator", "deck's\u2028crew"),
		Entry("a line feed and line separator inside the value and at its end", "a\n\u2028b\n\u2028"),
	)

	DescribeTable("writes a value of a key named next that ends with a line separator on one line, as the same string",
		func(value string) {
			object := map[string]any{k8sObjectMetadataField: map[string]any{
				"annotations": map[string]any{"next": value},
				labelsField:   map[string]any{"crew.testproject.org/team": "deck"},
			}}
			content, err := sigsyaml.Marshal(object)
			Expect(err).NotTo(HaveOccurred())

			quoted := QuoteValuesWithYAMLLineBreaks(string(content))

			Expect(quoted).NotTo(ContainSubstring("\u2028"))
			Expect(decode(quoted)).To(Equal(object))
		},
		Entry("a line feed, then a final line separator", "value\n\u2028"),
		Entry("a final line separator", "value\u2028"),
	)

	// The escape step writes each {{ as text, so the YAML escapes of the value are never inside a
	// Helm string. The chart then renders the same value, wherever it is.
	DescribeTable("writes a value whose template text has a quote on one line, and the chart renders the same string",
		func(content string) {
			quoted := QuoteValuesWithYAMLLineBreaks(content)

			Expect(quoted).NotTo(ContainSubstring("\u2028"))
			Expect(decode(quoted)).To(Equal(decode(content)))
			chart, err := template.New("chart").Parse(EscapeExistingTemplateSyntax(quoted))
			Expect(err).NotTo(HaveOccurred())
			var rendered strings.Builder
			Expect(chart.Execute(&rendered, nil)).To(Succeed())
			Expect(decode(rendered.String())).To(Equal(decode(content)))
		},
		Entry("a value outside labels and annotations", "data:\n  note: '{{ \"deck\" }}\u2028crew'\n"),
		Entry("an annotation of the resource", "metadata:\n  annotations:\n"+
			"    crew.testproject.org/note: '{{ \"deck\" }}\u2028crew'\n    crew.testproject.org/shift: night\n"),
		Entry("an annotation of a pod template", "spec:\n  template:\n    metadata:\n      annotations:\n"+
			"        crew.testproject.org/note: '{{ \"deck\" }}\u2028crew'\n"),
	)

	It("keeps content without YAML line breaks as it is", func() {
		content := "metadata:\n  annotations:\n    crew.testproject.org/note: |-\n      deck\n      crew\n"

		Expect(QuoteValuesWithYAMLLineBreaks(content)).To(Equal(content))
	})

	It("writes the template text of a value without quotes or escapes in it unchanged", func() {
		content := "metadata:\n  annotations:\n    crew.testproject.org/note: '{{ .Shift }}\u2028crew'\n"

		quoted := QuoteValuesWithYAMLLineBreaks(content)

		Expect(strings.Count(quoted, "\n")).To(Equal(3))
		Expect(quoted).To(ContainSubstring(`"{{ .Shift }}\u2028crew"`))
	})
})
