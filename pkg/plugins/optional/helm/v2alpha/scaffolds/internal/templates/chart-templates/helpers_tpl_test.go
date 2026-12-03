/*
Copyright 2025 The Kubernetes Authors.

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

package charttemplates

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("HelmHelpers", func() {
	Context("the helpers in _helpers.tpl", func() {
		DescribeTable("renders the ServiceAccount name that the manager runs as",
			func(serviceAccount map[string]any, want string) {
				body := `{{ include "test-project.serviceAccountName" . }}`
				rendered := renderChart(map[string]any{"serviceAccount": serviceAccount, "fullnameOverride": "my-operator"},
					&helperTemplate{body: body})["templates/helper.yaml"]

				Expect(rendered).To(Equal("begin[" + want + "]end"))
			},
			Entry("the chart's ServiceAccount when serviceAccount.enabled is true",
				map[string]any{valuesKeyEnabled: true, valuesKeyName: "ignored"}, "my-operator-controller-manager"),
			Entry("serviceAccount.name when serviceAccount.enabled is false",
				map[string]any{valuesKeyEnabled: false, valuesKeyName: "existing-account"}, "existing-account"),
			Entry("the namespace's default ServiceAccount when serviceAccount.name is default",
				map[string]any{valuesKeyEnabled: false, valuesKeyName: "default"}, "default"),
		)

		DescribeTable("renders resourceName as the full name and the suffix, in at most 63 characters",
			func(fullnameOverride, want string) {
				body := `{{ include "test-project.resourceName" (dict "suffix" "controller-manager" "context" $) }}`
				rendered := renderChart(map[string]any{"fullnameOverride": fullnameOverride},
					&helperTemplate{body: body})["templates/helper.yaml"]

				Expect(rendered).To(Equal("begin[" + want + "]end"))
				Expect(len(want)).To(BeNumerically("<=", 63))
			},
			Entry("a short full name, which stays whole", "my-operator", "my-operator-controller-manager"),
			Entry("a long full name, shortened so the suffix fits",
				strings.Repeat("a", 70), strings.Repeat("a", 44)+"-controller-manager"),
			Entry("a long full name shortened right after a dash, without the dash",
				strings.Repeat("a", 43)+"-"+strings.Repeat("b", 20), strings.Repeat("a", 43)+"-controller-manager"),
		)

		It("fails to render when serviceAccount.enabled is false and serviceAccount.name is not set", func() {
			body := `{{ include "test-project.serviceAccountName" . }}`
			_, err := tryRenderChart(map[string]any{"serviceAccount": map[string]any{valuesKeyEnabled: false}},
				&helperTemplate{body: body})

			Expect(err).To(MatchError(ContainSubstring(
				"serviceAccount.name is required when serviceAccount.enabled is false. Set it to an existing " +
					`ServiceAccount, or to "default" to use the default ServiceAccount of the namespace`)))
		})
	})
})
