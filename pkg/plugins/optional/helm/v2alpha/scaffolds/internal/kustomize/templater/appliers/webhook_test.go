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

package appliers

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("TemplateWebhookConfiguration", func() {
	It("should inject hoisted timeoutSeconds validation and all admission templates for an unconfigured webhook", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: validating-webhook-configuration
webhooks:
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: webhook-service
      namespace: {{ .Release.Namespace }}
      path: /validate
  failurePolicy: Fail
  name: vfoo.kb.io
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).To(ContainSubstring(
			"{{- $webhookTimeout := \"\" }}\n" +
				"{{- if and (hasKey .Values.webhook \"timeoutSeconds\") " +
				"(not (kindIs \"invalid\" .Values.webhook.timeoutSeconds)) " +
				"(ne (toString .Values.webhook.timeoutSeconds) \"\") }}\n" +
				"{{- $timeout := .Values.webhook.timeoutSeconds }}\n" +
				"{{- if not (or (kindIs \"int\" $timeout) (kindIs \"int64\" $timeout) (kindIs \"float64\" $timeout)) }}\n" +
				"{{- fail (printf \"webhook.timeoutSeconds must be an integer between 1 and 30, " +
				"got %v (%s)\" $timeout (kindOf $timeout)) }}\n" +
				"{{- end }}\n" +
				"{{- $timeoutFloat := float64 $timeout }}\n" +
				"{{- if or (lt $timeoutFloat 1.0) (gt $timeoutFloat 30.0) " +
				"(ne (float64 (int64 $timeoutFloat)) $timeoutFloat) }}\n" +
				"{{- fail (printf \"webhook.timeoutSeconds must be an integer between 1 and 30, got %v\" $timeout) }}\n" +
				"{{- end }}\n" +
				"{{- $webhookTimeout = printf \"%d\" (int64 $timeoutFloat) }}\n" +
				"{{- end }}\n"))
		Expect(strings.Index(got, "$webhookTimeout :=")).To(BeNumerically("<", strings.Index(got, "webhooks:")))
		Expect(got).To(ContainSubstring(
			"  {{- with .Values.webhook.namespaceSelector }}\n" +
				"  namespaceSelector:\n" +
				"    {{- toYaml . | nindent 4 }}\n" +
				"  {{- end }}"))
		Expect(got).To(ContainSubstring(
			"  {{- with .Values.webhook.objectSelector }}\n" +
				"  objectSelector:\n" +
				"    {{- toYaml . | nindent 4 }}\n" +
				"  {{- end }}"))
		Expect(got).To(ContainSubstring(
			"  {{- with .Values.webhook.matchConditions }}\n" +
				"  matchConditions:\n" +
				"    {{- toYaml . | nindent 4 }}\n" +
				"  {{- end }}"))
		Expect(got).To(ContainSubstring(
			"  {{- if $webhookTimeout }}\n" +
				"  timeoutSeconds: {{ $webhookTimeout }}\n" +
				"  {{- end }}"))
		Expect(got).To(HaveSuffix("{{- end }}\n"))

		// Re-applying should be idempotent.
		Expect(TemplateWebhookConfiguration(got)).To(Equal(got))
	})

	It("should preserve existing fields per webhook and validate timeoutSeconds once", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: MutatingWebhookConfiguration
metadata:
  name: mutating-webhook-configuration
webhooks:
- admissionReviewVersions:
  - v1
  name: patched.kb.io
  namespaceSelector:
    matchExpressions:
    - key: kubernetes.io/metadata.name
      operator: NotIn
      values:
      - kube-system
  timeoutSeconds: 15
  sideEffects: None
- admissionReviewVersions:
  - v1
  name: unpatched.kb.io
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		// Validation block is hoisted once before webhooks:.
		Expect(strings.Count(got, "$webhookTimeout :=")).To(Equal(1))

		parts := strings.Split(got, "- admissionReviewVersions:")
		Expect(parts).To(HaveLen(3))

		firstWebhook := parts[1]
		secondWebhook := parts[2]

		// First webhook keeps its patched namespaceSelector and timeoutSeconds,
		// while still receiving objectSelector and matchConditions templates.
		Expect(firstWebhook).NotTo(ContainSubstring(".Values.webhook.namespaceSelector"))
		Expect(firstWebhook).NotTo(ContainSubstring("$webhookTimeout"))
		Expect(firstWebhook).To(ContainSubstring("timeoutSeconds: 15"))
		Expect(firstWebhook).To(ContainSubstring(".Values.webhook.objectSelector"))
		Expect(firstWebhook).To(ContainSubstring(".Values.webhook.matchConditions"))

		// Second webhook receives all four admission settings templates.
		Expect(secondWebhook).To(ContainSubstring(".Values.webhook.namespaceSelector"))
		Expect(secondWebhook).To(ContainSubstring(".Values.webhook.objectSelector"))
		Expect(secondWebhook).To(ContainSubstring(".Values.webhook.matchConditions"))
		Expect(secondWebhook).To(ContainSubstring("timeoutSeconds: {{ $webhookTimeout }}"))
	})

	It("should still validate timeoutSeconds when all webhooks define timeoutSeconds in config/", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks:
- name: v1.kb.io
  timeoutSeconds: 10
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(strings.Count(got, "$webhookTimeout :=")).To(Equal(1))
		Expect(got).NotTo(ContainSubstring("timeoutSeconds: {{ $webhookTimeout }}"))
		Expect(TemplateWebhookConfiguration(got)).To(Equal(got))
	})

	It("should preserve block scalar expressions and explicit empty selectors or conditions", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks:
- admissionReviewVersions:
  - v1
  matchConditions:
  - expression: |
      # timeoutSeconds: 5
      object.metadata.namespace != 'kube-system'
    name: skip-system
  namespaceSelector: {}
  name: vfoo.kb.io
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).NotTo(ContainSubstring("with .Values.webhook.matchConditions"))
		Expect(got).NotTo(ContainSubstring("with .Values.webhook.namespaceSelector"))
		Expect(got).To(ContainSubstring(".Values.webhook.objectSelector"))
		Expect(got).To(ContainSubstring("timeoutSeconds: {{ $webhookTimeout }}"))
	})

	It("should skip empty flow-style map items without corrupting YAML", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks:
- {}
- name: vblock.kb.io
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).To(ContainSubstring("- {}\n- name: vblock.kb.io"))
		Expect(got).To(ContainSubstring(".Values.webhook.namespaceSelector"))
		Expect(got).To(ContainSubstring("timeoutSeconds: {{ $webhookTimeout }}"))
	})

	It("should detect target fields placed on the first line of an entry", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks:
- namespaceSelector: {}
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).NotTo(ContainSubstring("with .Values.webhook.namespaceSelector"))
		Expect(got).To(ContainSubstring(".Values.webhook.objectSelector"))
	})

	It("should anchor trailing blank lines inside a keep-chomping block scalar", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks:
- name: vfoo.kb.io
  matchConditions:
  - name: keep-newlines
    expression: |+
      true

{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).To(ContainSubstring("      true\n{{ \"\" }}\n  {{- with .Values.webhook.namespaceSelector }}"))
	})

	It("should still emit timeoutSeconds validation when annotations contain $webhookTimeout text", func() {
		input := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  annotations:
    example.com/note: '$webhookTimeout :='
    example.com/block: |
      {{- $webhookTimeout := "" }}
  name: validating-webhook-configuration
webhooks:
- name: v1.kb.io
  sideEffects: None
{{- end }}
`
		got := TemplateWebhookConfiguration(input)

		Expect(got).To(ContainSubstring("\n{{- $webhookTimeout := \"\" }}\n{{- if and (hasKey .Values.webhook"))
		Expect(got).To(ContainSubstring("timeoutSeconds: {{ $webhookTimeout }}"))
		Expect(TemplateWebhookConfiguration(got)).To(Equal(got))
	})

	It("should return input unchanged when webhooks list is empty or absent", func() {
		emptyInput := `{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
webhooks: []
{{- end }}
`
		Expect(TemplateWebhookConfiguration(emptyInput)).To(Equal(emptyInput))
	})
})
