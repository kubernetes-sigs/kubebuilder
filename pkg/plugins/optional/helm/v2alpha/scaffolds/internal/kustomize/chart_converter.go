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
	"strings"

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
		t.SetPodSelectors(resources.podSelectors())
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
	deployment := c.resources.Deployment
	expressions, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "selector", "matchExpressions")
	return c.templater.RenderLabels(managerSelectorLabels(deployment), deployment),
		c.templater.RenderMatchExpressions(expressions, deployment)
}

func managerSelectorLabels(deployment *unstructured.Unstructured) map[string]string {
	labels, _, _ := unstructured.NestedNullCoercingStringMap(deployment.Object, "spec", "selector", "matchLabels")
	if labels == nil {
		labels = map[string]string{}
	}
	podLabels := common.PodTemplateLabels(deployment.Object)
	for _, key := range []string{common.LabelAppName, common.LabelControlPlane} {
		if value, ok := podLabels[key]; ok {
			labels[key] = value
		}
	}
	return labels
}

func (r *ParsedResources) podSelectors() []*unstructured.Unstructured {
	return slices.Concat(r.Services, r.ExtraDeployments, r.NetworkPolicies, r.Other)
}

// EnsureMetricsService makes the metrics Service available to Helm even when disabled by
// default. Give an unlabeled Service the labels the default ServiceMonitor selects.
func (r *ParsedResources) EnsureMetricsService(prefix, namespace string) (*unstructured.Unstructured, error) {
	service := findMetricsService(r.Services)
	if service == nil {
		labels, err := metricsServiceSelectorLabels(r.Deployment)
		if err != nil {
			return nil, err
		}
		// The manager selector alone may match every controller-manager in the namespace.
		// Add the chart and release identity only when the pods will carry those labels.
		omitted := appliers.SelectorExcludedHelmLabels(r.Deployment, r.podSelectors())
		for _, key := range []string{common.LabelAppName, common.LabelAppInstance} {
			if _, selected := labels[key]; !selected && !slices.Contains(omitted, key) {
				r.metricsServiceHelmLabels = append(r.metricsServiceHelmLabels, key)
			}
		}
		if len(r.metricsServiceHelmLabels) == 0 && len(labels) == 1 &&
			labels[common.LabelControlPlane] == common.ControlPlaneManager {
			return nil, fmt.Errorf("the metrics Service would select every controller-manager in the namespace. " +
				"In config/, define a Service named metrics-service that selects only this manager's pods, " +
				"then regenerate the chart")
		}
		service = defaultMetricsService(labels, prefix, namespace)
		r.Services = append(r.Services, service)
	}
	if len(service.GetLabels()) == 0 {
		name := common.PodTemplateLabels(r.Deployment.Object)[common.LabelAppName]
		if name == "" {
			name = prefix
		}
		service.SetLabels(map[string]string{
			common.LabelAppName:      name,
			common.LabelControlPlane: common.ControlPlaneManager,
		})
	}
	return service, nil
}

// A Service can only select by equality. Include the manager's value for each
// expression key, and never broaden a requirement that relies on a label being absent.
func metricsServiceSelectorLabels(deployment *unstructured.Unstructured) (map[string]string, error) {
	labels := managerSelectorLabels(deployment)
	podLabels := common.PodTemplateLabels(deployment.Object)
	if instance, found := podLabels[common.LabelAppInstance]; found {
		labels[common.LabelAppInstance] = instance
	}
	expressions, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "selector", "matchExpressions")
	for _, expression := range expressions {
		requirement, _ := expression.(map[string]any)
		key, _ := requirement["key"].(string)
		value, ok := podLabels[key]
		if !ok {
			return nil, fmt.Errorf("the metrics Service cannot select pods by the absence of label %q. "+
				"In config/, define a Service that selects the manager pods by another label. "+
				"Name it metrics-service or use a name ending in -metrics-service, then regenerate the chart", key)
		}
		labels[key] = value
	}
	if len(labels) == 0 {
		labels = podLabels
	}
	if len(labels) == 0 {
		return nil, fmt.Errorf("cannot select unlabeled manager pods. " +
			"Add a distinguishing label to the manager pod template in config/ and regenerate the chart")
	}
	return labels, nil
}

func defaultMetricsService(labels map[string]string, prefix, namespace string) *unstructured.Unstructured {
	selector := make(map[string]any, len(labels))
	for key, value := range labels {
		selector[key] = value
	}
	service := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       common.KindService,
		"spec": map[string]any{
			"selector": selector,
			"ports": []any{map[string]any{
				"name": "https", "port": int64(8443), "protocol": "TCP", "targetPort": int64(8443),
			}},
		},
	}}
	service.SetName(prefix + "-controller-manager-metrics-service")
	service.SetNamespace(namespace)
	return service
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

// ServiceMonitorTarget returns the metrics Service name and the labels the ServiceMonitor selects.
func (c *ChartConverter) ServiceMonitorTarget(service *unstructured.Unstructured) (string, []string) {
	return service.GetName(), c.metricsServiceSelector(service)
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
	if findMetricsService(resourceGroups["metrics"]) != nil {
		c.linkMetricsServices(chartFiles.TemplateFiles)
	}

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

// MetricsServicePath renders the metrics Services or reports a missing selector.
const MetricsServicePath = "metrics/controller-manager-metrics-service.yaml"

// Keep custom Services in their own files, but render them only through the template
// that replaces the fallback. Regeneration then activates exactly the current Services.
func (c *ChartConverter) linkMetricsServices(templates map[string]string) {
	if keys := c.resources.metricsServiceHelmLabels; len(keys) > 0 {
		// Use the pod label helper so nameOverride and manager.pod.labels apply here too.
		identity := fmt.Sprintf(`  selector:
    %s
    {{- $podLabels := include "%s.mergedLabels" (dict "context" $ "values" %s) | fromYaml }}
    {{- pick $podLabels %s | toYaml | nindent 4 }}`, common.ManagerPodValuesDeclaration,
			c.chartName, common.ValuesManagerPodLabels, common.QuotedArguments(keys))
		templates[MetricsServicePath] = strings.Replace(templates[MetricsServicePath], "  selector:", identity, 1)
	}
	var includes []string
	for path, content := range templates {
		if !strings.HasPrefix(path, "metrics/") || path == MetricsServicePath {
			continue
		}
		name := c.chartName + "." + path
		templates[path] = fmt.Sprintf("{{- define %q }}\n%s{{- end }}\n", name, content)
		includes = append(includes, fmt.Sprintf("---\n{{ include %q . }}\n", name))
	}
	if len(includes) > 0 {
		slices.Sort(includes)
		templates[MetricsServicePath] += strings.Join(includes, "")
	}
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

// findMetricsService returns the first metrics Service, or nil.
func findMetricsService(services []*unstructured.Unstructured) *unstructured.Unstructured {
	for _, service := range services {
		if common.IsMetricsServiceName(service.GetName()) {
			return service
		}
	}
	return nil
}
