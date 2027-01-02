//go:build integration

/*
Copyright 2027 The Kubernetes Authors.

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

package v2alpha

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

var _ = Describe("Editing Helm charts", func() {
	const (
		projectFile = `version: "3"
domain: example.org
projectName: sample
repo: example.org/sample
layout:
- go.kubebuilder.io/v4
plugins:
  other.example.org/v1:
    enabled: true
`
		v1 = "  helm.kubebuilder.io/v1-alpha: {}\n"
		v2 = `  helm.kubebuilder.io/v2-alpha:
    manifests: bundle.yaml
    output: dist
`
		bundled = `  helm.example.org/v2-alpha:
    manifests: bundle.yaml
    output: dist
    custom: {labels: [keep, these]}
`
		workflow = ".github/workflows/test-chart.yml"
		values   = "dist/chart/values.yaml"
	)
	var project *utils.TestContext

	write := func(path, contents string) {
		GinkgoHelper()
		Expect(os.MkdirAll(filepath.Dir(path), 0o755)).To(Succeed())
		Expect(os.WriteFile(path, []byte(contents), 0o600)).To(Succeed())
	}

	BeforeEach(func() {
		dir := GinkgoT().TempDir()
		GinkgoT().Chdir(dir)
		var err error
		project, err = utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on",
			"KUBECONFIG="+filepath.Join(dir, "missing-kubeconfig"))
		Expect(err).NotTo(HaveOccurred())
		project.Dir = dir
	})

	DescribeTable("rejects a Helm v1 project before running make or writing files", func(flags ...string) {
		files := map[string]string{
			"PROJECT":                             projectFile + v1,
			"Makefile":                            "manifests:\n\t@touch make-ran\n",
			workflow:                              "name: Custom chart workflow\n",
			values:                                "controllerManager: {replicas: 3}\n",
			"dist/chart/templates/rbac/role.yaml": "{{- if .Values.rbac.enable }}\n{{- end -}}\n",
		}
		for path, contents := range files {
			write(path, contents)
		}

		output, err := project.RunKubebuilder(append([]string{"edit", "--plugins=helm/v2-alpha"}, flags...)...)
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(And(
			ContainSubstring("helm/v1-alpha is no longer supported"),
			ContainSubstring("Migrate your chart to helm/v2-alpha"),
			ContainSubstring("https://book.kubebuilder.io/migration/helm"),
		))
		Expect("make-ran").NotTo(BeAnExistingFile())
		Expect("dist/chart/Chart.yaml").NotTo(BeAnExistingFile())
		for path, contents := range files {
			Expect(os.ReadFile(path)).To(Equal([]byte(contents)), path)
		}
	},
		Entry("without --force"),
		Entry("with --force", "--force"),
	)

	DescribeTable("stops before writing when a bundle cannot be identified", func(entries, message string) {
		source := projectFile + v1 + entries
		write("PROJECT", source)
		write("Makefile", "manifests:\n\t@touch make-ran\n")
		output, err := project.RunKubebuilder("edit", "--plugins=helm/v2-alpha", "--force")
		Expect(err).To(HaveOccurred())
		Expect(string(output)).To(ContainSubstring(message))
		Expect("make-ran").NotTo(BeAnExistingFile())
		Expect(os.ReadFile("PROJECT")).To(Equal([]byte(source)))
	},
		Entry("two matching keys", bundled+"  helm.second.org/v2-alpha: {output: charts}\n", "multiple Helm v2 entries"),
		Entry("an unrelated plugin", "  helm.other.org/v2-alpha: {enabled: true}\n", "helm/v1-alpha is no longer supported"),
		Entry("no recorded paths", "  helm.other.org/v2-alpha: {}\n", "helm/v1-alpha is no longer supported"),
		Entry("an unrelated output field", "  helm.other.org/v2-alpha: {output: {tag: custom}}\n",
			"helm/v1-alpha is no longer supported"),
	)

	DescribeTable("refreshes a conflicted role and keeps the recorded Helm v2 settings", func(legacy, current string) {
		const custom = "manager: {replicas: 3}\ncustom: {greeting: hello}\n"
		const role = "dist/chart/templates/rbac/manager-role.yaml"
		write("PROJECT", projectFile+legacy+current)
		write("Makefile", "# custom targets\n")
		write(values, custom)
		write(role, "<<<<<<< HEAD\n=======\n{{- end -}}\n>>>>>>> original\n")
		write("bundle.yaml", `apiVersion: apps/v1
kind: Deployment
metadata:
  name: sample-controller-manager
  namespace: sample-system
spec:
  template:
    spec:
      containers:
      - name: manager
        image: controller:latest
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: sample-manager-role
rules:
- apiGroups: [apps]
  resources: [statefulsets]
  verbs: [list, watch]
`)

		const cleanup = "removing the obsolete helm/v1-alpha entry from PROJECT"
		output, err := project.RunKubebuilder("edit", "--plugins=helm/v2-alpha", "--manifests=bundle.yaml")
		Expect(err).NotTo(HaveOccurred(), string(output))
		if legacy != "" {
			Expect(string(output)).To(And(ContainSubstring("WARN"), ContainSubstring(cleanup),
				ContainSubstring("already uses helm/v2-alpha")))
		} else {
			Expect(string(output)).NotTo(ContainSubstring(cleanup))
		}
		Expect(os.ReadFile("PROJECT")).To(MatchYAML(projectFile + current))
		Expect(os.ReadFile("Makefile")).To(Equal([]byte("# custom targets\n")))
		Expect(os.ReadFile(values)).To(Equal([]byte(custom)))
		Expect(os.ReadFile(role)).To(And(ContainSubstring("statefulsets"), Not(ContainSubstring("<<<<<<<"))))
		Expect("dist/chart/templates/manager/manager.yaml").To(BeAnExistingFile())
	},
		Entry("with v2 only", "", v2),
		Entry("with both v1 and v2", v1, v2),
		Entry("with v1 and a bundle recorded only in plugins", v1, bundled),
		Entry("with only a bundle after cleanup", "", bundled),
	)
})
