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

var _ = Describe("SubstituteWebhookServiceHost", func() {
	const (
		hooksTemplate = `{{ include "test-project.resourceName" (dict "suffix" "hooks" "context" $) }}`
		dnsNames      = `spec:
  dnsNames:
  - test-project-hooks.test-project-system.svc
  - test-project-hooks.test-project-system.svc.cluster.local
  - test-project-hooks.shared.svc
  - other-test-project-hooks.test-project-system.svc
  subject:
    organizations:
    - test-project-hooks.test-project-system.svc
`
	)
	ofKind := func(kind string) *unstructured.Unstructured {
		resource := &unstructured.Unstructured{}
		resource.SetKind(kind)
		return resource
	}
	substitute := func(serviceName string, resource *unstructured.Unstructured) string {
		return SubstituteWebhookServiceHost(
			"test-project", "test-project", serviceName, "test-project-system", dnsNames, resource)
	}

	It("replaces the name of the webhook Service in the DNS names of its own namespace only", func() {
		Expect(substitute("test-project-hooks", ofKind("Certificate"))).To(Equal(`spec:
  dnsNames:
  - ` + hooksTemplate + `.test-project-system.svc
  - ` + hooksTemplate + `.test-project-system.svc.cluster.local
  - test-project-hooks.shared.svc
  - other-test-project-hooks.test-project-system.svc
  subject:
    organizations:
    - test-project-hooks.test-project-system.svc
`))
	})

	It("keeps a name without the resource prefix, which the chart renders as config/ has it", func() {
		Expect(SubstituteWebhookServiceHost("test-project", "test-project", "hooks", "test-project-system",
			"spec:\n  dnsNames:\n  - hooks.test-project-system.svc\n", ofKind("Certificate"))).To(
			Equal("spec:\n  dnsNames:\n  - hooks.test-project-system.svc\n"))
	})

	It("changes only a Certificate", func() {
		Expect(substitute("test-project-hooks", ofKind("ConfigMap"))).To(Equal(dnsNames))
	})
})
