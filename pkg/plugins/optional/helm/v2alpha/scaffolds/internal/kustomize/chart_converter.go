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
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8slabels "k8s.io/apimachinery/pkg/labels"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater"
)

// ChartConverter converts kustomize output to Helm chart templates.
// It categorizes resources, applies templating, and generates machinery.Builders.
type ChartConverter struct {
	resources      *ParsedResources
	detectedPrefix string
	chartName      string
	outputDir      string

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
	if resources != nil {
		t.SetPodSelectors(slices.Concat(
			resources.Services, resources.ExtraDeployments, resources.NetworkPolicies, resources.Other))
		if resources.Deployment != nil {
			name, _, _ := unstructured.NestedString(resources.Deployment.Object,
				"spec", "template", "spec", "serviceAccountName")
			if name != "" {
				t.SetManagerServiceAccount(name)
			}
		}
	}
	chartGenerator := NewChartGenerator(t, detectedPrefix)

	return &ChartConverter{
		resources:      resources,
		detectedPrefix: detectedPrefix,
		chartName:      chartName,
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
	labels, _, _ := unstructured.NestedStringMap(deployment, "spec", "selector", "matchLabels")
	expressions, _, _ := unstructured.NestedSlice(deployment, "spec", "selector", "matchExpressions")
	if len(labels) == 0 && len(expressions) == 0 {
		return nil, nil
	}
	if labels == nil {
		labels = map[string]string{}
	}
	podLabels, _, _ := unstructured.NestedStringMap(deployment, "spec", "template", "metadata", "labels")
	for _, key := range []string{common.LabelAppName, common.LabelControlPlane} {
		if value, ok := podLabels[key]; ok {
			labels[key] = value
		}
	}
	return c.templater.RenderLabels(labels, c.resources.Deployment),
		c.templater.RenderMatchExpressions(expressions, c.resources.Deployment)
}

// MetricsService returns the name of the manager metrics Service and the selector lines that find
// it. It returns defaultName and false when config/ has no metrics Service.
func (c *ChartConverter) MetricsService(defaultName string) (string, []string, bool) {
	if c.resources == nil {
		return defaultName, nil, false
	}
	service := findMetricsService(c.resources.Services, defaultName, c.resources.Deployment)
	if service == nil {
		return defaultName, nil, false
	}
	return service.GetName(), c.metricsServiceSelector(service), true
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

// findMetricsService returns the Service named managerServiceName, or else the first
// "-metrics-service" Service, preferring one that selects the manager pods.
func findMetricsService(
	services []*unstructured.Unstructured, managerServiceName string, manager *unstructured.Unstructured,
) *unstructured.Unstructured {
	var podLabels map[string]string
	if manager != nil {
		podLabels, _, _ = unstructured.NestedStringMap(manager.Object, "spec", "template", "metadata", "labels")
	}
	var bySuffix, byPods *unstructured.Unstructured
	for _, service := range services {
		if service.GetName() == managerServiceName {
			return service
		}
		if !strings.HasSuffix(service.GetName(), "-metrics-service") {
			continue
		}
		if bySuffix == nil {
			bySuffix = service
		}
		if byPods == nil && selectsLabels(service, podLabels) {
			byPods = service
		}
	}
	if byPods != nil {
		return byPods
	}
	return bySuffix
}

// selectsLabels reports whether the selector of service is not empty and matches podLabels.
func selectsLabels(service *unstructured.Unstructured, podLabels map[string]string) bool {
	selector, _, _ := unstructured.NestedStringMap(service.Object, "spec", "selector")
	return len(selector) > 0 && k8slabels.SelectorFromSet(selector).Matches(k8slabels.Set(podLabels))
}
