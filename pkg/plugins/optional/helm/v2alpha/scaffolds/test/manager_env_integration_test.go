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
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

const (
	envChartPath        = "charts/chart"
	envReleaseNamespace = "captain-system"
)

func newEnvProject() *utils.TestContext {
	GinkgoHelper()
	if _, err := exec.LookPath("helm"); err != nil {
		Skip("helm binary not found on PATH")
	}
	dir := inTempDir("helm-manager-env-*")
	project, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on",
		"KUBECONFIG="+filepath.Join(dir, "missing-kubeconfig"))
	Expect(err).NotTo(HaveOccurred())
	project.Dir = dir
	for _, name := range []string{"PROJECT", "Makefile"} {
		data, err := os.ReadFile(filepath.Join(repoRoot(), "testdata", sampleProject, name))
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(filepath.Join(dir, name), data, 0o644)).To(Succeed())
	}
	return project
}

func generateEnvChart(project *utils.TestContext, manifests string, args ...string) error {
	GinkgoHelper()
	Expect(setupKustomizeFile(filepath.Join(project.Dir, "bundle.yaml"), manifests)).To(Succeed())
	flags := []string{"--plugins=helm/v2-alpha", "--manifests=bundle.yaml", "--output-dir=charts"}
	return project.Edit(append(flags, args...)...)
}

func templateEnvChart(project *utils.TestContext, args ...string) ([]byte, error) {
	flags := []string{"template", releaseName, envChartPath, "--namespace", envReleaseNamespace}
	// Helm can warn on stderr when a string replaces a map. Only stdout contains manifests.
	command := exec.Command("helm", append(flags, args...)...)
	command.Dir = project.Dir
	command.Env = append(os.Environ(), project.Env...)
	output, err := command.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.Stderr, err
	}
	return output, err
}

func renderEnvChart(project *utils.TestContext, args ...string) []*unstructured.Unstructured {
	GinkgoHelper()
	output, err := templateEnvChart(project, args...)
	Expect(err).NotTo(HaveOccurred(), "%s", output)
	return decodeStrict(string(output))
}

var _ = Describe("Manager environment in generated charts", func() {
	type fields = map[string]any
	var project *utils.TestContext

	BeforeEach(func() {
		project = newEnvProject()
	})

	manager := func(args ...string) fields {
		GinkgoHelper()
		objects := renderEnvChart(project, args...)
		return containerNamed(objectNamed(objects, kindDeployment, controllerManager), "manager")
	}
	setPackagedEnv := func(env fields) {
		GinkgoHelper()
		path := filepath.Join(project.Dir, envChartPath, "values.yaml")
		data, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())
		var values fields
		Expect(yaml.UnmarshalStrict(data, &values)).To(Succeed())
		values["manager"].(fields)["env"] = env
		data, err = yaml.Marshal(values)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(path, data, 0o644)).To(Succeed())
	}
	literal := func(name, value string) fields {
		return fields{"name": name, "value": value}
	}

	It("replaces each kind of default by name, adds a new name and omits deleted entries", func() {
		manifests := kustomizeBuild(kustomizeOverlay{overlay: patchDeployment(`    - op: replace
      path: /spec/template/spec/containers/0/env
      value:
      - name: NAME_ONLY
      - {name: EMPTY, value: ""}
      - {name: Z_HOST, value: example.com}
      - {name: A_URL, value: "https://$(Z_HOST)"}
      - {name: TEXT, value: "  {{ .Release.Name }}\n\n$$(Z_HOST)\n"}
      - name: WATCH_NAMESPACE
        value: ""
        valueFrom:
          fieldRef: {fieldPath: metadata.namespace}
      - name: MEMORY_LIMIT_BYTES
        valueFrom:
          resourceFieldRef: {containerName: manager, resource: limits.memory, divisor: "1"}
      - name: TOKEN
        valueFrom:
          secretKeyRef: {name: credentials, key: token, optional: true}
      - name: ENDPOINT
        valueFrom:
          configMapKeyRef: {name: settings, key: endpoint, optional: false}
      - name: FILE
        valueFrom:
          fileKeyRef: {volumeName: files, path: vars.env, key: MODE, optional: true}
    - op: add
      path: /spec/template/spec/volumes/-
      value: {name: files, emptyDir: {}}
    - op: add
      path: /spec/template/spec/containers/0/volumeMounts/-
      value: {name: files, mountPath: /run/files}
`)})
		Expect(generateEnvChart(project, manifests)).To(Succeed())

		By("keeping every name and value from the built manifest")
		deployment := objectNamed(decodeStrict(manifests), kindDeployment, controllerManager)
		defaults := containerNamed(deployment, "manager")["env"].([]any)
		names := make([]string, 0, len(defaults)+1)
		for _, raw := range defaults {
			entry := raw.(fields)
			name := entry["name"].(string)
			names = append(names, name)
			switch name {
			case "NAME_ONLY":
				entry["value"] = ""
			case "WATCH_NAMESPACE":
				delete(entry, "value")
			}
		}
		Expect(manager()["env"]).To(ConsistOf(defaults))

		By("editing one selector without losing the omitted fields")
		updated := manager(setFlag, "manager.env.TOKEN.secretKeyRef.key=new,manager.env.TOKEN.secretKeyRef.optional=false")
		Expect(updated["env"]).To(ContainElement(fields{"name": "TOKEN", "valueFrom": fields{
			"secretKeyRef": fields{"name": "credentials", "key": "new", "optional": false},
		}}))

		names = append(names, "ADDED")
		for _, value := range []any{
			nil, "", false, true, 0, 8080, "null", "001", "first\n\nlast\n", "\n\n", "\u00a0",
			"{{ .Release.Name }}", "$(Z_HOST)",
			fields{"fieldRef": fields{"fieldPath": "metadata.name"}},
			fields{"resourceFieldRef": fields{"containerName": "manager", "resource": "requests.cpu", "divisor": "1m"}},
			fields{"secretKeyRef": fields{"name": "other", "key": "password", "optional": false}},
			fields{"configMapKeyRef": fields{"name": "other", "key": "url", "optional": true}},
			fields{"fileKeyRef": fields{"volumeName": "files", "path": "more.env", "key": "PORT", "optional": false}},
		} {
			By(fmt.Sprintf("setting every name and one new name to %#v", value))
			changes := fields{}
			expected := make([]any, 0, len(names))
			for index, name := range names {
				changes[name] = value
				switch replacement := value.(type) {
				case nil:
				case fields:
					// When changing source kinds, clear the selector that Helm would otherwise retain.
					source := maps.Clone(replacement)
					if index < len(defaults) {
						previous, _ := defaults[index].(fields)["valueFrom"].(fields)
						for key := range previous {
							if _, present := source[key]; !present {
								source[key] = nil
							}
						}
					}
					changes[name] = source
					expected = append(expected, fields{"name": name, "valueFrom": value})
				default:
					expected = append(expected, literal(name, fmt.Sprint(value)))
				}
			}
			data, err := json.Marshal(changes)
			Expect(err).NotTo(HaveOccurred())
			container := manager("--set-json", "manager.env="+string(data))
			if value == nil {
				Expect(container).NotTo(HaveKey("env"))
			} else {
				Expect(container["env"]).To(ConsistOf(expected))
			}
		}
	})

	It("keeps each value with its own name across mixed replacements, additions and removals", func() {
		input := createBasicKustomizeOutput(sampleProject) + `        env:
        - name: TOKEN
          valueFrom:
            secretKeyRef: {name: original, key: token, optional: true}
        - name: TOKEN_FILE
          valueFrom:
            configMapKeyRef: {name: paths, key: file, optional: false}
        - {name: PORT, value: "80"}
        - {name: PORT_NAME, value: http}
        - {name: REMOVE, value: obsolete}
`
		Expect(generateEnvChart(project, input)).To(Succeed())
		changes := `manager.env={
		  "TOKEN": {"secretKeyRef": null, "configMapKeyRef": {"name": "settings", "key": "public"}},
		  "TOKEN_FILE": {"configMapKeyRef": null, "secretKeyRef": {"name": "credentials", "key": "path"}},
		  "TOKEN_FILE_2": {"secretKeyRef": {"name": "credentials", "key": "other", "optional": true}},
		  "PORT": 8080, "port": false, "port.name": "001", "REMOVE": null
		}`
		updated := manager("--set-json", changes)
		Expect(updated["env"]).To(HaveExactElements(
			literal("PORT", "8080"), literal("PORT_NAME", "http"),
			fields{"name": "TOKEN", "valueFrom": fields{
				"configMapKeyRef": fields{"name": "settings", "key": "public"},
			}},
			fields{"name": "TOKEN_FILE", "valueFrom": fields{
				"secretKeyRef": fields{"name": "credentials", "key": "path"},
			}},
			fields{"name": "TOKEN_FILE_2", "valueFrom": fields{
				"secretKeyRef": fields{"name": "credentials", "key": "other", "optional": true},
			}},
			literal("port", "false"), literal("port.name", "001"),
		))
	})

	It("adds envFrom through values when the manager has no imports", func() {
		Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject))).To(Succeed())
		Expect(manager()).NotTo(HaveKey("envFrom"))
		updated := manager(setFlag, "manager.envFrom[0].configMapRef.name=settings")
		Expect(updated["envFrom"]).To(HaveExactElements(fields{"configMapRef": fields{"name": "settings"}}))

		By("omitting null selectors even when the chart has no local resources to rename")
		updated = manager("--set-json", `manager.envFrom=[{"configMapRef":{"name":"settings"},"secretRef":null}]`)
		Expect(updated["envFrom"]).To(HaveExactElements(fields{"configMapRef": fields{"name": "settings"}}))
	})

	DescribeTable("ignores a null envFrom selector when resolving a local resource name",
		func(kind, selector, cleared string) {
			const name = samplePrefix + "settings"
			manifests := createBasicKustomizeOutput(sampleProject) + fmt.Sprintf(`---
apiVersion: v1
kind: %s
metadata: {name: %s}
`, kind, name)
			Expect(generateEnvChart(project, manifests)).To(Succeed())

			override := fmt.Sprintf(`manager.envFrom=[{"prefix":"APP_","%s":{"name":%q,"optional":false},"%s":null}]`,
				selector, name, cleared)
			updated := manager(setFlag, "fullnameOverride=fleet", "--set-json", override)
			Expect(updated["envFrom"]).To(HaveExactElements(fields{
				"prefix": "APP_", selector: fields{"name": "fleet-settings", "optional": false},
			}))
		},
		Entry("with configMapRef set to null", "Secret", "secretRef", "configMapRef"),
		Entry("with secretRef set to null", "ConfigMap", "configMapRef", "secretRef"),
	)

	const oneSource = "specify exactly one of secretRef or configMapRef"
	DescribeTable("rejects invalid envFrom entries",
		func(entry, reason string) {
			Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject))).To(Succeed())
			override := `manager.envFrom=[{"secretRef":{"name":"credentials"}},` + entry + `]`
			output, err := templateEnvChart(project, "--set-json", override)
			Expect(err).To(HaveOccurred())
			Expect(string(output)).To(ContainSubstring("manager.envFrom[1]: " + reason))
		},
		Entry("a null selector", `{"secretRef":null}`, oneSource),
		Entry("a prefix and a null selector", `{"prefix":"APP_","configMapRef":null}`, oneSource),
		Entry("two sources", `{"secretRef":{"name":"credentials"},"configMapRef":{"name":"settings"}}`, oneSource),
		Entry("an empty reference", `{"secretRef":{}}`, "secretRef requires a name"),
		Entry("an empty name", `{"configMapRef":{"name":""}}`, "configMapRef requires a name"),
		Entry("a scalar reference", `{"secretRef":"credentials"}`, "secretRef requires a name"),
		Entry("a numeric name", `{"configMapRef":{"name":42}}`, "configMapRef requires a name"),
	)

	It("adds, replaces and clears envFrom through values on the same chart", func() {
		const secret = samplePrefix + "credentials"
		manifests := createBasicKustomizeOutput(sampleProject) + `        envFrom:
        - configMapRef: {name: defaults}
---
apiVersion: v1
kind: Secret
metadata:
  name: ` + secret + "\n"
		Expect(generateEnvChart(project, manifests)).To(Succeed())

		defaults := fields{"configMapRef": fields{"name": "defaults"}}
		Expect(manager()["envFrom"]).To(HaveExactElements(defaults))
		override := `manager.envFrom=[{"prefix":"APP_","secretRef":{"name":"` + secret + `"}},
			{"configMapRef":{"name":"settings","optional":true}}]`
		updated := manager(setFlag, "fullnameOverride=fleet", "--set-json", override, setFlag, "manager.env.MODE=debug")
		Expect(updated["envFrom"]).To(HaveExactElements(
			fields{"prefix": "APP_", "secretRef": fields{"name": "fleet-credentials"}},
			fields{"configMapRef": fields{"name": "settings", "optional": true}},
		))
		Expect(updated["env"]).To(HaveExactElements(literal("MODE", "debug")))
		Expect(manager("--set-json", "manager.envFrom=[]")).NotTo(HaveKey("envFrom"))
		Expect(manager()["envFrom"]).To(HaveExactElements(defaults))

		output, err := templateEnvChart(project, setFlag, "manager.envFrom=invalid")
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(ContainSubstring("manager.envFrom must be a list"))

		output, err = templateEnvChart(project, "--set-json", `manager.envFrom=["settings"]`)
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(ContainSubstring("manager.envFrom[0] must be a map"))
	})

	It("keeps literal text in names, values, prefixes and file paths", func() {
		manifests := createBasicKustomizeOutput(sampleProject) + `        env:
        - {name: MODE, value: plain}
        - {name: MESSAGE, value: "\tfirst\n\nsecond"}
        - name: SOURCE
          valueFrom:
            fileKeyRef: {volumeName: data, path: "\tfirst\n\nsecond.env", key: MESSAGE}
        - {name: "MODE<no value>", value: "before <no value> after"}
        - name: FILE
          valueFrom:
            fileKeyRef: {volumeName: data, path: "<no value>\u007f\u0085\n\nvars.env\n\n", key: DATA}
        envFrom:
        - {prefix: "P<no value>", secretRef: {name: credentials}}
`
		Expect(generateEnvChart(project, manifests)).To(Succeed())
		expected := containerNamed(objectNamed(decodeStrict(manifests), kindDeployment, controllerManager), "manager")
		rendered := manager("--set-json", `manager.env={"EXTRA<no value>":"<no value>\u007f\u0085"}`)
		Expect(rendered["envFrom"]).To(Equal(expected["envFrom"]))
		Expect(rendered["env"]).To(ConsistOf(append(expected["env"].([]any),
			literal("EXTRA<no value>", "<no value>\u007f\u0085"))))
	})

	It("shows the built variables in helm show values and renders one entry per name", func() {
		input := createBasicKustomizeOutput(sampleProject) + `        env:
        - {name: HOST, value: example.com}
        - {name: API_URL, value: "https://$(HOST)"}
        - name: WATCH_NAMESPACE
          valueFrom:
            fieldRef: {fieldPath: metadata.namespace}
        - {name: EMPTY}
        - {name: "ON", value: "001"}
        - {name: MESSAGE, value: "abc\n\n"}
`
		Expect(generateEnvChart(project, input)).To(Succeed())
		output, err := project.Run(exec.Command("helm", "show", "values", envChartPath))
		Expect(err).NotTo(HaveOccurred())
		var values fields
		Expect(yaml.UnmarshalStrict(output, &values)).To(Succeed())
		settings := values["manager"].(fields)
		Expect(settings["env"]).To(Equal(fields{
			"HOST": "example.com", "API_URL": "https://$(HOST)", "EMPTY": "", "ON": "001", "MESSAGE": "abc\n\n",
			"WATCH_NAMESPACE": fields{"fieldRef": fields{"fieldPath": "metadata.namespace"}},
		}))
		Expect(manager(setFlag, "manager.env.HOST=api,manager.env.WATCH_NAMESPACE=demo")["env"]).To(HaveExactElements(
			literal("EMPTY", ""), literal("HOST", "api"), literal("MESSAGE", "abc\n\n"),
			literal("ON", "001"), literal("WATCH_NAMESPACE", "demo"), literal("API_URL", "https://$(HOST)"),
		))
	})

	It("uses the same key order in values.yaml and the rendered manager, including additions", func() {
		input := createBasicKustomizeOutput(sampleProject) + `        env:
        - {name: VAR_2, value: second}
        - {name: VAR_10, value: tenth}
        - {name: ALPHA, value: first}
`
		Expect(generateEnvChart(project, input)).To(Succeed())
		output, err := project.Run(exec.Command("helm", "show", "values", envChartPath))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(output)).To(ContainSubstring(`  env:
    ALPHA: "first"
    VAR_10: "tenth"
    VAR_2: "second"`))
		Expect(manager(setFlag, "manager.env.MIDDLE=added,manager.env.VAR_2=changed")["env"]).To(HaveExactElements(
			literal("ALPHA", "first"), literal("MIDDLE", "added"), literal("VAR_10", "tenth"), literal("VAR_2", "changed"),
		))
	})

	It("requires clearing the original selector when replacing a packaged source", func() {
		Expect(generateEnvChart(project, kustomizeBuild(kustomizeOverlay{}))).To(Succeed())
		const change = "manager.env.WATCH_NAMESPACE.secretKeyRef.name=settings,manager.env.WATCH_NAMESPACE.secretKeyRef.key=ns"
		output, err := templateEnvChart(project, setFlag, change)
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(ContainSubstring("Set the previous source to null"))
		updated := manager(setFlag, change, setFlag, "manager.env.WATCH_NAMESPACE.fieldRef=null")
		Expect(updated["env"]).To(ContainElement(fields{"name": "WATCH_NAMESPACE", "valueFrom": fields{
			"secretKeyRef": fields{"name": "settings", "key": "ns"},
		}}))
	})

	It("orders references after merging a values file with CLI changes", func() {
		Expect(generateEnvChart(project, kustomizeBuild(kustomizeOverlay{}))).To(Succeed())
		const values = `manager:
  env:
    BUSYBOX_IMAGE: busybox:latest
    MEMCACHED_IMAGE: null
    WATCH_NAMESPACE: from-file
    Z_HOST: example.com
    A_URL: https://$(Z_HOST)
    DEBUG: false
`
		Expect(os.WriteFile(filepath.Join(project.Dir, "settings.yaml"), []byte(values), 0o644)).To(Succeed())
		args := []string{
			"-f", "settings.yaml", setStringFlag, `manager.env.WATCH_NAMESPACE=one\,two`,
			setStringFlag, `manager.env.region\.code=001`, setFlag, "manager.env.PORT=8080",
		}
		busybox := literal("BUSYBOX_IMAGE", "busybox:latest")
		watch := literal("WATCH_NAMESPACE", "one,two")
		host := literal("Z_HOST", "example.com")
		url := literal("A_URL", "https://$(Z_HOST)")
		debug := literal("DEBUG", "false")
		port := literal("PORT", "8080")
		code := literal("region.code", "001")
		Expect(manager(args...)["env"]).To(Equal([]any{busybox, debug, port, watch, host, code, url}))

		By("following a chain introduced by a CLI override")
		args = append(args, setStringFlag, "manager.env.Z_HOST=$(region.code).example.com")
		Expect(manager(args...)["env"]).To(HaveExactElements(
			busybox, debug, port, watch, code, literal("Z_HOST", "$(region.code).example.com"), url,
		))

		disabled := renderEnvChart(project, setFlag, "manager.enabled=false,manager.env.DEBUG=true")
		Expect(objectsOfKind(disabled, kindDeployment)).To(BeEmpty())
	})

	It("orders resolvable references before cycles without evaluating them", func() {
		manifests := createBasicKustomizeOutput(sampleProject) + `        env:
        - {name: Z_HOST, value: localhost}
        - {name: Z_LITERAL, value: "$$(Z_HOST)"}
        - {name: Z_PORT, value: "80"}
        - {name: A_URL, value: "https://$(Z_HOST):$(Z_PORT)"}
        - {name: OLD, value: unused}
        - {name: HEALTH_URL, value: "$(A_URL)/health"}
        - {name: CHECK, value: "$(MISSING) $$(SELF) $$$(HEALTH_URL)"}
        - {name: FORWARD, value: "$(LATER)"}
        - {name: LATER, value: "$(FORWARD)"}
        - {name: SELF, value: "$(SELF)"}
`
		Expect(generateEnvChart(project, manifests)).To(Succeed())
		container := manager(setFlag, "manager.env.Z_HOST=api,manager.env.Z_PORT=0,manager.env.OLD=null",
			setFlag, "manager.env.MISSING=null",
			setStringFlag, "manager.env.LITERAL=null")
		Expect(container["env"]).To(HaveExactElements(
			literal("LITERAL", "null"), literal("Z_HOST", "api"), literal("Z_LITERAL", "$$(Z_HOST)"),
			literal("Z_PORT", "0"), literal("A_URL", "https://$(Z_HOST):$(Z_PORT)"),
			literal("HEALTH_URL", "$(A_URL)/health"), literal("CHECK", "$(MISSING) $$(SELF) $$$(HEALTH_URL)"),
			literal("FORWARD", "$(LATER)"), literal("LATER", "$(FORWARD)"), literal("SELF", "$(SELF)"),
		))
	})

	It("switches between references in two values files when the second clears the first selector", func() {
		Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject))).To(Succeed())
		const first = `manager:
  env:
    TOKEN:
      configMapKeyRef: {name: settings, key: token}
    LOG_LEVEL: info
`
		const second = `manager:
  env:
    TOKEN:
      secretKeyRef: {name: credentials, key: token}
`
		Expect(os.WriteFile("base.yaml", []byte(first), 0o644)).To(Succeed())
		Expect(os.WriteFile("site.yaml", []byte(second), 0o644)).To(Succeed())
		args := []string{"-f", "base.yaml", "-f", "site.yaml", setFlag, "manager.env.LOG_LEVEL=debug"}
		output, err := templateEnvChart(project, args...)
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(ContainSubstring("manager.env.TOKEN"))

		Expect(os.WriteFile("site.yaml", []byte(second+"      configMapKeyRef: null\n"), 0o644)).To(Succeed())
		Expect(manager(args...)["env"]).To(Equal([]any{
			literal("LOG_LEVEL", "debug"),
			fields{"name": "TOKEN", "valueFrom": fields{
				"secretKeyRef": fields{"name": "credentials", "key": "token"},
			}},
		}))
	})

	It("sets one operand image and keeps the remaining placeholders and memory limit", func() {
		var manifests strings.Builder
		manifests.WriteString(createBasicKustomizeOutput(sampleProject))
		manifests.WriteString(`        env:
        - name: MEMORY_LIMIT_BYTES
          valueFrom:
            resourceFieldRef: {resource: limits.memory, divisor: "1"}
`)
		expected := []any{fields{"name": "MEMORY_LIMIT_BYTES", "valueFrom": fields{
			"resourceFieldRef": fields{"resource": "limits.memory", "divisor": "1"},
		}}}
		for index := range 24 {
			name := fmt.Sprintf("RELATED_IMAGE_%d", index)
			fmt.Fprintf(&manifests, "        - name: %s\n", name)
			expected = append(expected, literal(name, ""))
		}
		Expect(generateEnvChart(project, manifests.String())).To(Succeed())
		Expect(manager()["env"]).To(ConsistOf(expected))
		image := "registry.example.com:5000/example/operand@sha256:" + strings.Repeat("a", 64)
		expected[11] = literal("RELATED_IMAGE_10", image)
		expected = append(expected, literal("DEBUG", "false"))
		changed := manager(setStringFlag, "manager.env.RELATED_IMAGE_10="+image, setFlag, "manager.env.DEBUG=false")
		Expect(changed["env"]).To(ConsistOf(expected))
	})

	It("lets the installer set the first variable when the manager has no defaults", func() {
		for _, suffix := range []string{"", "        env: []\n", "        env: null\n"} {
			Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject)+suffix)).To(Succeed())
			Expect(manager()).NotTo(HaveKey("env"))
			Expect(manager(setFlag, "manager.env.LOG_LEVEL=debug")["env"]).To(Equal([]any{literal("LOG_LEVEL", "debug")}))
		}
	})

	It("keeps packaged values until --force refreshes the project defaults", func() {
		plain := createBasicKustomizeOutput(sampleProject)
		Expect(generateEnvChart(project, plain)).To(Succeed())
		setPackagedEnv(fields{"MODE": "custom"})

		updated := plain + `        env:
        - name: MODE
          value: default
        - name: EXTRA
          value: added
`
		Expect(generateEnvChart(project, updated)).To(Succeed())
		Expect(manager()["env"]).To(Equal([]any{literal("MODE", "custom")}))
		Expect(generateEnvChart(project, updated, "--force")).To(Succeed())
		Expect(manager()["env"]).To(Equal([]any{literal("EXTRA", "added"), literal("MODE", "default")}))
		Expect(generateEnvChart(project, plain, "--force")).To(Succeed())
		Expect(manager()).NotTo(HaveKey("env"))
	})

	It("rejects malformed or ambiguous values before the chart reaches Kubernetes", func() {
		Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject))).To(Succeed())
		for _, setting := range []string{
			`env=[]`, `env={"A":[]}`, `env={"A":{}}`, `env={"BAD=NAME":"x"}`,
			`env={"A":{"fieldRef":"bad"}}`, `env={"A":{"valueFrom":{"fieldRef":{"fieldPath":"metadata.name"}}}}`,
			`env={"A":{"fieldRef":{"fieldPath":"metadata.name"},"secretKeyRef":{"name":"creds","key":"token"}}}`,
			`env={"":"x"}`, `env={"café":"x"}`,
		} {
			output, err := templateEnvChart(project, "--set-json", "manager."+setting)
			Expect(err).To(HaveOccurred(), "manager.%s should fail", setting)
			Expect(string(output)).To(ContainSubstring("manager.env"), "manager.%s failed unexpectedly", setting)
		}
	})

	It("removes defaults and overrides with null without restoring a hidden value", func() {
		const deletion = "manager.env.MODE=null"
		input := createBasicKustomizeOutput(sampleProject) + "        env: [{name: MODE, value: project}]\n"
		Expect(generateEnvChart(project, input)).To(Succeed())
		const settings = "manager:\n  env:\n    MODE: custom\n"
		Expect(os.WriteFile(filepath.Join(project.Dir, "settings.yaml"), []byte(settings), 0o644)).To(Succeed())

		By("deleting an entry supplied in a separate file")
		Expect(manager("-f", "settings.yaml")["env"]).To(HaveExactElements(literal("MODE", "custom")))
		Expect(manager("-f", "settings.yaml", setFlag, deletion)).NotTo(HaveKey("env"))

		By("removing a packaged setting without restoring the original value")
		setPackagedEnv(fields{"MODE": "custom"})
		Expect(manager()["env"]).To(HaveExactElements(literal("MODE", "custom")))
		Expect(manager(setFlag, deletion)).NotTo(HaveKey("env"))
		Expect(manager(setFlag, "manager.env=null")).NotTo(HaveKey("env"))
		Expect(manager("--set-json", "manager.env={}")["env"]).To(HaveExactElements(literal("MODE", "custom")))
	})

	It("preserves quoted names and formats numeric settings as decimal strings", func() {
		Expect(generateEnvChart(project, createBasicKustomizeOutput(sampleProject))).To(Succeed())
		const settings = `manager:
  env:
    "ON": "yes"
    "Y": "true"
    THRESHOLD: 1000000
    RATE: 0.00001
    QUOTED: "1234567890123456789"
`
		Expect(os.WriteFile(filepath.Join(project.Dir, "numeric.yaml"), []byte(settings), 0o644)).To(Succeed())
		Expect(manager("-f", "numeric.yaml")["env"]).To(HaveExactElements(
			literal("ON", "yes"), literal("QUOTED", "1234567890123456789"),
			literal("RATE", "0.00001"), literal("THRESHOLD", "1000000"), literal("Y", "true"),
		))
	})
})
