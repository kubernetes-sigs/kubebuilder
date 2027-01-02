/*
Copyright 2023 The Kubernetes Authors.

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

package internal

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/config/store"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	deployimagev1alpha1 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1"
	autoupdatev1alpha "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/autoupdate/v1alpha"
	grafanav1alpha "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/grafana/v1alpha"
	helmv2alpha "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha"
)

const (
	flagPlugins                  = "--plugins"
	kubebuilderSubcommandCreate  = "create"
	kubebuilderSubcommandEdit    = "edit"
	kubebuilderSubcommandAPI     = "api"
	pluginGoKubebuilderV4        = "go.kubebuilder.io/v4"
	pluginHelmKubebuilderV1Alpha = "helm.kubebuilder.io/v1-alpha"
	pluginHelmKubebuilderV2Alpha = "helm.kubebuilder.io/v2-alpha"
)

// Generate store the required info for the command
type Generate struct {
	InputDir           string
	OutputDir          string
	SkipGoVersionCheck bool
}

// Define a variable to allow overriding the behavior of getExecutablePath for testing.
var getExecutablePathFunc = getExecutablePath

// Generate handles the migration and scaffolding process.
func (opts *Generate) Generate() error {
	projectConfig, err := common.LoadProjectConfig(opts.InputDir)
	if err != nil {
		return fmt.Errorf("error loading project config: %v", err)
	}

	plan, err := checkRegeneration(projectConfig.Config(), opts.InputDir)
	if err != nil {
		return err
	}

	// Save existing boilerplate before cleanup so we can restore it
	var preservedBoilerplate []byte
	var boilerplateFileExists bool
	boilerplatePath := filepath.Join(opts.InputDir, "hack", "boilerplate.go.txt")
	if _, statErr := os.Stat(boilerplatePath); statErr == nil {
		boilerplateFileExists = true
		preservedBoilerplate, err = os.ReadFile(boilerplatePath)
		if err != nil {
			return fmt.Errorf("failed to read existing boilerplate file %q: %w", boilerplatePath, err)
		}

		// Warn if boilerplate isn't a valid Go comment block, but don't fail
		if len(preservedBoilerplate) > 0 {
			content := strings.TrimSpace(string(preservedBoilerplate))
			if !strings.HasPrefix(content, "/*") || !strings.HasSuffix(content, "*/") {
				slog.Warn(
					"Existing boilerplate file is not a valid Go comment block; preserving it as-is for regeneration",
					"path", boilerplatePath,
				)
			}
		}

		slog.Info("Preserving existing license header file for regeneration")
	}

	// Save the customised Grafana config before cleanup for the same reason:
	// in an in-place run the directory grafanaConfigMigrate reads from is
	// cleaned first, and by migration time the file on disk is a freshly
	// scaffolded default rather than the user's customisation.
	var preservedGrafanaConfig []byte
	var grafanaConfigExists bool
	grafanaConfigPath := filepath.Join(opts.InputDir, "grafana", "custom-metrics", "config.yaml")
	if _, statErr := os.Stat(grafanaConfigPath); statErr == nil {
		grafanaConfigExists = true
		preservedGrafanaConfig, err = os.ReadFile(grafanaConfigPath)
		if err != nil {
			return fmt.Errorf("failed to read existing Grafana config file %q: %w", grafanaConfigPath, err)
		}
		slog.Info("Preserving existing Grafana custom metrics config for regeneration")
	} else if !errors.Is(statErr, os.ErrNotExist) {
		// Only a missing file means there is nothing to preserve. Any other
		// error must fail the run here, before the cleanup deletes the config.
		return fmt.Errorf("failed to check the existing Grafana config file %q: %w", grafanaConfigPath, statErr)
	}

	inPlace := opts.OutputDir == ""
	if opts.OutputDir, err = resolveOutputDir(opts.InputDir, opts.OutputDir); err != nil {
		return err
	}

	if inPlace {
		if _, statErr := os.Stat(opts.OutputDir); statErr == nil {
			slog.Warn("Re-scaffolding the project in place", "dir", opts.OutputDir)
			slog.Warn("This directory will be cleaned up and all files removed before the re-generation")

			// Ensure we clean the correct directory without shell interpolation
			// of --output-dir (paths with metacharacters must not reach sh -c).
			slog.Info("Cleaning directory", "dir", opts.OutputDir)
			if err = cleanOutputDirPreservingGit(opts.OutputDir); err != nil {
				slog.Error("Cleanup failed", "error", err)
				return fmt.Errorf("cleanup failed: %w", err)
			}
		}
	}

	if err = createDirectory(opts.OutputDir); err != nil {
		return fmt.Errorf("error creating output directory %q: %w", opts.OutputDir, err)
	}

	if err = changeWorkingDirectory(opts.OutputDir); err != nil {
		return fmt.Errorf("error changing working directory %q: %w", opts.OutputDir, err)
	}

	// Create temp file with preserved boilerplate to pass to init
	var tempLicenseFile string
	if boilerplateFileExists {
		tempFile, createErr := os.CreateTemp("", "kubebuilder-license-*.txt")
		if createErr != nil {
			return fmt.Errorf("failed to create temporary license file: %w", createErr)
		}
		defer func() {
			_ = os.Remove(tempFile.Name())
		}()

		if len(preservedBoilerplate) > 0 {
			if _, writeErr := tempFile.Write(preservedBoilerplate); writeErr != nil {
				return fmt.Errorf("failed to write temporary license file: %w", writeErr)
			}
		}
		_ = tempFile.Close()

		tempLicenseFile = tempFile.Name()
		slog.Info("Created temporary license file for init", "path", tempLicenseFile)
	}

	if err = kubebuilderInit(projectConfig, opts, tempLicenseFile); err != nil {
		return fmt.Errorf("error initializing project config: %w", err)
	}

	if err = kubebuilderCreate(projectConfig, plan.controllers); err != nil {
		return fmt.Errorf("error creating project config: %w", err)
	}

	if err = recordSharedControllers(plan.sharedControllers); err != nil {
		return fmt.Errorf("error recording shared controllers: %w", err)
	}

	if err = migrateGrafanaPlugin(projectConfig, opts.InputDir, opts.OutputDir,
		preservedGrafanaConfig, grafanaConfigExists); err != nil {
		return fmt.Errorf("error migrating Grafana plugin: %w", err)
	}

	if err = migrateAutoUpdatePlugin(projectConfig); err != nil {
		return fmt.Errorf("error migrating AutoUpdate plugin: %w", err)
	}

	if err = migrateDeployImagePlugin(plan.deployImageResources, plan.skipManifests); err != nil {
		return fmt.Errorf("error migrating deploy-image plugin: %w", err)
	}

	// Helm reads the CRDs, RBAC rules, and manager environment generated by deploy-image.
	if err = migrateHelmPlugin(projectConfig.Config(), len(plan.deployImageResources) > 0); err != nil {
		return fmt.Errorf("error migrating Helm plugin: %w", err)
	}

	// Run make targets to ensure the project is properly set up.
	// These steps are performed on a best-effort basis: if any of the targets fail,
	// we slog a warning to inform the user, but we do not stop the process or return an error.
	// This is to avoid blocking the migration flow due to non-critical issues during setup.
	targets := []string{"fmt", "vet", "lint-fix"}
	for _, target := range targets {
		err := util.RunCmd(fmt.Sprintf("Running make %s", target), "make", target)
		if err != nil {
			slog.Warn("make target failed", "target", target, "error", err)
		}
	}

	return nil
}

// Validate ensures the options are valid and kubebuilder is installed.
func (opts *Generate) Validate() error {
	var err error
	opts.InputDir, err = common.GetInputPath(opts.InputDir)
	if err != nil {
		return fmt.Errorf("error getting input path %q: %w", opts.InputDir, err)
	}

	_, err = getExecutablePathFunc()
	if err != nil {
		return err
	}

	return nil
}

// Helper function to get the PATH of binary.
func getExecutablePath() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("kubebuilder executable not found: %w", err)
	}

	realPath, err := filepath.EvalSymlinks(execPath)
	if err != nil {
		slog.Warn("Unable to resolve symbolic link", "execPath", execPath, "error", err)
		// Fallback to execPath
		return execPath, nil
	}

	return realPath, nil
}

// Helper function to create the output directory.
func createDirectory(outputDir string) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("failed to create output directory %q: %w", outputDir, err)
	}
	return nil
}

// Helper function to change the current working directory.
func changeWorkingDirectory(outputDir string) error {
	if err := os.Chdir(outputDir); err != nil {
		return fmt.Errorf("failed to change the working directory to %q: %w", outputDir, err)
	}
	return nil
}

// Initializes the project with Kubebuilder.
func kubebuilderInit(s store.Store, opts *Generate, tempLicenseFile string) error {
	args := append([]string{"init"}, getInitArgs(s, opts, tempLicenseFile)...)
	execPath, err := getExecutablePathFunc()
	if err != nil {
		return err
	}
	if err := util.RunCmd("kubebuilder init", execPath, args...); err != nil {
		return fmt.Errorf("failed to run kubebuilder init command: %w", err)
	}

	return nil
}

// Creates APIs and Webhooks for the project.
func kubebuilderCreate(s store.Store, controllers []controllerStep) error {
	resources, err := s.Config().GetResources()
	if err != nil {
		return fmt.Errorf("failed to get resources: %w", err)
	}

	// Deploy Image runs later with the image and controller name saved in PROJECT.
	var pluginArgs []string
	chain := s.Config().GetPluginChain()
	if i := slices.Index(chain, plugin.KeyFor(deployimagev1alpha1.Plugin{})); i >= 0 && len(chain) > 1 {
		plugins := slices.Delete(slices.Clone(chain), i, i+1)
		pluginArgs = []string{flagPlugins, strings.Join(plugins, ",")}
	}

	// Scaffold APIs first, as controllers and webhooks depend on them
	for _, r := range resources {
		if err = createAPI(r, pluginArgs...); err != nil {
			return fmt.Errorf("failed to create API for %s/%s/%s: %w", r.Group, r.Version, r.Kind, err)
		}
	}

	// Scaffold controllers on top of APIs
	// Multiple controllers can be scaffolded for the same API
	for _, step := range controllers {
		r := step.res
		if err = createControllerWithName(r, step.name, pluginArgs...); err != nil {
			return fmt.Errorf("failed to create controller %q for %s/%s/%s: %w", step.name, r.Group, r.Version, r.Kind, err)
		}
	}

	// Scaffold webhooks on top of APIs
	// Webhooks require the API to exist
	for _, r := range resources {
		if err = createWebhook(r); err != nil {
			return fmt.Errorf("failed to create webhook for %s/%s/%s: %w", r.Group, r.Version, r.Kind, err)
		}
	}

	return nil
}

// Migrates the Grafana plugin.
func migrateGrafanaPlugin(s store.Store, src, des string, preservedConfig []byte, preservedConfigExists bool) error {
	var grafanaPlugin struct{}
	key := plugin.GetPluginKeyForConfig(s.Config().GetPluginChain(), grafanav1alpha.Plugin{})
	canonicalKey := plugin.KeyFor(grafanav1alpha.Plugin{})
	found := true
	var err error

	if err = s.Config().DecodePluginConfig(key, grafanaPlugin); err != nil {
		switch {
		case errors.As(err, &config.PluginKeyNotFoundError{}):
			found = false
			if key != canonicalKey {
				if err = s.Config().DecodePluginConfig(canonicalKey, grafanaPlugin); err != nil {
					switch {
					case errors.As(err, &config.PluginKeyNotFoundError{}):
						// still not found
					case errors.As(err, &config.UnsupportedFieldError{}):
						slog.Info("Project config version does not support plugin metadata, skipping Grafana migration")
						return nil
					default:
						return fmt.Errorf("failed to decode grafana plugin config: %w", err)
					}
				} else {
					found = true
				}
			}
		case errors.As(err, &config.UnsupportedFieldError{}):
			slog.Info("Project config version does not support plugin metadata, skipping Grafana migration")
			return nil
		default:
			return fmt.Errorf("failed to decode grafana plugin config: %w", err)
		}
	}

	if !found {
		slog.Info("Grafana plugin not found, skipping migration")
		return nil
	}

	if err = kubebuilderGrafanaEdit(); err != nil {
		return fmt.Errorf("error editing Grafana plugin: %w", err)
	}

	if err = grafanaConfigMigrate(src, des, preservedConfig, preservedConfigExists); err != nil {
		return fmt.Errorf("error migrating Grafana config: %w", err)
	}

	return kubebuilderGrafanaEdit()
}

func migrateAutoUpdatePlugin(s store.Store) error {
	key := plugin.GetPluginKeyForConfig(s.Config().GetPluginChain(), autoupdatev1alpha.Plugin{})
	canonicalKey := plugin.KeyFor(autoupdatev1alpha.Plugin{})
	var autoUpdatePlugin autoupdatev1alpha.PluginConfig
	found := true

	var err error
	err = s.Config().DecodePluginConfig(key, &autoUpdatePlugin)
	if err != nil {
		switch {
		case errors.As(err, &config.PluginKeyNotFoundError{}):
			found = false
			if key != canonicalKey {
				if err = s.Config().DecodePluginConfig(canonicalKey, &autoUpdatePlugin); err != nil {
					switch {
					case errors.As(err, &config.PluginKeyNotFoundError{}):
						// still not found
					case errors.As(err, &config.UnsupportedFieldError{}):
						slog.Info("Project config version does not support plugin metadata, skipping Auto Update migration")
						return nil
					default:
						return fmt.Errorf("failed to decode autoupdate plugin config: %w", err)
					}
				} else {
					found = true
				}
			}
		case errors.As(err, &config.UnsupportedFieldError{}):
			slog.Info("Project config version does not support plugin metadata, skipping Auto Update migration")
			return nil
		default:
			return fmt.Errorf("failed to decode autoupdate plugin config: %w", err)
		}
	}

	if !found {
		slog.Info("Auto Update plugin not found, skipping migration")
		return nil
	}

	args := []string{kubebuilderSubcommandEdit, flagPlugins, plugin.KeyFor(autoupdatev1alpha.Plugin{})}
	if err = util.RunCmd("kubebuilder edit", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run edit subcommand for Auto plugin: %w", err)
	}
	return nil
}

func planDeployImage(cfg config.Config) ([]deployimagev1alpha1.ResourceData, error) {
	key := plugin.GetPluginKeyForConfig(cfg.GetPluginChain(), deployimagev1alpha1.Plugin{})
	canonicalKey := plugin.KeyFor(deployimagev1alpha1.Plugin{})
	var saved deployimagev1alpha1.PluginConfig
	err := cfg.DecodePluginConfig(key, &saved)
	if key != canonicalKey && errors.As(err, &config.PluginKeyNotFoundError{}) {
		err = cfg.DecodePluginConfig(canonicalKey, &saved)
	}
	if errors.As(err, &config.PluginKeyNotFoundError{}) || errors.As(err, &config.UnsupportedFieldError{}) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to decode deploy-image plugin config: %w", err)
	}

	resources := uniqueDeployImageResources(saved.Resources)
	registered := make(map[string]deployimagev1alpha1.ResourceData, len(resources))
	for _, r := range resources {
		if name := r.Options.ControllerName; name != "" {
			if err := (resource.Controller{Name: name}).Validate(); err != nil {
				return nil, fmt.Errorf("invalid deploy-image options.controllerName for %s/%s/%s: %w",
					r.Group, r.Version, r.Kind, err)
			}
		}
		name := resource.GetControllerName(r.Options.ControllerName, r.Kind, r.Group, cfg.IsMultiGroup())
		if other, ok := registered[name]; ok {
			return nil, fmt.Errorf("deploy-image controllers for %s/%s/%s and %s/%s/%s both register as %q. "+
				"In PROJECT, rename one controller in controllers[].name and options.controllerName",
				other.Group, other.Version, other.Kind, r.Group, r.Version, r.Kind, name)
		}
		registered[name] = r
	}
	return resources, nil
}

func migrateDeployImagePlugin(resources []deployimagev1alpha1.ResourceData, skipManifests bool) error {
	if skipManifests {
		slog.Warn("skipping make manifests. Restore +kubebuilder:storageversion for each multiversion API, " +
			"then run make manifests")
	}
	for _, r := range resources {
		if err := createAPIWithDeployImage(r, skipManifests); err != nil {
			return fmt.Errorf("failed to create API with deploy-image: %w", err)
		}
	}
	return nil
}

// uniqueDeployImageResources returns one entry for each group, version and kind. Older PROJECT files can
// list the same API more than once, and the deploy-image plugin scaffolds each API only once. The last
// entry is kept because its options are the ones used by the code of the project.
func uniqueDeployImageResources(resources []deployimagev1alpha1.ResourceData) []deployimagev1alpha1.ResourceData {
	unique := make([]deployimagev1alpha1.ResourceData, 0, len(resources))
	index := map[resource.GVK]int{}
	for _, r := range resources {
		gvk := resource.GVK{Group: r.Group, Version: r.Version, Kind: r.Kind}
		if i, found := index[gvk]; found {
			slog.Warn("Skipping repeated deploy-image entry", "group", r.Group, "version", r.Version, "kind", r.Kind)
			unique[i] = r
			continue
		}
		index[gvk] = len(unique)
		unique = append(unique, r)
	}

	return unique
}

// Creates an API with Deploy Image plugin.
func createAPIWithDeployImage(resourceData deployimagev1alpha1.ResourceData, skipManifests bool) error {
	args := append(
		[]string{kubebuilderSubcommandCreate, kubebuilderSubcommandAPI},
		getGVKFlagsFromDeployImage(resourceData)...,
	)
	args = append(args, getDeployImageOptions(resourceData)...)
	if skipManifests {
		args = append(args, "--manifests=false")
	}
	if err := util.RunCmd("kubebuilder create api", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run kubebuilder create api command: %w", err)
	}

	return nil
}

// Helper function to get Init arguments for Kubebuilder.
func getInitArgs(s store.Store, opts *Generate, tempLicenseFile string) []string {
	var args []string

	if opts.SkipGoVersionCheck {
		args = append(args, "--skip-go-version-check")
	}

	plugins := s.Config().GetPluginChain()

	// Define outdated plugin versions that need replacement
	outdatedPlugins := map[string]string{
		"go.kubebuilder.io/v3":       pluginGoKubebuilderV4,
		"go.kubebuilder.io/v3-alpha": pluginGoKubebuilderV4,
		"go.kubebuilder.io/v2":       pluginGoKubebuilderV4,
		pluginHelmKubebuilderV1Alpha: pluginHelmKubebuilderV2Alpha,
	}

	// Replace all outdated plugins before resolving the init plugin chain.
	for i, plg := range plugins {
		if newPlugin, exists := outdatedPlugins[plg]; exists {
			slog.Warn("We checked that your PROJECT file is configured with deprecated layout. "+
				"However, we will try our best to re-generate the project using new one",
				"deprecated_layout", plg,
				"new_layout", newPlugin)
			plugins[i] = newPlugin
		}
	}

	if len(plugins) > 0 {
		args = append(args, flagPlugins, strings.Join(plugins, ","))
	}
	if domain := s.Config().GetDomain(); domain != "" {
		args = append(args, "--domain", domain)
	}
	if repo := s.Config().GetRepository(); repo != "" {
		args = append(args, "--repo", repo)
	}
	if projectName := s.Config().GetProjectName(); projectName != "" {
		args = append(args, "--project-name", projectName)
	}
	if s.Config().IsMultiGroup() {
		args = append(args, "--multigroup")
	}
	if s.Config().IsNamespaced() {
		args = append(args, "--namespaced")
	}

	// Use preserved boilerplate if it existed, otherwise --license none
	if tempLicenseFile != "" {
		args = append(args, "--license-file", tempLicenseFile)
	} else {
		args = append(args, "--license", "none")
	}
	return args
}

// Gets the GVK flags for a resource.
func getGVKFlags(res resource.Resource) []string {
	var args []string
	if res.Plural != "" {
		args = append(args, "--plural", res.Plural)
	}
	if res.Group != "" {
		args = append(args, "--group", res.Group)
	}
	if res.Version != "" {
		args = append(args, "--version", res.Version)
	}
	if res.Kind != "" {
		args = append(args, "--kind", res.Kind)
	}
	return args
}

// Gets the GVK flags for a Deploy Image resource.
func getGVKFlagsFromDeployImage(resourceData deployimagev1alpha1.ResourceData) []string {
	var args []string
	if resourceData.Group != "" {
		args = append(args, "--group", resourceData.Group)
	}
	if resourceData.Version != "" {
		args = append(args, "--version", resourceData.Version)
	}
	if resourceData.Kind != "" {
		args = append(args, "--kind", resourceData.Kind)
	}
	return args
}

// Gets the options for a Deploy Image resource.
func getDeployImageOptions(resourceData deployimagev1alpha1.ResourceData) []string {
	var args []string
	if resourceData.Options.Image != "" {
		args = append(args, fmt.Sprintf("--image=%s", resourceData.Options.Image))
	}
	if resourceData.Options.ControllerName != "" {
		args = append(args, "--controller-name="+resourceData.Options.ControllerName)
	}
	if resourceData.Options.ContainerCommand != "" {
		args = append(args, fmt.Sprintf("--image-container-command=%s", resourceData.Options.ContainerCommand))
	}
	if resourceData.Options.ContainerPort != "" {
		args = append(args, fmt.Sprintf("--image-container-port=%s", resourceData.Options.ContainerPort))
	}
	if resourceData.Options.RunAsUser != "" {
		args = append(args, fmt.Sprintf("--run-as-user=%s", resourceData.Options.RunAsUser))
	}
	args = append(args, fmt.Sprintf("--plugins=%s", plugin.KeyFor(deployimagev1alpha1.Plugin{})))
	return args
}

// Creates an API resource.
// Controllers are scaffolded separately to support multiple controllers per API.
func createAPI(res resource.Resource, pluginArgs ...string) error {
	args := append([]string{kubebuilderSubcommandCreate, kubebuilderSubcommandAPI}, getGVKFlags(res)...)
	args = append(args, getAPIResourceFlags(res)...)
	args = append(args, pluginArgs...)

	// Add the external API flags if the resource is external
	if res.IsExternal() {
		args = append(args, "--external-api-path", res.Path)
		args = append(args, "--external-api-domain", res.Domain)
		// Add module if specified
		if res.Module != "" {
			args = append(args, "--external-api-module", res.Module)
		}
	}

	if err := util.RunCmd("kubebuilder create api", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run kubebuilder create api command: %w", err)
	}

	return nil
}

type regenerationPlan struct {
	controllers          []controllerStep
	sharedControllers    map[resource.GVK][]string
	deployImageResources []deployimagev1alpha1.ResourceData
	skipManifests        bool
}

// checkRegeneration validates the saved controllers before in-place generation removes any files.
func checkRegeneration(cfg config.Config, inputDir string) (*regenerationPlan, error) {
	// Regeneration writes the PROJECT file in the current format, so it must be migratable.
	if _, err := cfg.MarshalYAML(); err != nil {
		return nil, fmt.Errorf("cannot migrate the PROJECT file in %q, rename or remove the controller it "+
			"names and run again: %w", inputDir, err)
	}

	resources, err := cfg.GetResources()
	if err != nil {
		return nil, fmt.Errorf("failed to get resources: %w", err)
	}
	if err = validateDuplicateControllerNames(resources, cfg.IsMultiGroup()); err != nil {
		return nil, fmt.Errorf("cannot regenerate the project in %q: %w", inputDir, err)
	}
	deployImageResources, err := planDeployImage(cfg)
	if err != nil {
		return nil, fmt.Errorf("cannot regenerate the project in %q: %w", inputDir, err)
	}
	controllers, shared := planControllers(resources)

	return &regenerationPlan{
		controllers:          controllers,
		sharedControllers:    shared,
		deployImageResources: deployImageResources,
		skipManifests:        len(deployImageResources) > 0 && hasMultiVersionAPI(resources),
	}, nil
}

// PROJECT does not record which version of a CRD is the storage version.
func hasMultiVersionAPI(resources []resource.Resource) bool {
	versions := make(map[resource.GVK]string)
	for _, res := range resources {
		if !res.HasAPI() {
			continue
		}
		key := res.GVK
		key.Version = ""
		if version, ok := versions[key]; ok && version != res.Version {
			return true
		}
		versions[key] = res.Version
	}
	return false
}

// controllerStep is a controller that the regeneration scaffolds for a resource.
type controllerStep struct {
	res  resource.Resource
	name string
}

// validateDuplicateControllerNames fails when two resources record controllers that would scaffold
// the same controller file or reconciler in one controller package. Only versions of one kind may
// record the same controller, which the regeneration scaffolds once.
func validateDuplicateControllerNames(resources []resource.Resource, multiGroup bool) error {
	var recorded []controllerStep
	for _, res := range resources {
		for _, name := range res.GetControllerNames() {
			for _, earlier := range recorded {
				if isSharedController(earlier, res, name) || !earlier.res.ControllerCollides(earlier.name, res, name, multiGroup) {
					continue
				}

				return fmt.Errorf("controller %q of %s/%s/%s and controller %q of %s/%s/%s generate the same code: "+
					"a controller package cannot have two controllers with the same name or reconciler, "+
					"rename one of them in the PROJECT file and run again",
					name, res.Group, res.Version, res.Kind,
					earlier.name, earlier.res.Group, earlier.res.Version, earlier.res.Kind)
			}
			recorded = append(recorded, controllerStep{res: res, name: name})
		}
	}

	return nil
}

// planControllers returns the controllers to scaffold, in PROJECT order, and the controllers that a
// version of a kind shares with an earlier version, which are scaffolded once.
func planControllers(resources []resource.Resource) ([]controllerStep, map[resource.GVK][]string) {
	var steps []controllerStep
	shared := map[resource.GVK][]string{}
	for _, res := range resources {
		for _, name := range res.GetControllerNames() {
			if slices.ContainsFunc(steps, func(step controllerStep) bool { return isSharedController(step, res, name) }) {
				shared[res.GVK] = append(shared[res.GVK], name)
				continue
			}
			steps = append(steps, controllerStep{res: res, name: name})
		}
	}

	return steps, shared
}

// isSharedController reports whether the controller name of res is the controller that step
// scaffolds for another version of the same kind.
func isSharedController(step controllerStep, res resource.Resource, name string) bool {
	return step.name == name && step.res.Group == res.Group && step.res.Domain == res.Domain &&
		step.res.Kind == res.Kind && step.res.Version != res.Version
}

// recordSharedControllers adds to the regenerated PROJECT file the controllers that versions of a
// kind share, which the regeneration scaffolds only once.
func recordSharedControllers(shared map[resource.GVK][]string) error {
	if len(shared) == 0 {
		return nil
	}

	projectConfig, err := common.LoadProjectConfig(".")
	if err != nil {
		return fmt.Errorf("failed to load the regenerated PROJECT file: %w", err)
	}
	for gvk, names := range shared {
		res, err := projectConfig.Config().GetResource(gvk)
		if err != nil {
			return fmt.Errorf("failed to get resource %s/%s/%s: %w", gvk.Group, gvk.Version, gvk.Kind, err)
		}
		if res.Controllers == nil {
			res.Controllers = &resource.Controllers{}
		}
		for _, name := range names {
			if !res.Controllers.HasController(name) {
				if err := res.Controllers.AddController(name); err != nil {
					return fmt.Errorf("failed to record controller %q: %w", name, err)
				}
			}
		}
		if err := projectConfig.Config().UpdateResource(res); err != nil {
			return fmt.Errorf("failed to update resource %s/%s/%s: %w", gvk.Group, gvk.Version, gvk.Kind, err)
		}
	}
	if err := projectConfig.Save(); err != nil {
		return fmt.Errorf("failed to save the regenerated PROJECT file: %w", err)
	}

	return nil
}

// getControllerFlags builds the create api arguments for a named controller.
func getControllerFlags(res resource.Resource, controllerName string) []string {
	args := append([]string{kubebuilderSubcommandCreate, kubebuilderSubcommandAPI}, getGVKFlags(res)...)

	// Always set --resource=false since we're only creating the controller
	args = append(args, "--resource=false")
	args = append(args, "--controller=true")

	// Add controller name if specified
	if controllerName != "" {
		args = append(args, "--controller-name", controllerName)
	}

	// Add the external API flags if the resource is external
	if res.IsExternal() {
		args = append(args, "--external-api-path", res.Path)
		args = append(args, "--external-api-domain", res.Domain)
		// Add module if specified
		if res.Module != "" {
			args = append(args, "--external-api-module", res.Module)
		}
	}

	return args
}

// createControllerWithName scaffolds a controller with the given name.
func createControllerWithName(res resource.Resource, controllerName string, pluginArgs ...string) error {
	args := getControllerFlags(res, controllerName)
	args = append(args, pluginArgs...)

	if err := util.RunCmd("kubebuilder create api", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run kubebuilder create api command: %w", err)
	}

	return nil
}

// Gets flags for API resource creation.
func getAPIResourceFlags(res resource.Resource) []string {
	var args []string

	if res.API == nil || res.API.IsEmpty() {
		args = append(args, "--resource=false")
	} else {
		args = append(args, "--resource")
		if res.API.Namespaced {
			args = append(args, "--namespaced")
		} else {
			args = append(args, "--namespaced=false")
		}
		// Add --ssa flag if Server-Side Apply is enabled
		if res.API.SSA {
			args = append(args, "--ssa")
		}
	}

	// Always disable controller creation in the API scaffolding step
	// Controllers will be created separately in createControllers()
	args = append(args, "--controller=false")

	return args
}

// Creates a webhook resource.
func createWebhook(res resource.Resource) error {
	if res.Webhooks == nil || res.Webhooks.IsEmpty() {
		return nil
	}
	args := append([]string{"create", "webhook"}, getGVKFlags(res)...)
	args = append(args, getWebhookResourceFlags(res)...)

	if err := util.RunCmd("kubebuilder create webhook", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run kubebuilder create webhook command: %w", err)
	}

	return nil
}

// Gets flags for webhook creation.
func getWebhookResourceFlags(res resource.Resource) []string {
	var args []string
	if res.IsExternal() {
		args = append(args, "--external-api-path", res.Path)
		args = append(args, "--external-api-domain", res.Domain)
		// Add module if specified
		if res.Module != "" {
			args = append(args, "--external-api-module", res.Module)
		}
	}
	if res.HasValidationWebhook() {
		args = append(args, "--programmatic-validation")
		if res.Webhooks.ValidationPath != "" {
			args = append(args, "--validation-path", res.Webhooks.ValidationPath)
		}
	}
	if res.HasDefaultingWebhook() {
		args = append(args, "--defaulting")
		if res.Webhooks.DefaultingPath != "" {
			args = append(args, "--defaulting-path", res.Webhooks.DefaultingPath)
		}
	}
	if res.HasConversionWebhook() {
		args = append(args, "--conversion")
		if len(res.Webhooks.Spoke) > 0 {
			for _, spoke := range res.Webhooks.Spoke {
				args = append(args, "--spoke", spoke)
			}
		}
		// Note: conversion webhooks don't use custom path flags
	}
	return args
}

// resolveOutputDir returns the directory the new scaffold is written to.
// With --output-dir unset the project is regenerated in place, which means the
// directory it was read from. Falling back to the working directory here would
// clean an unrelated tree whenever --input-dir points elsewhere.
func resolveOutputDir(inputDir, outputDir string) (string, error) {
	if outputDir != "" {
		return outputDir, nil
	}
	if inputDir != "" {
		return inputDir, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get working directory: %w", err)
	}
	return cwd, nil
}

// cleanOutputDirPreservingGit removes all top-level entries under outputDir
// except `.git`, using Go filesystem APIs only.
// PROJECT must go too: `kubebuilder init` refuses to run when a config file is
// already present, and it re-creates PROJECT from the config loaded in memory.
func cleanOutputDirPreservingGit(outputDir string) error {
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return fmt.Errorf("read output directory %q: %w", outputDir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" {
			continue
		}
		path := filepath.Join(outputDir, name)
		if removeErr := os.RemoveAll(path); removeErr != nil {
			return fmt.Errorf("remove %q: %w", path, removeErr)
		}
	}
	return nil
}

// Copies files from source to destination.
func copyFile(src, des string) error {
	bytesRead, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("source file path %q does not exist: %w", src, err)
	}
	// Data files (YAML, manifests) must not be world-executable.
	if err = os.WriteFile(des, bytesRead, 0o644); err != nil {
		return fmt.Errorf("failed to write file %q: %w", des, err)
	}

	return nil
}

// Migrates Grafana configuration files.
// preservedConfig holds the content of <src>/grafana/custom-metrics/config.yaml
// as it was before the output directory was cleaned, and preservedConfigExists
// records whether that file was present at all: an existing empty file must be
// restored as empty, not left as the scaffolded default. When src and des are
// the same directory (an in-place regeneration), the file on disk at this
// point is a freshly scaffolded default, so the preserved content is the one
// to carry forward.
func grafanaConfigMigrate(src, des string, preservedConfig []byte, preservedConfigExists bool) error {
	desConfig := fmt.Sprintf("%s/grafana/custom-metrics/config.yaml", des)
	if preservedConfigExists {
		if err := os.WriteFile(desConfig, preservedConfig, 0o644); err != nil {
			return fmt.Errorf("failed to write file %q: %w", desConfig, err)
		}
		return nil
	}
	grafanaConfig := fmt.Sprintf("%s/grafana/custom-metrics/config.yaml", src)
	if _, err := os.Stat(grafanaConfig); os.IsNotExist(err) {
		slog.Info("Grafana config file not found, skipping file migration", "path", grafanaConfig)
		return nil // Don't fail if config files don't exist
	}
	return copyFile(grafanaConfig, desConfig)
}

// Edits the project to include the Grafana plugin.
func kubebuilderGrafanaEdit() error {
	args := []string{kubebuilderSubcommandEdit, flagPlugins, plugin.KeyFor(grafanav1alpha.Plugin{})}
	if err := util.RunCmd("kubebuilder edit", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run edit subcommand for Grafana plugin: %w", err)
	}
	return nil
}

// migrateHelmPlugin rebuilds the chart after all plugins that contribute to
// the manifests. Both alpha generate and the upgrade side of alpha update
// use this path. Only v2 settings are compatible with the new chart.
// TODO: Remove the v1 fallback and pre-v4.17 warnings when Kubebuilder 5.x
// drops support for upgrading these projects.
func migrateHelmPlugin(cfg config.Config, hasDeployImage bool) error {
	var options struct {
		ManifestsFile string `json:"manifests,omitempty"`
		OutputDir     string `json:"output,omitempty"`
	}
	pluginKey := plugin.KeyFor(helmv2alpha.Plugin{})
	var legacy map[string]any
	err := cfg.DecodePluginConfig(pluginKey, &options)
	switch {
	case err == nil:
		// v4.10 and v4.11 could save both entries. The edit plugin sees only
		// the newly initialized PROJECT, so report the cleanup here.
		if err = cfg.DecodePluginConfig(pluginHelmKubebuilderV1Alpha, &legacy); err == nil {
			slog.Warn("omitting helm/v1-alpha from the generated PROJECT because this project already uses helm/v2-alpha")
		}
		// Older generators ran Helm before deploy-image. Git can merge the old
		// list and the new map into two manager.env keys without a conflict.
		version := "v" + strings.TrimPrefix(cfg.GetCliVersion(), "v")
		if hasDeployImage && semver.Compare(semver.MajorMinor(version), "v4.17") < 0 {
			slog.Warn("older Helm charts may use a list for manager.env. After merging values.yaml, " +
				"keep one manager.env map with the deploy-image variables and your custom values")
		}
	case errors.As(err, &config.UnsupportedFieldError{}):
		return nil
	case errors.As(err, &config.PluginKeyNotFoundError{}):
		err = cfg.DecodePluginConfig(pluginHelmKubebuilderV1Alpha, &legacy)
		if errors.As(err, &config.PluginKeyNotFoundError{}) || errors.As(err, &config.UnsupportedFieldError{}) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to decode legacy helm plugin config: %w", err)
		}
		slog.Warn("automatically migrating helm/v1-alpha to helm/v2-alpha with default settings. " +
			"This is a best-effort migration. Review and test the generated Helm chart before deploying. " +
			"After a merge, check for obsolete v1 templates and conflicts in the chart workflow")
	default:
		return fmt.Errorf("failed to decode helm plugin config: %w", err)
	}

	args := []string{kubebuilderSubcommandEdit, flagPlugins, pluginKey}
	if options.ManifestsFile != "" {
		args = append(args, "--manifests", options.ManifestsFile)
	}
	if options.OutputDir != "" {
		args = append(args, "--output-dir", options.OutputDir)
	}
	if err = util.RunCmd("kubebuilder edit", "kubebuilder", args...); err != nil {
		return fmt.Errorf("failed to run edit subcommand for Helm plugin: %w", err)
	}
	return nil
}
