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

package kustomize

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
)

// ChartConverter converts kustomize output to Helm chart templates.
// It categorizes resources, applies templating, and generates machinery.Builders.
type ChartConverter struct {
	resources      *ParsedResources
	detectedPrefix string
	chartName      string
	// metricsService is the metrics Service of the manager in config/, or nil.
	metricsService *unstructured.Unstructured
	// metricsHost is the name of the metrics Service of the manager as the chart renders it.
	metricsHost string
	outputDir   string

	categorizer *ResourceCategorizer
	templater   *templater.Templater
	generator   *ChartGenerator
}

// NewChartConverter creates a new chart converter.
func NewChartConverter(
	resources *ParsedResources, detectedPrefix, chartName, managerNamespace, outputDir string,
	roleNamespaces map[string]string,
) *ChartConverter {
	categorizer := NewResourceCategorizer(resources)
	t := templater.NewTemplater(detectedPrefix, chartName, managerNamespace, roleNamespaces)
	// One Service is the metrics Service, for the directory, the condition, the ports and the names.
	metricsServiceName := common.ScaffoldedMetricsServiceName(detectedPrefix)
	var metricsService *unstructured.Unstructured
	if resources != nil {
		t.SetPodSelectors(slices.Concat(
			resources.Services, resources.ExtraDeployments, resources.NetworkPolicies, resources.Other))
		t.SetManagerDeployment(resources.Deployment)
		t.SetExtraServiceAccounts(resources.ExtraServiceAccounts)
		// The parser decides which ServiceAccount the manager runs as. With none, as when the manager
		// runs as a ServiceAccount that config/ does not have, no ServiceAccount is the chart's own.
		managerAccount := ""
		if resources.ServiceAccount != nil {
			managerAccount = resources.ServiceAccount.GetName()
		}
		if resources.ServiceAccount != nil || len(resources.ExtraServiceAccounts) > 0 {
			t.SetManagerServiceAccount(managerAccount)
		}
		if service := extractor.FindMetricsService(
			resources.Services, resources.Deployment, detectedPrefix); service != nil {
			metricsService = service
			metricsServiceName = service.GetName()
			categorizer.SetMetricsService(service)
			t.SetMetricsService(metricsServiceName, service.GetNamespace())
		}
	}
	chartGenerator := NewChartGenerator(t, detectedPrefix)

	return &ChartConverter{
		resources:      resources,
		detectedPrefix: detectedPrefix,
		chartName:      chartName,
		metricsService: metricsService,
		metricsHost:    appliers.MetricsServiceHost(detectedPrefix, chartName, metricsServiceName),
		outputDir:      outputDir,
		categorizer:    categorizer,
		templater:      t,
		generator:      chartGenerator,
	}
}

// ManagerPodSelector returns the rendered matchLabels and matchExpressions lines of the manager
// Deployment selector, so the resources the chart adds select the same pods. It adds the name and
// control-plane labels of the pods, so the selector does not match the pods of another project in the
// namespace, nor other pods of the project, such as those of a second Deployment.
func (c *ChartConverter) ManagerPodSelector() (matchLabels, matchExpressions []string) {
	if c.resources == nil || c.resources.Deployment == nil {
		return nil, nil
	}
	deployment := c.resources.Deployment.Object
	labels, _, _ := unstructured.NestedNullCoercingStringMap(deployment, "spec", "selector", "matchLabels")
	expressions, _, _ := unstructured.NestedSlice(deployment, "spec", "selector", "matchExpressions")
	if labels == nil {
		labels = map[string]string{}
	}
	podLabels := common.PodTemplateLabels(deployment)
	for _, key := range []string{common.LabelAppName, common.LabelControlPlane} {
		if value, ok := podLabels[key]; ok {
			labels[key] = value
		}
	}
	return c.templater.RenderLabels(labels, c.resources.Deployment),
		c.templater.RenderMatchExpressions(expressions, c.resources.Deployment)
}

// SetManagerEnvironment passes the current manifest data to the regenerated Deployment.
func (c *ChartConverter) SetManagerEnvironment(envFrom []map[string]any) error {
	environment, err := appliers.NewManagerEnvironment(envFrom, c.managerEnvReferences())
	if err != nil {
		return fmt.Errorf("prepare manager environment: %w", err)
	}
	c.templater.SetManagerEnvironment(environment)
	return nil
}

// managerEnvReferences indexes the Secrets and ConfigMaps the chart renames in the manager's
// namespace. Both env and envFrom use the built name and kind to look up the rendered name.
func (c *ChartConverter) managerEnvReferences() map[string]string {
	if c.resources == nil || c.resources.Deployment == nil {
		return nil
	}
	references := make(map[string]string)
	for _, resource := range c.resources.Other {
		kind := resource.GetKind()
		if resource.GetAPIVersion() != "v1" || (kind != "Secret" && kind != "ConfigMap") {
			continue
		}
		if namespace := resource.GetNamespace(); namespace != "" && namespace != c.templater.GetManagerNamespace() {
			continue
		}
		if name, changed := c.templater.RenderResourceName(resource); changed {
			references[kind+"/"+resource.GetName()] = name
		}
	}
	return references
}

// MetricsService returns the name of the metrics Service of the manager in config/ and the selector
// lines that find it. It returns false when config/ has none.
func (c *ChartConverter) MetricsService() (string, []string, bool) {
	if c.metricsService == nil {
		return "", nil, false
	}
	return c.metricsService.GetName(), c.metricsServiceSelector(c.metricsService), true
}

// metricsServiceSelector returns the rendered labels that select the metrics Service, or nil when
// it has no labels. It uses only the name and control-plane labels when the Service has both, so
// later label changes do not break the ServiceMonitor, which is kept without --force.
func (c *ChartConverter) metricsServiceSelector(service *unstructured.Unstructured) []string {
	labels := service.GetLabels()
	name, hasName := labels[common.LabelAppName]
	controlPlane, hasControlPlane := labels[common.LabelControlPlane]
	if hasName && hasControlPlane {
		labels = map[string]string{common.LabelAppName: name, common.LabelControlPlane: controlPlane}
	}
	return c.templater.RenderLabels(labels, service)
}

// MetricsServiceHost returns the name of the metrics Service of the manager as the chart renders
// it, which is the name of the one Kubebuilder scaffolds when config/ has none.
func (c *ChartConverter) MetricsServiceHost() string {
	return c.metricsHost
}

// GetChartBuilders converts resources to machinery.Builders for chart template files.
func (c *ChartConverter) GetChartBuilders() []machinery.Builder {
	resourceGroups := c.categorizer.CategorizeByFunction()

	for groupName, resources := range resourceGroups {
		resourceGroups[groupName] = dedupeResources(resources)
	}

	chartFiles := c.generator.GenerateChart(resourceGroups)

	// Sort filenames for deterministic order
	filenames := make([]string, 0, len(chartFiles.TemplateFiles))
	for filename := range chartFiles.TemplateFiles {
		filenames = append(filenames, filename)
	}
	slices.Sort(filenames)

	builders := make([]machinery.Builder, 0, len(filenames))
	for _, filename := range filenames {
		builders = append(builders, &DynamicTemplate{
			RelativePath: filename,
			Content:      chartFiles.TemplateFiles[filename],
			OutputDir:    c.outputDir,
		})
	}

	return builders
}

// dedupeResources removes duplicate resources to prevent rendering the same resource multiple times.
func dedupeResources(resources []*unstructured.Unstructured) []*unstructured.Unstructured {
	seen := make(map[string]struct{})
	out := make([]*unstructured.Unstructured, 0, len(resources))
	for _, r := range resources {
		if r == nil {
			continue
		}
		key := r.GetAPIVersion() + "|" + r.GetKind() + "|" + r.GetNamespace() + "|" + r.GetName()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
	}
	return out
}

// convertValuesConfigToMap converts ValuesConfig struct to map[string]any.
func convertValuesConfigToMap(vc extractor.ValuesConfig) map[string]any {
	config := make(map[string]any)
	m := vc.Manager

	if m.Replicas != nil {
		config["replicas"] = *m.Replicas
	}
	if m.Image.Repository != "" || m.Image.Tag != "" || m.Image.PullPolicy != "" {
		config["image"] = map[string]any{
			"repository": m.Image.Repository,
			"tag":        m.Image.Tag,
			"pullPolicy": m.Image.PullPolicy,
		}
	}
	if m.Resources != nil {
		config["resources"] = m.Resources
	}
	if m.NodeSelector != nil {
		config["podNodeSelector"] = m.NodeSelector
	}
	if m.Tolerations != nil {
		config["podTolerations"] = m.Tolerations
	}
	if m.Affinity != nil {
		config["podAffinity"] = m.Affinity
	}
	if m.Args != nil {
		config["args"] = m.Args
	}
	if m.Env != nil {
		config["env"] = m.Env
	}
	if m.SecurityContext != nil {
		config["securityContext"] = m.SecurityContext
	}
	if m.PodSecurityContext != nil {
		config["podSecurityContext"] = m.PodSecurityContext
	}
	if m.ImagePullSecrets != nil {
		config["imagePullSecrets"] = m.ImagePullSecrets
	}
	if m.PriorityClassName != "" {
		config["priorityClassName"] = m.PriorityClassName
	}
	if m.TopologySpreadConstraints != nil {
		config["topologySpreadConstraints"] = m.TopologySpreadConstraints
	}
	if m.TerminationGracePeriodSeconds != nil {
		config["terminationGracePeriodSeconds"] = *m.TerminationGracePeriodSeconds
	}
	if m.Strategy != nil {
		config["strategy"] = m.Strategy
	}
	if m.ExtraVolumes != nil {
		config["extraVolumes"] = m.ExtraVolumes
	}
	if m.ExtraVolumeMounts != nil {
		config["extraVolumeMounts"] = m.ExtraVolumeMounts
	}

	if vc.WebhookPort > 0 {
		config["webhookPort"] = vc.WebhookPort
	}
	if vc.MetricsPort > 0 {
		config["metricsPort"] = vc.MetricsPort
	}

	return config
}
