/*
Copyright 2020 The Kubernetes Authors.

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

package kdefault

import (
	"path/filepath"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

var _ machinery.Template = &Kustomization{}

// Kustomization scaffolds a file that defines the kustomization scheme for the default overlay folder
type Kustomization struct {
	machinery.TemplateMixin
	machinery.ProjectNameMixin
	machinery.NamespacedMixin
}

// SetTemplateDefaults implements machinery.Template
func (f *Kustomization) SetTemplateDefaults() error {
	if f.Path == "" {
		f.Path = filepath.Join("config", "default", "kustomization.yaml")
	}

	f.TemplateBody = kustomizeTemplate

	f.IfExistsAction = machinery.Error

	return nil
}

const kustomizeTemplate = `# Adds namespace to all resources.
namespace: {{ .ProjectName }}-system

# Value of this field is prepended to the
# names of all resources, e.g. a deployment named
# "wordpress" becomes "alices-wordpress".
# Note that it should also match with the prefix (text before '-') of the namespace
# field above.
namePrefix: {{ .ProjectName }}-

# Labels to add to all resources and selectors.
#labels:
#- includeSelectors: true
#  pairs:
#    someName: someValue

resources:
#- ../crd
- ../rbac
- ../manager
# [WEBHOOK] To enable webhook, uncomment all the sections with [WEBHOOK] prefix including the one in
# crd/kustomization.yaml
#- ../webhook
# [CERTMANAGER] To enable cert-manager, uncomment all sections with 'CERTMANAGER'. 'WEBHOOK' components are required.
#- ../certmanager
# [PROMETHEUS] To enable prometheus monitor, uncomment all sections with 'PROMETHEUS'.
#- ../prometheus
# [METRICS] Expose the controller manager metrics service.
- metrics_service.yaml
# [NETWORK POLICY] Control ingress to metrics and webhook ports.
# Allow metrics traffic from pods in namespaces labeled 'metrics: enabled'.
# Allow webhook traffic from all sources.
#- ../network-policy

# Uncomment the patches line if you enable Metrics
patches:
# [METRICS] The following patch will enable the metrics endpoint using HTTPS and the port :8443.
# More info: https://book.kubebuilder.io/reference/metrics
- path: manager_metrics_patch.yaml
  target:
    kind: Deployment

# Uncomment the patches line if you enable Metrics and CertManager
# [METRICS-WITH-CERTS] To enable metrics protected with certManager, uncomment the following line.
# This patch will protect the metrics with certManager self-signed certs.
#- path: cert_metrics_manager_patch.yaml
#  target:
#    kind: Deployment

# [WEBHOOK] To enable webhook, uncomment all the sections with [WEBHOOK] prefix including the one in
# crd/kustomization.yaml
#- path: manager_webhook_patch.yaml
#  target:
#    kind: Deployment

# [CERTMANAGER] To enable cert-manager, uncomment all sections with 'CERTMANAGER' prefix.
# Uncomment the following replacements to add the cert-manager CA injection annotations
#replacements:
#- source: # Uncomment the following block to enable certificates for metrics
#    kind: Service
#    version: v1
#    name: controller-manager-metrics-service
#    fieldPath: metadata.name
#  targets:
#  - select:
#      kind: Certificate
#      group: cert-manager.io
#      version: v1
#      name: metrics-certs
#    fieldPaths:
#    - spec.dnsNames.0
#    - spec.dnsNames.1
#    options:
#      delimiter: '.'
#      index: 0
#      create: true
#  - select: # Uncomment the following to set the Service name for TLS config in Prometheus ServiceMonitor
#      kind: ServiceMonitor
#      group: monitoring.coreos.com
#      version: v1
#      name: controller-manager-metrics-monitor
#    fieldPaths:
#    - spec.endpoints.0.tlsConfig.serverName
#    options:
#      delimiter: '.'
#      index: 0
#      create: true

#- source:
#    kind: Service
#    version: v1
#    name: controller-manager-metrics-service
#    fieldPath: metadata.namespace
#  targets:
#  - select:
#      kind: Certificate
#      group: cert-manager.io
#      version: v1
#      name: metrics-certs
#    fieldPaths:
#    - spec.dnsNames.0
#    - spec.dnsNames.1
#    options:
#      delimiter: '.'
#      index: 1
#      create: true
#  - select: # Uncomment the following to set the Service namespace for TLS in Prometheus ServiceMonitor
#      kind: ServiceMonitor
#      group: monitoring.coreos.com
#      version: v1
#      name: controller-manager-metrics-monitor
#    fieldPaths:
#    - spec.endpoints.0.tlsConfig.serverName
#    options:
#      delimiter: '.'
#      index: 1
#      create: true

` + WebhookServiceReplacements + `

` + ValidatingWebhookReplacements + `

` + DefaultingWebhookReplacements + `

` +
	ConversionNamespaceReplacement + `
# +kubebuilder:scaffold:crdkustomizecainjectionns
` +
	ConversionNameReplacement + `
# +kubebuilder:scaffold:crdkustomizecainjectionname
`
