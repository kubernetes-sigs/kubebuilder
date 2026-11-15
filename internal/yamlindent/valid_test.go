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

package yamlindent

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("KeepsValid", func() {
	DescribeTable("KeepsValid",
		func(before, after string, expected bool) {
			Expect(KeepsValid(before, after)).To(Equal(expected))
		},
		Entry("an edit that keeps the YAML valid",
			"resources:\n  - a.yaml\n", "resources:\n  - a.yaml\n  - b.yaml\n", true),
		Entry("an edit that breaks the YAML",
			"resources:\n  - a.yaml\n", "resources:\n  - a.yaml\n- b.yaml\n", false),
		Entry("an edit that breaks a later document",
			"a: 1\n---\nb:\n  - x\n", "a: 1\n---\nb:\n  - x\n - y\n", false),
		Entry("an edit of a file that was not valid YAML before",
			"{{ if .x }}\n- a\n", "{{ if .x }}\n- a\n  - b\n", true),
	)
})
