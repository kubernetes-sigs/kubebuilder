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

package kdefault

import "fmt"

// The blocks below are the commented replacements of config/default/kustomization.yaml that
// "create webhook" uncomments. The template and the code that uncomments them share these
// constants, so that the text looked up is always the text scaffolded.

// WebhookServiceReplacements is the commented block that sets the DNS names of the webhook certificate.
// Any webhook needs it.
const WebhookServiceReplacements = "" +
	`#- source: # Uncomment the following block if you have any webhook
#    kind: Service
#    version: v1
#    name: webhook-service
#    fieldPath: .metadata.name # Name of the service
#  targets:
#  - select:
#      kind: Certificate
#      group: cert-manager.io
#      version: v1
#      name: serving-cert
#    fieldPaths:
#    - .spec.dnsNames.0
#    - .spec.dnsNames.1
#    options:
#      delimiter: '.'
#      index: 0
#      create: true
#- source:
#    kind: Service
#    version: v1
#    name: webhook-service
#    fieldPath: .metadata.namespace # Namespace of the service
#  targets:
#  - select:
#      kind: Certificate
#      group: cert-manager.io
#      version: v1
#      name: serving-cert
#    fieldPaths:
#    - .spec.dnsNames.0
#    - .spec.dnsNames.1
#    options:
#      delimiter: '.'
#      index: 1
#      create: true`

// ValidatingWebhookReplacements is the commented block that injects the CA into the
// ValidatingWebhookConfiguration.
const ValidatingWebhookReplacements = "" +
	`#- source: # Uncomment the following block if you have a ValidatingWebhook (--programmatic-validation)
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert # This name should match the one in certificate.yaml
#    fieldPath: .metadata.namespace # Namespace of the certificate CR
#  targets:
#  - select:
#      kind: ValidatingWebhookConfiguration
#    fieldPaths:
#    - .metadata.annotations.[cert-manager.io/inject-ca-from]
#    options:
#      delimiter: '/'
#      index: 0
#      create: true
#- source:
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert
#    fieldPath: .metadata.name
#  targets:
#  - select:
#      kind: ValidatingWebhookConfiguration
#    fieldPaths:
#    - .metadata.annotations.[cert-manager.io/inject-ca-from]
#    options:
#      delimiter: '/'
#      index: 1
#      create: true`

// DefaultingWebhookReplacements is the commented block that injects the CA into the
// MutatingWebhookConfiguration.
const DefaultingWebhookReplacements = "" +
	`#- source: # Uncomment the following block if you have a DefaultingWebhook (--defaulting )
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert
#    fieldPath: .metadata.namespace # Namespace of the certificate CR
#  targets:
#  - select:
#      kind: MutatingWebhookConfiguration
#    fieldPaths:
#    - .metadata.annotations.[cert-manager.io/inject-ca-from]
#    options:
#      delimiter: '/'
#      index: 0
#      create: true
#- source:
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert
#    fieldPath: .metadata.name
#  targets:
#  - select:
#      kind: MutatingWebhookConfiguration
#    fieldPaths:
#    - .metadata.annotations.[cert-manager.io/inject-ca-from]
#    options:
#      delimiter: '/'
#      index: 1
#      create: true`

// ConversionNamespaceReplacement is the start of the commented block that injects the CA into the CRDs
// with a conversion webhook: the source of the namespace of the certificate. Its targets follow it.
const ConversionNamespaceReplacement = "" +
	`#- source: # Uncomment the following block if you have a ConversionWebhook (--conversion)
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert
#    fieldPath: .metadata.namespace # Namespace of the certificate CR
#  targets: # Do not remove or uncomment the following scaffold marker; required to generate code for target CRD.`

// ConversionNameReplacement is the start of the commented block that injects the CA into the CRDs
// with a conversion webhook: the source of the name of the certificate. Its targets follow it.
const ConversionNameReplacement = "" +
	`#- source:
#    kind: Certificate
#    group: cert-manager.io
#    version: v1
#    name: serving-cert
#    fieldPath: .metadata.name
#  targets: # Do not remove or uncomment the following scaffold marker; required to generate code for target CRD.`

// caInjectionTargetFormat is a commented target of the conversion replacements: the CRD
// named by %s gets the part of the CA reference at index %d.
const caInjectionTargetFormat = `#  - select:
#      kind: CustomResourceDefinition
#      name: %s
#    fieldPaths:
#    - .metadata.annotations.[cert-manager.io/inject-ca-from]
#    options:
#      delimiter: '/'
#      index: %d
#      create: true
`

// CAInjectionTarget returns the commented target that injects the CA into the CRD with the
// given name. Index 0 is the namespace of the certificate and index 1 is its name.
func CAInjectionTarget(crdName string, index int) string {
	return fmt.Sprintf(caInjectionTargetFormat, crdName, index)
}
