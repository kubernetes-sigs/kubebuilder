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

package templates

import (
	"fmt"
	"strings"
	"text/template"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/extractor"
)

const testProjectName = "test-project"

var _ = Describe("HelmValues", func() {
	generateValues := func(values *HelmValues) string {
		GinkgoHelper()
		result, err := values.generateValues()
		Expect(err).NotTo(HaveOccurred())
		return result
	}

	// The scaffolding engine reads the body of the file as a Go template.
	It("should write {{ text of a value from config/ to values.yaml as it is", func() {
		values := &HelmValues{Extraction: &extractor.Extraction{Values: extractor.ValuesConfig{
			Manager: extractor.ManagerConfig{Args: []any{"--message=Promoting {{ .Spec.Branch }}"}},
		}}}
		values.ProjectName = testProjectName
		Expect(values.SetTemplateDefaults()).To(Succeed())

		body, err := template.New("values").Parse(values.TemplateBody)
		Expect(err).NotTo(HaveOccurred())
		var written strings.Builder
		Expect(body.Execute(&written, nil)).To(Succeed())

		Expect(written.String()).To(Equal(generateValues(values)))
		Expect(written.String()).To(ContainSubstring("--message=Promoting {{ .Spec.Branch }}"))
	})

	Describe("NetworkPolicy section", func() {
		It("should default networkPolicy.enabled to false when no NetworkPolicy resources exist", func() {
			values := &HelmValues{
				Extraction: nil,
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("networkPolicy:\n  enabled: false"))
		})

		It("should set networkPolicy.enabled to true when NetworkPolicy resources are detected", func() {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{
						HasNetworkPolicy: true,
					},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("networkPolicy:\n  enabled: true"))
		})

		It("should set networkPolicy.enabled to false when HasNetworkPolicy is false", func() {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{
						HasNetworkPolicy: false,
					},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("networkPolicy:\n  enabled: false"))
		})
	})

	Describe("Prometheus section", func() {
		It("should default prometheus.enabled to false when no ServiceMonitor exists", func() {
			values := &HelmValues{Extraction: nil}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("prometheus:\n  enabled: false"))
		})

		It("should set prometheus.enabled to true when a ServiceMonitor is detected", func() {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{
						HasPrometheus: true,
					},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("prometheus:\n  enabled: true"))
		})

		It("should document the optional labels and annotations keys as commented placeholders", func() {
			values := &HelmValues{Extraction: nil}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("prometheus:\n  enabled: false\n\n" +
				"  ## Custom ServiceMonitor labels\n  ##\n  # labels: {}\n\n" +
				"  ## Custom ServiceMonitor annotations\n  ##\n  # annotations: {}\n"))
		})
	})

	Describe("CRD section", func() {
		crdValues := func() *HelmValues {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{HasCRDs: true},
				},
			}
			values.ProjectName = testProjectName
			return values
		}

		It("should document the optional labels and annotations keys as commented placeholders", func() {
			result := generateValues(crdValues())

			Expect(result).To(ContainSubstring("crd:\n" +
				"  # Install CRDs with the chart\n  enabled: true\n" +
				"  # Keep CRDs when uninstalling\n  keep: true\n\n" +
				"  ## Custom CRD annotations\n" +
				"  ## Note: a value for helm.sh/resource-policy replaces the one that keep sets\n" +
				"  ##\n  # annotations: {}\n\n" +
				"  ## Custom CRD labels\n  ##\n  # labels: {}\n"))
		})

		It("should set no labels or annotations by default", func() {
			var rendered map[string]any
			Expect(yaml.Unmarshal([]byte(generateValues(crdValues())), &rendered)).To(Succeed())

			Expect(rendered["crd"]).To(Equal(map[string]any{"enabled": true, "keep": true}))
		})
	})

	Describe("ServiceAccount section", func() {
		It("should enable the ServiceAccount and set no name, labels or annotations", func() {
			values := &HelmValues{Extraction: nil}
			values.ProjectName = testProjectName

			var rendered map[string]any
			Expect(yaml.Unmarshal([]byte(generateValues(values)), &rendered)).To(Succeed())

			Expect(rendered["serviceAccount"]).To(Equal(map[string]any{"enabled": true}))
		})
	})

	Describe("Metrics section", func() {
		It("should default metrics.secure to true when there is no extraction", func() {
			values := &HelmValues{Extraction: nil}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("  secure: true"))
		})

		It("should default metrics.secure to true when the manager does not set the arg", func() {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{
						HasMetrics: true,
					},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("  secure: true"))
		})

		It("should set metrics.secure to false when the manager serves plain HTTP", func() {
			insecure := false
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{
						HasMetrics:    true,
						MetricsSecure: &insecure,
					},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring("  secure: false"))
		})
	})

	Describe("RoleNamespaces rendering", func() {
		Context("when no roleNamespaces are detected", func() {
			It("should not include roleNamespaces section when Extraction is nil", func() {
				values := &HelmValues{
					Extraction: nil,
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).NotTo(ContainSubstring("roleNamespaces:"))
				Expect(result).To(ContainSubstring("rbac:"))
			})

			It("should not include roleNamespaces section when roleNamespaces is nil", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							RoleNamespaces: nil,
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).NotTo(ContainSubstring("roleNamespaces:"))
				Expect(result).To(ContainSubstring("rbac:"))
				Expect(result).To(ContainSubstring("namespaced: false"))
				Expect(result).To(ContainSubstring("helpers:"))
			})

			It("should not include roleNamespaces section when roleNamespaces is empty", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							RoleNamespaces: map[string]string{},
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).NotTo(ContainSubstring("roleNamespaces:"))
				Expect(result).To(ContainSubstring("rbac:"))
				Expect(result).To(ContainSubstring("namespaced: false"))
				Expect(result).To(ContainSubstring("helpers:"))
			})
		})

		Context("when roleNamespaces are detected", func() {
			It("should include roleNamespaces section with single mapping", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							RoleNamespaces: map[string]string{
								"leader-election-role": "test-namespace",
							},
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).To(ContainSubstring("roleNamespaces:"))
				Expect(result).To(ContainSubstring(`"leader-election-role": "test-namespace"`))
				Expect(result).To(ContainSubstring("Multi-namespace RBAC role mappings"))
			})

			It("should include roleNamespaces section with multiple mappings", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							RoleNamespaces: map[string]string{
								"leader-election-role": "namespace-1",
								"manager-role":         "namespace-2",
							},
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).To(ContainSubstring("roleNamespaces:"))
				Expect(result).To(ContainSubstring(`"leader-election-role": "namespace-1"`))
				Expect(result).To(ContainSubstring(`"manager-role": "namespace-2"`))
				Expect(result).To(ContainSubstring("Multi-namespace RBAC role mappings"))
			})

			It("should quote keys and values to prevent YAML type coercion", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							RoleNamespaces: map[string]string{
								"role-1": "true",
								"role-2": "false",
								"123":    "numeric-namespace",
							},
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				// Verify values are quoted (prevent "true" -> true boolean)
				Expect(result).To(ContainSubstring(`"role-1": "true"`))
				Expect(result).To(ContainSubstring(`"role-2": "false"`))
				// Verify numeric keys are quoted (prevent 123 -> integer key)
				Expect(result).To(ContainSubstring(`"123": "numeric-namespace"`))
			})
		})
	})

	Describe("Custom ports extraction", func() {
		DescribeTable("writes the ports and the health probe address that the manager flags of the project set",
			func(metricsPort, webhookPort int, healthProbeBindAddress string, wantMetrics, wantWebhook int,
				wantHealthProbe string,
			) {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							HasMetrics:             true,
							HasWebhooks:            true,
							MetricsPort:            metricsPort,
							WebhookPort:            webhookPort,
							HealthProbeBindAddress: healthProbeBindAddress,
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(extractSection(result, "metrics:")).To(
					ContainSubstring(fmt.Sprintf("port: %d", wantMetrics)))
				Expect(extractSection(result, "webhook:")).To(
					ContainSubstring(fmt.Sprintf("port: %d", wantWebhook)))
				Expect(result).To(ContainSubstring(
					fmt.Sprintf("\n  healthProbeBindAddress: %q\n", wantHealthProbe)))
			},
			Entry("default ports", 0, 0, ":8081", 8443, 9443, ":8081"),
			Entry("custom metrics port", 8080, 0, ":8081", 8080, 9443, ":8081"),
			Entry("custom webhook port", 0, 9090, ":8081", 8443, 9090, ":8081"),
			Entry("custom health probe port", 0, 0, ":9091", 8443, 9443, ":9091"),
			Entry("health probe address with a host", 0, 0, "localhost:9440", 8443, 9443, "localhost:9440"),
			Entry("no health probe flag in the project", 0, 0, "", 8443, 9443, ""),
			Entry("all custom ports", 8888, 9999, ":7777", 8888, 9999, ":7777"),
		)

		It("should name the manager's own default port when the project passes no health probe flag", func() {
			values := &HelmValues{
				Extraction: &extractor.Extraction{
					Features: extractor.FeatureSet{HealthProbeDefaultPort: 9440},
				},
			}
			values.ProjectName = testProjectName

			result := generateValues(values)

			Expect(result).To(ContainSubstring(
				"\n  ## Empty: no flag, the manager's default :9440. \"0\": turns the server"))
			Expect(result).To(ContainSubstring("\n  healthProbeBindAddress: \"\"\n"))
		})

		Context("when the project has no webhooks or metrics", func() {
			It("should still emit the health probe bind address", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							HasMetrics:             false,
							HasWebhooks:            false,
							HealthProbeBindAddress: ":8081",
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).To(ContainSubstring("\n  healthProbeBindAddress: \":8081\"\n"))
			})

			It("should emit the webhook section disabled so templates can reference webhook.enabled", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							HasMetrics:  false,
							HasWebhooks: false,
						},
					},
				}
				values.ProjectName = testProjectName

				result := generateValues(values)

				webhookSection := extractSection(result, "webhook:")
				Expect(webhookSection).To(ContainSubstring("enabled: false"))
				Expect(webhookSection).To(ContainSubstring("port: 9443"))
				Expect(webhookSection).NotTo(ContainSubstring("# namespaceSelector:"))
				Expect(webhookSection).NotTo(ContainSubstring("# objectSelector:"))
				Expect(webhookSection).NotTo(ContainSubstring("# matchConditions:"))
				Expect(webhookSection).NotTo(ContainSubstring("# timeoutSeconds: 10"))
			})

			It("should emit commented admission webhook settings when webhooks are enabled", func() {
				values := &HelmValues{
					Extraction: &extractor.Extraction{
						Features: extractor.FeatureSet{
							HasWebhooks:          true,
							HasAdmissionWebhooks: true,
							WebhookPort:          9443,
						},
					},
				}
				values.ProjectName = testProjectName

				result := values.generateValues()

				webhookSection := extractSection(result, "webhook:")
				Expect(webhookSection).To(ContainSubstring("enabled: true"))
				Expect(webhookSection).To(ContainSubstring("port: 9443"))
				Expect(webhookSection).NotTo(ContainSubstring("# namespaceSelector:"))
				Expect(webhookSection).NotTo(ContainSubstring("# objectSelector:"))
				Expect(webhookSection).NotTo(ContainSubstring("# matchConditions:"))
				Expect(webhookSection).To(ContainSubstring("# timeoutSeconds: 10"))
			})
		})

		Context("health probe bind address placement", func() {
			It("should nest healthProbeBindAddress under the manager section with the default address", func() {
				values := &HelmValues{}
				values.ProjectName = testProjectName

				result := generateValues(values)

				Expect(result).To(ContainSubstring("\n  healthProbeBindAddress: \":8081\"\n"))
				Expect(result).NotTo(ContainSubstring("\nhealthProbeBindAddress:"))
				Expect(result).NotTo(ContainSubstring("healthProbe:"))
			})
		})
	})
})

// extractSection extracts a section from values.yaml for better error messages.
func extractSection(content, sectionName string) string {
	lines := strings.Split(content, "\n")
	var section []string
	inSection := false

	for _, line := range lines {
		if strings.Contains(line, sectionName) {
			inSection = true
		}
		if inSection {
			section = append(section, line)
			// Stop at next major section (starts at column 0, not indented)
			if len(section) > 1 && len(line) > 0 && line[0] != ' ' && line[0] != '#' {
				break
			}
			if len(section) > 50 {
				break
			}
		}
	}
	return strings.Join(section, "\n")
}
