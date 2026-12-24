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

package charttemplates

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
)

var _ = Describe("HelmManagerEnv", func() {
	literal := func(name string, value any) map[string]any {
		return map[string]any{valuesKeyName: name, "value": value}
	}

	renderManager := func(env map[string]any, imports []map[string]any, references map[string]string) map[string]any {
		GinkgoHelper()
		environment, err := appliers.NewManagerEnvironment(imports, references)
		Expect(err).NotTo(HaveOccurred())
		template := environment.Apply("containers:\n- name: manager", "manager", testChartName)
		values := map[string]any{"manager": map[string]any{"env": env}}
		rendered := renderChart(values, &HelmManagerEnv{}, &kustomize.DynamicTemplate{
			RelativePath: "manager.yaml", Content: template,
		})
		var pod struct {
			Containers []map[string]any `json:"containers"`
		}
		Expect(yaml.UnmarshalStrict([]byte(rendered["templates/manager.yaml"]), &pod)).To(Succeed())
		Expect(pod.Containers).To(HaveLen(1))
		return pod.Containers[0]
	}

	It("renders the pod name before a variable that references it", func() {
		podName := map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}}
		const attributes = "k8s.pod.name=$(POD_NAME)"
		container := renderManager(map[string]any{
			"OTEL_RESOURCE_ATTRIBUTES": attributes,
			"POD_NAME":                 podName,
		}, nil, nil)
		Expect(container["env"]).To(HaveExactElements(
			map[string]any{valuesKeyName: "POD_NAME", "valueFrom": podName},
			literal("OTEL_RESOURCE_ATTRIBUTES", attributes),
		))
	})

	It("orders chained references by dependency and breaks ties by name", func() {
		env := map[string]any{
			"BASE":    "example.com",
			"HOST":    "$(BASE)",
			"API_URL": "https://$(HOST)",
			"WEB_URL": "https://www.$(BASE)",
		}
		container := renderManager(env, nil, nil)
		Expect(container["env"]).To(HaveExactElements(
			literal("BASE", env["BASE"]), literal("HOST", env["HOST"]),
			literal("API_URL", env["API_URL"]), literal("WEB_URL", env["WEB_URL"]),
		))
	})

	It("keeps template syntax in a variable and an import prefix literal", func() {
		const name = "EXAMPLE"
		const text = "<% .ProjectName %> `{{ .Release.Name }}` {{ fail \"literal\" }} %s"
		defaults := []any{literal(name, text)}
		imports := []map[string]any{{"prefix": text, "secretRef": map[string]any{valuesKeyName: "credentials"}}}
		container := renderManager(map[string]any{name: text}, imports, nil)
		Expect(container).To(HaveKeyWithValue("env", defaults))
		Expect(container["envFrom"]).To(HaveExactElements(imports[0]))
	})

	It("uses the rendered Secret name when the manager has no envFrom imports", func() {
		references := map[string]string{"Secret/credentials": "{{ .Release.Name }}-credentials"}
		token := func(name string) map[string]any {
			return map[string]any{"secretKeyRef": map[string]any{valuesKeyName: name, "key": "token"}}
		}
		container := renderManager(map[string]any{"TOKEN": token("credentials")}, nil, references)
		Expect(container).NotTo(HaveKey("envFrom"))
		Expect(container["env"]).To(HaveExactElements(map[string]any{
			valuesKeyName: "TOKEN", "valueFrom": token("release-credentials"),
		}))
	})
})
