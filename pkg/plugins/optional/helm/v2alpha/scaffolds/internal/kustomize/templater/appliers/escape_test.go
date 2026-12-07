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
)

var _ = Describe("EscapeExistingTemplateSyntax", func() {
	// To Kubernetes, {{ in the kustomize output is plain text. The chart must render it unchanged.
	DescribeTable("makes a template engine render {{ text from config/ as written",
		func(content string) {
			chart, err := template.New("chart").Parse(EscapeExistingTemplateSyntax(content))
			Expect(err).NotTo(HaveOccurred())
			var rendered strings.Builder
			Expect(chart.Execute(&rendered, nil)).To(Succeed())

			Expect(rendered.String()).To(Equal(content))
		},
		Entry("an expression", `default: "Branch: {{ .Spec.Branch }}"`),
		Entry("two expressions on one line", `default: "From {{ .Source }} to {{ .Target }}"`),
		Entry("an expression with quotes", `default: '{{ .Config.Message "default" }}'`),
		Entry("an expression with quotes that YAML escapes",
			`description: "example: {{ index .Labels \"asset-id\" }}"`),
		Entry("text that looks like a Helm value", `note: "{{ .Values.manager.replicas }}"`),
		Entry("text that looks like a Helm condition", `note: "{{ if .Values.enabled }}on{{ end }}"`),
		Entry("an opening {{ without a closing }}", `pattern: "{{name"`),
		Entry("an opening {{ in one field and a closing }} in another", "first: \"{{ a\"\nsecond: \"b }}\""),
		Entry("content without {{", `message: "No templates here"`),
	)
})
