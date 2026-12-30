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

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	log "log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
	"sigs.k8s.io/kubebuilder/v4/pkg/config/store"
	v3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

const defaultBranch = "main"

type releaseResponse struct {
	TagName string `json:"tag_name"`
}

// Prepare resolves version and binary URL details after validation.
// Should be called after Validate().
func (opts *Update) Prepare() error {
	if opts.FromBranch == "" {
		// TODO: Check if is possible to use get to determine the default branch
		log.Warn("No --from-branch specified, using 'main' as default")
		opts.FromBranch = defaultBranch
	}

	path, err := common.GetInputPath("")
	if err != nil {
		return fmt.Errorf("failed to determine project path: %w", err)
	}
	config, err := common.LoadProjectConfig(path)
	if err != nil {
		return fmt.Errorf("failed to load PROJECT config: %w", err)
	}
	opts.FromVersion, err = opts.defineFromVersion(config)
	if err != nil {
		return fmt.Errorf("failed to determine the version to use for the upgrade from: %w", err)
	}
	opts.ToVersion = opts.defineToVersion()
	return nil
}

// regenerateAncestor gives pre-v4.14 generators a temporary PROJECT with the
// legacy controller flag. The target generator needs the original controller names.
// TODO: remove when Kubebuilder 5.x is released if pre-v4.14 upgrades are no longer supported.
func (opts *Update) regenerateAncestor() error {
	const namedControllersVersion = "v4.14.0"
	if semver.Compare(opts.FromVersion, namedControllersVersion) >= 0 {
		return opts.regenerateProjectWithVersion(opts.FromVersion)
	}

	original, err := helpers.GitCmd(opts.GitConfig, "show", "HEAD:./PROJECT").Output()
	if err != nil {
		return fmt.Errorf("failed to read the ancestor PROJECT: %w", err)
	}
	legacy, err := legacyControllerProject(original)
	if err != nil {
		return err
	}
	if legacy == nil {
		return opts.regenerateProjectWithVersion(opts.FromVersion)
	}
	info, err := os.Stat("PROJECT")
	if err != nil {
		return fmt.Errorf("failed to stat PROJECT: %w", err)
	}
	if err = replaceProject(legacy, info.Mode().Perm()); err != nil {
		return fmt.Errorf("failed to write PROJECT for %s: %w", opts.FromVersion, err)
	}

	err = opts.regenerateProjectWithVersion(opts.FromVersion)
	if err == nil && semver.Compare(semver.MajorMinor(opts.ToVersion), helmMigrationVersion) >= 0 {
		original, err = keepHelmAncestorPlugins(original)
	}
	if err != nil || semver.Compare(opts.ToVersion, namedControllersVersion) >= 0 {
		if restoreErr := replaceProject(original, info.Mode().Perm()); restoreErr != nil {
			return fmt.Errorf("failed to restore PROJECT: %w", restoreErr)
		}
	}
	return err
}

// replaceProject leaves the working PROJECT intact if writing its replacement fails.
func replaceProject(content []byte, mode os.FileMode) error {
	file, err := os.CreateTemp(".", ".PROJECT-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary PROJECT: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()

	_, err = file.Write(content)
	if err == nil {
		err = file.Chmod(mode)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("failed to write temporary PROJECT: %w", err)
	}
	if err = os.Rename(file.Name(), "PROJECT"); err != nil {
		return fmt.Errorf("failed to replace PROJECT: %w", err)
	}
	return nil
}

// legacyControllerProject returns nil if the old generator can already read the file.
func legacyControllerProject(data []byte) ([]byte, error) {
	var project v3.Cfg
	if err := project.UnmarshalYAML(data); err != nil {
		return nil, fmt.Errorf("failed to read controller settings from PROJECT: %w", err)
	}

	changed := false
	for i := range project.Resources {
		res := &project.Resources[i]
		if res.Controllers == nil {
			continue
		}
		// Custom names belong only in the target scaffold. Never turn one into a default controller.
		//nolint:staticcheck // Pre-v4.14 generators only read the legacy controller flag.
		res.Controller = res.HasControllerWithName(resource.DefaultControllerName(res.Kind))
		res.Controllers = nil
		changed = true
	}
	if !changed {
		return nil, nil
	}
	// Cfg.MarshalYAML would migrate the legacy flag back to a controller list.
	content, err := yaml.Marshal(project)
	if err != nil {
		return nil, fmt.Errorf("failed to encode legacy controller settings: %w", err)
	}
	return content, nil
}

// defineFromVersion will return the CLI version to be used for the update with the v prefix.
func (opts *Update) defineFromVersion(config store.Store) (string, error) {
	fromVersion := opts.FromVersion

	if len(fromVersion) == 0 {
		fromVersion = config.Config().GetCliVersion()
	}

	if len(fromVersion) == 0 {
		return "", fmt.Errorf("no version specified in PROJECT file. " +
			"Please use --from-version flag to specify the version to update from")
	}

	if !strings.HasPrefix(fromVersion, "v") {
		fromVersion = "v" + fromVersion
	}

	return fromVersion, nil
}

func (opts *Update) defineToVersion() string {
	if len(opts.ToVersion) != 0 {
		if !strings.HasPrefix(opts.ToVersion, "v") {
			return "v" + opts.ToVersion
		}
		return opts.ToVersion
	}

	opts.ToVersion, _ = fetchLatestRelease()

	return opts.ToVersion
}

func fetchLatestRelease() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/kubernetes-sigs/kubebuilder/releases/latest", nil)
	if err != nil {
		return "", fmt.Errorf("failed to build release request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch latest release: %w", err)
	}

	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Info("failed to close connection", "error", err)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	var release releaseResponse
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", fmt.Errorf("failed to parse response: %w", err)
	}

	return release.TagName, nil
}
