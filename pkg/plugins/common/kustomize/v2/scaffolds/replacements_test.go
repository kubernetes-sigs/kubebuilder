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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/kdefault"
)

const conversionTargetsKey = "targets: # Do not remove or uncomment the following scaffold marker; " +
	"required to generate code for target CRD."

var _ = DescribeTable("TargetColumn",
	func(content string, expected int) {
		Expect(kdefault.TargetColumn(content)).To(Equal(expected))
	},
	Entry("is the column of the key when there are no targets",
		"#  "+conversionTargetsKey+"\n# +kubebuilder:scaffold:crdkustomizecainjectionns\n", 2),
	Entry("is the column of the key of a project scaffolded by v4.16",
		"#   "+conversionTargetsKey+"\n# +kubebuilder:scaffold:crdkustomizecainjectionns\n", 3),
	Entry("is the column of the targets already there",
		"#   "+conversionTargetsKey+"\n#     - select:\n#         kind: CustomResourceDefinition\n", 5),
	Entry("is the column of a key that was uncommented",
		"  "+conversionTargetsKey+"\n# +kubebuilder:scaffold:crdkustomizecainjectionns\n", 2),
	Entry("is the default column when the file has no conversion replacements",
		"resources:\n- ../crd\n", kdefault.DefaultTargetColumn),
)

var _ = Describe("create webhook in a project scaffolded by v4.16", func() {
	const (
		crdName = "foos.ship.example.com"
		crdKind = "CustomResourceDefinition"
	)

	BeforeEach(func() {
		fixture, err := os.ReadFile(filepath.Join("testdata", "kustomization-v4.16.yaml"))
		Expect(err).NotTo(HaveOccurred())

		dir := GinkgoT().TempDir()
		Expect(os.MkdirAll(filepath.Join(dir, "config", "default"), 0o755)).To(Succeed())
		Expect(os.MkdirAll(filepath.Join(dir, "config", "crd"), 0o755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(dir, kustomizeFilePath), fixture, 0o644)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(dir, kustomizeCRDFilePath),
			[]byte("resources:\n- bases/ship.example.com_foos.yaml\n#configurations:\n#- kustomizeconfig.yaml\n"),
			0o644)).To(Succeed())

		wd, err := os.Getwd()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Chdir(dir)).To(Succeed())
		DeferCleanup(os.Chdir, wd)
	})

	It("enables the blocks that the templates now scaffold with list items at the column of their key", func() {
		content, err := os.ReadFile(kustomizeFilePath)
		Expect(err).NotTo(HaveOccurred())

		// The conversion targets are added as KustomizationCAConversionUpdater adds them
		column := kdefault.TargetColumn(string(content))
		Expect(column).To(Equal(3))
		withTargets := string(content)
		for marker, index := range map[string]int{
			"# +kubebuilder:scaffold:crdkustomizecainjectionns":   0,
			"# +kubebuilder:scaffold:crdkustomizecainjectionname": 1,
		} {
			withTargets = strings.Replace(withTargets, marker,
				kdefault.CAInjectionTarget(crdName, index, column)+marker, 1)
		}
		Expect(os.WriteFile(kustomizeFilePath, []byte(withTargets), 0o644)).To(Succeed())

		enableWebhookDefaults()
		uncommentCodeForValidationWebhooks()
		uncommentCodeForDefaultWebhooks()
		uncommentCodeForConversionWebhooks(resource.Resource{
			GVK:    resource.GVK{Group: "ship", Domain: "example.com", Version: "v1", Kind: "Foo"},
			Plural: "foos",
		})

		content, err = os.ReadFile(kustomizeFilePath)
		Expect(err).NotTo(HaveOccurred())
		var kustomization struct {
			Replacements []struct {
				Targets []struct {
					Select struct {
						Kind string `yaml:"kind"`
						Name string `yaml:"name"`
					} `yaml:"select"`
				} `yaml:"targets"`
			} `yaml:"replacements"`
		}
		Expect(yaml.Unmarshal(content, &kustomization)).To(Succeed())

		kinds := make([]string, 0, len(kustomization.Replacements))
		for _, replacement := range kustomization.Replacements {
			Expect(replacement.Targets).NotTo(BeEmpty())
			kinds = append(kinds, replacement.Targets[0].Select.Kind)
			if replacement.Targets[0].Select.Kind == crdKind {
				Expect(replacement.Targets[0].Select.Name).To(Equal(crdName))
			}
		}
		Expect(kinds).To(Equal([]string{
			"Certificate", "Certificate",
			"ValidatingWebhookConfiguration", "ValidatingWebhookConfiguration",
			"MutatingWebhookConfiguration", "MutatingWebhookConfiguration",
			crdKind, crdKind,
		}))
	})
})
