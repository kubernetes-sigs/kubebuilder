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

package internal

import (
	"fmt"
	"log/slog"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates"
	charttemplates "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates/chart-templates"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates/github"
)

// ChartScaffolderConfig contains configuration for Helm chart generation.
type ChartScaffolderConfig struct {
	ProjectName   string
	ManifestsFile string
	OutputDir     string
	Force         bool
}

// ChartScaffolder converts kustomize output to a Helm chart.
// File writing is deferred to machinery.Scaffold.Execute(), not this type.
type ChartScaffolder struct {
	config ChartScaffolderConfig
}

// NewChartScaffolder creates a new chart scaffolder.
func NewChartScaffolder(config ChartScaffolderConfig) *ChartScaffolder {
	return &ChartScaffolder{config: config}
}

// PrepareTemplates parses kustomize YAML, converts resources to Helm templates, and returns
// the resulting machinery.Builders ready for file generation.
func (s *ChartScaffolder) PrepareTemplates(_ machinery.Filesystem) ([]machinery.Builder, error) {
	parser := kustomize.NewParser(s.config.ManifestsFile)

	// Note: We always use os.Open() (via parser.Parse()) because the manifests file is on the OS filesystem.
	// The injected filesystem in machinery.Filesystem is used for writing output files, not reading input.
	resources, err := parser.Parse()
	if err != nil {
		return nil, fmt.Errorf("failed to parse kustomize output from %s: %w", s.config.ManifestsFile, err)
	}

	if resources.Deployment == nil {
		if len(resources.ExtraDeployments) > 0 {
			return nil, fmt.Errorf(
				"unable to generate the chart: found %d Deployments but could not identify the controller-manager; "+
					"add the label \"control-plane: controller-manager\" to the manager Deployment",
				len(resources.ExtraDeployments),
			)
		}
		return nil, fmt.Errorf("unable to generate the chart: no Deployment found in the kustomize output")
	}

	if len(resources.CustomResources) > 0 {
		slog.Warn(
			"Custom Resource instances found. They will be ignored and not included in the Helm chart",
			"count", len(resources.CustomResources),
			"note", "CRs are environment-specific and should be created manually after chart installation",
		)
		for _, cr := range resources.CustomResources {
			slog.Warn(
				"Ignoring Custom Resource instance",
				"kind", cr.GetKind(),
				"apiVersion", cr.GetAPIVersion(),
				"name", cr.GetName(),
			)
		}
	}

	resourceExtractor := extractor.NewExtractor()
	extraction, err := resourceExtractor.Extract(&extractor.ResourceSet{
		Namespace:                 resources.Namespace,
		Deployment:                resources.Deployment,
		Services:                  resources.Services,
		CustomResourceDefinitions: resources.CustomResourceDefinitions,
		ServiceAccount:            resources.ServiceAccount,
		Roles:                     resources.Roles,
		ClusterRoles:              resources.ClusterRoles,
		RoleBindings:              resources.RoleBindings,
		ClusterRoleBindings:       resources.ClusterRoleBindings,
		WebhookConfigurations:     resources.WebhookConfigurations,
		Certificates:              resources.Certificates,
		Issuer:                    resources.Issuer,
		ServiceMonitors:           resources.ServiceMonitors,
		NetworkPolicies:           resources.NetworkPolicies,
		Other:                     resources.Other,
	}, s.config.ProjectName)
	if err != nil {
		return nil, fmt.Errorf("unable to generate the chart: %w", err)
	}

	// Keep metrics off by default when config/ omits the Service. Include its template
	// so Helm can enable the endpoint and the Service together.
	metricsService, selectorErr := resources.EnsureMetricsService(
		extraction.Metadata.DetectedPrefix, extraction.Metadata.ManagerNamespace)

	chartConverter := kustomize.NewChartConverter(
		resources,
		extraction.Metadata.DetectedPrefix,
		extraction.Metadata.ChartName,
		extraction.Metadata.ManagerNamespace,
		s.config.OutputDir,
		extraction.Features.RoleNamespaces,
	)
	if err := chartConverter.SetManagerEnvironment(extraction.Values.Manager.EnvFrom); err != nil {
		return nil, fmt.Errorf("unable to convert the manager Deployment: %w", err)
	}

	// Get builders for kustomize-derived chart templates
	chartBuilders := chartConverter.GetChartBuilders()

	builders := []machinery.Builder{
		&github.HelmChartCI{
			Force:       s.config.Force,
			HasWebhooks: extraction.Features.HasWebhooks,
		},
		&templates.HelmChart{
			OutputDir:     s.config.OutputDir,
			ChartMetadata: extraction.Metadata,
		},
		&templates.HelmValues{
			Extraction: extraction,
			OutputDir:  s.config.OutputDir,
			Force:      s.config.Force,
		},
		&templates.HelmIgnore{OutputDir: s.config.OutputDir, Force: s.config.Force},
		&charttemplates.HelmHelpers{OutputDir: s.config.OutputDir, Force: s.config.Force},
		&charttemplates.HelmLabels{OutputDir: s.config.OutputDir, Force: s.config.Force},
		&charttemplates.HelmManagerEnv{OutputDir: s.config.OutputDir, Force: s.config.Force},
		&charttemplates.Notes{
			OutputDir: s.config.OutputDir,
			Force:     s.config.Force,
		},
	}

	if selectorErr != nil {
		builders = append(builders, &kustomize.DynamicTemplate{
			RelativePath: kustomize.MetricsServicePath,
			OutputDir:    s.config.OutputDir,
			Content:      fmt.Sprintf("{{- if .Values.metrics.enabled }}{{ fail %q }}{{ end }}", selectorErr.Error()),
		})
	} else if !extraction.Features.HasPrometheus {
		metricsServiceName, serviceSelector := chartConverter.ServiceMonitorTarget(metricsService)
		builders = append(builders, &charttemplates.ServiceMonitor{
			OutputDir:   s.config.OutputDir,
			ServiceName: metricsServiceName,
			Selector:    serviceSelector,
			Force:       s.config.Force,
		})
	}

	// Add fallback policies only when kustomize output does not define any NetworkPolicy.
	if !extraction.Features.HasNetworkPolicy {
		podSelector, podSelectorExpressions := chartConverter.ManagerPodSelector()
		builders = append(builders, &charttemplates.NetworkPolicy{
			PodSelector:            podSelector,
			PodSelectorExpressions: podSelectorExpressions,
			OutputDir:              s.config.OutputDir,
			Force:                  s.config.Force,
		})
		if extraction.Features.HasWebhooks {
			builders = append(builders, &charttemplates.NetworkPolicy{
				Webhook:                true,
				PodSelector:            podSelector,
				PodSelectorExpressions: podSelectorExpressions,
				OutputDir:              s.config.OutputDir,
				Force:                  s.config.Force,
			})
		}
	}

	// Append kustomize-derived chart templates
	builders = append(builders, chartBuilders...)

	return builders, nil
}
