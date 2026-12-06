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
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// metricsBindAddressFlag is the flag of the manager that sets the address of the metrics endpoint.
const metricsBindAddressFlag = "--metrics-bind-address="

// FindMetricsService returns the Service that exposes the metrics of the manager, or nil.
//
// Among Services that select the manager pods and target the --metrics-bind-address port,
// prefer the scaffolded Service, then the first match. If none match, fall back to the
// scaffolded name, then to the first name ending in "-metrics-service".
func FindMetricsService(
	services []*unstructured.Unstructured, manager *unstructured.Unstructured, detectedPrefix string,
) *unstructured.Unstructured {
	scaffoldedName := common.ScaffoldedMetricsServiceName(detectedPrefix)
	metricsPort := managerMetricsPort(manager)
	var firstMatch *unstructured.Unstructured
	for _, service := range services {
		if !servesMetricsOf(service, manager, metricsPort) {
			continue
		}
		if service.GetName() == scaffoldedName {
			return service
		}
		if firstMatch == nil {
			firstMatch = service
		}
	}
	if firstMatch != nil {
		return firstMatch
	}

	for _, service := range services {
		if service.GetName() == scaffoldedName {
			return service
		}
	}
	for _, service := range services {
		if strings.HasSuffix(service.GetName(), "-metrics-service") {
			return service
		}
	}
	return nil
}

// servesMetricsOf reports whether service selects the pods of manager and has a port that sends
// traffic to the metrics port of the manager.
func servesMetricsOf(service, manager *unstructured.Unstructured, metricsPort int) bool {
	if metricsPort == 0 || service.GetNamespace() != manager.GetNamespace() {
		return false
	}
	selector, _, _ := unstructured.NestedStringMap(service.Object, "spec", "selector")
	podLabels, _, _ := unstructured.NestedStringMap(manager.Object, "spec", "template", "metadata", "labels")
	if len(selector) == 0 {
		return false
	}
	for key, value := range selector {
		if podValue, hasLabel := podLabels[key]; !hasLabel || podValue != value {
			return false
		}
	}

	ports, _, _ := unstructured.NestedFieldNoCopy(service.Object, "spec", "ports")
	portsList, _ := ports.([]any)
	for _, item := range portsList {
		port, isMap := item.(map[string]any)
		if !isMap {
			continue
		}
		// A Service without a targetPort sends traffic to the port it exposes.
		target, hasTarget := port["targetPort"]
		if !hasTarget {
			target = port["port"]
		}
		if number, isNumber := toInt(target); isNumber && number == metricsPort {
			return true
		}
	}
	return false
}

// managerMetricsPort returns the port of the --metrics-bind-address flag of the manager container.
// It is 0 without the manager or the flag, and for the address "0", which turns the metrics off.
func managerMetricsPort(manager *unstructured.Unstructured) int {
	if manager == nil {
		return 0
	}
	args, _ := findManagerContainer(manager, extractDeploymentSpec(manager))["args"].([]any)
	for _, arg := range args {
		if flag, isString := arg.(string); isString && strings.HasPrefix(flag, metricsBindAddressFlag) {
			return ExtractPortFromArg(flag)
		}
	}
	return 0
}
