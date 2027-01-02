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
	"sigs.k8s.io/yaml"
)

var _ = Describe("FindMetricsService", func() {
	parse := func(manifest string) *unstructured.Unstructured {
		object := &unstructured.Unstructured{}
		Expect(yaml.Unmarshal([]byte(manifest), &object.Object)).To(Succeed())
		return object
	}
	manager := func(args string) *unstructured.Unstructured {
		return parse(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-project-controller-manager
  namespace: test-project-system
spec:
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - args: ` + args + `
        image: controller:latest
        name: manager
`)
	}
	service := func(name, selector, targetPort string) *unstructured.Unstructured {
		return parse(`apiVersion: v1
kind: Service
metadata:
  name: ` + name + `
  namespace: test-project-system
spec:
  ports:
  - port: 8443
    targetPort: ` + targetPort + `
  selector:
    control-plane: ` + selector + `
`)
	}
	const (
		withMetrics    = `["--metrics-bind-address=:8443", "--leader-elect"]`
		withoutMetrics = `["--leader-elect"]`
		managerPods    = "controller-manager"
		scaffolded     = "test-project-controller-manager-metrics-service"
	)

	DescribeTable("finds the metrics Service of the manager",
		func(args string, services []*unstructured.Unstructured, want string) {
			found := FindMetricsService(services, manager(args), "test-project")

			if want == "" {
				Expect(found).To(BeNil())
				return
			}
			Expect(found).NotTo(BeNil())
			Expect(found.GetName()).To(Equal(want))
		},
		Entry("the Service that Kubebuilder scaffolds", withMetrics,
			[]*unstructured.Unstructured{
				service("test-project-webhook-service", managerPods, "9443"),
				service(scaffolded, managerPods, "8443"),
			}, scaffolded),
		Entry("the scaffolded Service when another Service exposes the same metrics endpoint first", withMetrics,
			[]*unstructured.Unstructured{
				service("test-project-aaa-metrics", managerPods, "8443"),
				service(scaffolded, managerPods, "8443"),
			}, scaffolded),
		Entry("a renamed Service when the scaffolded name belongs to another workload", withMetrics,
			[]*unstructured.Unstructured{
				service(scaffolded, "worker", "8443"),
				service("test-project-my-metrics", managerPods, "8443"),
			}, "test-project-my-metrics"),
		Entry("a renamed Service when the scaffolded name targets another port", withMetrics,
			[]*unstructured.Unstructured{
				service(scaffolded, managerPods, "9443"),
				service("test-project-my-metrics", managerPods, "8443"),
			}, "test-project-my-metrics"),
		Entry("a Service with any other name, by the pods it selects and the port it sends traffic to",
			withMetrics,
			[]*unstructured.Unstructured{
				service("test-project-webhook-service", managerPods, "9443"),
				service("test-project-my-metrics", managerPods, "8443"),
			}, "test-project-my-metrics"),
		Entry("the Service of the manager, and not one of other pods that is named as a metrics Service",
			withMetrics,
			[]*unstructured.Unstructured{
				service("test-project-auth-proxy-metrics-service", "auth-proxy", "8443"),
				service("test-project-my-metrics", managerPods, "8443"),
			}, "test-project-my-metrics"),
		Entry("the scaffolded Service by its name, for a manager without the metrics flag", withoutMetrics,
			[]*unstructured.Unstructured{
				service("test-project-auth-proxy-metrics-service", "auth-proxy", "8443"),
				service(scaffolded, managerPods, "8443"),
			}, scaffolded),
		Entry("a Service named as a metrics Service, for a manager without the metrics flag", withoutMetrics,
			[]*unstructured.Unstructured{service("test-project-custom-metrics-service", managerPods, "8443")},
			"test-project-custom-metrics-service"),
		Entry("no Service, when only the webhook Service selects the manager", withMetrics,
			[]*unstructured.Unstructured{service("test-project-webhook-service", managerPods, "9443")}, ""),
	)

	It("does not find a Service in another namespace by what it does", func() {
		other := service("test-project-my-metrics", managerPods, "8443")
		other.SetNamespace("other-system")

		Expect(FindMetricsService([]*unstructured.Unstructured{other}, manager(withMetrics), "test-project")).To(BeNil())
	})

	It("prefers a matching Service in the manager's namespace over the scaffolded name in another", func() {
		other := service(scaffolded, managerPods, "8443")
		other.SetNamespace("other-system")
		renamed := service("test-project-my-metrics", managerPods, "8443")

		found := FindMetricsService([]*unstructured.Unstructured{other, renamed}, manager(withMetrics), "test-project")
		Expect(found).To(Equal(renamed))
	})
})
