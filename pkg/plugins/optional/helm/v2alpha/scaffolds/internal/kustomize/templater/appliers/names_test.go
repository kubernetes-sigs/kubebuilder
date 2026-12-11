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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var _ = Describe("SubstituteServiceHosts", func() {
	const (
		project    = "test-project"
		scaffolded = "test-project-controller-manager-metrics-service"
		renamed    = "test-project-my-metrics"
		// What the chart renders for the renamed Service.
		renamedHost = `{{ include "test-project.resourceName" (dict "suffix" "my-metrics" "context" $) }}`
		namespace   = "{{ .Release.Namespace }}"
	)
	resource := func(kind, name string) *unstructured.Unstructured {
		object := &unstructured.Unstructured{}
		object.SetKind(kind)
		object.SetName(name)
		return object
	}
	const (
		certificate    = "Certificate"
		serviceMonitor = "ServiceMonitor"
	)

	// Prometheus checks the metrics certificate against the TLS server name of the ServiceMonitor,
	// so both must name the Service that the chart renders.
	DescribeTable("names the metrics Service that the chart renders",
		func(kind, written, want string) {
			content := "  - " + written + ".svc\n"

			Expect(SubstituteServiceHosts(project, project, renamed, content, resource(kind, "test-project-metrics-certs"))).
				To(Equal("  - " + want + ".svc\n"))
		},
		Entry("in a certificate that names the Service",
			certificate, renamed+"."+namespace, renamedHost+"."+namespace),
		Entry("in a certificate that still has the scaffolded name",
			certificate, scaffolded+"."+namespace, renamedHost+"."+namespace),
		Entry("in a certificate with the placeholders that Kubebuilder scaffolds",
			certificate, "SERVICE_NAME.SERVICE_NAMESPACE",
			renamedHost+`.{{ include "test-project.namespaceName" $ }}`),
		Entry("in a ServiceMonitor that still has the scaffolded name",
			serviceMonitor, scaffolded+"."+namespace, renamedHost+"."+namespace),
		Entry("in a ServiceMonitor with the placeholders that Kubebuilder scaffolds",
			serviceMonitor, "SERVICE_NAME.SERVICE_NAMESPACE",
			renamedHost+`.{{ include "test-project.namespaceName" $ }}`),
	)

	It("keeps the name of a Service without the resource prefix, which the chart renders as it is", func() {
		content := "  - my-metrics." + namespace + ".svc\n"

		Expect(SubstituteServiceHosts(project, project, "my-metrics", content,
			resource(certificate, "test-project-metrics-certs"))).To(Equal(content))
	})

	It("keeps a resource that is not a certificate or a ServiceMonitor", func() {
		content := "  - " + scaffolded + "." + namespace + ".svc\n"

		Expect(SubstituteServiceHosts(project, project, renamed, content, resource("Captain", "test-project-captain"))).
			To(Equal(content))
	})

	It("names the webhook Service in the serving certificate", func() {
		content := "  - test-project-webhook-service." + namespace + ".svc\n"

		Expect(SubstituteServiceHosts(project, project, renamed, content,
			resource(certificate, "test-project-serving-cert"))).To(Equal(
			`  - {{ include "test-project.resourceName" (dict "suffix" "webhook-service" "context" $) }}.` +
				namespace + ".svc\n"))
	})
})
