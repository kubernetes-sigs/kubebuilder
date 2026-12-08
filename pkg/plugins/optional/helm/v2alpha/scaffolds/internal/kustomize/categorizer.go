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

package kustomize

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// ResourceCategorizer groups Kubernetes resources by their logical function, matching the config/
// directory structure used by kubebuilder. The groups are: crd, rbac, manager, metrics, webhook,
// cert-manager, prometheus, network-policy, and extras.
//
// This categorization determines how resources are organized in the final Helm chart templates.
type ResourceCategorizer struct {
	resources *ParsedResources
	// webhookService is the webhook Service of the manager, when SetWebhookService gave one.
	webhookService *unstructured.Unstructured
}

// SetWebhookService sets the webhook Service of the manager. Only that Service goes to the webhook
// group, whatever its name is.
func (c *ResourceCategorizer) SetWebhookService(service *unstructured.Unstructured) {
	c.webhookService = service
}

// NewResourceCategorizer creates a new resource categorizer.
func NewResourceCategorizer(resources *ParsedResources) *ResourceCategorizer {
	return &ResourceCategorizer{
		resources: resources,
	}
}

// CategorizeByFunction groups resources by their logical function matching config/ directory structure.
func (c *ResourceCategorizer) CategorizeByFunction() map[string][]*unstructured.Unstructured {
	groups := make(map[string][]*unstructured.Unstructured)

	if len(c.resources.CustomResourceDefinitions) > 0 {
		groups["crd"] = c.resources.CustomResourceDefinitions
	}

	rbacResources := c.collectRBACResources()
	if len(rbacResources) > 0 {
		groups["rbac"] = rbacResources
	}

	if c.resources.Deployment != nil {
		groups["manager"] = []*unstructured.Unstructured{c.resources.Deployment}
	}

	metricsResources := c.collectMetricsResources()
	if len(metricsResources) > 0 {
		groups["metrics"] = metricsResources
	}

	webhookResources := c.collectWebhookResources()
	if len(webhookResources) > 0 {
		groups["webhook"] = webhookResources
	}

	certManagerResources := c.collectCertManagerResources()
	if len(certManagerResources) > 0 {
		groups["cert-manager"] = certManagerResources
	}

	prometheusResources := c.collectPrometheusResources()
	if len(prometheusResources) > 0 {
		groups["prometheus"] = prometheusResources
	}

	networkPolicyResources := c.collectNetworkPolicyResources()
	if len(networkPolicyResources) > 0 {
		groups["network-policy"] = networkPolicyResources
	}

	extrasResources := c.collectExtrasResources()
	if len(extrasResources) > 0 {
		groups["extras"] = extrasResources
	}

	return groups
}

func (c *ResourceCategorizer) collectRBACResources() []*unstructured.Unstructured {
	var rbacResources []*unstructured.Unstructured

	if c.resources.ServiceAccount != nil {
		rbacResources = append(rbacResources, c.resources.ServiceAccount)
	}
	rbacResources = append(rbacResources, c.resources.ExtraServiceAccounts...)

	rbacResources = append(rbacResources, c.resources.Roles...)
	rbacResources = append(rbacResources, c.resources.ClusterRoles...)
	rbacResources = append(rbacResources, c.resources.RoleBindings...)
	rbacResources = append(rbacResources, c.resources.ClusterRoleBindings...)

	return rbacResources
}

func (c *ResourceCategorizer) collectWebhookResources() []*unstructured.Unstructured {
	var webhookResources []*unstructured.Unstructured

	webhookResources = append(webhookResources, c.resources.WebhookConfigurations...)

	for _, service := range c.resources.Services {
		if c.isWebhookService(service) {
			webhookResources = append(webhookResources, service)
		}
	}

	return webhookResources
}

// collectCertManagerResources gathers cert-manager related resources.
func (c *ResourceCategorizer) collectCertManagerResources() []*unstructured.Unstructured {
	var certManagerResources []*unstructured.Unstructured

	if c.resources.Issuer != nil {
		certManagerResources = append(certManagerResources, c.resources.Issuer)
	}

	certManagerResources = append(certManagerResources, c.resources.Certificates...)

	return certManagerResources
}

func (c *ResourceCategorizer) collectMetricsResources() []*unstructured.Unstructured {
	var metricsResources []*unstructured.Unstructured

	for _, service := range c.resources.Services {
		if c.isMetricsService(service) {
			metricsResources = append(metricsResources, service)
		}
	}

	return metricsResources
}

// collectPrometheusResources gathers prometheus related resources.
func (c *ResourceCategorizer) collectPrometheusResources() []*unstructured.Unstructured {
	return c.resources.ServiceMonitors
}

// collectNetworkPolicyResources gathers network policy related resources.
func (c *ResourceCategorizer) collectNetworkPolicyResources() []*unstructured.Unstructured {
	return c.resources.NetworkPolicies
}

// isWebhookService determines if a service is the webhook Service of the manager: the one that
// SetWebhookService gave, or else one whose name ends with the "webhook-service" suffix.
// Suffix matching avoids false positives when project names contain "webhook".
func (c *ResourceCategorizer) isWebhookService(service *unstructured.Unstructured) bool {
	if service.GetKind() != common.KindService {
		return false
	}
	if c.webhookService != nil {
		return service == c.webhookService
	}
	serviceName := service.GetName()
	return strings.HasSuffix(serviceName, "webhook-service")
}

// isMetricsService determines if a service is metrics-related.
// It verifies the KIND is "Service" and name ends with "metrics-service" suffix.
// Suffix matching avoids false positives when project names contain "metrics".
func (c *ResourceCategorizer) isMetricsService(service *unstructured.Unstructured) bool {
	if service.GetKind() != common.KindService {
		return false
	}
	// One Service goes to one group: the webhook Service is not a metrics Service, whatever its name is.
	if c.webhookService != nil && service == c.webhookService {
		return false
	}
	serviceName := service.GetName()
	return strings.HasSuffix(serviceName, "metrics-service")
}

// collectExtrasResources gathers uncategorized resources that don't fit standard categories.
func (c *ResourceCategorizer) collectExtrasResources() []*unstructured.Unstructured {
	var extrasResources []*unstructured.Unstructured

	extrasResources = append(extrasResources, c.resources.ExtraDeployments...)

	for _, service := range c.resources.Services {
		if !c.isWebhookService(service) && !c.isMetricsService(service) {
			extrasResources = append(extrasResources, service)
		}
	}

	extrasResources = append(extrasResources, c.resources.Other...)

	return extrasResources
}
