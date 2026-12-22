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

package scaffolds

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

var _ = Describe("Init Scaffolding Integration Test", func() {
	var kbc *utils.TestContext

	BeforeEach(func() {
		var err error
		kbc, err = utils.NewTestContext(pluginutil.KubebuilderBinName, "GO111MODULE=on",
			"KUBECONFIG="+filepath.Join(GinkgoT().TempDir(), "missing-kubeconfig"))
		Expect(err).NotTo(HaveOccurred())
		Expect(kbc.Prepare()).To(Succeed())
	})

	AfterEach(func() {
		kbc.Destroy()
	})

	Context("local controller execution", func() {
		BeforeEach(func() {
			By("initializing a project")
			Expect(kbc.Init(
				"--plugins", "go/v4",
				"--domain", kbc.Domain,
				"--repo", "test.io/runargs",
			)).To(Succeed())
		})

		DescribeTable("should forward RUN_ARGS to the controller command",
			func(runArguments string) {
				By("dry-running the run target without generation and formatting prerequisites")
				command := exec.Command("make", "--no-print-directory", "-n", "run", "RUN_ARGS="+runArguments,
					"-o", "manifests", "-o", "generate", "-o", "fmt", "-o", "vet")
				output, err := kbc.Run(command)
				Expect(err).NotTo(HaveOccurred())
				expectedArguments := append([]string{"go", "run", "./cmd/main.go"}, strings.Fields(runArguments)...)
				Expect(strings.Fields(string(output))).To(Equal(expectedArguments))
			},
			Entry("without arguments", ""),
			Entry("with the webhook server disabled", "--webhook-port=-1"),
			Entry("with multiple arguments", "--webhook-port=-1 --metrics-bind-address=0"),
		)

		It("should pass RUN_ARGS to the generated program", func() {
			By("running the controller help command without generation and formatting prerequisites")
			command := exec.Command("make", "--no-print-directory", "run", "RUN_ARGS=--help",
				"-o", "manifests", "-o", "generate", "-o", "fmt", "-o", "vet")
			output, err := kbc.Run(command)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(output)).To(ContainSubstring("-webhook-port int"))
			Expect(string(output)).To(ContainSubstring("Set -1 to disable the webhook server"))
		})
	})

	Context("golangci-lint target", func() {
		// fakeGolangciLint stands in for golangci-lint so the specs need no network. It logs each
		// call and, for "custom", copies itself to the requested name like the real command does.
		// When $FAKE_LINT_LOG.fail exists, "custom" fails before it writes anything, like a real
		// build that fails.
		const fakeGolangciLint = `#!/bin/sh
echo "$(basename "$0") $*" >> "$FAKE_LINT_LOG"
if [ "$1" = custom ]; then
  while [ $# -gt 0 ]; do
    case "$1" in
      --destination) dest="$2"; shift ;;
      --name) name="$2"; shift ;;
    esac
    shift
  done
  if [ -f "$FAKE_LINT_LOG.fail" ]; then
    exit 1
  fi
  cp "$0" "$dest/$name"
fi
`
		const fakeVersion = "v0.0.0-fake"
		var callsLog, binDir string

		makeTargetWith := func(target, version string) string {
			command := exec.Command("make", "--no-print-directory", target, "GOLANGCI_LINT_VERSION="+version)
			output, err := kbc.Run(command)
			Expect(string(output)).NotTo(ContainSubstring("Downloading"))
			Expect(err).NotTo(HaveOccurred())
			return string(output)
		}
		makeTarget := func(target string) string { return makeTargetWith(target, fakeVersion) }

		calls := func() []string {
			content, err := os.ReadFile(callsLog)
			Expect(err).NotTo(HaveOccurred())
			return strings.Split(strings.TrimSpace(string(content)), "\n")
		}

		// customBuild matches the call that builds the custom binary for version and returns the
		// name it builds.
		customBuild := func(call, version string) string {
			Expect(call).To(MatchRegexp(`^golangci-lint custom --version ` + version +
				` --destination \S+ --name golangci-lint-custom-` + version + `$`))
			return strings.Fields(call)[7]
		}

		// installFake puts the fake at bin/golangci-lint-<version> and points bin/golangci-lint at
		// it, as go-install-tool leaves them after installing that version.
		installFake := func(version string) {
			versioned := filepath.Join(binDir, "golangci-lint-"+version)
			Expect(os.WriteFile(versioned, []byte(fakeGolangciLint), 0o755)).To(Succeed())
			// As after a real install, the binary is older than the bin directory.
			past := time.Now().Add(-time.Hour)
			Expect(os.Chtimes(versioned, past, past)).To(Succeed())
			link := filepath.Join(binDir, "golangci-lint")
			Expect(os.RemoveAll(link)).To(Succeed())
			Expect(os.Symlink(versioned, link)).To(Succeed())
		}

		BeforeEach(func() {
			By("initializing a project")
			Expect(kbc.Init(
				"--plugins", "go/v4",
				"--domain", kbc.Domain,
				"--repo", "test.io/lint",
			)).To(Succeed())

			By("placing a fake golangci-lint where go-install-tool looks for it")
			dir, err := filepath.EvalSymlinks(kbc.Dir)
			Expect(err).NotTo(HaveOccurred())
			binDir = filepath.Join(dir, "bin")
			Expect(os.MkdirAll(binDir, 0o755)).To(Succeed())
			installFake(fakeVersion)

			callsLog = filepath.Join(GinkgoT().TempDir(), "calls.log")
			kbc.Env = append(kbc.Env, "FAKE_LINT_LOG="+callsLog, "GOPROXY=off")
		})

		It("should build the custom binary once and again only when .custom-gcl.yml changes", func() {
			By("running lint for the first time")
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))

			By("running lint and lint-config again without reinstalling or rebuilding")
			Expect(makeTarget("lint")).NotTo(ContainSubstring("Building custom golangci-lint"))
			Expect(makeTarget("lint-config")).NotTo(ContainSubstring("Building custom golangci-lint"))
			got := calls()
			Expect(got).To(HaveLen(4))
			custom := customBuild(got[0], fakeVersion)
			Expect(got[1:]).To(Equal([]string{custom + " run", custom + " run", custom + " config verify"}))

			By("changing .custom-gcl.yml")
			// As when the file is edited later, the binary is older than the edit.
			past := time.Now().Add(-time.Hour)
			Expect(os.Chtimes(filepath.Join(binDir, custom), past, past)).To(Succeed())
			gcl := filepath.Join(kbc.Dir, ".custom-gcl.yml")
			content, err := os.ReadFile(gcl)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(gcl, append(content, "# changed\n"...), 0o644)).To(Succeed())
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))
			Expect(makeTarget("lint")).NotTo(ContainSubstring("Building custom golangci-lint"))
			got = calls()
			Expect(got).To(HaveLen(7))
			Expect(got[4:]).To(Equal([]string{got[0], custom + " run", custom + " run"}))
		})

		It("should build the custom binary for the version in GOLANGCI_LINT_VERSION", func() {
			By("running lint with the first version")
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))

			By("changing GOLANGCI_LINT_VERSION")
			const otherVersion = "v0.0.1-fake"
			installFake(otherVersion)
			Expect(makeTargetWith("lint", otherVersion)).To(ContainSubstring("Building custom golangci-lint with plugins..."))
			Expect(makeTargetWith("lint", otherVersion)).NotTo(ContainSubstring("Building custom golangci-lint"))
			got := calls()
			Expect(got).To(HaveLen(5))
			first := customBuild(got[0], fakeVersion)
			second := customBuild(got[2], otherVersion)
			Expect(got).To(Equal([]string{got[0], first + " run", got[2], second + " run", second + " run"}))
		})

		It("should build the custom binary again after a failed build", func() {
			By("failing the build")
			Expect(os.WriteFile(callsLog+".fail", nil, 0o644)).To(Succeed())
			command := exec.Command("make", "--no-print-directory", "lint", "GOLANGCI_LINT_VERSION="+fakeVersion)
			output, err := kbc.Run(command)
			Expect(err).To(HaveOccurred(), string(output))
			Expect(filepath.Glob(filepath.Join(binDir, "golangci-lint-custom*"))).To(BeEmpty())

			By("building it again on the next run")
			Expect(os.Remove(callsLog + ".fail")).To(Succeed())
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))
			got := calls()
			Expect(got).To(HaveLen(3))
			custom := customBuild(got[0], fakeVersion)
			Expect(got[1:]).To(Equal([]string{got[0], custom + " run"}))
		})

		It("should build the custom binary again for a local plugin once it is deleted", func() {
			By("using a plugin from a local directory")
			gcl := "version: v2.15.0\nplugins:\n  - module: example.com/localplugin\n    path: ./hack/localplugin\n"
			Expect(os.WriteFile(filepath.Join(kbc.Dir, ".custom-gcl.yml"), []byte(gcl), 0o644)).To(Succeed())
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))
			Expect(makeTarget("lint")).NotTo(ContainSubstring("Building custom golangci-lint"))

			By("deleting the custom binary, as the Makefile comment says")
			built, err := filepath.Glob(filepath.Join(binDir, "golangci-lint-custom-*"))
			Expect(err).NotTo(HaveOccurred())
			Expect(built).To(HaveLen(1))
			Expect(os.Remove(built[0])).To(Succeed())
			Expect(makeTarget("lint")).To(ContainSubstring("Building custom golangci-lint with plugins..."))
			got := calls()
			Expect(got).To(HaveLen(5))
			run := customBuild(got[0], fakeVersion) + " run"
			Expect(got).To(Equal([]string{got[0], run, run, got[0], run}))
		})

		It("should run the plain binary when there is no .custom-gcl.yml", func() {
			Expect(os.Remove(filepath.Join(kbc.Dir, ".custom-gcl.yml"))).To(Succeed())
			Expect(makeTarget("lint")).NotTo(ContainSubstring("Building custom golangci-lint"))
			Expect(makeTarget("lint")).NotTo(ContainSubstring("Building custom golangci-lint"))
			Expect(calls()).To(Equal([]string{"golangci-lint run", "golangci-lint run"}))
		})

		It("should not reinstall tools when the project directory is reached through a symlink", func() {
			symlinkDir := filepath.Join(GinkgoT().TempDir(), "project-link")
			Expect(os.Symlink(kbc.Dir, symlinkDir)).To(Succeed())

			command := exec.Command("make", "--no-print-directory", "golangci-lint", "GOLANGCI_LINT_VERSION="+fakeVersion)
			command.Dir = symlinkDir
			command.Env = append(os.Environ(), kbc.Env...)
			// Set PWD to the symlink path so bash's `pwd` inside LOCALBIN evaluates to the
			// logical path (matching an interactive `cd` through a symlink); without PWD the
			// bug does not reproduce.
			command.Env = append(command.Env, "PWD="+symlinkDir)
			output, err := command.CombinedOutput()
			Expect(err).NotTo(HaveOccurred(), string(output))
			Expect(string(output)).NotTo(ContainSubstring("Downloading"))
		})
	})

	Context("cluster-scoped init (default)", func() {
		It("should scaffold cluster-scoped configuration", func() {
			By("initializing a cluster-scoped project")
			err := kbc.Init(
				"--plugins", "go/v4",
				"--project-version", "3",
				"--domain", kbc.Domain,
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying PROJECT file does not have namespaced flag")
			projectFile := filepath.Join(kbc.Dir, "PROJECT")
			content, err := os.ReadFile(projectFile)
			Expect(err).NotTo(HaveOccurred())
			projectContent := string(content)
			// Check root level doesn't have namespaced: true
			beforeResources := strings.Split(projectContent, "resources:")[0]
			if strings.Contains(beforeResources, "namespaced:") {
				Expect(beforeResources).NotTo(ContainSubstring("namespaced: true"))
			}

			By("verifying RBAC is cluster-scoped")
			roleFile := filepath.Join(kbc.Dir, "config", "rbac", "role.yaml")
			content, err = os.ReadFile(roleFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("kind: ClusterRole"))

			roleBindingFile := filepath.Join(kbc.Dir, "config", "rbac", "role_binding.yaml")
			content, err = os.ReadFile(roleBindingFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("kind: ClusterRoleBinding"))

			By("verifying manager.yaml does NOT have WATCH_NAMESPACE")
			managerFile := filepath.Join(kbc.Dir, "config", "manager", "manager.yaml")
			content, err = os.ReadFile(managerFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).NotTo(ContainSubstring("WATCH_NAMESPACE"))

			By("verifying cmd/main.go does NOT have namespace helper functions")
			mainFile := filepath.Join(kbc.Dir, "cmd", "main.go")
			content, err = os.ReadFile(mainFile)
			Expect(err).NotTo(HaveOccurred())
			mainContent := string(content)
			Expect(mainContent).NotTo(ContainSubstring("func getWatchNamespace()"))
			Expect(mainContent).NotTo(ContainSubstring("func setupCacheNamespaces"))
		})
	})

	Context("namespace-scoped init (--namespaced)", func() {
		It("should scaffold namespace-scoped configuration", func() {
			By("initializing a namespace-scoped project")
			err := kbc.Init(
				"--plugins", "go/v4",
				"--project-version", "3",
				"--domain", kbc.Domain,
				"--namespaced",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying PROJECT file has namespaced: true")
			projectFile := filepath.Join(kbc.Dir, "PROJECT")
			content, err := os.ReadFile(projectFile)
			Expect(err).NotTo(HaveOccurred())
			projectContent := string(content)
			// Check root level has namespaced: true
			beforeResources := strings.Split(projectContent, "resources:")[0]
			Expect(beforeResources).To(ContainSubstring("namespaced: true"))

			By("verifying RBAC is namespace-scoped")
			roleFile := filepath.Join(kbc.Dir, "config", "rbac", "role.yaml")
			content, err = os.ReadFile(roleFile)
			Expect(err).NotTo(HaveOccurred())
			roleContent := string(content)
			Expect(roleContent).To(ContainSubstring("kind: Role"))
			Expect(roleContent).NotTo(ContainSubstring("kind: ClusterRole"))

			roleBindingFile := filepath.Join(kbc.Dir, "config", "rbac", "role_binding.yaml")
			content, err = os.ReadFile(roleBindingFile)
			Expect(err).NotTo(HaveOccurred())
			bindingContent := string(content)
			Expect(bindingContent).To(ContainSubstring("kind: RoleBinding"))
			Expect(bindingContent).NotTo(ContainSubstring("kind: ClusterRoleBinding"))

			By("verifying manager.yaml has WATCH_NAMESPACE environment variable")
			managerFile := filepath.Join(kbc.Dir, "config", "manager", "manager.yaml")
			content, err = os.ReadFile(managerFile)
			Expect(err).NotTo(HaveOccurred())
			managerContent := string(content)
			Expect(managerContent).To(ContainSubstring("- name: WATCH_NAMESPACE"))
			Expect(managerContent).To(ContainSubstring("fieldRef:"))
			Expect(managerContent).To(ContainSubstring("fieldPath: metadata.namespace"))

			By("verifying cmd/main.go has getWatchNamespace helper function")
			mainFile := filepath.Join(kbc.Dir, "cmd", "main.go")
			content, err = os.ReadFile(mainFile)
			Expect(err).NotTo(HaveOccurred())
			mainContent := string(content)
			Expect(mainContent).To(ContainSubstring("func getWatchNamespace()"))
			Expect(mainContent).To(ContainSubstring("WATCH_NAMESPACE"))

			By("verifying cmd/main.go has setupCacheNamespaces helper function")
			Expect(mainContent).To(ContainSubstring("func setupCacheNamespaces"))
			Expect(mainContent).To(ContainSubstring("DefaultNamespaces"))
			Expect(mainContent).To(ContainSubstring("cache.Config"))

			By("verifying cmd/main.go uses helper functions in main()")
			Expect(mainContent).To(ContainSubstring("watchNamespace, err := getWatchNamespace()"))
			Expect(mainContent).To(ContainSubstring("mgrOptions.Cache = setupCacheNamespaces(watchNamespace)"))

			By("creating an API to verify controller scaffolding")
			err = kbc.CreateAPI(
				"--group", kbc.Group,
				"--version", kbc.Version,
				"--kind", kbc.Kind,
				"--resource",
				"--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying controller has namespace parameter in RBAC markers")
			controllerFile := filepath.Join(kbc.Dir, "internal", "controller",
				strings.ToLower(kbc.Kind)+"_controller.go")
			content, err = os.ReadFile(controllerFile)
			Expect(err).NotTo(HaveOccurred())
			controllerContent := string(content)

			expectedNamespace := "e2e-" + kbc.TestSuffix + "-system"
			Expect(controllerContent).To(ContainSubstring("namespace="+expectedNamespace),
				"Controller RBAC markers should include namespace parameter")

			By("verifying admin/editor/viewer roles are namespace-scoped")
			editorFile := filepath.Join(kbc.Dir, "config", "rbac",
				strings.ToLower(kbc.Kind)+"_editor_role.yaml")
			content, err = os.ReadFile(editorFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring("kind: Role"))
			Expect(string(content)).NotTo(ContainSubstring("kind: ClusterRole"))
		})
	})
})
