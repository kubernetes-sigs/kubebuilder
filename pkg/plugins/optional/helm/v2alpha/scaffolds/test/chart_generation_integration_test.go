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
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
	"helm.sh/helm/v3/pkg/action"
	helmChartLoader "helm.sh/helm/v3/pkg/chart/loader"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds"
)

var _ = Describe("Chart Generation Integration Tests", func() {
	var (
		fs             machinery.Filesystem
		tmpDir         string
		manifestsFile  string
		outputDir      string
		projectConfig  config.Config
		scaffolderBase plugins.Scaffolder
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "helm-chart-gen-test-*")
		Expect(err).NotTo(HaveOccurred())

		err = os.Chdir(tmpDir)
		Expect(err).NotTo(HaveOccurred())

		fs = machinery.Filesystem{
			FS: afero.NewBasePathFs(afero.NewOsFs(), tmpDir),
		}

		projectConfig = cfgv3.New()
		projectConfig.SetProjectName("test-project")
		projectConfig.SetDomain("example.io")

		manifestsFile = filepath.Join(tmpDir, "dist", "install.yaml")
		outputDir = "dist"
	})

	AfterEach(func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		}
	})

	Context("a project with a CRD and RBAC", func() {
		It("should generate a chart whose templates follow the config/ directories", func() {
			kustomizeYAML := createKustomizeWithCRDAndRBAC("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")

			By("verifying templates directory structure matches config/ structure")
			expectedDirs := []string{
				"templates/manager",
				"templates/rbac",
				"templates/crd",
			}
			for _, dir := range expectedDirs {
				dirPath := filepath.Join(chartPath, dir)
				info, err := os.Stat(dirPath)
				Expect(err).NotTo(HaveOccurred(), "Directory %s should exist", dir)
				Expect(info.IsDir()).To(BeTrue())
			}

			By("verifying manager deployment template exists")
			managerTemplate := filepath.Join(chartPath, "templates", "manager", "manager.yaml")
			_, err = os.Stat(managerTemplate)
			Expect(err).NotTo(HaveOccurred())

			By("verifying CRD templates exist")
			crdDir := filepath.Join(chartPath, "templates", "crd")
			files, err := afero.ReadDir(afero.NewOsFs(), crdDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(files).ToNot(BeEmpty())

			By("verifying Chart.yaml exists and is valid")
			chart, err := helmChartLoader.LoadDir(chartPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(chart.Validate()).To(Succeed())
			Expect(chart.Name()).To(Equal("test-project"))

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)

			By("verifying essential files exist")
			essentialFiles := []string{
				"Chart.yaml",
				"values.yaml",
				".helmignore",
				"templates/_helpers.tpl",
			}
			for _, file := range essentialFiles {
				filePath := filepath.Join(chartPath, file)
				_, err := os.Stat(filePath)
				Expect(err).NotTo(HaveOccurred(), "File %s should exist", file)
			}

			By("keeping cert-manager commented when kustomize output has no webhooks")
			workflow, err := os.ReadFile(filepath.Join(tmpDir, ".github", "workflows", "test-chart.yml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(workflow)).To(ContainSubstring(
				"#      - name: Install cert-manager via Helm (wait for readiness)"))
		})
	})

	Context("Webhook and Cert-Manager Integration", func() {
		It("should generate webhook templates with cert-manager integration and proper templating", func() {
			kustomizeYAML := createKustomizeWithWebhooksAndCertManager("e2e-test")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			projectConfig.SetProjectName("e2e-test")
			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")

			By("verifying webhook directory exists")
			webhookDir := filepath.Join(chartPath, "templates", "webhook")
			info, err := os.Stat(webhookDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())

			By("enabling cert-manager when kustomize output has webhooks")
			workflow, err := os.ReadFile(filepath.Join(tmpDir, ".github", "workflows", "test-chart.yml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(workflow)).To(ContainSubstring(
				"      - name: Install cert-manager via Helm (wait for readiness)"))
			Expect(string(workflow)).NotTo(ContainSubstring(
				"#      - name: Install cert-manager via Helm (wait for readiness)"))

			By("verifying webhook configuration files exist")
			files, err := afero.ReadDir(afero.NewOsFs(), webhookDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(files).ToNot(BeEmpty())

			By("verifying webhook files contain webhook configurations")
			foundValidatingWebhook := false
			for _, file := range files {
				if file.IsDir() {
					continue
				}
				webhookFile := filepath.Join(webhookDir, file.Name())
				content, err := afero.ReadFile(afero.NewOsFs(), webhookFile)
				Expect(err).NotTo(HaveOccurred())
				contentStr := string(content)
				if strings.Contains(contentStr, "ValidatingWebhookConfiguration") {
					foundValidatingWebhook = true
					break
				}
			}
			Expect(foundValidatingWebhook).To(BeTrue(), "Expected to find ValidatingWebhookConfiguration in webhook templates")

			By("verifying cert-manager templates exist")
			certManagerDir := filepath.Join(chartPath, "templates", "cert-manager")
			certInfo, err := os.Stat(certManagerDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(certInfo.IsDir()).To(BeTrue())

			By("verifying cert-manager is enabled in values.yaml")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesContent, err := afero.ReadFile(afero.NewOsFs(), valuesPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(valuesContent)).To(ContainSubstring("certManager:\n  enabled: true"))

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	Context("Chart Name Handling", func() {
		It("should use project name in helpers regardless of kustomize namePrefix", func() {
			// Kustomize output with custom namePrefix
			kustomizeYAML := createKustomizeWithCustomPrefix("custom-prefix", "test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			projectConfig.SetProjectName("test-project")
			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")

			By("verifying _helpers.tpl uses project name, not kustomize prefix")
			helpersContent, err := os.ReadFile(filepath.Join(chartPath, "templates", "_helpers.tpl"))
			Expect(err).NotTo(HaveOccurred())
			helpersStr := string(helpersContent)

			// Should contain project name-based templates
			Expect(helpersStr).To(ContainSubstring(`define "test-project.name"`))
			Expect(helpersStr).To(ContainSubstring(`define "test-project.fullname"`))
			Expect(helpersStr).To(ContainSubstring(`define "test-project.resourceName"`))
			Expect(helpersStr).To(ContainSubstring(`define "test-project.namespaceName"`))

			// Should NOT contain kustomize prefix in template definitions
			Expect(helpersStr).NotTo(ContainSubstring(`define "custom-prefix.name"`))
			Expect(helpersStr).NotTo(ContainSubstring(`define "custom-prefix.fullname"`))

			By("verifying templates use project name helpers, not kustomize prefix")
			managerContent, err := os.ReadFile(filepath.Join(chartPath, "templates", "manager", "manager.yaml"))
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerContent)

			Expect(managerStr).To(ContainSubstring(`include "test-project`))
			Expect(managerStr).NotTo(ContainSubstring(`custom-prefix-controller-manager`),
				"Manager template should not contain hardcoded kustomize prefix")

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})

		It("should properly template cert-manager resources when chart name is used", func() {
			kustomizeYAML := createKustomizeWithWebhooksAndCertManager("e2e-test")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			projectConfig.SetProjectName("e2e-test")
			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			chartName := "e2e-test"

			By("validating issuer name uses chartname.resourceName for 63-char safety")
			issuerPath := filepath.Join(chartPath, "templates", "cert-manager", "selfsigned-issuer.yaml")
			content, err := afero.ReadFile(afero.NewOsFs(), issuerPath)
			Expect(err).NotTo(HaveOccurred())
			contentStr := string(content)

			expected := `name: {{ include "` + chartName + `.resourceName" (dict "suffix" "selfsigned-issuer" "context" $) }}`
			Expect(contentStr).To(ContainSubstring(expected),
				"Issuer name should use "+chartName+".resourceName template")
			Expect(contentStr).NotTo(ContainSubstring("e2e-test-selfsigned-issuer"),
				"Issuer name should not be hardcoded to project name")

			By("validating certificate issuerRef uses chartname.resourceName")
			certManagerDir := filepath.Join(chartPath, "templates", "cert-manager")
			files, err := afero.ReadDir(afero.NewOsFs(), certManagerDir)
			Expect(err).NotTo(HaveOccurred())

			foundCertificate := false
			for _, file := range files {
				if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") || file.Name() == "selfsigned-issuer.yaml" {
					continue
				}

				certPath := filepath.Join(certManagerDir, file.Name())
				content, err := afero.ReadFile(afero.NewOsFs(), certPath)
				Expect(err).NotTo(HaveOccurred())
				contentStr := string(content)

				if strings.Contains(contentStr, "kind: Certificate") {
					foundCertificate = true
					expected := `name: {{ include "` + chartName + `.resourceName" (dict "suffix" "selfsigned-issuer" "context" $) }}`
					Expect(contentStr).To(ContainSubstring(expected),
						"Certificate issuerRef should use "+chartName+".resourceName template in file "+file.Name())
				}
			}
			Expect(foundCertificate).To(BeTrue(), "Expected to find at least one Certificate resource")

			By("validating cert-manager annotations use chartname.resourceName")
			// Check webhook configurations
			webhookDir := filepath.Join(chartPath, "templates", "webhook")
			if exists, _ := afero.DirExists(afero.NewOsFs(), webhookDir); exists {
				files, err := afero.ReadDir(afero.NewOsFs(), webhookDir)
				Expect(err).NotTo(HaveOccurred())

				for _, file := range files {
					if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") {
						continue
					}

					webhookPath := filepath.Join(webhookDir, file.Name())
					content, err := afero.ReadFile(afero.NewOsFs(), webhookPath)
					Expect(err).NotTo(HaveOccurred())
					contentStr := string(content)

					if strings.Contains(contentStr, "cert-manager.io/inject-ca-from") {
						expected := `{{ include "` + chartName + `.resourceName" (dict "suffix" "serving-cert" "context" $) }}`
						Expect(contentStr).To(ContainSubstring(expected),
							"cert-manager.io/inject-ca-from annotation should use "+chartName+".resourceName in "+file.Name())
						Expect(contentStr).NotTo(ContainSubstring("e2e-test-serving-cert"),
							"cert-manager.io/inject-ca-from annotation should not be hardcoded in "+file.Name())
					}
				}
			}

			By("validating app.kubernetes.io/name label uses chartname.name template")
			// Check all cert-manager resources
			certManagerFiles, err := afero.ReadDir(afero.NewOsFs(), certManagerDir)
			Expect(err).NotTo(HaveOccurred())

			for _, file := range certManagerFiles {
				if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") {
					continue
				}

				filePath := filepath.Join(certManagerDir, file.Name())
				content, err := afero.ReadFile(afero.NewOsFs(), filePath)
				Expect(err).NotTo(HaveOccurred())
				contentStr := string(content)

				// The mergedLabels helper sets the name label from the chart name.
				Expect(contentStr).To(ContainSubstring(`include "`+chartName+`.mergedLabels"`),
					"the labels of "+file.Name()+" should come from the mergedLabels helper")
				Expect(contentStr).NotTo(ContainSubstring("app.kubernetes.io/name: e2e-test"),
					"app.kubernetes.io/name label should not be hardcoded in "+file.Name())
			}

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	templateChart := func(setArgs ...string) (string, error) {
		chartPath := filepath.Join(tmpDir, outputDir, "chart")
		args := append([]string{"template", "my-release", chartPath, "--namespace", "my-namespace"}, setArgs...)
		out, err := exec.Command("helm", args...).CombinedOutput()
		return string(out), err
	}

	// helmTemplate scaffolds kustomizeYAML into a chart and runs `helm template`, returning the
	// combined output. Specs are skipped when helm is not on PATH.
	helmTemplate := func(kustomizeYAML string, setArgs ...string) (string, error) {
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm binary not found on PATH; skipping render-based test")
		}

		Expect(setupKustomizeFile(manifestsFile, kustomizeYAML)).To(Succeed())

		scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
		scaffolderBase.InjectFS(fs)
		Expect(scaffolderBase.Scaffold()).To(Succeed())

		return templateChart(setArgs...)
	}

	// serviceAccountDoc returns the ServiceAccount YAML document from a multi-document render.
	serviceAccountDoc := func(rendered string) string {
		for _, doc := range strings.Split(rendered, "\n---") {
			if strings.Contains(doc, "\nkind: ServiceAccount\n") {
				return doc
			}
		}
		return ""
	}

	// manager.enabled turns only the manager Deployment off. A values file from before the key
	// existed must still install the manager.
	Context("Manager toggle (rendered)", func() {
		deploymentNames := func(rendered string) []string {
			deployments, err := renderedResourcesByKind(rendered, "Deployment")
			Expect(err).NotTo(HaveOccurred())
			names := make([]string, 0, len(deployments))
			for _, deployment := range deployments {
				names = append(names, deployment.GetName())
			}
			return names
		}

		DescribeTable("renders the manager Deployment according to manager.enabled",
			func(setArgs []string, wantManager bool) {
				rendered, err := helmTemplate(createKustomizeWithExtraDeployment("test-project"), setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

				want := []string{"my-release-test-project-worker"}
				if wantManager {
					want = append(want, "my-release-test-project-controller-manager")
				}
				Expect(deploymentNames(rendered)).To(ConsistOf(want))
				crds, err := renderedResourcesByKind(rendered, "CustomResourceDefinition")
				Expect(err).NotTo(HaveOccurred())
				Expect(crds).NotTo(BeEmpty(), "the CRDs must be installed whatever the toggle says")
			},
			Entry("the default value", nil, true),
			Entry("manager.enabled set to true", []string{"--set", "manager.enabled=true"}, true),
			Entry("manager.enabled set to false: only the manager is skipped",
				[]string{"--set", "manager.enabled=false"}, false),
			Entry("manager.enabled removed, as in a values.yaml from before the value existed",
				[]string{"--set", "manager.enabled=null"}, true),
			Entry("manager.enabled set to the string \"true\"", []string{"--set-string", "manager.enabled=true"}, true),
		)

		It("finds the manager by its control-plane label when its name and container do not say so", func() {
			kustomize := strings.ReplaceAll(createBasicKustomizeOutput("test-project"),
				"test-project-controller-manager", "test-project-operator")
			kustomize = strings.Replace(kustomize, "      - name: manager\n", "      - name: operator\n", 1)
			Expect(kustomize).NotTo(ContainSubstring("name: test-project-controller-manager"))
			Expect(kustomize).NotTo(ContainSubstring("name: manager"))
			Expect(kustomize).To(ContainSubstring("control-plane: controller-manager"), "only the label names the manager")

			rendered, err := helmTemplate(kustomize, "--set", "manager.enabled=false")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)
			Expect(deploymentNames(rendered)).To(BeEmpty())

			rendered, err = helmTemplate(kustomize)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)
			Expect(deploymentNames(rendered)).To(ConsistOf("my-release-test-project-operator"))
		})
	})

	Context("ServiceAccount name resolution (rendered)", func() {
		const generatedName = "my-release-test-project-controller-manager"

		runHelmTemplate := func(setArgs ...string) (string, error) {
			return helmTemplate(createKustomizeForServiceAccountRender("test-project"), setArgs...)
		}

		renderChart := func(setArgs ...string) string {
			out, err := runHelmTemplate(setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		renderChartExpectFailure := func(setArgs ...string) string {
			out, err := runHelmTemplate(setArgs...)
			Expect(err).To(HaveOccurred(), "helm template should have failed, got: %s", out)
			return out
		}

		// Anchor on the line start so a binding subject ("- kind: ServiceAccount") is not
		// counted as a created ServiceAccount resource.
		hasServiceAccountManifest := func(rendered string) bool {
			return strings.HasPrefix(rendered, "kind: ServiceAccount\n") ||
				strings.Contains(rendered, "\nkind: ServiceAccount\n")
		}

		saSubjectNames := func(rendered string) []string {
			re := regexp.MustCompile(`- kind: ServiceAccount\s+name:\s+(\S+)`)
			var names []string
			for _, m := range re.FindAllStringSubmatch(rendered, -1) {
				names = append(names, m[1])
			}
			return names
		}

		// Match "kind:" at the line start so a query for RoleBinding never matches ClusterRoleBinding.
		countKind := func(rendered, kind string) int {
			return strings.Count(rendered, "\nkind: "+kind+"\n")
		}

		DescribeTable("resolves serviceAccountName across every enabled/name combination",
			func(setArgs []string, wantName string, wantManifest bool) {
				rendered := renderChart(setArgs...)

				By("the Deployment references the expected ServiceAccount")
				Expect(rendered).To(ContainSubstring("serviceAccountName: " + wantName))

				By("every RBAC binding subject resolves to that same ServiceAccount")
				subjects := saSubjectNames(rendered)
				Expect(subjects).NotTo(BeEmpty())
				Expect(subjects).To(HaveEach(wantName))

				By("the ServiceAccount manifest is created only when the chart owns the SA")
				Expect(hasServiceAccountManifest(rendered)).To(Equal(wantManifest))
			},
			Entry("the default values, enabled and no name: the chart creates and uses its own ServiceAccount",
				[]string{}, generatedName, true),
			Entry("enabled with a custom name: the name is ignored and the chart owns the ServiceAccount",
				[]string{"--set", "serviceAccount.enabled=true", "--set", "serviceAccount.name=custom-sa"},
				generatedName, true),
			Entry("disabled with a name: the chart uses that external ServiceAccount and creates none",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa"},
				"external-sa", false),
			Entry("disabled with the name default: the namespace default ServiceAccount, and none created",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=default"},
				"default", false),
			Entry("enabled set to null with a name: read as disabled, that name is used and none created",
				[]string{"--set", "serviceAccount.enabled=null", "--set", "serviceAccount.name=external-sa"},
				"external-sa", false),
		)

		// Failing at render time prevents silently binding operator RBAC to the shared default SA.
		DescribeTable("fails to render when the ServiceAccount is disabled and no name is set",
			func(setArgs []string) {
				out := renderChartExpectFailure(setArgs...)
				Expect(out).To(ContainSubstring(
					"serviceAccount.name is required when serviceAccount.enabled is false. Set it to an existing " +
						`ServiceAccount, or to "default" to use the default ServiceAccount of the namespace`))
			},
			Entry("serviceAccount.name not set", []string{"--set", "serviceAccount.enabled=false"}),
			Entry("serviceAccount.name set to an empty string",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name="}),
			Entry("serviceAccount.name set to null",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=null"}),
			Entry("serviceAccount.enabled set to null and no name, which reads as disabled",
				[]string{"--set", "serviceAccount.enabled=null"}),
		)

		DescribeTable("keeps every binding subject consistent with the Deployment across RBAC scope modes",
			func(setArgs []string, wantName string) {
				rendered := renderChart(setArgs...)

				Expect(rendered).To(ContainSubstring("serviceAccountName: " + wantName))
				subjects := saSubjectNames(rendered)
				Expect(subjects).NotTo(BeEmpty())
				Expect(subjects).To(HaveEach(wantName))
			},
			Entry("cluster-scoped RBAC, the ServiceAccount of the chart", []string{}, generatedName),
			Entry("namespaced RBAC, the ServiceAccount of the chart",
				[]string{"--set", "rbac.namespaced=true"}, generatedName),
			Entry("cluster-scoped RBAC, an external ServiceAccount",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa"},
				"external-sa"),
			Entry("namespaced RBAC, an external ServiceAccount",
				[]string{
					"--set", "rbac.namespaced=true",
					"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa",
				},
				"external-sa"),
			Entry("cluster-scoped RBAC, the namespace default ServiceAccount",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=default"}, "default"),
			Entry("namespaced RBAC, the namespace default ServiceAccount",
				[]string{
					"--set", "rbac.namespaced=true",
					"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=default",
				},
				"default"),
		)

		// Scope rules from helm-v2-alpha.md: manager bindings switch with rbac.namespaced,
		// leader-election is always a RoleBinding, metrics-auth is always a ClusterRoleBinding.
		DescribeTable("applies the documented RBAC scope rules to the bindings of the ServiceAccount",
			func(setArgs []string, wantClusterRoleBindings, wantRoleBindings int) {
				rendered := renderChart(setArgs...)

				By("binding kinds follow the documented cluster/namespaced rules")
				Expect(countKind(rendered, "ClusterRoleBinding")).To(Equal(wantClusterRoleBindings))
				Expect(countKind(rendered, "RoleBinding")).To(Equal(wantRoleBindings))

				By("whatever bindings render, their SA subjects stay consistent")
				Expect(saSubjectNames(rendered)).To(HaveEach(generatedName))
			},
			Entry("cluster-scoped RBAC, metrics off: a manager ClusterRoleBinding and a leader-election RoleBinding",
				[]string{}, 1, 1),
			Entry("namespaced RBAC, metrics off: manager and leader-election RoleBindings, no ClusterRoleBinding",
				[]string{"--set", "rbac.namespaced=true"}, 0, 2),
			Entry("cluster-scoped RBAC, metrics on: manager and metrics-auth ClusterRoleBindings",
				[]string{"--set", "metrics.enabled=true", "--set", "metrics.secure=true"}, 2, 1),
			Entry("namespaced RBAC, metrics on: a metrics-auth ClusterRoleBinding, manager and leader-election RoleBindings",
				[]string{"--set", "rbac.namespaced=true", "--set", "metrics.enabled=true", "--set", "metrics.secure=true"},
				1, 2),
		)

		It("never leaks the generated name when an external ServiceAccount is selected", func() {
			rendered := renderChart("--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa")
			Expect(rendered).NotTo(ContainSubstring("serviceAccountName: " + generatedName))
		})

		It("never leaks a stale custom name while the chart manages its own SA", func() {
			rendered := renderChart("--set", "serviceAccount.enabled=true", "--set", "serviceAccount.name=custom-sa")
			Expect(rendered).NotTo(ContainSubstring("serviceAccountName: custom-sa"))
		})
		It("templates only the pod serviceAccountName and keeps a label with that key", func() {
			rendered, err := helmTemplate(createKustomizeWithServiceAccountNameLabel("test-project"),
				"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			deployments, err := renderedResourcesByKind(rendered, "Deployment")
			Expect(err).NotTo(HaveOccurred())
			Expect(deployments).To(HaveLen(1))
			deployment := deployments[0].Object
			name, _, err := unstructured.NestedString(deployment, "spec", "template", "spec", "serviceAccountName")
			Expect(err).NotTo(HaveOccurred())
			Expect(name).To(Equal("external-sa"))
			selector, _, err := unstructured.NestedStringMap(deployment, "spec", "selector", "matchLabels")
			Expect(err).NotTo(HaveOccurred())
			Expect(selector).To(HaveKeyWithValue("serviceAccountName", "controller-manager"))
			podLabels, _, err := unstructured.NestedStringMap(deployment, "spec", "template", "metadata", "labels")
			Expect(err).NotTo(HaveOccurred())
			Expect(podLabels).To(HaveKeyWithValue("serviceAccountName", "controller-manager"))
		})
	})

	Context("Mixed ServiceAccount subjects (rendered)", func() {
		DescribeTable("resolves the manager while preserving every unrelated binding subject",
			func(setArgs []string, wantName, wantManagerKind string, wantServiceAccountCount int) {
				setArgs = append([]string{"--set", "metrics.enabled=true", "--set", "metrics.secure=true"}, setArgs...)
				rendered, err := helmTemplate(createKustomizeForMixedServiceAccountSubjectsRender("test-project"), setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

				wantSubjects := []any{
					map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "alice"},
					map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "operators"},
					map[string]any{"kind": "ServiceAccount", "name": "observer", "namespace": "other-system"},
					map[string]any{"kind": "ServiceAccount", "name": "controller-manager", "namespace": "foreign-before"},
					map[string]any{"kind": "ServiceAccount", "name": wantName, "namespace": "my-namespace"},
					map[string]any{"kind": "ServiceAccount", "name": "controller-manager", "namespace": "foreign-after"},
					map[string]any{
						"kind": "ServiceAccount", "name": "controller-manager-extra", "namespace": "other-system",
					},
				}
				wantBindingKinds := map[string]string{
					"my-release-test-project-manager-rolebinding":         wantManagerKind,
					"my-release-test-project-leader-election-rolebinding": "RoleBinding",
					"my-release-test-project-metrics-auth-rolebinding":    "ClusterRoleBinding",
				}
				bindings := make(map[string]string)
				deploymentCount, serviceAccountCount := 0, 0
				decoder := k8syaml.NewYAMLOrJSONDecoder(strings.NewReader(rendered), 4096)
				for {
					var resource unstructured.Unstructured
					err := decoder.Decode(&resource)
					if err == io.EOF {
						break
					}
					Expect(err).NotTo(HaveOccurred())
					switch resource.GetKind() {
					case "Deployment":
						deploymentCount++
						name, found, err := unstructured.NestedString(resource.Object,
							"spec", "template", "spec", "serviceAccountName")
						Expect(err).NotTo(HaveOccurred())
						Expect(found).To(BeTrue())
						Expect(name).To(Equal(wantName))
					case "ServiceAccount":
						serviceAccountCount++
						Expect(resource.GetName()).To(Equal(wantName))
					case "RoleBinding", "ClusterRoleBinding":
						bindings[resource.GetName()] = resource.GetKind()
						Expect(resource.Object["subjects"]).To(Equal(wantSubjects),
							"subjects in %s must preserve their order and unrelated identities", resource.GetName())
					}
				}
				Expect(bindings).To(Equal(wantBindingKinds))
				Expect(deploymentCount).To(Equal(1))
				Expect(serviceAccountCount).To(Equal(wantServiceAccountCount))
			},
			Entry("cluster-scoped, generated ServiceAccount", []string{},
				"my-release-test-project-controller-manager", "ClusterRoleBinding", 1),
			Entry("namespaced, generated ServiceAccount", []string{"--set", "rbac.namespaced=true"},
				"my-release-test-project-controller-manager", "RoleBinding", 1),
			Entry("cluster-scoped, external ServiceAccount",
				[]string{"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa"},
				"external-sa", "ClusterRoleBinding", 0),
			Entry("namespaced, external ServiceAccount", []string{
				"--set", "rbac.namespaced=true", "--set", "serviceAccount.enabled=false",
				"--set", "serviceAccount.name=external-sa",
			}, "external-sa", "RoleBinding", 0),
		)
	})

	// When the source ServiceAccount already carries annotations, Kustomize lists annotations before
	// labels. The generator must merge into that block; a second annotations key makes the manifest
	// invalid YAML and fails `helm template`.
	Context("ServiceAccount annotations (rendered)", func() {
		renderChart := func(setArgs ...string) string {
			out, err := helmTemplate(createKustomizeForServiceAccountWithAnnotationsRender("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("merges into the existing annotations block instead of duplicating it", func() {
			sa := serviceAccountDoc(renderChart())

			Expect(sa).NotTo(BeEmpty(), "expected a ServiceAccount manifest in the render")
			Expect(annotationsIn(sa)).To(Equal(map[string]string{existingAnnotation: preservedValue}))
		})

		It("renders user-supplied annotations alongside the scaffolded one", func() {
			sa := serviceAccountDoc(renderChart("--set", "serviceAccount.annotations.team=platform"))

			Expect(annotationsIn(sa)).To(Equal(map[string]string{
				existingAnnotation: preservedValue, "team": "platform",
			}))
		})

		DescribeTable("keeps existing annotations whatever their shape",
			func(annotations string, setArgs []string, want map[string]string) {
				kustomize := strings.Replace(createKustomizeForServiceAccountWithAnnotationsRender("test-project"),
					"    example.com/existing-annotation: preserved-value\n", annotations, 1)
				Expect(kustomize).To(ContainSubstring(annotations))
				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				sa := serviceAccountDoc(out)

				var rendered struct {
					Metadata struct {
						Annotations map[string]string `yaml:"annotations"`
					} `yaml:"metadata"`
				}
				Expect(yaml.Unmarshal([]byte(sa), &rendered)).To(Succeed(), "got:\n%s", sa)
				Expect(rendered.Metadata.Annotations).To(Equal(want), "got:\n%s", sa)
			},
			Entry("a multi-line annotation with a line like labels:",
				"    example.com/description: |\n      Runs the manager.\n      labels:\n", nil,
				map[string]string{"example.com/description": "Runs the manager.\nlabels:\n"}),
			Entry("an annotation with a quoted key",
				"    \"on\": original\n", nil,
				map[string]string{"on": "original"}),
			Entry("a value set for a key that only appears inside a multi-line annotation",
				"    note: |\n      endpoint: api\n      second line\n",
				[]string{"--set", "serviceAccount.annotations.endpoint=custom"},
				map[string]string{"note": "endpoint: api\nsecond line\n", "endpoint": "custom"}),
			Entry("an annotation whose value has literal template text",
				"    \"on\": \"{{ .Spec.Branch }}\\t\"\n", nil,
				map[string]string{"on": "{{ .Spec.Branch }}\t"}),
			Entry("a multi-line annotation that starts with literal template text",
				"    note: |\n      {{ .Spec.Branch }}\n        nested text\n      endpoint: api\n",
				[]string{"--set", "serviceAccount.annotations.endpoint=custom"},
				map[string]string{"note": "{{ .Spec.Branch }}\n  nested text\nendpoint: api\n", "endpoint": "custom"}),
			Entry("a keep-chomped annotation with a trailing blank line",
				"    example.com/keep: |+\n      first\n      second\n\n", nil,
				map[string]string{"example.com/keep": "first\nsecond\n\n"}),
			Entry("a keep-chomped annotation with a trailing blank line beside a custom annotation",
				"    example.com/keep: |+\n      first\n      second\n\n",
				[]string{"--set", "serviceAccount.annotations.team=platform"},
				map[string]string{"example.com/keep": "first\nsecond\n\n", "team": "platform"}),
			Entry("a keep-chomped annotation with a trailing blank line replaced by a value",
				"    example.com/keep: |+\n      first\n      second\n\n",
				[]string{"--set", "serviceAccount.annotations.example\\.com/keep=other"},
				map[string]string{"example.com/keep": "other"}),
			Entry("a multi-line annotation with lines like labels: and app.kubernetes.io/name:",
				"    example.com/description: |\n      labels:\n        app.kubernetes.io/name: other\n", nil,
				map[string]string{"example.com/description": "labels:\n  app.kubernetes.io/name: other\n"}),
			Entry("quoted values that read as a number or a boolean",
				"    example.com/build: \"007\"\n    example.com/enabled: \"true\"\n",
				[]string{"--set", "serviceAccount.annotations.team=platform"},
				map[string]string{"example.com/build": "007", "example.com/enabled": "true", "team": "platform"}),
		)
	})

	Context("ServiceAccount labels (rendered)", func() {
		renderChart := func(setArgs ...string) string {
			out, err := helmTemplate(createKustomizeForServiceAccountRender("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("renders user-supplied labels alongside the scaffolded ones", func() {
			sa := serviceAccountDoc(renderChart("--set", "serviceAccount.labels.env=prod"))

			Expect(sa).NotTo(BeEmpty(), "expected a ServiceAccount manifest in the render")
			Expect(strings.Count(sa, "labels:")).To(Equal(1),
				"ServiceAccount must keep a single labels: block, got:\n%s", sa)
			Expect(sa).To(ContainSubstring(`"env": "prod"`))
		})

		// Kubernetes reads {{ }} as plain text, so the chart renders it as kustomize deploys it.
		It("renders template text in an annotation from config/ as written, unless the values set the key", func() {
			const templateText = "{{ .Values.crew.team }}"
			kustomizeYAML := strings.Replace(createKustomizeForServiceAccountRender("test-project"),
				"kind: ServiceAccount\nmetadata:\n  labels:",
				"kind: ServiceAccount\nmetadata:\n  annotations:\n"+
					"    crew.testproject.org/team: '"+templateText+"'\n  labels:", 1)
			Expect(kustomizeYAML).To(ContainSubstring("crew.testproject.org/team"))
			annotations := func(setArgs ...string) map[string]string {
				out, err := helmTemplate(kustomizeYAML, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				accounts, err := renderedResourcesByKind(out, "ServiceAccount")
				Expect(err).NotTo(HaveOccurred())
				Expect(accounts).To(HaveLen(1))
				return accounts[0].GetAnnotations()
			}

			Expect(annotations()).To(HaveKeyWithValue("crew.testproject.org/team", templateText))
			Expect(annotations("--set", "crew.team=deck")).To(HaveKeyWithValue("crew.testproject.org/team", templateText))
			Expect(annotations("--set", "serviceAccount.annotations.crew\\.testproject\\.org/team=engine")).
				To(HaveKeyWithValue("crew.testproject.org/team", "engine"))
		})
	})

	// The manager Deployment merges manager.labels, manager.annotations, manager.pod.labels and
	// manager.pod.annotations into the blocks Kustomize emitted. Values replace keys from config/.
	Context("Manager Deployment labels and annotations (rendered)", func() {
		type renderedMetadata struct {
			Labels      map[string]string `yaml:"labels"`
			Annotations map[string]string `yaml:"annotations"`
		}

		// renderMetadata renders the chart and returns the metadata of the Deployment and of its pod
		// template. Decoding fails on a duplicate key, so a key rendered twice fails the spec.
		renderMetadata := func(kustomize string, setArgs []string) (renderedMetadata, renderedMetadata) {
			out, err := helmTemplate(kustomize, setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)

			var deployment string
			for doc := range strings.SplitSeq(out, "\n---") {
				if strings.Contains(doc, "\nkind: Deployment\n") {
					deployment = doc
				}
			}
			var rendered struct {
				Metadata renderedMetadata `yaml:"metadata"`
				Spec     struct {
					Template struct {
						Metadata renderedMetadata `yaml:"metadata"`
					} `yaml:"template"`
				} `yaml:"spec"`
			}
			Expect(deployment).NotTo(BeEmpty(), "no Deployment in the render:\n%s", out)
			Expect(yaml.Unmarshal([]byte(deployment), &rendered)).To(Succeed(), "got:\n%s", deployment)
			return rendered.Metadata, rendered.Spec.Template.Metadata
		}

		const (
			deploymentMetadata = "kind: Deployment\nmetadata:\n"
			deploymentLabel    = "    control-plane: controller-manager\n  name: test-project-controller-manager\n"
			podLabel           = "        control-plane: controller-manager\n    spec:\n"
			podAnnotation      = "        kubectl.kubernetes.io/default-container: manager\n"
		)

		DescribeTable("renders existing keys that are quoted or have multi-line values once",
			func(existing, replacement string, setArgs []string, check func(deployment, pod renderedMetadata)) {
				kustomize := createKustomizeForServiceAccountRender("test-project")
				Expect(kustomize).To(ContainSubstring(existing))
				check(renderMetadata(strings.Replace(kustomize, existing, replacement, 1), setArgs))
			},
			Entry("a keep-chomped Deployment annotation with a trailing blank line",
				deploymentMetadata,
				deploymentMetadata+"  annotations:\n    example.com/keep: |+\n      first\n      second\n\n",
				[]string{"--set", "manager.annotations.team=platform"},
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(Equal(map[string]string{
						"example.com/keep": "first\nsecond\n\n", "team": "platform",
					}))
				}),
			Entry("a keep-chomped pod annotation with a trailing blank line",
				podAnnotation, podAnnotation+"        note: |+\n          first\n          second\n\n",
				[]string{"--set", "manager.pod.annotations.team=platform"},
				func(_, pod renderedMetadata) {
					Expect(pod.Annotations).To(Equal(map[string]string{
						"kubectl.kubernetes.io/default-container": "manager",
						"note": "first\nsecond\n\n",
						"team": "platform",
					}))
				}),
			Entry("a keep-chomped Deployment annotation with a trailing blank line and no custom annotations",
				deploymentMetadata,
				deploymentMetadata+"  annotations:\n    example.com/keep: |+\n      first\n      second\n\n",
				nil,
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(Equal(map[string]string{"example.com/keep": "first\nsecond\n\n"}))
				}),
			Entry("a keep-chomped pod annotation with a trailing blank line replaced by a value",
				podAnnotation, podAnnotation+"        note: |+\n          first\n          second\n\n",
				[]string{"--set", "manager.pod.annotations.note=other"},
				func(_, pod renderedMetadata) {
					Expect(pod.Annotations).To(Equal(map[string]string{
						"kubectl.kubernetes.io/default-container": "manager",
						"note": "other",
					}))
				}),
			Entry("a Deployment annotation whose text ends with a line like labels:",
				deploymentMetadata,
				deploymentMetadata+"  annotations:\n    example.com/description: |\n      Runs the manager.\n      labels:\n",
				[]string{"--set", "manager.annotations.team=platform"},
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(Equal(map[string]string{
						"example.com/description": "Runs the manager.\nlabels:\n", "team": "platform",
					}))
				}),
			Entry("a Deployment annotation with a line like spec: inside its text",
				deploymentMetadata,
				deploymentMetadata+"  annotations:\n    example.com/a-first: keep\n"+
					"    example.com/description: |\n      spec:\n      text\n    example.com/z-last: keep\n",
				[]string{"--set", "manager.annotations.example\\.com/a-first=override"},
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(HaveKeyWithValue("example.com/a-first", "override"))
					Expect(deployment.Annotations).To(HaveKeyWithValue("example.com/description", "spec:\ntext\n"))
					Expect(deployment.Annotations).To(HaveKeyWithValue("example.com/z-last", "keep"))
				}),
			Entry("a pod annotation with a key-like line inside its text",
				podAnnotation, podAnnotation+"        note: |\n          endpoint: api\n          second line\n",
				[]string{"--set", "manager.pod.annotations.endpoint=custom"},
				func(_, pod renderedMetadata) {
					Expect(pod.Annotations).To(Equal(map[string]string{
						"kubectl.kubernetes.io/default-container": "manager",
						"note":     "endpoint: api\nsecond line\n",
						"endpoint": "custom",
					}))
				}),
			Entry("a pod annotation with a line like labels: inside its text",
				podAnnotation, podAnnotation+"        note: |\n          Runs the manager.\n          labels:\n",
				[]string{"--set", "manager.pod.labels.team=platform", "--set", "manager.pod.annotations.team=platform"},
				func(_, pod renderedMetadata) {
					// The pod template gets the Helm labels too.
					Expect(pod.Labels).To(Equal(map[string]string{
						"app.kubernetes.io/managed-by": "Helm",
						"app.kubernetes.io/name":       "test-project",
						"helm.sh/chart":                "test-project-0.1.0",
						"app.kubernetes.io/instance":   "my-release",
						"control-plane":                "controller-manager", "team": "platform",
					}))
					Expect(pod.Annotations).To(Equal(map[string]string{
						"kubectl.kubernetes.io/default-container": "manager",
						"note": "Runs the manager.\nlabels:\n",
						"team": "platform",
					}))
				}),
			Entry("a Deployment label with a quoted key",
				deploymentLabel, "    \"on\": original\n"+deploymentLabel,
				[]string{"--set", "manager.labels.on=override"},
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Labels).To(HaveKeyWithValue("on", "override"))
				}),
			Entry("a pod label with a quoted key",
				podLabel, "        \"on\": original\n"+podLabel,
				[]string{"--set", "manager.pod.labels.on=override"},
				func(_, pod renderedMetadata) {
					Expect(pod.Labels).To(HaveKeyWithValue("on", "override"))
					Expect(pod.Labels).To(HaveKeyWithValue("control-plane", "controller-manager"))
				}),
			Entry("a pod annotation with a quoted key",
				podAnnotation, podAnnotation+"        \"on\": original\n",
				[]string{"--set", "manager.pod.annotations.on=override"},
				func(_, pod renderedMetadata) {
					Expect(pod.Annotations).To(HaveKeyWithValue("on", "override"))
					Expect(pod.Annotations).To(HaveKeyWithValue("kubectl.kubernetes.io/default-container", "manager"))
				}),
			Entry("a Deployment annotation with a quoted key",
				deploymentMetadata, deploymentMetadata+"  annotations:\n    \"on\": original\n", nil,
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(Equal(map[string]string{"on": "original"}))
				}),
			Entry("a Deployment annotation with a quoted key and a value set for it",
				deploymentMetadata, deploymentMetadata+"  annotations:\n    \"on\": original\n",
				[]string{"--set", "manager.annotations.on=override", "--set", "manager.annotations.team=platform"},
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(HaveKeyWithValue("on", "override"))
					Expect(deployment.Annotations).To(HaveKeyWithValue("team", "platform"))
				}),
			Entry("a Deployment annotation with lines like labels: and app.kubernetes.io/name:",
				deploymentMetadata,
				deploymentMetadata+"  annotations:\n    example.com/description: |\n"+
					"      labels:\n        app.kubernetes.io/name: other\n",
				nil,
				func(deployment, _ renderedMetadata) {
					Expect(deployment.Annotations).To(Equal(map[string]string{
						"example.com/description": "labels:\n  app.kubernetes.io/name: other\n",
					}))
				}),
		)
	})

	// serviceMonitorDoc returns the ServiceMonitor document from a multi-document render,
	// or "" when it was not rendered.
	serviceMonitorDoc := func(rendered string) string {
		for _, doc := range strings.Split(rendered, "\n---") {
			if strings.Contains(doc, "\nkind: ServiceMonitor\n") {
				return doc
			}
		}
		return ""
	}

	Context("ServiceAccount values that are not plain strings (rendered)", func() {
		serviceAccountMetadata := func(rendered string) (map[string]string, map[string]string) {
			serviceAccounts, err := renderedResourcesByKind(rendered, "ServiceAccount")
			Expect(err).NotTo(HaveOccurred())
			Expect(serviceAccounts).To(HaveLen(1))
			labels, _, err := unstructured.NestedStringMap(serviceAccounts[0].Object, "metadata", "labels")
			Expect(err).NotTo(HaveOccurred(), "every label must be a string")
			annotations, _, err := unstructured.NestedStringMap(serviceAccounts[0].Object, "metadata", "annotations")
			Expect(err).NotTo(HaveOccurred(), "every annotation must be a string")
			return labels, annotations
		}

		It("keeps values that read as booleans or numbers as strings", func() {
			rendered, err := helmTemplate(createKustomizeForServiceAccountWithAnnotationsRender("test-project"),
				"--set-string", "serviceAccount.labels.build=007",
				"--set-string", "serviceAccount.labels.enabled=false",
				"--set-string", "serviceAccount.annotations.eks\\.amazonaws\\.com/sts-regional-endpoints=true",
				"--set-string", "serviceAccount.annotations.version=1.0")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			labels, annotations := serviceAccountMetadata(rendered)
			Expect(labels).To(HaveKeyWithValue("build", "007"))
			Expect(labels).To(HaveKeyWithValue("enabled", "false"))
			Expect(annotations).To(HaveKeyWithValue("eks.amazonaws.com/sts-regional-endpoints", "true"))
			Expect(annotations).To(HaveKeyWithValue("version", "1.0"))
			Expect(annotations).To(HaveKeyWithValue("example.com/existing-annotation", "preserved-value"))
		})

		It("renders a multi-line annotation set in the values", func() {
			valuesFile := filepath.Join(tmpDir, "sa-values.yaml")
			Expect(os.WriteFile(valuesFile, []byte("serviceAccount:\n  annotations:\n    example.com/note: |\n"+
				"      first line\n        indented\n\n      labels:\n      last line\n"), 0o644)).To(Succeed())

			rendered, err := helmTemplate(createKustomizeForServiceAccountWithAnnotationsRender("test-project"),
				"-f", valuesFile)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			_, annotations := serviceAccountMetadata(rendered)
			Expect(annotations).To(HaveKeyWithValue("example.com/note", "first line\n  indented\n\nlabels:\nlast line\n"))
			Expect(annotations).To(HaveKeyWithValue("example.com/existing-annotation", "preserved-value"))
		})
	})

	Context("ServiceAccount routing (rendered)", func() {
		It("leaves ServiceAccount names in a ConfigMap and in an annotation unchanged", func() {
			rendered, err := helmTemplate(createKustomizeWithServiceAccountReferences("test-project"),
				"--set", "serviceAccount.enabled=false", "--set", "serviceAccount.name=external-sa")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			configMaps, err := renderedResourcesByKind(rendered, "ConfigMap")
			Expect(err).NotTo(HaveOccurred())
			Expect(configMaps).To(HaveLen(1))
			data, _, err := unstructured.NestedStringMap(configMaps[0].Object, "data")
			Expect(err).NotTo(HaveOccurred())
			Expect(data).To(HaveKeyWithValue("serviceAccount", "controller-manager"))
			Expect(data).To(HaveKeyWithValue("policy.yaml", "subjects:\n- kind: ServiceAccount\n  name: controller-manager\n"))

			bindings, err := renderedResourcesByKind(rendered, "ClusterRoleBinding")
			Expect(err).NotTo(HaveOccurred())
			Expect(bindings).To(HaveLen(1))
			Expect(bindings[0].GetAnnotations()).To(HaveKeyWithValue("example.com/policy",
				"subjects:\n- kind: ServiceAccount\n  name: controller-manager\n"))
			subjects, _, err := unstructured.NestedSlice(bindings[0].Object, "subjects")
			Expect(err).NotTo(HaveOccurred())
			Expect(subjects).To(ConsistOf(
				map[string]any{"kind": "ServiceAccount", "name": "external-sa", "namespace": "my-namespace"}))
		})
	})

	Context("ServiceMonitor labels and annotations (rendered, kustomize-derived)", func() {
		// The ServiceMonitor is gated on metrics.enabled, which the fixtures leave off.
		renderChart := func(setArgs ...string) string {
			args := append([]string{"--set", "metrics.enabled=true"}, setArgs...)
			out, err := helmTemplate(createKustomizeWithServiceMonitor("test-project"), args...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("renders user-supplied labels on the kustomize-derived ServiceMonitor", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "prometheus.enabled=true",
				"--set", "prometheus.labels.team=platform",
			))

			Expect(sm).NotTo(BeEmpty(), "expected a ServiceMonitor manifest in the render")
			Expect(strings.Count(sm, "labels:")).To(Equal(1),
				"ServiceMonitor must keep a single labels: block, got:\n%s", sm)
			Expect(sm).To(ContainSubstring(`"team": "platform"`))
		})

		It("renders user-supplied annotations on the kustomize-derived ServiceMonitor", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "prometheus.enabled=true",
				"--set", "prometheus.annotations.example\\.com/env=staging",
			))

			Expect(sm).NotTo(BeEmpty(), "expected a ServiceMonitor manifest in the render")
			Expect(strings.Count(sm, "annotations:")).To(Equal(1),
				"ServiceMonitor must keep a single annotations: block, got:\n%s", sm)
			Expect(sm).To(ContainSubstring(`"example.com/env": "staging"`))
		})

		It("merges into an existing annotations block instead of duplicating it", func() {
			out, err := helmTemplate(createKustomizeWithServiceMonitorAnnotations("test-project"),
				"--set", "metrics.enabled=true",
				"--set", "prometheus.enabled=true",
				"--set", "prometheus.annotations.team=platform",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			sm := serviceMonitorDoc(out)

			Expect(sm).NotTo(BeEmpty(), "expected a ServiceMonitor manifest in the render")
			Expect(annotationsIn(sm)).To(Equal(map[string]string{
				existingAnnotation: preservedValue, "team": "platform",
			}))
		})

		It("does not render the ServiceMonitor when metrics are disabled", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "metrics.enabled=false",
				"--set", "prometheus.enabled=true",
			))

			Expect(sm).To(BeEmpty(),
				"the ServiceMonitor scrapes the metrics Service, so it must not render without it")
		})
	})

	Context("ServiceMonitor labels and annotations (rendered, static fallback)", func() {
		// No ServiceMonitor in the kustomize input — the static fallback template is scaffolded.
		// The ServiceMonitor is gated on metrics.enabled, which the fixture leaves off.
		renderChart := func(setArgs ...string) string {
			args := append([]string{"--set", "metrics.enabled=true"}, setArgs...)
			out, err := helmTemplate(createBasicKustomizeOutput("test-project"), args...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("renders user-supplied labels on the static fallback ServiceMonitor", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "prometheus.enabled=true",
				"--set", "prometheus.labels.team=platform",
			))

			Expect(sm).NotTo(BeEmpty(), "expected a ServiceMonitor manifest in the render")
			Expect(strings.Count(sm, "labels:")).To(Equal(1),
				"ServiceMonitor must keep a single labels: block, got:\n%s", sm)
			Expect(sm).To(ContainSubstring(`"team": "platform"`))
		})

		It("renders user-supplied annotations on the static fallback ServiceMonitor", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "prometheus.enabled=true",
				"--set", "prometheus.annotations.example\\.com/env=staging",
			))

			Expect(sm).NotTo(BeEmpty(), "expected a ServiceMonitor manifest in the render")
			Expect(strings.Count(sm, "annotations:")).To(Equal(1),
				"ServiceMonitor must keep a single annotations: block, got:\n%s", sm)
			Expect(sm).To(ContainSubstring(`"example.com/env": "staging"`))
		})

		It("does not render the ServiceMonitor when metrics are disabled", func() {
			sm := serviceMonitorDoc(renderChart(
				"--set", "metrics.enabled=false",
				"--set", "prometheus.enabled=true",
			))

			Expect(sm).To(BeEmpty(),
				"the ServiceMonitor scrapes the metrics Service, so it must not render without it")
		})
	})

	Context("CRD labels and annotations (rendered)", func() {
		// crdDoc returns the CustomResourceDefinition YAML document from a multi-document render.
		crdDoc := func(rendered string) string {
			for _, doc := range strings.Split(rendered, "\n---") {
				if strings.Contains(doc, "\nkind: CustomResourceDefinition\n") {
					return doc
				}
			}
			return ""
		}

		// renderCRD renders the chart and returns the decoded CRD and its YAML document. The document
		// is first decoded with yaml.v3, which rejects duplicated keys (the Kubernetes decoder keeps
		// the last one), so a successful render also proves no metadata key was emitted twice.
		renderCRD := func(kustomizeYAML string, setArgs ...string) (*unstructured.Unstructured, string) {
			out, err := helmTemplate(kustomizeYAML, setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			doc := crdDoc(out)
			var strict map[string]any
			Expect(yaml.Unmarshal([]byte(doc), &strict)).To(Succeed(),
				"the CRD must be valid YAML without duplicated keys, got:\n%s", doc)
			crds, err := renderedResourcesByKind(out, "CustomResourceDefinition")
			Expect(err).NotTo(HaveOccurred(), "render must be valid YAML:\n%s", out)
			Expect(crds).To(HaveLen(1))
			return crds[0], doc
		}

		// expectSpecUnchanged checks that the rendered CRD spec, including the nested metadata,
		// labels and annotations schema, equals the source spec, so chart values never leak into it.
		expectSpecUnchanged := func(crd *unstructured.Unstructured, kustomizeYAML string) {
			sources, err := renderedResourcesByKind(kustomizeYAML, "CustomResourceDefinition")
			Expect(err).NotTo(HaveOccurred())
			Expect(sources).To(HaveLen(1))
			Expect(crd.Object["spec"]).To(Equal(sources[0].Object["spec"]),
				"the CRD spec, including its nested metadata schema, must stay untouched")
		}

		// expectHelmLabels checks that labels are the Helm labels plus extra.
		expectHelmLabels := func(labels map[string]string, extra map[string]string) {
			Expect(labels).To(HaveLen(4 + len(extra)))
			Expect(labels).To(HaveKeyWithValue("app.kubernetes.io/managed-by", "Helm"))
			Expect(labels).To(HaveKeyWithValue("app.kubernetes.io/name", "test-project"))
			Expect(labels).To(HaveKeyWithValue("app.kubernetes.io/instance", "my-release"))
			Expect(labels).To(HaveKeyWithValue("helm.sh/chart", MatchRegexp(`^test-project-\d`)))
			for key, value := range extra {
				Expect(labels).To(HaveKeyWithValue(key, value))
			}
		}

		It("renders the CRD annotations from config/ and the Helm labels when no values are set", func() {
			crd, _ := renderCRD(createKustomizeWithControllerGenCRD())

			Expect(crd.GetAnnotations()).To(Equal(map[string]string{
				"helm.sh/resource-policy":               "keep",
				"controller-gen.kubebuilder.io/version": "v0.23.0",
			}))
			expectHelmLabels(crd.GetLabels(), nil)
		})

		It("renders the values in place of the CRD's own keys, each key once", func() {
			kustomizeYAML := createKustomizeWithControllerGenCRD()
			crd, doc := renderCRD(kustomizeYAML,
				"--set", "crd.labels.team=platform",
				"--set-string", "crd.annotations.example\\.com/owner=platform",
				"--set-string", "crd.annotations.helm\\.sh/resource-policy=delete",
				"--set-string", "crd.annotations.controller-gen\\.kubebuilder\\.io/version=v0.0.0",
			)

			expectHelmLabels(crd.GetLabels(), map[string]string{"team": "platform"})
			Expect(crd.GetAnnotations()).To(Equal(map[string]string{
				"helm.sh/resource-policy":               "delete",
				"controller-gen.kubebuilder.io/version": "v0.0.0",
				"example.com/owner":                     "platform",
			}))
			Expect(strings.Count(doc, "helm.sh/resource-policy")).To(Equal(1))
			Expect(strings.Count(doc, "controller-gen.kubebuilder.io/version")).To(Equal(1))
			expectSpecUnchanged(crd, kustomizeYAML)
		})

		It("lets crd.labels replace the Helm labels, each key once", func() {
			kustomizeYAML := createKustomizeWithControllerGenCRD()
			crd, doc := renderCRD(kustomizeYAML,
				"--set", "crd.labels.app\\.kubernetes\\.io/managed-by=from-values",
				"--set", "crd.labels.app\\.kubernetes\\.io/instance=first-mate",
			)

			Expect(crd.GetLabels()).To(HaveKeyWithValue("app.kubernetes.io/managed-by", "from-values"))
			Expect(crd.GetLabels()).To(HaveKeyWithValue(instanceLabelKey, "first-mate"))
			Expect(crd.GetLabels()).To(HaveKeyWithValue(nameLabelKey, "test-project"))
			Expect(strings.Count(doc, "app.kubernetes.io/managed-by")).To(Equal(1))
			Expect(strings.Count(doc, instanceLabelKey)).To(Equal(1))
			expectSpecUnchanged(crd, kustomizeYAML)
		})

		It("lets crd.labels replace a Helm label that config/ sets on the CRD, each key once", func() {
			kustomizeYAML := strings.Replace(createKustomizeWithControllerGenCRD(),
				"  name: cronjobs",
				"  labels:\n    "+instanceLabelKey+": from-config\n  name: cronjobs", 1)
			Expect(kustomizeYAML).To(ContainSubstring(instanceLabelKey + ": from-config"))

			crd, doc := renderCRD(kustomizeYAML)
			Expect(crd.GetLabels()).To(HaveKeyWithValue(instanceLabelKey, "from-config"))
			Expect(strings.Count(doc, instanceLabelKey)).To(Equal(1))

			crd, doc = renderCRD(kustomizeYAML, setStringFlag, "crd.labels.app\\.kubernetes\\.io/instance=mine")
			Expect(crd.GetLabels()).To(HaveKeyWithValue(instanceLabelKey, "mine"))
			Expect(strings.Count(doc, instanceLabelKey)).To(Equal(1))
			expectSpecUnchanged(crd, kustomizeYAML)
		})

		// Each entry replaces the CRD's own annotations with a different metadata shape.
		DescribeTable("renders helm.sh/resource-policy when crd.keep is true or crd.annotations sets it",
			func(crdMetadata string) {
				kustomizeYAML := strings.Replace(createKustomizeWithControllerGenCRD(),
					"metadata:\n  annotations:\n    controller-gen.kubebuilder.io/version: v0.23.0\n  name: cronjobs",
					"metadata:\n"+crdMetadata+"  name: cronjobs", 1)
				Expect(kustomizeYAML).NotTo(ContainSubstring("controller-gen.kubebuilder.io/version"))

				crd, doc := renderCRD(kustomizeYAML)
				Expect(crd.GetAnnotations()).To(Equal(map[string]string{"helm.sh/resource-policy": "keep"}))
				Expect(strings.Count(doc, "helm.sh/resource-policy")).To(Equal(1))
				expectSpecUnchanged(crd, kustomizeYAML)

				crd, _ = renderCRD(kustomizeYAML, "--set", "crd.keep=false")
				Expect(crd.GetAnnotations()).NotTo(HaveKey("helm.sh/resource-policy"))

				// A null in crd.annotations is no value, so crd.keep decides the policy, also over config/.
				nullPolicy := filepath.Join(tmpDir, "null-policy.yaml")
				Expect(os.WriteFile(nullPolicy,
					[]byte("crd:\n  annotations:\n    helm.sh/resource-policy: null\n"), 0o644)).To(Succeed())
				crd, _ = renderCRD(kustomizeYAML, "-f", nullPolicy, "--set", "crd.keep=false")
				Expect(crd.GetAnnotations()).NotTo(HaveKey("helm.sh/resource-policy"))
				crd, _ = renderCRD(kustomizeYAML, "-f", nullPolicy, "--set", "crd.keep=true")
				Expect(crd.GetAnnotations()).To(HaveKeyWithValue("helm.sh/resource-policy", "keep"))

				crd, doc = renderCRD(kustomizeYAML,
					"--set", "crd.keep=false",
					"--set", "crd.labels.team=platform",
					"--set-string", "crd.annotations.helm\\.sh/resource-policy=keep",
					"--set-string", "crd.annotations.example\\.com/owner=platform",
				)
				expectHelmLabels(crd.GetLabels(), map[string]string{"team": "platform"})
				Expect(crd.GetAnnotations()).To(Equal(map[string]string{
					"helm.sh/resource-policy": "keep",
					"example.com/owner":       "platform",
				}))
				Expect(doc).NotTo(ContainSubstring(": null"))
				expectSpecUnchanged(crd, kustomizeYAML)
			},
			Entry("when the CRD has no annotations of its own", ""),
			Entry("when the CRD has null labels and annotations", "  annotations: null\n  labels: null\n"),
			Entry("when the CRD already sets the policy", "  annotations:\n    helm.sh/resource-policy: keep\n"),
		)
	})

	// yaml.v3 fails on a key rendered twice.
	Context("Values that replace existing labels and annotations (rendered)", func() {
		type metadata struct {
			Labels      map[string]string `yaml:"labels,omitempty"`
			Annotations map[string]string `yaml:"annotations,omitempty"`
		}
		decode := func(doc string) metadata {
			var resource struct {
				Metadata metadata `yaml:"metadata"`
			}
			Expect(doc).NotTo(BeEmpty())
			Expect(yaml.Unmarshal([]byte(doc), &resource)).To(Succeed(), "got:\n%s", doc)
			return resource.Metadata
		}

		DescribeTable("uses every label set in the values, the Helm labels included",
			func(kustomize, valuesKey string, doc func(string) string) {
				labels := map[string]string{
					"app.kubernetes.io/managed-by": "argocd",
					"app.kubernetes.io/name":       "fleet",
					"app.kubernetes.io/instance":   "first-mate",
					"helm.sh/chart":                "test-project-0.2.0",
					"control-plane":                "controller",
					"crew.testproject.org/team":    "deck",
				}
				args := make([]string, 0, 4+2*len(labels))
				args = append(args, "--set", "metrics.enabled=true", "--set", "prometheus.enabled=true")
				for key, value := range labels {
					args = append(args, "--set", valuesKey+"."+strings.ReplaceAll(key, ".", "\\.")+"="+value)
				}

				out, err := helmTemplate(kustomize, args...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				got := decode(doc(out)).Labels
				Expect(got).To(Equal(labels))
			},
			Entry("the ServiceAccount labels set in serviceAccount.labels",
				createKustomizeForServiceAccountRender("test-project"), "serviceAccount.labels", serviceAccountDoc),
			Entry("on the ServiceMonitor from config/",
				createKustomizeWithServiceMonitor("test-project"), "prometheus.labels", serviceMonitorDoc),
			Entry("on the ServiceMonitor the chart adds when config/ has none",
				createBasicKustomizeOutput("test-project"), "prometheus.labels", serviceMonitorDoc),
		)
	})

	Context("NetworkPolicy (rendered)", func() {
		// networkPolicyDoc returns the NetworkPolicy document whose name ends with the given
		// suffix from a multi-document render, or "" when it was not rendered.
		networkPolicyDoc := func(rendered, suffix string) string {
			for _, doc := range strings.Split(rendered, "\n---") {
				if strings.Contains(doc, "\nkind: NetworkPolicy\n") && strings.Contains(doc, suffix) {
					return doc
				}
			}
			return ""
		}

		renderWithNetworkPolicies := func(setArgs ...string) string {
			out, err := helmTemplate(createKustomizeWithWebhooks("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("renders both policies with the metrics and webhook ports when enabled", func() {
			rendered := renderWithNetworkPolicies(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=true",
				"--set", "webhook.enabled=true",
			)

			metricsPolicy := networkPolicyDoc(rendered, "allow-metrics-traffic")
			Expect(metricsPolicy).NotTo(BeEmpty(), "metrics NetworkPolicy should be rendered")
			Expect(metricsPolicy).To(ContainSubstring("metrics: enabled"))
			Expect(metricsPolicy).To(ContainSubstring("port: 8443"))

			webhookPolicy := networkPolicyDoc(rendered, "allow-webhook-traffic")
			Expect(webhookPolicy).NotTo(BeEmpty(), "webhook NetworkPolicy should be rendered")
			Expect(webhookPolicy).To(ContainSubstring("port: 9443"))
		})

		DescribeTable("renders no NetworkPolicy when networkPolicy.enabled is false",
			func(metricsEnabled, webhookEnabled string) {
				rendered := renderWithNetworkPolicies(
					"--set", "networkPolicy.enabled=false",
					"--set", "metrics.enabled="+metricsEnabled,
					"--set", "webhook.enabled="+webhookEnabled,
				)

				Expect(rendered).NotTo(ContainSubstring("kind: NetworkPolicy"))
			},
			Entry("with metrics and webhook enabled", "true", "true"),
			Entry("with only metrics enabled", "true", "false"),
			Entry("with only webhook enabled", "false", "true"),
			Entry("with metrics and webhook disabled", "false", "false"),
		)

		It("suppresses the metrics policy when metrics are disabled but keeps the webhook policy", func() {
			rendered := renderWithNetworkPolicies(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=false",
				"--set", "webhook.enabled=true",
			)

			Expect(networkPolicyDoc(rendered, "allow-metrics-traffic")).To(BeEmpty(),
				"metrics NetworkPolicy must be gated by metrics.enabled")
			Expect(networkPolicyDoc(rendered, "allow-webhook-traffic")).NotTo(BeEmpty(),
				"webhook NetworkPolicy should still render")
		})

		It("suppresses the webhook policy when webhooks are disabled but keeps the metrics policy", func() {
			rendered := renderWithNetworkPolicies(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=true",
				"--set", "webhook.enabled=false",
			)

			Expect(networkPolicyDoc(rendered, "allow-webhook-traffic")).To(BeEmpty(),
				"webhook NetworkPolicy must be gated by webhook.enabled")
			Expect(networkPolicyDoc(rendered, "allow-metrics-traffic")).NotTo(BeEmpty(),
				"metrics NetworkPolicy should still render")
		})

		It("renders no NetworkPolicy when networkPolicy is enabled but metrics and webhooks are disabled", func() {
			rendered := renderWithNetworkPolicies(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=false",
				"--set", "webhook.enabled=false",
			)

			Expect(rendered).NotTo(ContainSubstring("kind: NetworkPolicy"),
				"both policies must be gated off when their features are disabled")
		})

		It("tracks custom metrics and webhook ports in the rendered policies", func() {
			rendered := renderWithNetworkPolicies(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=true", "--set", "metrics.port=9000",
				"--set", "webhook.enabled=true", "--set", "webhook.port=9001",
			)

			Expect(networkPolicyDoc(rendered, "allow-metrics-traffic")).To(ContainSubstring("port: 9000"))
			Expect(networkPolicyDoc(rendered, "allow-webhook-traffic")).To(ContainSubstring("port: 9001"))
		})
	})

	Context("Disabled admission webhooks (rendered)", func() {
		It("does not render webhook resources when cert-manager stays enabled", func() {
			rendered, err := helmTemplate(
				createKustomizeWithWebhooksAndCertManager("test-project"),
				"--set", "webhook.enabled=false",
				"--set", "certManager.enabled=true",
				"--set", "networkPolicy.enabled=true",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			Expect(rendered).NotTo(ContainSubstring("kind: ValidatingWebhookConfiguration"))
			Expect(rendered).NotTo(ContainSubstring("-serving-cert"))
			Expect(rendered).NotTo(ContainSubstring("webhook-server-cert"))
			Expect(rendered).NotTo(ContainSubstring("-webhook-service"))
			Expect(rendered).NotTo(ContainSubstring("allow-webhook-traffic"))
			Expect(rendered).To(ContainSubstring("kind: Issuer"),
				"cert-manager resources unrelated to the disabled webhook should remain")
		})
	})

	Context("Webhook server toggle (rendered)", func() {
		// managerContainerArgs returns the manager container args from the rendered Deployment.
		managerContainerArgs := func(rendered string) []string {
			var args []string
			for _, line := range strings.Split(rendered, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "- --") {
					args = append(args, strings.TrimPrefix(trimmed, "- "))
				}
			}
			return args
		}

		// containerPortNames returns every containerPort name declared in the rendered manifests.
		containerPortNames := func(rendered string) []string {
			var names []string
			lines := strings.Split(rendered, "\n")
			for i, line := range lines {
				if strings.HasPrefix(strings.TrimSpace(line), "- containerPort:") && i+1 < len(lines) {
					names = append(names, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i+1]), "name:")))
				}
			}
			return names
		}

		render := func(kustomizeYAML string, setArgs ...string) string {
			out, err := helmTemplate(kustomizeYAML, setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("turns the webhook server off and drops its container port when webhooks are disabled", func() {
			rendered := render(createKustomizeWithWebhookServer("test-project"),
				"--set", "webhook.enabled=false", "--set", "certManager.enabled=false")

			args := managerContainerArgs(rendered)
			Expect(args).To(ContainElement("--webhook-port=-1"), "rendered manager args: %v", args)
			Expect(args).NotTo(ContainElement("--webhook-port=9443"), "rendered manager args: %v", args)
			Expect(containerPortNames(rendered)).NotTo(ContainElement("webhook-server"))
			Expect(rendered).NotTo(ContainSubstring("-webhook-service"))
		})

		It("keeps the webhook server listening on webhook.port when webhooks are enabled", func() {
			rendered := render(createKustomizeWithWebhookServer("test-project"),
				"--set", "webhook.enabled=true", "--set", "webhook.port=9444")

			args := managerContainerArgs(rendered)
			Expect(args).To(ContainElement("--webhook-port=9444"), "rendered manager args: %v", args)
			Expect(args).NotTo(ContainElement("--webhook-port=-1"), "rendered manager args: %v", args)
			Expect(containerPortNames(rendered)).To(ContainElement("webhook-server"))
			Expect(rendered).To(ContainSubstring("containerPort: 9444"))
		})

		It("uses the last port and consumes its separate value even with external webhook configurations", func() {
			input := createBasicKustomizeOutput("test-project") + `        args:
        - --webhook-port=-1
        - --webhook-port
        - "9555"
        - --leader-elect
`
			rendered := render(input, "--set", "webhook.enabled=true")
			Expect(managerContainerArgs(rendered)).To(ContainElements("--webhook-port=9555", "--leader-elect"))
			chart, err := helmChartLoader.LoadDir(filepath.Join(tmpDir, outputDir, "chart"))
			Expect(err).NotTo(HaveOccurred())
			Expect(chart.Values["manager"]).To(HaveKeyWithValue("args", ConsistOf("--leader-elect")))
			Expect(chart.Values["webhook"]).To(HaveKeyWithValue("enabled", false))
		})

		DescribeTable("preserves webhook ports expanded by Kubernetes when the server is enabled",
			func(argument, value string) {
				input := strings.Replace(createKustomizeWithWebhookServer("test-project"),
					"--webhook-port=9443", "--webhook-port=-1\n        - "+argument, 1)
				args, err := renderedContainerArgs(render(input), "manager")
				Expect(err).NotTo(HaveOccurred())
				Expect(args).To(ContainElement("--webhook-port=" + value))
				Expect(managerContainerArgs(render(input, "--set", "webhook.enabled=false"))).
					To(ContainElement("--webhook-port=-1"))
			},
			Entry("environment variable", "--webhook-port=$(WEBHOOK_PORT)", "$(WEBHOOK_PORT)"),
			Entry("numeric prefix", "--webhook-port=9$(PORT_SUFFIX)", "9$(PORT_SUFFIX)"),
			Entry("separate argument", "--webhook-port\n        - $(WEBHOOK_PORT)", "$(WEBHOOK_PORT)"),
			Entry("quoted value", "--webhook-port\n        - '$(PORT: NUMBER)'", "$(PORT: NUMBER)"),
			Entry("quoted argument", "'--webhook-port=$(PORT: NUMBER)'", "$(PORT: NUMBER)"),
			Entry("literal braces", "--webhook-port=$({{PORT}})", "$({{PORT}})"),
			Entry("literal braces in a separate argument", "--webhook-port\n        - $({{PORT}})", "$({{PORT}})"),
			Entry("quoted apostrophe", "--webhook-port\n        - '$(IT''S: {{PORT}})'", "$(IT'S: {{PORT}})"),
		)

		It("keeps a named webhook Service target in sync with the manager port", func() {
			input := strings.NewReplacer(
				"name: webhook-server", "name: webhook",
				"name: health", "name: webhook-debug",
				"targetPort: 9443", "targetPort: webhook",
			).Replace(createKustomizeWithWebhookServer("test-project"))
			enabled := render(input, "--set", "webhook.port=9555")
			Expect(enabled).To(ContainSubstring("targetPort: webhook"))
			Expect(managerContainerArgs(enabled)).To(ContainElement("--webhook-port=9555"))
			Expect(renderedContainer(enabled, "manager")["ports"]).To(ContainElement(And(
				HaveKeyWithValue("name", "webhook"), HaveKeyWithValue("containerPort", int64(9555)))))
			disabled, err := templateChart("--set", "webhook.enabled=false")
			Expect(err).NotTo(HaveOccurred())
			Expect(containerPortNames(disabled)).To(ConsistOf("webhook-debug"))
		})

		It("uses the controller-runtime default for zero even when the container declares another port", func() {
			input := strings.NewReplacer(
				"--webhook-port=9443", "--webhook-port=0",
				"containerPort: 9443", "containerPort: 9555",
			).Replace(createKustomizeWithWebhookServer("test-project"))
			rendered := render(input)
			Expect(managerContainerArgs(rendered)).To(ContainElement("--webhook-port=9443"))
			Expect(rendered).To(ContainSubstring("containerPort: 9443"))
			Expect(rendered).To(ContainSubstring("targetPort: 9443"))
		})

		It("keeps the server off by default for a negative webhook port", func() {
			input := strings.Replace(createKustomizeWithWebhookServer("test-project"),
				"--webhook-port=9443", "--webhook-port=-2", 1)
			rendered := render(input)
			chart, err := helmChartLoader.LoadDir(filepath.Join(tmpDir, outputDir, "chart"))
			Expect(err).NotTo(HaveOccurred())
			Expect(chart.Values["webhook"]).To(HaveKeyWithValue("enabled", false))
			Expect(managerContainerArgs(rendered)).To(ContainElement("--webhook-port=-1"))
			Expect(containerPortNames(rendered)).NotTo(ContainElement("webhook-server"))
			Expect(rendered).NotTo(ContainSubstring("-webhook-service"))
			Expect(rendered).NotTo(ContainSubstring("kind: ValidatingWebhookConfiguration"))

			portOnly, err := templateChart("--set", "webhook.port=9444,networkPolicy.enabled=true")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", portOnly)
			Expect(managerContainerArgs(portOnly)).To(ContainElement("--webhook-port=-1"))
			Expect(portOnly).NotTo(ContainSubstring("-allow-webhook-traffic"))

			enabled, err := templateChart("--set", "webhook.enabled=true,webhook.port=9444,networkPolicy.enabled=true")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", enabled)
			Expect(managerContainerArgs(enabled)).To(ContainElement("--webhook-port=9444"))
			Expect(managerContainerArgs(enabled)).NotTo(ContainElement("--webhook-port=-1"))
			Expect(enabled).To(ContainSubstring("containerPort: 9444"))
			Expect(enabled).To(ContainSubstring("targetPort: 9444"))
			Expect(enabled).To(ContainSubstring("kind: ValidatingWebhookConfiguration"))
			Expect(enabled).To(ContainSubstring("-allow-webhook-traffic"))
		})

		// managerDeployment returns the rendered Deployment document.
		managerDeployment := func(rendered string) string {
			for _, doc := range strings.Split(rendered, "\n---") {
				if strings.Contains(doc, "\nkind: Deployment\n") {
					return doc
				}
			}
			return ""
		}

		// webhookServerPort returns the fields of the container port named webhook-server, or nil when
		// there is none.
		webhookServerPort := func(manifest string) map[string]string {
			lines := strings.Split(manifest, "\n")
			for i, line := range lines {
				if strings.TrimSpace(line) != "name: webhook-server" {
					continue
				}
				indent := len(line) - len(strings.TrimLeft(line, " "))
				start := i
				for start > 0 && !strings.HasPrefix(strings.TrimSpace(lines[start]), "- ") {
					start--
				}
				fields := map[string]string{}
				for j := start; j < len(lines); j++ {
					if j > start && len(lines[j])-len(strings.TrimLeft(lines[j], " ")) != indent {
						break
					}
					key, value, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(lines[j]), "- "), ":")
					fields[key] = strings.TrimSpace(value)
				}
				return fields
			}
			return nil
		}

		webhookSettings := []TableEntry{
			Entry("the default value", nil, "9443"),
			Entry("a custom port", []string{"--set", "webhook.port=9444"}, "9444"),
			Entry("webhook.enabled set to false",
				[]string{"--set", "webhook.enabled=false", "--set", "certManager.enabled=false"}, ""),
		}

		// kustomize sorts the keys of a port, so a hostPort comes between containerPort and name.
		DescribeTable("follows webhook.port and webhook.enabled when the webhook-server port also sets hostPort",
			func(setArgs []string, wantPort string) {
				kustomize := strings.Replace(createKustomizeWithWebhookServer("test-project"),
					"- containerPort: 9443\n", "- containerPort: 9443\n          hostPort: 19443\n", 1)
				Expect(webhookServerPort(kustomize)).To(HaveKeyWithValue("hostPort", "19443"))
				deployment := managerDeployment(render(kustomize, setArgs...))
				if wantPort == "" {
					Expect(webhookServerPort(deployment)).To(BeNil())
					Expect(deployment).NotTo(ContainSubstring("hostPort"))
					return
				}
				Expect(webhookServerPort(deployment)).To(Equal(map[string]string{
					"containerPort": wantPort,
					"hostPort":      "19443",
					"name":          "webhook-server",
					"protocol":      "TCP",
				}))
			},
			webhookSettings,
		)

		// kustomize sorts appProtocol before containerPort, so it starts the list item.
		DescribeTable("follows webhook.port and webhook.enabled when the webhook-server port also sets appProtocol",
			func(setArgs []string, wantPort string) {
				kustomize := strings.Replace(createKustomizeWithWebhookServer("test-project"),
					"- containerPort: 9443\n", "- appProtocol: https\n          containerPort: 9443\n", 1)
				Expect(webhookServerPort(kustomize)).To(HaveKeyWithValue("appProtocol", "https"))
				deployment := managerDeployment(render(kustomize, setArgs...))
				if wantPort == "" {
					Expect(webhookServerPort(deployment)).To(BeNil())
					Expect(deployment).NotTo(ContainSubstring("appProtocol"))
					return
				}
				Expect(webhookServerPort(deployment)).To(Equal(map[string]string{
					"appProtocol":   "https",
					"containerPort": wantPort,
					"name":          "webhook-server",
					"protocol":      "TCP",
				}))
			},
			webhookSettings,
		)
	})

	Context("Health probe bind address (rendered)", func() {
		// managerDeploymentDoc returns the manager Deployment document from a multi-document render.
		managerDeploymentDoc := func(rendered string) string {
			for _, doc := range strings.Split(rendered, "\n---") {
				if strings.Contains(doc, "\nkind: Deployment\n") {
					return doc
				}
			}
			return ""
		}

		// healthProbeArgs returns every --health-probe-bind-address arg in the rendered Deployment.
		healthProbeArgs := func(deployment string) []string {
			var args []string
			for _, line := range strings.Split(deployment, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "- --health-probe-bind-address") {
					args = append(args, strings.TrimPrefix(trimmed, "- "))
				}
			}
			return args
		}

		// healthContainerPorts returns the containerPort of every port named "health".
		healthContainerPorts := func(deployment string) []string {
			var ports []string
			lines := strings.Split(deployment, "\n")
			for i, line := range lines {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "- containerPort:") && i+1 < len(lines) &&
					strings.TrimSpace(lines[i+1]) == "name: health" {
					ports = append(ports, strings.TrimSpace(strings.TrimPrefix(trimmed, "- containerPort:")))
				}
			}
			return ports
		}

		// probePorts returns the port of every probe in the rendered Deployment, by the name of the probe.
		probePorts := func(deployment string) map[string]string {
			ports := map[string]string{}
			probe := ""
			for line := range strings.SplitSeq(deployment, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasSuffix(trimmed, "Probe:") {
					probe = strings.TrimSuffix(trimmed, ":")
				} else if probe != "" && strings.HasPrefix(trimmed, "port:") {
					ports[probe] = strings.TrimSpace(strings.TrimPrefix(trimmed, "port:"))
					probe = ""
				}
			}
			return ports
		}

		render := func(healthProbeArg, port string, setArgs ...string) string {
			out, err := helmTemplate(createKustomizeWithHealthProbe("test-project", healthProbeArg, port), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			deployment := managerDeploymentDoc(out)
			Expect(deployment).NotTo(BeEmpty(), "rendered output has no Deployment: %s", out)
			return deployment
		}

		// The probes of the fixture target the health probe server, so they are rendered exactly
		// when it is on, on the named "health" port.
		expectServer := func(deployment, wantArg, wantPort string) {
			if wantArg == "" {
				Expect(healthProbeArgs(deployment)).To(BeEmpty())
			} else {
				Expect(healthProbeArgs(deployment)).To(ConsistOf("--health-probe-bind-address=" + wantArg))
			}
			if wantPort == "" {
				Expect(healthContainerPorts(deployment)).To(BeEmpty())
				Expect(probePorts(deployment)).To(BeEmpty())
				return
			}
			Expect(healthContainerPorts(deployment)).To(ConsistOf(wantPort))
			Expect(probePorts(deployment)).To(Equal(map[string]string{
				"livenessProbe":  "health",
				"readinessProbe": "health",
			}))
		}

		DescribeTable("follows the project's --health-probe-bind-address with the default values",
			func(healthProbeArg, port, wantArg, wantPort string) {
				expectServer(render(healthProbeArg, port), wantArg, wantPort)
			},
			Entry("a project without the flag: no flag, and the manager's default port", "", "8081", "", "8081"),
			Entry("a port without a host", ":8081", "8081", ":8081", "8081"),
			Entry("all interfaces, 0.0.0.0, and a port", "0.0.0.0:8081", "8081", "0.0.0.0:8081", "8081"),
			Entry("localhost and a custom port", "localhost:9440", "9440", "localhost:9440", "9440"),
			Entry("an IPv4 address and a port", "127.0.0.1:9440", "9440", "127.0.0.1:9440", "9440"),
			Entry("an IPv6 address and a port", "[::1]:9091", "9091", "[::1]:9091", "9091"),
			Entry("another port without a host", ":8082", "8082", ":8082", "8082"),
			Entry("0, which turns the server off: no port and no probes", "0", "8081", "0", ""),
		)

		DescribeTable("follows manager.healthProbeBindAddress when it is set",
			func(healthProbeArg string, setArgs []string, wantArg, wantPort string) {
				expectServer(render(healthProbeArg, "8081", setArgs...), wantArg, wantPort)
			},
			Entry("a custom port", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress=:9000"}, ":9000", "9000"),
			Entry("a host and a custom port", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress=localhost:9441"}, "localhost:9441", "9441"),
			Entry("an IPv6 address", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress=[::1]:9091"}, "[::1]:9091", "9091"),
			Entry("an address for a manager without the flag", "",
				[]string{"--set", "manager.healthProbeBindAddress=:9000"}, ":9000", "9000"),
			Entry("an empty address: no flag, and the manager's default port", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress="}, "", "8081"),
			Entry("removed, as in a values.yaml from before the value existed", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress=null"}, "", "8081"),
			Entry("the string \"0\", which turns the server off", ":8081",
				[]string{"--set-string", "manager.healthProbeBindAddress=0"}, "0", ""),
			Entry("0 as a number, which turns the server off", ":8081",
				[]string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
			Entry("an address for a manager that turns the server off", "0",
				[]string{"--set", "manager.healthProbeBindAddress=:8081"}, ":8081", "8081"),
		)

		DescribeTable("follows manager.healthProbeBindAddress when a sidecar with its own args comes first",
			func(setArgs []string, wantArg, wantPort string) {
				const sidecarArg = "- --health-probe-bind-address=:9090\n"
				kustomize := strings.Replace(createKustomizeWithHealthProbe("test-project", "localhost:9440", "9440"),
					"      containers:\n      - name: manager\n",
					"      containers:\n      - args:\n        "+sidecarArg+
						"        image: sidecar:latest\n        name: sidecar\n      - name: manager\n", 1)
				Expect(kustomize).To(ContainSubstring("name: sidecar"))
				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				deployment := managerDeploymentDoc(out)
				Expect(deployment).To(ContainSubstring(sidecarArg + "        image: sidecar:latest"))
				expectServer(strings.Replace(deployment, sidecarArg, "", 1), wantArg, wantPort)
			},
			Entry("the default value", nil, "localhost:9440", "9440"),
			Entry("a host and a custom port",
				[]string{"--set", "manager.healthProbeBindAddress=localhost:9441"}, "localhost:9441", "9441"),
			Entry("0 as a number, which turns the server off",
				[]string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
		)

		DescribeTable("follows manager.healthProbeBindAddress when the health port also sets hostPort",
			func(setArgs []string, wantArg, wantPort string) {
				const hostPort = "          hostPort: 18081\n"
				kustomize := strings.Replace(createKustomizeWithHealthProbe("test-project", ":8081", "8081"),
					"- containerPort: 8081\n", "- containerPort: 8081\n"+hostPort, 1)
				Expect(kustomize).To(ContainSubstring(hostPort + "          name: health"))
				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				deployment := managerDeploymentDoc(out)
				if wantPort != "" {
					Expect(deployment).To(ContainSubstring(hostPort + "          name: health"))
				}
				expectServer(strings.Replace(deployment, hostPort, "", 1), wantArg, wantPort)
			},
			Entry("the default value", nil, ":8081", "8081"),
			Entry("a custom port",
				[]string{"--set", "manager.healthProbeBindAddress=:9001"}, ":9001", "9001"),
			Entry("0 as a number, which turns the server off",
				[]string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
		)

		// kustomize sorts appProtocol before containerPort, so it starts the list item.
		DescribeTable("follows manager.healthProbeBindAddress when the health port also sets appProtocol",
			func(setArgs []string, wantArg, wantPort string) {
				const appProtocol = "- appProtocol: http\n          containerPort:"
				kustomize := strings.Replace(createKustomizeWithHealthProbe("test-project", ":8081", "8081"),
					"- containerPort: 8081\n", "- appProtocol: http\n          containerPort: 8081\n", 1)
				Expect(kustomize).To(ContainSubstring(appProtocol + " 8081\n          name: health"))
				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				deployment := managerDeploymentDoc(out)
				if wantPort == "" {
					Expect(deployment).NotTo(ContainSubstring("appProtocol"))
				}
				expectServer(strings.Replace(deployment, appProtocol, "- containerPort:", 1), wantArg, wantPort)
			},
			Entry("the default value", nil, ":8081", "8081"),
			Entry("a custom port",
				[]string{"--set", "manager.healthProbeBindAddress=:9001"}, ":9001", "9001"),
			Entry("0 as a number, which turns the server off",
				[]string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
		)

		// Probes may send HTTP headers. The headers must be kept and the probes must still
		// follow the value, even when a header mentions the health probe.
		DescribeTable("keeps the HTTP headers of the probes and follows manager.healthProbeBindAddress",
			func(headerValue, wantValue string, setArgs []string, wantPort int64) {
				const headers = "            httpHeaders:\n            - name: X-Probe-Config\n              value: %s\n"
				kustomize := strings.ReplaceAll(createKustomizeWithHealthProbe("test-project", ":8081", "8081"),
					"          httpGet:\n", "          httpGet:\n"+fmt.Sprintf(headers, headerValue))
				Expect(strings.Count(kustomize, "X-Probe-Config")).To(Equal(2))

				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				manager := renderedContainer(out, "manager")
				Expect(manager).NotTo(BeNil())

				ports, _, _ := unstructured.NestedSlice(manager, "ports")
				Expect(ports).To(HaveLen(1))
				Expect(ports[0]).To(HaveKeyWithValue("name", "health"))
				Expect(ports[0]).To(HaveKeyWithValue("containerPort", wantPort))

				for _, probe := range []string{"livenessProbe", "readinessProbe"} {
					httpGet, found, err := unstructured.NestedMap(manager, probe, "httpGet")
					Expect(err).NotTo(HaveOccurred())
					Expect(found).To(BeTrue(), "%s must be rendered", probe)
					Expect(httpGet).To(HaveKeyWithValue("port", "health"), "%s must target the health port", probe)
					Expect(httpGet["httpHeaders"]).To(ConsistOf(
						map[string]any{"name": "X-Probe-Config", "value": wantValue}),
						"%s must keep its headers", probe)
				}
			},
			Entry("the default value", "kubelet", "kubelet", nil, int64(8081)),
			Entry("a custom port", "kubelet", "kubelet",
				[]string{"--set", "manager.healthProbeBindAddress=:9001"}, int64(9001)),
			Entry("a header value that names the health probe", `'{"healthProbe":true}'`, `{"healthProbe":true}`,
				[]string{"--set", "manager.healthProbeBindAddress=:9001"}, int64(9001)),
		)

		// The chart is built from the kustomize output, so a change in cmd/main.go reaches it
		// through config/manager/manager.yaml, as it reaches a kustomize deploy.
		Context("for a project that changed cmd/main.go", func() {
			renderProject := func(kustomize string, setArgs ...string) string {
				out, err := helmTemplate(kustomize, setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				deployment := managerDeploymentDoc(out)
				Expect(deployment).NotTo(BeEmpty(), "rendered output has no Deployment: %s", out)
				return deployment
			}

			// The default of --health-probe-bind-address in cmd/main.go moved to :9440, and
			// config/manager/manager.yaml no longer passes the flag, so the manager listens on
			// :9440 without it.
			DescribeTable("follows manager.healthProbeBindAddress when the manager listens on its own default",
				func(setArgs []string, wantArg, wantPort string) {
					expectServer(render("", "9440", setArgs...), wantArg, wantPort)
				},
				Entry("the default value: no flag, the port of the project's manifest", nil, "", "9440"),
				Entry("another port", []string{"--set", "manager.healthProbeBindAddress=:9441"}, ":9441", "9441"),
				Entry("0 as a number, which turns the server off", []string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
			)

			// LivenessEndpointName and ReadinessEndpointName set to /livez and /ready in
			// cmd/main.go, and the probes in config/manager/manager.yaml moved with them.
			DescribeTable("follows manager.healthProbeBindAddress when the probe endpoints are renamed",
				func(setArgs []string, wantArg, wantPort string) {
					kustomize := strings.NewReplacer("path: /healthz", "path: /livez", "path: /readyz", "path: /ready").
						Replace(createKustomizeWithHealthProbe("test-project", ":9440", "9440"))
					deployment := renderProject(kustomize, setArgs...)
					Expect(healthProbeArgs(deployment)).To(ConsistOf("--health-probe-bind-address=" + wantArg))
					if wantPort == "" {
						Expect(healthContainerPorts(deployment)).To(BeEmpty())
						Expect(deployment).NotTo(ContainSubstring("Probe:"))
						return
					}
					Expect(healthContainerPorts(deployment)).To(ConsistOf(wantPort))
					Expect(probePorts(deployment)).To(Equal(map[string]string{
						"livenessProbe":  "health",
						"readinessProbe": "health",
					}))
					Expect(deployment).To(ContainSubstring("path: /livez\n"))
					Expect(deployment).To(ContainSubstring("path: /ready\n"))
				},
				Entry("the default value", nil, ":9440", "9440"),
				Entry("another port", []string{"--set", "manager.healthProbeBindAddress=:9441"}, ":9441", "9441"),
				Entry("0 as a number, which turns the server off", []string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
			)

			// Both healthz.Ping checks removed from cmd/main.go, so /healthz and /readyz answer
			// 404, and the probes removed from config/manager/manager.yaml with them.
			DescribeTable("follows manager.healthProbeBindAddress when the manager has no probes",
				func(setArgs []string, wantArg, wantPort string) {
					kustomize := createKustomizeWithHealthProbe("test-project", ":8081", "8081")
					for _, probe := range []string{"livenessProbe", "readinessProbe"} {
						kustomize = regexp.MustCompile(`(?m)^        `+probe+`:\n(?:          .*\n)+`).
							ReplaceAllString(kustomize, "")
					}
					Expect(kustomize).NotTo(ContainSubstring("Probe:"))
					deployment := renderProject(kustomize, setArgs...)
					Expect(healthProbeArgs(deployment)).To(ConsistOf("--health-probe-bind-address=" + wantArg))
					Expect(deployment).NotTo(ContainSubstring("Probe:"))
					if wantPort == "" {
						Expect(healthContainerPorts(deployment)).To(BeEmpty())
					} else {
						Expect(healthContainerPorts(deployment)).To(ConsistOf(wantPort))
					}
				},
				Entry("the default value", nil, ":8081", "8081"),
				Entry("another port", []string{"--set", "manager.healthProbeBindAddress=:9441"}, ":9441", "9441"),
				Entry("0 as a number, which turns the server off", []string{"--set", "manager.healthProbeBindAddress=0"}, "0", ""),
			)
		})

		// controller-runtime turns the server off for an empty address as well as for "0".
		It("turns the server off for a project that sets an empty --health-probe-bind-address", func() {
			kustomize := strings.Replace(createKustomizeWithHealthProbe("test-project", ":8081", "8081"),
				"--health-probe-bind-address=:8081\n", "--health-probe-bind-address=\n", 1)
			Expect(kustomize).To(ContainSubstring("- --health-probe-bind-address=\n"))
			out, err := helmTemplate(kustomize)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			expectServer(managerDeploymentDoc(out), "0", "")
		})
	})

	Context("NetworkPolicy conversion from kustomize (rendered)", func() {
		networkPolicyDoc := func(rendered, suffix string) string {
			for _, doc := range strings.Split(rendered, "\n---") {
				if strings.Contains(doc, "\nkind: NetworkPolicy\n") && strings.Contains(doc, suffix) {
					return doc
				}
			}
			return ""
		}

		renderConverted := func(setArgs ...string) string {
			out, err := helmTemplate(createKustomizeWithWebhooksAndNetworkPolicies("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("renders all converted policies with their gates and ports when everything is enabled", func() {
			rendered := renderConverted(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=true",
				"--set", "webhook.enabled=true",
			)

			Expect(networkPolicyDoc(rendered, "-allow-metrics-traffic")).To(ContainSubstring("port: 8443"))
			Expect(networkPolicyDoc(rendered, "-allow-webhook-traffic")).To(ContainSubstring("port: 9443"))
			Expect(networkPolicyDoc(rendered, "allow-dns-traffic")).To(ContainSubstring("port: 5353"))
			Expect(networkPolicyDoc(rendered, "disallow-metrics-traffic")).To(ContainSubstring("port: 7777"),
				"a policy whose name only resembles the scaffolded ones must keep its port")
		})

		It("renders no converted policy when networkPolicy.enabled is false", func() {
			rendered := renderConverted(
				"--set", "networkPolicy.enabled=false",
				"--set", "metrics.enabled=true",
				"--set", "webhook.enabled=true",
			)

			Expect(rendered).NotTo(ContainSubstring("kind: NetworkPolicy"))
		})

		It("gates only the scaffolded policies on their feature toggles", func() {
			rendered := renderConverted(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=false",
				"--set", "webhook.enabled=false",
			)

			Expect(networkPolicyDoc(rendered, "-allow-metrics-traffic")).To(BeEmpty(),
				"converted metrics policy must be gated by metrics.enabled")
			Expect(networkPolicyDoc(rendered, "-allow-webhook-traffic")).To(BeEmpty(),
				"converted webhook policy must be gated by webhook.enabled")
			Expect(networkPolicyDoc(rendered, "allow-dns-traffic")).NotTo(BeEmpty(),
				"custom policies must only be gated by networkPolicy.enabled")
			Expect(networkPolicyDoc(rendered, "disallow-metrics-traffic")).NotTo(BeEmpty(),
				"a policy whose name only resembles the scaffolded ones must only be gated by networkPolicy.enabled")
		})

		It("renders a conversion webhook chart and rejects disabling its webhook", func() {
			out, err := helmTemplate(createKustomizeConversionOnlyWithNetworkPolicies("test-project"),
				"--set", "crd.labels.team=platform", "--set", "crd.annotations.team=platform")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)

			var crd string
			for _, doc := range strings.Split(out, "\n---") {
				if strings.Contains(doc, "\nkind: CustomResourceDefinition\n") {
					crd = doc
					break
				}
			}
			Expect(crd).NotTo(BeEmpty(), "the conversion CRD must render")
			Expect(crd).To(ContainSubstring("strategy: Webhook"))
			Expect(crd).To(ContainSubstring("name: my-release-test-project-webhook-service"))
			Expect(crd).To(ContainSubstring("namespace: my-namespace"))
			crds, err := renderedResourcesByKind(out, "CustomResourceDefinition")
			Expect(err).NotTo(HaveOccurred())
			Expect(crds).To(HaveLen(1))
			Expect(crds[0].GetLabels()).To(HaveKeyWithValue("team", "platform"),
				"crd.labels must render on the conversion CRD")
			Expect(crds[0].GetAnnotations()).To(HaveKeyWithValue("team", "platform"),
				"crd.annotations must render on the conversion CRD")
			Expect(networkPolicyDoc(out, "-allow-webhook-traffic")).To(ContainSubstring("port: 9443"),
				"the webhook NetworkPolicy must render with webhook.enabled defaulting to true")

			workflow, err := os.ReadFile(filepath.Join(tmpDir, ".github", "workflows", "test-chart.yml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(workflow)).To(ContainSubstring(
				"      - name: Install cert-manager via Helm (wait for readiness)"),
				"conversion webhooks from kustomize output must enable cert-manager in the workflow")
			Expect(string(workflow)).NotTo(ContainSubstring(
				"#      - name: Install cert-manager via Helm (wait for readiness)"))

			out, err = helmTemplate(createKustomizeConversionOnlyWithNetworkPolicies("test-project"),
				"--set", "webhook.enabled=false")
			Expect(err).To(HaveOccurred(), "helm template should reject disabling a required webhook: %s", out)
			Expect(out).To(ContainSubstring(
				"webhook.enabled must be true for CRD conversion"))

			out, err = helmTemplate(createKustomizeConversionOnlyWithNetworkPolicies("test-project"),
				"--set", "crd.enabled=false", "--set", "webhook.enabled=false")
			Expect(err).NotTo(HaveOccurred(),
				"helm template should allow disabling an unrendered conversion CRD: %s", out)
		})

		It("tracks custom ports in the converted scaffolded policies only", func() {
			rendered := renderConverted(
				"--set", "networkPolicy.enabled=true",
				"--set", "metrics.enabled=true", "--set", "metrics.port=9100",
				"--set", "webhook.enabled=true", "--set", "webhook.port=9101",
			)

			Expect(networkPolicyDoc(rendered, "-allow-metrics-traffic")).To(ContainSubstring("port: 9100"))
			Expect(networkPolicyDoc(rendered, "-allow-webhook-traffic")).To(ContainSubstring("port: 9101"))
			Expect(networkPolicyDoc(rendered, "allow-dns-traffic")).To(ContainSubstring("port: 5353"))
			Expect(networkPolicyDoc(rendered, "disallow-metrics-traffic")).To(ContainSubstring("port: 7777"))
		})
	})

	Context("Custom Output Directory", func() {
		It("should support custom output directory via --output-dir flag", func() {
			kustomizeYAML := createBasicKustomizeOutput("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			customOutputDir := "custom-charts"
			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, customOutputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, customOutputDir, "chart")

			By("verifying chart exists in custom directory")
			info, err := os.Stat(chartPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())

			By("verifying Chart.yaml in custom directory")
			chartFile := filepath.Join(chartPath, "Chart.yaml")
			_, err = os.Stat(chartFile)
			Expect(err).NotTo(HaveOccurred())

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	Context("Values Extraction", func() {
		It("should extract deployment configuration to values.yaml", func() {
			kustomizeYAML := createKustomizeWithFullDeploymentConfig("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesContent, err := os.ReadFile(valuesPath)
			Expect(err).NotTo(HaveOccurred())
			valuesStr := string(valuesContent)

			By("verifying image configuration is extracted")
			Expect(valuesStr).To(ContainSubstring("image:"))
			Expect(valuesStr).To(ContainSubstring("repository:"))
			Expect(valuesStr).To(ContainSubstring("tag:"))
			Expect(valuesStr).To(ContainSubstring("pullPolicy:"))

			By("verifying resources are extracted")
			Expect(valuesStr).To(ContainSubstring("resources:"))
			Expect(valuesStr).To(ContainSubstring("limits:"))
			Expect(valuesStr).To(ContainSubstring("requests:"))

			By("verifying security context is extracted")
			Expect(valuesStr).To(ContainSubstring("securityContext:"))

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	// Validates the full pipeline for deployments with custom volumes alongside system volumes.
	// Custom volumes must appear only via extraVolumes template; system volumes remain literal.
	Context("Custom volumes deduplication", func() {
		It("should render custom volumes only through extraVolumes template, not as literal entries", func() {
			kustomizeYAML := createKustomizeWithCustomVolumes("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")

			By("reading the generated manager template")
			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)

			By("verifying extraVolumes appears via Helm template")
			Expect(managerStr).To(ContainSubstring(".Values.manager.extraVolumes"),
				"manager template must reference extraVolumes from values")

			By("verifying extraVolumeMounts appears via Helm template")
			Expect(managerStr).To(ContainSubstring(".Values.manager.extraVolumeMounts"),
				"manager template must reference extraVolumeMounts from values")

			By("verifying no literal custom volume entries remain in the template")
			Expect(managerStr).NotTo(ContainSubstring("app-config"),
				"custom volume name must not appear as literal entry in manager template")
			Expect(managerStr).NotTo(ContainSubstring("app-secret"),
				"custom volume name must not appear as literal entry in manager template")

			By("verifying system volumes still appear in the template")
			Expect(managerStr).To(ContainSubstring("webhook-certs"),
				"system volume webhook-certs must remain in manager template")
			Expect(managerStr).To(ContainSubstring("metrics-certs"),
				"system volume metrics-certs must remain in manager template")

			By("verifying custom volumes are extracted to values.yaml")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesBytes, err := os.ReadFile(valuesPath)
			Expect(err).NotTo(HaveOccurred())
			valuesStr := string(valuesBytes)
			Expect(valuesStr).To(ContainSubstring("extraVolumes:"),
				"extraVolumes must be present in values.yaml")
			Expect(valuesStr).To(ContainSubstring("extraVolumeMounts:"),
				"extraVolumeMounts must be present in values.yaml")
			Expect(valuesStr).To(ContainSubstring("app-config"),
				"custom volume app-config must be in values.yaml")

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	// Validates the pipeline when only custom volumes exist (no system volumes like webhook-certs
	// or metrics-certs). All volumes should be extracted to values and stripped from the template.
	Context("Custom volumes without system volumes", func() {
		It("should extract all volumes to values and leave none as literal entries", func() {
			kustomizeYAML := createKustomizeWithCustomVolumesOnly("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")

			By("reading the generated manager template")
			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)

			By("verifying extraVolumes appears via Helm template")
			Expect(managerStr).To(ContainSubstring(".Values.manager.extraVolumes"),
				"manager template must reference extraVolumes from values")

			By("verifying extraVolumeMounts appears via Helm template")
			Expect(managerStr).To(ContainSubstring(".Values.manager.extraVolumeMounts"),
				"manager template must reference extraVolumeMounts from values")

			By("verifying no literal custom volume entries remain in the template")
			Expect(managerStr).NotTo(ContainSubstring("app-config"),
				"custom volume name must not appear as literal entry in manager template")
			Expect(managerStr).NotTo(ContainSubstring("app-secret"),
				"custom volume name must not appear as literal entry in manager template")

			By("verifying custom volumes are extracted to values.yaml")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesBytes, err := os.ReadFile(valuesPath)
			Expect(err).NotTo(HaveOccurred())
			valuesStr := string(valuesBytes)
			Expect(valuesStr).To(ContainSubstring("extraVolumes:"),
				"extraVolumes must be present in values.yaml")
			Expect(valuesStr).To(ContainSubstring("extraVolumeMounts:"),
				"extraVolumeMounts must be present in values.yaml")

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	// Validates the pipeline when a sidecar container appears before the manager and the
	// default-container annotation identifies which container is the manager.
	Context("Sidecar before manager with default-container annotation", func() {
		It("should extract and strip volumes from the correct container", func() {
			kustomizeYAML := createKustomizeWithSidecarBeforeManager("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")

			By("reading the generated manager template")
			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)

			By("verifying custom volumes only appear via Helm template")
			Expect(managerStr).To(ContainSubstring(".Values.manager.extraVolumes"))
			Expect(managerStr).NotTo(ContainSubstring("app-config"),
				"custom volume must not appear as literal entry")

			By("verifying system volumes remain in the template")
			Expect(managerStr).To(ContainSubstring("webhook-certs"))

			By("verifying values.yaml has the manager's extraVolumes")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesBytes, err := os.ReadFile(valuesPath)
			Expect(err).NotTo(HaveOccurred())
			valuesStr := string(valuesBytes)
			Expect(valuesStr).To(ContainSubstring("extraVolumes:"))
			Expect(valuesStr).To(ContainSubstring("app-config"))

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})

		It("should template manager container fields and leave sidecar fields as literals", func() {
			kustomizeYAML := createKustomizeWithSidecarBeforeManager("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")

			By("reading the generated manager template")
			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)

			By("verifying the manager's image is templated")
			Expect(managerStr).To(ContainSubstring(".Values.manager.image.repository"))

			By("verifying the sidecar's image remains as a literal")
			Expect(managerStr).To(ContainSubstring("image: sidecar:v1"))

			By("verifying the sidecar's env remains as a literal")
			Expect(managerStr).To(ContainSubstring("SIDECAR_MODE"))

			By("verifying the sidecar's resources remain as literals")
			Expect(managerStr).To(ContainSubstring("cpu: 100m"),
				"sidecar-unique resource value must remain literal")
			Expect(managerStr).To(ContainSubstring("memory: 32Mi"),
				"sidecar-unique memory value must remain literal")

			By("verifying the sidecar's securityContext remains as a literal")
			Expect(managerStr).To(ContainSubstring("runAsNonRoot: true"),
				"sidecar securityContext must not be templated")

			By("verifying the sidecar's args remain as literals")
			Expect(managerStr).To(ContainSubstring("--sidecar-flag"))
			Expect(managerStr).To(ContainSubstring(".Values.manager.args"))
			Expect(strings.Index(managerStr, "--sidecar-flag")).To(
				BeNumerically("<", strings.Index(managerStr, ".Values.manager.args")),
				"sidecar args must appear before manager args templating")

			By("verifying the manager's resources are templated")
			Expect(managerStr).To(ContainSubstring(".Values.manager.resources"))

			By("verifying the manager's args are templated")
			Expect(managerStr).To(ContainSubstring(".Values.manager.args"))

			By("verifying the chart loads cleanly")
			chart, err := helmChartLoader.LoadDir(chartPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(chart.Validate()).To(Succeed())
		})
	})

	Context("Manager deployment with an extra deployment", func() {
		It("should template manager values only in the manager manifest and place the extra deployment in extras", func() {
			kustomizeYAML := createKustomizeWithExtraOperatorDeployment("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")
			extrasDir := filepath.Join(chartPath, "templates", "extras")

			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)
			Expect(managerStr).To(ContainSubstring(".Values.manager.image.repository"))
			Expect(managerStr).To(ContainSubstring(".Values.manager.replicas"))

			extrasFiles, err := os.ReadDir(extrasDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(extrasFiles).NotTo(BeEmpty())

			var extraDeploymentFound bool
			for _, f := range extrasFiles {
				if !strings.Contains(f.Name(), "some-operator") {
					continue
				}
				extraDeploymentFound = true
				extraBytes, err := os.ReadFile(filepath.Join(extrasDir, f.Name()))
				Expect(err).NotTo(HaveOccurred())
				extraStr := string(extraBytes)
				Expect(extraStr).NotTo(ContainSubstring(".Values.manager."),
					"extra deployment must not receive manager values templating")
				Expect(extraStr).NotTo(ContainSubstring(".Values.metrics.port"),
					"extra deployment must not receive metrics port templating")
				Expect(extraStr).NotTo(ContainSubstring(".Values.webhook.port"),
					"extra deployment must not receive webhook port templating")
				Expect(extraStr).NotTo(ContainSubstring(".Values.manager.healthProbe.port"),
					"extra deployment must not receive health probe port templating")
				Expect(extraStr).To(ContainSubstring("--metrics-bind-address=:8443"))
				Expect(extraStr).To(ContainSubstring("image: worker:latest"))
			}
			Expect(extraDeploymentFound).To(BeTrue(), "extra deployment file should exist in extras")

			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)

			By("rendering the chart with helm template")
			rendered, err := helmTemplate(createKustomizeWithExtraOperatorDeployment("test-project"))
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)
			Expect(rendered).To(ContainSubstring("some-operator"))
			Expect(rendered).To(ContainSubstring("--metrics-bind-address=:8443"))
			Expect(rendered).NotTo(MatchRegexp(`some-operator[\s\S]*\.Values\.metrics\.port`))
		})

		It("should not template an extra deployment that has a container named manager", func() {
			kustomizeYAML := strings.Replace(createKustomizeWithExtraOperatorDeployment("test-project"),
				"      - name: worker\n", "      - name: manager\n        env: [{name: MODE, value: extra}]\n", 1)
			Expect(kustomizeYAML).NotTo(ContainSubstring("- name: worker"), "the extra deployment must look like a manager")
			Expect(setupKustomizeFile(manifestsFile, kustomizeYAML)).To(Succeed())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)
			Expect(scaffolderBase.Scaffold()).To(Succeed())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerBytes, err := os.ReadFile(filepath.Join(chartPath, "templates", "manager", "manager.yaml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(managerBytes)).To(ContainSubstring(".Values.manager.enabled"))

			extraFiles, err := filepath.Glob(filepath.Join(chartPath, "templates", "extras", "*some-operator*"))
			Expect(err).NotTo(HaveOccurred())
			Expect(extraFiles).To(HaveLen(1))
			extraBytes, err := os.ReadFile(extraFiles[0])
			Expect(err).NotTo(HaveOccurred())
			extraStr := string(extraBytes)
			Expect(extraStr).NotTo(ContainSubstring(".Values.manager."),
				"extra deployment must not receive manager values or the manager.enabled conditional")
			Expect(extraStr).NotTo(ContainSubstring(".Values.webhook.port"),
				"extra deployment must not receive webhook port templating")
			Expect(extraStr).To(ContainSubstring("image: worker:latest"))
			Expect(extraStr).To(ContainSubstring("--webhook-port=9443"))

			By("rendering the chart with the manager turned off")
			rendered, err := helmTemplate(kustomizeYAML, "--set", "manager.enabled=false,manager.env.MODE=changed")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)
			deployments, err := renderedResourcesByKind(rendered, "Deployment")
			Expect(err).NotTo(HaveOccurred())
			Expect(deployments).To(HaveLen(1))
			Expect(deployments[0].GetName()).To(HaveSuffix("test-project-some-operator"))
			Expect(containerNamed(deployments[0], "manager")["env"]).To(HaveExactElements(
				map[string]any{"name": "MODE", "value": "extra"},
			))
		})
	})

	Context("Extra ServiceAccount with the project prefix (rendered)", func() {
		It("should render the extra ServiceAccount with the name its RoleBinding and Deployment use", func() {
			rendered, err := helmTemplate(createKustomizeWithExtraServiceAccount("test-project"))
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			serviceAccounts, err := renderedResourcesByKind(rendered, "ServiceAccount")
			Expect(err).NotTo(HaveOccurred())
			var workerServiceAccount string
			for _, serviceAccount := range serviceAccounts {
				if strings.HasSuffix(serviceAccount.GetName(), "worker-sa") {
					workerServiceAccount = serviceAccount.GetName()
				}
			}
			Expect(workerServiceAccount).NotTo(BeEmpty(), "the extra ServiceAccount must be rendered")

			roleBindings, err := renderedResourcesByKind(rendered, "RoleBinding")
			Expect(err).NotTo(HaveOccurred())
			var subjectNames []string
			for _, roleBinding := range roleBindings {
				if !strings.HasSuffix(roleBinding.GetName(), "worker-rolebinding") {
					continue
				}
				subjects, _, err := unstructured.NestedSlice(roleBinding.Object, "subjects")
				Expect(err).NotTo(HaveOccurred())
				for _, subject := range subjects {
					subjectNames = append(subjectNames, subject.(map[string]any)["name"].(string))
				}
			}
			Expect(subjectNames).To(ConsistOf(workerServiceAccount))

			deployments, err := renderedResourcesByKind(rendered, "Deployment")
			Expect(err).NotTo(HaveOccurred())
			var deploymentServiceAccount string
			for _, deployment := range deployments {
				if strings.HasSuffix(deployment.GetName(), "some-operator") {
					deploymentServiceAccount, _, err = unstructured.NestedString(deployment.Object,
						"spec", "template", "spec", "serviceAccountName")
					Expect(err).NotTo(HaveOccurred())
				}
			}
			Expect(deploymentServiceAccount).To(Equal(workerServiceAccount))
		})
	})

	// A project that already has hand-authored tolerations, nodeSelector, and affinity in
	// its manager Deployment (typical of a project created before the Helm plugin was added)
	// must produce a chart where each scheduling field appears exactly once in
	// templates/manager/manager.yaml as a Helm-templated stanza only, without any leftover
	// raw YAML list items that would cause duplicate blocks and Helm parse errors.
	Context("Scheduling fields upgrade-path", func() {
		It("should produce exactly one Helm-templated stanza per scheduling field with no raw remnants", func() {
			kustomizeYAML := createKustomizeWithTolerationsAndSchedulingFields("test-project")
			err := setupKustomizeFile(manifestsFile, kustomizeYAML)
			Expect(err).NotTo(HaveOccurred())

			scaffolderBase = scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, outputDir)
			scaffolderBase.InjectFS(fs)

			err = scaffolderBase.Scaffold()
			Expect(err).NotTo(HaveOccurred())

			chartPath := filepath.Join(tmpDir, outputDir, "chart")
			managerTemplatePath := filepath.Join(chartPath, "templates", "manager", "manager.yaml")

			By("reading the generated manager template")
			managerBytes, err := os.ReadFile(managerTemplatePath)
			Expect(err).NotTo(HaveOccurred())
			managerStr := string(managerBytes)

			By("verifying tolerations appears exactly once and is Helm-templated")
			Expect(strings.Count(managerStr, "tolerations:")).To(Equal(1),
				"tolerations: must appear exactly once in the manager template")
			Expect(managerStr).To(ContainSubstring("{{- with .Values.manager.tolerations }}"),
				"manager template must contain Helm with-block for tolerations")
			Expect(managerStr).To(ContainSubstring("tolerations: {{ toYaml . | nindent"),
				"manager template must use toYaml for tolerations")

			By("verifying no raw toleration list items remain")
			Expect(managerStr).NotTo(ContainSubstring("effect: NoSchedule"),
				"raw toleration effect must not remain in manager template")
			Expect(managerStr).NotTo(ContainSubstring("key: node-role.kubernetes.io/control-plane"),
				"raw toleration key must not remain in manager template")
			Expect(managerStr).NotTo(ContainSubstring("key: dedicated"),
				"raw toleration key must not remain in manager template")

			By("verifying nodeSelector appears exactly once and is Helm-templated")
			Expect(strings.Count(managerStr, "nodeSelector:")).To(Equal(1),
				"nodeSelector: must appear exactly once in the manager template")
			Expect(managerStr).To(ContainSubstring("{{- with .Values.manager.nodeSelector }}"))
			Expect(managerStr).NotTo(ContainSubstring("kubernetes.io/os: linux"),
				"raw nodeSelector entry must not remain in the manager template")

			By("verifying affinity appears exactly once and is Helm-templated")
			Expect(strings.Count(managerStr, "affinity:")).To(Equal(1),
				"affinity: must appear exactly once in the manager template")
			Expect(managerStr).To(ContainSubstring("{{- with .Values.manager.affinity }}"))
			Expect(managerStr).NotTo(ContainSubstring("nodeAffinity:"),
				"raw affinity sub-field must not remain in the manager template")

			By("verifying tolerations are extracted to values.yaml")
			valuesPath := filepath.Join(chartPath, "values.yaml")
			valuesBytes, err := os.ReadFile(valuesPath)
			Expect(err).NotTo(HaveOccurred())
			valuesStr := string(valuesBytes)
			Expect(valuesStr).To(ContainSubstring("tolerations:"),
				"tolerations must be extracted to values.yaml")

			By("linting the generated chart")
			lintResult := action.NewLint().Run([]string{chartPath}, nil)
			Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)
		})
	})

	// The `tpl` change in templateControllerManagerArgs evaluates each manager.args entry as a
	// Helm template (`{{ tpl . $ }}`) instead of rendering it verbatim (`{{ . }}`). These specs
	// render the chart with `helm template` to prove every combination resolves correctly: the
	// chart's own default extracted args (no values override), plain literal args (backwards
	// compatibility), a single templated arg, several templated args together, templated and
	// literal args mixed in the same list, and a templated arg that calls a Helm template
	// function.
	Context("Manager args templating (rendered)", func() {
		writeValuesFile := func(valuesContent string) string {
			valuesFile := filepath.Join(tmpDir, "manager-args-values.yaml")
			Expect(os.WriteFile(valuesFile, []byte(valuesContent), 0o600)).To(Succeed())
			return valuesFile
		}

		// renderWithArgs scaffolds the chart and renders it with `helm template`. When
		// valuesContent is empty, no `-f` override is passed, so the chart renders with its own
		// generated values.yaml (i.e. the default manager.args extracted from the kustomize
		// output), exercising the same code path production users hit before ever touching
		// manager.args themselves.
		renderWithManagerArgs := func(valuesContent string) string {
			var setArgs []string
			if valuesContent != "" {
				setArgs = []string{"-f", writeValuesFile(valuesContent)}
			}
			out, err := helmTemplate(createKustomizeWithFullDeploymentConfig("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		renderedManagerArgs := func(renderedManifest string) []string {
			managerArgs, err := renderedContainerArgs(renderedManifest, "manager")
			Expect(err).NotTo(HaveOccurred())
			return managerArgs
		}

		It("should render the manager Deployment successfully when manager.args uses the chart's own "+
			"default values (no values override)", func() {
			rendered := renderWithManagerArgs("")

			By("the default extracted arg renders as a literal, unaffected by tpl")
			Expect(renderedManagerArgs(rendered)).To(ContainElement("--leader-elect"))
		})

		It("should connect metrics values to a manager that omits the metrics bind argument", func() {
			renderWithoutMetricsBindAddressArg := func(setArgs ...string) string {
				out, err := helmTemplate(
					createKustomizeWithMetricsServiceWithoutManagerArg("test-project"), setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				return out
			}

			By("using the metrics Service port when metrics are enabled")
			rendered := renderWithoutMetricsBindAddressArg("--set", "metrics.enabled=true")
			renderedArgs := renderedManagerArgs(rendered)
			Expect(renderedArgs).To(ContainElement("--metrics-bind-address=:7443"))
			Expect(renderedArgs).NotTo(ContainElement("--metrics-bind-address=0"))
			Expect(renderedArgs).NotTo(ContainElement("--metrics-secure=false"))

			By("using an explicitly configured metrics port")
			rendered = renderWithoutMetricsBindAddressArg(
				"--set", "metrics.enabled=true",
				"--set", "metrics.port=9000",
			)
			renderedArgs = renderedManagerArgs(rendered)
			Expect(renderedArgs).To(ContainElement("--metrics-bind-address=:9000"))
			Expect(renderedArgs).NotTo(ContainElement("--metrics-bind-address=:7443"))

			By("disabling the manager metrics server when metrics are disabled")
			rendered = renderWithoutMetricsBindAddressArg("--set", "metrics.enabled=false")
			renderedArgs = renderedManagerArgs(rendered)
			Expect(renderedArgs).To(ContainElement("--metrics-bind-address=0"))
			Expect(renderedArgs).NotTo(ContainElement("--metrics-bind-address=:7443"))

			By("passing the secure setting to the manager")
			rendered = renderWithoutMetricsBindAddressArg(
				"--set", "metrics.enabled=true", "--set", "metrics.secure=false")
			renderedArgs = renderedManagerArgs(rendered)
			Expect(renderedArgs).To(ContainElement("--metrics-bind-address=:7443"))
			Expect(renderedArgs).To(ContainElement("--metrics-secure=false"))
		})

		It("should add metrics arguments when the source manager has no args field", func() {
			rendered, err := helmTemplate(
				createKustomizeWithMetricsServiceAndNoManagerArgs("test-project"),
				"--set", "metrics.enabled=true",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			By("serving metrics on the Service port")
			Expect(renderedManagerArgs(rendered)).To(ContainElement("--metrics-bind-address=:7443"))
		})

		It("should add metrics arguments when the source manager has an empty args list", func() {
			rendered, err := helmTemplate(
				createKustomizeWithMetricsServiceAndEmptyManagerArgs("test-project"),
				"--set", "metrics.enabled=true",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			By("serving metrics on the Service port")
			Expect(renderedManagerArgs(rendered)).To(ContainElement("--metrics-bind-address=:7443"))
		})

		It("should accept manager.args overrides when the source manager has no args field", func() {
			rendered, err := helmTemplate(
				createKustomizeWithMetricsServiceAndNoManagerArgs("test-project"),
				"--set", "manager.args[0]=--leader-elect",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			By("keeping the user-provided argument alongside the generated metrics argument")
			Expect(renderedManagerArgs(rendered)).To(ContainElements(
				"--metrics-bind-address=:7443",
				"--leader-elect",
			))
		})

		It("should preserve sidecar arguments while configuring the manager container", func() {
			rendered, err := helmTemplate(
				createKustomizeWithSidecarBeforeManagerAndMetricsService("test-project"),
				"--set", "metrics.enabled=true",
			)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", rendered)

			By("configuring metrics on the manager")
			Expect(renderedManagerArgs(rendered)).To(ContainElement("--metrics-bind-address=:7443"))

			By("leaving the sidecar's command-line arguments unchanged")
			sidecarArgs, err := renderedContainerArgs(rendered, "sidecar")
			Expect(err).NotTo(HaveOccurred())
			Expect(sidecarArgs).To(Equal([]string{"--sidecar-flag"}))
		})

		DescribeTable("should resolve manager.args entries through tpl when values are provided",
			func(valuesContent string, additionalManagerArgs []string) {
				rendered := renderWithManagerArgs(valuesContent)

				expectedManagerArgs := append([]string{
					"--metrics-bind-address=0",
					"--health-probe-bind-address=:8081",
				}, additionalManagerArgs...)
				renderedArgs := renderedManagerArgs(rendered)
				Expect(renderedArgs).To(Equal(expectedManagerArgs), "rendered manager args: %v", renderedArgs)
			},
			Entry("should keep plain literal args unchanged when no template syntax is used (backwards compatible)",
				"manager:\n  args:\n  - --leader-elect\n  - --zap-log-level=info\n",
				[]string{"--leader-elect", "--zap-log-level=info"},
			),
			Entry("should resolve to the release namespace when an arg references .Release.Namespace",
				"manager:\n  args:\n  - --leader-election-namespace={{ .Release.Namespace }}\n",
				[]string{"--leader-election-namespace=my-namespace"},
			),
			Entry("should resolve every arg independently and keep list order when multiple args are templated",
				"manager:\n  args:\n"+
					"  - --leader-election-namespace={{ .Release.Namespace }}\n"+
					"  - --release-name={{ .Release.Name }}\n"+
					"  - --chart-name={{ .Chart.Name }}\n",
				[]string{
					"--leader-election-namespace=my-namespace",
					"--release-name=my-release",
					"--chart-name=test-project",
				},
			),
			Entry("should resolve templated args and keep literal args unchanged when both appear in the same list",
				"manager:\n  args:\n"+
					"  - --leader-elect\n"+
					"  - --leader-election-namespace={{ .Release.Namespace }}\n"+
					"  - --zap-log-level=info\n",
				[]string{
					"--leader-elect",
					"--leader-election-namespace=my-namespace",
					"--zap-log-level=info",
				},
			),
			Entry("should resolve an arg when it calls a Helm template function",
				`manager:
  args:
  - --extra-flag={{ printf "%s-%s" .Release.Name .Release.Namespace }}
`,
				[]string{"--extra-flag=my-release-my-namespace"},
			),
		)
	})

	Context("Metrics feature toggles (rendered)", func() {
		renderChart := func(setArgs ...string) string {
			out, err := helmTemplate(createKustomizeWithMetricsResources("test-project"), setArgs...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return out
		}

		It("should enable the manager and metrics resources together", func() {
			rendered := renderChart(
				"--set", "metrics.enabled=true",
				"--set", "prometheus.enabled=true",
				"--set", "networkPolicy.enabled=true",
			)

			By("binding the manager to the metrics Service port")
			managerArgs, err := renderedContainerArgs(rendered, "manager")
			Expect(err).NotTo(HaveOccurred())
			Expect(managerArgs).To(ContainElement("--metrics-bind-address=:7443"))

			By("rendering the metrics Service")
			metricsServices, err := renderedResourcesByKind(rendered, "Service")
			Expect(err).NotTo(HaveOccurred())
			Expect(metricsServices).To(HaveLen(1))

			By("rendering the ServiceMonitor")
			serviceMonitors, err := renderedResourcesByKind(rendered, "ServiceMonitor")
			Expect(err).NotTo(HaveOccurred())
			Expect(serviceMonitors).To(HaveLen(1))

			By("rendering the metrics NetworkPolicy")
			metricsPolicies, err := renderedResourcesByKind(rendered, "NetworkPolicy")
			Expect(err).NotTo(HaveOccurred())
			Expect(metricsPolicies).To(HaveLen(1))
		})

		It("should disable the manager and metrics resources together", func() {
			rendered := renderChart(
				"--set", "metrics.enabled=false",
				"--set", "prometheus.enabled=true",
				"--set", "networkPolicy.enabled=true",
			)

			By("disabling the manager metrics server")
			managerArgs, err := renderedContainerArgs(rendered, "manager")
			Expect(err).NotTo(HaveOccurred())
			Expect(managerArgs).To(Equal([]string{
				"--metrics-bind-address=0",
				"--health-probe-bind-address=:8081",
				"--leader-elect",
			}))

			By("removing the metrics Service")
			metricsServices, err := renderedResourcesByKind(rendered, "Service")
			Expect(err).NotTo(HaveOccurred())
			Expect(metricsServices).To(BeEmpty())

			By("removing the ServiceMonitor even though prometheus stays enabled")
			serviceMonitors, err := renderedResourcesByKind(rendered, "ServiceMonitor")
			Expect(err).NotTo(HaveOccurred())
			Expect(serviceMonitors).To(BeEmpty())

			By("removing the metrics NetworkPolicy")
			metricsPolicies, err := renderedResourcesByKind(rendered, "NetworkPolicy")
			Expect(err).NotTo(HaveOccurred())
			Expect(metricsPolicies).To(BeEmpty())
		})

		It("should use insecure metrics settings consistently in the manager and ServiceMonitor", func() {
			rendered := renderChart(
				"--set", "metrics.enabled=true",
				"--set", "metrics.secure=false",
				"--set", "prometheus.enabled=true",
			)

			By("passing the insecure metrics flag to the manager")
			managerArgs, err := renderedContainerArgs(rendered, "manager")
			Expect(err).NotTo(HaveOccurred())
			Expect(managerArgs).To(ContainElements(
				"--metrics-bind-address=:7443",
				"--metrics-secure=false",
			))

			By("configuring the ServiceMonitor for HTTP")
			serviceMonitors, err := renderedResourcesByKind(rendered, "ServiceMonitor")
			Expect(err).NotTo(HaveOccurred())
			Expect(serviceMonitors).To(HaveLen(1))
			endpoints, found, err := unstructured.NestedSlice(serviceMonitors[0].Object, "spec", "endpoints")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(endpoints).To(HaveLen(1))
			endpoint, ok := endpoints[0].(map[string]any)
			Expect(ok).To(BeTrue())
			endpointPort, _, err := unstructured.NestedString(endpoint, "port")
			Expect(err).NotTo(HaveOccurred())
			endpointScheme, _, err := unstructured.NestedString(endpoint, "scheme")
			Expect(err).NotTo(HaveOccurred())
			Expect(endpointPort).To(Equal("http"))
			Expect(endpointScheme).To(Equal("http"))
			_, hasBearerToken, err := unstructured.NestedString(endpoint, "bearerTokenFile")
			Expect(err).NotTo(HaveOccurred())
			Expect(hasBearerToken).To(BeFalse())
			_, hasTLSConfig, err := unstructured.NestedMap(endpoint, "tlsConfig")
			Expect(err).NotTo(HaveOccurred())
			Expect(hasTLSConfig).To(BeFalse())
		})
	})

	managerArgs := func(rendered string) []string {
		args, err := renderedContainerArgs(rendered, "manager")
		Expect(err).NotTo(HaveOccurred())
		return args
	}

	// The chart's metrics.secure value comes from the project's --metrics-secure flag.
	// Everything that depends on it must follow the value, in both directions.
	Context("metrics.secure (rendered)", func() {
		// expectFollows checks the manager args, metrics Service, RBAC, ServiceMonitor
		// and, with cert-manager, the metrics Certificate against the metrics.secure value.
		expectFollows := func(out string, secure, withCertManager bool) {
			args := managerArgs(out)
			if secure {
				Expect(args).NotTo(ContainElement(HavePrefix("--metrics-secure")),
					"secure metrics is the manager default, so the chart must not pass the flag")
			} else {
				insecureFlags := slices.DeleteFunc(slices.Clone(args), func(arg string) bool {
					return arg != "--metrics-secure=false"
				})
				Expect(insecureFlags).To(HaveLen(1), "the chart must pass --metrics-secure=false once")
			}

			certs := secure && withCertManager
			const certPath = "/tmp/k8s-metrics-server/metrics-certs"
			if certs {
				Expect(args).To(ContainElement("--metrics-cert-path=" + certPath))
			} else {
				Expect(args).NotTo(ContainElement(HavePrefix("--metrics-cert-path")))
			}
			Expect(renderedContainerMountsPath(out, "manager", certPath)).To(Equal(certs), "metrics certificate mount")
			Expect(renderedDeploymentMountsSecret(out, "metrics-certs", "metrics-server-cert")).To(Equal(certs),
				"metrics certificate volume")
			Expect(renderedResourceExists(out, "Certificate", "my-release-test-project-metrics-certs")).To(Equal(certs),
				"metrics Certificate")

			Expect(renderedResourceExists(out, "ClusterRole", "my-release-test-project-metrics-auth-role")).To(Equal(secure),
				"metrics-auth ClusterRole")
			Expect(renderedResourceExists(out, "ClusterRoleBinding",
				"my-release-test-project-metrics-auth-rolebinding")).To(Equal(secure), "metrics-auth ClusterRoleBinding")
			Expect(renderedResourceExists(out, "ClusterRole", "my-release-test-project-metrics-reader")).To(Equal(secure),
				"metrics-reader ClusterRole")

			scheme := "http"
			if secure {
				scheme = "https"
			}
			Expect(renderedServicePortName(out, "my-release-test-project-controller-manager-metrics-service")).
				To(Equal(scheme), "the metrics Service port must be named after the scheme")

			serviceMonitors, err := renderedResourcesByKind(out, "ServiceMonitor")
			Expect(err).NotTo(HaveOccurred())
			Expect(serviceMonitors).To(HaveLen(1))
			endpoints, found, err := unstructured.NestedSlice(serviceMonitors[0].Object, "spec", "endpoints")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(endpoints).To(HaveLen(1))
			endpoint, ok := endpoints[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(endpoint["scheme"]).To(Equal(scheme), "the scrape must follow the scheme")
			Expect(endpoint["port"]).To(Equal(scheme), "the scrape must target the port named after the scheme")
			_, hasToken := endpoint["bearerTokenFile"]
			Expect(hasToken).To(Equal(secure), "only an HTTPS scrape authenticates with a token")
			tlsConfig, hasTLS := endpoint["tlsConfig"]
			Expect(hasTLS).To(Equal(secure), "only an HTTPS scrape carries TLS settings")
			if secure && !withCertManager {
				// Without cert-manager the certificate is self-signed, so the scrape skips verification.
				Expect(tlsConfig).To(HaveKeyWithValue("insecureSkipVerify", true))
			}
		}

		httpsProject := []string{"--leader-elect", "--metrics-bind-address=:8443"}
		httpProject := append(slices.Clone(httpsProject), "--metrics-secure=false")

		DescribeTable("renders everything that follows the setting together",
			func(withCertManager bool, projectArgs, setArgs []string, secure bool) {
				setArgs = append([]string{"--set", "prometheus.enabled=true"}, setArgs...)
				out, err := helmTemplate(createKustomizeWithMetrics("test-project", withCertManager, projectArgs...), setArgs...)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				expectFollows(out, secure, withCertManager)
			},
			Entry("a project that sets no --metrics-secure serves HTTPS", true, httpsProject, nil, true),
			Entry("a project that sets --metrics-secure=false serves plain HTTP", true, httpProject, nil, false),
			Entry("metrics.secure=false turns the chart of an HTTPS project to plain HTTP",
				true, httpsProject, []string{"--set", "metrics.secure=false"}, false),
			Entry("metrics.secure=true turns the chart of an HTTP project back to HTTPS",
				true, httpProject, []string{"--set", "metrics.secure=true"}, true),
			// Helm reads a null value as false. Everything must still move together.
			Entry("a null override is read as false and everything follows",
				true, httpsProject, []string{"--set", "metrics.secure=null"}, false),
			Entry("without cert-manager, a project that sets no --metrics-secure serves HTTPS",
				false, httpsProject, nil, true),
			Entry("without cert-manager, a project that sets --metrics-secure=false serves plain HTTP",
				false, httpProject, nil, false),
			Entry("without cert-manager, metrics.secure=false turns the chart to plain HTTP",
				false, httpsProject, []string{"--set", "metrics.secure=false"}, false),
			Entry("without cert-manager, metrics.secure=true turns the chart back to HTTPS",
				false, httpProject, []string{"--set", "metrics.secure=true"}, true),
		)

		It("passes no --metrics-secure to a manager that serves no metrics", func() {
			out, err := helmTemplate(createKustomizeWithMetrics("test-project", false, httpProject...),
				"--set", "metrics.enabled=false")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)

			args := managerArgs(out)
			Expect(args).To(ContainElement("--metrics-bind-address=0"))
			Expect(args).NotTo(ContainElement(HavePrefix("--metrics-secure")), "no metrics server means no flag")
		})

		It("keeps the host of a manager bound to one address when the setting is off", func() {
			kustomize := createKustomizeWithMetrics("test-project", true,
				"--leader-elect", "--metrics-bind-address=127.0.0.1:8443", "--metrics-secure=false")

			out, err := helmTemplate(kustomize, "--set", "prometheus.enabled=true")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			Expect(managerArgs(out)).To(ContainElement("--metrics-bind-address=127.0.0.1:8443"), "the host must be kept")
			expectFollows(out, false, true)

			moved, err := helmTemplate(kustomize, "--set", "metrics.port=9443")
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", moved)
			Expect(managerArgs(moved)).To(ContainElement("--metrics-bind-address=127.0.0.1:9443"),
				"metrics.port must change only the port")
		})
	})

	// Prometheus checks the certificate of the metrics endpoint against the TLS server name of the
	// ServiceMonitor, so the Service, the certificate and the ServiceMonitor must name one host.
	Context("the metrics Service of the manager, found by what it does (rendered)", func() {
		const (
			scaffoldedName = "test-project-controller-manager-metrics-service"
			renamedName    = "test-project-custom-metrics-service"
		)
		type hosts struct {
			service     string
			certificate []string
			serverName  string
		}
		renderedHosts := func(out, serviceSuffix string) hosts {
			only := func(kind, nameSuffix string) *unstructured.Unstructured {
				resources, err := renderedResourcesByKind(out, kind)
				Expect(err).NotTo(HaveOccurred())
				var found []*unstructured.Unstructured
				for _, resource := range resources {
					if strings.HasSuffix(resource.GetName(), nameSuffix) {
						found = append(found, resource)
					}
				}
				Expect(found).To(HaveLen(1), "want one %s named *%s in:\n%s", kind, nameSuffix, out)
				return found[0]
			}

			service := only("Service", serviceSuffix)
			certificate, _, err := unstructured.NestedStringSlice(
				only("Certificate", "-metrics-certs").Object, "spec", "dnsNames")
			Expect(err).NotTo(HaveOccurred())
			endpoints, _, err := unstructured.NestedSlice(only("ServiceMonitor", "").Object, "spec", "endpoints")
			Expect(err).NotTo(HaveOccurred())
			Expect(endpoints).To(HaveLen(1))
			serverName, _, err := unstructured.NestedString(
				endpoints[0].(map[string]any), "tlsConfig", "serverName")
			Expect(err).NotTo(HaveOccurred())
			return hosts{service: service.GetName(), certificate: certificate, serverName: serverName}
		}
		render := func(kustomizeYAML string, setArgs ...string) hosts {
			args := append([]string{
				"--set", "metrics.enabled=true", "--set", "certManager.enabled=true",
				"--set", "prometheus.enabled=true",
			}, setArgs...)
			out, err := helmTemplate(kustomizeYAML, args...)
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			return renderedHosts(out, "")
		}
		expectOneHost := func(result hosts, wantService string) {
			Expect(result.service).To(Equal(wantService))
			Expect(result.certificate).To(Equal([]string{
				wantService + ".my-namespace.svc",
				wantService + ".my-namespace.svc.cluster.local",
			}))
			Expect(result.serverName).To(Equal(wantService + ".my-namespace.svc"))
		}

		DescribeTable("names one host in the Service, the metrics certificate and the ServiceMonitor",
			// writtenName is the Service that the certificate and the ServiceMonitor of config/ name.
			func(serviceName, writtenName string, monitorInConfig bool, wantSuffix string) {
				kustomizeYAML := createKustomizeWithMetricsCertificate(serviceName, writtenName, monitorInConfig)

				expectOneHost(render(kustomizeYAML), "my-release-test-project-"+wantSuffix)
				expectOneHost(render(kustomizeYAML, "--set", "nameOverride=sailor"), "my-release-sailor-"+wantSuffix)
				expectOneHost(render(kustomizeYAML, "--set", "fullnameOverride=deck"), "deck-"+wantSuffix)
			},
			Entry("the scaffolded Service, with the ServiceMonitor of config/",
				scaffoldedName, scaffoldedName, true, "controller-manager-metrics-service"),
			Entry("the scaffolded Service, with the ServiceMonitor of the chart",
				scaffoldedName, scaffoldedName, false, "controller-manager-metrics-service"),
			Entry("the scaffolded Service, with the placeholders that Kubebuilder scaffolds",
				scaffoldedName, "SERVICE_NAME", true, "controller-manager-metrics-service"),
			Entry("a renamed Service, with the ServiceMonitor of config/",
				renamedName, renamedName, true, "custom-metrics-service"),
			Entry("a renamed Service, with the ServiceMonitor of the chart",
				renamedName, renamedName, false, "custom-metrics-service"),
			Entry("a renamed Service, while the certificate and the ServiceMonitor keep the scaffolded name",
				renamedName, scaffoldedName, true, "custom-metrics-service"),
			Entry("a renamed Service, with the placeholders that Kubebuilder scaffolds",
				renamedName, "SERVICE_NAME", true, "custom-metrics-service"),
			// The Service is found by the pods it selects and the port it sends traffic to.
			Entry("a Service with any other name, with the ServiceMonitor of config/",
				"test-project-my-metrics", "test-project-my-metrics", true, "my-metrics"),
			Entry("a Service with any other name, with the ServiceMonitor of the chart",
				"test-project-my-metrics", "test-project-my-metrics", false, "my-metrics"),
			Entry("a Service with any other name, while the others keep the scaffolded name",
				"test-project-my-metrics", scaffoldedName, true, "my-metrics"),
			Entry("a Service with any other name, with the placeholders that Kubebuilder scaffolds",
				"test-project-my-metrics", "SERVICE_NAME", true, "my-metrics"),
		)

		// A Service of other pods that is named as a metrics Service is not the one of the manager.
		const otherService = `---
apiVersion: v1
kind: Service
metadata:
  name: test-project-auth-proxy-metrics-service
  namespace: test-project-system
spec:
  ports:
  - name: https
    port: 7443
    targetPort: 7443
  selector:
    app: auth-proxy
`
		servicePorts := func(out, name string) []any {
			services, err := renderedResourcesByKind(out, "Service")
			Expect(err).NotTo(HaveOccurred())
			for _, service := range services {
				if service.GetName() == name {
					ports, _, err := unstructured.NestedSlice(service.Object, "spec", "ports")
					Expect(err).NotTo(HaveOccurred())
					return ports
				}
			}
			return nil
		}

		DescribeTable("prefers the scaffolded Service when another Service exposes the same metrics endpoint",
			func(port int) {
				const (
					scaffolded = "my-release-" + scaffoldedName
					extra      = "my-release-test-project-aaa-metrics"
				)
				// Kustomize orders Services by name, so aaa-metrics comes first.
				kustomizeYAML := fmt.Sprintf(`---
apiVersion: v1
kind: Service
metadata:
  name: test-project-aaa-metrics
  namespace: test-project-system
spec:
  ports:
  - name: https
    port: %d
    targetPort: 8443
  selector:
    control-plane: controller-manager
`, port) + createKustomizeWithMetricsCertificate(scaffoldedName, scaffoldedName, true)

				out, err := helmTemplate(kustomizeYAML)
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(managerArgs(out)).To(ContainElement("--metrics-bind-address=:8443"))

				out, err = templateChart("--set", "metrics.port=9999,certManager.enabled=true,prometheus.enabled=true")
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(managerArgs(out)).To(ContainElement("--metrics-bind-address=:9999"))
				expectOneHost(renderedHosts(out, scaffoldedName), scaffolded)
				Expect(servicePorts(out, scaffolded)).To(Equal([]any{map[string]any{
					"name": "https", "port": int64(9999), "protocol": "TCP", "targetPort": int64(9999),
				}}))
				extraPorts := []any{map[string]any{"name": "https", "port": int64(port), "targetPort": int64(8443)}}
				Expect(servicePorts(out, extra)).To(Equal(extraPorts))

				out, err = templateChart("--set", "metrics.enabled=false")
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(managerArgs(out)).To(ContainElement("--metrics-bind-address=0"))
				Expect(servicePorts(out, scaffolded)).To(BeNil())
				Expect(servicePorts(out, extra)).To(Equal(extraPorts))
			},
			Entry("on a different Service port", 443),
			Entry("on the same Service port", 8443),
		)

		It("applies the metrics values to a metrics Service with any name, and not to a Service of other pods",
			func() {
				kustomizeYAML := otherService +
					createKustomizeWithMetricsCertificate("test-project-my-metrics", "test-project-my-metrics", true)

				out, err := helmTemplate(kustomizeYAML, "--set", "metrics.port=9999")
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(filepath.Join(tmpDir, outputDir, "chart", "templates", "metrics", "my-metrics.yaml")).
					To(BeAnExistingFile())
				Expect(filepath.Join(tmpDir, outputDir, "chart", "templates", "extras", "auth-proxy-metrics-service.yaml")).
					To(BeAnExistingFile())
				Expect(servicePorts(out, "my-release-test-project-my-metrics")).To(Equal([]any{map[string]any{
					"name": "https", "port": int64(9999), "protocol": "TCP", "targetPort": int64(9999),
				}}))
				Expect(servicePorts(out, "my-release-test-project-auth-proxy-metrics-service")).To(Equal([]any{
					map[string]any{"name": "https", "port": int64(7443), "targetPort": int64(7443)},
				}))

				out, err = helmTemplate(kustomizeYAML, "--set", "metrics.enabled=false")
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(servicePorts(out, "my-release-test-project-my-metrics")).To(BeNil(),
					"the metrics Service must not render with metrics.enabled=false")
				Expect(servicePorts(out, "my-release-test-project-auth-proxy-metrics-service")).NotTo(BeNil(),
					"a Service of other pods does not depend on metrics.enabled")
			})

		It("turns the metrics on in the values for a metrics Service with any name", func() {
			out, err := helmTemplate(
				createKustomizeWithMetricsCertificate("test-project-my-metrics", "test-project-my-metrics", false))
			Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)

			Expect(servicePorts(out, "my-release-test-project-my-metrics")).NotTo(BeNil(),
				"metrics.enabled must be true by default when config/ has the metrics Service")
		})
	})
})

// Helper functions to create kustomize YAML outputs for different scenarios

func createBasicKustomizeOutput(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-system
---
apiVersion: v1
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: controller:latest
`
}

func createKustomizeWithCRDAndRBAC(projectName string) string {
	return createBasicKustomizeOutput(projectName) + `---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: cronjobs.batch.tutorial.kubebuilder.io
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
spec:
  group: batch.tutorial.kubebuilder.io
  names:
    kind: CronJob
    listKind: CronJobList
    plural: cronjobs
    singular: cronjob
  scope: Namespaced
  versions:
  - name: v1
    served: true
    storage: true
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: ` + projectName + `-manager-role
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
rules:
- apiGroups: ["*"]
  resources: ["*"]
  verbs: ["*"]
`
}

func createKustomizeWithWebhooks(projectName string) string {
	return createBasicKustomizeOutput(projectName) + webhookResources(projectName)
}

func webhookResources(projectName string) string {
	return `---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-webhook-service
  namespace: ` + projectName + `-system
spec:
  ports:
  - port: 443
    targetPort: 9443
  selector:
    control-plane: controller-manager
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: ` + projectName + `-validating-webhook-configuration
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
webhooks:
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: ` + projectName + `-webhook-service
      namespace: ` + projectName + `-system
      path: /validate
  name: validate.example.com
  sideEffects: None
`
}

// createKustomizeWithControllerGenCRD returns kustomize output with a CRD shaped like controller-gen
// output: a controller-gen version annotation, no labels, and an OpenAPI schema whose nested
// metadata, labels and annotations properties must not be mistaken for the CRD's own metadata.
func createKustomizeWithControllerGenCRD() string {
	return createBasicKustomizeOutput("test-project") + `---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  annotations:
    controller-gen.kubebuilder.io/version: v0.23.0
  name: cronjobs.batch.tutorial.kubebuilder.io
spec:
  group: batch.tutorial.kubebuilder.io
  names:
    kind: CronJob
    listKind: CronJobList
    plural: cronjobs
    singular: cronjob
  scope: Namespaced
  versions:
  - name: v1
    schema:
      openAPIV3Schema:
        properties:
          metadata:
            type: object
          spec:
            properties:
              template:
                properties:
                  metadata:
                    type: object
                  spec:
                    properties:
                      metadata:
                        properties:
                          annotations:
                            additionalProperties:
                              type: string
                            type: object
                          labels:
                            additionalProperties:
                              type: string
                            type: object
                        type: object
                    type: object
                type: object
            type: object
        type: object
    served: true
    storage: true
`
}

func createKustomizeConversionOnlyWithNetworkPolicies(projectName string) string {
	return createBasicKustomizeOutput(projectName) + `---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.example.io
spec:
  conversion:
    strategy: Webhook
    webhook:
      clientConfig:
        service:
          name: ` + projectName + `-webhook-service
          namespace: ` + projectName + `-system
          path: /convert
      conversionReviewVersions:
        - v1
  group: example.io
  names:
    kind: Widget
    listKind: WidgetList
    plural: widgets
    singular: widget
  scope: Namespaced
  versions:
    - name: v1
      schema:
        openAPIV3Schema:
          type: object
      served: true
      storage: true
    - name: v2
      schema:
        openAPIV3Schema:
          type: object
      served: true
      storage: false
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-webhook-service
  namespace: ` + projectName + `-system
spec:
  ports:
  - port: 443
    targetPort: 9443
  selector:
    control-plane: controller-manager
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-allow-webhook-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 9443
          protocol: TCP
`
}

func createKustomizeWithWebhooksAndNetworkPolicies(projectName string) string {
	return createKustomizeWithWebhooks(projectName) + `---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-allow-metrics-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
    - Ingress
  ingress:
    - from:
      - namespaceSelector:
          matchLabels:
            metrics: enabled
      ports:
        - port: 8443
          protocol: TCP
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-allow-webhook-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 9443
          protocol: TCP
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-allow-dns-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 5353
          protocol: UDP
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-disallow-metrics-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
    - Ingress
  ingress:
    - ports:
        - port: 7777
          protocol: TCP
`
}

// createKustomizeWithWebhookServer builds a project with admission webhooks whose manager exposes the
// webhook-server port and passes --webhook-port.
func createKustomizeWithWebhookServer(projectName string) string {
	return createBasicKustomizeOutput(projectName) + `        args:
        - --leader-elect
        - --health-probe-bind-address=:8081
        - --webhook-port=9443
        ports:
        - containerPort: 8081
          name: health
          protocol: TCP
        - containerPort: 9443
          name: webhook-server
          protocol: TCP
` + webhookResources(projectName)
}

// createKustomizeWithHealthProbe returns a project whose manager serves its health probes on
// port, with the given --health-probe-bind-address value, or without the flag when it is "".
func createKustomizeWithHealthProbe(projectName, healthProbeArg, port string) string {
	args := "        - --leader-elect\n"
	if healthProbeArg != "" {
		args += "        - --health-probe-bind-address=" + healthProbeArg + "\n"
	}
	return createBasicKustomizeOutput(projectName) + `        args:
` + args + `        livenessProbe:
          httpGet:
            path: /healthz
            port: ` + port + `
          initialDelaySeconds: 15
          periodSeconds: 20
        ports:
        - containerPort: ` + port + `
          name: health
          protocol: TCP
        readinessProbe:
          httpGet:
            path: /readyz
            port: ` + port + `
          initialDelaySeconds: 5
          periodSeconds: 10
`
}

func createKustomizeWithWebhooksAndCertManager(projectName string) string {
	return createKustomizeWithWebhooks(projectName) + `---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-selfsigned-issuer
  namespace: ` + projectName + `-system
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-serving-cert
  namespace: ` + projectName + `-system
spec:
  dnsNames:
  - ` + projectName + `-webhook-service.` + projectName + `-system.svc
  - ` + projectName + `-webhook-service.` + projectName + `-system.svc.cluster.local
  issuerRef:
    kind: Issuer
    name: ` + projectName + `-selfsigned-issuer
  secretName: webhook-server-cert
`
}

func createKustomizeWithCustomPrefix(prefix, projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + prefix + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + prefix + `-controller-manager
  namespace: ` + prefix + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: controller:latest
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + prefix + `-controller-manager-metrics-service
  namespace: ` + prefix + `-system
spec:
  ports:
  - port: 8443
    targetPort: 8443
`
}

func createKustomizeWithFullDeploymentConfig(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: myrepo/controller:v1.2.3
        imagePullPolicy: IfNotPresent
        args:
        - --leader-elect
        - --metrics-bind-address=:8443
        - --health-probe-bind-address=:8081
        env:
        - name: TEST_ENV
          value: "test-value"
        resources:
          limits:
            cpu: 500m
            memory: 128Mi
          requests:
            cpu: 10m
            memory: 64Mi
        securityContext:
          allowPrivilegeEscalation: false
          capabilities:
            drop:
            - ALL
`
}

// createKustomizeWithMetricsServiceWithoutManagerArg represents a project whose metrics
// Service is present but whose manager args do not include --metrics-bind-address.
func createKustomizeWithMetricsServiceWithoutManagerArg(projectName string) string {
	kustomizeYAML := strings.Replace(
		createKustomizeWithFullDeploymentConfig(projectName),
		"        - --metrics-bind-address=:8443\n",
		"",
		1,
	)

	return kustomizeYAML + `---
apiVersion: v1
kind: Service
metadata:
  name: ` + projectName + `-controller-manager-metrics-service
  namespace: ` + projectName + `-system
spec:
  ports:
  - name: https
    port: 7443
    protocol: TCP
    targetPort: 7443
  selector:
    control-plane: controller-manager
`
}

// createKustomizeWithMetricsResources represents a project with the metrics Service and the
// scaffolded metrics NetworkPolicy. The chart adds the fallback ServiceMonitor during scaffolding.
func createKustomizeWithMetricsResources(projectName string) string {
	return createKustomizeWithMetricsServiceWithoutManagerArg(projectName) + `---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: ` + projectName + `-allow-metrics-traffic
  namespace: ` + projectName + `-system
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
  policyTypes:
  - Ingress
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          metrics: enabled
    ports:
    - port: 7443
      protocol: TCP
`
}

// createKustomizeWithMetricsServiceAndNoManagerArgs represents a project whose manager has no
// args field at all, while its metrics Service still exposes the configured endpoint.
func createKustomizeWithMetricsServiceAndNoManagerArgs(projectName string) string {
	kustomizeYAML := strings.Replace(
		createKustomizeWithMetricsServiceWithoutManagerArg(projectName),
		`        args:
        - --leader-elect
        - --health-probe-bind-address=:8081
`,
		"",
		1,
	)
	return kustomizeYAML
}

// createKustomizeWithMetricsServiceAndEmptyManagerArgs represents a project whose manager
// explicitly declares an empty args list.
func createKustomizeWithMetricsServiceAndEmptyManagerArgs(projectName string) string {
	return strings.Replace(
		createKustomizeWithMetricsServiceWithoutManagerArg(projectName),
		`        args:
        - --leader-elect
        - --health-probe-bind-address=:8081
`,
		`        args: []
`,
		1,
	)
}

// createKustomizeForServiceAccountRender extends createBasicKustomizeOutput (Namespace +
// ServiceAccount + Deployment) for the serviceAccountName render tests. It adds:
//   - a pod-template annotations block, otherwise the chart nil-pointers on
//     .Values.manager.pod.annotations under `helm template`;
//   - an explicit serviceAccountName on the pod spec, which the helper rewrites;
//   - the three bindings that carry the manager ServiceAccount as a subject, so tests can check every
//     subject stays consistent: manager (switches with rbac.namespaced), leader-election (always a
//     RoleBinding), and metrics-auth (always a ClusterRoleBinding, only when metrics is secure).
func createKustomizeForServiceAccountRender(projectName string) string {
	withPod := strings.Replace(
		createBasicKustomizeOutput(projectName),
		`    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:`,
		`    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: manager
      labels:
        control-plane: controller-manager
    spec:
      serviceAccountName: `+projectName+`-controller-manager
      containers:`,
		1,
	)

	return withPod + `---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-manager-role
rules:
- apiGroups: ["*"]
  resources: ["*"]
  verbs: ["*"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-manager-rolebinding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: ` + projectName + `-manager-role
subjects:
- kind: ServiceAccount
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-leader-election-role
  namespace: ` + projectName + `-system
rules:
- apiGroups: [""]
  resources: ["configmaps"]
  verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-leader-election-rolebinding
  namespace: ` + projectName + `-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: ` + projectName + `-leader-election-role
subjects:
- kind: ServiceAccount
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-metrics-auth-role
rules:
- apiGroups: ["authentication.k8s.io"]
  resources: ["tokenreviews"]
  verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-metrics-auth-rolebinding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: ` + projectName + `-metrics-auth-role
subjects:
- kind: ServiceAccount
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
`
}

// createKustomizeWithServiceAccountNameLabel labels the manager pods and selector with a
// serviceAccountName key that must stay as written.
func createKustomizeWithServiceAccountNameLabel(projectName string) string {
	return strings.NewReplacer(
		"    matchLabels:\n      control-plane: controller-manager\n",
		"    matchLabels:\n      control-plane: controller-manager\n      serviceAccountName: controller-manager\n",
		"      labels:\n        control-plane: controller-manager\n    spec:\n      serviceAccountName:",
		"      labels:\n        control-plane: controller-manager\n        serviceAccountName: controller-manager\n"+
			"    spec:\n      serviceAccountName:",
	).Replace(createKustomizeForServiceAccountRender(projectName))
}

// createKustomizeForMixedServiceAccountSubjectsRender gives every manager binding unrelated
// subjects before and after the manager ServiceAccount.
func createKustomizeForMixedServiceAccountSubjectsRender(projectName string) string {
	managerSubject := `- kind: ServiceAccount
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
`
	mixedSubjects := `- apiGroup: rbac.authorization.k8s.io
  kind: User
  name: alice
- apiGroup: rbac.authorization.k8s.io
  kind: Group
  name: operators
- kind: ServiceAccount
  name: observer
  namespace: other-system
- kind: ServiceAccount
  name: controller-manager
  namespace: foreign-before
` + managerSubject + `- kind: ServiceAccount
  name: controller-manager
  namespace: foreign-after
- kind: ServiceAccount
  name: controller-manager-extra
  namespace: other-system
`
	return strings.ReplaceAll(createKustomizeForServiceAccountRender(projectName),
		"subjects:\n"+managerSubject, "subjects:\n"+mixedSubjects)
}

// createKustomizeForServiceAccountWithAnnotationsRender reuses the serviceAccountName render
// fixture but gives the ServiceAccount pre-existing annotations. Kustomize sorts metadata keys
// alphabetically, so annotations lands before labels: the ordering that must merge into the
// existing annotations block rather than emit a duplicate key.
func createKustomizeForServiceAccountWithAnnotationsRender(projectName string) string {
	return strings.Replace(
		createKustomizeForServiceAccountRender(projectName),
		`kind: ServiceAccount
metadata:
  labels:`,
		`kind: ServiceAccount
metadata:
  annotations:
    example.com/existing-annotation: preserved-value
  labels:`,
		1,
	)
}

func setupKustomizeFile(filePath, content string) error {
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filePath, []byte(content), 0o644)
}

// decodeRenderedResources returns the non-empty Kubernetes objects from a Helm render.
// Keeping render assertions at the Kubernetes object level makes tests independent of Helm
// template layout and YAML indentation.
func decodeRenderedResources(renderedManifest string) ([]*unstructured.Unstructured, error) {
	decoder := k8syaml.NewYAMLOrJSONDecoder(strings.NewReader(renderedManifest), 4096)
	var renderedResources []*unstructured.Unstructured

	for {
		resource := &unstructured.Unstructured{}
		err := decoder.Decode(resource)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode rendered resource: %w", err)
		}
		if len(resource.Object) == 0 {
			continue
		}
		renderedResources = append(renderedResources, resource)
	}

	return renderedResources, nil
}

func renderedResourcesByKind(
	renderedManifest, resourceKind string,
) ([]*unstructured.Unstructured, error) {
	allResources, err := decodeRenderedResources(renderedManifest)
	if err != nil {
		return nil, err
	}

	var matchingResources []*unstructured.Unstructured
	for _, resource := range allResources {
		if resource.GetKind() == resourceKind {
			matchingResources = append(matchingResources, resource)
		}
	}
	return matchingResources, nil
}

// renderedContainerArgs returns the effective args from a named container in a rendered
// Deployment.
func renderedContainerArgs(renderedManifest, containerName string) ([]string, error) {
	container := renderedContainer(renderedManifest, containerName)
	if container == nil {
		return nil, fmt.Errorf("rendered Deployment container %q not found", containerName)
	}
	containerArgs, found, err := unstructured.NestedStringSlice(container, "args")
	if err != nil {
		return nil, fmt.Errorf("read %s container args: %w", containerName, err)
	}
	if !found {
		return nil, fmt.Errorf("%s container has no args", containerName)
	}
	return containerArgs, nil
}

// renderedResourceExists reports whether a Helm render holds a resource of the given kind and name.
func renderedResourceExists(renderedManifest, resourceKind, resourceName string) bool {
	resources, err := renderedResourcesByKind(renderedManifest, resourceKind)
	Expect(err).NotTo(HaveOccurred())
	for _, resource := range resources {
		if resource.GetName() == resourceName {
			return true
		}
	}
	return false
}

// renderedServicePortName returns the name of the single port of the named rendered Service.
func renderedServicePortName(renderedManifest, serviceName string) string {
	services, err := renderedResourcesByKind(renderedManifest, "Service")
	Expect(err).NotTo(HaveOccurred())
	for _, service := range services {
		if service.GetName() != serviceName {
			continue
		}
		ports, found, err := unstructured.NestedSlice(service.Object, "spec", "ports")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue(), "Service %s must declare ports", serviceName)
		Expect(ports).To(HaveLen(1), "Service %s must declare one port", serviceName)
		port, ok := ports[0].(map[string]any)
		Expect(ok).To(BeTrue())
		name, _, err := unstructured.NestedString(port, "name")
		Expect(err).NotTo(HaveOccurred())
		return name
	}
	Fail(fmt.Sprintf("Service %s was not rendered", serviceName))
	return ""
}

// renderedContainerMountsPath reports whether the named container of a rendered Deployment
// mounts a volume at mountPath.
func renderedContainerMountsPath(renderedManifest, containerName, mountPath string) bool {
	container := renderedContainer(renderedManifest, containerName)
	if container == nil {
		return false
	}
	// A rendered "volumeMounts: null" is not a slice, so NestedSlice would fail.
	mounts, _, _ := unstructured.NestedFieldNoCopy(container, "volumeMounts")
	list, ok := mounts.([]any)
	if !ok {
		return false
	}
	for _, rawMount := range list {
		mount, ok := rawMount.(map[string]any)
		if !ok {
			continue
		}
		path, _, _ := unstructured.NestedString(mount, "mountPath")
		if path == mountPath {
			return true
		}
	}
	return false
}

// renderedContainer returns the named container of the first rendered Deployment that has it.
func renderedContainer(renderedManifest, containerName string) map[string]any {
	deployments, err := renderedResourcesByKind(renderedManifest, "Deployment")
	Expect(err).NotTo(HaveOccurred())
	for _, deployment := range deployments {
		containers, _, _ := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
		for _, rawContainer := range containers {
			container, ok := rawContainer.(map[string]any)
			if !ok {
				continue
			}
			name, _, _ := unstructured.NestedString(container, "name")
			if name == containerName {
				return container
			}
		}
	}
	return nil
}

// renderedDeploymentMountsSecret reports whether a rendered Deployment carries the named volume
// backed by the named secret.
func renderedDeploymentMountsSecret(renderedManifest, volumeName, secretName string) bool {
	deployments, err := renderedResourcesByKind(renderedManifest, "Deployment")
	Expect(err).NotTo(HaveOccurred())
	for _, deployment := range deployments {
		// A rendered "volumes: null" is not a slice, so NestedSlice would fail.
		rawVolumes, _, _ := unstructured.NestedFieldNoCopy(deployment.Object, "spec", "template", "spec", "volumes")
		volumes, ok := rawVolumes.([]any)
		if !ok {
			continue
		}
		for _, rawVolume := range volumes {
			volume, ok := rawVolume.(map[string]any)
			if !ok {
				continue
			}
			name, _, _ := unstructured.NestedString(volume, "name")
			secret, _, _ := unstructured.NestedString(volume, "secret", "secretName")
			if name == volumeName && secret == secretName {
				return true
			}
		}
	}
	return false
}

// createKustomizeWithTolerationsAndSchedulingFields simulates a manager.yaml that already
// contains custom tolerations, nodeSelector, and affinity. Chart generation must not emit a
// duplicate tolerations block, which would make Helm render fail.
func createKustomizeWithTolerationsAndSchedulingFields(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: controller:latest
        imagePullPolicy: IfNotPresent
        resources:
          limits:
            cpu: 500m
            memory: 128Mi
          requests:
            cpu: 10m
            memory: 64Mi
      nodeSelector:
        kubernetes.io/os: linux
      tolerations:
      - effect: NoSchedule
        key: node-role.kubernetes.io/control-plane
        operator: Exists
      - effect: NoExecute
        key: dedicated
        operator: Equal
        value: controller
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - matchExpressions:
              - key: kubernetes.io/arch
                operator: In
                values:
                - amd64
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      serviceAccountName: ` + projectName + `-controller-manager
`
}

func createKustomizeWithCustomVolumes(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: controller:latest
        volumeMounts:
        - name: webhook-certs
          mountPath: /tmp/k8s-webhook-server/serving-certs
          readOnly: true
        - name: metrics-certs
          mountPath: /tmp/k8s-metrics-server/metrics-certs
          readOnly: true
        - name: app-config
          mountPath: /etc/config
        - name: app-secret
          mountPath: /etc/secret
          readOnly: true
      volumes:
      - name: webhook-certs
        secret:
          secretName: webhook-server-cert
      - name: metrics-certs
        secret:
          secretName: metrics-server-cert
      - name: app-config
        configMap:
          name: my-config
      - name: app-secret
        secret:
          secretName: my-secret
      serviceAccountName: ` + projectName + `-controller-manager
`
}

// createKustomizeWithExtraOperatorDeployment adds an operator Deployment that uses the manager's args and ports.
func createKustomizeWithExtraOperatorDeployment(projectName string) string {
	return createKustomizeWithFullDeploymentConfig(projectName) + `---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ` + projectName + `-some-operator
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      app: some-operator
  template:
    metadata:
      labels:
        app: some-operator
    spec:
      containers:
      - name: worker
        image: worker:latest
        args:
        - --metrics-bind-address=:8443
        - --health-probe-bind-address=:8081
        - --webhook-port=9443
        ports:
        - containerPort: 8081
          name: health
        - containerPort: 9443
          name: webhook-server
        livenessProbe:
          httpGet:
            path: /healthz
            port: 8081
`
}

// createKustomizeWithExtraServiceAccount adds a ServiceAccount, named with the kustomize prefix, that the extra
// operator Deployment runs as and that a RoleBinding grants a Role to.
func createKustomizeWithExtraServiceAccount(projectName string) string {
	extraDeploymentContainers := "      containers:\n      - name: worker\n"
	base := createKustomizeWithExtraOperatorDeployment(projectName)
	Expect(base).To(ContainSubstring(extraDeploymentContainers))
	base = strings.Replace(base, extraDeploymentContainers,
		"      serviceAccountName: "+projectName+"-worker-sa\n"+extraDeploymentContainers, 1)
	return base + `---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: ` + projectName + `-worker-sa
  namespace: ` + projectName + `-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: ` + projectName + `-worker-role
  namespace: ` + projectName + `-system
rules:
- apiGroups:
  - ""
  resources:
  - configmaps
  verbs:
  - get
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: ` + projectName + `-worker-rolebinding
  namespace: ` + projectName + `-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: ` + projectName + `-worker-role
subjects:
- kind: ServiceAccount
  name: ` + projectName + `-worker-sa
  namespace: ` + projectName + `-system
`
}

func createKustomizeWithSidecarBeforeManager(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      annotations:
        kubectl.kubernetes.io/default-container: manager
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: sidecar
        image: sidecar:v1
        args:
        - --sidecar-flag
        env:
        - name: SIDECAR_MODE
          value: "active"
        resources:
          limits:
            cpu: 100m
            memory: 32Mi
        securityContext:
          runAsNonRoot: true
      - name: manager
        image: controller:latest
        args:
        - --leader-elect
        - --metrics-bind-address=:8443
        - --health-probe-bind-address=:8081
        env:
        - name: MANAGER_ENV
          value: "production"
        resources:
          limits:
            cpu: 500m
            memory: 128Mi
          requests:
            cpu: 10m
            memory: 64Mi
        securityContext:
          allowPrivilegeEscalation: false
          capabilities:
            drop:
            - ALL
        volumeMounts:
        - name: webhook-certs
          mountPath: /tmp/k8s-webhook-server/serving-certs
          readOnly: true
        - name: app-config
          mountPath: /etc/config
      volumes:
      - name: webhook-certs
        secret:
          secretName: webhook-server-cert
      - name: app-config
        configMap:
          name: my-config
      serviceAccountName: ` + projectName + `-controller-manager
`
}

// createKustomizeWithSidecarBeforeManagerAndMetricsService represents a sidecar-first Pod whose
// manager has no args field. The fixture verifies that manager-specific defaults do not leak into
// the sidecar when the templater has to add the manager args block.
func createKustomizeWithSidecarBeforeManagerAndMetricsService(projectName string) string {
	kustomizeYAML := strings.Replace(
		createKustomizeWithSidecarBeforeManager(projectName),
		`        args:
        - --leader-elect
        - --metrics-bind-address=:8443
        - --health-probe-bind-address=:8081
`,
		"",
		1,
	)
	kustomizeYAML = strings.Replace(
		kustomizeYAML,
		`        image: sidecar:v1
        env:`,
		`        image: sidecar:v1
        args:
        - --sidecar-flag
        env:`,
		1,
	)

	return kustomizeYAML + `---
apiVersion: v1
kind: Service
metadata:
  name: ` + projectName + `-controller-manager-metrics-service
  namespace: ` + projectName + `-system
spec:
  ports:
  - name: https
    port: 7443
    protocol: TCP
    targetPort: 7443
  selector:
    control-plane: controller-manager
`
}

func createKustomizeWithCustomVolumesOnly(projectName string) string {
	return `---
apiVersion: v1
kind: Namespace
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - name: manager
        image: controller:latest
        volumeMounts:
        - name: app-config
          mountPath: /etc/config
        - name: app-secret
          mountPath: /etc/secret
          readOnly: true
      volumes:
      - name: app-config
        configMap:
          name: my-config
      - name: app-secret
        secret:
          secretName: my-secret
      serviceAccountName: ` + projectName + `-controller-manager
`
}

// createKustomizeWithServiceMonitor extends createBasicKustomizeOutput with a ServiceMonitor
// resource that carries the labels kustomize typically emits, so the kustomize-derived
// (rather than the static fallback) ServiceMonitor template is scaffolded.
func createKustomizeWithServiceMonitor(projectName string) string {
	return createBasicKustomizeOutput(projectName) + `---
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: ` + projectName + `
    control-plane: controller-manager
  name: ` + projectName + `-controller-manager-metrics-monitor
spec:
  endpoints:
  - path: /metrics
    port: http
    scheme: http
  selector:
    matchLabels:
      app.kubernetes.io/name: ` + projectName + `
      control-plane: controller-manager
`
}

// createKustomizeWithServiceMonitorAnnotations gives the ServiceMonitor pre-existing annotations,
// as kustomize commonAnnotations would. Kustomize sorts metadata keys alphabetically, so
// annotations lands before labels: the ordering that must merge into the existing annotations
// block rather than emit a duplicate key.
func createKustomizeWithServiceMonitorAnnotations(projectName string) string {
	return strings.Replace(
		createKustomizeWithServiceMonitor(projectName),
		`kind: ServiceMonitor
metadata:
  labels:`,
		`kind: ServiceMonitor
metadata:
  annotations:
    example.com/existing-annotation: preserved-value
  labels:`,
		1,
	)
}

// createKustomizeWithMetrics returns a project serving metrics with the given manager args:
// the metrics Service, the metrics RBAC and an HTTPS ServiceMonitor. With cert-manager the
// manager serves the metrics with a Certificate.
func createKustomizeWithMetrics(projectName string, withCertManager bool, managerArgs ...string) string {
	args, mounts, volumes, certificate := "", "", "", ""
	if withCertManager {
		managerArgs = append(slices.Clone(managerArgs), "--metrics-cert-path=/tmp/k8s-metrics-server/metrics-certs")
		mounts = `        volumeMounts:
        - mountPath: /tmp/k8s-metrics-server/metrics-certs
          name: metrics-certs
          readOnly: true
`
		volumes = `      volumes:
      - name: metrics-certs
        secret:
          secretName: metrics-server-cert
`
		certificate = `---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: ` + projectName + `-selfsigned-issuer
  namespace: ` + projectName + `-system
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: ` + projectName + `-metrics-certs
  namespace: ` + projectName + `-system
spec:
  dnsNames:
  - ` + projectName + `-controller-manager-metrics-service.` + projectName + `-system.svc
  issuerRef:
    kind: Issuer
    name: ` + projectName + `-selfsigned-issuer
  secretName: metrics-server-cert
`
	}
	for _, arg := range managerArgs {
		args += "        - " + arg + "\n"
	}

	return `---
apiVersion: v1
kind: Namespace
metadata:
  name: ` + projectName + `-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
    spec:
      containers:
      - args:
` + args + `        image: controller:latest
        name: manager
` + mounts + volumes + `---
apiVersion: v1
kind: Service
metadata:
  name: ` + projectName + `-controller-manager-metrics-service
  namespace: ` + projectName + `-system
spec:
  ports:
  - name: https
    port: 8443
    protocol: TCP
    targetPort: 8443
  selector:
    control-plane: controller-manager
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: ` + projectName + `-metrics-auth-role
rules:
- apiGroups:
  - authentication.k8s.io
  resources:
  - tokenreviews
  verbs:
  - create
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: ` + projectName + `-metrics-reader
rules:
- nonResourceURLs:
  - /metrics
  verbs:
  - get
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: ` + projectName + `-metrics-auth-rolebinding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: ` + projectName + `-metrics-auth-role
subjects:
- kind: ServiceAccount
  name: ` + projectName + `-controller-manager
  namespace: ` + projectName + `-system
` + certificate + `---
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: ` + projectName + `-controller-manager-metrics-monitor
  namespace: ` + projectName + `-system
spec:
  endpoints:
  - bearerTokenFile: /var/run/secrets/kubernetes.io/serviceaccount/token
    path: /metrics
    port: https
    scheme: https
    tlsConfig:
      insecureSkipVerify: true
  selector:
    matchLabels:
      control-plane: controller-manager
`
}

// createKustomizeWithExtraDeployment adds a worker Deployment next to the manager.
func createKustomizeWithExtraDeployment(projectName string) string {
	return createKustomizeWithCRDAndRBAC(projectName) + `---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ` + projectName + `-worker
  namespace: ` + projectName + `-system
spec:
  replicas: 1
  selector:
    matchLabels:
      app: worker
  template:
    metadata:
      labels:
        app: worker
    spec:
      containers:
      - name: worker
        image: worker:latest
`
}

// createKustomizeWithServiceAccountReferences adds a ConfigMap and a binding annotation that
// mention the manager ServiceAccount by name.
func createKustomizeWithServiceAccountReferences(projectName string) string {
	return strings.Replace(createKustomizeForServiceAccountRender(projectName), `kind: ClusterRoleBinding
metadata:
  labels:`, `kind: ClusterRoleBinding
metadata:
  annotations:
    example.com/policy: |
      subjects:
      - kind: ServiceAccount
        name: controller-manager
  labels:`, 1) + `---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ` + projectName + `-policy
  namespace: ` + projectName + `-system
data:
  serviceAccount: controller-manager
  policy.yaml: |
    subjects:
    - kind: ServiceAccount
      name: controller-manager
`
}

// existingAnnotation is the annotation the ServiceAccount and the ServiceMonitor have in config/.
const (
	existingAnnotation = "example.com/existing-annotation"
	preservedValue     = "preserved-value"
)

// annotationsIn decodes the annotations of the rendered resource doc. yaml.v3 fails on a key
// rendered twice, such as a second annotations block.
func annotationsIn(doc string) map[string]string {
	var rendered struct {
		Metadata struct {
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
	}
	ExpectWithOffset(1, yaml.Unmarshal([]byte(doc), &rendered)).To(Succeed(), "got:\n%s", doc)
	return rendered.Metadata.Annotations
}

// createKustomizeWithMetricsCertificate represents a project with the metrics certificate of
// cert-manager. serviceName is the name of the metrics Service. writtenName is the Service that the
// certificate and the ServiceMonitor name, or SERVICE_NAME for the placeholders that Kubebuilder
// scaffolds. monitorInConfig adds the ServiceMonitor with the TLS patch.
func createKustomizeWithMetricsCertificate(serviceName, writtenName string, monitorInConfig bool) string {
	host := writtenName + ".test-project-system"
	if writtenName == "SERVICE_NAME" {
		host = "SERVICE_NAME.SERVICE_NAMESPACE"
	}
	kustomizeYAML := `---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: test-project
    control-plane: controller-manager
  name: test-project-controller-manager
  namespace: test-project-system
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: test-project
      control-plane: controller-manager
  template:
    metadata:
      labels:
        app.kubernetes.io/name: test-project
        control-plane: controller-manager
    spec:
      containers:
      - args:
        - --metrics-bind-address=:8443
        - --metrics-cert-path=/tmp/k8s-metrics-server/metrics-certs
        image: controller:latest
        name: manager
        volumeMounts:
        - mountPath: /tmp/k8s-metrics-server/metrics-certs
          name: metrics-certs
          readOnly: true
      volumes:
      - name: metrics-certs
        secret:
          secretName: metrics-server-cert
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: test-project
    control-plane: controller-manager
  name: ` + serviceName + `
  namespace: test-project-system
spec:
  ports:
  - name: https
    port: 8443
    protocol: TCP
    targetPort: 8443
  selector:
    app.kubernetes.io/name: test-project
    control-plane: controller-manager
---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: test-project-selfsigned-issuer
  namespace: test-project-system
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: test-project-metrics-certs
  namespace: test-project-system
spec:
  dnsNames:
  - ` + host + `.svc
  - ` + host + `.svc.cluster.local
  issuerRef:
    kind: Issuer
    name: test-project-selfsigned-issuer
  secretName: metrics-server-cert
`
	if !monitorInConfig {
		return kustomizeYAML
	}
	return kustomizeYAML + `---
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: test-project
    control-plane: controller-manager
  name: test-project-controller-manager-metrics-monitor
  namespace: test-project-system
spec:
  endpoints:
  - bearerTokenFile: /var/run/secrets/kubernetes.io/serviceaccount/token
    path: /metrics
    port: https
    scheme: https
    tlsConfig:
      ca:
        secret:
          key: ca.crt
          name: metrics-server-cert
      cert:
        secret:
          key: tls.crt
          name: metrics-server-cert
      insecureSkipVerify: false
      keySecret:
        key: tls.key
        name: metrics-server-cert
      serverName: ` + host + `.svc
  selector:
    matchLabels:
      app.kubernetes.io/name: test-project
      control-plane: controller-manager
`
}
