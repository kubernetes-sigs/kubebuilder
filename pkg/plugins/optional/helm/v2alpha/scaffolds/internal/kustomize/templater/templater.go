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
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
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
	// managerServiceAccount is the name of the ServiceAccount that the manager runs as in config/, or
	// empty when config/ does not have it. managerServiceAccountSet tells whether it was set.
	managerServiceAccount    string
	managerServiceAccountSet bool
	// managerDeployment is the Deployment that the parser found to be the manager, or nil.
	managerDeployment *unstructured.Unstructured
	managerEnv        appliers.ManagerEnvironment
	// extraServiceAccounts are the ServiceAccounts that the manager does not run as.
	extraServiceAccounts []*unstructured.Unstructured
	// webhookServices are the webhook Services of the manager in config/, which AddWebhookService gave.
	webhookServices []webhookService
	namedTargets    []appliers.NamedTarget
}

// webhookService is a webhook Service of the manager in config/, and the ports of it that the
// webhooks call, which are none when no webhook names it.
type webhookService struct {
	name, namespace string
	calledPorts     []int
	metricsPort     int
}

// AddWebhookService adds a webhook Service of the manager in config/, and the ports of it that the
// webhooks call, which are none when no webhook names it. That Service, whatever its name is, gets
// the webhook condition and port, and the serving certificate names it.
func (t *Templater) AddWebhookService(found extractor.WebhookService) {
	namespace := found.Service.GetNamespace()
	if namespace == "" {
		namespace = t.managerNamespace
	}
	t.webhookServices = append(t.webhookServices, webhookService{
		name: found.Service.GetName(), namespace: namespace, calledPorts: found.CalledPorts, metricsPort: found.MetricsPort,
	})
	for _, name := range found.TargetNames {
		t.namedTargets = append(t.namedTargets, appliers.NamedTarget{Name: name, Feature: "webhook"})
	}
	if name := found.MetricsTargetName; name != "" {
		t.namedTargets = append(t.namedTargets, appliers.NamedTarget{Name: name, Feature: "metrics"})
	}
}

// webhookServiceOf returns the webhook Service that resource is, when it is one that
// AddWebhookService gave.
func (t *Templater) webhookServiceOf(resource *unstructured.Unstructured) (webhookService, bool) {
	if resource.GetKind() != common.KindService {
		return webhookService{}, false
	}
	namespace := resource.GetNamespace()
	if namespace == "" {
		namespace = t.managerNamespace
	}
	for _, service := range t.webhookServices {
		if service.name == resource.GetName() && service.namespace == namespace {
			return service, true
		}
	}
	return webhookService{}, false
}

// SetExtraServiceAccounts sets the ServiceAccounts that the manager does not run as. The chart
// renders them as it renders any other resource: the serviceAccount values neither name them nor
// turn them off.
func (t *Templater) SetExtraServiceAccounts(accounts []*unstructured.Unstructured) {
	t.extraServiceAccounts = accounts
}

// isManagerServiceAccount reports whether resource is the ServiceAccount that the manager runs as,
// which the serviceAccount values name, configure and turn off.
func (t *Templater) isManagerServiceAccount(resource *unstructured.Unstructured) bool {
	if resource.GetKind() != common.KindServiceAccount || slices.Contains(t.extraServiceAccounts, resource) {
		return false
	}
	if t.managerServiceAccountSet {
		return t.managerServiceAccount != "" && resource.GetName() == t.managerServiceAccount
	}
	// Not told which one it is: the ServiceAccount that Kubebuilder scaffolds for the manager.
	return resource.GetName() == common.ControlPlaneManager ||
		resource.GetName() == t.detectedPrefix+"-"+common.ControlPlaneManager
}

// SetManagerDeployment sets the Deployment that is the manager, so every step agrees with the parser
// on which one it is when config/ has more than one Deployment.
func (t *Templater) SetManagerDeployment(deployment *unstructured.Unstructured) {
	t.managerDeployment = deployment
}

// SetManagerEnvironment sets the inputs for the managerEnv helper.
func (t *Templater) SetManagerEnvironment(environment appliers.ManagerEnvironment) {
	t.managerEnv = environment
}

// IsManagerDeployment reports whether resource is the manager Deployment: the one set with
// SetManagerDeployment, or else a Deployment that looks like the manager (see
// appliers.IsManagerDeployment). Every step that treats the manager in a special way asks it.
func (t *Templater) IsManagerDeployment(resource *unstructured.Unstructured) bool {
	if resource.GetKind() != common.KindDeployment {
		return false
	}
	if t.managerDeployment != nil {
		return resource.GetName() == t.managerDeployment.GetName() &&
			resource.GetNamespace() == t.managerDeployment.GetNamespace()
	}
	return appliers.IsManagerDeployment(resource)
}

// SetManagerServiceAccount sets the name of the ServiceAccount that the manager runs as, which the
// serviceAccount values configure.
func (t *Templater) SetManagerServiceAccount(name string) {
	t.managerServiceAccount = name
	t.managerServiceAccountSet = true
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
		detectedPrefix:   detectedPrefix,
		chartName:        chartName,
		managerNamespace: managerNamespace,
		roleNamespaces:   roleNamespaces,
	}
}

// GetManagerNamespace returns the manager namespace.
func (t *Templater) GetManagerNamespace() string {
	return t.managerNamespace
}

// applyCommonSubstitutions applies the substitutions that every resource kind gets.
func (t *Templater) applyCommonSubstitutions(yamlContent string, resource *unstructured.Unstructured) string {
	// First, as the steps below read the content line by line, split on line feeds only.
	yamlContent = appliers.QuoteValuesWithYAMLLineBreaks(yamlContent)
	yamlContent = appliers.EscapeExistingTemplateSyntax(yamlContent)
	service, isWebhookService := t.webhookServiceOf(resource)
	if service.metricsPort > 0 {
		// Each endpoint has its own condition within the shared Service.
		yamlContent = "{{- if or .Values.webhook.enabled .Values.metrics.enabled }}\n" + yamlContent + "{{- end }}\n"
	} else {
		yamlContent = appliers.AddConditionalWrappers(
			yamlContent, resource, t.detectedPrefix, t.IsManagerDeployment(resource), isWebhookService)
	}
	yamlContent = appliers.SubstituteProjectNames(yamlContent, resource)
	namespace := resource.GetNamespace()
	if namespace == "" {
		namespace = t.managerNamespace
	}
	for _, service := range t.webhookServices {
		yamlContent = appliers.SubstituteWebhookServiceHost(t.detectedPrefix, t.chartName,
			service.name, service.namespace, yamlContent, resource, namespace == service.namespace)
	}
	yamlContent = appliers.SubstituteNamespace(
		t.detectedPrefix, t.chartName, t.managerNamespace, t.roleNamespaces, yamlContent, resource)
	yamlContent = appliers.SubstituteCertManagerReferences(t.detectedPrefix, t.chartName, yamlContent, resource)
	yamlContent = appliers.SubstituteResourceNamesWithPrefix(t.detectedPrefix, t.chartName, yamlContent, resource)
	yamlContent = appliers.TemplateHelmLabelValues(t.detectedPrefix, t.chartName, yamlContent)
	yamlContent = appliers.TemplateNameMatchExpressions(t.detectedPrefix, t.chartName, yamlContent, resource)
	return appliers.SubstituteRBACValues(t.detectedPrefix, t.chartName, yamlContent)
}

// RenderResourceName returns the template for metadata.name when the common substitutions
// change it. A namespace or certificate name inside the name can change even without a prefix.
func (t *Templater) RenderResourceName(resource *unstructured.Unstructured) (string, bool) {
	content, _ := yaml.Marshal(map[string]any{"metadata": map[string]string{"name": resource.GetName()}})
	for line := range strings.SplitSeq(t.applyCommonSubstitutions(string(content), resource), "\n") {
		if name, found := strings.CutPrefix(line, "  name: "); found && strings.Contains(name, "{{") {
			return name, true
		}
	}
	return "", false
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

// renderSelector writes selector as the spec.selector of a resource, applies the common
// substitutions, and returns the lines under that key without their indentation. The substitutions
// treat it as the selector of resource itself, so a copy of the Deployment selector renders as the
// Deployment renders it: its name requirement follows the chart name only when the pod label does.
func (t *Templater) renderSelector(selector any, resource *unstructured.Unstructured) []string {
	// Maps of strings and lists of strings, the only input, always marshal.
	content, _ := yaml.Marshal(map[string]any{"spec": map[string]any{"selector": selector}})
	var lines []string
	for line := range strings.SplitSeq(t.applyCommonSubstitutions(string(content), resource), "\n") {
		if item, indented := strings.CutPrefix(line, "    "); indented {
			lines = append(lines, item)
		}
	}
	return lines
}

// ApplyHelmSubstitutions applies Helm template syntax to a single resource.
func (t *Templater) ApplyHelmSubstitutions(yamlContent string, resource *unstructured.Unstructured) string {
	yamlContent = t.applyCommonSubstitutions(yamlContent, resource)
	if t.isManagerServiceAccount(resource) {
		yamlContent = appliers.TemplateServiceAccount(t.detectedPrefix, t.chartName, yamlContent)
	}
	if t.IsManagerDeployment(resource) {
		yamlContent = appliers.EnsurePodTemplateMetadata(yamlContent)
		yamlContent = appliers.TemplateDeploymentFields(
			t.detectedPrefix, t.chartName, appliers.ManagerContainerNameOf(resource), yamlContent)
		yamlContent = appliers.MakeContainerArgsConditional(yamlContent)
		yamlContent = appliers.MakeWebhookVolumeMountsConditional(yamlContent)
		yamlContent = appliers.MakeWebhookVolumesConditional(yamlContent)
		yamlContent = appliers.MakeMetricsVolumeMountsConditional(yamlContent)
		yamlContent = appliers.MakeMetricsVolumesConditional(yamlContent)
	}
	yamlContent = t.templatePorts(yamlContent, resource)
	if t.IsManagerDeployment(resource) {
		yamlContent = appliers.TemplateManagerPodValues(t.chartName, yamlContent,
			appliers.PodSelectorKeys(resource, t.podSelectors))
		yamlContent = appliers.FailOnExcludedPodName(t.detectedPrefix, t.chartName, yamlContent, resource)
	}
	if resource.GetKind() == common.KindServiceMonitor {
		yamlContent = appliers.TemplateServiceMonitor(yamlContent)
	}
	// The steps above read labels and annotations from config/, such as the
	// kubectl.kubernetes.io/default-container annotation that names the manager container.
	resourceValues, podValues := t.metadataValues(resource)
	yamlContent = appliers.TemplateMetadata(t.chartName, yamlContent, resourceValues, podValues)
	if t.IsManagerDeployment(resource) {
		yamlContent = t.managerEnv.Apply(yamlContent, appliers.ManagerContainerNameOf(resource), t.chartName)
	}
	yamlContent = appliers.CollapseBlankLineAfterIf(yamlContent)

	return yamlContent
}

// metadataValues returns the values maps that merge into the labels and annotations of the
// resource and of its pods.
func (t *Templater) metadataValues(
	resource *unstructured.Unstructured,
) (resourceValues, podValues appliers.MetadataValues) {
	switch {
	case resource.GetKind() == common.KindCRD:
		resourceValues = appliers.MetadataValues{Labels: common.ValuesCRDLabels, Annotations: common.ValuesCRDAnnotations}
	case t.isManagerServiceAccount(resource):
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesServiceAccountLabels, Annotations: common.ValuesServiceAccountAnnotations,
		}
	case resource.GetKind() == common.KindServiceMonitor:
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesPrometheusLabels, Annotations: common.ValuesPrometheusAnnotations,
		}
	case t.IsManagerDeployment(resource):
		resourceValues = appliers.MetadataValues{
			Labels: common.ValuesManagerLabels, Annotations: common.ValuesManagerAnnotations,
		}
		podValues = appliers.MetadataValues{
			Labels: common.ValuesManagerPodLabels, Annotations: common.ValuesManagerPodAnnotations,
			OmittedHelmLabels: appliers.SelectorExcludedHelmLabels(resource, t.podSelectors),
		}
	default:
		// The pods of any other workload: Kubernetes rejects a workload whose pods have a label that
		// its own selector excludes.
		if _, isWorkload, _ := unstructured.NestedFieldNoCopy(resource.Object, "spec", "template"); isWorkload {
			podValues = appliers.MetadataValues{
				OmittedHelmLabels: appliers.SelectorExcludedHelmLabels(resource, t.podSelectors),
			}
		}
	}
	return resourceValues, podValues
}

// templatePorts makes the ports of a Service, the manager Deployment or a NetworkPolicy follow the
// values. Another Deployment keeps its own ports: the values are for the manager.
func (t *Templater) templatePorts(yamlContent string, resource *unstructured.Unstructured) string {
	if service, isWebhookService := t.webhookServiceOf(resource); isWebhookService {
		return appliers.TemplateWebhookServicePorts(yamlContent, service.calledPorts, service.metricsPort)
	}
	switch {
	case resource.GetKind() == common.KindService ||
		t.IsManagerDeployment(resource) ||
		resource.GetKind() == common.KindNetworkPolicy:
		return appliers.TemplatePorts(yamlContent, resource, t.detectedPrefix, t.namedTargets...)
	}
	return yamlContent
}
