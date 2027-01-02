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
)

var _ = Describe("TemplateDeploymentFields", func() {
	// The YAML writer sorts the keys, so image is the first key of a container with no args, command
	// or env.
	It("templates the image of a manager container whose first key is image", func() {
		result := TemplateDeploymentFields("test-project", "test-project", "manager", `spec:
  template:
    spec:
      containers:
      - image: controller:latest
        imagePullPolicy: Always
        name: manager
`)

		Expect(result).To(ContainSubstring("      - image: \"{{ .Values.manager.image.repository"))
		Expect(result).To(ContainSubstring("        {{- with .Values.manager.image.pullPolicy }}\n" +
			"        imagePullPolicy: {{ . }}\n        {{- end }}\n        name: manager\n"))
		Expect(result).NotTo(ContainSubstring("controller:latest"))
		Expect(result).NotTo(ContainSubstring("imagePullPolicy: Always"))
	})

	It("keeps the text of a multi-line annotation that looks like Deployment fields", func() {
		runbook := `        example.com/runbook: |
          spec:
            replicas: 3
          image: controller:latest
`
		deployment := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-project-controller-manager
spec:
  replicas: 1
  template:
    metadata:
      annotations:
` + runbook + `    spec:
      containers:
      - name: manager
        image: controller:latest
`

		result := TemplateDeploymentFields("test-project", "test-project", "manager", deployment)

		Expect(result).To(ContainSubstring(runbook))
		Expect(result).To(ContainSubstring("  replicas: {{ .Values.manager.replicas }}\n"))
	})

	DescribeTable("templates the pod scheduling fields when a pod annotation has an empty line",
		func(note string) {
			result := TemplateDeploymentFields("test-project", "test-project", "manager", `spec:
  template:
    metadata:
      annotations:
`+note+`    spec:
      containers:
      - name: manager
`)

			Expect(result).To(ContainSubstring(note))
			for _, field := range []string{"nodeSelector", "affinity", "tolerations", "topologySpreadConstraints"} {
				Expect(result).To(ContainSubstring("{{- with .Values.manager." + field + " }}\n      " + field + ":"))
			}
		},
		Entry("an empty line between two paragraphs", "        note: |\n          a\n\n          b\n"),
		Entry("a |+ value that ends with an empty line", "        note: |+\n          a\n\n"),
	)

	It("leaves a Deployment without a pod spec unchanged", func() {
		deployment := "spec:\n  template:\n    metadata:\n      name: x\n"
		Expect(templateBasicWithStatement(deployment, "nodeSelector", "spec.template.spec",
			".Values.manager.nodeSelector")).To(Equal(deployment))
	})
})
