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
	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	keyName          = "name"
	keyArgs          = "args"
	keyContainers    = "containers"
	keyPorts         = "ports"
	keyContainerPort = "containerPort"
	keyReplicas      = "replicas"
	keySecretName    = "secretName"
	keyConfigMap     = "configMap"
	keyImage         = "image"
	keySecret        = "secret"
	keyVolumeMounts  = "volumeMounts"
	keyVolumes       = "volumes"
	keyMountPath     = "mountPath"
	keyAPIVersion    = "apiVersion"
	keyKind          = "kind"
	keyMetadata      = "metadata"
	keyAnnotations   = "annotations"
	keySpec          = "spec"
	keyTemplate      = "template"
	keyControlPlane  = "control-plane"

	valAppsV1            = "apps/v1"
	valDeployment        = "Deployment"
	valTestDeploy        = "test-deployment"
	valManager           = "manager"
	valControllerImage   = "controller:latest"
	valMgrImage          = "mgr:v1"
	valSidecarImage      = "side:latest"
	valCustomConfig      = "custom-config"
	valMountConfigDir    = "/config"
	valAppConfig         = "app-config"
	valAppSecret         = "app-secret"
	valMyConfig          = "my-config"
	valMySecret          = "my-secret"
	valWebhookCert       = "webhook-certs"
	valMetricsCert       = "metrics-certs"
	valWebhookSecretName = "webhook-server-cert"
	valSidecar           = "sidecar"
	valMountConfig       = "/etc/config"
	valMountCerts        = "/certs"
	valMountMetrics      = "/metrics"

	annotationDefaultContainer = "kubectl.kubernetes.io/default-container"
)

// valCustomName is a name of the manager container that is not the default one.
const valCustomName = "custom-name"

type deploymentOpts struct {
	containers  []map[string]any
	volumes     []any
	annotations map[string]string
}

func makeDeployment(opts deploymentOpts) *unstructured.Unstructured {
	podSpec := map[string]any{}
	if opts.containers != nil {
		cs := make([]any, len(opts.containers))
		for i, c := range opts.containers {
			cs[i] = c
		}
		podSpec[keyContainers] = cs
	}
	if opts.volumes != nil {
		podSpec[keyVolumes] = opts.volumes
	}
	template := map[string]any{keySpec: podSpec}
	if opts.annotations != nil {
		annotations := make(map[string]any, len(opts.annotations))
		for k, v := range opts.annotations {
			annotations[k] = v
		}
		template[keyMetadata] = map[string]any{keyAnnotations: annotations}
	}
	return &unstructured.Unstructured{
		Object: map[string]any{
			keyAPIVersion: valAppsV1,
			keyKind:       valDeployment,
			keyMetadata:   map[string]any{keyName: valTestDeploy},
			keySpec: map[string]any{
				keyTemplate: template,
			},
		},
	}
}

func podSpec(d *unstructured.Unstructured) map[string]any {
	spec, _, _ := unstructured.NestedFieldNoCopy(d.Object, keySpec, keyTemplate, keySpec)
	m, _ := spec.(map[string]any)
	return m
}

// parsedValue decodes a YAML scalar with the decoder the kustomize parser uses, so a
// fixture carries the Go type the extractor gets from a real manifest (int for an integer).
func parsedValue(scalar string) any {
	GinkgoHelper()
	var value any
	Expect(yaml.Unmarshal([]byte(scalar), &value)).To(Succeed())
	return value
}

var _ = Describe("DeploymentExtractor", func() {
	Describe("reading the manager environment", func() {
		const keyEnv = "env"
		const keyEnvFrom = "envFrom"
		It("maps the manager defaults by name and leaves the sidecar unchanged", func() {
			variables := parsedValue(`
- name: BUSYBOX_IMAGE
  value: busybox:1.36.1
- name: MEMCACHED_IMAGE
  value: memcached:1.6
- name: URL
  value: "$(BUSYBOX_IMAGE) {{ .Spec.Branch }}"
- name: A
  valueFrom:
    futureRef: {key: item, optional: false}
`)
			imports := []any{map[string]any{"prefix": "TEST_", "secretRef": map[string]any{keyName: "one"}}}
			manager := map[string]any{
				keyName:    valCustomName,
				keyEnv:     runtime.DeepCopyJSONValue(variables),
				keyEnvFrom: runtime.DeepCopyJSONValue(imports),
			}
			sidecar := map[string]any{
				keyName:    valSidecar,
				keyEnv:     runtime.DeepCopyJSONValue(variables),
				keyEnvFrom: runtime.DeepCopyJSONValue(imports),
			}
			d := makeDeployment(deploymentOpts{
				containers:  []map[string]any{sidecar, manager},
				annotations: map[string]string{annotationDefaultContainer: valCustomName},
			})
			extraction, err := NewExtractor().Extract(&ResourceSet{Deployment: d}, "test")
			Expect(err).NotTo(HaveOccurred())
			Expect(extraction.Values.Manager.Env).To(Equal(map[string]any{
				"BUSYBOX_IMAGE":   "busybox:1.36.1",
				"MEMCACHED_IMAGE": "memcached:1.6",
				"URL":             "$(BUSYBOX_IMAGE) {{ .Spec.Branch }}",
				"A":               map[string]any{"futureRef": map[string]any{"key": "item", "optional": false}},
			}))
			Expect(extraction.Values.Manager.EnvFrom).To(HaveExactElements(imports...))
			Expect(manager).NotTo(HaveKey(keyEnv))
			Expect(manager).NotTo(HaveKey(keyEnvFrom))
			Expect(sidecar).To(HaveKeyWithValue(keyEnv, variables))
			Expect(sidecar).To(HaveKeyWithValue(keyEnvFrom, imports))
		})

		It("counts only active selectors without modifying the input", func() {
			variables := parsedValue("[{name: X, valueFrom: {fieldRef: {fieldPath: metadata.name}, secretKeyRef: null}}]")
			imports := parsedValue("[{secretRef: {name: supplied}, configMapRef: null}]")
			manager := map[string]any{keyName: valManager, keyEnv: variables, keyEnvFrom: imports}
			d := makeDeployment(deploymentOpts{containers: []map[string]any{manager}})
			cfg, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(d)
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Manager.Env).To(Equal(parsedValue("{X: {fieldRef: {fieldPath: metadata.name}}}")))
			Expect(cfg.Manager.EnvFrom).To(HaveExactElements(parsedValue("{secretRef: {name: supplied}}")))
			Expect(manager[keyEnv]).To(HaveExactElements(HaveKeyWithValue("valueFrom", HaveKey("secretKeyRef"))))
			Expect(manager[keyEnvFrom]).To(HaveExactElements(HaveKey("configMapRef")))
		})

		DescribeTable("reports invalid source data without changing the Deployment",
			func(field string, input any, problem string) {
				container := map[string]any{keyName: valManager, field: input}
				before, err := yaml.Marshal(container)
				Expect(err).NotTo(HaveOccurred())
				d := makeDeployment(deploymentOpts{containers: []map[string]any{container}})
				_, err = NewExtractor().Extract(&ResourceSet{Deployment: d}, "test")
				Expect(err).To(MatchError(And(
					ContainSubstring(valTestDeploy), ContainSubstring("manager."+field), ContainSubstring(problem),
				)))
				after, err := yaml.Marshal(container)
				Expect(err).NotTo(HaveOccurred())
				Expect(after).To(Equal(before))
			},
			Entry("a source without a selector", keyEnv, parsedValue("[{name: FLAG, valueFrom: {}}]"), "one source"),
			Entry("an empty selector", keyEnv, parsedValue("[{name: FLAG, valueFrom: {secretKeyRef: {}}}]"), "secretKeyRef"),
			Entry("cleared selector", keyEnv, parsedValue("[{name: FLAG, valueFrom: {fieldRef: null}}]"), "one source"),
			Entry("cleared import", keyEnvFrom, parsedValue("[{secretRef: null}]"), "one source"),
			Entry("non-ASCII name", keyEnv, parsedValue("[{name: café}]"), "invalid name"),
			Entry("a repeat across sources", keyEnv,
				parsedValue("[{name: X}, {name: X, valueFrom: {fieldRef: {fieldPath: metadata.name}}}]"), "duplicate name"),
			Entry("non-string prefix", keyEnvFrom, parsedValue("[{prefix: 2, secretRef: {name: config}}]"), "prefix"),
			Entry("missing object name", keyEnvFrom, parsedValue("[{configMapRef: {optional: true}}]"), "name"),
		)
	})

	Describe("reading the replicas of the manager Deployment", func() {
		var (
			deployment *unstructured.Unstructured
			extractor  *DeploymentExtractor
		)

		BeforeEach(func() {
			deployment = makeDeployment(deploymentOpts{
				containers: []map[string]any{{
					keyName: valManager, keyImage: valControllerImage,
				}},
			})
			extractor = &DeploymentExtractor{}
		})

		It("should return nil when replicas is not set", func() {
			result, err := extractor.ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Manager.Replicas).To(BeNil())
		})

		It("should keep 0 replicas, which scales the manager to zero", func() {
			deployment.Object[keySpec].(map[string]any)[keyReplicas] = parsedValue("0")
			result, err := extractor.ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Manager.Replicas).NotTo(BeNil())
			Expect(*result.Manager.Replicas).To(Equal(0))
		})

		It("should return the replicas that are set", func() {
			deployment.Object[keySpec].(map[string]any)[keyReplicas] = parsedValue("3")
			result, err := extractor.ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Manager.Replicas).NotTo(BeNil())
			Expect(*result.Manager.Replicas).To(Equal(3))
		})
	})

	Describe("finding the manager container in a Deployment", func() {
		It("should return the container named 'manager' when it is first", func() {
			d := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{keyName: valManager, keyImage: valMgrImage},
				},
			})
			spec := podSpec(d)
			c := findManagerContainer(d, spec)
			Expect(c).NotTo(BeNil())
			Expect(c[keyName]).To(Equal(valManager))
		})

		It("should return the manager container even when a sidecar comes first", func() {
			d := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: valSidecarImage},
					{keyName: valManager, keyImage: valMgrImage},
				},
			})
			spec := podSpec(d)
			c := findManagerContainer(d, spec)
			Expect(c).NotTo(BeNil())
			Expect(c[keyName]).To(Equal(valManager))
		})

		It("should respect the default-container annotation", func() {
			d := makeDeployment(deploymentOpts{
				annotations: map[string]string{
					annotationDefaultContainer: "custom-manager",
				},
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: valSidecarImage},
					{keyName: "custom-manager", keyImage: valMgrImage},
				},
			})
			spec := podSpec(d)
			c := findManagerContainer(d, spec)
			Expect(c).NotTo(BeNil())
			Expect(c[keyName]).To(Equal("custom-manager"))
		})

		// An annotation may name a container that the pod does not have.
		It("should use the container named manager when the annotation names none of the containers", func() {
			d := makeDeployment(deploymentOpts{
				annotations: map[string]string{annotationDefaultContainer: "missing"},
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: valSidecarImage},
					{keyName: valManager, keyImage: valMgrImage},
				},
			})
			c := findManagerContainer(d, podSpec(d))
			Expect(c).NotTo(BeNil())
			Expect(c[keyName]).To(Equal(valManager))
		})

		// kubectl uses the first container when no annotation names another, and so does the chart.
		It("should fall back to the first container when no name matches", func() {
			d := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: valSidecarImage},
					{keyName: "other", keyImage: "other:v1"},
				},
			})
			spec := podSpec(d)
			c := findManagerContainer(d, spec)
			Expect(c).NotTo(BeNil())
			Expect(c[keyName]).To(Equal(valSidecar))
		})
	})

	Describe("removing the extracted volumes from the manager Deployment", func() {
		var ext *DeploymentExtractor

		BeforeEach(func() {
			ext = &DeploymentExtractor{}
		})

		It("should remove all custom volumes and leave an empty slice", func() {
			d := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valCustomConfig, keyConfigMap: map[string]any{keyName: valMyConfig}},
				},
				containers: []map[string]any{{
					keyName: valManager,
					keyVolumeMounts: []any{
						map[string]any{keyName: valCustomConfig, keyMountPath: valMountConfigDir},
					},
				}},
			})

			ext.RemoveExtractedFields(d)

			spec := podSpec(d)
			volumes, _, _ := unstructured.NestedFieldNoCopy(spec, "volumes")
			Expect(volumes.([]any)).To(BeEmpty())
			containers, _, _ := unstructured.NestedFieldNoCopy(spec, "containers")
			manager := containers.([]any)[0].(map[string]any)
			mounts, _, _ := unstructured.NestedFieldNoCopy(manager, keyVolumeMounts)
			Expect(mounts.([]any)).To(BeEmpty())
		})

		It("should remove custom volumes while keeping system volumes", func() {
			d := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valWebhookCert, keySecret: map[string]any{keySecretName: valWebhookSecretName}},
					map[string]any{keyName: valCustomConfig, keyConfigMap: map[string]any{keyName: valMyConfig}},
				},
				containers: []map[string]any{{
					keyName:  valManager,
					keyImage: valMgrImage,
					keyVolumeMounts: []any{
						map[string]any{keyName: valWebhookCert, keyMountPath: "/tmp/certs"},
						map[string]any{keyName: valCustomConfig, keyMountPath: valMountConfigDir},
					},
				}},
			})

			ext.RemoveExtractedFields(d)

			spec := podSpec(d)
			volumes, _, _ := unstructured.NestedFieldNoCopy(spec, "volumes")
			volumeList, ok := volumes.([]any)
			Expect(ok).To(BeTrue())
			Expect(volumeList).To(HaveLen(1))
			Expect(volumeList[0].(map[string]any)[keyName]).To(Equal(valWebhookCert))

			containers, _, _ := unstructured.NestedFieldNoCopy(spec, "containers")
			managerContainer := containers.([]any)[0].(map[string]any)
			mounts, _, _ := unstructured.NestedFieldNoCopy(managerContainer, keyVolumeMounts)
			mountList, ok := mounts.([]any)
			Expect(ok).To(BeTrue())
			Expect(mountList).To(HaveLen(1))
			Expect(mountList[0].(map[string]any)[keyName]).To(Equal(valWebhookCert))
		})

		It("should keep both metrics-certs and webhook-certs volumes", func() {
			d := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valWebhookCert},
					map[string]any{keyName: valMetricsCert},
				},
				containers: []map[string]any{{
					keyName: valManager,
					keyVolumeMounts: []any{
						map[string]any{keyName: valWebhookCert, keyMountPath: valMountCerts},
						map[string]any{keyName: valMetricsCert, keyMountPath: valMountMetrics},
					},
				}},
			})

			ext.RemoveExtractedFields(d)

			spec := podSpec(d)
			volumes, _, _ := unstructured.NestedFieldNoCopy(spec, "volumes")
			Expect(volumes.([]any)).To(HaveLen(2))
		})

		It("should only strip volume mounts from the manager container, not sidecars", func() {
			d := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valWebhookCert},
					map[string]any{keyName: valCustomConfig},
				},
				containers: []map[string]any{
					{
						keyName: valSidecar,
						keyVolumeMounts: []any{
							map[string]any{keyName: valCustomConfig, keyMountPath: valMountConfigDir},
						},
					},
					{
						keyName: valManager,
						keyVolumeMounts: []any{
							map[string]any{keyName: valWebhookCert, keyMountPath: "/tmp/certs"},
							map[string]any{keyName: valCustomConfig, keyMountPath: valMountConfigDir},
						},
					},
				},
			})

			ext.RemoveExtractedFields(d)

			spec := podSpec(d)
			containers, _, _ := unstructured.NestedFieldNoCopy(spec, "containers")
			containerList := containers.([]any)

			sidecar := containerList[0].(map[string]any)
			sidecarMounts, _, _ := unstructured.NestedFieldNoCopy(sidecar, keyVolumeMounts)
			Expect(sidecarMounts.([]any)).To(HaveLen(1), "sidecar mounts must not be touched")

			manager := containerList[1].(map[string]any)
			managerMounts, _, _ := unstructured.NestedFieldNoCopy(manager, keyVolumeMounts)
			Expect(managerMounts.([]any)).To(HaveLen(1))
			Expect(managerMounts.([]any)[0].(map[string]any)[keyName]).To(Equal(valWebhookCert))
		})

		It("should do nothing when there is no Deployment", func() {
			Expect(func() { ext.RemoveExtractedFields(nil) }).NotTo(Panic())
		})
	})

	Describe("finding the manager Deployment among the Deployments", func() {
		It("should return nil for an empty or nil slice", func() {
			Expect(FindManagerDeployment(nil)).To(BeNil())
			Expect(FindManagerDeployment([]*unstructured.Unstructured{})).To(BeNil())
		})

		It("should return the only Deployment without checking its labels, annotations or containers", func() {
			d := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})
			Expect(FindManagerDeployment([]*unstructured.Unstructured{d})).To(Equal(d))
		})

		Context("with multiple deployments", func() {
			It("should select by label control-plane=controller-manager first", func() {
				other := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valManager}}})
				winner := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: "other"}}})
				winner.SetName("winner")
				winner.SetLabels(map[string]string{keyControlPlane: "controller-manager"})

				result := FindManagerDeployment([]*unstructured.Unstructured{other, winner})
				Expect(result).To(Equal(winner))
			})

			It("should select by pod-template annotation when no label matches", func() {
				other := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valManager}}})
				winner := makeDeployment(deploymentOpts{
					annotations: map[string]string{annotationDefaultContainer: valSidecar},
					containers:  []map[string]any{{keyName: valSidecar}},
				})
				winner.SetName("winner")

				result := FindManagerDeployment([]*unstructured.Unstructured{other, winner})
				Expect(result).To(Equal(winner))
			})

			It("should select by container named manager when no label or annotation matches", func() {
				other := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})
				winner := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valManager}}})
				winner.SetName("winner")

				result := FindManagerDeployment([]*unstructured.Unstructured{other, winner})
				Expect(result).To(Equal(winner))
			})

			It("should select by name containing controller-manager when no other signal matches", func() {
				other := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})
				other.SetName("other")
				winner := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})
				winner.SetName("my-controller-manager")

				result := FindManagerDeployment([]*unstructured.Unstructured{other, winner})
				Expect(result).To(Equal(winner))
			})

			It("should return nil when multiple deployments have no identifying signals", func() {
				first := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})
				second := makeDeployment(deploymentOpts{containers: []map[string]any{{keyName: valSidecar}}})

				result := FindManagerDeployment([]*unstructured.Unstructured{first, second})
				Expect(result).To(BeNil())
			})
		})
	})

	Describe("reading the port of a bind address flag", func() {
		DescribeTable("returns the port of a bind address flag",
			func(arg string, expected int) {
				Expect(ExtractPortFromArg(arg)).To(Equal(expected))
			},
			Entry("a port without a host", "--metrics-bind-address=:8443", 8443),
			Entry("an IPv4 host and a port", "--metrics-bind-address=0.0.0.0:8080", 8080),
			Entry("the loopback address and a port", "--metrics-bind-address=127.0.0.1:9090", 9090),
			Entry("an IPv6 host in brackets and a port", "--webhook-port=[::1]:9443", 9443),
			Entry("the lowest port, 1", "--metrics-bind-address=:1", 1),
			Entry("the highest port, 65535", "--metrics-bind-address=:65535", 65535),
			Entry("an IPv6 host without brackets and a port", "--metrics-bind-address=::1:8443", 8443),
		)

		DescribeTable("returns 0 when the flag has no valid port",
			func(arg string) {
				Expect(ExtractPortFromArg(arg)).To(Equal(0))
			},
			Entry("a flag without an equals sign", "--metrics-bind-address:8443"),
			Entry("a port that is not a number", "--metrics-bind-address=:abc"),
			Entry("port 0, which is not a valid port", "--metrics-bind-address=:0"),
			Entry("a port above 65535", "--metrics-bind-address=:99999"),
			Entry("a colon with no port after it", "--metrics-bind-address=:"),
			Entry("a flag with no value", "--metrics-bind-address="),
		)
	})

	Describe("reading the --metrics-secure flag of the manager", func() {
		DescribeTable("reads the value of --metrics-secure",
			func(arg string, expected bool) {
				secure, found := ExtractMetricsSecureFromArg(arg)

				Expect(found).To(BeTrue())
				Expect(secure).To(Equal(expected))
			},
			Entry("set to false", "--metrics-secure=false", false),
			Entry("set to true", "--metrics-secure=true", true),
			Entry("the flag without a value, which means true", "--metrics-secure", true),
			Entry("set to FALSE", "--metrics-secure=FALSE", false),
			Entry("set to 0", "--metrics-secure=0", false),
			Entry("set to 1", "--metrics-secure=1", true),
		)

		DescribeTable("finds no --metrics-secure value",
			func(arg string) {
				_, found := ExtractMetricsSecureFromArg(arg)

				Expect(found).To(BeFalse())
			},
			Entry("a different flag", "--metrics-bind-address=:8443"),
			Entry("a flag whose name starts with --metrics-secure", "--metrics-secure-extra=false"),
			Entry("a value that is not a boolean", "--metrics-secure=maybe"),
			Entry("the flag with an empty value", "--metrics-secure="),
		)
	})

	Describe("Webhook port extraction", func() {
		It("keeps only the final webhook port and removes its value from the manager args", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{
						keyName:  valManager,
						keyImage: valControllerImage,
						keyArgs: []any{
							"--webhook-port=9443", "--webhook-port", "9555", "--leader-elect",
						},
					},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.WebhookPort).To(Equal(9555))
			Expect(config.Manager.Args).To(ConsistOf("--leader-elect"))
		})

		It("should prioritize --webhook-port argument over container ports", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{
						keyName:  valManager,
						keyImage: valControllerImage,
						keyArgs: []any{
							"--webhook-port=8443",
						},
						keyPorts: []any{
							map[string]any{
								keyName:          "webhook-server",
								keyContainerPort: parsedValue("9443"),
							},
						},
					},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.WebhookPort).To(Equal(8443))

			portFromDeployment, disabled := extractWebhookPortFromDeployment(deployment)
			Expect(disabled).To(BeFalse())
			Expect(portFromDeployment).To(Equal(8443))
		})
	})

	Describe("extracting the custom volumes of the manager Deployment into extraVolumes", func() {
		It("should extract custom volumes without mutating the deployment", func() {
			deployment := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valAppConfig, keyConfigMap: map[string]any{keyName: valMyConfig}},
					map[string]any{keyName: valAppSecret, keySecret: map[string]any{keySecretName: valMySecret}},
				},
				containers: []map[string]any{{
					keyName: valManager,
					keyVolumeMounts: []any{
						map[string]any{keyName: valAppConfig, keyMountPath: valMountConfig},
						map[string]any{keyName: valAppSecret, keyMountPath: "/etc/secret"},
					},
				}},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.ExtraVolumes).To(HaveLen(2))
			Expect(config.Manager.ExtraVolumeMounts).To(HaveLen(2))
			Expect(podSpec(deployment)["volumes"].([]any)).To(HaveLen(2), "extraction must not mutate the deployment")
		})

		It("should separate system and custom volumes", func() {
			deployment := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valWebhookCert, keySecret: map[string]any{keySecretName: valWebhookSecretName}},
					map[string]any{keyName: valMetricsCert, keySecret: map[string]any{keySecretName: "metrics-server-cert"}},
					map[string]any{keyName: valAppConfig, keyConfigMap: map[string]any{keyName: valMyConfig}},
				},
				containers: []map[string]any{{
					keyName: valManager,
					keyVolumeMounts: []any{
						map[string]any{keyName: valWebhookCert, keyMountPath: valMountCerts},
						map[string]any{keyName: valMetricsCert, keyMountPath: valMountMetrics},
						map[string]any{keyName: valAppConfig, keyMountPath: valMountConfig},
					},
				}},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.ExtraVolumes).To(HaveLen(1))
			Expect(config.Manager.ExtraVolumeMounts).To(HaveLen(1))
		})

		It("should return nil when only system volumes exist", func() {
			deployment := makeDeployment(deploymentOpts{
				volumes: []any{
					map[string]any{keyName: valWebhookCert},
					map[string]any{keyName: valMetricsCert},
				},
				containers: []map[string]any{{
					keyName: valManager,
					keyVolumeMounts: []any{
						map[string]any{keyName: valWebhookCert, keyMountPath: valMountCerts},
						map[string]any{keyName: valMetricsCert, keyMountPath: valMountMetrics},
					},
				}},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.ExtraVolumes).To(BeNil())
			Expect(config.Manager.ExtraVolumeMounts).To(BeNil())
		})
	})

	Describe("Manager container resolution", func() {
		It("should use the default-container annotation to find the manager", func() {
			deployment := makeDeployment(deploymentOpts{
				annotations: map[string]string{
					annotationDefaultContainer: "controller-test",
				},
				containers: []map[string]any{
					{keyName: "controller-test", keyImage: valControllerImage},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.Image.Repository).To(Equal("controller"))
			Expect(config.Manager.Image.Tag).To(Equal("latest"))
		})

		It("should find the manager when a sidecar is before it", func() {
			deployment := makeDeployment(deploymentOpts{
				annotations: map[string]string{
					annotationDefaultContainer: valManager,
				},
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: "sidecar:v1"},
					{keyName: valManager, keyImage: valControllerImage},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.Image.Repository).To(Equal("controller"))
		})

		It("should fall back to 'manager' name when annotation is missing", func() {
			deployment := makeDeployment(deploymentOpts{
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: "sidecar:v1"},
					{keyName: valManager, keyImage: valControllerImage},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.Image.Repository).To(Equal("controller"))
		})

		DescribeTable("should use the first container when no container has the manager name",
			func(deploymentAnnotations map[string]string) {
				deployment := makeDeployment(deploymentOpts{
					containers: []map[string]any{
						{keyName: valCustomName, keyImage: valControllerImage},
						{keyName: valSidecar, keyImage: valSidecarImage},
					},
				})
				deployment.SetAnnotations(deploymentAnnotations)

				config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
				Expect(err).NotTo(HaveOccurred())
				Expect(config.Manager.Image.Repository).To(Equal("controller"))
			},
			Entry("no annotation names it", nil),
			// kubectl reads the annotation on the pods, so the chart does not read it on the Deployment.
			Entry("only the annotation of the Deployment's own metadata names another container",
				map[string]string{annotationDefaultContainer: valSidecar}),
		)

		It("should use the container that the pod template annotation names", func() {
			deployment := makeDeployment(deploymentOpts{
				annotations: map[string]string{annotationDefaultContainer: valCustomName},
				containers: []map[string]any{
					{keyName: valSidecar, keyImage: valSidecarImage},
					{keyName: valCustomName, keyImage: valControllerImage},
				},
			})

			config, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.Manager.Image.Repository).To(Equal("controller"))
		})

		It("should error when the deployment has no containers", func() {
			deployment := makeDeployment(deploymentOpts{})

			_, err := (&DeploymentExtractor{}).ExtractDeploymentConfig(deployment)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("no manager container found"))
		})

		It("should strip volumes only from the manager container when a sidecar comes first", func() {
			deployment := makeDeployment(deploymentOpts{
				annotations: map[string]string{
					annotationDefaultContainer: valManager,
				},
				volumes: []any{
					map[string]any{keyName: valWebhookCert, keySecret: map[string]any{keySecretName: valWebhookSecretName}},
					map[string]any{keyName: valAppConfig, keyConfigMap: map[string]any{keyName: valMyConfig}},
				},
				containers: []map[string]any{
					{
						keyName: valSidecar,
						keyVolumeMounts: []any{
							map[string]any{keyName: "sidecar-vol", keyMountPath: "/sidecar"},
						},
					},
					{
						keyName: valManager,
						keyVolumeMounts: []any{
							map[string]any{keyName: valWebhookCert, keyMountPath: valMountCerts},
							map[string]any{keyName: valAppConfig, keyMountPath: valMountConfig},
						},
					},
				},
			})

			(&DeploymentExtractor{}).RemoveExtractedFields(deployment)

			spec := podSpec(deployment)
			volumes := spec["volumes"].([]any)
			Expect(volumes).To(HaveLen(1))
			Expect(volumes[0].(map[string]any)[keyName]).To(Equal(valWebhookCert))

			sidecar := spec["containers"].([]any)[0].(map[string]any)
			Expect(sidecar[keyVolumeMounts].([]any)).To(HaveLen(1), "sidecar mounts must not be touched")

			manager := spec["containers"].([]any)[1].(map[string]any)
			managerMounts := manager[keyVolumeMounts].([]any)
			Expect(managerMounts).To(HaveLen(1))
			Expect(managerMounts[0].(map[string]any)[keyName]).To(Equal(valWebhookCert))
		})
	})
})
