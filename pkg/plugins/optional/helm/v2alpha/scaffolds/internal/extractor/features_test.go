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

package extractor

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var _ = Describe("FeaturesExtractor", func() {
	var featuresExtractor *FeaturesExtractor

	BeforeEach(func() {
		featuresExtractor = &FeaturesExtractor{}
	})

	deploymentWithManagerArgs := func(args ...string) *unstructured.Unstructured {
		argsList := make([]any, len(args))
		for i, a := range args {
			argsList[i] = a
		}
		return makeDeployment(deploymentOpts{
			containers: []map[string]any{{
				keyName:  valManager,
				keyImage: valControllerImage,
				keyArgs:  argsList,
			}},
		})
	}

	detect := func(deployment *unstructured.Unstructured) FeatureSet {
		return featuresExtractor.DetectFeatures(
			&ResourceSet{Deployment: deployment}, "test-project", "test-system")
	}

	Describe("the default ports", func() {
		It("should default all ports when there is no deployment", func() {
			features := detect(nil)

			Expect(features.HealthProbeBindAddress).To(BeEmpty())
			Expect(features.HealthProbeDefaultPort).To(Equal(8081))
			Expect(features.MetricsPort).To(Equal(8443))
			Expect(features.WebhookPort).To(Equal(9443))
		})
	})

	// Without the flag in the manifest, the manager listens on the default in its cmd/main.go,
	// and the manifest's "health" port or probes say which port that is.
	Describe("the default port of the health probe server", func() {
		manager := func(container map[string]any) *unstructured.Unstructured {
			container[keyName] = valManager
			container[keyImage] = valControllerImage
			return makeDeployment(deploymentOpts{containers: []map[string]any{container}})
		}
		healthPort := func(port int64) []any {
			return []any{map[string]any{"containerPort": port, "name": "health", "protocol": "TCP"}}
		}
		httpGet := func(path string, port any) map[string]any {
			return map[string]any{"httpGet": map[string]any{"path": path, "port": port}}
		}

		It("should be 8081 when the manager passes the flag, whatever its health port", func() {
			features := detect(manager(map[string]any{
				keyArgs:  []any{"--health-probe-bind-address=:9440"},
				keyPorts: healthPort(9440),
			}))

			Expect(features.HealthProbeDefaultPort).To(Equal(8081))
		})

		It("should be the health port when the manager does not pass the flag", func() {
			features := detect(manager(map[string]any{
				keyArgs:  []any{"--leader-elect"},
				keyPorts: healthPort(9440),
			}))

			Expect(features.HealthProbeDefaultPort).To(Equal(9440))
		})

		It("should be the probe port when the manager has neither the flag nor a health port", func() {
			features := detect(manager(map[string]any{
				"livenessProbe":  httpGet("/livez", int64(9091)),
				"readinessProbe": httpGet("/ready", int64(9091)),
			}))

			Expect(features.HealthProbeDefaultPort).To(Equal(9091))
		})

		It("should be 8081 when nothing in the manifest says which port the manager uses", func() {
			features := detect(manager(map[string]any{
				"livenessProbe": httpGet("/healthz", "health"),
			}))

			Expect(features.HealthProbeDefaultPort).To(Equal(8081))
		})

		It("should be 8081 when the flag is passed as a separate arg", func() {
			features := detect(manager(map[string]any{
				keyArgs:  []any{"--health-probe-bind-address", ":9440"},
				keyPorts: healthPort(9440),
			}))

			Expect(features.HealthProbeDefaultPort).To(Equal(8081))
		})
	})

	Describe("the health probe bind address of the manager", func() {
		It("should be empty when the bind-address arg is absent", func() {
			features := detect(deploymentWithManagerArgs("--leader-elect"))

			Expect(features.HealthProbeBindAddress).To(BeEmpty())
		})

		It("should keep the :PORT form", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=:9091"))

			Expect(features.HealthProbeBindAddress).To(Equal(":9091"))
		})

		It("should keep the host of the HOST:PORT form", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=localhost:9440"))

			Expect(features.HealthProbeBindAddress).To(Equal("localhost:9440"))
		})

		It("should keep the IPv6 [::1]:PORT form", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=[::1]:9091"))

			Expect(features.HealthProbeBindAddress).To(Equal("[::1]:9091"))
		})

		It("should be empty when the port is not numeric", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=:invalid"))

			Expect(features.HealthProbeBindAddress).To(BeEmpty())
		})

		It("should be empty when the port is out of range", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=:99999"))

			Expect(features.HealthProbeBindAddress).To(BeEmpty())
		})

		It("should keep 0, which turns the health probe server off", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=0"))

			Expect(features.HealthProbeBindAddress).To(Equal("0"))
		})

		It("should keep the all-interfaces host", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=0.0.0.0:8081"))

			Expect(features.HealthProbeBindAddress).To(Equal("0.0.0.0:8081"))
		})

		It("should keep an IPv4 host", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=127.0.0.1:9440"))

			Expect(features.HealthProbeBindAddress).To(Equal("127.0.0.1:9440"))
		})

		It("should be 0 when the address is empty, since that also turns the server off", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address="))

			Expect(features.HealthProbeBindAddress).To(Equal("0"))
		})

		It("should accept the maximum valid port 65535", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address=:65535"))

			Expect(features.HealthProbeBindAddress).To(Equal(":65535"))
		})

		It("should be empty when the flag and address are separate args", func() {
			features := detect(deploymentWithManagerArgs("--health-probe-bind-address", ":9091"))

			Expect(features.HealthProbeBindAddress).To(BeEmpty())
		})

		It("should use the first valid value when the arg is duplicated", func() {
			features := detect(deploymentWithManagerArgs(
				"--health-probe-bind-address=:9091",
				"--health-probe-bind-address=:9092",
			))

			Expect(features.HealthProbeBindAddress).To(Equal(":9091"))
		})

		It("should read the arg from the manager container, not a sidecar", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{
						keyName:  valSidecar,
						keyImage: valSidecarImage,
						keyArgs:  []any{"--health-probe-bind-address=:7070"},
					},
					{
						keyName:  valManager,
						keyImage: valControllerImage,
						keyArgs:  []any{"--health-probe-bind-address=:9091"},
					},
				},
			})

			features := detect(deployment)

			Expect(features.HealthProbeBindAddress).To(Equal(":9091"))
		})
	})

	Describe("whether the manager serves metrics over HTTPS", func() {
		It("should leave the value unset when the arg is absent", func() {
			features := detect(deploymentWithManagerArgs("--leader-elect"))

			Expect(features.MetricsSecure).To(BeNil())
		})

		It("should leave the value unset when there is no deployment", func() {
			features := detect(nil)

			Expect(features.MetricsSecure).To(BeNil())
		})

		It("should detect metrics served over plain HTTP", func() {
			features := detect(deploymentWithManagerArgs("--metrics-secure=false"))

			Expect(features.MetricsSecure).To(HaveValue(BeFalse()))
		})

		It("should detect metrics served over HTTPS", func() {
			features := detect(deploymentWithManagerArgs("--metrics-secure=true"))

			Expect(features.MetricsSecure).To(HaveValue(BeTrue()))
		})

		It("should read a bare flag as true", func() {
			features := detect(deploymentWithManagerArgs("--metrics-secure"))

			Expect(features.MetricsSecure).To(HaveValue(BeTrue()))
		})

		It("should read a separate value as true, matching boolean flag parsing", func() {
			features := detect(deploymentWithManagerArgs("--metrics-secure", "false"))

			Expect(features.MetricsSecure).To(HaveValue(BeTrue()))
		})

		It("should use the first value when the arg is duplicated", func() {
			features := detect(deploymentWithManagerArgs(
				"--metrics-secure=false",
				"--metrics-secure=true",
			))

			Expect(features.MetricsSecure).To(HaveValue(BeFalse()))
		})

		It("should read the arg from the manager container, not a sidecar", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{
						keyName:  valSidecar,
						keyImage: valSidecarImage,
						keyArgs:  []any{"--metrics-secure=true"},
					},
					{
						keyName:  valManager,
						keyImage: valControllerImage,
						keyArgs:  []any{"--metrics-secure=false"},
					},
				},
			})

			features := detect(deployment)

			Expect(features.MetricsSecure).To(HaveValue(BeFalse()))
		})
	})

	Describe("whether the manager mounts the metrics certificate", func() {
		secretVolume := func(name, secret string) map[string]any {
			return map[string]any{keyName: name, keySecret: map[string]any{keySecretName: secret}}
		}
		container := func(name, volume string) map[string]any {
			return map[string]any{keyName: name, keyVolumeMounts: []any{
				map[string]any{keyName: volume, keyMountPath: valMountMetrics},
			}}
		}

		DescribeTable("detects the mount of the metrics-server-cert Secret",
			func(volume map[string]any, containers []map[string]any, want bool) {
				features := detect(makeDeployment(deploymentOpts{volumes: []any{volume}, containers: containers}))

				Expect(features.HasMetricsCertificate).To(Equal(want))
			},
			Entry("the scaffolded volume", secretVolume(valMetricsCert, metricsCertificateSecretName),
				[]map[string]any{container(valManager, valMetricsCert)}, true),
			Entry("a volume with another name", secretVolume("tls", metricsCertificateSecretName),
				[]map[string]any{container(valManager, "tls")}, true),
			Entry("the webhook certificate only", secretVolume(valWebhookCert, valWebhookSecretName),
				[]map[string]any{container(valManager, valWebhookCert)}, false),
			Entry("a volume that no container mounts", secretVolume(valMetricsCert, metricsCertificateSecretName),
				[]map[string]any{{keyName: valManager}}, false),
			Entry("a volume that only a sidecar mounts", secretVolume(valMetricsCert, metricsCertificateSecretName),
				[]map[string]any{container(valSidecar, valMetricsCert), {keyName: valManager}}, false),
		)

		It("should be false when there is no deployment", func() {
			Expect(detect(nil).HasMetricsCertificate).To(BeFalse())
		})
	})

	Describe("the webhook port of the manager", func() {
		It("uses the webhook Service targetPort, not the exposed port, when the deployment omits it", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{{keyName: valManager, keyImage: valControllerImage}},
			})

			features := featuresExtractor.DetectFeatures(&ResourceSet{
				Deployment:            deployment,
				Services:              []*unstructured.Unstructured{newWebhookService(9443)},
				WebhookConfigurations: []*unstructured.Unstructured{newValidatingWebhookConfig()},
			}, "test-project", "test-system")

			Expect(features.WebhookPort).To(Equal(9443))
		})

		It("prefers the webhook port declared on the manager container args", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{{
					keyName:  valManager,
					keyImage: valControllerImage,
					keyArgs:  []any{"--webhook-port=9444"},
				}},
			})

			features := featuresExtractor.DetectFeatures(&ResourceSet{
				Deployment:            deployment,
				Services:              []*unstructured.Unstructured{newWebhookService(9443)},
				WebhookConfigurations: []*unstructured.Unstructured{newValidatingWebhookConfig()},
			}, "test-project", "test-system")

			Expect(features.WebhookPort).To(Equal(9444))
		})

		const (
			disabledPort = "--webhook-port=-1"
			defaultPort  = "--webhook-port=9443"
			customPort   = "--webhook-port=9444"
		)
		DescribeTable("uses the last webhook port and keeps a usable port when disabled",
			func(args []string, disabled bool, port int) {
				features := featuresExtractor.DetectFeatures(&ResourceSet{
					Deployment:            deploymentWithManagerArgs(args...),
					Services:              []*unstructured.Unstructured{newWebhookService(9555)},
					WebhookConfigurations: []*unstructured.Unstructured{newValidatingWebhookConfig()},
				}, "test-project", "test-system")

				Expect(features.HasWebhooks).To(BeTrue())
				Expect(features.WebhookDisabled).To(Equal(disabled))
				Expect(features.WebhookPort).To(Equal(port))
			},
			Entry("disabled", []string{disabledPort}, true, 9555),
			Entry("disabled by another negative port", []string{"--webhook-port=-2"}, true, 9555),
			Entry("zero uses the controller-runtime default", []string{disabledPort, "--webhook-port=0"}, false, 9443),
			Entry("disabled in octal", []string{"--webhook-port=-01"}, true, 9555),
			Entry("disabled in hexadecimal", []string{"--webhook-port=-0x1"}, true, 9555),
			Entry("disabled last", []string{defaultPort, disabledPort}, true, 9555),
			Entry("disabled with separate value", []string{defaultPort, "--webhook-port", "-1"}, true, 9555),
			Entry("enabled last", []string{disabledPort, customPort}, false, 9444),
			Entry("changed port", []string{defaultPort, customPort}, false, 9444),
		)

		It("detects a conversion webhook when no admission webhook configurations exist", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{{keyName: valManager, keyImage: valControllerImage}},
			})

			features := featuresExtractor.DetectFeatures(&ResourceSet{
				Deployment:                deployment,
				Services:                  []*unstructured.Unstructured{newWebhookService(9443)},
				CustomResourceDefinitions: []*unstructured.Unstructured{newConversionCRD()},
			}, "test-project", "test-system")

			Expect(features.HasWebhooks).To(BeTrue())
			Expect(features.WebhookPort).To(Equal(9443))
		})

		It("does not treat an unused webhook Service as a webhook", func() {
			features := featuresExtractor.DetectFeatures(&ResourceSet{
				Services: []*unstructured.Unstructured{newWebhookService(9443)},
			}, "test-project", "test-system")

			Expect(features.HasWebhooks).To(BeFalse())
		})

		It("keeps the default webhook port when the targetPort is a named port", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{{keyName: valManager, keyImage: valControllerImage}},
			})

			// A named targetPort can't be resolved to a number, so the default (9443) is kept
			// rather than the exposed Service port (443), which is not the pod's webhook port.
			features := featuresExtractor.DetectFeatures(&ResourceSet{
				Deployment:            deployment,
				Services:              []*unstructured.Unstructured{newWebhookService("webhook-server")},
				WebhookConfigurations: []*unstructured.Unstructured{newValidatingWebhookConfig()},
			}, "test-project", "test-system")

			Expect(features.WebhookPort).To(Equal(9443))
		})
	})
})

// newValidatingWebhookConfig builds a minimal ValidatingWebhookConfiguration for feature detection.
func newValidatingWebhookConfig() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		keyAPIVersion: "admissionregistration.k8s.io/v1",
		keyKind:       "ValidatingWebhookConfiguration",
		keyMetadata:   map[string]any{keyName: "test-project-validating-webhook-configuration"},
	}}
}

// newWebhookService builds a webhook Service exposing 443 and forwarding to targetPort.
// targetPort is any so tests can pass a named (string) port to exercise the numeric fallback.
func newWebhookService(targetPort any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		keyAPIVersion: "v1",
		keyKind:       "Service",
		keyMetadata:   map[string]any{keyName: "test-project-webhook-service"},
		keySpec: map[string]any{
			"ports": []any{map[string]any{
				"port":       int64(443),
				"targetPort": targetPort,
			}},
		},
	}}
}

func newConversionCRD() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		keyAPIVersion: "apiextensions.k8s.io/v1",
		keyKind:       "CustomResourceDefinition",
		keyMetadata:   map[string]any{keyName: "widgets.example.io"},
		keySpec: map[string]any{
			"conversion": map[string]any{"strategy": "Webhook"},
		},
	}}
}
