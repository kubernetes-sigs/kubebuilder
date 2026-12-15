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

	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/kdefault"
)

var _ = Describe("enableCertManagerInChartWorkflow", func() {
	var testChartPath string

	BeforeEach(func() {
		testChartPath = filepath.Join(GinkgoT().TempDir(), "test-chart.yml")
	})

	writeWorkflow := func(step string) {
		content := "    steps:\n# TODO: Uncomment if cert-manager is enabled\n" + step +
			"\n\n# TODO: Uncomment if Prometheus is enabled\n      - name: Deploy manager via Helm\n"
		Expect(os.WriteFile(testChartPath, []byte(content), 0o644)).To(Succeed())
	}

	readWorkflow := func() string {
		content, err := os.ReadFile(testChartPath)
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	It("uncomments the step that applies the pinned cert-manager manifest", func() {
		writeWorkflow(certManagerChartWorkflowStep)

		enableCertManagerInChartWorkflow(testChartPath)

		Expect(readWorkflow()).To(ContainSubstring(
			strings.ReplaceAll(certManagerChartWorkflowStep, "\n#", "\n")[1:]))
		Expect(readWorkflow()).NotTo(ContainSubstring("#      - name: Install cert-manager"))
		Expect(readWorkflow()).To(ContainSubstring(
			"            --timeout 300s\n\n# TODO: Uncomment if Prometheus is enabled\n"))
	})

	It("uncomments the Helm chart step of workflows scaffolded before cert-manager was pinned", func() {
		writeWorkflow(legacyCertManagerChartWorkflowStep)

		enableCertManagerInChartWorkflow(testChartPath)

		Expect(readWorkflow()).To(ContainSubstring(
			"      - name: Install cert-manager via Helm (wait for readiness)\n" +
				"        run: |\n" +
				"          helm repo add jetstack https://charts.jetstack.io\n"))
		Expect(readWorkflow()).NotTo(ContainSubstring("#      - name: Install cert-manager"))
	})

	It("leaves a workflow that already installs cert-manager unchanged", func() {
		writeWorkflow(strings.ReplaceAll(certManagerChartWorkflowStep, "\n#", "\n")[1:])
		before := readWorkflow()

		enableCertManagerInChartWorkflow(testChartPath)

		Expect(readWorkflow()).To(Equal(before))
	})

	It("does nothing when the workflow does not exist", func() {
		enableCertManagerInChartWorkflow(testChartPath)

		_, err := os.Stat(testChartPath)
		Expect(os.IsNotExist(err)).To(BeTrue())
	})
})

var _ = Describe("enableBlock", func() {
	var block commentedBlock

	BeforeEach(func() {
		block = commentedBlock{
			file:    filepath.Join(GinkgoT().TempDir(), "kustomization.yaml"),
			layouts: []string{kdefault.ValidatingWebhookReplacements, kdefault.LegacyValidatingWebhookReplacements},
		}
	})

	write := func(content string) {
		Expect(os.WriteFile(block.file, []byte(content), 0o644)).To(Succeed())
	}
	read := func() string {
		content, err := os.ReadFile(block.file)
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	It("uncomments the block with its list items at column 0", func() {
		write("replacements:\n" + kdefault.ValidatingWebhookReplacements + "\n")

		Expect(enableBlock(block)).To(BeTrue())

		Expect(read()).To(HavePrefix("replacements:\n- source: # Uncomment the following block if you have a " +
			"ValidatingWebhook (--programmatic-validation)\n    kind: Certificate\n"))
		Expect(read()).To(ContainSubstring("\n  targets:\n  - select:\n      kind: ValidatingWebhookConfiguration\n"))
		Expect(read()).NotTo(ContainSubstring("#" + "- source"))
	})

	It("uncomments the block of projects scaffolded by older releases", func() {
		write("replacements:\n" + kdefault.LegacyValidatingWebhookReplacements + "\n")

		Expect(enableBlock(block)).To(BeTrue())

		Expect(read()).To(ContainSubstring("\n   targets:\n     - select:\n         kind: ValidatingWebhookConfiguration\n"))
		Expect(read()).NotTo(ContainSubstring("# - source"))
	})

	It("uncomments the block of older releases next to the ones that are already enabled", func() {
		write("replacements:\n" + uncommented(kdefault.LegacyDefaultingWebhookReplacements) + "\n" +
			kdefault.LegacyValidatingWebhookReplacements + "\n")

		Expect(enableBlock(block)).To(BeTrue())

		Expect(read()).To(Equal("replacements:\n" + uncommented(kdefault.LegacyDefaultingWebhookReplacements) + "\n" +
			uncommented(kdefault.LegacyValidatingWebhookReplacements) + "\n"))
	})

	It("leaves a block that is already uncommented as it is", func() {
		write("replacements:\n" + uncommented(kdefault.ValidatingWebhookReplacements) + "\n")
		before := read()

		Expect(enableBlock(block)).To(BeTrue())

		Expect(read()).To(Equal(before))
	})

	It("finds a block that is already uncommented after a formatter indented it", func() {
		indented := strings.ReplaceAll(uncommented(kdefault.ValidatingWebhookReplacements), "\n", "\n  ")
		write("replacements:\n  " + indented + "\n")
		before := read()

		Expect(enableBlock(block)).To(BeTrue())

		Expect(read()).To(Equal(before))
	})

	It("finds a block that is already uncommented in a file with CRLF line endings", func() {
		write(strings.ReplaceAll("replacements:\n"+uncommented(kdefault.ValidatingWebhookReplacements)+"\n", "\n", "\r\n"))

		Expect(enableBlock(block)).To(BeTrue())
	})

	It("reports a block that the file does not have", func() {
		write("replacements:\n" + kdefault.DefaultingWebhookReplacements + "\n")
		before := read()

		Expect(enableBlock(block)).To(BeFalse())

		Expect(read()).To(Equal(before))
	})

	It("does not take a commented line for an uncommented one", func() {
		block.layouts = []string{"#- ../webhook"}
		write("resources:\n- ../manager\n# - ../webhook\n")

		Expect(enableBlock(block)).To(BeFalse())
	})

	It("reports a file that does not exist", func() {
		Expect(enableBlock(block)).To(BeFalse())
	})

	It("returns an error and leaves the file unchanged when uncommenting would break it", func() {
		block.layouts = []string{"#- ../webhook"}
		write("resources:\n  nested:\n    - ../manager\n#- ../webhook\n")
		before := read()

		_, err := enableBlock(block)

		Expect(err).To(MatchError(ContainSubstring("invalid YAML")))
		Expect(read()).To(Equal(before))
	})
})

var _ = Describe("webhookBlocks", func() {
	It("lists first, for each block, the text that the template scaffolds: commented or already enabled", func() {
		template := &kdefault.Kustomization{}
		Expect(template.SetTemplateDefaults()).To(Succeed())

		for _, block := range webhookBlocks(resource.Resource{Webhooks: &resource.Webhooks{
			Defaulting: true, Validation: true,
		}}) {
			scaffolded := strings.Contains(template.TemplateBody, block.layouts[0]) ||
				hasLines(template.TemplateBody, uncommented(block.layouts[0]))
			Expect(scaffolded).To(BeTrue(), block.purpose)
		}
	})
})

var _ = Describe("webhook edits of the kustomize manifests", func() {
	BeforeEach(func() {
		workDir, err := os.Getwd()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Chdir(GinkgoT().TempDir())).To(Succeed())
		DeferCleanup(os.Chdir, workDir)
		for _, file := range []string{kustomizeFilePath, networkPolicyKustomizeFilePath} {
			Expect(os.MkdirAll(filepath.Dir(file), 0o755)).To(Succeed())
		}
	})

	write := func(file, content string) {
		Expect(os.WriteFile(file, []byte(content), 0o644)).To(Succeed())
	}
	read := func(file string) string {
		content, err := os.ReadFile(file)
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	Describe("addNetworkPolicyForWebhooks", func() {
		It("adds the policy after the key, only once", func() {
			write(networkPolicyKustomizeFilePath, "resources:\n- allow-metrics-traffic.yaml\n")

			addNetworkPolicyForWebhooks()
			addNetworkPolicyForWebhooks()

			Expect(read(networkPolicyKustomizeFilePath)).To(Equal(
				"resources:\n- allow-webhook-traffic.yaml\n- allow-metrics-traffic.yaml\n"))
		})

		It("adds the policy indented as the list that a formatter indented", func() {
			write(networkPolicyKustomizeFilePath, "resources:\n  - allow-metrics-traffic.yaml\n")

			addNetworkPolicyForWebhooks()
			addNetworkPolicyForWebhooks()

			Expect(read(networkPolicyKustomizeFilePath)).To(Equal(
				"resources:\n  - allow-webhook-traffic.yaml\n  - allow-metrics-traffic.yaml\n"))
		})
	})

	Describe("hasCAInjectionTargets", func() {
		var res resource.Resource

		BeforeEach(func() {
			res = resource.Resource{
				GVK:    resource.GVK{Group: testGroup, Domain: "example.com", Version: "v1", Kind: testKind},
				Plural: "captains",
			}
		})

		const enabled = `      kind: CustomResourceDefinition
      name: captains.crew.example.com
    fieldPaths:
    - .metadata.annotations.[cert-manager.io/inject-ca-from]
`

		It("tells that the CRD has no targets while they are comments", func() {
			write(kustomizeFilePath, "replacements:\n"+kdefault.CAInjectionTarget("captains.crew.example.com", 0))
			Expect(hasCAInjectionTargets(res)).To(BeFalse())
		})

		It("finds the enabled targets of the CRD, also after a formatter indented them", func() {
			target := uncommented(kdefault.CAInjectionTarget("captains.crew.example.com", 0))
			Expect(target).To(ContainSubstring(enabled))

			write(kustomizeFilePath, "replacements:\n"+target+"# +kubebuilder:scaffold:crdkustomizecainjectionns\n")
			Expect(hasCAInjectionTargets(res)).To(BeTrue())

			write(kustomizeFilePath, "replacements:\n"+strings.ReplaceAll(target, "\n", "\n    "))
			Expect(hasCAInjectionTargets(res)).To(BeTrue())
		})
	})

	Describe("hasLines", func() {
		const block = "- path: manager_webhook_patch.yaml\n  target:\n    kind: Deployment"

		It("finds a block that a formatter indented and moved comments into", func() {
			Expect(hasLines("patches:\n  - path: manager_webhook_patch.yaml\n    # a comment\n\n"+
				"    target:\n      kind: Deployment\n", block)).To(BeTrue())
		})

		It("does not find a block that is a comment", func() {
			Expect(hasLines("patches:\n#- path: manager_webhook_patch.yaml\n#  target:\n#    kind: Deployment\n",
				block)).To(BeFalse())
		})
	})

	Describe("hasLegacyReplacements", func() {
		DescribeTable("tells the layout of the conversion replacements",
			func(content string, legacy bool) {
				write(kustomizeFilePath, "replacements:\n"+content+"\n")
				Expect(hasLegacyReplacements()).To(Equal(legacy))
			},
			Entry("current and commented", kdefault.ConversionNamespaceReplacement, false),
			Entry("current and uncommented", uncommented(kdefault.ConversionNamespaceReplacement), false),
			Entry("of older releases and commented", kdefault.LegacyConversionNamespaceReplacement, true),
			Entry("of older releases and uncommented", uncommented(kdefault.LegacyConversionNamespaceReplacement), true),
		)

		It("reports a file that does not exist as not legacy", func() {
			Expect(hasLegacyReplacements()).To(BeFalse())
		})
	})

	Describe("enableWebhookBlocks", func() {
		It("tries every block and reports the ones that would break the file", func() {
			write(kustomizeFilePath, "resources:\n  nested:\n    - ../manager\n#- ../webhook\n#- ../certmanager\n"+
				"#replacements:\n"+kdefault.WebhookServiceReplacements+"\n")

			err := enableWebhookBlocks(resource.Resource{})

			Expect(err).To(MatchError(ContainSubstring("webhook manifests")))
			Expect(err).To(MatchError(ContainSubstring("cert-manager manifests")))
			Expect(read(kustomizeFilePath)).To(ContainSubstring("\nreplacements:\n- source: # Uncomment"))
		})
	})
})

var _ = Describe("KustomizationCAConversionUpdater", func() {
	DescribeTable("appends the targets in the layout of the file",
		func(legacy bool, target func(string, int) string) {
			updater := &kdefault.KustomizationCAConversionUpdater{LegacyLayout: legacy}
			updater.Resource = &resource.Resource{
				GVK:      resource.GVK{Group: testGroup, Domain: "example.com", Version: "v1", Kind: testKind},
				Plural:   "captains",
				Webhooks: &resource.Webhooks{Conversion: true},
			}
			Expect(updater.SetTemplateDefaults()).To(Succeed())

			fragments := updater.GetCodeFragments()

			Expect(fragments).To(HaveLen(2))
			for _, marker := range updater.GetMarkers() {
				Expect(fragments[marker]).To(HaveLen(1))
				Expect(fragments[marker][0]).To(BeElementOf(
					target("captains.crew.example.com", 0), target("captains.crew.example.com", 1)))
			}
		},
		Entry("current", false, kdefault.CAInjectionTarget),
		Entry("of older releases", true, kdefault.LegacyCAInjectionTarget),
	)
})
