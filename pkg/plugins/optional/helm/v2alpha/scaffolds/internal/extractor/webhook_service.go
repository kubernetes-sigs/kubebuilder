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

// Package common provides shared constants for the Helm v2-alpha plugin.
package extractor

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// FindWebhookService returns the Service that the API server calls for the webhooks of the manager,
// or nil.
//
// It is the Service that a webhook configuration, or the conversion webhook of a CRD, names in its
// clientConfig and that selects the pods of the manager, whatever its name is. When no Service does
// that, it is the Service that Kubebuilder scaffolds, or else the first one whose name ends with
// "-webhook-service".
func FindWebhookService(
	services, webhookConfigurations, crds []*unstructured.Unstructured,
	manager *unstructured.Unstructured, detectedPrefix string,
) *unstructured.Unstructured {
	scaffoldedName := common.ScaffoldedWebhookServiceName(detectedPrefix)
	called := webhookServiceReferences(webhookConfigurations, crds)
	var first *unstructured.Unstructured
	for _, service := range services {
		if len(calledPortsOf(service, called)) == 0 || !selectsPodsOf(service, manager) {
			continue
		}
		if service.GetName() == scaffoldedName {
			return service
		}
		if first == nil {
			first = service
		}
	}
	if first != nil {
		return first
	}
	for _, service := range services {
		if service.GetName() == scaffoldedName {
			return service
		}
	}
	for _, service := range services {
		if strings.HasSuffix(service.GetName(), "-webhook-service") {
			return service
		}
	}
	return nil
}

// serviceReference names a Service by its namespace and name.
type serviceReference struct {
	namespace, name string
}

// defaultWebhookServicePort is the port of the Service that the API server calls when the
// clientConfig does not set one.
const defaultWebhookServicePort = 443

// WebhookServicePorts returns the ports of service that the webhooks call, in the order they name
// them: the port of each clientConfig that names the Service, which is 443 when it sets none. It
// returns none when no webhook names the Service.
func WebhookServicePorts(
	service *unstructured.Unstructured, webhookConfigurations, crds []*unstructured.Unstructured,
) []int {
	if service == nil {
		return nil
	}
	return calledPortsOf(service, webhookServiceReferences(webhookConfigurations, crds))
}

// calledPortsOf returns the ports of service that references call. A Service without a namespace,
// as in a manifests file that sets none, is the one that a reference names in any namespace.
func calledPortsOf(service *unstructured.Unstructured, references map[serviceReference][]int) []int {
	if service.GetNamespace() != "" {
		return references[serviceReference{service.GetNamespace(), service.GetName()}]
	}
	var ports []int
	for reference, called := range references {
		if reference.name != service.GetName() {
			continue
		}
		for _, port := range called {
			if !slices.Contains(ports, port) {
				ports = append(ports, port)
			}
		}
	}
	slices.Sort(ports)
	return ports
}

// webhookServiceReferences returns the Services that the webhook configurations and the conversion
// webhooks of the CRDs name in their clientConfig, each with the ports that they call.
func webhookServiceReferences(webhookConfigurations, crds []*unstructured.Unstructured) map[serviceReference][]int {
	references := map[serviceReference][]int{}
	add := func(object map[string]any, fields ...string) {
		service, found, _ := unstructured.NestedMap(object, append(fields, "clientConfig", "service")...)
		if !found {
			return
		}
		name, _ := service["name"].(string)
		namespace, _ := service["namespace"].(string)
		if name == "" {
			return
		}
		called := defaultWebhookServicePort
		if port, isNumber := toInt(service["port"]); isNumber && port > 0 {
			called = port
		}
		reference := serviceReference{namespace, name}
		if !slices.Contains(references[reference], called) {
			references[reference] = append(references[reference], called)
		}
	}
	for _, configuration := range webhookConfigurations {
		webhooks, _, _ := unstructured.NestedSlice(configuration.Object, "webhooks")
		for _, item := range webhooks {
			if webhook, isMap := item.(map[string]any); isMap {
				add(webhook)
			}
		}
	}
	for _, crd := range crds {
		add(crd.Object, "spec", "conversion", "webhook")
	}
	return references
}

// selectsPodsOf reports whether the selector of service matches the pods of workload. A Service
// without a selector matches no pods.
func selectsPodsOf(service, workload *unstructured.Unstructured) bool {
	if workload == nil || service.GetNamespace() != workload.GetNamespace() {
		return false
	}
	selector, _, _ := unstructured.NestedNullCoercingStringMap(service.Object, "spec", "selector")
	if len(selector) == 0 {
		return false
	}
	podLabels := common.PodTemplateLabels(workload.Object)
	for key, value := range selector {
		if podValue, hasLabel := podLabels[key]; !hasLabel || podValue != value {
			return false
		}
	}
	return true
}
