//go:build integration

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

package test

import (
	"fmt"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var _ = Describe("Manager environment from the manifests", func() {
	const (
		managerNamespace = samplePrefix + "system"
		credentials      = samplePrefix + "credentials"
		settings         = samplePrefix + "settings-9hmh85f5mg"
	)

	DescribeTable("resolves env and envFrom in the manager Pod's namespace",
		func(kind, namespace, selector, name, localName string) {
			project := newEnvProject()
			resource := fmt.Sprintf("apiVersion: v1\nkind: %s\nmetadata:\n  name: %s\n", kind, name)
			if namespace != "" {
				resource += "  namespace: " + namespace + "\n"
			}
			manifests := kustomizeBuild(kustomizeOverlay{
				resources: resource + "data: {mode: ZGVidWc=}\n",
				overlay: patchDeployment(fmt.Sprintf(`    - op: replace
      path: /spec/template/spec/containers/0/env
      value:
      - name: MODE
        valueFrom:
          %[1]sKeyRef: {name: %[2]s, key: mode, optional: false}
      - name: LITERAL
        value: %[2]s
    - op: add
      path: /spec/template/spec/containers/0/envFrom
      value:
      - prefix: FIRST_
        %[1]sRef: {name: %[2]s}
      - prefix: SECOND_
        %[1]sRef: {name: %[3]soutside, optional: true}
`, selector, name, samplePrefix)),
			})
			Expect(generateEnvChart(project, manifests)).To(Succeed())

			added := "manager.env.ADDED." + selector + "KeyRef."
			objects := renderEnvChart(project, setFlag, "fullnameOverride=fleet",
				setFlag, added+"name="+name, setFlag, added+"key=mode")
			manager := containerNamed(objectNamed(objects, kindDeployment, controllerManager), "manager")
			sources := objectsOfKind(objects, kind)
			Expect(sources).To(HaveLen(1))
			target := name
			if localName != "" {
				Expect(sources[0].GetNamespace()).To(Or(BeEmpty(), Equal(envReleaseNamespace)))
				target = sources[0].GetName()
				Expect(target).To(Equal(localName))
			}
			Expect(manager["env"]).To(ConsistOf(
				map[string]any{"name": "MODE", "valueFrom": map[string]any{
					selector + "KeyRef": map[string]any{"name": target, "key": "mode", "optional": false},
				}},
				map[string]any{"name": "LITERAL", "value": name},
				map[string]any{"name": "ADDED", "valueFrom": map[string]any{
					selector + "KeyRef": map[string]any{"name": target, "key": "mode"},
				}},
			))
			Expect(manager["envFrom"]).To(HaveExactElements(
				map[string]any{"prefix": "FIRST_", selector + "Ref": map[string]any{"name": target}},
				map[string]any{"prefix": "SECOND_", selector + "Ref": map[string]any{
					"name": samplePrefix + "outside", "optional": true,
				}},
			))
		},
		Entry("local Secret", "Secret", managerNamespace, "secret", credentials, "fleet-credentials"),
		Entry("local ConfigMap with a hash", "ConfigMap", managerNamespace, "configMap",
			settings, "fleet-settings-9hmh85f5mg"),
		Entry("local ConfigMap with a fixed name", "ConfigMap", managerNamespace, "configMap", "shared", "shared"),
		Entry("local Secret with a fixed name", "Secret", managerNamespace, "secret", "private", "private"),
		Entry("local ConfigMap with the namespace in its name", "ConfigMap", managerNamespace, "configMap",
			samplePrefix+"settings."+managerNamespace+".app", "fleet-settings."+envReleaseNamespace+".app"),
		Entry("local ConfigMap with only the namespace in its name", "ConfigMap", managerNamespace, "configMap",
			"settings."+managerNamespace+".app", "settings."+envReleaseNamespace+".app"),
		Entry("local Secret with a certificate name inside its name", "Secret", managerNamespace, "secret",
			"another-"+samplePrefix+"serving-cert", "another-fleet-serving-cert"),
		Entry("Secret with no namespace", "Secret", "", "secret", credentials, "fleet-credentials"),
		Entry("Secret in another namespace", "Secret", "infra", "secret", credentials, ""),
		Entry("ConfigMap in another namespace", "ConfigMap", "infra", "configMap", settings, ""),
		Entry("external Secret named like a local ConfigMap", "ConfigMap", managerNamespace, "secret", settings, ""),
		Entry("external ConfigMap named like a local Secret", "Secret", managerNamespace, "configMap", credentials, ""),
	)

	DescribeTable("changes only the selected container",
		func(annotation, first, second, selected, other string) {
			project := newEnvProject()
			manifests := kustomizeBuild(kustomizeOverlay{overlay: patchDeployment(fmt.Sprintf(`    - op: replace
      path: /spec/template/metadata/annotations
      value: %s
    - op: replace
      path: /spec/template/spec/containers
      value:
      - name: %[2]s
        image: first:latest
        env: [{name: MODE, value: %[2]s}]
      - name: %[3]s
        image: second:latest
        env: [{name: MODE, value: %[3]s}]
    - op: add
      path: /spec/template/spec/initContainers
      value:
      - name: prepare
        image: init:latest
        env: [{name: MODE, value: init}]
`, annotation, first, second))})
			Expect(generateEnvChart(project, manifests)).To(Succeed())

			objects := renderEnvChart(project, setFlag, "manager.env.MODE=changed,manager.env.EXTRA=added")
			deployment := objectNamed(objects, kindDeployment, controllerManager)
			Expect(containerNamed(deployment, selected)["env"]).To(ConsistOf(
				map[string]any{"name": "MODE", "value": "changed"},
				map[string]any{"name": "EXTRA", "value": "added"},
			))
			Expect(containerNamed(deployment, other)["env"]).To(HaveExactElements(
				map[string]any{"name": "MODE", "value": other},
			))
			initContainers, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "initContainers")
			Expect(err).NotTo(HaveOccurred())
			Expect(initContainers).To(HaveExactElements(HaveKeyWithValue("env", HaveExactElements(
				map[string]any{"name": "MODE", "value": "init"},
			))))
		},
		Entry("the pod annotation takes precedence", "{kubectl.kubernetes.io/default-container: operator}",
			"manager", "operator", "operator", "manager"),
		Entry("manager after a sidecar", "{}", "sidecar", "manager", "manager", "sidecar"),
		Entry("the first container when neither is named manager", "{}", "operator", "sidecar", "operator", "sidecar"),
	)

	It("ignores null selectors in a built manifest and keeps the remaining source editable", func() {
		project := newEnvProject()
		manifests := createBasicKustomizeOutput(sampleProject) + `        env:
        - name: POD
          valueFrom:
            fieldRef: {fieldPath: metadata.name}
            secretKeyRef: null
        - name: MEM
          valueFrom:
            resourceFieldRef: {resource: limits.memory}
            fieldRef: null
        envFrom:
        - secretRef: {name: supplied}
          configMapRef: null
`
		Expect(generateEnvChart(project, manifests)).To(Succeed())
		objects := renderEnvChart(project, setFlag, "manager.env.MEM.resourceFieldRef.divisor=1Mi")
		manager := containerNamed(objectNamed(objects, kindDeployment, controllerManager), "manager")
		Expect(manager["envFrom"]).To(HaveExactElements(map[string]any{"secretRef": map[string]any{"name": "supplied"}}))
		Expect(manager["env"]).To(ConsistOf(
			map[string]any{"name": "POD", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}}},
			map[string]any{"name": "MEM", "valueFrom": map[string]any{"resourceFieldRef": map[string]any{
				"resource": "limits.memory", "divisor": "1Mi",
			}}},
		))
	})

	DescribeTable("rejects malformed entries before writing a chart",
		func(source, problem string) {
			project := newEnvProject()
			manifests := createBasicKustomizeOutput(sampleProject) + "        " + source + "\n"
			err := generateEnvChart(project, manifests)
			Expect(err).To(MatchError(And(ContainSubstring("manager.env"), ContainSubstring(problem))))
			Expect(filepath.Join(project.Dir, envChartPath, "Chart.yaml")).NotTo(BeAnExistingFile())
		},
		Entry("duplicate name", "env: [{name: MODE}, {name: MODE, value: debug}]", "MODE"),
		Entry("invalid name", "env: [{name: BAD=NAME}]", "BAD=NAME"),
		Entry("missing name", "env: [{value: debug}]", "name"),
		Entry("non-list", "env: {MODE: debug}", "list"),
		Entry("null entry", "env: [null]", "object"),
		Entry("unknown field", "env: [{name: MODE, val: debug}]", "val"),
		Entry("numeric literal", "env: [{name: PORT, value: 8080}]", "PORT"),
		Entry("literal and reference",
			"env: [{name: NS, value: team, valueFrom: {fieldRef: {fieldPath: metadata.namespace}}}]", "NS"),
		Entry("two references", `env: [{name: MODE, valueFrom: {
          secretKeyRef: {name: first, key: mode}, configMapKeyRef: {name: second, key: mode}}}]`, "MODE"),
		Entry("empty import", "envFrom: [{secretRef: {}}]", "secretRef"),
		Entry("two imports in one entry",
			"envFrom: [{secretRef: {name: first}, configMapRef: {name: second}}]", "source"),
	)
})
