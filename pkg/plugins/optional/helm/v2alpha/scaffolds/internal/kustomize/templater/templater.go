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

package templater

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
)

// TemplatedResource represents a single templated resource.
type TemplatedResource struct {
	Kind          string
	Name          string
	TemplatedYAML string
}

// Templater applies Helm template syntax to kustomize-rendered Kubernetes resources.
// It converts kustomize manifests into Helm chart templates by adding:
//   - Template variables for resource names, namespaces, and labels
//   - Conditional rendering based on values.yaml configuration
//   - Release-specific metadata and annotations
//
// The templater preserves the structure of the original resources while making them
// configurable through Helm values.
type Templater struct {
	detectedPrefix   string
	chartName        string
	managerNamespace string
	roleNamespaces   map[string]string
	// podSelectors are the resources from config/ whose selectors may find the manager pods.
	podSelectors []*unstructured.Unstructured
	// managerServiceAccount is the name of the ServiceAccount that the manager runs as in config/.
	managerServiceAccount string
}

// SetManagerServiceAccount sets the name of the ServiceAccount that the manager runs as, which the
// serviceAccount values configure.
func (t *Templater) SetManagerServiceAccount(name string) {
	t.managerServiceAccount = name
}

// SetPodSelectors sets the resources whose selectors may find the manager pods. The chart fails to
// render when the values set a pod label that one of them uses.
func (t *Templater) SetPodSelectors(resources []*unstructured.Unstructured) {
	t.podSelectors = resources
}

func NewTemplater(
	detectedPrefix, chartName, managerNamespace string, roleNamespaces map[string]string,
) *Templater {
	return &Templater{
		detectedPrefix:        detectedPrefix,
		chartName:             chartName,
		managerNamespace:      managerNamespace,
		roleNamespaces:        roleNamespaces,
		managerServiceAccount: detectedPrefix + "-" + common.ControlPlaneManager,
	}
}

// GetManagerNamespace returns the manager namespace.
func (t *Templater) GetManagerNamespace() string {
	return t.managerNamespace
}

// applyCommonSubstitutions applies the substitutions that every resource kind gets.
func (t *Templater) applyCommonSubstitutions(yamlContent string, resource *unstructured.Unstructured) string {
	// First, as the steps below read the content line by line, split on line feeds only.
	yamlContent = appliers.QuoteValuesWithYAMLLineBreaks(yamlContent,
		resource.GetKind() == common.KindDeployment && appliers.IsManagerDeployment(resource))
	yamlContent = appliers.EscapeExistingTemplateSyntax(yamlContent)
	yamlContent = appliers.AddConditionalWrappers(yamlContent, resource, t.detectedPrefix)
	yamlContent = appliers.SubstituteProjectNames(yamlContent, resource)
	yamlContent = appliers.SubstituteNamespace(
		t.detectedPrefix, t.chartName, t.managerNamespace, t.roleNamespaces, yamlContent, resource)
	yamlContent = appliers.SubstituteCertManagerReferences(t.detectedPrefix, t.chartName, yamlContent, resource)
	yamlContent = appliers.SubstituteResourceNamesWithPrefix(t.detectedPrefix, t.chartName, yamlContent, resource)
	yamlContent = appliers.TemplateHelmLabelValues(t.detectedPrefix, t.chartName, yamlContent)
	yamlContent = appliers.TemplateNameMatchExpressions(t.detectedPrefix, t.chartName, yamlContent, resource)
	return appliers.SubstituteRBACValues(t.detectedPrefix, t.chartName, yamlContent)
}

// RenderLabels returns labels as "key: value" lines, with the substitutions the chart applies to
// the resource, so selectors the chart adds match the rendered labels.
func (t *Templater) RenderLabels(labels map[string]string, resource *unstructured.Unstructured) []string {
	if len(labels) == 0 {
		return nil
	}
	return t.renderSelector(labels, resource)
}

// RenderMatchExpressions returns the unindented matchExpressions lines, with the substitutions the
// chart applies to the resource.
func (t *Templater) RenderMatchExpressions(expressions []any, resource *unstructured.Unstructured) []string {
	if len(expressions) == 0 {
		return nil
	}
	lines := t.renderSelector(map[string]any{"matchExpressions": expressions}, resource)
	return slices.DeleteFunc(lines, func(line string) bool { return line == "matchExpressions:" })
}

// renderSelector writes selector under a "selector:" key, applies the common substitutions, which
// match indented lines only, and returns the lines under that key without their indentation.
func (t *Templater) renderSelector(selector any, resource *unstructured.Unstructured) []string {
	// Maps of strings and lists of strings, the only input, always marshal.
	content, _ := yaml.Marshal(map[string]any{"selector": selector})
	var lines []string
	for line := range strings.SplitSeq(t.applyCommonSubstitutions(string(content), resource), "\n") {
		if item, indented := strings.CutPrefix(line, "  "); indented {
			lines = append(lines, item)
		}
	}
	return lines
}

// ApplyHelmSubstitutions applies Helm template syntax to a single resource.
func (t *Templater) ApplyHelmSubstitutions(yamlContent string, resource *unstructured.Unstructured) string {
	yamlContent = t.applyCommonSubstitutions(yamlContent, resource)
	if resource.GetKind() == common.KindServiceAccount {
		yamlContent = appliers.TemplateServiceAccount(t.detectedPrefix, t.chartName, yamlContent)
	}
	if resource.GetKind() == common.KindDeployment && appliers.IsManagerDeployment(resource) {
		yamlContent = appliers.TemplateDeploymentFields(t.detectedPrefix, t.chartName, yamlContent)
		yamlContent = appliers.MakeContainerArgsConditional(yamlContent)
		yamlContent = appliers.MakeWebhookVolumeMountsConditional(yamlContent)
		yamlContent = appliers.MakeWebhookVolumesConditional(yamlContent)
		yamlContent = appliers.MakeMetricsVolumeMountsConditional(yamlContent)
		yamlContent = appliers.MakeMetricsVolumesConditional(yamlContent)
	}
	if resource.GetKind() == common.KindService ||
		resource.GetKind() == common.KindDeployment ||
		resource.GetKind() == common.KindNetworkPolicy {
		yamlContent = appliers.TemplatePorts(yamlContent, resource, t.detectedPrefix)
	}
	if resource.GetKind() == common.KindDeployment && appliers.IsManagerDeployment(resource) {
		selectorKeys, releaseSelectors := appliers.PodSelectorKeys(resource, t.podSelectors, t.detectedPrefix, t.chartName)
		yamlContent = appliers.TemplateManagerPodValues(t.chartName, yamlContent, selectorKeys, releaseSelectors,
			appliers.SelectorExcludedHelmLabels(resource, t.podSelectors, t.detectedPrefix))
	}
	if resource.GetKind() == common.KindServiceMonitor {
		yamlContent = appliers.TemplateServiceMonitor(yamlContent)
	}
	// Last, as the steps above read labels and annotations from config/, such as the
	// kubectl.kubernetes.io/default-container annotation that names the manager container.
	resourceValues, podValues := metadataValues(resource, t.managerServiceAccount, t.detectedPrefix, t.podSelectors)
	yamlContent = appliers.TemplateMetadata(t.chartName, yamlContent, resourceValues, podValues)
	yamlContent = appliers.CollapseBlankLineAfterIf(yamlContent)

	return yamlContent
}

// metadataValues returns the values maps that merge into the labels and annotations of the
// resource and of its pods.
func metadataValues(
	resource *unstructured.Unstructured, managerServiceAccount, detectedPrefix string,
	podSelectors []*unstructured.Unstructured,
) (resourceValues, podValues appliers.MetadataValues) {
	switch {
	case resource.GetKind() == common.KindCRD:
		resourceValues = appliers.MetadataValues{Labels: common.ValuesCRDLabels, Annotations: common.ValuesCRDAnnotations}
	case resource.GetKind() == common.KindServiceAccount && resource.GetName() == managerServiceAccount:
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesServiceAccountLabels, Annotations: common.ValuesServiceAccountAnnotations,
		}
	case resource.GetKind() == common.KindServiceMonitor:
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesPrometheusLabels, Annotations: common.ValuesPrometheusAnnotations,
		}
	case resource.GetKind() == common.KindDeployment && appliers.IsManagerDeployment(resource):
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesManagerLabels, Annotations: common.ValuesManagerAnnotations,
		}
		omitted := appliers.SelectorExcludedHelmLabels(resource, podSelectors, detectedPrefix)
		podValues = appliers.MetadataValues{
			Labels: common.ValuesManagerPodLabels, Annotations: common.ValuesManagerPodAnnotations,
			OmittedHelmLabels: &omitted,
		}
	}
	return resourceValues, podValues
}

// templatePorts is a wrapper for testing purposes, exposing the appliers.TemplatePorts function
func (t *Templater) templatePorts(yamlContent string, resource *unstructured.Unstructured) string {
	return appliers.TemplatePorts(yamlContent, resource, t.detectedPrefix)
}
