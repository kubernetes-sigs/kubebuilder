/*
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
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var _ = Describe("Scaffold", func() {
	Describe("NewScaffold", func() {
		It("should succeed for no option", func() {
			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()})
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(DefaultDirectoryPermission))
			Expect(s.filePerm).To(Equal(DefaultFilePermission))
			Expect(s.injector.config).To(BeNil())
			Expect(s.injector.boilerplate).To(Equal(""))
			Expect(s.injector.resource).To(BeNil())
		})

		It("should succeed with directory permissions option", func() {
			const dirPermissions os.FileMode = 0o755

			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithDirectoryPermissions(dirPermissions))
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(dirPermissions))
			Expect(s.filePerm).To(Equal(DefaultFilePermission))
			Expect(s.injector.config).To(BeNil())
			Expect(s.injector.boilerplate).To(Equal(""))
			Expect(s.injector.resource).To(BeNil())
		})

		It("should succeed with file permissions option", func() {
			const filePermissions os.FileMode = 0o755

			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithFilePermissions(filePermissions))
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(DefaultDirectoryPermission))
			Expect(s.filePerm).To(Equal(filePermissions))
			Expect(s.injector.config).To(BeNil())
			Expect(s.injector.boilerplate).To(Equal(""))
			Expect(s.injector.resource).To(BeNil())
		})

		It("should succeed with config option", func() {
			cfg := cfgv3.New()

			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithConfig(cfg))
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(DefaultDirectoryPermission))
			Expect(s.filePerm).To(Equal(DefaultFilePermission))
			Expect(s.injector.config).NotTo(BeNil())
			Expect(s.injector.config.GetVersion().Compare(cfgv3.Version)).To(Equal(0))
			Expect(s.injector.boilerplate).To(Equal(""))
			Expect(s.injector.resource).To(BeNil())
		})

		It("should succeed with boilerplate option", func() {
			const boilerplate = "Copyright"

			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithBoilerplate(boilerplate))
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(DefaultDirectoryPermission))
			Expect(s.filePerm).To(Equal(DefaultFilePermission))
			Expect(s.injector.config).To(BeNil())
			Expect(s.injector.boilerplate).To(Equal(boilerplate))
			Expect(s.injector.resource).To(BeNil())
		})

		It("should succeed with resource option", func() {
			res := &resource.Resource{GVK: resource.GVK{
				Group:   "group",
				Domain:  "my.domain",
				Version: "v1",
				Kind:    "Kind",
			}}

			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithResource(res))
			Expect(s.fs).NotTo(BeNil())
			Expect(s.dirPerm).To(Equal(DefaultDirectoryPermission))
			Expect(s.filePerm).To(Equal(DefaultFilePermission))
			Expect(s.injector.config).To(BeNil())
			Expect(s.injector.boilerplate).To(Equal(""))
			Expect(s.injector.resource).NotTo(BeNil())
			Expect(s.injector.resource.GVK.IsEqualTo(res.GVK)).To(BeTrue())
		})
	})

	Describe("SubstituteYear", func() {
		BeforeEach(func() {
			nowFunc = func() time.Time {
				return time.Date(2025, time.January, 1, 0, 30, 0, 0, time.FixedZone("UTC+1", 60*60))
			}
		})

		AfterEach(func() {
			nowFunc = time.Now
		})

		It("should replace YEAR with the current local year", func() {
			Expect(SubstituteYear("Copyright YEAR The Authors.")).
				To(Equal("Copyright 2025 The Authors."))
		})

		It("should leave strings without YEAR unchanged", func() {
			Expect(SubstituteYear("Copyright 2024 The Authors.")).
				To(Equal("Copyright 2024 The Authors."))
		})

		It("should return an empty string unchanged", func() {
			Expect(SubstituteYear("")).To(Equal(""))
		})

		It("should substitute YEAR when boilerplate is provided via WithBoilerplate", func() {
			s := NewScaffold(Filesystem{FS: afero.NewMemMapFs()},
				WithBoilerplate("Copyright YEAR The Authors."))
			Expect(s.injector.boilerplate).To(Equal("Copyright 2025 The Authors."))
		})

		DescribeTable("should replace only standalone YEAR placeholders",
			func(input, expected string) {
				Expect(SubstituteYear(input)).To(Equal(expected))
			},
			Entry("replaces multiple standalone placeholders",
				"Copyright YEAR-YEAR The Authors.",
				"Copyright 2025-2025 The Authors.",
			),
			Entry("replaces standalone placeholders next to punctuation",
				"Copyright (YEAR), The Authors.",
				"Copyright (2025), The Authors.",
			),
			Entry("does not replace YEAR inside another word",
				"Copyright YEAR GOODYEAR PREYEAR YEARLY Authors.",
				"Copyright 2025 GOODYEAR PREYEAR YEARLY Authors.",
			),
			Entry("does not replace YEAR next to digits or underscores",
				"Copyright YEAR YEAR2024 2024YEAR YEAR_2024 Authors.",
				"Copyright 2025 YEAR2024 2024YEAR YEAR_2024 Authors.",
			),
		)
	})

	Describe("Scaffold.Execute", func() {
		const (
			path     = "filename"
			pathGo   = path + ".go"
			pathYaml = path + ".yaml"
			content  = "Hello world!"
		)

		var (
			testErr error
			s       *Scaffold
		)

		BeforeEach(func() {
			testErr = errors.New("error text")
			// Use NewScaffold, as the CLI does, so the specs run with the
			// default file and directory permissions.
			s = NewScaffold(Filesystem{FS: afero.NewMemMapFs()})
		})

		DescribeTable("successes",
			func(path, expected string, files ...Builder) {
				Expect(s.Execute(files...)).To(Succeed())

				b, err := afero.ReadFile(s.fs, path)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(b)).To(Equal(expected))
			},
			Entry("should write the file",
				path, content,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path}, body: content},
			),
			Entry("should skip optional models if already have one",
				path, content,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path}, body: content},
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path}},
			),
			Entry("should overwrite required models if already have one",
				path, content,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path}},
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path, ifExistsAction: OverwriteFile}, body: content},
			),
			Entry("should format a go file",
				pathGo, "package file\n",
				&fakeTemplate{fakeBuilder: fakeBuilder{path: pathGo}, body: "package    file"},
			),

			Entry("should render actions correctly",
				path, "package testValue",
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path, TestField: "testValue"}, body: "package {{.TestField}}"},
			),

			Entry("should render actions with alternative delimiters correctly",
				path, "package testValue",
				&fakeTemplate{
					fakeBuilder:     fakeBuilder{path: path, TestField: "testValue"},
					body:            "package [[.TestField]]",
					parseDelimLeft:  "[[",
					parseDelimRight: "]]",
				},
			),
		)

		DescribeTable("file builders related errors",
			func(setup func() ([]Builder, error)) {
				files, errType := setup()

				err := s.Execute(files...)

				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(errType))
			},
			Entry("should fail if unable to validate a file builder", func() ([]Builder, error) {
				return []Builder{
					fakeRequiresValidation{validateErr: testErr},
				}, ValidateError{testErr}
			}),

			Entry("should fail if unable to set default values for a template", func() ([]Builder, error) {
				return []Builder{
					&fakeTemplate{err: testErr},
				}, SetTemplateDefaultsError{testErr}
			}),

			Entry("should fail if an unexpected previous model is found", func() ([]Builder, error) {
				return []Builder{
					&fakeTemplate{fakeBuilder: fakeBuilder{path: path}},
					&fakeTemplate{fakeBuilder: fakeBuilder{path: path, ifExistsAction: Error}},
				}, ModelAlreadyExistsError{path: path}
			}),
			Entry("should fail if behavior if-exists-action is not defined", func() ([]Builder, error) {
				return []Builder{
					&fakeTemplate{fakeBuilder: fakeBuilder{path: path}},
					&fakeTemplate{fakeBuilder: fakeBuilder{path: path, ifExistsAction: -1}},
				}, UnknownIfExistsActionError{path: path, ifExistsAction: -1}
			}),
		)

		// Following errors are unwrapped, so we need to check for substrings
		DescribeTable("template related errors",
			func(errMsg string, files ...Builder) {
				err := s.Execute(files...)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(errMsg))
			},
			Entry("should fail if a template is broken",
				"template: ",
				&fakeTemplate{body: "{{ .Field }"},
			),
			Entry("should fail if a template params aren't provided",
				"template: ",
				&fakeTemplate{body: "{{ .Field }}"},
			),
			Entry("should fail if unable to format a go file",
				"expected 'package', found ",
				&fakeTemplate{fakeBuilder: fakeBuilder{path: pathGo}, body: content},
			),
		)

		DescribeTable("insert strings",
			func(path, input, expected string, files ...Builder) {
				Expect(afero.WriteFile(s.fs, path, []byte(input), 0o666)).To(Succeed())

				Expect(s.Execute(files...)).To(Succeed())

				b, err := afero.ReadFile(s.fs, path)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(b)).To(Equal(expected))
			},
			Entry("should insert lines for go files",
				pathGo,
				`package test

// +kubebuilder:scaffold:-
`,
				`package test

var a int
var b int

// +kubebuilder:scaffold:-
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathGo},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathGo, "-"): {"var a int\n", "var b int\n"},
					},
				},
			),
			Entry("should insert lines for yaml files",
				pathYaml,
				`
# +kubebuilder:scaffold:-
`,
				`
1
2
# +kubebuilder:scaffold:-
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
					},
				},
			),
			Entry("should insert sequence items with the indentation of the sequence for yaml files",
				pathYaml,
				`resources:
  - a.yaml
# +kubebuilder:scaffold:-
`,
				`resources:
  - a.yaml
  - b.yaml
  - path: c.yaml
    kind: C
# +kubebuilder:scaffold:-
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"- b.yaml\n", "- path: c.yaml\n  kind: C\n"},
					},
				},
			),
			// Raw strings cannot hold the carriage returns of CRLF line endings
			Entry("should insert sequence items with the indentation of the sequence for yaml files with CRLF",
				pathYaml,
				"resources:\r\n  - a.yaml\r\n# +kubebuilder:scaffold:-\r\n",
				`resources:
  - a.yaml
  - b.yaml
# +kubebuilder:scaffold:-
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"- b.yaml\n"},
					},
				},
			),
			Entry("should use models if there is no file",
				pathYaml,
				"",
				`
1
2
# +kubebuilder:scaffold:-
`,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: pathYaml, ifExistsAction: OverwriteFile}, body: `
# +kubebuilder:scaffold:-
`},
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
					},
				},
			),
			Entry("should use required models over files",
				pathYaml,
				content,
				`
1
2
# +kubebuilder:scaffold:-
`,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: pathYaml, ifExistsAction: OverwriteFile}, body: `
# +kubebuilder:scaffold:-
`},
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
					},
				},
			),
			Entry("should use files over optional models",
				pathYaml,
				`
# +kubebuilder:scaffold:-
`,
				`
1
2
# +kubebuilder:scaffold:-
`,
				&fakeTemplate{fakeBuilder: fakeBuilder{path: pathYaml}, body: content},
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
					},
				},
			),
			Entry("should filter invalid markers",
				pathYaml,
				`
# +kubebuilder:scaffold:-
# +kubebuilder:scaffold:*
`,
				`
1
2
# +kubebuilder:scaffold:-
# +kubebuilder:scaffold:*
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					markers:     []Marker{NewMarkerFor(pathYaml, "-")},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
						NewMarkerFor(pathYaml, "*"): {"3\n", "4\n"},
					},
				},
			),
			Entry("should preserve long lines when inserting code",
				pathYaml,
				"# +kubebuilder:scaffold:-\n# "+strings.Repeat("x", 70_000),
				"2\n# +kubebuilder:scaffold:-\n# "+strings.Repeat("x", 70_000)+"\n",
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"2\n"},
					},
				},
			),
			Entry("should filter already existing one-line code fragments",
				pathYaml,
				`
1
# +kubebuilder:scaffold:-
3
4
# +kubebuilder:scaffold:*
`,
				`
1
2
# +kubebuilder:scaffold:-
3
4
# +kubebuilder:scaffold:*
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {"1\n", "2\n"},
						NewMarkerFor(pathYaml, "*"): {"3\n", "4\n"},
					},
				},
			),
			Entry("should filter already existing multi-line indented code fragments",
				pathGo,
				`package test

func init() {
	if err := something(); err != nil {
		return err
	}
	
	// +kubebuilder:scaffold:-
}
`,
				`package test

func init() {
	if err := something(); err != nil {
		return err
	}
	
	// +kubebuilder:scaffold:-
}
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathGo},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathGo, "-"): {"if err := something(); err != nil {\n\treturn err\n}\n\n"},
					},
				},
			),
			Entry("should not insert anything if no code fragment",
				pathYaml,
				`
# +kubebuilder:scaffold:-
`,
				`
# +kubebuilder:scaffold:-
`,
				fakeInserter{
					fakeBuilder: fakeBuilder{path: pathYaml},
					codeFragments: CodeFragmentsMap{
						NewMarkerFor(pathYaml, "-"): {},
					},
				},
			),
		)

		DescribeTable("insert strings related errors",
			func(errType error, files ...Builder) {
				Expect(afero.WriteFile(s.fs, path, []byte{}, 0o666)).To(Succeed())

				err := s.Execute(files...)
				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(errType))
			},
			Entry("should fail if inserting into a model that fails when a file exists and it does exist",
				FileAlreadyExistsError{path: path},
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path, ifExistsAction: Error}},
				fakeInserter{fakeBuilder: fakeBuilder{path: path}},
			),
			Entry("should fail if inserting into a model with unknown behavior if the file exists and it does exist",
				UnknownIfExistsActionError{path: path, ifExistsAction: -1},
				&fakeTemplate{fakeBuilder: fakeBuilder{path: path, ifExistsAction: -1}},
				fakeInserter{fakeBuilder: fakeBuilder{path: path}},
			),
		)

		Context("write when the file already exists", func() {
			BeforeEach(func() {
				_ = afero.WriteFile(s.fs, path, []byte{}, 0o666)
			})

			It("should skip the file by default", func() {
				Expect(s.Execute(&fakeTemplate{
					fakeBuilder: fakeBuilder{path: path},
					body:        content,
				})).To(Succeed())

				b, err := afero.ReadFile(s.fs, path)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(b)).To(BeEmpty())
			})

			It("should write the file if configured to do so", func() {
				Expect(s.Execute(&fakeTemplate{
					fakeBuilder: fakeBuilder{path: path, ifExistsAction: OverwriteFile},
					body:        content,
				})).To(Succeed())

				b, err := afero.ReadFile(s.fs, path)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(b)).To(Equal(content))
			})

			It("should error if configured to do so", func() {
				err := s.Execute(&fakeTemplate{
					fakeBuilder: fakeBuilder{path: path, ifExistsAction: Error},
					body:        content,
				})
				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(FileAlreadyExistsError{path: path}))
			})
		})

		It("should return the error from closing the written file", func() {
			s.fs = closeErrorFs{Fs: afero.NewMemMapFs(), closeErr: testErr}

			err := s.Execute(&fakeTemplate{fakeBuilder: fakeBuilder{path: path}, body: content})
			Expect(err).To(MatchError(CloseFileError{testErr}))
		})

		It("should keep the permissions of an existing file that is overwritten", func() {
			const (
				nestedPath = "dir/filename"
				updated    = content + content
			)
			existingPermission := os.FileMode(0o640)
			Expect(s.Execute(&fakeTemplate{
				fakeBuilder: fakeBuilder{path: nestedPath},
				body:        content,
			})).To(Succeed())
			Expect(s.fs.Chmod(nestedPath, existingPermission)).To(Succeed())

			Expect(s.Execute(&fakeTemplate{
				fakeBuilder: fakeBuilder{path: nestedPath, ifExistsAction: OverwriteFile},
				body:        updated,
			})).To(Succeed())

			written, err := afero.ReadFile(s.fs, nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(written)).To(Equal(updated))

			fileInfo, err := s.fs.Stat(nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(fileInfo.Mode().Perm()).To(Equal(existingPermission))
		})

		It("should use the default permissions when the permissions are zero", func() {
			const nestedPath = "dir/filename"
			s = NewScaffold(
				Filesystem{FS: afero.NewMemMapFs()},
				WithDirectoryPermissions(0),
				WithFilePermissions(0),
			)
			Expect(s.Execute(&fakeTemplate{
				fakeBuilder: fakeBuilder{path: nestedPath},
				body:        content,
			})).To(Succeed())

			written, err := afero.ReadFile(s.fs, nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(written)).To(Equal(content))

			fileInfo, err := s.fs.Stat(nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(fileInfo.Mode().Perm()).To(Equal(DefaultFilePermission))

			dirInfo, err := s.fs.Stat("dir")
			Expect(err).NotTo(HaveOccurred())
			Expect(dirInfo.Mode().Perm()).To(Equal(DefaultDirectoryPermission))
		})

		It("should use the permissions that are set", func() {
			const nestedPath = "dir/filename"
			s = NewScaffold(
				Filesystem{FS: afero.NewMemMapFs()},
				WithDirectoryPermissions(0o700),
				WithFilePermissions(0o600),
			)
			Expect(s.Execute(&fakeTemplate{
				fakeBuilder: fakeBuilder{path: nestedPath},
				body:        content,
			})).To(Succeed())

			fileInfo, err := s.fs.Stat(nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(fileInfo.Mode().Perm()).To(Equal(os.FileMode(0o600)))

			dirInfo, err := s.fs.Stat("dir")
			Expect(err).NotTo(HaveOccurred())
			Expect(dirInfo.Mode().Perm()).To(Equal(os.FileMode(0o700)))
		})

		It("should pick the file and the directory permissions one by one", func() {
			const nestedPath = "dir/filename"
			s = NewScaffold(
				Filesystem{FS: afero.NewMemMapFs()},
				WithDirectoryPermissions(0o700),
				WithFilePermissions(0),
			)
			Expect(s.Execute(&fakeTemplate{
				fakeBuilder: fakeBuilder{path: nestedPath},
				body:        content,
			})).To(Succeed())

			fileInfo, err := s.fs.Stat(nestedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(fileInfo.Mode().Perm()).To(Equal(DefaultFilePermission))

			dirInfo, err := s.fs.Stat("dir")
			Expect(err).NotTo(HaveOccurred())
			Expect(dirInfo.Mode().Perm()).To(Equal(os.FileMode(0o700)))
		})

		Context("WithConfig option", func() {
			It("should set repository in imports.LocalPrefix", func() {
				cfg := cfgv3.New()
				_ = cfg.SetRepository("github.com/example/test")

				scaffold := NewScaffold(Filesystem{FS: afero.NewMemMapFs()}, WithConfig(cfg))

				Expect(scaffold.injector.config).NotTo(BeNil())
				Expect(scaffold.injector.config.GetRepository()).To(Equal("github.com/example/test"))
			})
		})

		Context("inserter with missing file", func() {
			It("should skip when IgnoreFile action is used", func() {
				err := s.Execute(
					fakeInserterWithIfNotExists{
						fakeInserter: fakeInserter{
							fakeBuilder: fakeBuilder{path: "missing.go"},
							codeFragments: CodeFragmentsMap{
								NewMarkerFor("missing.go", "-"): {"new code\n"},
							},
						},
						ifNotExistsAction: IgnoreFile,
					},
				)

				Expect(err).NotTo(HaveOccurred())
			})

			It("should error when ErrorIfNotExist action is used", func() {
				err := s.Execute(
					fakeInserterWithIfNotExists{
						fakeInserter: fakeInserter{
							fakeBuilder: fakeBuilder{path: "missing.go"},
							codeFragments: CodeFragmentsMap{
								NewMarkerFor("missing.go", "-"): {"new code\n"},
							},
						},
						ifNotExistsAction: ErrorIfNotExist,
					},
				)

				Expect(err).To(HaveOccurred())
			})
		})
	})
})

// closeErrorFs is an afero.Fs whose files opened with OpenFile fail to close
type closeErrorFs struct {
	afero.Fs
	closeErr error
}

// OpenFile implements afero.Fs
func (fs closeErrorFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	f, err := fs.Fs.OpenFile(name, flag, perm)
	if err != nil {
		return nil, fmt.Errorf("failed to open file %q: %w", name, err)
	}
	return closeErrorFile{File: f, closeErr: fs.closeErr}, nil
}

type closeErrorFile struct {
	afero.File
	closeErr error
}

// Close implements afero.File
func (f closeErrorFile) Close() error {
	_ = f.File.Close()
	return f.closeErr
}

var _ Builder = fakeBuilder{}

// fakeBuilder is used to mock a Builder
type fakeBuilder struct {
	path           string
	ifExistsAction IfExistsAction
	TestField      string // test go template actions
}

// GetPath implements Builder
func (f fakeBuilder) GetPath() string {
	return f.path
}

// GetIfExistsAction implements Builder
func (f fakeBuilder) GetIfExistsAction() IfExistsAction {
	return f.ifExistsAction
}

var _ RequiresValidation = fakeRequiresValidation{}

// fakeRequiresValidation is used to mock a RequiresValidation in order to test Scaffold
type fakeRequiresValidation struct {
	fakeBuilder

	validateErr error
}

// Validate implements RequiresValidation
func (f fakeRequiresValidation) Validate() error {
	return f.validateErr
}

var _ Template = &fakeTemplate{}

// fakeTemplate is used to mock a File in order to test Scaffold
type fakeTemplate struct {
	fakeBuilder

	body            string
	err             error
	parseDelimLeft  string
	parseDelimRight string
}

func (f *fakeTemplate) SetDelim(left, right string) {
	f.parseDelimLeft = left
	f.parseDelimRight = right
}

func (f *fakeTemplate) GetDelim() (string, string) {
	return f.parseDelimLeft, f.parseDelimRight
}

// GetBody implements Template
func (f *fakeTemplate) GetBody() string {
	return f.body
}

// SetTemplateDefaults implements Template
func (f *fakeTemplate) SetTemplateDefaults() error {
	if f.err != nil {
		return f.err
	}

	return nil
}

type fakeInserter struct {
	fakeBuilder

	markers       []Marker
	codeFragments CodeFragmentsMap
}

// GetMarkers implements Inserter
func (f fakeInserter) GetMarkers() []Marker {
	if f.markers != nil {
		return f.markers
	}

	markers := make([]Marker, 0, len(f.codeFragments))
	for marker := range f.codeFragments {
		markers = append(markers, marker)
	}
	return markers
}

// GetCodeFragments implements Inserter
func (f fakeInserter) GetCodeFragments() CodeFragmentsMap {
	return f.codeFragments
}

var (
	_ Inserter             = fakeInserterWithIfNotExists{}
	_ HasIfNotExistsAction = fakeInserterWithIfNotExists{}
)

type fakeInserterWithIfNotExists struct {
	fakeInserter
	ifNotExistsAction IfNotExistsAction
}

func (f fakeInserterWithIfNotExists) GetIfNotExistsAction() IfNotExistsAction {
	return f.ifNotExistsAction
}
