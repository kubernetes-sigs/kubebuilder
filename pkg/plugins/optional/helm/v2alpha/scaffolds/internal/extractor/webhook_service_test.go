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
	yamlv3 "go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

var _ = Describe("FindWebhookServices", func() {
	const (
		prefix          = "test-project"
		namespace       = "test-project-system"
		scaffoldedName  = "test-project-webhook-service"
		hooksName       = "test-project-hooks"
		managerSelector = "control-plane: controller-manager"
		otherSelector   = "app: sailor"
	)

	object := func(content string) *unstructured.Unstructured {
		parsed := &unstructured.Unstructured{}
		ExpectWithOffset(1, yaml.Unmarshal([]byte(content), &parsed.Object)).To(Succeed())
		return parsed
	}
	service := func(name, selector string) *unstructured.Unstructured {
		return object(`apiVersion: v1
kind: Service
metadata:
  name: ` + name + `
  namespace: test-project-system
spec:
  ports:
  - port: 443
    targetPort: 9443
  selector:
    ` + selector + "\n")
	}
	webhookConfiguration := func(serviceName string) *unstructured.Unstructured {
		return object(`apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: test-project-validating-webhook-configuration
webhooks:
- clientConfig:
    service:
      name: ` + serviceName + `
      namespace: test-project-system
      path: /validate
  name: vsailor.kb.io
`)
	}
	conversionCRD := func(serviceName string) *unstructured.Unstructured {
		return object(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: sailors.crew.testproject.org
spec:
  conversion:
    strategy: Webhook
    webhook:
      clientConfig:
        service:
          name: ` + serviceName + `
          namespace: test-project-system
          path: /convert
`)
	}
	manager := func() *unstructured.Unstructured {
		return object(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-project-controller-manager
  namespace: test-project-system
spec:
  template:
    metadata:
      labels:
        control-plane: controller-manager
`)
	}

	// namesOf returns the names of the Services found, in their order.
	namesOf := func(found []WebhookService) []string {
		names := make([]string, 0, len(found))
		for _, webhookService := range found {
			names = append(names, webhookService.Service.GetName())
		}
		return names
	}
	// calledPorts returns the ports that the webhooks call of the one Service found.
	calledPorts := func(found []WebhookService) []int {
		ExpectWithOffset(1, found).To(HaveLen(1))
		return found[0].CalledPorts
	}
	list := func(objects ...*unstructured.Unstructured) []*unstructured.Unstructured { return objects }

	DescribeTable("returns the Services that the webhooks call",
		func(services, configurations, crds []*unstructured.Unstructured, want ...string) {
			Expect(namesOf(FindWebhookServices(services, configurations, crds, manager(), prefix, namespace))).To(
				HaveExactElements(want))
		},
		Entry("the Service that Kubebuilder scaffolds",
			[]*unstructured.Unstructured{service(scaffoldedName, managerSelector)},
			[]*unstructured.Unstructured{webhookConfiguration(scaffoldedName)}, nil, scaffoldedName),
		Entry("a Service with any other name that a webhook configuration names",
			[]*unstructured.Unstructured{service("test-project-extra", managerSelector), service(hooksName, managerSelector)},
			[]*unstructured.Unstructured{webhookConfiguration(hooksName)}, nil, hooksName),
		Entry("a Service with any other name that the conversion webhook of a CRD names",
			[]*unstructured.Unstructured{service(hooksName, managerSelector)},
			nil, []*unstructured.Unstructured{conversionCRD(hooksName)}, hooksName),
		Entry("the Service of the manager, and not one of other pods that is named as a webhook Service",
			[]*unstructured.Unstructured{
				service("sailor-webhook-service", otherSelector), service(hooksName, managerSelector),
			},
			[]*unstructured.Unstructured{webhookConfiguration(hooksName)}, nil, hooksName),
		Entry("the Service of the manager, and not one of other pods that a webhook configuration names",
			[]*unstructured.Unstructured{service("sailor-hooks", otherSelector), service(hooksName, managerSelector)},
			[]*unstructured.Unstructured{webhookConfiguration("sailor-hooks"), webhookConfiguration(hooksName)},
			nil, hooksName),
		Entry("each Service of the manager that is named, the scaffolded one first",
			[]*unstructured.Unstructured{service(hooksName, managerSelector), service(scaffoldedName, managerSelector)},
			[]*unstructured.Unstructured{webhookConfiguration(hooksName), webhookConfiguration(scaffoldedName)},
			nil, scaffoldedName, hooksName),
		Entry("the scaffolded Service, when no webhook names a Service",
			[]*unstructured.Unstructured{
				service("sailor-webhook-service", otherSelector), service(scaffoldedName, managerSelector),
			},
			nil, nil, scaffoldedName),
		Entry("a Service of the manager whose name ends with -webhook-service, when no webhook names a Service",
			[]*unstructured.Unstructured{service("test-project-old-webhook-service", managerSelector)}, nil, nil,
			"test-project-old-webhook-service"),
		Entry("no Service of other pods, whatever its name is, when no webhook names a Service",
			[]*unstructured.Unstructured{
				service("sailor-webhook-service", otherSelector), service(scaffoldedName, otherSelector),
			}, nil, nil),
		Entry("no Service, when none is named and none has the name",
			[]*unstructured.Unstructured{service(hooksName, managerSelector)}, nil, nil),
	)

	It("finds the bare webhook Service without a name prefix or a webhook reference", func() {
		hooks := service("webhook-service", managerSelector)
		for _, detected := range []string{"", prefix} {
			found := FindWebhookServices(list(hooks), nil, nil, manager(), detected, namespace)
			Expect(namesOf(found)).To(HaveExactElements(hooks.GetName()))
		}
	})

	// Without a manager, a Service cannot be told from one of other pods.
	It("returns the Service with the name when config/ has no manager", func() {
		Expect(namesOf(FindWebhookServices(list(service(scaffoldedName, otherSelector)), nil, nil, nil,
			prefix, namespace))).To(HaveExactElements(scaffoldedName))
	})

	Describe("the port that the webhooks call", func() {
		It("skips a webhook-only Service with a metrics suffix when looking for metrics", func() {
			hooks := service("test-project-metrics-service", managerSelector)
			metrics := service("test-project-controller-manager-metrics-service", managerSelector)
			services := list(hooks, metrics)
			webhooks := FindWebhookServices(services, list(webhookConfiguration(hooks.GetName())),
				nil, manager(), prefix, namespace)
			found, _ := FindMetricsService(services, webhooks)
			Expect(found).To(BeIdenticalTo(metrics))
		})

		// adminAndWebhook exposes an admin port first, and the port that the webhooks call second.
		adminAndWebhook := func() *unstructured.Unstructured {
			return object(`apiVersion: v1
kind: Service
metadata:
  name: test-project-hooks
  namespace: test-project-system
spec:
  ports:
  - name: admin
    port: 8080
    targetPort: 8080
  - name: webhook
    port: 443
    targetPort: 9443
  selector:
    control-plane: controller-manager
`)
		}

		It("is 443 when the clientConfig sets no port, and none when no webhook names the Service", func() {
			configurations := []*unstructured.Unstructured{webhookConfiguration(hooksName)}

			Expect(calledPorts(FindWebhookServices(list(service(hooksName, managerSelector)), configurations, nil,
				manager(), prefix, namespace))).To(Equal([]int{443}))
			// The scaffolded Service is found by its name.
			Expect(calledPorts(FindWebhookServices(list(service(scaffoldedName, managerSelector)), configurations, nil,
				manager(), prefix, namespace))).To(BeEmpty())
		})

		It("is each port that a clientConfig sets, once", func() {
			configuration := webhookConfiguration(hooksName)
			webhooks, _, _ := unstructured.NestedSlice(configuration.Object, "webhooks")
			Expect(unstructured.SetNestedField(
				webhooks[0].(map[string]any), int64(8443), "clientConfig", "service", "port")).To(Succeed())
			Expect(unstructured.SetNestedSlice(configuration.Object, webhooks, "webhooks")).To(Succeed())

			// A second configuration and the conversion webhook call the default port.
			Expect(calledPorts(FindWebhookServices(list(service(hooksName, managerSelector)),
				list(configuration, webhookConfiguration(hooksName)), list(conversionCRD(hooksName)),
				manager(), prefix, namespace))).To(Equal([]int{8443, 443}))
		})

		It("gives webhook.port the targetPort of that port, not the one of the first port", func() {
			features := (&FeaturesExtractor{}).DetectFeatures(&ResourceSet{
				Deployment:            manager(),
				Services:              []*unstructured.Unstructured{adminAndWebhook()},
				WebhookConfigurations: []*unstructured.Unstructured{webhookConfiguration(hooksName)},
			}, prefix, namespace)

			Expect(features.WebhookPort).To(Equal(9443))
		})

		// A Service can expose one port number over TCP and over UDP. The webhooks call over TCP.
		It("reads the targetPort of the TCP port when another protocol has the same port", func() {
			bothProtocols := object(`apiVersion: v1
kind: Service
metadata:
  name: test-project-hooks
  namespace: test-project-system
spec:
  ports:
  - name: quic
    port: 443
    protocol: UDP
    targetPort: 8443
  - name: webhook
    port: 443
    protocol: TCP
    targetPort: 9443
`)
			hooks := WebhookService{Service: bothProtocols, CalledPorts: []int{443}}
			hooks.resolvePorts(manager())
			Expect(hooks.TargetPort).To(Equal(9443))
		})

		// The chart leaves the ports of that Service as config/ has them, so webhook.port keeps its default.
		It("reads no port when only a port of another protocol has the number that the webhooks call", func() {
			udpOnly := object(`apiVersion: v1
kind: Service
metadata:
  name: test-project-hooks
  namespace: test-project-system
spec:
  ports:
  - port: 443
    protocol: UDP
    targetPort: 8443
  - port: 9000
    targetPort: 9443
`)
			hooks := WebhookService{Service: udpOnly, CalledPorts: []int{443}}
			hooks.resolvePorts(manager())
			Expect(hooks.TargetPort).To(BeZero())
		})

		It("reads the first port when no webhook names the Service", func() {
			hooks := WebhookService{Service: adminAndWebhook()}
			hooks.resolvePorts(manager())
			Expect(hooks.TargetPort).To(Equal(8080))
		})
	})

	// The parser of the manifests reads a number as an int, which a copy of the object does not take.
	It("reads the numbers of a webhook configuration and of a CRD as the parser of the manifests gives them", func() {
		parsed := func(content string) *unstructured.Unstructured {
			object := &unstructured.Unstructured{}
			Expect(yamlv3.Unmarshal([]byte(content), &object.Object)).To(Succeed())
			return object
		}
		configurations := []*unstructured.Unstructured{parsed(`kind: ValidatingWebhookConfiguration
webhooks:
- clientConfig:
    service:
      name: test-project-hooks
      namespace: test-project-system
      port: 8443
  name: vsailor.kb.io
  timeoutSeconds: 10
`)}
		crds := []*unstructured.Unstructured{parsed(`kind: CustomResourceDefinition
spec:
  conversion:
    webhook:
      clientConfig:
        service:
          name: test-project-hooks
          namespace: test-project-system
          port: 443
  versions:
  - schema:
      openAPIV3Schema:
        properties:
          size:
            maximum: 5
`)}
		hooks := service(hooksName, managerSelector)

		found := FindWebhookServices(list(hooks), configurations, crds, manager(), prefix, namespace)
		Expect(namesOf(found)).To(HaveExactElements(hooksName))
		Expect(calledPorts(found)).To(Equal([]int{8443, 443}))
	})

	// A manifests file may set no namespace on the Service and on the manager.
	It("finds a Service without a namespace by the name a webhook gives", func() {
		withoutNamespace, managerWithoutNamespace := service(hooksName, managerSelector), manager()
		unstructured.RemoveNestedField(withoutNamespace.Object, "metadata", "namespace")
		unstructured.RemoveNestedField(managerWithoutNamespace.Object, "metadata", "namespace")
		configurations := []*unstructured.Unstructured{webhookConfiguration(hooksName)}

		found := FindWebhookServices(list(withoutNamespace), configurations, nil, managerWithoutNamespace,
			prefix, namespace)
		Expect(namesOf(found)).To(HaveExactElements(hooksName))
		Expect(calledPorts(found)).To(Equal([]int{443}))
	})

	// The webhook calls a Service of another namespace, which only has the name of the local one.
	It("does not find a Service without a namespace by a name a webhook gives in another namespace", func() {
		withoutNamespace, managerWithoutNamespace := service(hooksName, managerSelector), manager()
		unstructured.RemoveNestedField(withoutNamespace.Object, "metadata", "namespace")
		unstructured.RemoveNestedField(managerWithoutNamespace.Object, "metadata", "namespace")
		configurations := []*unstructured.Unstructured{webhookConfiguration(hooksName)}

		Expect(FindWebhookServices(list(withoutNamespace), configurations, nil, managerWithoutNamespace,
			prefix, "other-system")).To(BeEmpty())
	})

	It("does not find a Service in another namespace by the name a webhook gives", func() {
		other := service(hooksName, managerSelector)
		other.SetNamespace("other-system")

		Expect(FindWebhookServices(list(other), list(webhookConfiguration(hooksName)), nil, manager(),
			prefix, namespace)).To(BeEmpty())
	})
})
