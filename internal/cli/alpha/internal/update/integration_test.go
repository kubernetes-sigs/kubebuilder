//go:build integration && !skip_tests_requiring_downloads

/*
Copyright 2025 The Kubernetes Authors.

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

package update

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

const (
	fromVersion           = "v4.5.2"
	toVersion             = "v4.6.0"
	toVersionWithConflict = "v4.7.0"

	licenseFromVersion = "v4.13.0"
	licenseToVersion   = "v4.14.0"

	// Memcached operator + all plugins integration test (mirrors testdata generate.sh with-plugins)
	// Upgrade from a fixed past version to current (latest release when test runs).
	memcachedFromVersion = "v4.11.1"

	// Custom registry value added to Helm values.yaml; must be preserved after alpha update.
	memcachedHelmCustomRegistry = "myregistry.io/custom/controller"

	// Regex matching the commented Affinity block in deploy-image memcached controller (any whitespace).
	// Used with plugin util ReplaceRegexInFile so we can use backtick replacement string.
	memcachedAffinityCommentedRegex = `(?s)// TODO\(user\): Uncomment the following code to configure the nodeAffinity expression.*?//\s*\},`

	// Uncommented Affinity block (customization to be preserved by alpha update).
	memcachedAffinityUncommented = `// Node affinity for multi-arch (customization preserved by update)
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{{
									MatchExpressions: []corev1.NodeSelectorRequirement{
										{Key: "kubernetes.io/arch", Operator: "In", Values: []string{"amd64", "arm64", "ppc64le", "s390x"}},
										{Key: "kubernetes.io/os", Operator: "In", Values: []string{"linux"}},
									},
								}},
							},
						},
					},`

	controllerImplementation = `// Fetch the TestOperator instance
	testOperator := &webappv1.TestOperator{}
	err := r.Get(ctx, req.NamespacedName, testOperator)
	if err != nil {
		if errors.IsNotFound(err) {
			log.Info("testOperator resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		log.Error(err, "Failed to get testOperator")
		return ctrl.Result{}, err
	}

	log.Info("testOperator reconciled")`

	customField = `// +kubebuilder:validation:Minimum=0
// +kubebuilder:validation:Maximum=3
// +kubebuilder:default=1
Size int32 ` + "`json:\"size,omitempty\"`" + `
`
)

var _ = Describe("kubebuilder", Label("requires-downloads"), func() {
	var kbc *utils.TestContext

	BeforeEach(func() {
		var err error
		kbc, err = utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
		Expect(err).NotTo(HaveOccurred())
		// These tests only need an empty project. Leave tools on the host's PATH alone.
		kbc.Dir = GinkgoT().TempDir()
	})

	Context("alpha update", func() {
		BeforeEach(func() {
			scaffoldTestOperator(kbc, fromVersion)
			Expect(kbc.Make("generate", "manifests")).To(Succeed())

			updateAPI(kbc.Dir)
			updateController(kbc.Dir)
			initializeGitRepo(kbc.Dir)
		})

		It("should update project from v4.5.2 to v4.6.0 without conflicts", func() {
			By("running alpha update from v4.5.2 to v4.6.0")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", fromVersion,
				"--to-version", toVersion,
				"--from-branch", "main",
			)
			Expect(err).NotTo(HaveOccurred(), string(out))

			By("checking that custom code is preserved")
			validateCustomCodePreservation(kbc.Dir)

			By("checking that no conflict markers are present in the project files")
			Expect(hasConflictMarkers(kbc.Dir)).To(BeFalse())

			By("checking that go module is upgraded")
			validateCommonGoModule(kbc.Dir)

			By("checking that Makefile is updated")
			validateMakefileContent(kbc.Dir)

			By("checking temporary branches were cleaned up locally")
			outRefs, err := exec.Command("git", "-C", kbc.Dir, "for-each-ref",
				"--format=%(refname:short)", "refs/heads").CombinedOutput()
			Expect(err).NotTo(HaveOccurred(), string(outRefs))
			Expect(string(outRefs)).NotTo(ContainSubstring("tmp-ancestor"))
			Expect(string(outRefs)).NotTo(ContainSubstring("tmp-original"))
			Expect(string(outRefs)).NotTo(ContainSubstring("tmp-upgrade"))
			Expect(string(outRefs)).NotTo(ContainSubstring("tmp-merge"))
		})

		It("should update project from v4.5.2 to v4.7.0 with --force flag and create conflict markers", func() {
			By("modifying original Makefile to use CONTROLLER_TOOLS_VERSION v0.17.3")
			modifyMakefileControllerTools(kbc.Dir, "v0.17.3")

			By("running alpha update with --force (default behavior is squash)")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", fromVersion,
				"--to-version", toVersionWithConflict,
				"--from-branch", "main",
				"--force",
			)
			Expect(err).NotTo(HaveOccurred(), string(out))

			By("checking that custom code is preserved")
			validateCustomCodePreservation(kbc.Dir)

			By("checking that conflict markers are present in the project files")
			Expect(hasConflictMarkers(kbc.Dir)).To(BeTrue())

			By("checking that go module is upgraded to expected versions")
			validateCommonGoModule(kbc.Dir)

			By("checking that Makefile is updated and has conflict between old and new versions in Makefile")
			makefilePath := filepath.Join(kbc.Dir, "Makefile")
			content, err := os.ReadFile(makefilePath)
			Expect(err).NotTo(HaveOccurred(), "Failed to read Makefile after update")
			makefileStr := string(content)

			// Should update to the new version
			Expect(makefileStr).To(ContainSubstring(`GOLANGCI_LINT_VERSION ?= v2.1.6`))

			// The original project was scaffolded with v0.17.2 (from v4.5.2).
			// The user manually updated it to v0.17.3.
			// The target upgrade version (v4.7.0) introduces v0.18.0.
			//
			// Because both the user's version (v0.17.3) and the scaffold version (v0.18.0) differ,
			// we expect Git to insert conflict markers around this line in the Makefile:
			//
			// <<<<<<< HEAD
			// CONTROLLER_TOOLS_VERSION ?= v0.18.0
			// =======
			// CONTROLLER_TOOLS_VERSION ?= v0.17.3
			// >>>>>>> tmp-original-*
			Expect(makefileStr).To(ContainSubstring("<<<<<<<"),
				"Expected conflict marker <<<<<<< in Makefile")
			Expect(makefileStr).To(ContainSubstring("======="),
				"Expected conflict separator ======= in Makefile")
			Expect(makefileStr).To(ContainSubstring(">>>>>>>"),
				"Expected conflict marker >>>>>>> in Makefile")
			Expect(makefileStr).To(ContainSubstring("CONTROLLER_TOOLS_VERSION ?= v0.17.3"),
				"Expected original user version in conflict")
			Expect(makefileStr).To(ContainSubstring("CONTROLLER_TOOLS_VERSION ?= v0.18.0"),
				"Expected latest scaffold version in conflict")

			By("checking that the output branch (squashed) exists and is 1 commit ahead of main")
			prBranch := "kubebuilder-update-from-" + fromVersion + "-to-" + toVersionWithConflict

			git := func(args ...string) ([]byte, error) {
				cmd := exec.Command("git", args...)
				cmd.Dir = kbc.Dir
				return cmd.CombinedOutput()
			}

			By("checking that the squashed branch exists")
			_, err = git("rev-parse", "--verify", prBranch)
			Expect(err).NotTo(HaveOccurred())

			By("checking that exactly one squashed commit ahead of main")
			count, err := git("rev-list", "--count", prBranch, "^main")
			Expect(err).NotTo(HaveOccurred(), string(count))
			Expect(strings.TrimSpace(string(count))).To(Equal("1"))

			By("checking commit message of the squashed branch")
			msg, err := git("log", "-1", "--pretty=%B", prBranch)
			Expect(err).NotTo(HaveOccurred(), string(msg))
			expected := helpers.ConflictCommitMessage(fromVersion, toVersionWithConflict)
			Expect(string(msg)).To(ContainSubstring(expected))
		})

		It("should stop when updating the project from v4.5.2 to v4.7.0 without the flag force", func() {
			By("creating the same Makefile conflict as the --force case")
			modifyMakefileControllerTools(kbc.Dir, "v0.17.3")

			By("running alpha update without --force flag")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", fromVersion,
				"--to-version", toVersionWithConflict,
				"--from-branch", "main",
			)
			Expect(err).To(HaveOccurred())
			Expect(string(out)).To(ContainSubstring("merge stopped due to conflicts"))

			By("validating that merge stopped with conflicts requiring manual resolution")
			validateConflictState(kbc.Dir)

			By("checking that custom code is preserved")
			validateCustomCodePreservation(kbc.Dir)

			By("checking that go module is upgraded")
			validateCommonGoModule(kbc.Dir)
		})

		It("should preserve specified paths from base when squashing (e.g., .github/workflows)", func() {
			By("adding a workflow on main branch that should be preserved")
			wfDir := filepath.Join(kbc.Dir, ".github", "workflows")
			Expect(os.MkdirAll(wfDir, 0o755)).To(Succeed())
			wf := filepath.Join(wfDir, "ci.yml")
			Expect(os.WriteFile(wf, []byte("name: KEEP_ME\n"), 0o644)).To(Succeed())

			git := func(args ...string) {
				c := exec.Command("git", args...)
				c.Dir = kbc.Dir
				o, e := c.CombinedOutput()
				Expect(e).NotTo(HaveOccurred(), string(o))
			}
			git("add", ".github/workflows/ci.yml")
			git("commit", "-m", "add ci workflow")

			By("running update (default squash) with --restore-path")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", fromVersion,
				"--to-version", toVersion,
				"--from-branch", "main",
				"--restore-path", ".github/workflows",
			)
			Expect(err).NotTo(HaveOccurred(), string(out))

			By("workflow content is preserved on output branch")
			data, err := os.ReadFile(wf)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring("KEEP_ME"))
		})

		It("should succeed with no action when from-version and to-version are the same", func() {
			output, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", fromVersion,
				"--to-version", fromVersion,
				"--from-branch", "main")
			Expect(err).NotTo(HaveOccurred())
			Expect(string(output)).To(ContainSubstring("already uses the specified version"))
			Expect(string(output)).To(ContainSubstring("No action taken"))
		})
	})

	Context("alpha update with the project license header", func() {
		BeforeEach(func() {
			scaffoldTestOperator(kbc, licenseFromVersion)
			initializeGitRepo(kbc.Dir)
		})

		It("should keep the license header of the project", func() {
			By("running alpha update from v4.13.0 to v4.14.0")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", licenseFromVersion,
				"--to-version", licenseToVersion,
				"--from-branch", "main")
			Expect(err).NotTo(HaveOccurred(), string(out))
			Expect(string(out)).NotTo(ContainSubstring("unable to find boilerplate file"))

			By("checking that the license header is kept")
			expectFileExists(kbc.Dir, filepath.Join("hack", "boilerplate.go.txt"))
			for _, file := range []string{
				filepath.Join("cmd", "main.go"),
				filepath.Join("api", "v1", "testoperator_types.go"),
				filepath.Join("internal", "controller", "testoperator_controller.go"),
			} {
				content, readErr := os.ReadFile(filepath.Join(kbc.Dir, file))
				Expect(readErr).NotTo(HaveOccurred())
				Expect(string(content)).To(ContainSubstring("Licensed under the Apache License"), file)
			}
		})
	})

	// TODO: remove when Kubebuilder 5.x is released if pre-v4.14 upgrades are no longer supported.
	It("should upgrade a migrated controller from v4.13.1 to the latest release", func() {
		const controllerFromVersion = "v4.13.1"
		const testFile = "internal/controller/testoperator_controller_test.go"
		const customization = `logf.FromContext(ctx).Info("Reconciling TestOperator")`
		project := filepath.Join(kbc.Dir, "PROJECT")
		controller := filepath.Join(kbc.Dir, "internal", "controller", "testoperator_controller.go")
		gitFile := func(ref, path string) []byte {
			GinkgoHelper()
			content, err := exec.Command("git", "-C", kbc.Dir, "show", ref+":"+path).Output()
			Expect(err).NotTo(HaveOccurred(), "expected %s in %s", path, ref)
			return content
		}

		By("creating a v4.13.1 project with a default controller and a custom reconciliation")
		scaffoldTestOperator(kbc, controllerFromVersion)
		Expect(os.ReadFile(project)).To(ContainSubstring("controller: true"))
		Expect(util.ReplaceInFile(controller, "// TODO(user): your logic here", customization)).To(Succeed())
		original, err := os.ReadFile(controller)
		Expect(err).NotTo(HaveOccurred())
		Expect(original).To(ContainSubstring(customization))

		By("saving the legacy controller with the current CLI before upgrading")
		Expect(kbc.Edit("--license=apache2")).To(Succeed())
		saved, err := os.ReadFile(project)
		Expect(err).NotTo(HaveOccurred())
		Expect(saved).To(ContainSubstring("cliVersion: 4.13.1"))
		Expect(saved).To(ContainSubstring("name: testoperator"))
		Expect(saved).NotTo(ContainSubstring("controller: true"))
		Expect(os.ReadFile(controller)).To(Equal(original))
		initializeGitRepo(kbc.Dir)

		By("upgrading to the latest release and keeping the generated scaffolds for comparison")
		out, err := kbc.RunKubebuilder("alpha", "update",
			"--from-version", controllerFromVersion, "--from-branch", "main", "--show-commits")
		Expect(err).NotTo(HaveOccurred(), string(out))

		By("checking that both generators produced the test and the merge kept the upgraded copy")
		// The first parent is the upgrade scaffold. Its parent is the v4.13.1 scaffold.
		Expect(gitFile("HEAD~2", testFile)).NotTo(BeEmpty())
		Expect(gitFile("HEAD~2", "PROJECT")).To(Equal(saved))
		Expect(os.ReadFile(filepath.Join(kbc.Dir, testFile))).To(Equal(gitFile("HEAD~1", testFile)))

		By("checking that the merge preserved the customization and left main unchanged")
		Expect(os.ReadFile(controller)).To(ContainSubstring(customization))
		upgraded := gitFile("HEAD~1", "PROJECT")
		Expect(upgraded).To(ContainSubstring("name: testoperator"))
		Expect(upgraded).NotTo(ContainSubstring("cliVersion: 4.13.1"))
		Expect(os.ReadFile(project)).To(Equal(upgraded))
		Expect(gitFile("main", "PROJECT")).To(Equal(saved))

		By("compiling the upgraded controller and its tests without starting envtest")
		out, err = kbc.Run(exec.Command("go", "test", "-run", "^$", "./internal/controller"))
		Expect(err).NotTo(HaveOccurred(), string(out))
	})

	Context("alpha update with memcached operator and all plugins (Grafana, Helm, deploy-image)", func() {
		BeforeEach(func() {
			release := releaseContext(kbc, memcachedFromVersion)

			By("initializing project (go/v4) as in generate.sh with-plugins")
			Expect(release.Init("--domain", "testproject.org", "--repo",
				"github.com/example/memcached-operator", "--plugins=go/v4")).To(Succeed())
			// Note: v4.11.1 does not support --namespaced on init/edit; we scaffold without it for compatibility

			By("creating Memcached API with deploy-image plugin (same args as generate.sh)")
			Expect(release.CreateAPI(
				"--group", "example.com", "--version", "v1alpha1", "--kind", "Memcached",
				"--image=memcached:1.6.26-alpine3.19",
				"--image-container-command=memcached,--memory-limit=64,-o,modern,-v",
				"--image-container-port=11211", "--run-as-user=1001",
				"--plugins=deploy-image/v1-alpha", "--make=false")).To(Succeed())

			By("creating webhook for Memcached (programmatic-validation)")
			Expect(release.CreateWebhook(
				"--group", "example.com", "--version", "v1alpha1", "--kind", "Memcached",
				"--programmatic-validation", "--make=false")).To(Succeed())

			By("adding custom implementation to Memcached controller (uncomment Affinity block)")
			memcachedControllerPath := filepath.Join(kbc.Dir, "internal", "controller", "memcached_controller.go")
			Expect(util.ReplaceRegexInFile(memcachedControllerPath, memcachedAffinityCommentedRegex, memcachedAffinityUncommented)).
				To(Succeed(), "failed to uncomment Affinity in memcached_controller.go")

			By("creating Busybox API with deploy-image plugin")
			Expect(release.CreateAPI(
				"--group", "example.com", "--version", "v1alpha1", "--kind", "Busybox",
				"--image=busybox:1.36.1", "--plugins=deploy-image/v1-alpha", "--make=false")).To(Succeed())

			By("creating Wordpress v1 and v2 with conversion webhook")
			Expect(release.CreateAPI("--group", "example.com", "--version", "v1", "--kind", "Wordpress",
				"--controller", "--resource", "--make=false")).To(Succeed())
			Expect(release.CreateAPI("--group", "example.com", "--version", "v2", "--kind", "Wordpress",
				"--controller=false", "--resource", "--make=false")).To(Succeed())
			Expect(release.CreateWebhook("--group", "example.com", "--version", "v1", "--kind", "Wordpress",
				"--conversion", "--make=false", "--spoke", "v2")).To(Succeed())

			By("editing project with Grafana plugin")
			Expect(release.Edit("--plugins=grafana.kubebuilder.io/v1-alpha")).To(Succeed())

			By("running make all")
			Expect(kbc.Make("all")).To(Succeed())

			By("editing project with Helm plugin")
			Expect(release.Edit("--plugins=helm.kubebuilder.io/v2-alpha")).To(Succeed())

			By("customizing Helm chart values (custom registry to be preserved after update)")
			valuesPath := filepath.Join(kbc.Dir, "dist", "chart", "values.yaml")
			Expect(util.ReplaceInFile(valuesPath, "repository: controller", "repository: "+memcachedHelmCustomRegistry)).
				To(Succeed(), "failed to set custom registry in dist/chart/values.yaml")

			By("editing project with Auto Update plugin")
			Expect(release.Edit("--plugins=autoupdate.kubebuilder.io/v1-alpha")).To(Succeed())

			By("running go mod tidy")
			Expect(kbc.Tidy()).To(Succeed())

			By("initializing git and committing")
			initializeGitRepo(kbc.Dir)
		})

		It("should update from v4.11.1 to current (latest) and regenerate Helm, Grafana, and deploy-image scaffolds", func() {
			By("running alpha update from " + memcachedFromVersion + " to the latest release with --force")
			out, err := kbc.RunKubebuilder("alpha", "update",
				"--from-version", memcachedFromVersion,
				"--from-branch", "main",
				"--force",
			)
			Expect(err).NotTo(HaveOccurred(), string(out))

			// With --force, update completes even with conflicts; result is on the output branch (squashed).
			projectDir := kbc.Dir

			By("checking that no unexpected conflict markers remain in key plugin outputs")
			// v4.11.1 regenerated the chart before the Deploy Image resources. Git sees
			// their CRDs, RBAC and environment variables as user edits. The registry
			// and affinity edits can also overlap with newer templates.
			checkPluginConflicts(projectDir, "dist/chart",
				"templates/crd/busyboxes.example.com.testproject.org.yaml",
				"templates/crd/memcacheds.example.com.testproject.org.yaml",
				"templates/manager/manager.yaml", "templates/rbac/manager-role.yaml", "values.yaml")
			checkPluginConflicts(projectDir, "grafana")
			checkPluginConflicts(projectDir, "api/v1alpha1")
			checkPluginConflicts(projectDir, "internal/controller", "memcached_controller.go")
			checkPluginConflicts(projectDir, "config/samples")
			checkPluginConflicts(projectDir, "config/rbac")
			if hasConflictMarkers(projectDir) {
				Expect(string(out)).To(ContainSubstring("Merge completed with conflicts"))
			}

			By("asserting Helm chart was properly regenerated (deploy-image resources included)")
			expectFileExists(projectDir, "dist/chart/Chart.yaml")
			expectFileExists(projectDir, "dist/chart/values.yaml")
			expectFileExists(projectDir, "dist/chart/templates/crd/memcacheds.example.com.testproject.org.yaml")
			expectFileExists(projectDir, "dist/chart/templates/crd/busyboxes.example.com.testproject.org.yaml")
			expectFileExists(projectDir, "dist/chart/templates/crd/wordpresses.example.com.testproject.org.yaml")
			expectFileExists(projectDir, "dist/chart/templates/rbac/memcached-admin-role.yaml")
			expectFileExists(projectDir, "dist/chart/templates/rbac/busybox-admin-role.yaml")

			By("asserting custom Helm values (registry) were preserved after regeneration")
			valuesContent, err := os.ReadFile(filepath.Join(projectDir, "dist/chart/values.yaml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(valuesContent)).To(ContainSubstring(memcachedHelmCustomRegistry),
				"custom registry in values.yaml must be preserved by alpha update")

			By("asserting Grafana dashboards were properly regenerated")
			expectFileExists(projectDir, "grafana/controller-runtime-metrics.json")
			expectFileExists(projectDir, "grafana/controller-resources-metrics.json")

			By("asserting deploy-image scaffolds (Memcached, Busybox) were properly regenerated")
			expectFileExists(projectDir, "api/v1alpha1/memcached_types.go")
			expectFileExists(projectDir, "api/v1alpha1/busybox_types.go")
			expectFileExists(projectDir, "internal/controller/memcached_controller.go")
			expectFileExists(projectDir, "internal/controller/busybox_controller.go")
			expectFileExists(projectDir, "config/samples/example.com_v1alpha1_memcached.yaml")
			expectFileExists(projectDir, "config/samples/example.com_v1alpha1_busybox.yaml")
			expectFileExists(projectDir, "config/rbac/memcached_admin_role.yaml")
			expectFileExists(projectDir, "config/rbac/busybox_admin_role.yaml")

			By("asserting custom Memcached controller implementation (uncommented Affinity) was preserved")
			controller := filepath.Join(projectDir, "internal/controller/memcached_controller.go")
			memcachedControllerContent, err := os.ReadFile(controller)
			Expect(err).NotTo(HaveOccurred(), "failed to read memcached_controller.go")
			memcachedControllerStr := string(memcachedControllerContent)
			Expect(memcachedControllerStr).To(ContainSubstring(memcachedAffinityUncommented),
				"uncommented Affinity in memcached controller must be preserved by alpha update")
			Expect(memcachedControllerStr).To(ContainSubstring("NodeAffinity: &corev1.NodeAffinity{"))
			Expect(memcachedControllerStr).To(ContainSubstring(`Key: "kubernetes.io/arch"`),
				"node affinity MatchExpressions must be preserved")
		})
	})
})

func modifyMakefileControllerTools(projectDir, newVersion string) {
	makefilePath := filepath.Join(projectDir, "Makefile")
	oldLine := "CONTROLLER_TOOLS_VERSION ?= v0.17.2"
	newLine := fmt.Sprintf("CONTROLLER_TOOLS_VERSION ?= %s", newVersion)

	By("replacing the controller-tools version in the Makefile")
	Expect(util.ReplaceInFile(makefilePath, oldLine, newLine)).
		To(Succeed(), "Failed to update CONTROLLER_TOOLS_VERSION in Makefile")

	By("committing the Makefile change to simulate user customization")
	cmds := [][]string{
		{"git", "add", "Makefile"},
		{"git", "commit", "-m", fmt.Sprintf("User modified CONTROLLER_TOOLS_VERSION to %s", newVersion)},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = projectDir
		output, err := cmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), fmt.Sprintf("Git command failed: %s", output))
	}
}

func validateMakefileContent(projectDir string) {
	makefilePath := filepath.Join(projectDir, "Makefile")
	content, err := os.ReadFile(makefilePath)
	Expect(err).NotTo(HaveOccurred(), "Failed to read Makefile")

	makefile := string(content)

	Expect(makefile).To(ContainSubstring(`CONTROLLER_TOOLS_VERSION ?= v0.18.0`))
	Expect(makefile).To(ContainSubstring(`GOLANGCI_LINT_VERSION ?= v2.1.0`))

	Expect(makefile).To(ContainSubstring(`.PHONY: test-e2e`))
	Expect(makefile).To(ContainSubstring(`go test ./test/e2e/ -v -ginkgo.v`))

	Expect(makefile).To(ContainSubstring(`.PHONY: cleanup-test-e2e`))
	Expect(makefile).To(ContainSubstring(`delete cluster --name $(KIND_CLUSTER)`))
}

// 4.6.0 and 4.7.0 updates include common changes that should be validated
func validateCommonGoModule(projectDir string) {
	expectModuleVersion(projectDir, "github.com/onsi/ginkgo/v2", "v2.22.0")
	expectModuleVersion(projectDir, "github.com/onsi/gomega", "v1.36.1")
	expectModuleVersion(projectDir, "k8s.io/apimachinery", "v0.33.0")
	expectModuleVersion(projectDir, "k8s.io/client-go", "v0.33.0")
	expectModuleVersion(projectDir, "sigs.k8s.io/controller-runtime", "")
}

func releaseContext(kbc *utils.TestContext, version string) *utils.TestContext {
	GinkgoHelper()
	// Reuse a versioned test binary without replacing the CLI under test.
	release := *kbc
	if path, err := exec.LookPath(util.KubebuilderBinName + "-" + version); err == nil {
		release.BinaryName = path
		return &release
	}

	By("downloading Kubebuilder " + version)
	dir, err := helpers.DownloadReleaseVersionWith(version)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(os.RemoveAll, dir)

	release.BinaryName = filepath.Join(dir, util.KubebuilderBinName)
	return &release
}

func scaffoldTestOperator(kbc *utils.TestContext, version string) {
	GinkgoHelper()
	release := releaseContext(kbc, version)
	Expect(release.Init("--domain", "example.com", "--repo", "github.com/example/test-operator")).To(Succeed())
	Expect(release.CreateAPI("--group", "webapp", "--version", "v1",
		"--kind", "TestOperator", "--resource", "--controller")).To(Succeed())
}

func updateController(projectDir string) {
	controllerFile := filepath.Join(projectDir, "internal", "controller", "testoperator_controller.go")
	Expect(util.ReplaceInFile(controllerFile, "_ = logf.FromContext(ctx)", "log := logf.FromContext(ctx)")).To(Succeed())
	Expect(util.ReplaceInFile(controllerFile, "// TODO(user): your logic here", controllerImplementation)).To(Succeed())
}

func updateAPI(projectDir string) {
	typesFile := filepath.Join(projectDir, "api", "v1", "testoperator_types.go")
	err := util.ReplaceInFile(typesFile, "Foo string `json:\"foo,omitempty\"`", customField)
	Expect(err).NotTo(HaveOccurred(), "Failed to update testoperator_types.go")
}

func initializeGitRepo(projectDir string) {
	commands := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test User"},
		{"git", "add", "-A"},
		{"git", "commit", "-m", "Initial project with custom code"},
		{"git", "branch", "-M", "main"},
	}
	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = projectDir
		_, err := cmd.CombinedOutput()
		if err != nil && strings.Contains(err.Error(), "already exists") {
			Expect(exec.Command("git", "checkout", "main").Run()).To(Succeed())
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
	}
}

func validateCustomCodePreservation(projectDir string) {
	apiFile := filepath.Join(projectDir, "api", "v1", "testoperator_types.go")
	controllerFile := filepath.Join(projectDir, "internal", "controller", "testoperator_controller.go")

	apiContent, err := os.ReadFile(apiFile)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(apiContent)).To(ContainSubstring("Size int32 `json:\"size,omitempty\"`"))
	Expect(string(apiContent)).To(ContainSubstring("// +kubebuilder:validation:Minimum=0"))
	Expect(string(apiContent)).To(ContainSubstring("// +kubebuilder:validation:Maximum=3"))
	Expect(string(apiContent)).To(ContainSubstring("// +kubebuilder:default=1"))

	controllerContent, err := os.ReadFile(controllerFile)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(controllerContent)).To(ContainSubstring(controllerImplementation))
}

func hasConflictMarkers(projectDir string) bool {
	hasMarker := false

	err := filepath.Walk(projectDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		content, readErr := os.ReadFile(path)
		if readErr != nil || bytes.Contains(content, []byte{0}) {
			return nil // skip unreadable or binary files
		}

		if strings.Contains(string(content), "<<<<<<<") {
			hasMarker = true
			return fmt.Errorf("conflict marker found in %s", path) // short-circuit early
		}
		return nil
	})

	if err != nil && hasMarker {
		return true
	}
	return hasMarker
}

func validateConflictState(projectDir string) {
	By("validating merge stopped with conflicts requiring manual resolution")

	// 1. Check file contents for conflict markers
	Expect(hasConflictMarkers(projectDir)).To(BeTrue())

	// 2. Check Git status for conflict-tracked files (UU = both modified)
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = projectDir
	output, err := cmd.CombinedOutput()
	Expect(err).NotTo(HaveOccurred())

	lines := strings.Split(string(output), "\n")
	conflictFound := false
	for _, line := range lines {
		if strings.HasPrefix(line, "UU ") || strings.HasPrefix(line, "AA ") {
			conflictFound = true
			break
		}
	}
	Expect(conflictFound).To(BeTrue(), "Expected Git to report conflict state in files")
}

func expectModuleVersion(projectDir, module, version string) {
	goModPath := filepath.Join(projectDir, "go.mod")
	content, err := os.ReadFile(goModPath)
	Expect(err).NotTo(HaveOccurred(), "Failed to read go.mod")

	expected := fmt.Sprintf("%s %s", module, version)
	Expect(string(content)).To(ContainSubstring(expected),
		fmt.Sprintf("Expected to find: %s", expected))
}

// expectFileExists asserts that the given path under projectDir exists (file or dir).
func expectFileExists(projectDir, relPath string) {
	p := filepath.Join(projectDir, relPath)
	_, err := os.Stat(p)
	Expect(err).NotTo(HaveOccurred(), "expected file or dir to exist: %s", p)
}

// A forced update must keep both sides of any known conflict and leave other files clean.
func checkPluginConflicts(projectDir, dir string, allowed ...string) {
	GinkgoHelper()
	root := filepath.Join(projectDir, dir)
	Expect(filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		Expect(err).NotTo(HaveOccurred())
		if info.IsDir() {
			return nil
		}
		content, readErr := os.ReadFile(path)
		Expect(readErr).NotTo(HaveOccurred())
		if !bytes.Contains(content, []byte("<<<<<<<")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		Expect(err).NotTo(HaveOccurred())
		Expect(allowed).To(ContainElement(filepath.ToSlash(rel)), "unexpected conflict in %s", path)
		Expect(string(content)).To(MatchRegexp("(?s)<<<<<<< HEAD\n.+\n=======\n.+\n>>>>>>> tmp-original-"), path)
		return nil
	})).To(Succeed())
}
