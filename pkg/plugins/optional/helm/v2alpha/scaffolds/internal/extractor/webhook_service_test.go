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

// Package common provides shared constants for the Helm v2-alpha plugin.
package extractor

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

var _ = Describe("FindWebhookService", func() {
	const (
		prefix          = "test-project"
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

	nameOf := func(found *unstructured.Unstructured) string {
		if found == nil {
			return ""
		}
		return found.GetName()
	}

	DescribeTable("returns the Service that the webhooks call",
		func(services, configurations, crds []*unstructured.Unstructured, want string) {
			Expect(nameOf(FindWebhookService(services, configurations, crds, manager(), prefix))).To(Equal(want))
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
		Entry("the scaffolded Service, when two Services of the manager are named",
			[]*unstructured.Unstructured{service(hooksName, managerSelector), service(scaffoldedName, managerSelector)},
			[]*unstructured.Unstructured{webhookConfiguration(hooksName), webhookConfiguration(scaffoldedName)},
			nil, scaffoldedName),
		Entry("the scaffolded Service, when no webhook names a Service",
			[]*unstructured.Unstructured{
				service("sailor-webhook-service", otherSelector), service(scaffoldedName, managerSelector),
			},
			nil, nil, scaffoldedName),
		Entry("a Service whose name ends with -webhook-service, when no webhook names a Service",
			[]*unstructured.Unstructured{service("sailor-webhook-service", otherSelector)}, nil, nil,
			"sailor-webhook-service"),
		Entry("no Service, when none is named and none has the name",
			[]*unstructured.Unstructured{service(hooksName, managerSelector)}, nil, nil, ""),
	)

	Describe("the port that the webhooks call", func() {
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

			Expect(WebhookServicePorts(service(hooksName, managerSelector), configurations, nil)).To(Equal([]int{443}))
			Expect(WebhookServicePorts(service(scaffoldedName, managerSelector), configurations, nil)).To(BeEmpty())
			Expect(WebhookServicePorts(nil, configurations, nil)).To(BeEmpty())
		})

		It("is each port that a clientConfig sets, once", func() {
			configuration := webhookConfiguration(hooksName)
			webhooks, _, _ := unstructured.NestedSlice(configuration.Object, "webhooks")
			Expect(unstructured.SetNestedField(
				webhooks[0].(map[string]any), int64(8443), "clientConfig", "service", "port")).To(Succeed())
			Expect(unstructured.SetNestedSlice(configuration.Object, webhooks, "webhooks")).To(Succeed())

			// A second configuration and the conversion webhook call the default port.
			Expect(WebhookServicePorts(service(hooksName, managerSelector),
				[]*unstructured.Unstructured{configuration, webhookConfiguration(hooksName)},
				[]*unstructured.Unstructured{conversionCRD(hooksName)})).To(Equal([]int{8443, 443}))
		})

		It("gives webhook.port the targetPort of that port, not the one of the first port", func() {
			features := (&FeaturesExtractor{}).DetectFeatures(&ResourceSet{
				Deployment:            manager(),
				Services:              []*unstructured.Unstructured{adminAndWebhook()},
				WebhookConfigurations: []*unstructured.Unstructured{webhookConfiguration(hooksName)},
			}, prefix, "test-project-system")

			Expect(features.WebhookPort).To(Equal(9443))
		})

		It("reads the first port when no webhook names the Service", func() {
			Expect(extractWebhookTargetPort(adminAndWebhook(), nil)).To(Equal(8080))
		})
	})

	// A manifests file may set no namespace on the Service and on the manager.
	It("finds a Service without a namespace by the name a webhook gives", func() {
		withoutNamespace, managerWithoutNamespace := service(hooksName, managerSelector), manager()
		unstructured.RemoveNestedField(withoutNamespace.Object, "metadata", "namespace")
		unstructured.RemoveNestedField(managerWithoutNamespace.Object, "metadata", "namespace")
		configurations := []*unstructured.Unstructured{webhookConfiguration(hooksName)}

		Expect(nameOf(FindWebhookService([]*unstructured.Unstructured{withoutNamespace}, configurations, nil,
			managerWithoutNamespace, prefix))).To(Equal(hooksName))
		Expect(WebhookServicePorts(withoutNamespace, configurations, nil)).To(Equal([]int{443}))
	})

	It("does not find a Service in another namespace by the name a webhook gives", func() {
		other := service(hooksName, managerSelector)
		other.SetNamespace("other-system")

		Expect(FindWebhookService([]*unstructured.Unstructured{other},
			[]*unstructured.Unstructured{webhookConfiguration(hooksName)}, nil, manager(), prefix)).To(BeNil())
	})
})
