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

package charttemplates

import (
	"fmt"
	"path/filepath"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

var _ machinery.Template = &NetworkPolicy{}

// NetworkPolicy scaffolds default NetworkPolicy manifests for the Helm chart.
type NetworkPolicy struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin

	// Webhook generates the webhook ingress policy instead of the metrics ingress policy.
	Webhook bool
	// PodSelector and PodSelectorExpressions hold the rendered matchLabels and matchExpressions
	// lines of the manager selector. When both are empty, the scaffolded labels are used.
	PodSelector            []string
	PodSelectorExpressions []string
	// OutputDir specifies the output directory for the chart.
	OutputDir string
	// Force if true allows overwriting the scaffolded file.
	Force bool
}

// defaultManagerSelector returns the labels of the scaffolded manager pods and metrics Service, for
// a chart whose config/ has no selector to copy.
func defaultManagerSelector(chartName string) []string {
	return []string{common.NameLabelLine(chartName), common.LabelControlPlane + ": " + common.ControlPlaneManager}
}

// rawLines returns lines at indent as raw strings, which keep their Helm actions intact in the chart.
func rawLines(indent string, lines []string) string {
	var block strings.Builder
	for _, line := range lines {
		text := strings.TrimLeft(line, " ")
		block.WriteString(indent + line[:len(line)-len(text)] + "{{`" + text + "`}}\n")
	}
	return block.String()
}

// matchLabelsLines returns lines, or defaults when empty, as matchLabels entries.
func matchLabelsLines(lines, defaults []string) string {
	if len(lines) == 0 {
		lines = defaults
	}
	return rawLines("      ", lines)
}

// podSelectorLines returns the podSelector body, or the default matchLabels when both inputs are
// empty.
func podSelectorLines(matchLabels, matchExpressions, defaults []string) string {
	if len(matchLabels) == 0 && len(matchExpressions) == 0 {
		matchLabels = defaults
	}
	var selector strings.Builder
	if len(matchExpressions) > 0 {
		selector.WriteString("    matchExpressions:\n" + rawLines("    ", matchExpressions))
	}
	if len(matchLabels) > 0 {
		selector.WriteString("    matchLabels:\n" + matchLabelsLines(matchLabels, nil))
	}
	return selector.String()
}

// SetTemplateDefaults implements machinery.Template.
func (f *NetworkPolicy) SetTemplateDefaults() error {
	if f.Path == "" {
		outputDir := f.OutputDir
		if outputDir == "" {
			outputDir = common.DefaultOutputDir
		}
		filename := "allow-metrics-traffic.yaml"
		if f.Webhook {
			filename = "allow-webhook-traffic.yaml"
		}
		f.Path = filepath.Join(outputDir, "chart", "templates", "network-policy", filename)
	}

	chartName := f.ProjectName
	podSelector := podSelectorLines(f.PodSelector, f.PodSelectorExpressions, defaultManagerSelector(chartName))
	labels := rawLines("", common.LabelsBlock(chartName, 2, common.Manifest{}, "", common.OmittedHelmLabels{}))
	if f.Webhook {
		f.TemplateBody = fmt.Sprintf(webhookNetworkPolicyTemplate, chartName, podSelector, labels)
	} else {
		f.TemplateBody = fmt.Sprintf(networkPolicyTemplate, chartName, podSelector, labels)
	}

	if f.Force {
		f.IfExistsAction = machinery.OverwriteFile
	} else {
		f.IfExistsAction = machinery.SkipFile
	}

	return nil
}

const networkPolicyTemplate = `{{` + "`" +
	`{{- if and .Values.networkPolicy.enabled .Values.metrics.enabled }}` + "`" + `}}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
%[3]s  name: {{ "{{ include \"%[1]s.resourceName\" (dict \"suffix\" \"allow-metrics-traffic\" \"context\" $) }}" }}
  namespace: {{ "{{ .Release.Namespace }}" }}
spec:
  podSelector:
%[2]s  policyTypes:
    - Ingress
  ingress:
    - from:
      - namespaceSelector:
          matchLabels:
            metrics: enabled
      ports:
        - port: {{ "{{ .Values.metrics.port }}" }}
          protocol: TCP
{{` + "`" + `{{- end }}` + "`" + `}}
`

const webhookNetworkPolicyTemplate = `{{` + "`" +
	`{{- if and .Values.networkPolicy.enabled .Values.webhook.enabled }}` + "`" + `}}
---
# Allow ingress to the webhook server's pod port from all sources.
# The webhook Service forwards traffic from its Service port to the pod port.
# The Kubernetes API server uses the Service to reach admission and CRD conversion webhooks.
# To restrict admission requests by namespace, configure namespaceSelector in the
# MutatingWebhookConfiguration or ValidatingWebhookConfiguration.
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
%[3]s  name: {{ "{{ include \"%[1]s.resourceName\" (dict \"suffix\" \"allow-webhook-traffic\" \"context\" $) }}" }}
  namespace: {{ "{{ .Release.Namespace }}" }}
spec:
  podSelector:
%[2]s  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: {{ "{{ .Values.webhook.port }}" }}
          protocol: TCP
{{` + "`" + `{{- end }}` + "`" + `}}
`
