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

import (
	"fmt"
	"strings"
)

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

// CAInjectionTarget returns the commented target that injects the CA into the CRD with the
// given name. Index 0 is the namespace of the certificate and index 1 is its name. column is
// the column of the dash of the target after its "#", as TargetColumn returns it.
func CAInjectionTarget(crdName string, index, column int) string {
	item := "#" + strings.Repeat(" ", column)
	return fmt.Sprintf(`%[1]s- select:
%[1]s    kind: CustomResourceDefinition
%[1]s    name: %[2]s
%[1]s  fieldPaths:
%[1]s  - .metadata.annotations.[cert-manager.io/inject-ca-from]
%[1]s  options:
%[1]s    delimiter: '/'
%[1]s    index: %[3]d
%[1]s    create: true
`, item, crdName, index)
}

// DefaultTargetColumn is the column of the targets of the conversion replacements after
// their "#", as config/default/kustomization.yaml is scaffolded
const DefaultTargetColumn = 2

// conversionTargetsKey is the key of the conversion replacements that the targets follow
const conversionTargetsKey = "targets: # Do not remove or uncomment the following scaffold marker"

// TargetColumn returns the column after the "#" at which targets added to the conversion
// replacements of the content of config/default/kustomization.yaml line up with the targets
// already there or, when there are none, with their "targets:" key. Projects scaffolded by
// v4.16 and earlier have the key at column 3 and the targets at column 5.
func TargetColumn(content string) int {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if !strings.Contains(line, conversionTargetsKey) {
			continue
		}
		column := commentedColumn(line)
		for _, next := range lines[i+1:] {
			if strings.TrimSpace(next) == "" {
				continue
			}
			body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(next), "#"))
			if strings.HasPrefix(body, "- select:") {
				column = commentedColumn(next)
			}
			break
		}
		return column
	}
	return DefaultTargetColumn
}

// commentedColumn returns the column of the text of the line after its "#", or the column
// of its text when the line is not commented, where the "#" of a commented line would be
func commentedColumn(line string) int {
	trimmed := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(trimmed, "#") {
		return len(line) - len(trimmed)
	}
	body := trimmed[1:]
	return len(body) - len(strings.TrimLeft(body, " "))
}
