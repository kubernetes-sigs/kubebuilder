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
	"maps"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

var _ = Describe("ServiceMonitor", func() {
	Context("what happens to an existing file", func() {
		var serviceMonitor *ServiceMonitor

		BeforeEach(func() {
			serviceMonitor = &ServiceMonitor{
				OutputDir:   helmChartOutputDir,
				ServiceName: testMetricsService,
			}
			serviceMonitor.InjectProjectName("test-project")
		})

		It("preserves an existing file (SkipFile) when Force is false", func() {
			serviceMonitor.Force = false
			Expect(serviceMonitor.SetTemplateDefaults()).To(Succeed())
			Expect(serviceMonitor.IfExistsAction).To(Equal(machinery.SkipFile))
		})

		It("overwrites (OverwriteFile) when Force is true", func() {
			serviceMonitor.Force = true
			Expect(serviceMonitor.SetTemplateDefaults()).To(Succeed())
			Expect(serviceMonitor.IfExistsAction).To(Equal(machinery.OverwriteFile))
		})
	})

	Context("the ServiceMonitor rendered by Helm", func() {
		// render renders the ServiceMonitor with the given prometheus labels and annotations.
		render := func(labels, annotations map[string]any, selector ...string) string {
			rendered := renderChart(map[string]any{
				valuesKeyMetrics: map[string]any{valuesKeyEnabled: true, valuesKeySecure: false},
				valuesKeyPrometheus: map[string]any{
					valuesKeyEnabled: true, valuesKeyLabels: labels, "annotations": annotations,
				},
			}, &ServiceMonitor{
				OutputDir:   helmChartOutputDir,
				ServiceName: testMetricsService,
				Selector:    selector,
			})
			return rendered["templates/prometheus/controller-manager-metrics-monitor.yaml"]
		}

		It("renders no annotations key and no blank line when the values set only null entries", func() {
			monitor := render(map[string]any{teamLabelKey: nil}, map[string]any{"crew.testproject.org/note": nil})

			Expect(monitor).NotTo(ContainSubstring("annotations:"))
			Expect(monitor).NotTo(MatchRegexp(`(?m)^[ \t]+$`), "got a whitespace-only line:\n%s", monitor)
			Expect(decodeRendered(monitor).Metadata.Labels).To(Equal(withControlPlane(chartLabels)))
		})

		It("renders the labels and annotations the values set, as strings", func() {
			monitor := render(map[string]any{teamLabelKey: teamDeck}, map[string]any{"crew.testproject.org/size": "3"})

			object := decodeRendered(monitor)
			wantLabels := withControlPlane(chartLabels)
			wantLabels[teamLabelKey] = teamDeck
			Expect(object.Metadata.Labels).To(Equal(wantLabels))
			Expect(object.Metadata.Annotations).To(Equal(map[string]string{"crew.testproject.org/size": "3"}))
		})

		It("replaces a label of the chart with the value set", func() {
			monitor := render(map[string]any{"app.kubernetes.io/managed-by": "argocd", controlPlaneKey: "operator"}, nil)

			wantLabels := withControlPlane(chartLabels)
			wantLabels["app.kubernetes.io/managed-by"] = "argocd"
			wantLabels[controlPlaneKey] = "operator"
			Expect(decodeRendered(monitor).Metadata.Labels).To(Equal(wantLabels))
		})

		DescribeTable("selects the metrics Service",
			func(selector []string, want map[string]string) {
				Expect(decodeRendered(render(nil, nil, selector...)).Spec.Selector.MatchLabels).To(Equal(want))
			},
			Entry("by the labels it is given", []string{templatedNameSelector, controlPlaneSelector},
				withControlPlane(map[string]string{nameLabelKey: testChartName})),
			Entry("by a label of the project", []string{"crew.testproject.org/team: deck"},
				map[string]string{teamLabelKey: teamDeck}),
			Entry("by the scaffolded labels when it is given none", nil,
				withControlPlane(map[string]string{nameLabelKey: testChartName})),
		)

		DescribeTable("verifies the metrics certificate only when the manager serves the one from cert-manager",
			func(hasMetricsCertificate, certManagerEnabled, wantVerified bool) {
				rendered := renderChart(map[string]any{
					valuesKeyMetrics:    map[string]any{valuesKeyEnabled: true, valuesKeySecure: true},
					valuesKeyPrometheus: map[string]any{valuesKeyEnabled: true},
					"certManager":       map[string]any{valuesKeyEnabled: certManagerEnabled},
				}, &ServiceMonitor{
					OutputDir:             helmChartOutputDir,
					ServiceName:           testMetricsService,
					HasMetricsCertificate: hasMetricsCertificate,
				})
				monitor := rendered["templates/prometheus/controller-manager-metrics-monitor.yaml"]

				decodeRendered(monitor)
				if wantVerified {
					Expect(monitor).To(ContainSubstring("name: metrics-server-cert"))
					Expect(monitor).NotTo(ContainSubstring("insecureSkipVerify"))
				} else {
					Expect(monitor).To(ContainSubstring("insecureSkipVerify: true"))
					Expect(monitor).NotTo(ContainSubstring("metrics-server-cert"))
				}
			},
			Entry("mounted, with cert-manager", true, true, true),
			Entry("mounted, without cert-manager", true, false, false),
			Entry("not mounted, with cert-manager", false, true, false),
			Entry("not mounted, without cert-manager", false, false, false),
		)
	})
})

// withControlPlane returns a copy of labels with the control-plane label of the manager.
func withControlPlane(labels map[string]string) map[string]string {
	result := maps.Clone(labels)
	result[controlPlaneKey] = controllerManager
	return result
}
