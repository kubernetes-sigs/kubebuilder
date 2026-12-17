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

package machinery

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("insertStrings in YAML files", func() {
	const path = "config/crd/kustomization.yaml"

	var fragments CodeFragmentsMap

	BeforeEach(func() {
		fragments = CodeFragmentsMap{
			NewMarkerFor(path, "resource"): {"- bases/crew_captains.yaml\n"},
			NewMarkerFor(path, "patch"):    {"#- path: patches/webhook_in_captains.yaml\n"},
		}
	})

	DescribeTable("should insert list items indented as the list they join",
		func(content, expected string) {
			result, err := insertStrings(path, content, fragments)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(result)).To(Equal(expected))
		},
		Entry("at column 0, as scaffolded",
			"resources:\n- bases/crew_sailors.yaml\n# +kubebuilder:scaffold:resource\n"+
				"patches:\n# +kubebuilder:scaffold:patch\n",
			"resources:\n- bases/crew_sailors.yaml\n- bases/crew_captains.yaml\n# +kubebuilder:scaffold:resource\n"+
				"patches:\n#- path: patches/webhook_in_captains.yaml\n# +kubebuilder:scaffold:patch\n",
		),
		Entry("indented, as a formatter left the list",
			"resources:\n  - bases/crew_sailors.yaml\n# +kubebuilder:scaffold:resource\n"+
				"patches:\n# +kubebuilder:scaffold:patch\n",
			"resources:\n  - bases/crew_sailors.yaml\n  - bases/crew_captains.yaml\n# +kubebuilder:scaffold:resource\n"+
				"patches:\n#- path: patches/webhook_in_captains.yaml\n# +kubebuilder:scaffold:patch\n",
		),
		Entry("indented, in a file with CRLF line endings",
			"resources:\r\n  - bases/crew_sailors.yaml\r\n# +kubebuilder:scaffold:resource\r\n",
			"resources:\n  - bases/crew_sailors.yaml\n  - bases/crew_captains.yaml\n# +kubebuilder:scaffold:resource\n",
		),
	)

	It("should not indent what it inserts in files that are not YAML", func() {
		result, err := insertStrings("main.go",
			"resources:\n  - bases/crew_sailors.yaml\n// +kubebuilder:scaffold:resource\n",
			CodeFragmentsMap{NewMarkerFor("main.go", "resource"): {"- bases/crew_captains.yaml\n"}})
		Expect(err).NotTo(HaveOccurred())
		Expect(string(result)).To(ContainSubstring("\n- bases/crew_captains.yaml\n"))
	})
})
