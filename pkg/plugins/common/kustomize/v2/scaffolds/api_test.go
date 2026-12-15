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
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

// The group and the kind of the resource that the specs scaffold
const (
	testGroup = "crew"
	testKind  = "Captain"
)

var _ = Describe("addCRDRoles", func() {
	const comment = "# For each CRD, \"Admin\", \"Editor\" and \"Viewer\" roles are scaffolded by\n" +
		"# default, aiding admins in cluster management. Those roles are\n" +
		"# not used by the demo itself. You can comment the following lines\n" +
		"# if you do not want those helpers be installed with your Project.\n"
	var (
		cfg        config.Config
		scaffolder *apiScaffolder
	)

	BeforeEach(func() {
		workDir, err := os.Getwd()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Chdir(GinkgoT().TempDir())).To(Succeed())
		DeferCleanup(os.Chdir, workDir)
		Expect(os.MkdirAll(filepath.Dir(rbacKustomizeFilePath), 0o755)).To(Succeed())

		cfg = cfgv3.New()
		Expect(cfg.SetProjectName("demo")).To(Succeed())
		scaffolder = &apiScaffolder{
			config:   cfg,
			resource: resource.Resource{GVK: resource.GVK{Group: testGroup, Version: "v1", Kind: testKind}},
		}
	})

	write := func(content string) {
		Expect(os.WriteFile(rbacKustomizeFilePath, []byte(content), 0o644)).To(Succeed())
	}
	read := func() string {
		content, err := os.ReadFile(rbacKustomizeFilePath)
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	It("adds the roles after their comment, only once", func() {
		write("resources:\n- role.yaml\n")

		scaffolder.addCRDRoles()
		scaffolder.addCRDRoles()

		Expect(read()).To(Equal("resources:\n- role.yaml\n" + comment +
			"- captain_admin_role.yaml\n- captain_editor_role.yaml\n- captain_viewer_role.yaml\n\n"))
	})

	It("adds the roles indented as the list that a formatter indented, only once", func() {
		write("resources:\n  - role.yaml\n")

		scaffolder.addCRDRoles()
		scaffolder.addCRDRoles()

		Expect(read()).To(Equal("resources:\n  - role.yaml\n" + comment +
			"  - captain_admin_role.yaml\n  - captain_editor_role.yaml\n  - captain_viewer_role.yaml\n\n"))
	})

	It("names the roles after the group in multi-group projects", func() {
		Expect(cfg.SetMultiGroup()).To(Succeed())
		write("resources:\n- role.yaml\n")

		scaffolder.addCRDRoles()

		Expect(read()).To(ContainSubstring("- crew_captain_admin_role.yaml\n"))
	})
})
