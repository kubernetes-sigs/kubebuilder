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

var _ = Describe("TemplatePorts NetworkPolicy", func() {
	const metricsPolicy = `spec:
  policyTypes:
    - Ingress
  ingress:
    - from:
      - namespaceSelector:
          matchLabels:
            metrics: enabled
      ports:
        - port: 8443
          protocol: TCP
`

	It("templates the metrics policy ingress port", func() {
		result := TemplatePorts(metricsPolicy, networkPolicy("test-project-allow-metrics-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: {{ .Values.metrics.port }}"))
		Expect(result).NotTo(ContainSubstring("port: 8443"))
	})

	It("templates the webhook policy ingress port", func() {
		webhookPolicy := `spec:
  policyTypes:
    - Ingress
  ingress:
    - from:
      - namespaceSelector:
          matchLabels:
            webhook: enabled
      ports:
        - port: 9443
          protocol: TCP
`
		result := TemplatePorts(webhookPolicy, networkPolicy("test-project-allow-webhook-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: {{ .Values.webhook.port }}"))
		Expect(result).NotTo(ContainSubstring("port: 9443"))
	})

	It("templates the webhook policy ingress port when the rule has no source selector", func() {
		webhookPolicy := `spec:
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 9443
          protocol: TCP
`
		result := TemplatePorts(webhookPolicy, networkPolicy("test-project-allow-webhook-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: {{ .Values.webhook.port }}"))
		Expect(result).NotTo(ContainSubstring("port: 9443"))
	})

	It("leaves the ports of a policy whose name only resembles the scaffolded ones untouched", func() {
		policy := `spec:
  ingress:
    - ports:
        - port: 8443
          protocol: TCP
`
		result := TemplatePorts(policy, networkPolicy("test-project-disallow-metrics-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: 8443"))
		Expect(result).NotTo(ContainSubstring(".Values."))
	})

	It("leaves a custom policy's ports untouched", func() {
		dnsPolicy := `spec:
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 5353
          protocol: UDP
`
		result := TemplatePorts(dnsPolicy, networkPolicy("test-project-allow-dns-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: 5353"))
		Expect(result).NotTo(ContainSubstring(".Values."))
	})

	It("leaves a custom policy with an unrelated prefix untouched", func() {
		policy := `spec:
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 8443
          protocol: TCP
`
		result := TemplatePorts(policy, networkPolicy("team-allow-metrics-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: 8443"))
		Expect(result).NotTo(ContainSubstring(".Values.metrics.port"))
	})

	It("does not rewrite a port that follows the ingress block", func() {
		policy := `spec:
  ingress:
    - ports:
        - port: 8443
          protocol: TCP
  someField:
    port: 9999
`
		result := TemplatePorts(policy, networkPolicy("test-project-allow-metrics-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: {{ .Values.metrics.port }}"))
		Expect(result).To(ContainSubstring("port: 9999"), "a port outside the ingress block must not be rewritten")
	})

	It("templates only the ingress port and preserves egress ports of a metrics policy", func() {
		mixedPolicy := `spec:
  policyTypes:
    - Ingress
    - Egress
  ingress:
    - ports:
        - port: 8443
          protocol: TCP
  egress:
    - ports:
        - port: 53
          protocol: UDP
`
		result := TemplatePorts(mixedPolicy, networkPolicy("test-project-allow-metrics-traffic"), "test-project")

		Expect(result).To(ContainSubstring("port: {{ .Values.metrics.port }}"))
		Expect(result).NotTo(ContainSubstring("port: 8443"))
		Expect(result).To(ContainSubstring("port: 53"), "egress port must not be rewritten")
	})
})

var _ = Describe("TemplateWebhookServicePorts", func() {
	const twoPorts = `spec:
  ports:
  - name: admin
    port: 8080
    targetPort: 8080
  - name: webhook
    port: 443
    protocol: TCP
    targetPort: 9443
  selector:
    control-plane: controller-manager
`
	const webhookPortValue = "targetPort: {{ .Values.webhook.port }}"

	It("gives the value only to the port that the webhooks call", func() {
		Expect(TemplateWebhookServicePorts(twoPorts, []int{443})).To(Equal(
			strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
	})

	It("gives the value to the called port when it is the first one", func() {
		Expect(TemplateWebhookServicePorts(twoPorts, []int{8080})).To(Equal(
			strings.Replace(twoPorts, "targetPort: 8080", webhookPortValue, 1)))
	})

	DescribeTable("gives the value to every port when the called port is not known or not there",
		func(calledPorts []int) {
			Expect(TemplateWebhookServicePorts(twoPorts, calledPorts)).To(Equal(strings.NewReplacer(
				"targetPort: 8080", webhookPortValue, "targetPort: 9443", webhookPortValue).Replace(twoPorts)))
		},
		Entry("no webhook names the Service", nil),
		Entry("the Service has no such port", []int{8443}),
	)

	It("gives the value to each port that the webhooks call", func() {
		Expect(TemplateWebhookServicePorts(twoPorts, []int{443, 8080})).To(Equal(strings.NewReplacer(
			"targetPort: 8080", webhookPortValue, "targetPort: 9443", webhookPortValue).Replace(twoPorts)))
	})

	// Kubernetes sends the traffic of a port without a targetPort to the port it exposes.
	It("adds the value to a called port without a targetPort", func() {
		withoutTarget := strings.Replace(twoPorts, "    targetPort: 9443\n", "", 1)
		Expect(TemplateWebhookServicePorts(withoutTarget, []int{443})).To(Equal(
			strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
	})

	It("changes only the ports of the Service, not the same words in an annotation", func() {
		annotation := `metadata:
  annotations:
    crew.testproject.org/note: |-
      - port: 443
      port: 443
      targetPort: 9443
`
		Expect(TemplateWebhookServicePorts(annotation+twoPorts, []int{443})).To(Equal(
			annotation + strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
	})

	DescribeTable("keeps a named targetPort",
		func(name string) {
			named := strings.Replace(twoPorts, "targetPort: 9443", "targetPort: "+name, 1)
			Expect(TemplateWebhookServicePorts(named, []int{443})).To(Equal(named))
			// Also when every port gets the value.
			Expect(TemplateWebhookServicePorts(named, nil)).To(Equal(
				strings.Replace(named, "targetPort: 8080", webhookPortValue, 1)))
		},
		Entry("a name", "webhook-server"),
		Entry("a name that starts with a digit", "9tls"),
	)
})
