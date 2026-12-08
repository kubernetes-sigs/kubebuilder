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
)

var _ = Describe("TemplateServiceMonitor", func() {
	const secureOrNot = "{{ if .Values.metrics.secure }}https{{ else }}http{{ end }}"

	It("makes the port and the scheme of an endpoint follow metrics.secure", func() {
		result := TemplateServiceMonitor("spec:\n  endpoints:\n  - port: https\n    scheme: https\n")

		Expect(result).To(Equal("spec:\n  endpoints:\n  - port: " + secureOrNot + "\n    scheme: " + secureOrNot + "\n"))
	})

	It("keeps an annotation whose key ends with port or scheme as config/ has it", func() {
		annotations := "metadata:\n  annotations:\n    crew.testproject.org/port: https\n" +
			"    crew.testproject.org/scheme: https\n"

		Expect(TemplateServiceMonitor(annotations)).To(Equal(annotations))
	})
})
