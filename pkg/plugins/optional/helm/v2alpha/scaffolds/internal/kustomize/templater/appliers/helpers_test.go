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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// containerNameIn returns the name of the manager container of the Deployment in content.
func containerNameIn(content string) string {
	deployment := &unstructured.Unstructured{}
	ExpectWithOffset(1, sigsyaml.Unmarshal([]byte(content), &deployment.Object)).To(Succeed())
	return ManagerContainerNameOf(deployment)
}

const (
	apiVersionKey = "apiVersion"
	kindKey       = "kind"
	nameKey       = "name"
	cpuKey        = "cpu"
	memoryKey     = "memory"
	metadataKey   = "metadata"
	specKey       = k8sObjectSpecField
	containersKey = "containers"
	imageKey      = "image"
	managerVal    = "manager"
)

var _ = Describe("withBlockScalarsHidden", func() {
	DescribeTable("preserves placeholder-shaped user content",
		func(yamlContent string) {
			Expect(withBlockScalarsHidden(yamlContent, func(s string) string { return s })).To(Equal(yamlContent))
		},
		Entry("a placeholder-shaped line inside a block scalar",
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\ndata:\n  script: |\n    __kubebuilder_hidden_line_0__\n    echo hello\n"),
		Entry("placeholder-shaped scalar values",
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\ndata:\n  marker: __kubebuilder_hidden_line_999__\n  script: |\n    echo __kubebuilder_hidden_line_0__\n"),
	)
})

var _ = Describe("blockScalarLines", func() {
	DescribeTable("marks the text lines of multi-line values",
		func(yamlContent string, want []bool) {
			Expect(blockScalarLines(strings.Split(yamlContent, "\n"))).To(Equal(want))
		},
		Entry("a literal value with lines like YAML keys",
			"a: |\n  labels:\n    x: y\nb: c", []bool{false, true, true, false}),
		Entry("chomping and indentation indicators",
			"a: |2-\n    indented\n  text\nb: >+\n  folded\nc: d", []bool{false, true, true, false, true, false}),
		Entry("blank lines inside the text",
			"a: |\n  one\n\n  two\nb: c", []bool{false, true, true, true, false}),
		Entry("a multi-line value that is a list item",
			"- |\n  labels:\n- name: x", []bool{false, true, false}),
		Entry("a value in a list item, followed by the item's other keys",
			"- command: |\n    labels:\n  name: x", []bool{false, true, false}),
		Entry("a quoted value that is a pipe", "a: '|'\n  b: c", []bool{false, false}),
		Entry("a quoted value that ends with a pipe", "a: \"x: |\"\nb: c", []bool{false, false}),
		Entry("a plain value that ends with a pipe", "a: x |y\n  b: c", []bool{false, false}),
	)
})

var _ = Describe("FindManagerContainerRange", func() {
	// kustomize quotes a container name that YAML reads as a number, so the annotation and the name
	// match only once both are decoded.
	It("should find the container that the annotation names when kustomize quotes its name", func() {
		yaml := `spec:
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: "123"
    spec:
      containers:
      - image: sidecar:v1
        name: sidecar
      - image: controller:latest
        name: "123"`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(9))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[end]).To(ContainSubstring(`name: "123"`))
	})

	It("should find manager when name is the first field", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - name: manager
        image: controller:latest
        args:
        - --leader-elect`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[start]).To(ContainSubstring("- name: manager"))
	})

	It("should find manager when fields are alphabetically sorted (yaml.Marshal)", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - args:
        - --leader-elect
        env:
        - name: BUSYBOX_IMAGE
          value: busybox:1.36.1
        image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[start]).To(ContainSubstring("- args:"))
	})

	It("should find manager at index 1 when sidecar is first (name-first fields)", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - name: sidecar
        image: sidecar:v1
        resources:
          limits:
            cpu: 100m
      - name: manager
        image: controller:latest
        args:
        - --leader-elect`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(9))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[start]).To(ContainSubstring("- name: manager"))
	})

	It("should find manager at index 1 when fields are alphabetically sorted", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - image: sidecar:v1
        name: sidecar
        resources:
          limits:
            cpu: 100m
      - args:
        - --leader-elect
        image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(9))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[start]).To(ContainSubstring("- args:"))
		Expect(lines[end]).To(ContainSubstring("cpu: 500m"))
	})

	It("should scope range to manager only, excluding sidecar lines", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - image: sidecar:v1
        name: sidecar
        resources:
          limits:
            cpu: 100m
            memory: 64Mi
      - args:
        - --leader-elect
        image: controller:latest
        name: manager`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).To(ContainSubstring("controller:latest"))
		Expect(rangeContent).NotTo(ContainSubstring("sidecar"))
	})

	It("should not match env var named 'manager' as the container name", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - env:
        - name: manager
          value: "true"
        image: sidecar:v1
        name: sidecar
      - image: controller:latest
        name: manager`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(9))
		Expect(end).To(Equal(len(lines) - 1))
		Expect(lines[start]).To(ContainSubstring("- image:"))
	})

	It("should handle nested list fields without false container boundaries", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - args:
        - --metrics-bind-address=:8443
        - --health-probe-bind-address=:8081
        env:
        - name: POD_NAMESPACE
          value: default
        - name: LOG_LEVEL
          value: info
        image: controller:latest
        name: manager`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(len(lines) - 1))

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("--metrics-bind-address"))
		Expect(rangeContent).To(ContainSubstring("POD_NAMESPACE"))
		Expect(rangeContent).To(ContainSubstring("name: manager"))
	})

	It("should use default-container annotation for custom container name", func() {
		yaml := `spec:
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: controller-test
    spec:
      containers:
      - image: controller:latest
        name: controller-test`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		Expect(start).To(Equal(7))
		Expect(end).To(Equal(8))
	})

	It("should return (-1, -1) when no containers section exists", func() {
		yaml := `spec:
  template:
    spec:
      serviceAccountName: test`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		Expect(start).To(Equal(-1))
		Expect(end).To(Equal(-1))
	})

	// kubectl uses the first container when no annotation names another, and so does the chart.
	It("should return the first container when no container has the manager name", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - name: sidecar
        image: sidecar:v1
      - name: proxy
        image: proxy:v2`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(5))
	})

	// An annotation may name a container that the pod does not have.
	It("should return the container named manager when the annotation names none of the containers", func() {
		yaml := `spec:
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: missing
    spec:
      containers:
      - name: sidecar
        image: sidecar:v1
      - name: manager
        image: controller:latest`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		Expect(start).To(Equal(9))
		Expect(end).To(Equal(10))
	})

	It("should return (-1, -1) when there is no container", func() {
		start, end := FindManagerContainerRange("spec:\n  template:\n    spec:\n      volumes: []", managerVal)
		Expect(start).To(Equal(-1))
		Expect(end).To(Equal(-1))
	})

	It("should stop the range at the next container", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m
      - image: sidecar:v1
        name: sidecar`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(8))

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).NotTo(ContainSubstring("sidecar"))
	})

	It("should stop at sibling fields like volumes:", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m
      volumes:
      - name: data
        emptyDir: {}
      serviceAccountName: controller-manager`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(8))

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).NotTo(ContainSubstring("volumes:"))
		Expect(rangeContent).NotTo(ContainSubstring("serviceAccountName"))
	})

	It("should not match a volume named manager", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - name: sidecar
        image: sidecar:v1
      volumes:
      - name: manager
        configMap:
          name: manager-config`

		// The first container, not the volume.
		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(5))
	})

	It("should not match a port or volumeMount named manager", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - args:
        - --leader-elect
        name: manager
        ports:
        - containerPort: 8080
          name: manager
        volumeMounts:
        - mountPath: /data
          name: manager
      - image: sidecar:v1
        name: sidecar
        ports:
        - containerPort: 9090
          name: manager`

		start, end := FindManagerContainerRange(yaml, containerNameIn(yaml))
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(12))

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).NotTo(ContainSubstring("sidecar"))
	})

	It("should handle Helm directives inside container block", func() {
		yaml := `spec:
  template:
    spec:
      containers:
      - args:
        - --leader-elect
        env:
        {{- if or .Values.manager.env }}
          {{- toYaml .Values.manager.env | nindent 8 }}
        {{- end }}
        image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m`

		start, end := FindManagerContainerRange(yaml, managerVal)
		lines := strings.Split(yaml, "\n")
		Expect(start).To(Equal(4))
		Expect(end).To(Equal(len(lines) - 1))

		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).To(ContainSubstring("--leader-elect"))
	})

	It("finds the manager container in sigs.k8s.io/yaml output when a sidecar comes before it", func() {
		deployment := map[string]any{
			apiVersionKey: "apps/v1",
			kindKey:       "Deployment",
			metadataKey: map[string]any{
				nameKey: "test-controller-manager",
			},
			specKey: map[string]any{
				"template": map[string]any{
					metadataKey: map[string]any{
						annotationsField: map[string]any{
							"kubectl.kubernetes.io/default-container": managerVal,
						},
					},
					specKey: map[string]any{
						containersKey: []any{
							map[string]any{
								nameKey:  "sidecar",
								imageKey: "sidecar:v1",
								"env": []any{
									map[string]any{nameKey: "SIDECAR_MODE", envValueKey: "active"},
								},
								"resources": map[string]any{
									"limits": map[string]any{cpuKey: "100m", memoryKey: "64Mi"},
								},
							},
							map[string]any{
								nameKey:  managerVal,
								imageKey: "controller:latest",
								"args":   []any{"--leader-elect", "--health-probe-bind-address=:8081"},
								"env": []any{
									map[string]any{nameKey: "MANAGER_ENV", envValueKey: "production"},
								},
								"resources": map[string]any{
									"limits":   map[string]any{cpuKey: "500m", memoryKey: "128Mi"},
									"requests": map[string]any{cpuKey: "10m", memoryKey: "64Mi"},
								},
							},
						},
					},
				},
			},
		}

		yamlBytes, err := sigsyaml.Marshal(deployment)
		Expect(err).NotTo(HaveOccurred())
		yamlContent := string(yamlBytes)

		start, end := FindManagerContainerRange(yamlContent, containerNameIn(yamlContent))
		Expect(start).To(BeNumerically(">=", 0), "should find manager in yaml.Marshal output")

		lines := strings.Split(yamlContent, "\n")
		rangeContent := strings.Join(lines[start:end+1], "\n")

		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).To(ContainSubstring("controller:latest"))
		Expect(rangeContent).To(ContainSubstring("--leader-elect"))
		Expect(rangeContent).NotTo(ContainSubstring("name: sidecar"))
		Expect(rangeContent).NotTo(ContainSubstring("sidecar:v1"))
		Expect(rangeContent).NotTo(ContainSubstring("SIDECAR_MODE"))
	})

	It("should not false-positive on nested name fields in yaml.Marshal output", func() {
		deployment := map[string]any{
			apiVersionKey: "apps/v1",
			kindKey:       "Deployment",
			metadataKey: map[string]any{
				nameKey: "test-controller-manager",
			},
			specKey: map[string]any{
				"template": map[string]any{
					metadataKey: map[string]any{
						annotationsField: map[string]any{
							"kubectl.kubernetes.io/default-container": managerVal,
						},
					},
					specKey: map[string]any{
						containersKey: []any{
							map[string]any{
								nameKey:  "sidecar",
								imageKey: "sidecar:v1",
								"ports": []any{
									map[string]any{"containerPort": 9090, nameKey: managerVal},
								},
							},
							map[string]any{
								nameKey:  managerVal,
								imageKey: "controller:latest",
								"args":   []any{"--leader-elect"},
								"volumeMounts": []any{
									map[string]any{nameKey: managerVal, "mountPath": "/data"},
								},
							},
						},
						"volumes": []any{
							map[string]any{nameKey: managerVal, "emptyDir": map[string]any{}},
						},
					},
				},
			},
		}

		yamlBytes, err := sigsyaml.Marshal(deployment)
		Expect(err).NotTo(HaveOccurred())
		yamlContent := string(yamlBytes)

		start, end := FindManagerContainerRange(yamlContent, containerNameIn(yamlContent))
		Expect(start).To(BeNumerically(">=", 0),
			"should find manager despite nested name: manager fields")

		lines := strings.Split(yamlContent, "\n")
		rangeContent := strings.Join(lines[start:end+1], "\n")

		By("the range includes the actual manager container")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).To(ContainSubstring("controller:latest"))
		Expect(rangeContent).To(ContainSubstring("--leader-elect"))

		By("the range excludes the sidecar despite its port being named manager")
		Expect(rangeContent).NotTo(ContainSubstring("name: sidecar"))
		Expect(rangeContent).NotTo(ContainSubstring("sidecar:v1"))

		By("the range excludes the volumes section")
		Expect(rangeContent).NotTo(ContainSubstring("emptyDir"))
	})
})

var _ = Describe("ManagerEnvironment.Apply", func() {
	It("should not break FindManagerContainerRange for subsequent callers", func() {
		yaml := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-controller-manager
spec:
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: manager
    spec:
      containers:
      - args:
        - --leader-elect
        image: controller:latest
        name: manager
        resources:
          limits:
            cpu: 500m`

		result := ManagerEnvironment{}.Apply(yaml, containerNameIn(yaml), "operator")

		By("the Helm env directive should be indented, not at column 0")
		for line := range strings.SplitSeq(result, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.Contains(trimmed, "operator.managerEnv") && !strings.HasPrefix(trimmed, "#") {
				_, indent := LeadingWhitespace(line)
				Expect(indent).To(BeNumerically(">", 0),
					"Helm env directive must not be at indent 0: %q", line)
			}
		}

		By("FindManagerContainerRange should still find the manager after env templating")
		start, end := FindManagerContainerRange(result, containerNameIn(yaml))
		Expect(start).To(BeNumerically(">=", 0),
			"FindManagerContainerRange must not return -1 after ManagerEnvironment.Apply")

		lines := strings.Split(result, "\n")
		rangeContent := strings.Join(lines[start:end+1], "\n")
		Expect(rangeContent).To(ContainSubstring("name: manager"))
		Expect(rangeContent).To(ContainSubstring("operator.managerEnv"))
	})
})

// withPodLabel adds a label line to the pod template of deployment.
func withPodLabel(deployment, label string) string {
	const lastPodLabel = "        control-plane: controller-manager\n"
	Expect(strings.Count(deployment, lastPodLabel)).To(Equal(1))
	return strings.Replace(deployment, lastPodLabel, lastPodLabel+label, 1)
}

// defaultContainerDeployment returns a Deployment with a container "sidecar" before "manager" and the
// given Deployment and pod template annotations. An empty string leaves out that block.
func defaultContainerDeployment(deploymentAnnotations, podAnnotations string) string {
	content := `apiVersion: apps/v1
kind: Deployment
metadata:
`
	if deploymentAnnotations != "" {
		content += "  annotations:\n" + deploymentAnnotations
	}
	content += `  name: controller-manager
spec:
  template:
    metadata:
`
	if podAnnotations != "" {
		content += "      annotations:\n" + podAnnotations
	}
	return content + `      labels:
        control-plane: controller-manager
    spec:
      containers:
      - args:
        - --sidecar-mode
        image: sidecar:v1
        name: sidecar
      - args:
        - --leader-elect
        image: controller:latest
        name: manager
`
}

var _ = Describe("ManagerContainerNameOf", func() {
	defaultContainer := func(indent, name string) string {
		return indent + common.DefaultContainerAnnotation + ": " + name + "\n"
	}
	const (
		deploymentIndent = "    "
		podIndent        = "        "
	)
	// A volume claim template that names the sidecar container, which kubectl does not read.
	const volumeClaimTemplateNamingOther = `      volumes:
      - ephemeral:
          volumeClaimTemplate:
            metadata:
              annotations:
                kubectl.kubernetes.io/default-container: sidecar
        name: sailor-claim
`
	const deploymentWithoutPodMetadata = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: controller-manager
spec:
  template:
    spec:
      containers:
      - image: sidecar:v1
        name: sidecar
      - image: controller:latest
        name: manager
`
	// A multi-line annotation of the Deployment whose text has the keys of a pod template.
	const noteLikePodTemplate = `    crew.testproject.org/note: |
      template:
        metadata:
          annotations:
            kubectl.kubernetes.io/default-container: sidecar
`

	DescribeTable("returns the container the pod template annotation names, or the one named manager",
		func(content, want string) {
			Expect(containerNameIn(content)).To(Equal(want))

			start, end := FindManagerContainerRange(content, containerNameIn(content))
			Expect(start).To(BeNumerically(">=", 0))
			lines := strings.Split(content, "\n")
			Expect(strings.Join(lines[start:end+1], "\n")).To(ContainSubstring("name: " + want))
			Expect(lines[start-1]).NotTo(ContainSubstring("name: " + want))
		},
		Entry("an annotation only in a volume claim template: the container named manager",
			defaultContainerDeployment("", "")+volumeClaimTemplateNamingOther, managerVal),
		Entry("an annotation only on the pod template, naming the sidecar container",
			defaultContainerDeployment("", defaultContainer(podIndent, otherValue)), otherValue),
		Entry("the same annotation on the Deployment and the pod template, naming the sidecar container",
			defaultContainerDeployment(defaultContainer(deploymentIndent, otherValue),
				defaultContainer(podIndent, otherValue)), otherValue),
		Entry("different annotations on the Deployment and the pod template: the pod template one",
			defaultContainerDeployment(defaultContainer(deploymentIndent, otherValue),
				defaultContainer(podIndent, managerVal)), managerVal),
		Entry("an annotation in the text of a multi-line Deployment annotation: the pod template one",
			defaultContainerDeployment(deploymentIndent+"crew.testproject.org/note: |\n"+
				defaultContainer(deploymentIndent+"  ", otherValue),
				defaultContainer(podIndent, managerVal)), managerVal),
		Entry("an annotation only in the text of a multi-line pod annotation: the container named manager",
			defaultContainerDeployment("", podIndent+"crew.testproject.org/note: |\n"+
				defaultContainer(podIndent+"  ", otherValue)), managerVal),
		// kubectl reads the annotation on pods only.
		Entry("an annotation only on the Deployment: the container named manager",
			defaultContainerDeployment(defaultContainer(deploymentIndent, otherValue), ""), managerVal),
		Entry("a pod annotation naming the sidecar container, next to a null annotation",
			defaultContainerDeployment("", podIndent+"crew.testproject.org/note: null\n"+
				defaultContainer(podIndent, otherValue)), otherValue),
		Entry("an empty quoted pod annotation: the container named manager",
			defaultContainerDeployment(defaultContainer(deploymentIndent, otherValue),
				defaultContainer(podIndent, `""`)), managerVal),
		Entry("a quoted pod annotation: the container it names, without the quotes",
			defaultContainerDeployment("", defaultContainer(podIndent, `"`+otherValue+`"`)), otherValue),
		Entry("no default-container annotation: the container named manager",
			defaultContainerDeployment("", ""), managerVal),
		Entry("an annotation in a volume claim template, pods without metadata: the container named manager",
			deploymentWithoutPodMetadata+volumeClaimTemplateNamingOther, managerVal),
		Entry("the key as a pod label, with another pod annotation: the container named manager",
			withPodLabel(defaultContainerDeployment("", podIndent+"crew.testproject.org/shift: night\n"),
				defaultContainer(podIndent, otherValue)), managerVal),
		Entry("a Deployment annotation whose text looks like a pod template: the pod template annotation",
			defaultContainerDeployment(noteLikePodTemplate, defaultContainer(podIndent, managerVal)), managerVal),
		Entry("the key as a pod label, with no pod annotations: the container named manager",
			withPodLabel(defaultContainerDeployment("", ""), defaultContainer(podIndent, otherValue)), managerVal),
		Entry("the key as a pod label with another value than the pod annotation: the pod annotation",
			withPodLabel(defaultContainerDeployment("", defaultContainer(podIndent, managerVal)),
				defaultContainer(podIndent, otherValue)), managerVal),
		Entry("the key as a pod label, with a pod annotation naming the sidecar container: that container",
			withPodLabel(defaultContainerDeployment("", defaultContainer(podIndent, otherValue)),
				defaultContainer(podIndent, managerVal)), otherValue),
	)

	// kubectl reads the annotation on pods only, so the chart does not read it on the Deployment.
	It("templates the container named manager when only the Deployment annotation names another one", func() {
		content := defaultContainerDeployment(defaultContainer(deploymentIndent, otherValue), "")

		templated := TemplateDeploymentFields("test-project", "test-project", containerNameIn(content), content)
		start, end := FindManagerContainerRange(templated, containerNameIn(content))
		Expect(start).To(BeNumerically(">=", 0), "got:\n%s", templated)
		container := strings.Join(strings.Split(templated, "\n")[start:end+1], "\n")
		Expect(container).To(ContainSubstring(".Values.manager.image.repository"))
		Expect(container).To(ContainSubstring("name: " + managerVal))
		Expect(container).NotTo(ContainSubstring("sidecar:v1"))
		Expect(templated).To(ContainSubstring("        image: sidecar:v1\n"))

		By("the values can replace the annotation, which the chart renders after the container")
		metadata := deploymentMetadataSlice(templateManagerMetadata(testChartName, templated))
		for value, want := range map[string]string{"": otherValue, "replaced": "replaced"} {
			values := map[string]any{}
			if value != "" {
				values[managerVal] = map[string]any{annotationsField: map[string]any{common.DefaultContainerAnnotation: value}}
			}
			rendered, err := renderTemplate(metadata, values)
			Expect(err).NotTo(HaveOccurred(), "template:\n%s", metadata)
			Expect(annotationsOf(decodeResource(rendered))).To(HaveKeyWithValue(common.DefaultContainerAnnotation, want))
		}
	})
})
