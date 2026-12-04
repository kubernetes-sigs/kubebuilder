//go:build !integration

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

package scaffolds

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4/scaffolds/internal/templates/hack"
)

var _ = Describe("Edit scaffolding of the license header", func() {
	Describe("setMakefileHeaderFile", func() {
		//nolint:lll
		const (
			manifestsWithHeader = `	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook applyconfiguration:headerFile="hack/boilerplate.go.txt" paths="./..." output:crd:artifacts:config=config/crd/bases
`
			manifestsWithoutHeader = `	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook applyconfiguration paths="./..." output:crd:artifacts:config=config/crd/bases
`
			generateWithHeader = `	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./..."
`
			generateWithoutHeader = `	"$(CONTROLLER_GEN)" object paths="./..."
`
		)

		var makefilePath string

		BeforeEach(func() {
			makefilePath = filepath.Join(GinkgoT().TempDir(), "Makefile")
		})

		// rewrite writes content to the Makefile, sets its headerFile and returns the result.
		rewrite := func(content, boilerplatePath string) string {
			GinkgoHelper()
			Expect(os.WriteFile(makefilePath, []byte(content), 0o644)).To(Succeed())
			_, err := setMakefileHeaderFile(makefilePath, boilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			updated, err := os.ReadFile(makefilePath)
			Expect(err).NotTo(HaveOccurred())
			return string(updated)
		}

		It("should remove headerFile from the generate and manifests targets when there is no boilerplate", func() {
			content := "manifests: controller-gen\n" + manifestsWithHeader +
				"generate: controller-gen\n" + generateWithHeader

			Expect(rewrite(content, "")).To(Equal(
				"manifests: controller-gen\n" + manifestsWithoutHeader +
					"generate: controller-gen\n" + generateWithoutHeader))
		})

		It("should add headerFile to the generate and manifests targets when there is a boilerplate", func() {
			content := "manifests: controller-gen\n" + manifestsWithoutHeader +
				"generate: controller-gen\n" + generateWithoutHeader

			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(
				"manifests: controller-gen\n" + manifestsWithHeader +
					"generate: controller-gen\n" + generateWithHeader))
		})

		It("should match the generators of the scaffolded Makefile", func() {
			Expect(generateWithHeader).To(ContainSubstring(
				generatorWithHeaderFile("object", hack.DefaultBoilerplatePath)))
			Expect(manifestsWithHeader).To(ContainSubstring(
				makefileManifestsGeneratorsWithSSA(hack.DefaultBoilerplatePath)))
			Expect(manifestsWithoutHeader).To(ContainSubstring(makefileManifestsGeneratorsWithSSA("")))
		})

		It("should not change a Makefile that already matches", func() {
			withHeader := "generate: controller-gen\n" + generateWithHeader + manifestsWithHeader
			withoutHeader := "generate: controller-gen\n" + generateWithoutHeader + manifestsWithoutHeader

			Expect(os.WriteFile(makefilePath, []byte(withHeader), 0o644)).To(Succeed())
			Expect(setMakefileHeaderFile(makefilePath, hack.DefaultBoilerplatePath)).To(BeFalse())
			Expect(os.WriteFile(makefilePath, []byte(withoutHeader), 0o644)).To(Succeed())
			Expect(setMakefileHeaderFile(makefilePath, "")).To(BeFalse())
		})

		It("should skip a project without a Makefile", func() {
			Expect(setMakefileHeaderFile(makefilePath, hack.DefaultBoilerplatePath)).To(BeFalse())
			_, err := os.Stat(makefilePath)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})

		It("should remove headerFile written by older releases without the year", func() {
			content := `	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./..."
`

			Expect(rewrite(content, "")).To(Equal(`	$(CONTROLLER_GEN) object paths="./..."
`))
		})

		It("should remove headerFile with a fixed year", func() {
			content := `	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt",year=2025 paths="./..."
`

			Expect(rewrite(content, "")).To(Equal(`	$(CONTROLLER_GEN) object paths="./..."
`))
		})

		It("should keep a headerFile that points to another file", func() {
			content := `	"$(CONTROLLER_GEN)" object:headerFile="hack/custom.txt" paths="./..."
`

			Expect(rewrite(content, "")).To(Equal(content))
			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(content))
		})

		It("should remove a headerFile written with single quotes", func() {
			content := `	"$(CONTROLLER_GEN)" object:headerFile='hack/boilerplate.go.txt',year=$(YEAR) paths="./..."
`

			Expect(rewrite(content, "")).To(Equal(`	"$(CONTROLLER_GEN)" object paths="./..."
`))
		})

		It("should not change the arguments of other commands on the same line", func() {
			content := `	"$(CONTROLLER_GEN)" object && cp object object.bak
`
			want := `	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) && cp object object.bak
`

			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(want))
			Expect(rewrite(want, "")).To(Equal(content))
		})

		It("should change a controller-gen command that follows another command", func() {
			content := `	cd api && GOFLAGS=-mod=mod bin/controller-gen object
`
			want := `	cd api && GOFLAGS=-mod=mod bin/controller-gen object:headerFile="hack/boilerplate.go.txt",year=$(YEAR)
`

			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(want))
			Expect(rewrite(want, "")).To(Equal(content))
		})

		It("should change every controller-gen command on the same line", func() {
			content := `	$(CONTROLLER_GEN) object paths="./api/..." && $(CONTROLLER_GEN) object paths="./internal/..."
`
			want := `	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./api/..." && ` +
				`$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./internal/..."
`

			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(want))
			Expect(rewrite(want, "")).To(Equal(content))
		})

		It("should keep the shell separator that follows the year", func() {
			for _, separator := range []string{";", "&&", "||", "|"} {
				content := `	$(CONTROLLER_GEN) object` + separator + ` echo done
`
				for _, year := range []string{"$(YEAR)", "2025"} {
					withHeaderFile := `	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt",year=` +
						year + separator + ` echo done
`
					Expect(rewrite(withHeaderFile, "")).To(Equal(content))
				}
				Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(
					`	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt",year=$(YEAR)` + separator + ` echo done
`))
			}
		})

		It("should change a controller-gen command continued on the next line", func() {
			content := `	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook \
		applyconfiguration paths="./..."
`
			want := `	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook \
		applyconfiguration:headerFile="hack/boilerplate.go.txt" paths="./..."
`

			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(want))
			Expect(rewrite(want, "")).To(Equal(content))
		})

		It("should only change controller-gen commands", func() {
			content := `# "$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR)
	@echo object applyconfiguration
	go run ./tools object:headerFile="hack/boilerplate.go.txt"
	"$(CONTROLLER_GEN)" paths="./..." # object
`

			Expect(rewrite(content, "")).To(Equal(content))
			Expect(rewrite(content, hack.DefaultBoilerplatePath)).To(Equal(content))
		})
	})
})
