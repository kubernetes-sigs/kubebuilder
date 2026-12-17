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

package extractor

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// WebhookService is a Service that the API server calls for the webhooks of the manager.
type WebhookService struct {
	Service *unstructured.Unstructured
	// CalledPorts are the ports of the Service that the webhooks call, in the order they name them:
	// the port of each clientConfig that names the Service, which is 443 when it sets none. There
	// are none when the Service is found by its name.
	CalledPorts []int
}

// FindWebhookServices returns the Services that the API server calls for the webhooks of the manager.
//
// They are the Services that a webhook configuration, or the conversion webhook of a CRD, names in
// its clientConfig and that select the pods of the manager, whatever their names are. The one that
// Kubebuilder scaffolds comes first. When no Service does that, it is the Service of the manager
// that Kubebuilder scaffolds, or else the first one whose name ends with "-webhook-service". A
// Service of other pods is never one of them.
//
// managerNamespace is the namespace of a Service, or of the manager, that sets none.
func FindWebhookServices(
	services, webhookConfigurations, crds []*unstructured.Unstructured,
	manager *unstructured.Unstructured, detectedPrefix, managerNamespace string,
) []WebhookService {
	scaffoldedName := common.ScaffoldedWebhookServiceName(detectedPrefix)
	references := webhookServiceReferences(webhookConfigurations, crds)
	var found []WebhookService
	for _, service := range services {
		// A reference names the Service only in the namespace of the Service: one with the same name
		// in another namespace is another Service.
		called := references[serviceReference{namespaceOf(service, managerNamespace), service.GetName()}]
		if len(called) == 0 || !selectsPodsOf(service, manager, managerNamespace) {
			continue
		}
		webhookService := WebhookService{Service: service, CalledPorts: called}
		if service.GetName() == scaffoldedName {
			found = slices.Insert(found, 0, webhookService)
		} else {
			found = append(found, webhookService)
		}
	}
	if len(found) > 0 {
		return found
	}
	// Without a manager, no Service can be told from one of other pods.
	for _, hasName := range []func(name string) bool{
		func(name string) bool { return name == scaffoldedName },
		func(name string) bool { return strings.HasSuffix(name, "-webhook-service") },
	} {
		for _, service := range services {
			if hasName(service.GetName()) && (manager == nil || selectsPodsOf(service, manager, managerNamespace)) {
				return []WebhookService{{Service: service}}
			}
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

// namespaceOf returns the namespace of object. An object without one, as in a manifests file that
// sets none, is installed with the manager, so it is in managerNamespace.
func namespaceOf(object *unstructured.Unstructured, managerNamespace string) string {
	if namespace := object.GetNamespace(); namespace != "" {
		return namespace
	}
	return managerNamespace
}

// webhookServiceReferences returns the Services that the webhook configurations and the conversion
// webhooks of the CRDs name in their clientConfig, each with the ports that they call.
func webhookServiceReferences(webhookConfigurations, crds []*unstructured.Unstructured) map[serviceReference][]int {
	references := map[serviceReference][]int{}
	// Read without a copy: a copy fails for a number that is not an int64 or a float64, which is what
	// the parser of the manifests gives for a port or a timeoutSeconds.
	add := func(object map[string]any, fields ...string) {
		field, _, _ := unstructured.NestedFieldNoCopy(object, append(fields, "clientConfig", "service")...)
		service, isMap := field.(map[string]any)
		if !isMap {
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
		field, _, _ := unstructured.NestedFieldNoCopy(configuration.Object, "webhooks")
		webhooks, _ := field.([]any)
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
// without a selector matches no pods, and neither does one in another namespace.
func selectsPodsOf(service, workload *unstructured.Unstructured, managerNamespace string) bool {
	if workload == nil || namespaceOf(service, managerNamespace) != namespaceOf(workload, managerNamespace) {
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
