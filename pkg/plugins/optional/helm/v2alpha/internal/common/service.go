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
package common

import "strings"

// scaffoldedWebhookServiceSuffix is the name, without the resource prefix, of the webhook Service
// that Kubebuilder scaffolds.
const scaffoldedWebhookServiceSuffix = "webhook-service"

// ScaffoldedWebhookServiceName returns the name of the webhook Service that Kubebuilder scaffolds.
func ScaffoldedWebhookServiceName(detectedPrefix string) string {
	if detectedPrefix == "" {
		return scaffoldedWebhookServiceSuffix
	}
	return detectedPrefix + "-" + scaffoldedWebhookServiceSuffix
}

// IsMetricsServiceName matches the bare metrics Service or a hyphen-separated suffix.
func IsMetricsServiceName(name string) bool {
	return name == "metrics-service" || strings.HasSuffix(name, "-metrics-service")
}
