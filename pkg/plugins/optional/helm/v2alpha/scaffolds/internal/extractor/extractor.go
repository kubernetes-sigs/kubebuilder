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

// Package extractor extracts metadata, features, and configuration from parsed Kubernetes resources.
//
// The extractor performs pure data extraction with no input/output operations, making it easy to test.
// It coordinates three sub-extractors:
//   - MetadataExtractor: Extracts chart name, prefix, namespace, and manager version
//   - FeaturesExtractor: Detects enabled features (CRDs, webhooks, metrics, Prometheus, cert-manager, RBAC)
//   - DeploymentExtractor: Extracts deployment configuration for values.yaml
//
// The extractor avoids circular dependencies by using its own ResourceSet type instead of
// importing the kustomize package's ParsedResources type.
package extractor

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Extractor orchestrates metadata extraction, feature detection, and deployment config extraction.
type Extractor struct {
	metadataExtractor   *MetadataExtractor
	featuresExtractor   *FeaturesExtractor
	deploymentExtractor *DeploymentExtractor
}

// NewExtractor creates a new extractor with all sub-extractors.
func NewExtractor() *Extractor {
	return &Extractor{
		metadataExtractor:   &MetadataExtractor{},
		featuresExtractor:   &FeaturesExtractor{},
		deploymentExtractor: &DeploymentExtractor{},
	}
}

// Extraction contains all extracted information from parsed resources.
// It includes chart metadata, detected features, and manager configuration for values.yaml.
type Extraction struct {
	Metadata ChartMetadata
	Features FeatureSet
	Values   ValuesConfig
}

// ResourceSet contains all parsed resources needed for analysis.
// This avoids importing the kustomize package and creating a circular dependency.
type ResourceSet struct {
	Namespace                 *unstructured.Unstructured
	Deployment                *unstructured.Unstructured
	Services                  []*unstructured.Unstructured
	CustomResourceDefinitions []*unstructured.Unstructured
	ServiceAccount            *unstructured.Unstructured
	Roles                     []*unstructured.Unstructured
	ClusterRoles              []*unstructured.Unstructured
	RoleBindings              []*unstructured.Unstructured
	ClusterRoleBindings       []*unstructured.Unstructured
	WebhookConfigurations     []*unstructured.Unstructured
	Certificates              []*unstructured.Unstructured
	Issuer                    *unstructured.Unstructured
	ServiceMonitors           []*unstructured.Unstructured
	NetworkPolicies           []*unstructured.Unstructured
	Other                     []*unstructured.Unstructured
}

// Extract performs complete extraction of parsed resources.
// It extracts metadata first, then detects features, and finally extracts deployment configuration.
// projectName is the configured project name which becomes the chart name.
func (e *Extractor) Extract(resources *ResourceSet, projectName string) (*Extraction, error) {
	metadata := e.metadataExtractor.ExtractMetadata(resources, projectName)
	positionalArgs := normalizeManagerArgs(resources.Deployment)
	features := e.featuresExtractor.DetectFeatures(resources, metadata.DetectedPrefix, metadata.ManagerNamespace)
	values, err := e.deploymentExtractor.ExtractDeploymentConfig(resources.Deployment)
	if err != nil {
		return nil, err
	}
	for _, arg := range positionalArgs {
		values.Manager.Args = append(values.Manager.Args, arg)
	}
	if !features.HasMetrics && values.MetricsPort > 0 {
		features.MetricsPort = values.MetricsPort
	}

	if resources.Deployment != nil {
		e.deploymentExtractor.RemoveExtractedFields(resources.Deployment)
	}

	// The chart renders these two values with tpl, so their pod selectors follow nameOverride and
	// the release namespace.
	selectors := selectorTemplates{
		detectedPrefix: metadata.DetectedPrefix, chartName: projectName, managerNamespace: metadata.ManagerNamespace,
	}
	if values.Manager.Affinity != nil {
		values.Manager.Affinity, _ = selectors.apply(values.Manager.Affinity).(map[string]any)
	}
	if values.Manager.TopologySpreadConstraints != nil {
		values.Manager.TopologySpreadConstraints, _ = selectors.apply(values.Manager.TopologySpreadConstraints).([]any)
	}

	return &Extraction{
		Metadata: metadata,
		Features: features,
		Values:   values,
	}, nil
}
