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
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
)

// ParsedResources holds Kubernetes resources organized by type for Helm chart generation.
type ParsedResources struct {
	// Core Kubernetes resources
	Namespace        *unstructured.Unstructured
	Deployment       *unstructured.Unstructured
	ExtraDeployments []*unstructured.Unstructured
	Services         []*unstructured.Unstructured

	// RBAC resources
	ServiceAccount *unstructured.Unstructured
	// ExtraServiceAccounts are the ServiceAccounts that the manager does not run as. The chart
	// renders them as config/ has them.
	ExtraServiceAccounts []*unstructured.Unstructured
	Roles                []*unstructured.Unstructured
	ClusterRoles         []*unstructured.Unstructured
	RoleBindings         []*unstructured.Unstructured
	ClusterRoleBindings  []*unstructured.Unstructured

	// CRD and API resources
	CustomResourceDefinitions []*unstructured.Unstructured
	WebhookConfigurations     []*unstructured.Unstructured
	CustomResources           []*unstructured.Unstructured

	// Cert-manager resources
	Certificates []*unstructured.Unstructured
	Issuer       *unstructured.Unstructured

	// Monitoring resources
	ServiceMonitors []*unstructured.Unstructured
	// Only the fallback metrics Service selects labels that Helm adds to the manager pods.
	metricsServiceHelmLabels []string

	// Network policy resources
	NetworkPolicies []*unstructured.Unstructured

	// Other resources not fitting above categories
	Other []*unstructured.Unstructured
}

// Parser parses kustomize output and extracts resources by type.
type Parser struct {
	filePath string
}

// NewParser creates a new parser for the given kustomize output file.
func NewParser(filePath string) *Parser {
	return &Parser{filePath: filePath}
}

// Parse reads and parses the kustomize output file into organized resource groups.
func (p *Parser) Parse() (*ParsedResources, error) {
	file, err := os.Open(p.filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open file %s: %w", p.filePath, err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Warn("Failed to close file", "path", p.filePath, "error", err)
		}
	}()

	return p.ParseFromReader(file)
}

// ParseFromReader parses multi-document YAML from a reader and categorizes resources by type.
func (p *Parser) ParseFromReader(reader io.Reader) (*ParsedResources, error) {
	decoder := yaml.NewDecoder(reader)
	var deployments []*unstructured.Unstructured
	resources := &ParsedResources{
		CustomResourceDefinitions: make([]*unstructured.Unstructured, 0),
		Roles:                     make([]*unstructured.Unstructured, 0),
		ClusterRoles:              make([]*unstructured.Unstructured, 0),
		RoleBindings:              make([]*unstructured.Unstructured, 0),
		ClusterRoleBindings:       make([]*unstructured.Unstructured, 0),
		Services:                  make([]*unstructured.Unstructured, 0),
		Certificates:              make([]*unstructured.Unstructured, 0),
		WebhookConfigurations:     make([]*unstructured.Unstructured, 0),
		ServiceMonitors:           make([]*unstructured.Unstructured, 0),
		NetworkPolicies:           make([]*unstructured.Unstructured, 0),
		CustomResources:           make([]*unstructured.Unstructured, 0),
		Other:                     make([]*unstructured.Unstructured, 0),
	}

	for {
		var doc map[string]any
		err := decoder.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to decode YAML document: %w", err)
		}

		if doc == nil {
			continue
		}

		obj := &unstructured.Unstructured{Object: doc}
		if err := validateMetadata(obj); err != nil {
			return nil, err
		}
		if obj.GetKind() == "Deployment" {
			deployments = append(deployments, obj)
		} else {
			p.categorizeResource(obj, resources)
		}
	}

	p.identifyCustomResources(resources)

	resources.Deployment = extractor.FindManagerDeployment(deployments)
	resources.ServiceAccount = managerServiceAccount(resources.ExtraServiceAccounts, resources.Deployment)
	resources.ExtraServiceAccounts = slices.DeleteFunc(resources.ExtraServiceAccounts,
		func(account *unstructured.Unstructured) bool { return account == resources.ServiceAccount })
	for _, d := range deployments {
		if d != resources.Deployment {
			resources.ExtraDeployments = append(resources.ExtraDeployments, d)
		}
	}

	return resources, nil
}

// managerServiceAccount returns the ServiceAccount in accounts that the manager runs as: the one
// that the pod spec of deployment names, or else, when the pod spec names none, the only one or the
// one that Kubebuilder scaffolds for the manager. It returns nil when none of them is.
func managerServiceAccount(accounts []*unstructured.Unstructured, deployment *unstructured.Unstructured,
) *unstructured.Unstructured {
	var podSpecName, namespace string
	if deployment != nil {
		namespace = deployment.GetNamespace()
		// serviceAccount is the deprecated name of the serviceAccountName field.
		for _, field := range []string{"serviceAccountName", "serviceAccount"} {
			if podSpecName == "" {
				podSpecName, _, _ = unstructured.NestedString(deployment.Object, specField, "template", specField, field)
			}
		}
	}
	// With no name in the pod spec, the only ServiceAccount is the one the chart gives the manager.
	if podSpecName == "" && len(accounts) == 1 {
		return accounts[0]
	}
	isScaffoldedName := func(name string) bool {
		return name == "controller-manager" || strings.HasSuffix(name, "-controller-manager")
	}
	for _, matches := range []func(string) bool{
		func(name string) bool { return podSpecName != "" && name == podSpecName },
		func(name string) bool { return podSpecName == "" && isScaffoldedName(name) },
	} {
		for _, account := range accounts {
			sameNamespace := namespace == "" || account.GetNamespace() == "" || account.GetNamespace() == namespace
			if matches(account.GetName()) && sameNamespace {
				return account
			}
		}
	}
	return nil
}

// metadataPaths are the fields of a resource that hold labels and annotations the chart renders
// through its helpers: its own metadata, its pod template, and the job and pod templates of a CronJob.
var metadataPaths = [][]string{
	{metadataField},
	{specField, "template", metadataField},
	{specField, "jobTemplate", metadataField},
	{specField, "jobTemplate", specField, "template", metadataField},
}

// The fields that hold the metadata and the spec of a resource.
const (
	metadataField = "metadata"
	specField     = "spec"
)

// validateMetadata returns an error when a label or annotation of obj, or of its pod template, is one
// that Kubernetes does not accept: a value that is not a string, such as a number without quotes, or
// a key with Helm template text. kustomize writes neither, but a manifests file written by hand may.
// The chart cannot merge the values into such a map, so the generation stops and says what to fix.
func validateMetadata(obj *unstructured.Unstructured) error {
	for _, metadata := range metadataPaths {
		for _, field := range []string{"labels", "annotations"} {
			entries, _, _ := unstructured.NestedFieldNoCopy(obj.Object, append(slices.Clone(metadata), field)...)
			entriesMap, _ := entries.(map[string]any)
			for _, key := range slices.Sorted(maps.Keys(entriesMap)) {
				where := fmt.Sprintf("%s %s has the %s entry %q", obj.GetKind(), obj.GetName(), field, key)
				if strings.Contains(key, "{{") || strings.Contains(key, "}}") {
					return fmt.Errorf("%s, whose key has Helm template text. Kubernetes does not accept it as a "+
						"label or annotation key. Remove the template text from the key", where)
				}
				value := entriesMap[key]
				if _, isString := value.(string); !isString && value != nil {
					return fmt.Errorf("%s set to %v, which is not a string. Kubernetes accepts only strings as "+
						"label and annotation values. Quote the value", where, value)
				}
			}
		}
	}
	return nil
}

// categorizeResource sorts a Kubernetes resource into the appropriate category based on kind and API version.
func (p *Parser) categorizeResource(obj *unstructured.Unstructured, resources *ParsedResources) {
	kind := obj.GetKind()
	apiVersion := obj.GetAPIVersion()

	switch {
	case kind == "Namespace":
		resources.Namespace = obj
	case kind == "CustomResourceDefinition":
		resources.CustomResourceDefinitions = append(resources.CustomResourceDefinitions, obj)
	case kind == "ServiceAccount":
		resources.ExtraServiceAccounts = append(resources.ExtraServiceAccounts, obj)
	case kind == "Role":
		resources.Roles = append(resources.Roles, obj)
	case kind == "ClusterRole":
		resources.ClusterRoles = append(resources.ClusterRoles, obj)
	case kind == "RoleBinding":
		resources.RoleBindings = append(resources.RoleBindings, obj)
	case kind == "ClusterRoleBinding":
		resources.ClusterRoleBindings = append(resources.ClusterRoleBindings, obj)
	case kind == "Service":
		resources.Services = append(resources.Services, obj)
	case kind == "Certificate" && apiVersion == "cert-manager.io/v1":
		resources.Certificates = append(resources.Certificates, obj)
	case kind == "Issuer" && apiVersion == "cert-manager.io/v1":
		resources.Issuer = obj
	case kind == "ValidatingWebhookConfiguration" || kind == "MutatingWebhookConfiguration":
		resources.WebhookConfigurations = append(resources.WebhookConfigurations, obj)
	case kind == "ServiceMonitor" && apiVersion == "monitoring.coreos.com/v1":
		resources.ServiceMonitors = append(resources.ServiceMonitors, obj)
	case kind == "NetworkPolicy" && apiVersion == "networking.k8s.io/v1":
		resources.NetworkPolicies = append(resources.NetworkPolicies, obj)
	default:
		resources.Other = append(resources.Other, obj)
	}
}

// identifyCustomResources moves resources from Other to CustomResources if they are instances of project CRDs.
func (p *Parser) identifyCustomResources(resources *ParsedResources) {
	crdAPIGroups := make(map[string]bool)
	for _, crd := range resources.CustomResourceDefinitions {
		group, found, err := unstructured.NestedString(crd.Object, "spec", "group")
		if found && err == nil && group != "" {
			crdAPIGroups[group] = true
		}
	}

	// If no CRDs found, nothing to do
	if len(crdAPIGroups) == 0 {
		return
	}

	var remainingOther []*unstructured.Unstructured
	for _, resource := range resources.Other {
		if resource == nil {
			continue
		}
		apiGroup := extractAPIGroup(resource.GetAPIVersion())
		if crdAPIGroups[apiGroup] {
			resources.CustomResources = append(resources.CustomResources, resource)
		} else {
			remainingOther = append(remainingOther, resource)
		}
	}

	resources.Other = remainingOther
}

// GetIgnoredCustomResources returns the list of Custom Resource instances that will be ignored.
func (pr *ParsedResources) GetIgnoredCustomResources() []*unstructured.Unstructured {
	return pr.CustomResources
}

// extractAPIGroup extracts the group from an apiVersion string
// Examples: "batch.tutorial.kubebuilder.io/v1" -> "batch.tutorial.kubebuilder.io"
//
//	"apps/v1" -> "apps"
//	"v1" -> "" (core API group)
func extractAPIGroup(apiVersion string) string {
	parts := strings.Split(apiVersion, "/")
	if len(parts) == 2 {
		return parts[0]
	}
	return ""
}
