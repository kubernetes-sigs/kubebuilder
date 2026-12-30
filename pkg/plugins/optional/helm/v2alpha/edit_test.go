/*
Copyright 2025 The Kubernetes Authors.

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

package v2alpha

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/config/store/yaml"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

var _ = Describe("editSubcommand", func() {
	var (
		editCmd *editSubcommand
		cfg     config.Config
		fs      machinery.Filesystem
	)

	BeforeEach(func() {
		// Create test config
		memFs := afero.NewMemMapFs()
		fs = machinery.Filesystem{FS: memFs}
		store := yaml.New(fs)

		// Create a basic PROJECT file
		projectContent := `domain: example.com
layout:
- go.kubebuilder.io/v4
projectName: test-project
repo: example.com/test-project
version: "3"
`
		err := afero.WriteFile(memFs, "PROJECT", []byte(projectContent), 0o644)
		Expect(err).NotTo(HaveOccurred())

		err = store.LoadFrom("PROJECT")
		Expect(err).NotTo(HaveOccurred())

		cfg = store.Config()

		// Create edit subcommand
		editCmd = &editSubcommand{
			config: cfg,
		}
	})

	Context("the help text of the edit command", func() {
		It("should describe generating a Helm chart from Kustomize and give examples", func() {
			cliMeta := plugin.CLIMetadata{CommandName: "kubebuilder"}
			meta := plugin.SubcommandMetadata{}
			editCmd.UpdateMetadata(cliMeta, &meta)

			Expect(meta.Description).To(ContainSubstring("Generate a Helm chart"))
			Expect(meta.Description).To(ContainSubstring("Kustomize"))
			Expect(meta.Examples).NotTo(BeEmpty())
		})
	})

	Context("the flags of the edit command", func() {
		It("should add --manifests, --output-dir and --force with their defaults", func() {
			flagSet := pflag.NewFlagSet("test", pflag.ContinueOnError)
			editCmd.BindFlags(flagSet)

			// Check that flags were added
			manifestsFlag := flagSet.Lookup("manifests")
			Expect(manifestsFlag).NotTo(BeNil())
			Expect(manifestsFlag.DefValue).To(Equal(DefaultManifestsFile))

			outputFlag := flagSet.Lookup("output-dir")
			Expect(outputFlag).NotTo(BeNil())
			Expect(outputFlag.DefValue).To(Equal(common.DefaultOutputDir))

			forceFlag := flagSet.Lookup("force")
			Expect(forceFlag).NotTo(BeNil())
		})
	})

	Context("the project config given to the edit command", func() {
		It("should be stored on the command", func() {
			err := editCmd.InjectConfig(cfg)
			Expect(err).NotTo(HaveOccurred())
			Expect(editCmd.config).To(Equal(cfg))
		})
	})

	DescribeTable("validates the Helm plugin before scaffolding", func(v1 bool, v2Key string) {
		if v1 {
			Expect(cfg.EncodePluginConfig(v1AlphaPluginKey, map[string]any{})).To(Succeed())
		}
		if v2Key != "" {
			Expect(cfg.SetPluginChain([]string{"go.kubebuilder.io/v4", v2Key})).To(Succeed())
			Expect(cfg.EncodePluginConfig(v2Key, map[string]any{"output": "charts"})).To(Succeed())
		}

		err := editCmd.PreScaffold(fs)
		var settings map[string]any
		if v1 && v2Key == "" {
			Expect(err).To(MatchError(ContainSubstring("helm/v1-alpha is no longer supported")))
			Expect(cfg.DecodePluginConfig(v1AlphaPluginKey, &settings)).To(Succeed())
			return
		}

		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.DecodePluginConfig(v1AlphaPluginKey, &settings)).To(
			MatchError(config.PluginKeyNotFoundError{Key: v1AlphaPluginKey}))
		if v2Key != "" {
			Expect(cfg.DecodePluginConfig(v2Key, &settings)).To(Succeed())
			Expect(settings).To(HaveKeyWithValue("output", "charts"))
		}
	},
		Entry("allows a first install", false, ""),
		Entry("rejects a v1 project without removing its configuration", true, ""),
		Entry("allows an existing v2 project", false, plugin.KeyFor(Plugin{})),
		Entry("removes a stale v1 entry from a v2 project", true, plugin.KeyFor(Plugin{})),
		Entry("recognizes a bundled v2 plugin", true, "helm.example.org/v2-alpha"),
	)

	Context("adding the Helm targets to the Makefile", func() {
		BeforeEach(func() {
			GinkgoT().Chdir(GinkgoT().TempDir())
			editCmd.outputDir = common.DefaultOutputDir
		})

		It("should add Helm targets to Makefile when it exists", func() {
			// Create a basic Makefile
			makefileContent := `IMG ?= controller:latest

##@ Development

.PHONY: build
build: ## Build manager binary.
	go build -o bin/manager cmd/main.go
`
			err := os.WriteFile("Makefile", []byte(makefileContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = editCmd.addHelmMakefileTargets("test-project-system")
			Expect(err).NotTo(HaveOccurred())

			// Verify Helm targets were added
			content, err := os.ReadFile("Makefile")
			Expect(err).NotTo(HaveOccurred())

			contentStr := string(content)
			Expect(contentStr).To(ContainSubstring("##@ Helm Deployment"))
			Expect(contentStr).To(ContainSubstring("## Helm binary to use for deploying the chart"))
			Expect(contentStr).To(ContainSubstring("HELM ?= $(LOCALBIN)/helm"))
			Expect(contentStr).To(ContainSubstring("## Namespace to deploy the Helm release"))
			Expect(contentStr).To(ContainSubstring("HELM_NAMESPACE ?= test-project-system"))
			Expect(contentStr).To(ContainSubstring("## Name of the Helm release"))
			Expect(contentStr).To(ContainSubstring("HELM_RELEASE ?= test-project"))
			Expect(contentStr).To(ContainSubstring("## Path to the Helm chart directory"))
			Expect(contentStr).To(ContainSubstring("HELM_CHART_DIR ?= dist/chart"))
			Expect(contentStr).To(ContainSubstring("## Additional arguments to pass to helm commands"))
			Expect(contentStr).To(ContainSubstring("HELM_EXTRA_ARGS ?="))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm"))
			Expect(contentStr).To(ContainSubstring("helm: $(LOCALBIN) ## Download Helm locally if necessary."))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm-deploy"))
			Expect(contentStr).To(ContainSubstring(
				"helm-deploy: helm ## Deploy manager to the K8s cluster via Helm. Specify an image with IMG."))
			Expect(contentStr).To(ContainSubstring("--set manager.image.repository=$${IMG%:*}"))
			Expect(contentStr).To(ContainSubstring("--set manager.image.tag=$${IMG##*:}"))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm-uninstall"))
			Expect(contentStr).To(ContainSubstring(
				"helm-uninstall: helm ## Uninstall the Helm release from the K8s cluster."))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm-status"))
			Expect(contentStr).To(ContainSubstring("helm-status: helm ## Show Helm release status."))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm-history"))
			Expect(contentStr).To(ContainSubstring("helm-history: helm ## Show Helm release history."))
			Expect(contentStr).To(ContainSubstring(".PHONY: helm-rollback"))
			Expect(contentStr).To(ContainSubstring("helm-rollback: helm ## Rollback to previous Helm release."))
		})

		It("should install the pinned Helm before running a Helm command, unless HELM is set", func() {
			if _, err := exec.LookPath("make"); err != nil {
				Skip("make is not installed")
			}
			// LOCALBIN comes from the go/v4 Makefile
			makefileContent := `LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)
`
			Expect(os.WriteFile("Makefile", []byte(makefileContent), 0o644)).To(Succeed())
			Expect(editCmd.addHelmMakefileTargets("test-project-system")).To(Succeed())

			install := "--version " + HelmVersion
			for target, command := range map[string]string{
				"helm-deploy":    "/bin/helm upgrade",
				"helm-uninstall": "/bin/helm uninstall",
				"helm-status":    "/bin/helm status",
				"helm-history":   "/bin/helm history",
				"helm-rollback":  "/bin/helm rollback",
			} {
				output := makeDryRun(target)
				Expect(output).To(ContainSubstring(install), target)
				Expect(strings.Index(output, command)).To(BeNumerically(">", strings.Index(output, install)), target)
			}

			By("using the Helm set in HELM")
			output := makeDryRun("helm-status", "HELM=/opt/helm")
			Expect(output).NotTo(ContainSubstring(install))
			Expect(output).To(ContainSubstring("/opt/helm status"))
		})

		It("should not duplicate Helm targets if already present", func() {
			// Create a Makefile that already has Helm targets (exact match to template)
			makefileContent := `IMG ?= controller:latest

.PHONY: build
build: ## Build manager binary.
	go build -o bin/manager cmd/main.go

##@ Helm Deployment

## Helm binary to use for deploying the chart
HELM ?= $(LOCALBIN)/helm
## Helm version to install
HELM_VERSION ?= ` + HelmVersion + `
## Namespace to deploy the Helm release
HELM_NAMESPACE ?= test-project-system
## Name of the Helm release
HELM_RELEASE ?= test-project
## Path to the Helm chart directory
HELM_CHART_DIR ?= dist/chart
## Additional arguments to pass to helm commands
HELM_EXTRA_ARGS ?=

.PHONY: helm
helm: $(LOCALBIN) ## Download Helm locally if necessary.
ifeq ($(HELM),$(LOCALBIN)/helm)
helm: $(LOCALBIN)/helm-$(HELM_VERSION)
	@ln -sf "helm-$(HELM_VERSION)" "$(HELM)"
endif

# The Helm install script checks that helm is on PATH
$(LOCALBIN)/helm-$(HELM_VERSION): | $(LOCALBIN)
	curl -fsSL -o "$(LOCALBIN)/get-helm-4" https://raw.githubusercontent.com/helm/helm/$(HELM_VERSION)/scripts/get-helm-4
	PATH="$(LOCALBIN):$$PATH" HELM_INSTALL_DIR="$(LOCALBIN)" BINARY_NAME=helm-$(HELM_VERSION) USE_SUDO=false \
		bash "$(LOCALBIN)/get-helm-4" --version $(HELM_VERSION)

.PHONY: helm-deploy
helm-deploy: helm ## Deploy manager to the K8s cluster via Helm. Specify an image with IMG.
	IMG="$(IMG)"; $(HELM) upgrade --install $(HELM_RELEASE) $(HELM_CHART_DIR) \
		--namespace $(HELM_NAMESPACE) \
		--create-namespace \
		--set manager.image.repository=$${IMG%:*} \
		--set manager.image.tag=$${IMG##*:} \
		--wait \
		--timeout 5m \
		$(HELM_EXTRA_ARGS)

.PHONY: helm-uninstall
helm-uninstall: helm ## Uninstall the Helm release from the K8s cluster.
	$(HELM) uninstall $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-status
helm-status: helm ## Show Helm release status.
	$(HELM) status $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-history
helm-history: helm ## Show Helm release history.
	$(HELM) history $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-rollback
helm-rollback: helm ## Rollback to previous Helm release.
	$(HELM) rollback $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)
`
			err := os.WriteFile("Makefile", []byte(makefileContent), 0o644)
			Expect(err).NotTo(HaveOccurred())

			err = editCmd.addHelmMakefileTargets("test-project-system")
			Expect(err).NotTo(HaveOccurred())

			// Verify targets were not duplicated
			content, err := os.ReadFile("Makefile")
			Expect(err).NotTo(HaveOccurred())

			// Count occurrences of helm-deploy target
			contentStr := string(content)
			helmDeployCount := 0
			for i := 0; i < len(contentStr)-len("helm-deploy:"); i++ {
				if contentStr[i:i+len("helm-deploy:")] == "helm-deploy:" {
					helmDeployCount++
				}
			}
			Expect(helmDeployCount).To(Equal(1)) // Should only appear once
		})

		It("should return error when Makefile does not exist", func() {
			err := editCmd.addHelmMakefileTargets("test-project-system")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("makefile not found"))
		})
	})

	Context("reading the namespace from the manifests file", func() {
		var tmpDir string

		BeforeEach(func() {
			tmpDir = GinkgoT().TempDir()
		})

		It("should return default namespace when manifests file does not exist", func() {
			editCmd.manifestsFile = filepath.Join(tmpDir, "nonexistent.yaml")
			ns := editCmd.extractNamespaceFromManifests()
			Expect(ns).To(Equal("test-project-system"))
		})

		It("should return namespace from manager Deployment in valid manifests", func() {
			content := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-controller-manager
  namespace: my-custom-system
`
			manifestPath := filepath.Join(tmpDir, "install.yaml")
			err := os.WriteFile(manifestPath, []byte(content), 0o644)
			Expect(err).NotTo(HaveOccurred())

			editCmd.manifestsFile = manifestPath
			ns := editCmd.extractNamespaceFromManifests()
			Expect(ns).To(Equal("my-custom-system"))
		})

		It("should return default namespace when manifests are malformed YAML", func() {
			malformed := `
: this is not : valid yaml: [
  broken: {
`
			manifestPath := filepath.Join(tmpDir, "install.yaml")
			err := os.WriteFile(manifestPath, []byte(malformed), 0o644)
			Expect(err).NotTo(HaveOccurred())

			editCmd.manifestsFile = manifestPath

			ns := editCmd.extractNamespaceFromManifests()
			Expect(ns).To(Equal("test-project-system"))
		})
	})
})

// makeDryRun prints the commands that make would run for the given arguments.
func makeDryRun(args ...string) string {
	output, err := exec.Command("make", append([]string{"-n"}, args...)...).CombinedOutput()
	Expect(err).NotTo(HaveOccurred(), string(output))
	return string(output)
}
