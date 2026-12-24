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
})

var _ = Describe("lists of the manager Deployment", func() {
	const deployment = `spec:
  template:
    spec:
      containers:
      - command:
        - /manager
        env:
        - name: WATCH_NAMESPACE
          value: demo
        image: controller:latest
        name: manager
        volumeMounts:
        - mountPath: /tmp/k8s-webhook-server/serving-certs
          name: webhook-certs
          readOnly: true
      volumes:
      - name: webhook-certs
        secret:
          secretName: webhook-server-cert
`

	// kubectl, kustomize and "toYaml" put the items of a list at the indentation of its key.
	// The chart keeps that style, so that one indentation rule holds for all its manifests.
	It("puts the items taken from the values at the indentation of their key", func() {
		result := TemplateDeploymentFields("test-project", "test-project", "manager", deployment)

		Expect(result).To(ContainSubstring("        {{- toYaml .Values.manager.env | nindent 8 }}\n"))
		Expect(result).To(ContainSubstring("        - name: {{ $name }}\n          value: {{ $value | quote }}\n"))
		Expect(result).To(ContainSubstring("        volumeMounts:\n" +
			"        {{- if .Values.manager.extraVolumeMounts }}\n" +
			"        {{- toYaml .Values.manager.extraVolumeMounts | nindent 8 }}\n"))
		Expect(result).To(ContainSubstring("      volumes:\n" +
			"      {{- if .Values.manager.extraVolumes }}\n" +
			"      {{- toYaml .Values.manager.extraVolumes | nindent 6 }}\n"))
	})

	It("keeps the indentation of the items that it makes conditional", func() {
		result := MakeWebhookVolumeMountsConditional(MakeWebhookVolumesConditional(deployment))

		Expect(result).To(ContainSubstring("        volumeMounts:\n" +
			"        {{- if and .Values.certManager.enabled .Values.webhook.enabled }}\n" +
			"        - mountPath: /tmp/k8s-webhook-server/serving-certs\n" +
			"          name: webhook-certs\n" +
			"          readOnly: true\n" +
			"        {{- end }}\n"))
		Expect(result).To(ContainSubstring("      volumes:\n" +
			"      {{- if and .Values.certManager.enabled .Values.webhook.enabled }}\n" +
			"      - name: webhook-certs\n" +
			"        secret:\n" +
			"          secretName: webhook-server-cert\n" +
			"      {{- end }}\n"))
	})
})
