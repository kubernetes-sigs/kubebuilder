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

package v1alpha1

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

var _ = Describe("deploy-image event recorder", func() {
	var project *utils.TestContext

	BeforeEach(func() {
		var err error
		project, err = utils.NewTestContext(pluginutil.KubebuilderBinName, "GO111MODULE=on")
		Expect(err).NotTo(HaveOccurred())
		Expect(project.Prepare()).To(Succeed())
	})

	AfterEach(func() {
		project.Destroy()
	})

	DescribeTable("should attach the recorder to the Deploy Image controller",
		func(existingGroup, existingKind string, multigroup bool) {
			initArgs := []string{"--domain", "example.com", "--repo", "example.com/crew"}
			if multigroup {
				initArgs = append(initArgs, "--multigroup")
			}
			Expect(project.Init(initArgs...)).To(Succeed())

			Expect(project.CreateAPI("--group", existingGroup, "--version", "v1", "--kind", existingKind,
				"--resource", "--controller", "--make=false")).To(Succeed())
			Expect(project.CreateAPI("--group", "crew", "--version", "v1", "--kind", "Captain",
				"--image=busybox:1.36", "--plugins=deploy-image/v1-alpha",
				"--make=false", "--manifests=false")).To(Succeed())

			Expect(project.Make("build")).To(Succeed())

			main, err := os.ReadFile(filepath.Join(project.Dir, "cmd", "main.go"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(main)).NotTo(ContainSubstring("GetEventRecorder("))

			controllerDir := filepath.Join(project.Dir, "internal", "controller")
			recorderName := "captain"
			if multigroup {
				controllerDir = filepath.Join(controllerDir, "crew")
				recorderName = "crew-captain"
			}
			controller, err := os.ReadFile(filepath.Join(controllerDir, "captain_controller.go"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(controller)).To(ContainSubstring(fmt.Sprintf("mgr.GetEventRecorder(%q)", recorderName)))

			By("building after go/v4 replaces the controller with --force")
			Expect(project.CreateAPI("--group", "crew", "--version", "v1", "--kind", "Captain",
				"--resource=false", "--controller", "--force", "--make=false")).To(Succeed())
			Expect(project.Make("build")).To(Succeed())

			By("checking that cmd/main.go still sets up the controller once")
			setup := "controller.CaptainReconciler{"
			if multigroup {
				setup = "crewcontroller.CaptainReconciler{"
			}
			main, err = os.ReadFile(filepath.Join(project.Dir, "cmd", "main.go"))
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Count(string(main), setup)).To(Equal(1))

			By("building after go/v4 replaces the API and the controller with --force")
			Expect(project.CreateAPI("--group", "crew", "--version", "v1", "--kind", "Captain",
				"--resource", "--controller", "--force", "--make=false")).To(Succeed())
			Expect(project.Make("build")).To(Succeed())
		},
		Entry("when a controller name ends with the Deploy Image kind", "crew", "NightlyCaptain", false),
		Entry("when another controller package has the same kind", "fleet", "Captain", true),
	)

	DescribeTable("should scaffold the controller under a custom name",
		func(plugins string, extraArgs ...string) {
			Expect(project.Init("--domain", "example.com", "--repo", "example.com/crew")).To(Succeed())
			args := strings.Fields("--group crew --version v1 --kind Captain --image=busybox:1.36 " +
				"--controller-name captain-backup --make=false --manifests=false --plugins=" + plugins)
			Expect(project.CreateAPI(append(args, extraArgs...)...)).To(Succeed())

			By("building the project, which also vets its tests")
			Expect(project.Make("build")).To(Succeed())

			controllerDir := filepath.Join(project.Dir, "internal", "controller")
			Expect(filepath.Join(controllerDir, "captain_controller.go")).NotTo(BeAnExistingFile())
			tests, err := filepath.Glob(filepath.Join(controllerDir, "*_controller_test.go"))
			Expect(err).NotTo(HaveOccurred())
			Expect(tests).To(ConsistOf(filepath.Join(controllerDir, "captain_backup_controller_test.go")))
			test, err := os.ReadFile(tests[0])
			Expect(err).NotTo(HaveOccurred())
			Expect(string(test)).To(And(
				ContainSubstring("&CaptainBackupReconciler{"),
				ContainSubstring("should create a Deployment that runs the Operand image"),
				ContainSubstring("should run the finalizer operations"),
			))

			controller, err := os.ReadFile(filepath.Join(controllerDir, "captain_backup_controller.go"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(controller)).To(And(
				ContainSubstring("type CaptainBackupReconciler struct"),
				ContainSubstring(`mgr.GetEventRecorder("captain-backup")`),
				ContainSubstring(`Named("captain-backup")`),
			))
		},
		Entry("when the plugin runs alone", "deploy-image/v1-alpha"),
		Entry("when go/v4 runs first in the chain", "go/v4,deploy-image/v1-alpha", "--resource", "--controller"),
	)

	It("should reject a duplicate controller name before any plugin writes files", func() {
		Expect(project.Init("--domain", "example.com", "--repo", "example.com/crew", "--multigroup")).To(Succeed())
		Expect(project.CreateAPI("--group=crew", "--version=v1", "--kind=Captain", "--controller-name=ops-cache",
			"--image=busybox:1.36", "--plugins=deploy-image/v1-alpha", "--make=false", "--manifests=false")).To(Succeed())
		manager := filepath.Join(project.Dir, "config", "manager", "manager.yaml")
		original, err := os.ReadFile(manager)
		Expect(err).NotTo(HaveOccurred())
		projectFile := filepath.Join(project.Dir, "PROJECT")
		config, err := os.ReadFile(projectFile)
		Expect(err).NotTo(HaveOccurred())

		args := strings.Fields("--group=crew-ops --version=v1 --kind=Sailor --image=memcached:1.6 " +
			"--plugins=go/v4,deploy-image/v1-alpha --resource --controller --make=false --manifests=false")
		Expect(project.CreateAPI(append(args, "--controller-name=cache")...)).To(
			MatchError(And(ContainSubstring("crew-ops-cache"), ContainSubstring("--controller-name"))))
		Expect(os.ReadFile(manager)).To(Equal(original))
		Expect(os.ReadFile(projectFile)).To(Equal(config))
		Expect(filepath.Join(project.Dir, "api", "crew-ops")).NotTo(BeADirectory())
		Expect(filepath.Join(project.Dir, "internal", "controller", "crew-ops")).NotTo(BeADirectory())

		By("retrying with a distinct name")
		Expect(project.CreateAPI(append(args, "--controller-name=backup")...)).To(Succeed())
		updated, err := os.ReadFile(manager)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(updated)).To(And(ContainSubstring("CAPTAIN_IMAGE"), ContainSubstring("SAILOR_IMAGE")))
	})

	It("should build alongside a built-in controller in the same group and version", func() {
		Expect(project.Init("--domain", "example.com", "--repo", "example.com/crew")).To(Succeed())
		Expect(project.CreateAPI("--group=batch", "--version=v1", "--kind=Job",
			"--resource=false", "--controller", "--make=false")).To(Succeed())
		Expect(project.CreateAPI("--group=batch", "--version=v1", "--kind=Captain", "--controller-name=captain-backup",
			"--image=busybox:1.36", "--plugins=deploy-image/v1-alpha", "--make=false", "--manifests=false")).To(Succeed())
		Expect(project.Make("build")).To(Succeed())
	})

	It("should keep the complete Deploy Image tests for each version of a kind", func() {
		Expect(project.Init("--domain", "example.com", "--repo", "example.com/crew")).To(Succeed())
		args := strings.Fields("--group crew --kind Captain --image=busybox:1.36 " +
			"--plugins=deploy-image/v1-alpha --make=false --manifests=false")
		Expect(project.CreateAPI(append(args, "--version=v1")...)).To(Succeed())
		dir := filepath.Join(project.Dir, "internal", "controller")
		first := filepath.Join(dir, "captain_controller_test.go")
		second := filepath.Join(dir, "captain_v2_controller_test.go")
		original, err := os.ReadFile(first)
		Expect(err).NotTo(HaveOccurred())
		manager := filepath.Join(project.Dir, "config", "manager", "manager.yaml")
		manifest, err := os.ReadFile(manager)
		Expect(err).NotTo(HaveOccurred())

		By("requiring a distinct controller name, as go/v4 does")
		Expect(project.CreateAPI(append(args, "--version=v2")...)).To(MatchError(ContainSubstring("conflicts with controller")))
		Expect(project.CreateAPI(append(args, "--version=v2", "--controller-name=captain-v2")...)).To(Succeed())
		By("reusing the image variable for the same kind")
		Expect(os.ReadFile(manager)).To(Equal(manifest))
		Expect(pluginutil.InsertCode(filepath.Join(project.Dir, "api", "v1", "captain_types.go"),
			"// +kubebuilder:object:root=true", "\n// +kubebuilder:storageversion")).To(Succeed())
		Expect(project.Make("build")).To(Succeed())

		By("keeping one test file per controller and both APIs in the shared test suite")
		tests, err := filepath.Glob(filepath.Join(dir, "*_controller_test.go"))
		Expect(err).NotTo(HaveOccurred())
		Expect(tests).To(ConsistOf(first, second))
		Expect(os.ReadFile(first)).To(Equal(original))
		suite, err := os.ReadFile(filepath.Join(dir, "suite_test.go"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(suite)).To(And(ContainSubstring("crewv1.AddToScheme"), ContainSubstring("crewv2.AddToScheme")))
		named, err := os.ReadFile(second)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(named)).To(ContainSubstring("&CaptainV2Reconciler{"))
		specs := regexp.MustCompile(`(?:It|DescribeTable|Entry)\("[^"]+"`)
		expected := specs.FindAllString(string(original), -1)
		Expect(expected).NotTo(BeEmpty())
		Expect(specs.FindAllString(string(named), -1)).To(Equal(expected))
	})
})
