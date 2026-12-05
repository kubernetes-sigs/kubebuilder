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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"sigs.k8s.io/yaml"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

const helmChartOutputDir = "dist"

// policyValues turn on the NetworkPolicies and set the ports they open.
var policyValues = map[string]any{
	"networkPolicy":  map[string]any{valuesKeyEnabled: true},
	valuesKeyMetrics: map[string]any{valuesKeyEnabled: true, valuesKeyPort: 8443},
	"webhook":        map[string]any{valuesKeyEnabled: true, valuesKeyPort: 9443},
}

// scaffoldedSelector is the selector of the manager pods of the test project.
var scaffoldedSelector = map[string]string{nameLabelKey: testChartName, controlPlaneKey: controllerManager}

var _ = Describe("NetworkPolicy", func() {
	Context("the file path and what happens to an existing file", func() {
		var networkPolicy *NetworkPolicy

		BeforeEach(func() {
			networkPolicy = &NetworkPolicy{
				OutputDir: helmChartOutputDir,
				Force:     true,
			}
			networkPolicy.InjectProjectName("test-project")
		})

		It("should write to templates/network-policy/allow-metrics-traffic.yaml in the output dir", func() {
			err := networkPolicy.SetTemplateDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(networkPolicy.Path).To(Equal("dist/chart/templates/network-policy/allow-metrics-traffic.yaml"))
		})

		It("should use the dist output dir when none is set", func() {
			networkPolicy.OutputDir = ""
			err := networkPolicy.SetTemplateDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(networkPolicy.Path).To(Equal("dist/chart/templates/network-policy/allow-metrics-traffic.yaml"))
		})

		It("should overwrite an existing file when Force is true", func() {
			err := networkPolicy.SetTemplateDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(networkPolicy.IfExistsAction).To(Equal(machinery.OverwriteFile))
		})

		It("should keep an existing file when Force is false", func() {
			networkPolicy.Force = false
			err := networkPolicy.SetTemplateDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(networkPolicy.IfExistsAction).To(Equal(machinery.SkipFile))
		})

		DescribeTable("should render a policy with the Helm labels and the port it opens",
			func(webhook bool, file, name, port, turnedOff string) {
				policy := &NetworkPolicy{OutputDir: helmChartOutputDir, Webhook: webhook}
				Expect(policy.SetTemplateDefaults()).To(Succeed())
				Expect(policy.Path).To(Equal("dist/chart/templates/network-policy/" + file))

				rendered := renderChart(policyValues, policy)["templates/network-policy/"+file]
				Expect(rendered).To(ContainSubstring("kind: NetworkPolicy"))
				Expect(rendered).To(ContainSubstring("  name: " + name + "\n"))
				Expect(decodeRendered(rendered).Metadata.Labels).To(Equal(chartLabels))
				Expect(rendered).To(ContainSubstring("        - port: " + port + "\n"))

				off := renderChart(map[string]any{
					"networkPolicy": map[string]any{valuesKeyEnabled: true},
					turnedOff:       map[string]any{valuesKeyEnabled: false},
				}, policy)["templates/network-policy/"+file]
				Expect(strings.TrimSpace(off)).To(BeEmpty(), "%s.enabled=false turns the policy off", turnedOff)
			},
			Entry("the metrics policy", false, "allow-metrics-traffic.yaml", "release-test-project-allow-metrics-traffic",
				"8443", valuesKeyMetrics),
			Entry("the webhook policy", true, "allow-webhook-traffic.yaml", "release-test-project-allow-webhook-traffic",
				"9443", "webhook"),
		)

		It("should select the manager pods by the matchExpressions of the Deployment selector too", func() {
			render := func(policy *NetworkPolicy) string {
				policy.OutputDir = helmChartOutputDir
				file := "allow-metrics-traffic.yaml"
				if policy.Webhook {
					file = "allow-webhook-traffic.yaml"
				}
				return renderChart(policyValues, policy)["templates/network-policy/"+file]
			}
			tierIn := []string{"- key: tier", "  operator: In", "  values:", "  - backend"}
			const tierInAndControlPlane = `  podSelector:
    matchExpressions:
    - key: tier
      operator: In
      values:
      - backend
    matchLabels:
      control-plane: controller-manager
  policyTypes:
`
			// With no matchLabels given, the policy selects by the matchExpressions alone.
			const tierExistsOnly = `  podSelector:
    matchExpressions:
    - key: tier
      operator: Exists
  policyTypes:
`

			for _, webhook := range []bool{false, true} {
				Expect(render(&NetworkPolicy{
					Webhook: webhook, PodSelector: []string{controlPlaneSelector}, PodSelectorExpressions: tierIn,
				})).To(ContainSubstring(tierInAndControlPlane))
			}
			Expect(render(&NetworkPolicy{PodSelectorExpressions: []string{"- key: tier", "  operator: Exists"}})).To(
				ContainSubstring(tierExistsOnly))
		})

		DescribeTable("should select the manager pods by the given selector when rendered by Helm",
			func(webhook bool, file string, podSelector []string, want map[string]string) {
				rendered := renderChart(policyValues,
					&NetworkPolicy{OutputDir: helmChartOutputDir, Webhook: webhook, PodSelector: podSelector})

				var policy struct {
					Spec struct {
						PodSelector struct {
							MatchLabels map[string]string `json:"matchLabels"`
						} `json:"podSelector"`
					} `json:"spec"`
				}
				Expect(yaml.Unmarshal([]byte(rendered["templates/network-policy/"+file]), &policy)).To(Succeed())
				Expect(policy.Spec.PodSelector.MatchLabels).To(Equal(want))
			},
			Entry("metrics policy, control-plane and the name of the chart",
				false, "allow-metrics-traffic.yaml",
				[]string{templatedNameSelector, controlPlaneSelector}, scaffoldedSelector),
			Entry("webhook policy, control-plane and the name of the chart",
				true, "allow-webhook-traffic.yaml",
				[]string{templatedNameSelector, controlPlaneSelector}, scaffoldedSelector),
			Entry("metrics policy, a literal name label from a namePrefix that is not the project name",
				false, "allow-metrics-traffic.yaml",
				[]string{`app.kubernetes.io/name: fleet`, controlPlaneSelector},
				map[string]string{nameLabelKey: "fleet", controlPlaneKey: controllerManager}),
			Entry("metrics policy, the scaffolded labels when no selector is given",
				false, "allow-metrics-traffic.yaml", nil, scaffoldedSelector),
		)

		It("should render Helm template syntax through machinery", func() {
			cfg := cfgv3.New()
			Expect(cfg.SetProjectName("test-project")).To(Succeed())

			fs := afero.NewMemMapFs()
			scaffold := machinery.NewScaffold(machinery.Filesystem{FS: fs}, machinery.WithConfig(cfg))
			err := scaffold.Execute(&NetworkPolicy{
				OutputDir: helmChartOutputDir,
			}, &NetworkPolicy{
				Webhook:   true,
				OutputDir: helmChartOutputDir,
			})
			Expect(err).NotTo(HaveOccurred())

			content, err := afero.ReadFile(fs, "dist/chart/templates/network-policy/allow-metrics-traffic.yaml")
			Expect(err).NotTo(HaveOccurred())
			metricsPolicy := string(content)

			content, err = afero.ReadFile(fs, "dist/chart/templates/network-policy/allow-webhook-traffic.yaml")
			Expect(err).NotTo(HaveOccurred())
			webhookPolicy := string(content)

			Expect(metricsPolicy).To(ContainSubstring(
				"{{- if and .Values.networkPolicy.enabled .Values.metrics.enabled }}"))
			Expect(metricsPolicy).To(ContainSubstring(`{{ include "test-project.name" . | quote }}`))
			Expect(metricsPolicy).To(ContainSubstring(
				`name: {{ include "test-project.resourceName" (dict "suffix" "allow-metrics-traffic" "context" $) }}`))
			Expect(metricsPolicy).To(ContainSubstring("port: {{ .Values.metrics.port }}"))

			Expect(webhookPolicy).To(ContainSubstring(
				"{{- if and .Values.networkPolicy.enabled .Values.webhook.enabled }}"))
			Expect(webhookPolicy).To(ContainSubstring(`{{ include "test-project.name" . | quote }}`))
			Expect(webhookPolicy).To(ContainSubstring(
				`name: {{ include "test-project.resourceName" (dict "suffix" "allow-webhook-traffic" "context" $) }}`))
			Expect(webhookPolicy).To(ContainSubstring("port: {{ .Values.webhook.port }}"))
		})
	})
})
