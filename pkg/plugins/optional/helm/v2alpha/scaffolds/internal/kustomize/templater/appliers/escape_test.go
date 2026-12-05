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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	sigsyaml "sigs.k8s.io/yaml"
)

var _ = Describe("EscapeExistingTemplateSyntax", func() {
	// Text from config/ that only starts like the Helm keywords end and else renders as written.
	DescribeTable("renders {{ }} text from config/ as written",
		func(text string) {
			input := "metadata:\n  annotations:\n    crew.testproject.org/note: '" + text + "'\n"
			rendered, err := renderTemplate(EscapeExistingTemplateSyntax(input), nil)
			Expect(err).NotTo(HaveOccurred())

			var resource struct {
				Metadata struct {
					Annotations map[string]string `json:"annotations"`
				} `json:"metadata"`
			}
			Expect(sigsyaml.Unmarshal([]byte(rendered), &resource)).To(Succeed())
			Expect(resource.Metadata.Annotations).To(HaveKeyWithValue("crew.testproject.org/note", text))
		},
		Entry("a word that starts with end", "{{ endpoint }}"),
		Entry("a word that starts with else", "{{ elsewhere }}"),
		Entry("a field", "{{ .Spec.Branch }}"),
	)

	DescribeTable("keeps the Helm actions end and else",
		func(input string) {
			Expect(EscapeExistingTemplateSyntax(input)).To(Equal(input))
		},
		Entry("with spaces", "{{- if .Values.enabled }}\na: b\n{{- else }}\na: c\n{{- end }}\n{{ end }}"),
		Entry("with tabs", "{{- if .Values.enabled }}\na: b\n{{-\telse\t-}}\na: c\n{{ end\t-}}"),
	)
})
