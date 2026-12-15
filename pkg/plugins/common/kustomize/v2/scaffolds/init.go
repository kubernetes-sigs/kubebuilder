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

package scaffolds

import (
	"fmt"
	log "log/slog"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins"
	roottemplates "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/kdefault"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/manager"
	networkpolicy "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/network-policy"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/prometheus"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/rbac"
)

const (
	imageName = "controller:latest"
)

var _ plugins.Scaffolder = &initScaffolder{}

type initScaffolder struct {
	config config.Config

	// fs is the filesystem that will be used by the scaffolder
	fs machinery.Filesystem
}

// NewInitScaffolder returns a new Scaffolder for project initialization operations
func NewInitScaffolder(cfg config.Config) plugins.Scaffolder {
	return &initScaffolder{
		config: cfg,
	}
}

// InjectFS implements cmdutil.Scaffolder
func (s *initScaffolder) InjectFS(fs machinery.Filesystem) {
	s.fs = fs
}

// Scaffold implements cmdutil.Scaffolder
func (s *initScaffolder) Scaffold() error {
	log.Info("Writing kustomize manifests for you to edit...")

	// Initialize the machinery.Scaffold that will write the files to disk
	scaffold := machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
	)

	templates := []machinery.Builder{
		&roottemplates.YAMLFmt{},
		&roottemplates.PrettierIgnore{},
		&rbac.Kustomization{},
		&kdefault.MetricsService{},
		&rbac.MetricsAuthRole{},
		&rbac.MetricsAuthRoleBinding{},
		&rbac.MetricsReaderRole{},
		&rbac.LeaderElectionRole{},
		&rbac.LeaderElectionRoleBinding{},
		&rbac.ServiceAccount{},
		&manager.Kustomization{},
		&kdefault.ManagerMetricsPatch{},
		&kdefault.CertManagerMetricsPatch{},
		&manager.Config{Image: imageName},
		&kdefault.Kustomization{},
		&networkpolicy.Kustomization{},
		&networkpolicy.PolicyAllowMetrics{},
		&prometheus.Kustomization{},
		&prometheus.Monitor{},
		&prometheus.ServiceMonitorPatch{},
	}

	// Scaffold appropriate RBAC based on scope
	// We need to create a Role/ClusterRole because if the project
	// has no CRDs defined, controller-gen will not generate this file
	if s.config.IsNamespaced() {
		templates = append(templates,
			&rbac.NamespacedRoleBinding{},
			&rbac.NamespacedRole{},
		)
	} else {
		templates = append(templates,
			&rbac.ClusterRoleBinding{},
			&rbac.ClusterRole{},
		)
	}

	if err := scaffold.Execute(templates...); err != nil {
		return fmt.Errorf("failed to scaffold kustomize manifests: %w", err)
	}

	return nil
}
