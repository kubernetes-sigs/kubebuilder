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

package v4

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4/scaffolds"
)

var _ = Describe("editSubcommand", func() {
	var (
		subCmd *editSubcommand
		cfg    config.Config
	)

	BeforeEach(func() {
		subCmd = &editSubcommand{}
		cfg = cfgv3.New()
	})

	It("should inject config successfully", func() {
		Expect(subCmd.InjectConfig(cfg)).To(Succeed())
		Expect(subCmd.config).To(Equal(cfg))
	})

	Context("UpdateMetadata", func() {
		It("should provide concise edit examples", func() {
			meta := &plugin.SubcommandMetadata{}

			subCmd.UpdateMetadata(plugin.CLIMetadata{CommandName: testCommandName}, meta)

			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --multigroup"))
			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --multigroup=false"))
			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --namespaced\n"))
			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --namespaced --force"))
			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --multigroup --namespaced --force"))
			Expect(meta.Examples).To(ContainSubstring("kubebuilder edit --license-file ./my-header.txt"))
			Expect(meta.Examples).To(ContainSubstring(`kubebuilder edit --license apache2 --owner "Your Company"`))
		})
	})

	Context("PreScaffold", func() {
		var (
			fs     *pflag.FlagSet
			mockFS machinery.Filesystem
		)

		BeforeEach(func() {
			fs = pflag.NewFlagSet("test", pflag.ContinueOnError)
			subCmd.BindFlags(fs)
			Expect(subCmd.InjectConfig(cfg)).To(Succeed())
			mockFS = machinery.Filesystem{FS: afero.NewMemMapFs()}
		})

		It("should preserve existing multigroup setting when only namespaced flag is set", func() {
			// Set multigroup in PROJECT file
			Expect(cfg.SetMultiGroup()).To(Succeed())
			Expect(cfg.IsMultiGroup()).To(BeTrue())

			// Only set namespaced flag (multigroup not set, so it defaults to false)
			Expect(fs.Set("namespaced", "true")).To(Succeed())

			// PreScaffold should preserve the existing multigroup value
			Expect(subCmd.PreScaffold(mockFS)).To(Succeed())

			// Both should be true
			Expect(subCmd.multigroup).To(BeTrue(), "multigroup should be preserved from PROJECT file")
			Expect(subCmd.namespaced).To(BeTrue(), "namespaced should be set from flag")
		})

		It("should preserve existing namespaced setting when only multigroup flag is set", func() {
			// Set namespaced in PROJECT file
			Expect(cfg.SetNamespaced()).To(Succeed())
			Expect(cfg.IsNamespaced()).To(BeTrue())

			// Only set multigroup flag (namespaced not set, so it defaults to false)
			Expect(fs.Set("multigroup", "true")).To(Succeed())

			// PreScaffold should preserve the existing namespaced value
			Expect(subCmd.PreScaffold(mockFS)).To(Succeed())

			// Both should be true
			Expect(subCmd.multigroup).To(BeTrue(), "multigroup should be set from flag")
			Expect(subCmd.namespaced).To(BeTrue(), "namespaced should be preserved from PROJECT file")
		})

		It("should allow explicitly disabling a flag", func() {
			// Set both in PROJECT file
			Expect(cfg.SetMultiGroup()).To(Succeed())
			Expect(cfg.SetNamespaced()).To(Succeed())

			// Explicitly disable multigroup
			Expect(fs.Set("multigroup", "false")).To(Succeed())

			// PreScaffold should respect the explicit false
			Expect(subCmd.PreScaffold(mockFS)).To(Succeed())

			// multigroup should be false (explicitly set), namespaced should be true (from PROJECT)
			Expect(subCmd.multigroup).To(BeFalse(), "multigroup should be explicitly disabled")
			Expect(subCmd.namespaced).To(BeTrue(), "namespaced should be preserved from PROJECT file")
		})

		It("should use flag values when both flags are explicitly set", func() {
			// Set different values in PROJECT file
			Expect(cfg.SetMultiGroup()).To(Succeed())
			Expect(cfg.ClearNamespaced()).To(Succeed())

			// Explicitly set both flags to opposite values
			Expect(fs.Set("multigroup", "false")).To(Succeed())
			Expect(fs.Set("namespaced", "true")).To(Succeed())

			// PreScaffold should use the explicit flag values
			Expect(subCmd.PreScaffold(mockFS)).To(Succeed())

			Expect(subCmd.multigroup).To(BeFalse(), "multigroup should use explicit flag value")
			Expect(subCmd.namespaced).To(BeTrue(), "namespaced should use explicit flag value")
		})

		It("should preserve PROJECT file values when no flags are set", func() {
			// Set values in PROJECT file
			Expect(cfg.SetMultiGroup()).To(Succeed())
			Expect(cfg.SetNamespaced()).To(Succeed())

			// Don't set any flags

			// PreScaffold should preserve both values from PROJECT file
			Expect(subCmd.PreScaffold(mockFS)).To(Succeed())

			Expect(subCmd.multigroup).To(BeTrue(), "multigroup should be preserved from PROJECT file")
			Expect(subCmd.namespaced).To(BeTrue(), "namespaced should be preserved from PROJECT file")
		})
	})

	Context("Boilerplate update", func() {
		var (
			fs     machinery.Filesystem
			tmpDir string
		)

		BeforeEach(func() {
			var err error
			tmpDir, err = os.MkdirTemp("", "test-edit-boilerplate")
			Expect(err).NotTo(HaveOccurred())

			fs = machinery.Filesystem{
				FS: afero.NewBasePathFs(afero.NewOsFs(), tmpDir),
			}

			// Create necessary files for edit to work
			err = os.WriteFile(filepath.Join(tmpDir, "Dockerfile"), []byte("FROM golang:1.23"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			DeferCleanup(func() {
				_ = os.RemoveAll(tmpDir)
			})
		})

		It("should update boilerplate with custom license file", func() {
			// Create a custom license header file
			customLicensePath := filepath.Join(tmpDir, "new-header.txt")
			customContent := `/*
Copyright 2026 New Company.

Updated License Header.
*/`
			err := os.WriteFile(customLicensePath, []byte(customContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			// Create scaffolder with custom license file
			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "", "", customLicensePath)
			scaffolder.InjectFS(fs)
			err = scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Verify boilerplate file was created/updated with custom content
			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			content, err := os.ReadFile(boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(Equal(customContent))
		})

		It("should update boilerplate when the project has no Dockerfile", func() {
			// Projects can drop the Dockerfile.
			Expect(os.Remove(filepath.Join(tmpDir, "Dockerfile"))).To(Succeed())

			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false,
				"apache2", "New Owner", "")
			scaffolder.InjectFS(fs)
			Expect(scaffolder.Scaffold()).To(Succeed())

			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			content, err := os.ReadFile(boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("New Owner"))
		})

		It("should leave an existing Dockerfile untouched", func() {
			dockerfilePath := filepath.Join(tmpDir, "Dockerfile")
			original := []byte("FROM golang:1.23\n# a local edit that must survive\n")
			Expect(os.WriteFile(dockerfilePath, original, 0o644)).To(Succeed())

			// Pin the mtime so a write-back shows up even though the bytes are unchanged.
			pinned := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
			Expect(os.Chtimes(dockerfilePath, pinned, pinned)).To(Succeed())

			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false,
				"apache2", "New Owner", "")
			scaffolder.InjectFS(fs)
			Expect(scaffolder.Scaffold()).To(Succeed())

			content, err := os.ReadFile(dockerfilePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(content).To(Equal(original))

			info, err := os.Stat(dockerfilePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.ModTime().Unix()).To(Equal(pinned.Unix()))
		})

		It("should update boilerplate with license flag", func() {
			// Create scaffolder with license flag
			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "apache2", "New Owner", "")
			scaffolder.InjectFS(fs)
			err := scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Verify boilerplate file was created with Apache 2.0 license
			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			content, err := os.ReadFile(boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("Apache License"))
			Expect(string(content)).To(ContainSubstring("New Owner"))
		})

		It("should not update boilerplate when neither license nor license-file is set", func() {
			// Create scaffolder without license or license file
			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "", "", "")
			scaffolder.InjectFS(fs)
			err := scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Verify boilerplate file was not created
			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			_, err = os.Stat(boilerplatePath)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})

		It("should handle empty license file", func() {
			// Create an empty license file
			customLicensePath := filepath.Join(tmpDir, "empty-header.txt")
			err := os.WriteFile(customLicensePath, []byte(""), 0o644)
			Expect(err).NotTo(HaveOccurred())

			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "apache2", "Test Owner", customLicensePath)
			scaffolder.InjectFS(fs)
			err = scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Verify boilerplate file was created (even if empty)
			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			content, err := os.ReadFile(boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(Equal(""), "Empty license file should create empty boilerplate")
		})

		It("should ignore owner flag when using license-file", func() {
			// Create a custom license file
			customLicensePath := filepath.Join(tmpDir, "custom-no-owner.txt")
			customContent := `/*
Copyright 2026.

Fixed License Header.
*/`
			err := os.WriteFile(customLicensePath, []byte(customContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			// Pass owner flag - it should be ignored when license-file is provided
			scaffolder := scaffolds.NewEditScaffolder(
				testCfg, false, false, false, "apache2", "Ignored Owner", customLicensePath)
			scaffolder.InjectFS(fs)
			err = scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Verify content matches custom file exactly (owner flag was ignored)
			boilerplatePath := filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			content, err := os.ReadFile(boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(Equal(customContent), "Owner flag should be ignored when license-file is provided")
			Expect(string(content)).NotTo(ContainSubstring("Ignored Owner"))
		})

		It("should overwrite existing boilerplate when running edit with license-file", func() {
			// Scenario: User has existing Apache 2.0 boilerplate and wants to change to custom license
			// This is the bug reported in https://github.com/kubernetes-sigs/kubebuilder/pull/5559#discussion_r1972085438

			// Given: an existing boilerplate.go.txt file with Apache 2.0 license
			hackDir := filepath.Join(tmpDir, "hack")
			err := os.MkdirAll(hackDir, 0o755)
			Expect(err).NotTo(HaveOccurred())

			existingBoilerplatePath := filepath.Join(hackDir, "boilerplate.go.txt")
			existingContent := `/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/`
			err = os.WriteFile(existingBoilerplatePath, []byte(existingContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			// And: a custom license file with different content
			customLicensePath := filepath.Join(tmpDir, "my-custom-header.txt")
			customContent := `/*
this is my license
*/`
			err = os.WriteFile(customLicensePath, []byte(customContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			// When: running `kubebuilder edit --license-file my-custom-header.txt`
			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "", "", customLicensePath)
			scaffolder.InjectFS(fs)
			err = scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Then: the boilerplate.go.txt should be overwritten with the custom content
			content, err := os.ReadFile(existingBoilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(Equal(customContent), "Existing boilerplate should be overwritten with custom license")
			Expect(string(content)).NotTo(ContainSubstring("Apache License"), "Old Apache license should be replaced")
			Expect(string(content)).To(ContainSubstring("this is my license"), "New custom license should be present")
		})

		It("should overwrite existing boilerplate when running edit with license flag", func() {
			// Scenario: User has existing custom boilerplate and wants to change to Apache 2.0

			// Given: an existing boilerplate.go.txt file with custom license
			hackDir := filepath.Join(tmpDir, "hack")
			err := os.MkdirAll(hackDir, 0o755)
			Expect(err).NotTo(HaveOccurred())

			existingBoilerplatePath := filepath.Join(hackDir, "boilerplate.go.txt")
			existingContent := `/*
Custom License Header
*/`
			err = os.WriteFile(existingBoilerplatePath, []byte(existingContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			// When: running `kubebuilder edit --license apache2 --owner "New Company"`
			testCfg := cfgv3.New()
			_ = testCfg.SetRepository("github.com/test/repo")
			_ = testCfg.SetDomain("test.io")

			scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "apache2", "New Company", "")
			scaffolder.InjectFS(fs)
			err = scaffolder.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			// Then: the boilerplate.go.txt should be overwritten with Apache 2.0 license
			content, err := os.ReadFile(existingBoilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("Apache License"), "New Apache license should be present")
			Expect(string(content)).To(ContainSubstring("New Company"), "New owner should be present")
			Expect(string(content)).NotTo(ContainSubstring("Custom License Header"), "Old custom license should be replaced")
		})

		Context("Makefile headerFile", func() {
			//nolint:lll
			const (
				makefileWithHeader = `manifests: controller-gen
	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook applyconfiguration:headerFile="hack/boilerplate.go.txt" paths="./..." output:crd:artifacts:config=config/crd/bases

generate: controller-gen
	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./..."
`
				makefileWithoutHeader = `manifests: controller-gen
	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook applyconfiguration paths="./..." output:crd:artifacts:config=config/crd/bases

generate: controller-gen
	"$(CONTROLLER_GEN)" object paths="./..."
`
			)

			var makefilePath, boilerplatePath string

			BeforeEach(func() {
				// The Makefile is updated with pluginutil, which works on the
				// current directory, as when running kubebuilder edit.
				oldWd, err := os.Getwd()
				Expect(err).NotTo(HaveOccurred())
				Expect(os.Chdir(tmpDir)).To(Succeed())
				DeferCleanup(func() {
					Expect(os.Chdir(oldWd)).To(Succeed())
				})

				makefilePath = filepath.Join(tmpDir, "Makefile")
				boilerplatePath = filepath.Join(tmpDir, "hack", "boilerplate.go.txt")
			})

			It("should remove headerFile from the Makefile when running edit with license none", func() {
				Expect(os.MkdirAll(filepath.Dir(boilerplatePath), 0o755)).To(Succeed())
				Expect(os.WriteFile(boilerplatePath, []byte("/*\nOld License\n*/"), 0o644)).To(Succeed())
				Expect(os.WriteFile(makefilePath, []byte(makefileWithHeader), 0o644)).To(Succeed())

				testCfg := cfgv3.New()
				scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "none", "", "")
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())

				_, err := os.Stat(boilerplatePath)
				Expect(os.IsNotExist(err)).To(BeTrue())
				content, err := os.ReadFile(makefilePath)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(content)).To(Equal(makefileWithoutHeader))
			})

			It("should add headerFile to the Makefile when running edit with a license on a project without one", func() {
				Expect(os.WriteFile(makefilePath, []byte(makefileWithoutHeader), 0o644)).To(Succeed())

				testCfg := cfgv3.New()
				scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "apache2", "New Owner", "")
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())

				_, err := os.Stat(boilerplatePath)
				Expect(err).NotTo(HaveOccurred())
				content, err := os.ReadFile(makefilePath)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(content)).To(Equal(makefileWithHeader))
			})

			It("should add headerFile to the Makefile when running edit with a license file", func() {
				customLicensePath := filepath.Join(tmpDir, "new-header.txt")
				Expect(os.WriteFile(customLicensePath, []byte("/*\nCustom\n*/"), 0o644)).To(Succeed())
				Expect(os.WriteFile(makefilePath, []byte(makefileWithoutHeader), 0o644)).To(Succeed())

				testCfg := cfgv3.New()
				scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "", "", customLicensePath)
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())

				content, err := os.ReadFile(makefilePath)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(content)).To(Equal(makefileWithHeader))
			})

			editBoilerplate := func(makefile, licenseFile string) string {
				Expect(os.WriteFile(makefilePath, []byte(makefile), 0o644)).To(Succeed())
				const defaultLicense = "apache2"
				license := defaultLicense
				if licenseFile != "" {
					license = ""
				}
				scaffolder := scaffolds.NewEditScaffolder(cfgv3.New(), false, false, false, license, "Acme", licenseFile)
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())
				content, err := os.ReadFile(boilerplatePath)
				Expect(err).NotTo(HaveOccurred())
				return string(content)
			}
			const oldMakefile = "generate: controller-gen\n" +
				"\t\"$(CONTROLLER_GEN)\" object:headerFile=\"hack/boilerplate.go.txt\" paths=\"./...\"\n"

			It("should write the year when an old Makefile does not pass year", func() {
				Expect(editBoilerplate(oldMakefile, "")).
					To(ContainSubstring("Copyright " + strconv.Itoa(time.Now().Year()) + " Acme."))
			})

			It("should keep the YEAR placeholder when the Makefile passes year", func() {
				for _, year := range []string{"YEAR ?= 2025", "YEAR\t:= 2025", "YEAR += 2025", "override YEAR := 2025"} {
					Expect(editBoilerplate(year+"\n"+makefileWithHeader, "")).
						To(ContainSubstring("Copyright YEAR Acme."), year)
				}
			})

			It("should write the year when an old Makefile has no headerFile", func() {
				Expect(editBoilerplate(makefileWithoutHeader, "")).
					To(ContainSubstring("Copyright " + strconv.Itoa(time.Now().Year()) + " Acme."))
			})

			It("should write the year when YEAR is only set inside a recipe", func() {
				Expect(editBoilerplate("prepare:\n\tYEAR=2025 echo hi\n\n"+makefileWithHeader, "")).
					To(ContainSubstring("Copyright " + strconv.Itoa(time.Now().Year()) + " Acme."))
			})

			It("should write the year when year= is not passed to the object generator", func() {
				Expect(editBoilerplate("# year=2025\n"+oldMakefile, "")).
					To(ContainSubstring("Copyright " + strconv.Itoa(time.Now().Year()) + " Acme."))
			})

			It("should leave a boilerplate without YEAR unchanged", func() {
				licensePath := filepath.Join(tmpDir, "no-year.txt")
				Expect(os.WriteFile(licensePath, []byte("/*\nCustom header\n*/"), 0o644)).To(Succeed())
				Expect(editBoilerplate(oldMakefile, licensePath)).To(Equal("/*\nCustom header\n*/"))
			})

			It("should finish the edit when the Makefile cannot be read", func() {
				Expect(os.Mkdir(makefilePath, 0o755)).To(Succeed())
				scaffolder := scaffolds.NewEditScaffolder(cfgv3.New(), false, false, false, "apache2", "Acme", "")
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())
			})

			It("should not change the Makefile when no license flag is set", func() {
				Expect(os.WriteFile(makefilePath, []byte(makefileWithHeader), 0o644)).To(Succeed())

				testCfg := cfgv3.New()
				scaffolder := scaffolds.NewEditScaffolder(testCfg, false, false, false, "", "", "")
				scaffolder.InjectFS(fs)
				Expect(scaffolder.Scaffold()).To(Succeed())

				content, err := os.ReadFile(makefilePath)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(content)).To(Equal(makefileWithHeader))
			})
		})
	})

	Context("PreScaffold validation", func() {
		var tmpDir string

		BeforeEach(func() {
			var err error
			tmpDir, err = os.MkdirTemp("", "test-edit-prescaffold")
			Expect(err).NotTo(HaveOccurred())

			DeferCleanup(func() {
				_ = os.RemoveAll(tmpDir)
			})

			// Initialize subcommand with config
			subCmd = &editSubcommand{
				license: "apache2",
				owner:   "Test Owner",
			}
			cfg = cfgv3.New()
			err = subCmd.InjectConfig(cfg)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should fail early when license file does not exist", func() {
			subCmd.licenseFile = "/nonexistent/license.txt"

			// PreScaffold should fail before any updates
			err := subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("license file"))
			Expect(err.Error()).To(ContainSubstring("does not exist"))
		})

		It("should succeed when license file exists", func() {
			customLicensePath := filepath.Join(tmpDir, "valid-license.txt")
			err := os.WriteFile(customLicensePath, []byte("/*\nValid License\n*/"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = customLicensePath

			// PreScaffold should succeed
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should succeed when no license file is specified", func() {
			subCmd.licenseFile = ""

			// PreScaffold should succeed
			err := subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should treat whitespace-only license file as empty", func() {
			subCmd.licenseFile = "   "

			// PreScaffold should succeed and trim the whitespace (treating as empty)
			err := subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
			Expect(subCmd.licenseFile).To(Equal(""), "Whitespace-only path should be trimmed to empty string")
		})

		It("should trim whitespace from license file path", func() {
			customLicensePath := filepath.Join(tmpDir, "valid-license.txt")
			err := os.WriteFile(customLicensePath, []byte("/*\nValid License\n*/"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = "  " + customLicensePath + "  "

			// PreScaffold should succeed and trim the whitespace
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
			Expect(subCmd.licenseFile).To(Equal(customLicensePath), "Whitespace should be trimmed from path")
		})

		It("should fail when trimmed license file path does not exist", func() {
			// Path with whitespace that doesn't exist even after trimming
			subCmd.licenseFile = "  /nonexistent/file.txt  "

			// PreScaffold should fail with trimmed path
			err := subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("license file"))
			Expect(err.Error()).To(ContainSubstring("does not exist"))
			// Verify the error message shows the trimmed path
			Expect(err.Error()).To(ContainSubstring("/nonexistent/file.txt"))
			Expect(subCmd.licenseFile).To(Equal("/nonexistent/file.txt"), "Path should be trimmed before validation")
		})

		It("should fail when license file is missing Go comment delimiters", func() {
			// Create a license file without proper Go comment delimiters
			invalidLicensePath := filepath.Join(tmpDir, "invalid-no-delimiters.txt")
			err := os.WriteFile(invalidLicensePath, []byte("Copyright 2026 Test Company"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = invalidLicensePath

			// PreScaffold should fail
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be a valid Go comment block"))
			Expect(err.Error()).To(ContainSubstring("start with /* and end with */"))
		})

		It("should fail when license file does not start with opening delimiter", func() {
			// Create a license file that doesn't start with /*
			invalidLicensePath := filepath.Join(tmpDir, "invalid-no-opening.txt")
			err := os.WriteFile(invalidLicensePath, []byte("Copyright 2026 Test Company\n/*\nSome text\n*/"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = invalidLicensePath

			// PreScaffold should fail
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be a valid Go comment block"))
		})

		It("should fail when license file does not end with closing delimiter", func() {
			// Create a license file that doesn't end with */
			invalidLicensePath := filepath.Join(tmpDir, "invalid-no-closing.txt")
			err := os.WriteFile(invalidLicensePath, []byte("/*\nCopyright 2026 Test Company\n*/\nExtra text"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = invalidLicensePath

			// PreScaffold should fail
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be a valid Go comment block"))
		})

		It("should succeed when license file has proper Go comment delimiters", func() {
			// Create a valid license file with proper delimiters
			validLicensePath := filepath.Join(tmpDir, "valid-with-delimiters.txt")
			err := os.WriteFile(validLicensePath, []byte("/*\nCopyright 2026 Test Company\n*/"), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = validLicensePath

			// PreScaffold should succeed
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should allow empty license file without requiring delimiters", func() {
			// Create an empty license file
			emptyLicensePath := filepath.Join(tmpDir, "empty-license.txt")
			err := os.WriteFile(emptyLicensePath, []byte(""), 0o644)
			Expect(err).NotTo(HaveOccurred())

			subCmd.licenseFile = emptyLicensePath

			// PreScaffold should succeed (empty files are allowed)
			err = subCmd.PreScaffold(machinery.Filesystem{})
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
