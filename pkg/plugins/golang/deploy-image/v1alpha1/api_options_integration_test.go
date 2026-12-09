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
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

var _ = Describe("deploy-image options", func() {
	var project *utils.TestContext

	// readFile returns the content of a file of the project
	readFile := func(elem ...string) string {
		content, err := os.ReadFile(filepath.Join(append([]string{project.Dir}, elem...)...))
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	createAPI := func(options ...string) {
		Expect(project.Init("--domain", "example.com", "--repo", "example.com/crew")).To(Succeed())
		Expect(project.CreateAPI(append([]string{
			"--group", "crew", "--version", "v1", "--kind", "Captain",
			"--image=memcached:1.6.26-alpine3.19", "--plugins=deploy-image/v1-alpha",
			"--make=false", "--manifests=false",
		}, options...)...)).To(Succeed())
	}

	BeforeEach(func() {
		var err error
		project, err = utils.NewTestContext(pluginutil.KubebuilderBinName, "GO111MODULE=on")
		Expect(err).NotTo(HaveOccurred())
		Expect(project.Prepare()).To(Succeed())
	})

	AfterEach(func() {
		project.Destroy()
	})

	It("should scaffold the image, the command, the port and the user that the flags set", func() {
		createAPI(
			"--image-container-command=memcached, --memory-limit=64,-o,modern,-v",
			"--image-container-port=11211",
			"--run-as-user=1001",
		)

		By("checking the container that the controller sets on the Deployment")
		controller := readFile("internal", "controller", "captain_controller.go")
		Expect(controller).To(ContainSubstring(
			`Command: []string{"memcached", "--memory-limit=64", "-o", "modern", "-v"},`))
		Expect(controller).To(ContainSubstring("ContainerPort: crCaptain.Spec.ContainerPort,"))
		Expect(controller).To(ContainSubstring("RunAsUser:                new(int64(1001)),"))

		By("checking that the custom resource has the port, and that its sample and the tests set it")
		Expect(readFile("api", "v1", "captain_types.go")).To(ContainSubstring("ContainerPort int32"))
		Expect(readFile("config", "samples", "crew_v1_captain.yaml")).To(ContainSubstring("containerPort: 11211"))
		Expect(readFile("internal", "controller", "captain_controller_test.go")).
			To(ContainSubstring("ContainerPort: 11211,"))

		By("checking that the manager has the image")
		Expect(readFile("config", "manager", "manager.yaml")).To(ContainSubstring(
			"        - name: CAPTAIN_IMAGE\n          value: \"memcached:1.6.26-alpine3.19\""))
	})

	It("should scaffold no command, no port and no user when their flags are not set", func() {
		createAPI()

		controller := readFile("internal", "controller", "captain_controller.go")
		Expect(controller).NotTo(ContainSubstring("Command:"))
		Expect(controller).NotTo(ContainSubstring("ContainerPort"))
		Expect(controller).NotTo(ContainSubstring("RunAsUser"))

		Expect(readFile("api", "v1", "captain_types.go")).NotTo(ContainSubstring("ContainerPort"))
		Expect(readFile("config", "samples", "crew_v1_captain.yaml")).NotTo(ContainSubstring("containerPort"))
		Expect(readFile("internal", "controller", "captain_controller_test.go")).
			NotTo(ContainSubstring("ContainerPort"))

		By("checking that the manager has the image")
		Expect(readFile("config", "manager", "manager.yaml")).To(ContainSubstring(
			"        - name: CAPTAIN_IMAGE\n          value: \"memcached:1.6.26-alpine3.19\""))
	})
})
