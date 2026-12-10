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

package templater

import (
	"encoding/json"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
	charttemplates "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates/chart-templates"
)

const webhookMatchLabelsKey = "matchLabels"

func tryRenderWebhookChart(templated string, valuesYAML string) (string, error) {
	project := machinery.ProjectNameMixin{ProjectName: testProjectName}
	c := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: testProjectName, Version: "0.1.0"},
		Templates: []*chart.File{
			{Name: "templates/_helpers.tpl", Data: chartFile(&charttemplates.HelmHelpers{ProjectNameMixin: project})},
			{Name: "templates/_labels.tpl", Data: chartFile(&charttemplates.HelmLabels{ProjectNameMixin: project})},
			{Name: "templates/webhook.yaml", Data: []byte(templated)},
		},
	}

	var values map[string]any
	if err := yaml.Unmarshal([]byte(valuesYAML), &values); err != nil {
		return "", fmt.Errorf("unmarshal values: %w", err)
	}

	opts := chartutil.ReleaseOptions{Name: "release", Namespace: "ns"}
	renderValues, err := chartutil.ToRenderValues(c, values, opts, nil)
	if err != nil {
		return "", fmt.Errorf("build render values: %w", err)
	}
	out, err := engine.Render(c, renderValues)
	if err != nil {
		return "", fmt.Errorf("render chart: %w", err)
	}
	return out[testProjectName+"/templates/webhook.yaml"], nil
}

func renderWebhookChart(templated string, valuesYAML string) (string, map[string]any) {
	rendered, err := tryRenderWebhookChart(templated, valuesYAML)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "template:\n%s", templated)
	if strings.TrimSpace(rendered) == "" {
		return rendered, nil
	}

	// Strict decoding fails on duplicate YAML keys or malformed indentation.
	data, err := yaml.YAMLToJSONStrict([]byte(rendered))
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), rendered)

	var decoded map[string]any
	ExpectWithOffset(1, json.Unmarshal(data, &decoded)).To(Succeed())
	return rendered, decoded
}

func parseUnstructuredYAML(rawYAML string) *unstructured.Unstructured {
	var obj map[string]any
	ExpectWithOffset(1, yaml.Unmarshal([]byte(rawYAML), &obj)).To(Succeed())
	return &unstructured.Unstructured{Object: obj}
}

var _ = Describe("Webhook admission settings rendering", func() {
	var t *Templater

	BeforeEach(func() {
		t = NewTemplater(testProjectName, testProjectName, testProjectName+"-system", nil)
	})

	DescribeTable("renders custom admission settings for both Validating and Mutating webhooks",
		func(kind, suffix string) {
			rawYAML := fmt.Sprintf(`apiVersion: admissionregistration.k8s.io/v1
kind: %s
metadata:
  name: %s-%s
webhooks:
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: %s-webhook-service
      namespace: %s-system
      path: /validate
  failurePolicy: Fail
  name: vfoo.kb.io
  sideEffects: None
`, kind, testProjectName, suffix, testProjectName, testProjectName)

			resource := parseUnstructuredYAML(rawYAML)
			templated := t.ApplyHelmSubstitutions(rawYAML, resource)

			// 1. Default values (all optional admission fields unset or null): omitted cleanly.
			_, decodedDefault := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: null
`)
			webhooksDefault := decodedDefault["webhooks"].([]any)
			Expect(webhooksDefault).To(HaveLen(1))
			w0 := webhooksDefault[0].(map[string]any)
			Expect(w0).NotTo(HaveKey(appliers.WebhookFieldNamespaceSelector))
			Expect(w0).NotTo(HaveKey(appliers.WebhookFieldObjectSelector))
			Expect(w0).NotTo(HaveKey(appliers.WebhookFieldMatchConditions))
			Expect(w0).NotTo(HaveKey(appliers.WebhookFieldTimeoutSeconds))

			// 2. Custom values: all four admission fields render accurately.
			_, decodedCustom := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  namespaceSelector:
    matchExpressions:
    - key: kubernetes.io/metadata.name
      operator: NotIn
      values:
      - kube-system
  objectSelector:
    matchLabels:
      env: prod
  matchConditions:
  - name: exclude-leases
    expression: "!(request.resource.group == 'coordination.k8s.io')"
  timeoutSeconds: 15
`)
			webhooksCustom := decodedCustom["webhooks"].([]any)
			Expect(webhooksCustom).To(HaveLen(1))
			wc := webhooksCustom[0].(map[string]any)
			Expect(wc).To(HaveKey(appliers.WebhookFieldNamespaceSelector))
			Expect(wc).To(HaveKey(appliers.WebhookFieldObjectSelector))
			Expect(wc).To(HaveKey(appliers.WebhookFieldMatchConditions))
			Expect(wc[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", 15))

			// 3. Valid boundary timeoutSeconds values (1 and 30) render as clean integers.
			for _, boundary := range []int{1, 30} {
				_, decodedBoundary := renderWebhookChart(templated, fmt.Sprintf(`
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: %d
`, boundary))
				wb := decodedBoundary["webhooks"].([]any)[0].(map[string]any)
				Expect(wb[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", boundary))
			}

			// 4. Invalid timeoutSeconds values fail rendering explicitly.
			for _, invalidTimeout := range []string{"0", "-1", "31", "1.5", `"abc"`, `"15"`, "true", "{}", "[]"} {
				_, err := tryRenderWebhookChart(templated, fmt.Sprintf(`
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: %s
`, invalidTimeout))
				Expect(err).To(HaveOccurred(), "expected timeoutSeconds=%s to fail rendering", invalidTimeout)
				Expect(err.Error()).To(ContainSubstring("webhook.timeoutSeconds must be an integer between 1 and 30"))
			}

			// 5. Empty string timeoutSeconds is omitted cleanly.
			_, decodedEmptyTimeout := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: ""
`)
			we := decodedEmptyTimeout["webhooks"].([]any)[0].(map[string]any)
			Expect(we).NotTo(HaveKey(appliers.WebhookFieldTimeoutSeconds))

			// 6. Disabled webhook or empty webhook map renders empty output without error.
			renderedDisabled, decodedDisabled := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: false
`)
			Expect(strings.TrimSpace(renderedDisabled)).To(BeEmpty())
			Expect(decodedDisabled).To(BeNil())

			renderedEmptyMap, decodedEmptyMap := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook: {}
`)
			Expect(strings.TrimSpace(renderedEmptyMap)).To(BeEmpty())
			Expect(decodedEmptyMap).To(BeNil())
		},
		Entry("ValidatingWebhookConfiguration", common.KindValidatingWebhook, "validating-webhook-configuration"),
		Entry("MutatingWebhookConfiguration", common.KindMutatingWebhook, "mutating-webhook-configuration"),
	)

	It("preserves controller-tools patched fields on one webhook while templating an unpatched sibling", func() {
		rawYAML := fmt.Sprintf(`apiVersion: admissionregistration.k8s.io/v1
kind: %s
metadata:
  name: %s-validating-webhook-configuration
webhooks:
- admissionReviewVersions:
  - v1
  failurePolicy: Fail
  name: vpatched.kb.io
  namespaceSelector:
    matchLabels:
      pinned: "yes"
  timeoutSeconds: 5
  sideEffects: None
- admissionReviewVersions:
  - v1
  failurePolicy: Fail
  name: vunpatched.kb.io
  sideEffects: None
`, common.KindValidatingWebhook, testProjectName)

		resource := parseUnstructuredYAML(rawYAML)
		templated := t.ApplyHelmSubstitutions(rawYAML, resource)

		_, decoded := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  objectSelector:
    matchLabels:
      tier: api
`)

		webhooks := decoded["webhooks"].([]any)
		Expect(webhooks).To(HaveLen(2))

		patched := webhooks[0].(map[string]any)
		Expect(patched["name"]).To(Equal("vpatched.kb.io"))
		Expect(patched[appliers.WebhookFieldNamespaceSelector]).To(Equal(map[string]any{
			webhookMatchLabelsKey: map[string]any{"pinned": "yes"},
		}))
		Expect(patched[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", 5))
		Expect(patched[appliers.WebhookFieldObjectSelector]).To(Equal(map[string]any{
			webhookMatchLabelsKey: map[string]any{"tier": "api"},
		}))

		unpatched := webhooks[1].(map[string]any)
		Expect(unpatched["name"]).To(Equal("vunpatched.kb.io"))
		Expect(unpatched).NotTo(HaveKey(appliers.WebhookFieldNamespaceSelector))
		Expect(unpatched).NotTo(HaveKey(appliers.WebhookFieldTimeoutSeconds))
		Expect(unpatched[appliers.WebhookFieldObjectSelector]).To(Equal(map[string]any{
			webhookMatchLabelsKey: map[string]any{"tier": "api"},
		}))
		for _, tc := range []struct{ key, value string }{
			{"namespaceSelector", "{matchLabels: {team: api}}"},
			{"timeoutSeconds", "20"},
		} {
			_, err := tryRenderWebhookChart(templated,
				"webhook:\n  enabled: true\n  "+tc.key+": "+tc.value+"\n")
			Expect(err).To(MatchError(ContainSubstring("webhook." + tc.key + " conflicts with")))
		}
	})

	It("rejects invalid timeoutSeconds even when every webhook already defines timeoutSeconds in config/", func() {
		rawYAML := fmt.Sprintf(`apiVersion: admissionregistration.k8s.io/v1
kind: %s
metadata:
  name: %s-validating-webhook-configuration
webhooks:
- admissionReviewVersions:
  - v1
  failurePolicy: Fail
  name: v1.kb.io
  timeoutSeconds: 10
  sideEffects: None
`, common.KindValidatingWebhook, testProjectName)

		resource := parseUnstructuredYAML(rawYAML)
		templated := t.ApplyHelmSubstitutions(rawYAML, resource)

		_, err := tryRenderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: 0
`)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("webhook.timeoutSeconds must be an integer between 1 and 30"))
	})

	It("checks admission setting types before rendering optional fields", func() {
		raw := `apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: validating-webhook-configuration
webhooks:
- name: test.kb.io
`
		templated := t.ApplyHelmSubstitutions(raw, parseUnstructuredYAML(raw))
		for _, tc := range []struct{ field, value, kind string }{
			{"namespaceSelector", "false", "map"},
			{"objectSelector", "[]", "map"},
			{"matchConditions", "{}", "slice"},
		} {
			_, err := tryRenderWebhookChart(templated,
				"webhook:\n  enabled: true\n  "+tc.field+": "+tc.value+"\n")
			Expect(err).To(MatchError(ContainSubstring("webhook." + tc.field + " must be a " + tc.kind)))
		}

		_, decoded := renderWebhookChart(templated, `
webhook:
  enabled: true
  namespaceSelector: {}
  objectSelector: null
  matchConditions: []
`)
		hook := decoded["webhooks"].([]any)[0].(map[string]any)
		Expect(hook).NotTo(HaveKey(appliers.WebhookFieldNamespaceSelector))
		Expect(hook).NotTo(HaveKey(appliers.WebhookFieldObjectSelector))
		Expect(hook).NotTo(HaveKey(appliers.WebhookFieldMatchConditions))
	})

	It("does not template a webhook kind in another API group", func() {
		raw := `apiVersion: example.test/v1
kind: MutatingWebhookConfiguration
metadata:
  name: other-resource
webhooks:
- name: example.test
`
		templated := t.ApplyHelmSubstitutions(raw, parseUnstructuredYAML(raw))
		Expect(templated).NotTo(ContainSubstring(".Values.webhook.namespaceSelector"))
		Expect(templated).NotTo(ContainSubstring("$webhookTimeout"))
	})

	It("preserves keep-chomping block scalar trailing blank lines during Helm rendering", func() {
		templated := appliers.TemplateWebhookConfiguration(`{{- if .Values.webhook.enabled }}
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: test-validating-webhook-configuration
webhooks:
- name: vfoo.kb.io
  matchConditions:
  - name: keep-newlines
    expression: |+
      true

{{- end }}
`)

		// 1. Default values (all injected fields omitted).
		_, decodedDefault := renderWebhookChart(templated, `
webhook:
  enabled: true
`)
		mcDefault := decodedDefault["webhooks"].([]any)[0].(map[string]any)[appliers.WebhookFieldMatchConditions].([]any)
		Expect(mcDefault[0].(map[string]any)["expression"]).To(Equal("true\n\n"))

		// 2. With custom namespaceSelector and timeoutSeconds.
		_, decodedCustom := renderWebhookChart(templated, `
webhook:
  enabled: true
  namespaceSelector:
    matchLabels:
      env: prod
  timeoutSeconds: 12
`)
		wCustom := decodedCustom["webhooks"].([]any)[0].(map[string]any)
		mcCustom := wCustom[appliers.WebhookFieldMatchConditions].([]any)
		Expect(mcCustom[0].(map[string]any)["expression"]).To(Equal("true\n\n"))
		Expect(wCustom[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", 12))
		Expect(wCustom[appliers.WebhookFieldNamespaceSelector]).To(Equal(map[string]any{
			webhookMatchLabelsKey: map[string]any{"env": "prod"},
		}))
	})

	It("renders cleanly when metadata annotations contain $webhookTimeout declaration text", func() {
		rawYAML := fmt.Sprintf(`apiVersion: admissionregistration.k8s.io/v1
kind: %s
metadata:
  annotations:
    example.com/note: '$webhookTimeout :='
  name: %s-validating-webhook-configuration
webhooks:
- admissionReviewVersions:
  - v1
  failurePolicy: Fail
  name: v1.kb.io
  sideEffects: None
`, common.KindValidatingWebhook, testProjectName)

		resource := parseUnstructuredYAML(rawYAML)
		templated := t.ApplyHelmSubstitutions(rawYAML, resource)

		// Enabled: renders timeoutSeconds cleanly without undefined variable errors.
		_, decoded := renderWebhookChart(templated, `
certManager:
  enabled: true
webhook:
  enabled: true
  timeoutSeconds: 15
`)
		webhooks := decoded["webhooks"].([]any)
		Expect(webhooks[0].(map[string]any)[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", 15))

		// Disabled: chart still parses cleanly without undefined variable errors.
		disabledRendered, err := tryRenderWebhookChart(templated, `
webhook:
  enabled: false
`)
		Expect(err).NotTo(HaveOccurred())
		Expect(strings.TrimSpace(disabledRendered)).To(BeEmpty())
	})
})
