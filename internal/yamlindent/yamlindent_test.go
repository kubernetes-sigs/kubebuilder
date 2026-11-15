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

var _ = Describe("yamlindent", func() {
	DescribeTable("IsYAML",
		func(path string, expected bool) {
			Expect(IsYAML(path)).To(Equal(expected))
		},
		Entry("a .yaml file", "config/rbac/kustomization.yaml", true),
		Entry("a .yml file", "config/rbac/kustomization.yml", true),
		Entry("a Go file", "cmd/main.go", false),
		Entry("a file without extension", "Makefile", false),
		Entry("a .YAML file in upper case", "config/rbac/Kustomization.YAML", true),
		Entry("a .Yml file in mixed case", "config/rbac/kustomization.Yml", true),
	)

	DescribeTable("opensBlockScalar",
		func(line string, expected bool) {
			Expect(opensBlockScalar(line)).To(Equal(expected))
		},
		Entry("a literal block scalar", "patch: |-", true),
		Entry("a folded block scalar with a comment", "patch: > # comment", true),
		Entry("a block scalar with an anchor", "patch: &p |", true),
		Entry("a block scalar in an item", "- patch: |-", true),
		Entry("a key", "patch:", false),
		Entry("a value", "patch: a", false),
		Entry("a value starting with a pipe", "patch: |a", false),
		Entry("a block scalar with a chomping indicator and a digit", "patch: |2-", true),
		Entry("a value with two chomping indicators", "patch: |--", false),
		Entry("a value with two indentation digits", "patch: |12", false),
		Entry("a value with an indentation digit of 0", "patch: |0", false),
	)

	DescribeTable("opensBlock",
		func(line string, expected bool) {
			Expect(opensBlock(line)).To(Equal(expected))
		},
		Entry("a key", "key:", true),
		Entry("a key with a comment", "key: # comment", true),
		Entry("a literal block scalar", "patch: |", true),
		Entry("a folded block scalar with indicators", "patch: >-2", true),
		Entry("a key with an anchor", "args: &args", true),
		Entry("a key with a tag", "spec: !!map", true),
		Entry("an item key with a block scalar", "- patch: |-", true),
		Entry("a key with a value", "key: value", false),
		Entry("a key with an anchor and a value", "key: &a value", false),
		Entry("a key with a quoted value", `key: "|"`, false),
	)
})

// Fixtures shared by the tests of Index and of the reindenting functions

const patchWithTarget = `patches:
  - path: a
    target:
      kind: D
`

const itemsAfterNewline = `
- a.yaml
- b.yaml`

const indentedItemsAfterNewline = `
  - a.yaml
  - b.yaml`
