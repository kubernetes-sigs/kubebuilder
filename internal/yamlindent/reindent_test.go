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

var _ = Describe("reindent", func() {
	DescribeTable("itemColumn",
		func(content string, expected int) {
			lines := strings.Split(content, "\n")
			line := -1
			for i, l := range lines {
				if strings.TrimSpace(l) == marker {
					line = i
				}
			}
			Expect(line).NotTo(Equal(-1), "the content must contain the marker")
			column, ok := itemColumn(lines, line)
			if expected == -1 {
				Expect(ok).To(BeFalse())
				return
			}
			Expect(ok).To(BeTrue())
			Expect(column).To(Equal(expected))
		},
		Entry("returns no indentation for items at column 0, as scaffolded", `resources:
- a.yaml
`+marker+`
`, 0),
		Entry("returns the indentation of items before a marker left at column 0", `resources:
  - a.yaml
  - b.yaml
`+marker+`
`, 2),
		Entry("returns the indentation of items indented by four spaces", `resources:
    - a.yaml
`+marker+`
`, 4),
		Entry("returns the indentation of items after the line", `resources:
`+marker+`
  - a.yaml
`, 2),
		Entry("skips comments between items", `resources:
  - a.yaml
  # a comment
`+marker+`
`, 2),
		Entry("ignores the items of nested sequences", `patches:
  - path: patch.yaml
    target:
      - a
`+marker+`
`, 2),
		Entry("does not look past a top-level key", `resources:
  - a.yaml
patches:
`+marker+`
`, -1),
		Entry("finds no sequence when there are no items", `resources:
`+marker+`
`, -1),
		Entry("finds no sequence for a nested sequence in a mapping", `spec:
  containers:
  - name: x
`+marker+`
`, -1),
		Entry("returns the indentation of items that continue on nested lines", `patches:
  - path: a.yaml
    target:
      kind: A
`+marker+`
`, 2),
	)

	DescribeTable("indentTo",
		func(code string, indent int, expected string) {
			Expect(indentTo(code, indent)).To(Equal(expected))
		},
		Entry("indents sequence items",
			"- a.yaml\n", 2, "  - a.yaml\n"),
		Entry("indents several items and keeps blank lines",
			itemsAfterNewline, 2, indentedItemsAfterNewline),
		Entry("indents the lines that continue an item",
			itemWithFields, 2, indentedItemWithFields),
		Entry("does not change a fragment without indentation to add",
			"- a.yaml\n", 0, "- a.yaml\n"),
		Entry("indents the comments between items",
			itemsWithComment, 2, indentedItemsWithComment),
		Entry("does not change comments",
			commentedItem, 2, commentedItem),
		Entry("does not change a fragment that is already indented",
			"  - a.yaml\n", 2, "  - a.yaml\n"),
		Entry("does not change a fragment that mixes items with other content",
			itemAndKey, 2, itemAndKey),
	)

	DescribeTable("ReindentAt",
		func(content string, offset int, code, expected string) {
			Expect(ReindentAt(content, offset, code)).To(Equal(expected))
		},
		Entry("indents code inserted at the start of a line",
			indentedResourcesA, len(indentedResourcesA), "- b.yaml\n", "  - b.yaml\n"),
		Entry("indents code that starts with a newline",
			indentedResourcesAWithoutNewline, len(indentedResourcesAWithoutNewline), "\n- b.yaml", "\n  - b.yaml"),
		Entry("indents code inserted before a top-level key that follows the sequence",
			indentedResourcesBeforeNamespace, strings.Index(indentedResourcesBeforeNamespace, "namespace:"),
			"- b.yaml\n", "  - b.yaml\n"),
		Entry("indents items at column 1 to the column of the sequence",
			indentedResourcesA, len(indentedResourcesA), " - b.yaml\n   kind: B\n", "  - b.yaml\n    kind: B\n"),
		Entry("does not indent code inserted after the indentation of a line",
			indentedResourcesWithCommentedItem, strings.Index(indentedResourcesWithCommentedItem, "#- b.yaml"),
			"- b.yaml\n", "- b.yaml\n"),
		Entry("does not move inserted items deeper than the sequence",
			indentedResourcesA, len(indentedResourcesA), "    - b.yaml\n", "    - b.yaml\n"),
		Entry("does not move inserted items one column deeper than a sequence at column 0",
			"resources:\n- a.yaml\n", len("resources:\n- a.yaml\n"), " - b.yaml\n", " - b.yaml\n"),
		Entry("does not move items inserted into a block scalar",
			blockScalarPatch, strings.Index(blockScalarPatch, "      - op"), "      - op: add\n", "      - op: add\n"),
	)

	DescribeTable("alignAt",
		func(content string, offset int, code, expected string) {
			Expect(alignAt(content, offset, code)).To(Equal(expected))
		},
		Entry("moves items one column deeper than the sequence to its column",
			indentedResourcesA, len(indentedResourcesA), "   - b.yaml\n     kind: B\n", "  - b.yaml\n    kind: B\n"),
		Entry("moves items at column 1 back to a sequence at column 0",
			"resources:\n- a.yaml\n", len("resources:\n- a.yaml\n"), " - b.yaml\n", "- b.yaml\n"),
		Entry("does not move items at column 1 when there is no sequence yet",
			"resources:\n", len("resources:\n"), " - b.yaml\n", " - b.yaml\n"),
		Entry("moves items deeper than the sequence to its column when nothing nests them",
			indentedResourcesA, len(indentedResourcesA), "    - b.yaml\n", "  - b.yaml\n"),
		Entry("moves items that a formatter indented under the fields of the last item",
			patchWithTarget, len(patchWithTarget), "       - path: b\n         target:\n", "  - path: b\n    target:\n"),
		Entry("does not move items nested under a key",
			patchWithTarget, strings.Index(patchWithTarget, "      kind: D"), "      - x\n", "      - x\n"),
		Entry("does not move items that follow a nested item at the same column",
			nestedItems, len(nestedItems), "      - c\n", "      - c\n"),
		Entry("does not move items in a block scalar",
			blockScalarPatch, strings.Index(blockScalarPatch, "      - op"), "      - op: add\n", "      - op: add\n"),
		Entry("does not move items in a block scalar of an item at column 0",
			plainBlockScalarPatch, strings.Index(plainBlockScalarPatch, "    - op"), "    - op: add\n", "    - op: add\n"),
		Entry("does not move items in a block scalar after the fields of an item in it",
			plainBlockScalarPatch, len(plainBlockScalarPatch), "      - op: replace\n", "      - op: replace\n"),
		Entry("does not move items in a block scalar after an item with a value in it",
			"patches:\n- target:\n    kind: D\n  patch: |-\n    - op: add\n",
			len("patches:\n- target:\n    kind: D\n  patch: |-\n    - op: add\n"),
			"      - op: replace\n", "      - op: replace\n"),
		Entry("does not move items under a key with an anchor",
			"spec:\n  - name: a\n    args: &args\n", len("spec:\n  - name: a\n    args: &args\n"),
			"      - --x\n", "      - --x\n"),
	)
})

const marker = "# +kubebuilder:scaffold:x"

const blockScalarPatch = `patches:
  - target:
      kind: Deployment
    patch: |-
      - op: add
        path: /a
`

const plainBlockScalarPatch = `patches:
- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /a
`

const nestedItems = `patches:
  - path: a
    names:
      - a
        # comment
      - b
`

const itemWithFields = `- path: patch.yaml
  target:
    kind: A
`

const indentedItemWithFields = `  - path: patch.yaml
    target:
      kind: A
`

const itemsWithComment = `- a.yaml
# note
- b.yaml
`

const indentedItemsWithComment = `  - a.yaml
  # note
  - b.yaml
`

const commentedItem = `#     - select:
#         kind: A
`

const itemAndKey = `- a.yaml
key: value
`

const indentedResourcesA = `resources:
  - a.yaml
`

const indentedResourcesAWithoutNewline = `resources:
  - a.yaml`

const indentedResourcesWithCommentedItem = `resources:
  - a.yaml
  #- b.yaml
`
