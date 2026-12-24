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

package templates

import (
	"bytes"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
)

var _ machinery.Template = &HelmValues{}

// HelmValues scaffolds values.yaml with comprehensive configuration extracted from kustomize resources.
type HelmValues struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin

	// Extraction contains all extracted information from parsed resources
	Extraction *extractor.Extraction
	// OutputDir specifies the output directory for the chart
	OutputDir string
	// Force if true allows overwriting the scaffolded file
	Force bool
}

// SetTemplateDefaults implements machinery.Template
func (f *HelmValues) SetTemplateDefaults() error {
	if f.Path == "" {
		outputDir := f.OutputDir
		if outputDir == "" {
			outputDir = common.DefaultOutputDir
		}
		f.Path = filepath.Join(outputDir, "chart", "values.yaml")
	}

	// The scaffolding engine reads the body as a Go template. A value from config/ may have {{, so
	// every {{ is written as text.
	values, err := f.generateValues()
	if err != nil {
		return err
	}
	f.TemplateBody = strings.ReplaceAll(values, "{{", `{{ "{{" }}`)

	f.IfExistsAction = machinery.SkipFile
	if f.Force {
		f.IfExistsAction = machinery.OverwriteFile
	}

	return nil
}

// generateValues creates values.yaml using string buffer approach
func (f *HelmValues) generateValues() (string, error) {
	var buf bytes.Buffer

	// Header comments
	buf.WriteString(`## String to partially override chart.fullname template (will maintain the release name)
## Note: the chart cuts the value to 63 characters, the limit of a label value. Keep it short.
##
# nameOverride: ""

## String to fully override chart.fullname template
## Note: the chart cuts the value to 63 characters, the limit of some names, such as a Service name.
##
# fullnameOverride: ""

## Configure the controller manager deployment
##
manager:
  ## Set to false to skip manager installation
  ##
  enabled: true

`)

	// Replicas
	replicas := 1
	if f.Extraction != nil && f.Extraction.Values.Manager.Replicas != nil {
		// Use extracted value (supports scale-to-zero: replicas can be 0)
		replicas = *f.Extraction.Values.Manager.Replicas
	}
	fmt.Fprintf(&buf, "  replicas: %d\n\n", replicas)

	// Image configuration
	f.addImageSection(&buf)

	// Deployment configuration
	if err := f.addDeploymentConfig(&buf); err != nil {
		return "", err
	}

	// RBAC configuration
	f.addRBACSection(&buf)

	// ServiceAccount configuration
	f.addServiceAccountSection(&buf)

	// CRD configuration
	if f.Extraction != nil && f.Extraction.Features.HasCRDs {
		buf.WriteString(`## Custom Resource Definitions
##
crd:
  # Install CRDs with the chart
  enabled: true
  # Keep CRDs when uninstalling
  keep: true

  ## Custom CRD annotations
  ## Note: a value for helm.sh/resource-policy replaces the one that keep sets
  ##
  # annotations: {}

  ## Custom CRD labels
  ##
  # labels: {}

`)
	}

	// Metrics configuration (always present, enabled based on detected metrics artifacts)
	f.addMetricsSection(&buf)

	// Cert-manager configuration (always present)
	// IMPORTANT: Webhooks REQUIRE cert-manager for TLS certificates.
	// HasWebhooks = true means cert-manager MUST be enabled.
	// Also enabled when cert-manager resources exist (e.g., for metrics TLS without webhooks).
	if f.Extraction != nil && (f.Extraction.Features.HasWebhooks || f.Extraction.Features.HasCertManager) {
		buf.WriteString(`## Cert-manager integration for TLS certificates.
## Required for webhook certificates and metrics endpoint certificates.
##
certManager:
  enabled: true

`)
	} else {
		buf.WriteString(`## Cert-manager integration for TLS certificates.
## Required for webhook certificates and metrics endpoint certificates.
##
certManager:
  enabled: false

`)
	}

	// Webhook configuration (always present so templates can reference webhook.enabled)
	f.addWebhookSection(&buf)

	// Prometheus configuration (always present, enabled when the kustomize output provides a ServiceMonitor)
	prometheusEnabled := f.Extraction != nil && f.Extraction.Features.HasPrometheus

	buf.WriteString(`## Prometheus ServiceMonitor for metrics scraping.
## Requires prometheus-operator to be installed in the cluster and metrics.enabled set to true.
##
prometheus:
`)
	fmt.Fprintf(&buf, "  enabled: %t\n\n", prometheusEnabled)
	buf.WriteString(`  ## Custom ServiceMonitor labels
  ##
  # labels: {}

  ## Custom ServiceMonitor annotations
  ##
  # annotations: {}

`)

	// NetworkPolicy configuration (always present, enabled when the kustomize output provides a NetworkPolicy)
	networkPolicyEnabled := f.Extraction != nil && f.Extraction.Features.HasNetworkPolicy

	buf.WriteString(`## Network policies for controlling traffic flow.
## Enable to restrict ingress to the controller manager.
##
networkPolicy:
`)
	fmt.Fprintf(&buf, "  enabled: %t\n\n", networkPolicyEnabled)

	return buf.String(), nil
}

// addImageSection adds the image configuration
func (f *HelmValues) addImageSection(buf *bytes.Buffer) {
	repo := "controller"
	tag := ""
	pullPolicy := "IfNotPresent"

	if f.Extraction != nil {
		if f.Extraction.Values.Manager.Image.Repository != "" {
			repo = f.Extraction.Values.Manager.Image.Repository
		}
		if f.Extraction.Values.Manager.Image.Tag != "" && f.Extraction.Values.Manager.Image.Tag != "latest" {
			tag = f.Extraction.Values.Manager.Image.Tag
		}
		if f.Extraction.Values.Manager.Image.PullPolicy != "" {
			pullPolicy = f.Extraction.Values.Manager.Image.PullPolicy
		}
	}

	buf.WriteString("  image:\n")
	fmt.Fprintf(buf, "    repository: %s\n", repo)
	buf.WriteString("    ## Image tag (defaults to Chart.appVersion if not set)\n")
	buf.WriteString("    ##\n")
	if tag == "" {
		buf.WriteString("    # tag: \"\"\n")
	} else {
		fmt.Fprintf(buf, "    tag: %q\n", tag)
	}
	fmt.Fprintf(buf, "    pullPolicy: %s\n\n", pullPolicy)
}

// addDeploymentConfig adds extracted deployment configuration
func (f *HelmValues) addDeploymentConfig(buf *bytes.Buffer) error {
	// Args
	f.addArgsSection(buf)

	// Health probe bind address (always present, empty when the manager does not set the flag)
	f.addHealthProbeSection(buf)

	// Environment variables
	if err := f.addEnvSection(buf); err != nil {
		return err
	}

	buf.WriteString(`  ## Import all keys from ConfigMaps and Secrets. This list replaces the manager's envFrom.
  ## Omit it to use the project's imports, or set it to [] to clear them.
  ##
  # envFrom:
  #   - configMapRef:
  #       name: settings

`)

	// Image pull secrets
	f.addImagePullSecretsSection(buf)

	// Pod security context
	f.addPodSecurityContextSection(buf)

	// Container security context
	f.addSecurityContextSection(buf)

	// Resources
	f.addResourcesSection(buf)

	// Affinity
	f.addAffinitySection(buf)

	// Node selector
	f.addNodeSelectorSection(buf)

	// Tolerations
	f.addTolerationsSection(buf)

	// Strategy
	f.addStrategySection(buf)

	// Priority class name
	f.addPriorityClassNameSection(buf)

	// Topology spread constraints
	f.addTopologySpreadConstraintsSection(buf)

	// Termination grace period
	f.addTerminationGracePeriodSection(buf)

	// Custom labels and annotations
	f.addCustomLabelsAnnotationsSection(buf)

	// Extra volumes and volume mounts
	f.addExtraVolumesSection(buf)
	return nil
}

// addArgsSection adds the args configuration
func (f *HelmValues) addArgsSection(buf *bytes.Buffer) {
	if f.Extraction != nil && len(f.Extraction.Values.Manager.Args) > 0 {
		buf.WriteString("  ## Arguments\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  args:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.Args, "args")
		buf.WriteString("\n")
	}
}

// addEnvSection shows the manager defaults by name.
func (f *HelmValues) addEnvSection(buf *bytes.Buffer) error {
	buf.WriteString(`  ## Use --set manager.env.LOG_LEVEL=debug to add or override a variable.
  ## Set a string or a Kubernetes valueFrom source. Use null to remove a variable.
  ##
`)
	if f.Extraction == nil || len(f.Extraction.Values.Manager.Env) == 0 {
		buf.WriteString(`  # env:
  #   LOG_LEVEL: info
  #   TOKEN:
  #     secretKeyRef:
  #       name: credentials
  #       key: token

`)
		return nil
	}
	env, err := managerEnvNode(f.Extraction.Values.Manager.Env)
	if err != nil {
		return err
	}
	var content bytes.Buffer
	encoder := yamlv3.NewEncoder(&content)
	encoder.SetIndent(2)
	if err := encoder.Encode(env); err != nil {
		return fmt.Errorf("encode manager.env: %w", err)
	}
	buf.WriteString("  env:\n")
	f.indentYAML(buf, content.Bytes())
	buf.WriteString("\n")
	return nil
}

// managerEnvNode matches Helm's string key order, including VAR_10 before VAR_2.
// Quote strings before encoding so indentation preserves tabs and blank lines.
func managerEnvNode(value any) (*yamlv3.Node, error) {
	var node yamlv3.Node
	switch v := value.(type) {
	case string:
		node = yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Style: yamlv3.DoubleQuotedStyle, Value: v}
	case map[string]any:
		node.Kind = yamlv3.MappingNode
		for _, name := range slices.Sorted(maps.Keys(v)) {
			var key yamlv3.Node
			if err := key.Encode(name); err != nil {
				return nil, fmt.Errorf("encode manager.env key %q: %w", name, err)
			}
			child, err := managerEnvNode(v[name])
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, &key, child)
		}
	default:
		if err := node.Encode(v); err != nil {
			return nil, fmt.Errorf("encode manager.env value: %w", err)
		}
	}
	return &node, nil
}

// addImagePullSecretsSection adds image pull secrets configuration
func (f *HelmValues) addImagePullSecretsSection(buf *bytes.Buffer) {
	if f.Extraction != nil && len(f.Extraction.Values.Manager.ImagePullSecrets) > 0 {
		buf.WriteString("  ## Image pull secrets\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  imagePullSecrets:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.ImagePullSecrets, "imagePullSecrets")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  ## Image pull secrets\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  # imagePullSecrets:\n")
		buf.WriteString("  #   - name: myregistrykey\n\n")
	}
}

// addPodSecurityContextSection adds pod security context configuration
func (f *HelmValues) addPodSecurityContextSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Pod-level security settings\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.PodSecurityContext != nil {
		buf.WriteString("  podSecurityContext:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.PodSecurityContext, "podSecurityContext")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  # podSecurityContext:\n")
		buf.WriteString("  #   runAsNonRoot: true\n")
		buf.WriteString("  #   seccompProfile:\n")
		buf.WriteString("  #     type: RuntimeDefault\n\n")
	}
}

// addSecurityContextSection adds container security context configuration
func (f *HelmValues) addSecurityContextSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Container-level security settings\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.SecurityContext != nil {
		buf.WriteString("  securityContext:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.SecurityContext, "securityContext")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  # securityContext:\n")
		buf.WriteString("  #   allowPrivilegeEscalation: false\n")
		buf.WriteString("  #   capabilities:\n")
		buf.WriteString("  #     drop:\n")
		buf.WriteString("  #     - ALL\n\n")
	}
}

// addResourcesSection adds resources configuration
func (f *HelmValues) addResourcesSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Resource limits and requests\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.Resources != nil {
		buf.WriteString("  resources:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.Resources, "resources")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  # resources:\n")
		buf.WriteString("  #   limits:\n")
		buf.WriteString("  #     cpu: 500m\n")
		buf.WriteString("  #     memory: 128Mi\n")
		buf.WriteString("  #   requests:\n")
		buf.WriteString("  #     cpu: 10m\n")
		buf.WriteString("  #     memory: 64Mi\n\n")
	}
}

// addAffinitySection adds affinity configuration
func (f *HelmValues) addAffinitySection(buf *bytes.Buffer) {
	buf.WriteString("  ## Manager pod's affinity\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.Affinity != nil {
		buf.WriteString("  affinity:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.Affinity, "affinity")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  affinity: {}\n\n")
	}
}

// addNodeSelectorSection adds node selector configuration
func (f *HelmValues) addNodeSelectorSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Manager pod's node selector\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.NodeSelector != nil {
		buf.WriteString("  nodeSelector:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.NodeSelector, "nodeSelector")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  nodeSelector: {}\n\n")
	}
}

// addTolerationsSection adds tolerations configuration
func (f *HelmValues) addTolerationsSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Manager pod's tolerations\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && len(f.Extraction.Values.Manager.Tolerations) > 0 {
		buf.WriteString("  tolerations:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.Tolerations, "tolerations")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  tolerations: []\n\n")
	}
}

// addStrategySection adds deployment strategy configuration
func (f *HelmValues) addStrategySection(buf *bytes.Buffer) {
	if f.Extraction != nil && f.Extraction.Values.Manager.Strategy != nil {
		buf.WriteString("  ## Deployment strategy\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  strategy:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.Strategy, "strategy")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  ## Deployment strategy\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  # strategy:\n")
		buf.WriteString("  #   type: RollingUpdate\n")
		buf.WriteString("  #   rollingUpdate:\n")
		buf.WriteString("  #     maxSurge: 25%\n")
		buf.WriteString("  #     maxUnavailable: 25%\n\n")
	}
}

// addPriorityClassNameSection adds priority class name configuration
func (f *HelmValues) addPriorityClassNameSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Priority class name\n")
	buf.WriteString("  ##\n")
	if f.Extraction != nil && f.Extraction.Values.Manager.PriorityClassName != "" {
		fmt.Fprintf(buf, "  priorityClassName: %q\n\n", f.Extraction.Values.Manager.PriorityClassName)
	} else {
		buf.WriteString("  # priorityClassName: \"\"\n\n")
	}
}

// addTopologySpreadConstraintsSection adds topology spread constraints configuration
func (f *HelmValues) addTopologySpreadConstraintsSection(buf *bytes.Buffer) {
	if f.Extraction != nil && len(f.Extraction.Values.Manager.TopologySpreadConstraints) > 0 {
		buf.WriteString("  ## Topology spread constraints\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  topologySpreadConstraints:\n")
		f.marshalAndIndent(buf, f.Extraction.Values.Manager.TopologySpreadConstraints, "topologySpreadConstraints")
		buf.WriteString("\n")
	} else {
		buf.WriteString("  ## Topology spread constraints\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  # topologySpreadConstraints: []\n\n")
	}
}

// addTerminationGracePeriodSection adds termination grace period configuration
func (f *HelmValues) addTerminationGracePeriodSection(buf *bytes.Buffer) {
	if f.Extraction != nil && f.Extraction.Values.Manager.TerminationGracePeriodSeconds != nil {
		// Extracted value found - emit it (supports 0 for immediate termination)
		buf.WriteString("  ## Termination grace period seconds\n")
		buf.WriteString("  ##\n")
		fmt.Fprintf(buf, "  terminationGracePeriodSeconds: %d\n\n",
			*f.Extraction.Values.Manager.TerminationGracePeriodSeconds)
	} else {
		// No value extracted - keep as commented example
		buf.WriteString("  ## Termination grace period seconds\n")
		buf.WriteString("  ##\n")
		buf.WriteString("  # terminationGracePeriodSeconds: 10\n\n")
	}
}

// addCustomLabelsAnnotationsSection adds custom labels and annotations configuration
func (f *HelmValues) addCustomLabelsAnnotationsSection(buf *bytes.Buffer) {
	buf.WriteString("  ## Custom Deployment labels\n")
	buf.WriteString("  ##\n")
	buf.WriteString("  # labels: {}\n\n")
	buf.WriteString("  ## Custom Deployment annotations\n")
	buf.WriteString("  ##\n")
	buf.WriteString("  # annotations: {}\n\n")
	buf.WriteString("  ## Custom Pod labels and annotations\n")
	buf.WriteString("  ##\n")
	buf.WriteString("  # pod:\n")
	buf.WriteString("  #   labels: {}\n")
	buf.WriteString("  #   annotations: {}\n\n")
}

// addExtraVolumesSection adds extra volumes and volume mounts configuration
func (f *HelmValues) addExtraVolumesSection(buf *bytes.Buffer) {
	hasExtraVolumes := f.Extraction != nil && len(f.Extraction.Values.Manager.ExtraVolumes) > 0
	hasExtraVolumeMounts := f.Extraction != nil && len(f.Extraction.Values.Manager.ExtraVolumeMounts) > 0

	if hasExtraVolumes || hasExtraVolumeMounts {
		buf.WriteString("  ## Extra volumes and volume mounts\n")
		buf.WriteString("  ##\n")

		if hasExtraVolumes {
			buf.WriteString("  extraVolumes:\n")
			f.marshalAndIndent(buf, f.Extraction.Values.Manager.ExtraVolumes, "extraVolumes")
			buf.WriteString("\n")
		}

		if hasExtraVolumeMounts {
			buf.WriteString("  extraVolumeMounts:\n")
			f.marshalAndIndent(buf, f.Extraction.Values.Manager.ExtraVolumeMounts, "extraVolumeMounts")
			buf.WriteString("\n")
		}
	}
}

// addRBACSection adds RBAC configuration
func (f *HelmValues) addRBACSection(buf *bytes.Buffer) {
	buf.WriteString(`## RBAC configuration
##
rbac:
  ## RBAC resource scope
  ## - false (default): ClusterRole/ClusterRoleBinding (all namespaces)
  ## - true: Role/RoleBinding (release namespace only)
  ##
  namespaced: false

`)

	// Only add roleNamespaces if multi-namespace RBAC is detected
	if f.Extraction != nil && len(f.Extraction.Features.RoleNamespaces) > 0 {
		buf.WriteString(`  ## Multi-namespace RBAC role mappings (advanced use)
  ## Maps role suffixes to target namespaces for multi-namespace deployments
  ##
  roleNamespaces:
`)
		// Sort keys for deterministic output (avoid nondeterministic map iteration)
		keys := make([]string, 0, len(f.Extraction.Features.RoleNamespaces))
		for k := range f.Extraction.Features.RoleNamespaces {
			keys = append(keys, k)
		}
		slices.Sort(keys)

		// Write sorted role namespace mappings with quoted keys and values to prevent YAML type coercion
		for _, k := range keys {
			fmt.Fprintf(buf, "    %q: %q\n", k, f.Extraction.Features.RoleNamespaces[k])
		}
		buf.WriteString("\n")
	}

	buf.WriteString(`  ## Helper roles for CRD management (admin/editor/viewer)
  ##
  helpers:
    ## Install convenience admin/editor/viewer roles for CRDs
    ##
    enabled: false

`)
}

// addServiceAccountSection adds ServiceAccount configuration
func (f *HelmValues) addServiceAccountSection(buf *bytes.Buffer) {
	buf.WriteString(`## ServiceAccount configuration
##
serviceAccount:
  # Install default ServiceAccount provided
  enabled: true

  ## Existing ServiceAccount name (required when enabled=false)
  ## Set to "default" to use the namespace default ServiceAccount
  ## Note: When enabled=true, respects nameOverride/fullnameOverride
  ##
  # name: ""

  ## Custom ServiceAccount annotations
  ##
  # annotations: {}

  ## Custom ServiceAccount labels
  ##
  # labels: {}

`)
}

// addMetricsSection adds metrics configuration
func (f *HelmValues) addMetricsSection(buf *bytes.Buffer) {
	port := 8443
	enableMetrics := false
	secure := true

	if f.Extraction != nil {
		enableMetrics = f.Extraction.Features.HasMetrics
		if f.Extraction.Features.MetricsPort > 0 {
			port = f.Extraction.Features.MetricsPort
		}
		if f.Extraction.Features.MetricsSecure != nil {
			secure = *f.Extraction.Features.MetricsSecure
		}
	}

	buf.WriteString(`## Controller metrics endpoint.
## Enable to expose /metrics endpoint
##
metrics:
`)
	fmt.Fprintf(buf, "  enabled: %t\n", enableMetrics)
	buf.WriteString(`  # Metrics server port
`)
	fmt.Fprintf(buf, "  port: %d\n", port)
	buf.WriteString(`  # Enable secure metrics: HTTPS with certs/auth (true) or HTTP (false).
  # Note: Metrics authn/authz needs ClusterRole access.
`)
	fmt.Fprintf(buf, "  secure: %t\n\n", secure)
}

// addHealthProbeSection adds the manager's health probe bind address under the manager
// section. It mirrors the --health-probe-bind-address flag of the project's manager and
// is empty when the manager does not set that flag. "0" turns the server off.
func (f *HelmValues) addHealthProbeSection(buf *bytes.Buffer) {
	address, defaultPort := ":8081", 8081
	if f.Extraction != nil {
		address = f.Extraction.Features.HealthProbeBindAddress
		if port := f.Extraction.Features.HealthProbeDefaultPort; port > 0 {
			defaultPort = port
		}
	}

	buf.WriteString(
		`  ## Health probe server address (--health-probe-bind-address); the "health" port and probes use its port.
`)
	fmt.Fprintf(buf,
		"  ## Empty: no flag, the manager's default :%d. \"0\": turns the server, the \"health\" port and probes off.\n",
		defaultPort)
	buf.WriteString("  ##\n")
	fmt.Fprintf(buf, "  healthProbeBindAddress: %q\n\n", address)
}

// addWebhookSection adds webhook configuration
func (f *HelmValues) addWebhookSection(buf *bytes.Buffer) {
	port := 9443
	enabled := false
	if f.Extraction != nil {
		enabled = f.Extraction.Features.HasWebhooks && !f.Extraction.Features.WebhookDisabled
		if f.Extraction.Features.WebhookPort > 0 {
			port = f.Extraction.Features.WebhookPort
		}
	}

	buf.WriteString(`## Webhook server configuration
##
webhook:
`)
	fmt.Fprintf(buf, "  enabled: %t\n", enabled)
	buf.WriteString("  # Webhook server port\n")
	fmt.Fprintf(buf, "  port: %d\n\n", port)
}

// indentYAML indents YAML content by 4 spaces
func (f *HelmValues) indentYAML(buf *bytes.Buffer, yamlContent []byte) {
	indent := strings.Repeat(" ", 4)
	lines := strings.SplitSeq(string(yamlContent), "\n")
	for line := range lines {
		if line != "" {
			buf.WriteString(indent)
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
}

// marshalAndIndent marshals the value to YAML, logs errors, and indents the output
func (f *HelmValues) marshalAndIndent(buf *bytes.Buffer, value any, fieldName string) {
	yamlContent, err := yaml.Marshal(value)
	if err != nil {
		slog.Warn("Failed to marshal field for values.yaml", "field", fieldName, "error", err)
		buf.WriteString("    # Error: failed to marshal " + fieldName + "\n")
		return
	}
	f.indentYAML(buf, yamlContent)
}
