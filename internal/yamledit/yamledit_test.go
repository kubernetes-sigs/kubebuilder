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

package yamledit

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	// scaffolded is a kustomization as Kubebuilder scaffolds it
	scaffolded = `resources:
- role.yaml
- role_binding.yaml
# +kubebuilder:scaffold:resource
patches:
- path: manager_patch.yaml
#- path: webhook_patch.yaml
#  target:
#    kind: Deployment
`
	// formatted is the same kustomization after a formatter indented its lists
	formatted = `resources:
  - role.yaml
  - role_binding.yaml
# +kubebuilder:scaffold:resource
patches:
  - path: manager_patch.yaml
#- path: webhook_patch.yaml
#  target:
#    kind: Deployment
`
)

var _ = Describe("AlignWithList", func() {
	const (
		path = "config/rbac/kustomization.yaml"
		item = "- admin_role.yaml\n"
	)
	// The offset of the marker, where the marker inserter adds new resources
	atMarker := func(content string) int { return strings.Index(content, "# +kubebuilder") }

	It("should keep items at column 0 in a list scaffolded at column 0", func() {
		Expect(AlignWithList(path, scaffolded, atMarker(scaffolded), item)).To(Equal(item))
	})

	It("should indent items as the list that a formatter indented", func() {
		Expect(AlignWithList(path, formatted, atMarker(formatted), item)).To(Equal("  - admin_role.yaml\n"))
	})

	It("should indent items added after the key of the list", func() {
		offset := len("resources:")
		Expect(AlignWithList(path, formatted, offset, "\n- admin_role.yaml")).To(Equal("\n  - admin_role.yaml"))
	})

	It("should indent items appended at the end of the file", func() {
		content := "resources:\n    - role.yaml\n"
		Expect(AlignWithList(path, content, len(content), item)).To(Equal("    - admin_role.yaml\n"))
	})

	It("should indent the lines that continue an item with it", func() {
		offset := strings.Index(formatted, "#- path")
		code := "- path: webhook_patch.yaml\n  target:\n    kind: Deployment"
		Expect(AlignWithList(path, formatted, offset, code)).
			To(Equal("  - path: webhook_patch.yaml\n    target:\n      kind: Deployment"))
	})

	It("should indent what is nested in the items of the list with them", func() {
		content := "replacements:\n  - source:\n      kind: Certificate\n    targets:\n"
		Expect(AlignWithList(path, content, len(content), "  - select:\n      kind: Service\n")).
			To(Equal("    - select:\n        kind: Service\n"))
	})

	It("should use the list of the key before the offset, not the one of another key", func() {
		content := "resources:\n- role.yaml\npatches:\n  - path: manager_patch.yaml\n"
		Expect(AlignWithList(path, content, strings.Index(content, "patches:"), item)).To(Equal(item))
		Expect(AlignWithList(path, content, len(content), item)).To(Equal("  - admin_role.yaml\n"))
	})

	It("should keep items in files with CRLF line endings lined up", func() {
		content := "resources:\r\n  - role.yaml\r\n"
		Expect(AlignWithList(path, content, len(content), "- admin_role.yaml\r\n")).
			To(Equal("  - admin_role.yaml\r\n"))
	})

	DescribeTable("should return the code as it is",
		func(file, content, code string) {
			Expect(AlignWithList(file, content, len(content), code)).To(Equal(code))
		},
		Entry("when the file is not YAML", "main.go", formatted, item),
		Entry("when the file is a workflow or tool configuration, scaffolded with indented lists",
			".github/workflows/test.yml", formatted, item),
		Entry("when the code is not a list item", path, formatted, "namespace: system\n"),
		Entry("when the code is a comment", path, formatted, "#- admin_role.yaml\n"),
		Entry("when the code starts a new key", path, formatted, "configurations:\n- kustomizeconfig.yaml\n"),
		Entry("when the code is nested under a key that holds a mapping, as the env of a Deployment is",
			"config/manager/manager.yaml", "spec:\n  template:\n    spec:\n      containers:\n      - name: manager\n",
			"        env:\n        - name: IMAGE\n"),
		Entry("when the list has the one space of the replacements that older releases scaffolded",
			path, "replacements:\n - source:\n     kind: Service\n", " - source:\n     kind: Certificate\n"),
		Entry("when the key has no items yet", path, "resources:\n", item),
		Entry("when the key holds the text of a block scalar", path, "patch: |-\n  - op: add\n    path: /spec\n", item),
		Entry("when the key holds a mapping", path, "labels:\n  app: demo\n", item),
		Entry("when the file is empty", path, "", item),
		Entry("when the file is a list at column 0", path, "- op: add\n  path: /spec\n", item),
	)

	It("should return the code as it is when it does not start a line", func() {
		content := "resources:\n  - role.yaml\n  #"
		Expect(AlignWithList(path, content, len(content), "- admin_role.yaml")).To(Equal("- admin_role.yaml"))
	})
})

var _ = Describe("AlignWithList in nested lists", func() {
	const (
		path = "config/default/kustomization.yaml"
		// target is a target of a replacement, as Kubebuilder writes it for the scaffolded layout
		target = "  - select:\n      name: sailors\n"
		// reformatted is a kustomization after a formatter indented the items of every list
		reformatted = `replacements:
  - source:
      kind: Certificate
    targets:
      - select:
          name: captains
        fieldPaths:
          - .metadata.annotations
# +kubebuilder:scaffold:target
  - source:
      kind: Service
`
	)
	atMarker := func(content string) int { return strings.Index(content, "# +kubebuilder") }

	It("should indent the code as the items of the nested list that it joins", func() {
		Expect(AlignWithList(path, reformatted, atMarker(reformatted), target)).
			To(Equal("      - select:\n          name: sailors\n"))
	})

	It("should indent the code under the key of a nested list that has no items yet", func() {
		content := "replacements:\n  - source:\n      kind: Certificate\n    targets:\n" +
			"# +kubebuilder:scaffold:target\n  - source:\n      kind: Service\n"
		Expect(AlignWithList(path, content, atMarker(content), target)).
			To(Equal("    - select:\n        name: sailors\n"))
	})

	It("should join the items of a list of which only the outer list was indented", func() {
		content := "replacements:\n  - source:\n      kind: Certificate\n    targets:\n" +
			"    - select:\n        name: captains\n      options:\n        create: true\n" +
			"# +kubebuilder:scaffold:target\n"
		Expect(AlignWithList(path, content, atMarker(content), target)).
			To(Equal("    - select:\n        name: sailors\n"))
	})

	It("should keep the code as it is in the scaffolded layout", func() {
		content := "replacements:\n- source:\n    kind: Certificate\n  targets:\n" +
			"  - select:\n      name: captains\n# +kubebuilder:scaffold:target\n"
		Expect(AlignWithList(path, content, atMarker(content), target)).To(Equal(target))
	})

	It("should indent a key that continues an item with the item", func() {
		content := "patches:\n  - path: manager_patch.yaml\n"
		Expect(AlignWithList(path, content, len(content), "  target:\n    kind: Deployment\n")).
			To(Equal("    target:\n      kind: Deployment\n"))
	})
})

var _ = Describe("Find", func() {
	const (
		path  = "config/default/kustomization.yaml"
		block = "#- path: webhook_patch.yaml\n#  target:\n#    kind: Deployment"
	)

	It("should find the text where the file has it as it is", func() {
		start, end, found := Find(path, scaffolded, block)
		Expect(found).To(BeTrue())
		Expect(scaffolded[start:end]).To(Equal(block))
	})

	It("should find a block that a formatter moved to the indentation of its list", func() {
		content := "patches:\n  - path: manager_patch.yaml\n  #- path: webhook_patch.yaml\n" +
			"  #  target:\n  #    kind: Deployment\n"
		start, end, found := Find(path, content, block)
		Expect(found).To(BeTrue())
		Expect(content[start:end]).To(Equal("  #- path: webhook_patch.yaml\n  #  target:\n  #    kind: Deployment"))
	})

	DescribeTable("should not find the text",
		func(path, content, target string) {
			_, _, found := Find(path, content, target)
			Expect(found).To(BeFalse())
		},
		Entry("when its lines have different indentation", path,
			"  #- path: webhook_patch.yaml\n    #  target:\n  #    kind: Deployment\n", block),
		Entry("when only some of its lines are in the file", path, "  #- path: webhook_patch.yaml\n", block),
		Entry("when it is indented in a file that is not YAML", "main.go",
			"  #- path: webhook_patch.yaml\n  #  target:\n  #    kind: Deployment\n", block),
		Entry("when it is blank", path, "resources:\n  - role.yaml\n", "\n\n"),
	)
})

var _ = Describe("Check", func() {
	const path = "config/default/kustomization.yaml"

	It("should accept an edit that keeps the YAML valid", func() {
		Expect(Check(path, scaffolded, scaffolded+"- path: other_patch.yaml\n")).To(Succeed())
	})

	It("should refuse an edit that gives a mapping the same key twice", func() {
		err := Check(path, "resources:\n- a.yaml\n", "resources:\n- a.yaml\nresources:\n- b.yaml\n")
		Expect(err).To(MatchError(ContainSubstring("invalid YAML")))
	})

	It("should accept an edit of a file that already had the same key twice", func() {
		duplicated := "resources:\n- a.yaml\nresources:\n- b.yaml\n"
		Expect(Check(path, duplicated, duplicated+"- c.yaml\n")).To(Succeed())
	})

	It("should refuse an edit that turns valid YAML into invalid YAML", func() {
		err := Check(path, formatted, formatted+"- path: other_patch.yaml\n")
		Expect(err).To(MatchError(ContainSubstring("invalid YAML")))
		Expect(err).To(MatchError(ContainSubstring(path)))
	})

	It("should check every document of the file", func() {
		Expect(Check(path, "a: 1\n---\nb:\n  - c\n", "a: 1\n---\nb:\n  - c\n- d\n")).NotTo(Succeed())
	})

	It("should not check content that was not valid YAML before the edit, such as a Helm template", func() {
		template := "{{- if .Values.enabled }}\nkind: Service\n{{- end }}\n"
		Expect(Check("templates/service.yaml", template, template+"  - broken\n")).To(Succeed())
	})

	It("should not check files that are not YAML", func() {
		Expect(Check("main.go", "a:\n  - b\n", "a:\n  - b\n- c\n")).To(Succeed())
	})

	It("should check files with the .yml extension, in any case", func() {
		Expect(Check("workflow.YML", "a:\n  - b\n", "a:\n  - b\n- c\n")).NotTo(Succeed())
	})
})
