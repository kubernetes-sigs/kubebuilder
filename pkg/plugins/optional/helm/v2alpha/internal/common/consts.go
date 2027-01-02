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

// DefaultOutputDir is the default output directory for Helm charts.
const DefaultOutputDir = "dist"

// Resource kind constants
const (
	KindNamespace          = "Namespace"
	KindCertificate        = "Certificate"
	KindService            = "Service"
	KindServiceAccount     = "ServiceAccount"
	KindRole               = "Role"
	KindClusterRole        = "ClusterRole"
	KindRoleBinding        = "RoleBinding"
	KindClusterRoleBinding = "ClusterRoleBinding"
	KindServiceMonitor     = "ServiceMonitor"
	KindIssuer             = "Issuer"
	KindValidatingWebhook  = "ValidatingWebhookConfiguration"
	KindMutatingWebhook    = "MutatingWebhookConfiguration"
	KindDeployment         = "Deployment"
	KindCRD                = "CustomResourceDefinition"
	KindNetworkPolicy      = "NetworkPolicy"
)

// API versions
const (
	APIVersionCertManager = "cert-manager.io/v1"
	APIVersionMonitoring  = "monitoring.coreos.com/v1"
	APIVersionNetworking  = "networking.k8s.io/v1"
)

// YAML keys
const (
	YamlKeyAnnotations = "annotations:"
	YamlKeyLabels      = "labels:"
	YamlKeyMetadata    = "metadata:"
	YamlKeySpec        = "spec:"
	YamlKeyTemplate    = "template:"
)

// ScaffoldedMetricsServiceSuffix is the name, without the resource prefix, of the metrics Service
// that Kubebuilder scaffolds.
const ScaffoldedMetricsServiceSuffix = "controller-manager-metrics-service"

// Manager container resolution constants
const (
	DefaultContainerAnnotation  = "kubectl.kubernetes.io/default-container"
	DefaultManagerContainerName = "manager"
)

// Standard Kubernetes/Helm label keys
const (
	LabelAppName      = "app.kubernetes.io/name"
	LabelAppManagedBy = "app.kubernetes.io/managed-by"
	LabelAppInstance  = "app.kubernetes.io/instance"
	LabelHelmChart    = "helm.sh/chart"
	// LabelControlPlane selects the manager pods and its metrics Service in a scaffolded project.
	LabelControlPlane = "control-plane"
	// ControlPlaneManager is the LabelControlPlane value and the name suffix of the manager.
	ControlPlaneManager = "controller-manager"
)

// ManagerContainerName returns the container that the kubectl.kubernetes.io/default-container
// annotation of the pod template names, else "manager". kubectl reads the annotation on pods only.
func ManagerContainerName(podAnnotations map[string]string) string {
	if name := podAnnotations[DefaultContainerAnnotation]; name != "" {
		return name
	}
	return DefaultManagerContainerName
}

// ScaffoldedMetricsServiceName returns the name of the metrics Service that Kubebuilder scaffolds.
func ScaffoldedMetricsServiceName(detectedPrefix string) string {
	return detectedPrefix + "-" + ScaffoldedMetricsServiceSuffix
}
