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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Index", func() {
	DescribeTable("Index",
		func(content, text string, expected string) {
			start, end := Index(content, text)
			if expected == "" {
				Expect(start).To(Equal(-1))
				Expect(end).To(Equal(-1))
				return
			}
			Expect(content[start:end]).To(Equal(expected))
		},
		Entry("finds text with the same indentation",
			unindentedResources, "- a.yaml", "- a.yaml"),
		Entry("finds lines indented differently",
			resourcesWithIndentedComments, unindentedComments, indentedCommentsMatch),
		Entry("finds items indented differently",
			indentedResources, itemsAfterNewline, indentedItemsAfterNewline),
		Entry("does not find text that is not there",
			indentedResources, "- c.yaml", ""),
		Entry("does not ignore differences other than indentation",
			indentedResources, itemsAC, ""),
		Entry("finds a sequence indented under its key",
			indentedConfigurations, unindentedConfigurations, indentedConfigurations),
		Entry("finds the key after a sequence indented under the previous key",
			indentedResourcesBeforeNamespace, unindentedResourcesBeforeNamespace, indentedResourcesBeforeNamespace),
		Entry("finds commented lines that were indented",
			patchesWithIndentedCommentedItem, commentedPatch, indentedCommentedPatchMatch),
		Entry("does not find top-level items in a nested sequence",
			patchesWithNestedItems, itemsAfterNewline, ""),
		Entry("does not find a top-level key that is nested",
			nestedResourcesKey, unindentedResourcesA, ""),
		Entry("does not find nested lines at the level of their parent",
			unnestedKey, nestedKey, ""),
		Entry("does not find lines at the same level that were nested",
			itemsAtDifferentLevels, itemsAfterNewline, ""),
		Entry("does not find top-level items in a sequence nested in a mapping",
			"spec:\n  containers:\n  - name: x\n", "\n- name: x", ""),
		Entry("finds a single line at any indentation",
			"resources:\n  - a.yaml\n  #- b.yaml\n", "#- b.yaml", "#- b.yaml"),
		Entry("does not find a single line indented differently",
			"metadata:\n  foo: bar\n", "    foo: bar", ""),
		Entry("does not find a single indented line between newlines indented differently",
			"metadata:\n  labels:\n    a: b\n", "\n      labels:\n", ""),
		Entry("finds a single line at column 0 between newlines in an indented sequence",
			"resources:\n  - a.yaml\n  - b.yaml\n", "\n- b.yaml\n", "\n  - b.yaml\n"),
		Entry("does not find a single line in the middle of a word",
			"metadata:\n  labels:\n    xfoo: bar\n", "    foo: bar", ""),
		Entry("does not find text made only of spaces",
			"a: b\n", "  ", ""),
		Entry("does not find text whose first line is inside a comment",
			"patches:\n  - path: a.yaml\n#configurations:\n  - kustomizeconfig.yaml\n",
			"configurations:\n- kustomizeconfig.yaml", ""),
		Entry("finds text whose first line is the value of an item",
			patchWithTarget, "path: a\ntarget:", "path: a\n    target:"),
		Entry("does not find text that nests lines under the value of an item",
			patchWithTarget, "path: a\n  target:", ""),
		Entry("finds text that runs from an indented top-level sequence into the next key",
			"resources:\n  - a\n  - b\npatches:\n  - x\n", "- a\n- b\npatches:", "- a\n  - b\npatches:"),
		Entry("finds indented items in a file with CRLF line endings",
			"resources:\r\n  - a.yaml\r\n  - b.yaml\r\n", "- a.yaml\n- b.yaml", "- a.yaml\r\n  - b.yaml"),
		Entry("finds text ending with a newline in a file with CRLF line endings",
			"resources:\r\n  - a.yaml\r\n  - b.yaml\r\n", "\n- a.yaml\n", "\r\n  - a.yaml\r\n"),
		Entry("finds text with CRLF line endings in a file with CRLF line endings",
			"resources:\r\n  - a.yaml\r\n  - b.yaml\r\n", "- a.yaml\r\n- b.yaml", "- a.yaml\r\n  - b.yaml"),
		Entry("does not find a top-level key nested in an item of an indented sequence",
			"resources:\n  - name: a\n    namespace: system\n", "- name: a\nnamespace: system", ""),
		Entry("does not match a blank line of the text with a line holding only spaces",
			"resources:\n  - a.yaml\n  \n", "\n\n", ""),
		Entry("finds commented YAML indented differently after the comment prefix",
			indentedCommentedReplacements, unindentedCommentedReplacements, indentedCommentedReplacements),
		Entry("finds commented YAML indented differently after the comment prefix in an indented list",
			"replacements:\n"+prefixLines(indentedCommentedReplacements, "  "),
			unindentedCommentedReplacements, strings.TrimPrefix(prefixLines(indentedCommentedReplacements, "  "), "  ")),
		Entry("does not find commented lines nested differently after the comment prefix",
			"#- source:\n#    kind: Service\n#    targets:\n",
			"#- source:\n#    kind: Service\n#  targets:", ""),
		Entry("does not find commented lines whose text differs",
			indentedCommentedReplacements, strings.Replace(unindentedCommentedReplacements, "index: 0", "index: 1", 1), ""),
	)
})

const unindentedResources = `resources:
- a.yaml
`

const indentedResources = `resources:
  - a.yaml
  - b.yaml
`

const itemsAC = `- a.yaml
- c.yaml`

const resourcesWithIndentedComments = `resources:
  # first
  # second
  - a.yaml
`

const unindentedComments = `# first
# second
`

const indentedCommentsMatch = `# first
  # second
`

const indentedConfigurations = `configurations:
  - kustomizeconfig.yaml`

const unindentedConfigurations = `configurations:
- kustomizeconfig.yaml`

const indentedResourcesBeforeNamespace = `resources:
  - a.yaml
namespace: system`

const unindentedResourcesBeforeNamespace = `resources:
- a.yaml
namespace: system`

const patchesWithIndentedCommentedItem = `patches:
  - path: a.yaml
  #- path: b.yaml
  #  target:
`

const commentedPatch = `#- path: b.yaml
#  target:
`

const indentedCommentedPatchMatch = `#- path: b.yaml
  #  target:
`

const patchesWithNestedItems = `patches:
  - path: p.yaml
    target:
      - a.yaml
      - b.yaml
`

const nestedResourcesKey = `patches:
  resources:
    - a.yaml
`

const unindentedResourcesA = `resources:
- a.yaml`

const unnestedKey = `foo:
bar: 1
`

const nestedKey = `foo:
  bar: 1
`

const itemsAtDifferentLevels = `resources:
  - a.yaml
    - b.yaml
`

// indentedCommentedReplacements is a commented block in the layout that releases
// up to v4.16 scaffolded: list items indented under their key, and a space after
// the "#" of the first line
const indentedCommentedReplacements = `# - source: # Uncomment the following block if you have any webhook
#     kind: Service
#     name: webhook-service
#   targets:
#     - select:
#         kind: Certificate
#       fieldPaths:
#         - .spec.dnsNames.0
#         - .spec.dnsNames.1
#       options:
#         index: 0
# - source:
#     kind: Service
#   targets:
#     - select:
#         kind: Certificate`

// unindentedCommentedReplacements is the same block with list items at the
// column of their key
const unindentedCommentedReplacements = `#- source: # Uncomment the following block if you have any webhook
#    kind: Service
#    name: webhook-service
#  targets:
#  - select:
#      kind: Certificate
#    fieldPaths:
#    - .spec.dnsNames.0
#    - .spec.dnsNames.1
#    options:
#      index: 0
#- source:
#    kind: Service
#  targets:
#  - select:
#      kind: Certificate`

func prefixLines(text, prefix string) string {
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}
