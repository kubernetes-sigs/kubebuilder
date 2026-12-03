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

		result := TemplateDeploymentFields("test-project", "test-project", deployment)

		Expect(result).To(ContainSubstring(runbook))
		Expect(result).To(ContainSubstring("  replicas: {{ .Values.manager.replicas }}\n"))
	})
})
