/*
Copyright 2022 The Kubernetes Authors.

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

package util

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Cover plugin util helpers", func() {
	Describe("RandomSuffix", func() {
		It("should return a string with 4 caracteres", func() {
			suffix, err := RandomSuffix()
			Expect(err).NotTo(HaveOccurred())
			Expect(suffix).To(HaveLen(4))
		})

		It("should return different values when call more than once", func() {
			suffix1, _ := RandomSuffix()
			suffix2, _ := RandomSuffix()
			Expect(suffix1).NotTo(Equal(suffix2))
		})
	})

	Describe("GetNonEmptyLines", func() {
		It("should return non-empty lines", func() {
			output := "text1\n\ntext2\ntext3\n\n"
			lines := GetNonEmptyLines(output)
			Expect(lines).To(Equal([]string{"text1", "text2", "text3"}))
		})

		It("should return an empty when an empty value is passed", func() {
			lines := GetNonEmptyLines("")
			Expect(lines).To(BeEmpty())
		})

		It("should return same string without empty lines", func() {
			output := "noemptylines"
			lines := GetNonEmptyLines(output)
			Expect(lines).To(Equal([]string{"noemptylines"}))
		})
	})

	Describe("InsertCode", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			if _, err = os.Stat(path); os.IsNotExist(err) {
				err = os.WriteFile(path, []byte("exampleTarget"), 0o644)
				Expect(err).NotTo(HaveOccurred())
			}

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		DescribeTable("should not succeed",
			func(target string) {
				Expect(InsertCode(path, target, "exampleCode")).ShouldNot(Succeed())
			},
			Entry("target given is not present in file", "randomTarget"),
		)

		DescribeTable("should succeed",
			func(target string) {
				Expect(InsertCode(path, target, "exampleCode")).Should(Succeed())
			},
			Entry("target given is present in file", "exampleTarget"),
		)
	})

	Describe("InsertCodeIfNotExist", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			err = os.WriteFile(path, []byte("target\n"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should insert code if not present", func() {
			Expect(InsertCodeIfNotExist(path, "target", "code\n")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(ContainSubstring("code"))
		})

		It("should not insert code if already present", func() {
			Expect(InsertCodeIfNotExist(path, "target", "code\n")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())

			// Only one "code" should be present
			Expect(strings.Count(string(b), "code")).To(Equal(1))
		})
	})

	Describe("AppendCodeIfNotExist", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			err = os.WriteFile(path, []byte("foo\n"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should append code if not present", func() {
			Expect(AppendCodeIfNotExist(path, "code\n")).To(Succeed())
			b, _ := os.ReadFile(path)
			Expect(string(b)).To(HaveSuffix("code\n"))
		})

		It("should not append code if already present", func() {
			Expect(AppendCodeIfNotExist(path, "code\n")).To(Succeed())
			b, _ := os.ReadFile(path)
			Expect(strings.Count(string(b), "code\n")).To(Equal(1))
		})
	})

	Describe("UncommentCode and CommentCode", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			// Write a file with commented lines
			err = os.WriteFile(path, []byte("#line1\n#line2\nline3\n"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should uncomment code with prefix", func() {
			target := "#line1\n#line2"
			Expect(UncommentCode(path, target, "#")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(ContainSubstring("line1\nline2\nline3\n"))
			Expect(string(b)).NotTo(ContainSubstring("#line1"))
		})

		It("should comment code with prefix", func() {
			target := "line1\nline2\n"
			Expect(CommentCode(path, target, "#")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(ContainSubstring("#line1\n#line2\n"))
		})

		It("should error if target not found for uncomment", func() {
			Expect(UncommentCode(path, "notfound", "#")).NotTo(Succeed())
		})

		It("should error if target not found for comment", func() {
			Expect(CommentCode(path, "notfound", "#")).NotTo(Succeed())
		})
	})

	Describe("UncommentCode and CommentCode line endings", func() {
		var path string

		BeforeEach(func() {
			path = filepath.Join(GinkgoT().TempDir(), "file.txt")
		})

		It("should keep the newline at the end of the target when uncommenting", func() {
			Expect(os.WriteFile(path, []byte("#line1\n#line2\nline3\n"), 0o644)).To(Succeed())
			Expect(UncommentCode(path, "#line1\n#line2\n", "#")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("line1\nline2\nline3\n"))
		})

		It("should not add a newline after a target without one when commenting", func() {
			Expect(os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644)).To(Succeed())
			Expect(CommentCode(path, "line1\nline2", "#")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("#line1\n#line2\nline3\n"))
		})

		It("should keep the newline at the end of the target when commenting", func() {
			Expect(os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644)).To(Succeed())
			Expect(CommentCode(path, "line1\nline2\n", "#")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("#line1\n#line2\nline3\n"))
		})
	})

	Describe("EnsureExistAndReplace", func() {
		Context("Content Exists", func() {
			It("should replace all the matched contents", func() {
				got, err := EnsureExistAndReplace("test", "t", "r")
				Expect(err).NotTo(HaveOccurred())
				Expect(got).To(Equal("resr"))
			})
		})

		Context("Content Not Exists", func() {
			It("should error out", func() {
				got, err := EnsureExistAndReplace("test", "m", "r")
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(Equal(`can't find "m"`))
				Expect(got).To(Equal(""))
			})
		})
	})

	Describe("ReplaceInFile", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			err = os.WriteFile(path, []byte("foo bar foo\nbaz foo\n"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should replace all occurrences of a string", func() {
			Expect(ReplaceInFile(path, "foo", "qux")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("qux bar qux\nbaz qux\n"))
		})

		It("should error if oldValue not found", func() {
			Expect(ReplaceInFile(path, "notfound", "something")).NotTo(Succeed())
		})
	})

	Describe("ReplaceRegexInFile", Ordered, func() {
		var (
			content []byte
			path    string
		)

		BeforeAll(func() {
			path = filepath.Join("testdata", "exampleFile.txt")

			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			err = os.WriteFile(path, []byte("foo123 bar456 foo789\nbaz000\n"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			content, err = os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			err := os.WriteFile(path, content, 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should error if regex is invalid", func() {
			Expect(ReplaceRegexInFile(path, `\K`, "Z")).NotTo(Succeed())
		})

		It("should replace all regex matches", func() {
			Expect(ReplaceRegexInFile(path, `\d+`, "X")).To(Succeed())
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("fooX barX fooX\nbazX\n"))
		})

		It("should error if regex not found", func() {
			Expect(ReplaceRegexInFile(path, `notfound`, "Y")).NotTo(Succeed())
		})
	})

	Describe("HasFileContentWith", Ordered, func() {
		const (
			path    = "testdata/PROJECT"
			content = `# Code generated by tool. DO NOT EDIT.
# This file is used to track the info used to scaffold your project
# and allow the plugins properly work.
# More info: https://book.kubebuilder.io/reference/project-config.html
domain: example.org
layout:
- go.kubebuilder.io/v4
- helm.kubebuilder.io/v1-alpha
plugins:
  helm.kubebuilder.io/v1-alpha: {}
repo: github.com/example/repo
version: "3"
`
		)

		BeforeAll(func() {
			err := os.MkdirAll("testdata", 0o755)
			Expect(err).NotTo(HaveOccurred())

			if _, err = os.Stat(path); os.IsNotExist(err) {
				err = os.WriteFile(path, []byte(content), 0o644)
				Expect(err).NotTo(HaveOccurred())
			}
		})

		AfterAll(func() {
			err := os.RemoveAll("testdata")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return true when file contains the expected content", func() {
			content := "repo: github.com/example/repo"
			found, err := HasFileContentWith(path, content)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
		})

		It("should return true when file contains multiline expected content", func() {
			content := `plugins:
  helm.kubebuilder.io/v1-alpha: {}`
			found, err := HasFileContentWith(path, content)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
		})

		It("should return false when file does not contain the expected content", func() {
			content := "nonExistentContent"
			found, err := HasFileContentWith(path, content)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})
	})

	Describe("YAML files with indented sequences", func() {
		// Formatters such as yamlfmt and prettier indent the items of top-level
		// sequences and the comments between them, but leave a comment after the
		// last item at column 0
		const rbacComment = `# Roles for each CRD.
# Comment the following lines to disable them.`

		var path string

		BeforeEach(func() {
			path = filepath.Join(GinkgoT().TempDir(), "kustomization.yaml")
		})

		write := func(content string) {
			Expect(os.WriteFile(path, []byte(content), 0o644)).To(Succeed())
		}
		read := func() string {
			b, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			return string(b)
		}

		It("should keep inserting items at column 0 in files as scaffolded", func() {
			const (
				content = `resources:
- role.yaml
`
				expected = `resources:
- webhook.yaml
- role.yaml
`
			)
			write(content)
			Expect(InsertCode(path, "resources:", "\n- webhook.yaml")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should insert items with the indentation of the sequence", func() {
			const (
				content = `resources:
  - role.yaml
`
				expected = `resources:
  - webhook.yaml
  - role.yaml
`
			)
			write(content)
			Expect(InsertCodeIfNotExist(path, "resources:", "\n- webhook.yaml")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should not insert items again when they were indented", func() {
			const content = `resources:
  - webhook.yaml
  - role.yaml
`
			write(content)
			Expect(InsertCodeIfNotExist(path, "resources:", "\n- webhook.yaml")).To(Succeed())
			Expect(read()).To(Equal(content))
		})

		It("should insert items after a target whose lines were indented", func() {
			const (
				content = `resources:
  - role.yaml
  # Roles for each CRD.
  # Comment the following lines to disable them.
  - a_admin_role.yaml
`
				roles = `
- b_admin_role.yaml
- b_viewer_role.yaml`
				expected = `resources:
  - role.yaml
  # Roles for each CRD.
  # Comment the following lines to disable them.
  - b_admin_role.yaml
  - b_viewer_role.yaml
  - a_admin_role.yaml
`
			)
			write(content)

			Expect(AppendCodeIfNotExist(path, rbacComment)).To(Succeed())
			Expect(InsertCodeIfNotExist(path, rbacComment, roles)).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should insert items with the indentation of the sequence before a target at the end", func() {
			const (
				content = `resources:
  - role.yaml
`
				expected = `resources:
  - role.yaml
# Roles for each CRD.
# Comment the following lines to disable them.
  - a_admin_role.yaml`
			)
			write(content)

			Expect(AppendCodeIfNotExist(path, rbacComment)).To(Succeed())
			Expect(InsertCodeIfNotExist(path, rbacComment, "\n- a_admin_role.yaml")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should uncomment items with the indentation of the sequence", func() {
			const (
				content = `patches:
  - path: a.yaml
    target:
      kind: A

#- path: b.yaml
#  target:
#    kind: B
`
				target = `#- path: b.yaml
#  target:
#    kind: B`
				expected = `patches:
  - path: a.yaml
    target:
      kind: A

  - path: b.yaml
    target:
      kind: B
`
			)
			write(content)

			Expect(UncommentCode(path, target, "#")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should keep uncommenting items at column 0 in files as scaffolded", func() {
			const (
				content = `patches:
- path: a.yaml
#- path: b.yaml
`
				expected = `patches:
- path: a.yaml
- path: b.yaml
`
			)
			write(content)
			Expect(UncommentCode(path, "#- path: b.yaml", "#")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should uncomment a single line whose comment was indented", func() {
			const (
				content = `patches:
  - path: a.yaml
  #- path: b.yaml
`
				expected = `patches:
  - path: a.yaml
  - path: b.yaml
`
			)
			write(content)
			Expect(UncommentCode(path, "#- path: b.yaml", "#")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should uncomment items whose comments were indented", func() {
			const (
				content = `patches:
  - path: a.yaml
  #- path: b.yaml
  #  target:
  #    kind: B
`
				target = `#- path: b.yaml
#  target:
#    kind: B`
				expected = `patches:
  - path: a.yaml
  - path: b.yaml
    target:
      kind: B
`
			)
			write(content)

			Expect(UncommentCode(path, target, "#")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should keep the indentation of lines that are not commented", func() {
			const (
				content = `patches:
- path: manager_metrics_patch.yaml
  target:
    kind: Deployment
`
				target = `- path: manager_metrics_patch.yaml
  target:
    kind: Deployment`
			)
			write(content)

			Expect(UncommentCode(path, target, "#")).To(Succeed())

			Expect(read()).To(Equal(content))
		})

		It("should not leave trailing spaces on lines holding only the comment prefix", func() {
			const (
				content = `patches:
  - path: a.yaml
  #- path: b.yaml
  #
  #  target: x
`
				target = `#- path: b.yaml
#
#  target: x`
				expected = `patches:
  - path: a.yaml
  - path: b.yaml

    target: x
`
			)
			write(content)

			Expect(UncommentCode(path, target, "#")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should not find top-level items in a sequence nested in a mapping", func() {
			write(`spec:
  containers:
  - name: x
`)
			found, err := HasFileContentWith(path, "\n- name: x")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
		})

		It("should keep the indentation of items that are not commented among commented ones", func() {
			const expected = `resources:
  - a
  - b
  - c
  - d
`
			write(`resources:
  - a
#- b
  - c
#- d
`)

			Expect(UncommentCode(path, "#- b\n  - c\n#- d", "#")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should uncomment every line with a prefix that includes the indentation", func() {
			write(`a:
    # - x
    # - y
`)

			Expect(UncommentCode(path, "    # - x\n    # - y", "    # ")).To(Succeed())

			Expect(read()).To(Equal(`a:
- x
- y
`))
		})

		It("should uncomment every line of an indented target", func() {
			write(`a:
  #- x
  #- y
`)

			Expect(UncommentCode(path, "  #- x\n  #- y", "#")).To(Succeed())

			Expect(read()).To(Equal(`a:
  - x
  - y
`))
		})

		It("should not uncomment a block whose lines lack the text after the \"#\" of the prefix", func() {
			const content = "patches:\n#- path: a\n#  target:\n#    kind: A\n"
			write(content)

			Expect(UncommentCode(path, "# - path: a\n#   target:\n#     kind: A", "# ")).NotTo(Succeed())

			Expect(read()).To(Equal(content))
		})

		It("should keep an uncommented item in the block of the key before it", func() {
			write("resources:\n  - name: a\n    args:\n    #  - --x\n")

			Expect(UncommentCode(path, "#  - --x", "#")).To(Succeed())

			Expect(read()).To(Equal("resources:\n  - name: a\n    args:\n      - --x\n"))
		})

		It("should not comment lines nested differently than in the target", func() {
			write(`patches:
  - path: a
    target:
      kind: D
`)

			Expect(CommentCode(path, "path: a\n  target:\n    kind: D", "#")).NotTo(Succeed())
		})

		It("should comment an item from its dash when the target is its whole content", func() {
			write(`items:
  - name: foo
    bar: x
  - name: baz
`)

			Expect(CommentCode(path, "name: foo\nbar: x", "#")).To(Succeed())

			Expect(read()).To(Equal(`items:
  #- name: foo
  #  bar: x
  - name: baz
`))
		})

		It("should comment the last item from its dash when the target is its whole content", func() {
			write(`items:
  - name: foo
    bar: x
`)

			Expect(CommentCode(path, "name: foo\nbar: x\n", "#")).To(Succeed())

			Expect(read()).To(Equal(`items:
  #- name: foo
  #  bar: x
`))
		})

		It("should keep the dash when the target is only some fields of the item", func() {
			write(`items:
  - name: foo
    bar: x
    baz: y
`)

			Expect(CommentCode(path, "name: foo\nbar: x", "#")).To(Succeed())

			Expect(read()).To(Equal(`items:
  - #name: foo
    #bar: x
    baz: y
`))
		})

		It("should keep the dash when the target is one field of the item", func() {
			write(`items:
  - name: foo
    bar: x
`)

			Expect(CommentCode(path, "name: foo", "#")).To(Succeed())

			Expect(read()).To(Equal(`items:
  - #name: foo
    bar: x
`))
		})

		It("should move uncommented items that a formatter indented under the last item back to the list", func() {
			write(`replacements:
  - source:
      kind: A
    targets:
      - select:
          kind: B
        options:
          create: true
          # - source:
          #     kind: C
`)

			Expect(UncommentCode(path, "# - source:\n#     kind: C", "#")).To(Succeed())

			Expect(read()).To(Equal(`replacements:
  - source:
      kind: A
    targets:
      - select:
          kind: B
        options:
          create: true
  - source:
      kind: C
`))
		})

		It("should append items with the indentation of the sequence at the end", func() {
			write(`resources:
  - a
`)

			Expect(AppendCodeIfNotExist(path, "- b\n")).To(Succeed())

			Expect(read()).To(Equal(`resources:
  - a
  - b
`))
		})

		It("should not append text that runs from an indented sequence into the next key", func() {
			const content = `resources:
  - a
  - b
patches:
  - x
`
			write(content)

			Expect(AppendCodeIfNotExist(path, "- a\n- b\npatches:")).To(Succeed())

			Expect(read()).To(Equal(content))
		})

		DescribeTable("should not count the indentation twice when a formatter indented self-indented comments",
			func(commentIndent string) {
				write("jobs:\n  test:\n    steps:\n      - name: Lint\n        run: helm lint\n" +
					commentIndent + "#      - name: Install cert-manager\n" +
					commentIndent + "#        run: |\n" +
					commentIndent + "#          helm repo update\n" +
					"      - name: Deploy\n        run: make deploy\n")

				Expect(UncommentCode(path,
					"#      - name: Install cert-manager\n#        run: |\n#          helm repo update", "#")).To(Succeed())

				Expect(read()).To(Equal("jobs:\n  test:\n    steps:\n      - name: Lint\n        run: helm lint\n" +
					"      - name: Install cert-manager\n" +
					"        run: |\n" +
					"          helm repo update\n" +
					"      - name: Deploy\n        run: make deploy\n"))
			},
			Entry("at the column of the items, as prettier does", "      "),
			Entry("at the column of the fields of the previous item, as yaml.v3 does", "        "),
			Entry("at column 0, as scaffolded", ""),
		)

		It("should not count the indentation twice when the target ends with a newline", func() {
			write("jobs:\n  test:\n    steps:\n      #      - name: Install\n      #        run: echo hi\n" +
				"      - name: Last\n  other:\n    runs-on: x\n")

			Expect(UncommentCode(path, "#      - name: Install\n#        run: echo hi\n", "#")).To(Succeed())

			Expect(read()).To(Equal("jobs:\n  test:\n    steps:\n      - name: Install\n        run: echo hi\n" +
				"      - name: Last\n  other:\n    runs-on: x\n"))
		})

		It("should line up uncommented items that follow a line that was not commented", func() {
			write("resources:\n  - a\n#- b\n#- c\n")

			Expect(UncommentCode(path, "- a\n#- b\n#- c", "#")).To(Succeed())

			Expect(read()).To(Equal("resources:\n  - a\n  - b\n  - c\n"))
		})

		It("should not insert code that would not line up with the reformatted YAML around it", func() {
			// The target is found in the indented list, but code that is not a list
			// item is not re-indented, so it would be inserted at its old column
			content := "patches:\n  - path: a.yaml\n    target:\n      kind: Deployment\n"
			write(content)

			Expect(InsertCode(path, "- path: a.yaml\n  target:\n", "    name: foo\n")).
				To(MatchError(ContainSubstring("would not line up")))
			Expect(read()).To(Equal(content))
		})

		It("should not uncomment items that would not line up with a nested list", func() {
			// Only lists under top-level keys are lined up, so the item would stay
			// one column deeper than the nested list it belongs to
			content := "spec:\n  template:\n    spec:\n      containers:\n      - name: manager\n" +
				"        env:\n        # - name: FOO\n        #   value: bar\n        - name: A\n"
			write(content)

			Expect(UncommentCode(path, "# - name: FOO\n#   value: bar\n", "#")).
				To(MatchError(ContainSubstring("would not line up")))
			Expect(read()).To(Equal(content))
		})

		It("should keep uncommented lines nested under lines of the target that were not commented", func() {
			content := "patches:\n  - path: a.yaml\n    # target:\n    #   kind: A\n"
			expected := "patches:\n  - path: a.yaml\n    target:\n      kind: A\n"

			write(content)
			Expect(UncommentCode(path, "patches:\n  - path: a.yaml\n    # target:\n    #   kind: A", "# ")).To(Succeed())
			Expect(read()).To(Equal(expected))

			write(content)
			Expect(UncommentCode(path, "# target:\n#   kind: A", "# ")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should comment text found as it is at the start of each of its lines", func() {
			write("spec:\n  foo: 1\n  bar: 2\n")

			Expect(CommentCode(path, "foo: 1\n  bar: 2", "#")).To(Succeed())
			Expect(read()).To(Equal("spec:\n  #foo: 1\n#  bar: 2\n"))

			Expect(UncommentCode(path, "#foo: 1\n#  bar: 2", "#")).To(Succeed())
			Expect(read()).To(Equal("spec:\n  foo: 1\n  bar: 2\n"))
		})

		DescribeTable("should keep code inserted into a block scalar where it is",
			func(content, code, expected string) {
				write(content)

				Expect(InsertCode(path, "patch: |-", code)).To(Succeed())

				Expect(read()).To(Equal(expected))
			},
			Entry("in an indented sequence",
				"patches:\n  - target:\n      kind: Deployment\n    patch: |-\n      - op: add\n        path: /a\n",
				"\n      - op: add\n        path: /b",
				"patches:\n  - target:\n      kind: Deployment\n    patch: |-\n      - op: add\n        path: /b\n"+
					"      - op: add\n        path: /a\n"),
			Entry("in a sequence at column 0",
				"patches:\n- target:\n    kind: Deployment\n  patch: |-\n    - op: add\n      path: /a\n",
				"\n    - op: add\n      path: /b",
				"patches:\n- target:\n    kind: Deployment\n  patch: |-\n    - op: add\n      path: /b\n"+
					"    - op: add\n      path: /a\n"),
		)

		It("should keep uncommented lines of a block scalar where they are", func() {
			write("patches:\n  - target:\n      kind: Deployment\n    patch: |-\n      #- op: add\n      #  path: /a\n")

			Expect(UncommentCode(path, "#- op: add\n#  path: /a", "#")).To(Succeed())

			Expect(read()).To(Equal("patches:\n  - target:\n      kind: Deployment\n    patch: |-\n      - op: add\n" +
				"        path: /a\n"))
		})

		It("should move items left one column too deep back to a sequence at column 0", func() {
			write("replacements:\n- source:\n    kind: Service\n# - source:\n#     kind: Certificate\n")

			Expect(UncommentCode(path, "# - source:\n#     kind: Certificate", "#")).To(Succeed())

			Expect(read()).To(Equal("replacements:\n- source:\n    kind: Service\n- source:\n    kind: Certificate\n"))
		})

		It("should not take a single indented line as present at another depth", func() {
			write("metadata:\n  labels:\n    team: platform\n---\nspec:\n  template:\n    metadata:\n      labels:\n" +
				"        app: x\n")

			Expect(InsertCodeIfNotExist(path, "      labels:\n", "        team: platform\n")).To(Succeed())

			Expect(read()).To(Equal("metadata:\n  labels:\n    team: platform\n---\nspec:\n  template:\n    metadata:\n" +
				"      labels:\n        team: platform\n        app: x\n"))
		})

		It("should not nest a commented line that is less indented than the first one", func() {
			write("a:\n  #b: 1\n#c: 2\n")

			Expect(UncommentCode(path, "#b: 1\n#c: 2", "#")).To(Succeed())

			Expect(read()).To(Equal("a:\n  b: 1\nc: 2\n"))
		})

		It("should uncomment replacements next to the items of a reformatted sequence", func() {
			write(`replacements:
  - source:
      kind: Service
# - source: # B
#     kind: Certificate
#   targets:
#     - select:
#         kind: CustomResourceDefinition
`)

			Expect(UncommentCode(path, `# - source: # B
#     kind: Certificate
#   targets:
#     - select:
#         kind: CustomResourceDefinition`, "#")).To(Succeed())

			Expect(read()).To(Equal(`replacements:
  - source:
      kind: Service
  - source: # B
      kind: Certificate
    targets:
      - select:
          kind: CustomResourceDefinition
`))
		})

		It("should uncomment replacements whose comments a formatter indented between items", func() {
			// Prettier indents the comments between the items of a sequence
			write(`replacements:
  - source:
      kind: Service
  # - source: # B
  #     kind: Certificate
  #   targets:
  #     - select:
  #         kind: MutatingWebhookConfiguration
  - source:
      kind: Issuer
`)

			Expect(UncommentCode(path, `# - source: # B
#     kind: Certificate
#   targets:
#     - select:
#         kind: MutatingWebhookConfiguration`, "#")).To(Succeed())

			Expect(read()).To(Equal(`replacements:
  - source:
      kind: Service
  - source: # B
      kind: Certificate
    targets:
      - select:
          kind: MutatingWebhookConfiguration
  - source:
      kind: Issuer
`))
		})

		It("should keep uncommenting replacements at column 1 in files as scaffolded", func() {
			const content = `replacements:
 - source:
     kind: Service
# - source:
#     kind: Certificate
`
			write(content)

			Expect(UncommentCode(path, "# - source:\n#     kind: Certificate", "#")).To(Succeed())

			Expect(read()).To(Equal(`replacements:
 - source:
     kind: Service
 - source:
     kind: Certificate
`))
		})

		It("should find indented items in a file with CRLF line endings", func() {
			write("resources:\r\n  - a.yaml\r\n  - b.yaml\r\n")

			Expect(InsertCodeIfNotExist(path, "- a.yaml\n", "- b.yaml\n")).To(Succeed())

			Expect(read()).To(Equal("resources:\r\n  - a.yaml\r\n  - b.yaml\r\n"))
		})

		It("should not leave a carriage return alone on a line that held only the comment prefix", func() {
			write("patches:\r\n  - path: a.yaml\r\n  #- path: b.yaml\r\n  #\r\n  #  target: x\r\n")

			Expect(UncommentCode(path, "#- path: b.yaml\n#\n#  target: x", "#")).To(Succeed())

			Expect(read()).To(Equal("patches:\r\n  - path: a.yaml\r\n  - path: b.yaml\r\n\r\n    target: x\r\n"))
		})

		It("should append a blank line after a line holding only spaces", func() {
			write("resources:\n  - a.yaml\n  \n")

			Expect(AppendCodeIfNotExist(path, "\n\n")).To(Succeed())

			Expect(read()).To(Equal("resources:\n  - a.yaml\n  \n\n\n"))
		})

		It("should uncomment items whose comments were indented inconsistently", func() {
			const (
				content = `patches:
  - path: a.yaml
#- path: b.yaml
  #  target:
  #    kind: B
`
				target = `#- path: b.yaml
#  target:
#    kind: B`
				expected = `patches:
  - path: a.yaml
  - path: b.yaml
    target:
      kind: B
`
			)
			write(content)

			Expect(UncommentCode(path, target, "#")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should insert items with the indentation of the sequence before the next top-level key", func() {
			const (
				content = `resources:
  - a.yaml
namespace: system
`
				expected = `resources:
  - a.yaml
  - b.yaml
namespace: system
`
			)
			write(content)
			Expect(InsertCode(path, "- a.yaml\n", "- b.yaml\n")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})

		It("should comment items so they can be uncommented again", func() {
			const (
				content = `patches:
  - path: a.yaml
    target:
      kind: A
`
				target = `- path: a.yaml
  target:
    kind: A`
				commentedTarget = `#- path: a.yaml
#  target:
#    kind: A`
				commented = `patches:
  #- path: a.yaml
  #  target:
  #    kind: A
`
			)
			write(content)

			Expect(CommentCode(path, target, "#")).To(Succeed())
			Expect(read()).To(Equal(commented))

			Expect(UncommentCode(path, commentedTarget, "#")).To(Succeed())
			Expect(read()).To(Equal(content))
		})

		It("should find a sequence indented under its key", func() {
			const (
				content = `configurations:
  - kustomizeconfig.yaml
`
				text = `configurations:
- kustomizeconfig.yaml`
			)
			write(content)
			found, err := HasFileContentWith(path, text)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
		})

		It("should not take nested items for top-level ones", func() {
			const (
				content = `resources:
  - role.yaml
# Roles for each CRD.
# Comment the following lines to disable them.
patches:
  - path: p.yaml
    target:
      - a_admin_role.yaml
`
				expected = `resources:
  - role.yaml
# Roles for each CRD.
# Comment the following lines to disable them.
  - a_admin_role.yaml
patches:
  - path: p.yaml
    target:
      - a_admin_role.yaml
`
			)
			write(content)

			Expect(InsertCodeIfNotExist(path, rbacComment, "\n- a_admin_role.yaml")).To(Succeed())

			Expect(read()).To(Equal(expected))
		})

		It("should not change the indentation in files that are not YAML", func() {
			const (
				content = `resources:
  - role.yaml
`
				expected = `resources:
- webhook.yaml
  - role.yaml
`
			)
			path = filepath.Join(filepath.Dir(path), "kustomization.txt")
			write(content)
			Expect(InsertCode(path, "resources:", "\n- webhook.yaml")).To(Succeed())
			Expect(read()).To(Equal(expected))
		})
	})
})
