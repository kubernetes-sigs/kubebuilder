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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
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

var _ = Describe("Manager port isolation", func() {
	const header = `apiVersion: apps/v1
kind: Deployment
metadata:
  annotations:
    kubectl.kubernetes.io/default-container: proxy
spec:
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: "manager"
    spec:
      containers:
`
	const manager = `      - name: manager
        args:
        - --metrics-bind-address=:8443
        - --webhook-port=9443
        - --health-probe-bind-address=:8081
        ports:
        - containerPort: 9443
          name: webhook-server
        - containerPort: 8081
          name: health
        livenessProbe:
          httpGet:
            path: /healthz
            port: 8081
`
	const sidecar = `      - name: proxy
        args:
        - --metrics-bind-address=:9090
        - --webhook-port=9444
        - --health-probe-bind-address=:9091
        ports:
        - containerPort: 9444
          name: webhook-server
        - containerPort: 9091
          name: health
        livenessProbe:
          httpGet:
            path: /healthz
            port: 9091
`
	// serialized returns content as the templater receives it: sigs.k8s.io/yaml output.
	serialized := func(content string) (string, *unstructured.Unstructured) {
		deployment := &unstructured.Unstructured{}
		ExpectWithOffset(1, yaml.Unmarshal([]byte(content), &deployment.Object)).To(Succeed())
		out, err := yaml.Marshal(deployment.Object)
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		return string(out), deployment
	}
	// sidecarText returns the lines of the proxy container.
	sidecarText := func(content string) string {
		start, end := FindManagerContainerRange(content, "proxy")
		ExpectWithOffset(1, start).To(BeNumerically(">=", 0))
		return strings.Join(strings.Split(content, "\n")[start:end+1], "\n")
	}

	DescribeTable("keeps sidecars literal and reads the pod-template annotation",
		func(containers string) {
			content, deployment := serialized(header + containers)
			result := TemplatePorts(content, deployment, "")
			Expect(sidecarText(result)).To(Equal(sidecarText(content)))
			Expect(result).To(ContainSubstring("--metrics-bind-address=:{{ .Values.metrics.port }}"))
			Expect(result).To(ContainSubstring("--webhook-port={{ .Values.webhook.port }}"))
			Expect(result).To(ContainSubstring("containerPort: {{ .Values.webhook.port }}"))
			Expect(strings.Count(result, "name: webhook-server")).To(Equal(2))
		},
		Entry("sidecar first", sidecar+manager),
		Entry("sidecar last", manager+sidecar),
	)
	DescribeTable("ignores container-like annotation text while templating manager ports",
		func(containers string) {
			annotation := "    example.com/note: |\n      containers:\n      ignored: true\n"
			content, deployment := serialized(strings.Replace(header, "spec:\n", annotation+"spec:\n", 1) + containers)
			result := TemplatePorts(content, deployment, "")
			metadata := content[:strings.Index(content, "\nspec:\n")]
			Expect(metadata).To(ContainSubstring("ignored: true"))
			Expect(result).To(HavePrefix(metadata))
			// The annotation text would match the containers field, so search after the metadata.
			Expect(sidecarText(result[len(metadata):])).To(Equal(sidecarText(content[len(metadata):])))
			Expect(result).To(ContainSubstring("--metrics-bind-address=:{{ .Values.metrics.port }}"))
			Expect(result).To(ContainSubstring("--webhook-port={{ .Values.webhook.port }}"))
			Expect(result).To(ContainSubstring("containerPort: {{ .Values.manager.healthProbeBindAddress"))
		},
		Entry("sidecar first", sidecar+manager),
		Entry("sidecar last", manager+sidecar),
	)

	It("skips a Deployment with no containers", func() {
		content, deployment := serialized(header)
		Expect(TemplatePorts(content, deployment, "")).To(Equal(content))
	})

	It("uses the pod-template annotation for a custom manager name", func() {
		customHeader := strings.ReplaceAll(header, `default-container: "manager"`, `default-container: "operator"`)
		customManager := strings.ReplaceAll(manager, "name: manager", "name: operator")
		content, deployment := serialized(customHeader + sidecar + customManager)
		result := TemplatePorts(content, deployment, "")
		Expect(sidecarText(result)).To(Equal(sidecarText(content)))
		Expect(result).To(ContainSubstring("--metrics-bind-address=:{{ .Values.metrics.port }}"))
	})

	It("templates the first container when no container is named manager", func() {
		content, deployment := serialized(header + sidecar)
		result := TemplatePorts(content, deployment, "")
		Expect(result).To(ContainSubstring("--metrics-bind-address=:{{ .Values.metrics.port }}"))
		Expect(result).To(ContainSubstring("--webhook-port={{ .Values.webhook.port }}"))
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
		Expect(TemplateWebhookServicePorts(twoPorts, []int{443}, 0)).To(Equal(
			strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
	})

	It("gives the value to the called port when it is the first one", func() {
		Expect(TemplateWebhookServicePorts(twoPorts, []int{8080}, 0)).To(Equal(
			strings.Replace(twoPorts, "targetPort: 8080", webhookPortValue, 1)))
	})

	DescribeTable("gives the value to every port when the called port is not known or not there",
		func(calledPorts []int) {
			Expect(TemplateWebhookServicePorts(twoPorts, calledPorts, 0)).To(Equal(strings.NewReplacer(
				"targetPort: 8080", webhookPortValue, "targetPort: 9443", webhookPortValue).Replace(twoPorts)))
		},
		Entry("no webhook names the Service", nil),
		Entry("the Service has no such port", []int{8443}),
	)

	It("gives the value to each port that the webhooks call", func() {
		Expect(TemplateWebhookServicePorts(twoPorts, []int{443, 8080}, 0)).To(Equal(strings.NewReplacer(
			"targetPort: 8080", webhookPortValue, "targetPort: 9443", webhookPortValue).Replace(twoPorts)))
	})

	// Kubernetes sends the traffic of a port without a targetPort to the port it exposes.
	It("adds the value to a called port without a targetPort", func() {
		withoutTarget := strings.Replace(twoPorts, "    targetPort: 9443\n", "", 1)
		Expect(TemplateWebhookServicePorts(withoutTarget, []int{443}, 0)).To(Equal(
			strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
	})

	// A Service can expose one port number over TCP and over UDP. The webhooks call over TCP.
	It("keeps a port of another protocol that has the number of the called port", func() {
		const bothProtocols = `spec:
  ports:
  - name: quic
    port: 443
    protocol: UDP
    targetPort: 8443
  - name: webhook
    port: 443
    protocol: TCP
    targetPort: 9443
  - name: plain
    port: 443
    targetPort: 9443
`
		Expect(TemplateWebhookServicePorts(bothProtocols, []int{443}, 0)).To(Equal(
			strings.ReplaceAll(bothProtocols, "targetPort: 9443", webhookPortValue)))
	})

	It("keeps every port when only a port of another protocol has the number of the called port", func() {
		udpOnly := strings.Replace(twoPorts, "protocol: TCP", "protocol: UDP", 1)
		Expect(TemplateWebhookServicePorts(udpOnly, []int{443}, 0)).To(Equal(udpOnly))
	})

	It("changes only the ports of the Service, not the same words in an annotation", func() {
		annotation := `metadata:
  annotations:
    crew.testproject.org/note: |-
      - port: 443
      port: 443
      targetPort: 9443
`
		Expect(TemplateWebhookServicePorts(annotation+twoPorts, []int{443}, 0)).To(Equal(
			annotation + strings.Replace(twoPorts, "targetPort: 9443", webhookPortValue, 1)))
		// Also when every port gets the value.
		Expect(TemplateWebhookServicePorts(annotation+twoPorts, nil, 0)).To(Equal(annotation + strings.NewReplacer(
			"targetPort: 8080", webhookPortValue, "targetPort: 9443", webhookPortValue).Replace(twoPorts)))
	})

	DescribeTable("keeps a named targetPort",
		func(name string) {
			named := strings.Replace(twoPorts, "targetPort: 9443", "targetPort: "+name, 1)
			Expect(TemplateWebhookServicePorts(named, []int{443}, 0)).To(Equal(named))
			// Also when every port gets the value.
			Expect(TemplateWebhookServicePorts(named, nil, 0)).To(Equal(
				strings.Replace(named, "targetPort: 8080", webhookPortValue, 1)))
		},
		Entry("a name", "webhook-server"),
		Entry("a name that starts with a digit", "9tls"),
	)
})
