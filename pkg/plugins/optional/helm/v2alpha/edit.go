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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v3"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds"
)

const (
	// DefaultManifestsFile is the default path for kustomize output manifests
	DefaultManifestsFile = "dist/install.yaml"
	// v1AlphaPluginKey is the deprecated v1-alpha plugin key
	v1AlphaPluginKey = "helm.kubebuilder.io/v1-alpha"
)

var _ plugin.EditSubcommand = &editSubcommand{}

type editSubcommand struct {
	config        config.Config
	configKey     string
	force         bool
	manifestsFile string
	outputDir     string
}

//nolint:lll
func (p *editSubcommand) UpdateMetadata(cliMeta plugin.CLIMetadata, subcmdMeta *plugin.SubcommandMetadata) {
	subcmdMeta.Description = `Generate a Helm chart from your project's Kustomize output.

The command reads 'make build-installer' output from dist/install.yaml by default. It adds default
ServiceMonitor and NetworkPolicy templates when they are missing. On the first run, it also adds
Helm deployment targets to the Makefile.

Migrate helm/v1-alpha charts before running this command. Even with --force, edit cannot
convert v1 values or remove obsolete v1 templates.`

	subcmdMeta.Examples = fmt.Sprintf(`# Generate Helm chart from default manifests (dist/install.yaml) to default output (dist/)
  %[1]s edit --plugins=%[2]s

# Refresh the chart defaults and helpers. Back up your edits first.
  %[1]s edit --plugins=%[2]s --force

# Generate Helm chart from a custom manifests file
  %[1]s edit --plugins=%[2]s --manifests=path/to/custom-install.yaml

# Generate Helm chart to a custom output directory
  %[1]s edit --plugins=%[2]s --output-dir=charts

# Generate from custom manifests to custom output directory
  %[1]s edit --plugins=%[2]s --manifests=manifests/install.yaml --output-dir=helm-charts

# Typical workflow:
  make build-installer  # Generate dist/install.yaml with latest changes
  %[1]s edit --plugins=%[2]s  # Generate/update Helm chart in dist/chart/

The plugin creates missing files and regenerates templates from the Kustomize output.
It never overwrites Chart.yaml.

Without --force, the plugin preserves values.yaml, .helmignore, NOTES.txt, _helpers.tpl,
_labels.tpl, _manager-env.tpl, .github/workflows/test-chart.yml, and the default
NetworkPolicy and ServiceMonitor templates.

Back up your edits before using --force to refresh these files.

The generated chart structure mirrors your config/ directory:
<output>/chart/
├── Chart.yaml
├── values.yaml
├── .helmignore
└── templates/
    ├── NOTES.txt
    ├── _helpers.tpl
    ├── _labels.tpl
    ├── _manager-env.tpl
    ├── rbac/
    ├── manager/
    ├── webhook/
    ├── network-policy/
    └── ...
`, cliMeta.CommandName, plugin.KeyFor(Plugin{}))
}

func (p *editSubcommand) BindFlags(fs *pflag.FlagSet) {
	fs.BoolVar(&p.force, "force", false, "If set, overwrite values.yaml, chart helpers, "+
		"and all other scaffolded files except Chart.yaml")
	fs.StringVar(&p.manifestsFile, "manifests", DefaultManifestsFile,
		"Path to the YAML file containing Kubernetes manifests from kustomize output "+
			"(e.g., dist/install.yaml). Defaults to dist/install.yaml if unset")
	fs.StringVar(&p.outputDir, "output-dir", common.DefaultOutputDir,
		"Output directory for the generated Helm chart (e.g., charts). Defaults to dist if unset")
}

func (p *editSubcommand) InjectConfig(c config.Config) error {
	p.config = c
	return nil
}

// helmConfigKey selects the same PROJECT entry for validation and saving.
// The CLI temporarily adds the requested key to the chain during edit. A
// direct edit may therefore hide the bundle that originally recorded Helm.
func helmConfigKey(cfg *cfgv3.Cfg) (string, error) {
	active := plugin.GetPluginKeyForConfig(cfg.GetPluginChain(), Plugin{})
	if _, ok := cfg.Plugins[active]; ok {
		return active, nil
	}
	canonical := plugin.KeyFor(Plugin{})
	if _, ok := cfg.Plugins[canonical]; ok {
		return canonical, nil
	}
	if active != canonical {
		return active, nil
	}

	// Never guess which bundle to modify when several match.
	for key := range cfg.Plugins {
		if plugin.GetPluginKeyForConfig([]string{key}, Plugin{}) != key {
			continue
		}
		// A plugin with the same short name can have an unrelated schema.
		var saved pluginConfig
		if err := cfg.DecodePluginConfig(key, &saved); err != nil || saved == (pluginConfig{}) {
			continue
		}
		if active != canonical {
			return "", errors.New("multiple Helm v2 entries in PROJECT. Run edit with the intended bundle")
		}
		active = key
	}
	return active, nil
}

// PreScaffold checks the Helm version before make or the chart scaffolder writes any files.
// Even --force leaves obsolete v1 templates that cannot render with v2 values.
// TODO: Remove this compatibility check when Kubebuilder 5.x is released.
func (p *editSubcommand) PreScaffold(machinery.Filesystem) error {
	cfg, ok := p.config.(*cfgv3.Cfg)
	if !ok {
		p.configKey = plugin.GetPluginKeyForConfig(p.config.GetPluginChain(), Plugin{})
		return nil
	}

	key, err := helmConfigKey(cfg)
	if err != nil {
		return err
	}
	p.configKey = key
	if _, v1 := cfg.Plugins[v1AlphaPluginKey]; !v1 {
		return nil
	}
	if _, v2 := cfg.Plugins[key]; !v2 {
		return errors.New("helm/v1-alpha is no longer supported. Migrate your chart to helm/v2-alpha " +
			"before running edit. See https://book.kubebuilder.io/migration/helm")
	}

	// Kubebuilder v4.10 and v4.11 recorded v2 without removing v1. Keep the
	// existing v2 configuration. The CLI saves PROJECT only if scaffolding succeeds.
	slog.Warn("removing the obsolete helm/v1-alpha entry from PROJECT because this project already uses helm/v2-alpha")
	delete(cfg.Plugins, v1AlphaPluginKey)
	return nil
}

func (p *editSubcommand) Scaffold(fs machinery.Filesystem) error {
	// If using default manifests file, ensure it exists by running make build-installer
	if p.manifestsFile == DefaultManifestsFile {
		if err := p.ensureManifestsExist(); err != nil {
			slog.Warn("Failed to generate default manifests file", "error", err, "file", p.manifestsFile)
		}
	}

	scaffolder := scaffolds.NewChartScaffolder(p.config, p.force, p.manifestsFile, p.outputDir)
	scaffolder.InjectFS(fs)
	err := scaffolder.Scaffold()
	if err != nil {
		return fmt.Errorf("error scaffolding Helm chart: %w", err)
	}

	// Update only Helm's paths. A bundle may store additional settings here.
	var cfg map[string]any
	err = p.config.DecodePluginConfig(p.configKey, &cfg)
	isFirstRun := errors.As(err, &config.PluginKeyNotFoundError{})
	if errors.As(err, &config.UnsupportedFieldError{}) {
		return nil
	}
	if err != nil && !isFirstRun {
		return fmt.Errorf("error decoding plugin configuration: %w", err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["manifests"] = p.manifestsFile
	cfg["output"] = p.outputDir
	if err = p.config.EncodePluginConfig(p.configKey, cfg); err != nil {
		return fmt.Errorf("error encoding plugin configuration: %w", err)
	}

	// Add Helm deployment targets to Makefile only on first run
	if isFirstRun {
		slog.Info("adding Helm deployment targets to Makefile...")
		// Extract namespace from manifests for accurate Makefile generation
		namespace := p.extractNamespaceFromManifests()
		if err := p.addHelmMakefileTargets(namespace); err != nil {
			slog.Warn("failed to add Helm targets to Makefile", "error", err)
		}
	}

	return nil
}

func (p *editSubcommand) ensureManifestsExist() error {
	slog.Info("Generating default manifests file", "file", p.manifestsFile)

	// Run the required make targets to generate the manifests file
	targets := []string{"manifests", "generate", "build-installer"}
	for _, target := range targets {
		if err := util.RunCmd(fmt.Sprintf("Running make %s", target), "make", target); err != nil {
			return fmt.Errorf("make %s failed: %w", target, err)
		}
	}

	// Verify the file was created
	if _, err := os.Stat(p.manifestsFile); err != nil {
		return fmt.Errorf("manifests file %s was not created: %w", p.manifestsFile, err)
	}

	slog.Info("Successfully generated manifests file", "file", p.manifestsFile)
	return nil
}

func (p *editSubcommand) addHelmMakefileTargets(namespace string) error {
	makefilePath := "Makefile"
	if _, err := os.Stat(makefilePath); os.IsNotExist(err) {
		return fmt.Errorf("makefile not found")
	}

	// Get the Helm Makefile targets
	helmTargets := getHelmMakefileTargets(p.config.GetProjectName(), namespace, p.outputDir)

	// Append the targets if they don't already exist
	if err := util.AppendCodeIfNotExist(makefilePath, helmTargets); err != nil {
		return fmt.Errorf("failed to append Helm targets to Makefile: %w", err)
	}

	slog.Info("added Helm deployment targets to Makefile",
		"targets", "helm-deploy, helm-uninstall, helm-status, helm-history, helm-rollback")
	return nil
}

// extractNamespaceFromManifests parses the manifests file to extract the manager namespace.
// Returns projectName-system if manifests don't exist or namespace not found.
func (p *editSubcommand) extractNamespaceFromManifests() string {
	// Default to project-name-system pattern
	defaultNamespace := p.config.GetProjectName() + "-system"

	// If manifests file doesn't exist, use default
	if _, err := os.Stat(p.manifestsFile); os.IsNotExist(err) {
		return defaultNamespace
	}

	// Parse the manifests to get the namespace
	file, err := os.Open(p.manifestsFile)
	if err != nil {
		return defaultNamespace
	}
	defer func() {
		_ = file.Close()
	}()

	// Parse YAML documents looking for the manager Deployment
	decoder := yaml.NewDecoder(file)
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); err != nil {
			if err == io.EOF {
				break
			}
			break
		}

		// Check if this is a Deployment (manager)
		if kind, ok := doc["kind"].(string); ok && kind == "Deployment" {
			if metadata, ok := doc["metadata"].(map[string]any); ok {
				// Check if it's the manager deployment
				if name, ok := metadata["name"].(string); ok && strings.Contains(name, "controller-manager") {
					// Extract namespace from the manager Deployment
					if namespace, ok := metadata["namespace"].(string); ok && namespace != "" {
						return namespace
					}
				}
			}
		}
	}

	// Fallback to default if manager Deployment not found
	return defaultNamespace
}

// getHelmMakefileTargets returns the Helm Makefile targets as a string
// following the same patterns as the existing Makefile deployment section
func getHelmMakefileTargets(projectName, namespace, outputDir string) string {
	if outputDir == "" {
		outputDir = "dist"
	}

	// Use the project name as default for release name
	release := projectName

	return helmMakefileTemplate(namespace, release, outputDir)
}

// HelmVersion is the Helm version to install
const HelmVersion = "v4.3.1"

// helmMakefileTemplate returns the Helm deployment section template
// This follows the same pattern as the Kustomize deployment section in the Go plugin
const helmMakefileTemplateFormat = `
##@ Helm Deployment

## Helm binary to use for deploying the chart
HELM ?= $(LOCALBIN)/helm
## Helm version to install
HELM_VERSION ?= ` + HelmVersion + `
## Namespace to deploy the Helm release
HELM_NAMESPACE ?= %s
## Name of the Helm release
HELM_RELEASE ?= %s
## Path to the Helm chart directory
HELM_CHART_DIR ?= %s/chart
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
		--set manager.image.repository=$${IMG%%:*} \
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

func helmMakefileTemplate(namespace, release, outputDir string) string {
	return fmt.Sprintf(helmMakefileTemplateFormat, namespace, release, outputDir)
}
