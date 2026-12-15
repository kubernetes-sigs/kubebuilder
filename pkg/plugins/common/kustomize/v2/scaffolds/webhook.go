/*
Copyright 2022 The Kubernetes Authors.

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
	"errors"
	"fmt"
	log "log/slog"
	"os"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/internal/yamledit"
	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/certmanager"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/crd"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/crd/patches"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/kdefault"
	networkpolicy "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/network-policy"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds/internal/templates/config/webhook"
)

var _ plugins.Scaffolder = &webhookScaffolder{}

const (
	kustomizeFilePath    = "config/default/kustomization.yaml"
	kustomizeCRDFilePath = "config/crd/kustomization.yaml"

	networkPolicyKustomizeFilePath = "config/network-policy/kustomization.yaml"
)

type webhookScaffolder struct {
	config   config.Config
	resource resource.Resource

	// fs is the filesystem that will be used by the scaffolder
	fs machinery.Filesystem

	// force indicates whether to scaffold files even if they exist.
	force bool
}

// NewWebhookScaffolder returns a new Scaffolder for v2 webhook creation operations
func NewWebhookScaffolder(cfg config.Config, res resource.Resource, force bool) plugins.Scaffolder {
	return &webhookScaffolder{
		config:   cfg,
		resource: res,
		force:    force,
	}
}

// InjectFS implements cmdutil.Scaffolder
func (s *webhookScaffolder) InjectFS(fs machinery.Filesystem) { s.fs = fs }

// Scaffold implements cmdutil.Scaffolder
func (s *webhookScaffolder) Scaffold() error {
	log.Info("Writing kustomize manifests for you to edit...")

	// Will validate the scaffold
	// Users that scaffolded the project previously
	// with the bugs will receive a message to help
	// them out fix their scaffold.
	validateScaffoldedProject()

	// Initialize the machinery.Scaffold that will write the files to disk
	scaffold := machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
		machinery.WithResource(&s.resource),
	)

	if err := s.config.UpdateResource(s.resource); err != nil {
		return fmt.Errorf("error updating resource: %w", err)
	}

	buildScaffold := []machinery.Builder{
		&kdefault.ManagerWebhookPatch{},
		&webhook.Kustomization{Force: s.force},
		&webhook.Service{},
		&certmanager.Certificate{},
		&certmanager.Issuer{},
		&certmanager.MetricsCertificate{},
		&certmanager.Kustomization{},
		&certmanager.KustomizeConfig{},
		&networkpolicy.PolicyAllowWebhooks{},
	}

	// Only scaffold the following patches if is a conversion webhook
	if s.resource.Webhooks.Conversion {
		buildScaffold = append(buildScaffold, &patches.EnableWebhookPatch{})
		// The targets are added as comments and uncommented later. A CRD that has them
		// enabled, from an earlier webhook of the resource, must not get them again.
		if !hasCAInjectionTargets(s.resource) {
			buildScaffold = append(buildScaffold, &kdefault.KustomizationCAConversionUpdater{
				LegacyLayout: hasLegacyReplacements(),
			})
		}
	}

	if !s.resource.External && !s.resource.Core {
		buildScaffold = append(buildScaffold, &crd.Kustomization{})
	}

	if err := scaffold.Execute(buildScaffold...); err != nil {
		return fmt.Errorf("error scaffolding kustomize webhook manifests: %w", err)
	}

	// Warn users about potential bootstrap problem for core type webhooks
	if s.resource.Core {
		log.Warn("Webhooks for core types may cause circular dependencies during deployment. " +
			"More info: https://book.kubebuilder.io/reference/webhook-bootstrap-problem")
	}

	// Apply project-specific customizations:
	// - Add reference to allow-webhook-traffic.yaml in network policy configuration.
	// - Enable what webhooks need in config/default/kustomization.yaml and config/crd/kustomization.yaml:
	//   the webhook and cert-manager directories, the manager patch and the replacements that inject the CA.
	addNetworkPolicyForWebhooks()
	if err := enableWebhookBlocks(s.resource); err != nil {
		return err
	}

	const helmPluginKey = "helm.kubebuilder.io/v2-alpha"
	var helmPlugin any
	err := s.config.DecodePluginConfig(helmPluginKey, &helmPlugin)
	if !errors.As(err, &config.PluginKeyNotFoundError{}) {
		testChartPath := ".github/workflows/test-chart.yml"
		enableCertManagerInChartWorkflow(testChartPath)

		_ = pluginutil.ReplaceInFile(testChartPath, "# TODO: Uncomment if cert-manager is enabled", "")
	}

	return nil
}

// enableCertManagerInChartWorkflow uncomments the cert-manager install step in the Helm chart workflow.
// It falls back to the unpinned step that older projects have.
func enableCertManagerInChartWorkflow(testChartPath string) {
	if _, err := os.Stat(testChartPath); err != nil {
		return
	}

	for _, step := range []string{certManagerChartWorkflowStep, legacyCertManagerChartWorkflowStep} {
		if err := pluginutil.UncommentCode(testChartPath, step, "#"); err == nil {
			return
		}
	}

	if hasStep, err := pluginutil.HasFileContentWith(testChartPath,
		"\n      - name: Install cert-manager"); err == nil && hasStep {
		return
	}
	log.Warn("unable to find the cert-manager install step to uncomment in the file. "+
		"Install cert-manager in the workflow before deploying the chart, because webhooks require it",
		"file", testChartPath)
}

// commentedBlock is text that the kustomize manifests have as comments until a webhook needs it
type commentedBlock struct {
	// file is the manifest that has the block
	file string
	// layouts holds the block as each release scaffolded it, the current layout first, so that
	// projects scaffolded by older releases keep working
	layouts []string
	// purpose tells users what the block is for when it must be enabled manually
	purpose string
}

// webhookBlocks returns the blocks that the webhooks of the resource need, in the order to
// uncomment them: a key such as "replacements:" comes before the items under it.
func webhookBlocks(res resource.Resource) []commentedBlock {
	inDefault := func(purpose string, layouts ...string) commentedBlock {
		return commentedBlock{file: kustomizeFilePath, layouts: layouts, purpose: purpose}
	}

	blocks := []commentedBlock{
		inDefault("webhook manifests", "#- ../webhook"),
		inDefault("patches of the manager", "#patches:"),
		inDefault("webhook patch of the manager", `#- path: manager_webhook_patch.yaml
#  target:
#    kind: Deployment`),
		inDefault("cert-manager manifests", "#- ../certmanager"),
		inDefault("cert-manager CA injection", "#replacements:"),
		inDefault("DNS names of the webhook certificate",
			kdefault.WebhookServiceReplacements, kdefault.LegacyWebhookServiceReplacements),
	}
	if res.HasValidationWebhook() {
		blocks = append(blocks, inDefault("CA injection for the ValidatingWebhookConfiguration",
			kdefault.ValidatingWebhookReplacements, kdefault.LegacyValidatingWebhookReplacements))
	}
	if res.HasDefaultingWebhook() {
		blocks = append(blocks, inDefault("CA injection for the MutatingWebhookConfiguration",
			kdefault.DefaultingWebhookReplacements, kdefault.LegacyDefaultingWebhookReplacements))
	}
	if res.HasConversionWebhook() {
		crdName := conversionCRDName(res)
		blocks = append(blocks,
			inDefault("certificate namespace of the CA injection for CRDs",
				kdefault.ConversionNamespaceReplacement, kdefault.LegacyConversionNamespaceReplacement),
			inDefault("certificate namespace of the CA injection for the CRD "+crdName,
				kdefault.CAInjectionTarget(crdName, 0), kdefault.LegacyCAInjectionTarget(crdName, 0)),
			inDefault("certificate name of the CA injection for CRDs",
				kdefault.ConversionNameReplacement, kdefault.LegacyConversionNameReplacement),
			inDefault("certificate name of the CA injection for the CRD "+crdName,
				kdefault.CAInjectionTarget(crdName, 1), kdefault.LegacyCAInjectionTarget(crdName, 1)),
			commentedBlock{
				file:    kustomizeCRDFilePath,
				purpose: "kustomize configuration of the CA injection for CRDs",
				layouts: []string{"#configurations:\n#- kustomizeconfig.yaml"},
			},
		)
	}
	return blocks
}

// enableWebhookBlocks uncomments in the kustomize manifests the blocks that the webhooks of
// the resource need. A block that the project no longer has is reported with a warning,
// because users may have changed their manifests. An edit that would break a manifest is an
// error. Every block is tried, so that the error tells all that is left to enable manually.
func enableWebhookBlocks(res resource.Resource) error {
	var failures []error
	for _, block := range webhookBlocks(res) {
		enabled, err := enableBlock(block)
		if err != nil {
			failures = append(failures,
				fmt.Errorf("failed to enable the %s in %q: %w", block.purpose, block.file, err))
			continue
		}
		if !enabled {
			log.Warn("unable to find the block to uncomment in the file. Webhooks require it, so add it manually",
				"file", block.file, "purpose", block.purpose, "block", firstLine(block.layouts[0]))
		}
	}
	return errors.Join(failures...)
}

// enableBlock uncomments the block in its file and reports whether the file has it enabled:
// uncommented now, or before.
func enableBlock(block commentedBlock) (bool, error) {
	content, err := os.ReadFile(block.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("failed to read file: %w", err)
	}

	for _, layout := range block.layouts {
		if _, _, found := yamledit.Find(block.file, string(content), layout); found {
			if err = pluginutil.UncommentCode(block.file, layout, "#"); err != nil {
				return false, fmt.Errorf("failed to uncomment: %w", err)
			}
			return true, nil
		}
	}
	for _, layout := range block.layouts {
		if hasLines(string(content), uncommented(layout)) {
			return true, nil
		}
	}
	return false, nil
}

// uncommented returns the block without the "#" that starts each of its lines
func uncommented(block string) string {
	lines := strings.Split(block, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, "#")
	}
	return strings.Join(lines, "\n")
}

// hasLines reports whether the content has the lines of the text, one after the other.
// Indentation, blank lines and comments are ignored, so that a block is still found after a
// formatter re-indented it or moved comments into it.
func hasLines(content, text string) bool {
	return strings.Contains("\n"+normalized(content)+"\n", "\n"+normalized(text)+"\n")
}

// normalized returns the lines of the text that hold YAML content, without the spaces
// that start them and without the "\r" that ends them in files with CRLF line endings
func normalized(text string) string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(strings.TrimLeft(line, " "), "\r")
		if line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// firstLine returns the first line of the text
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

// addNetworkPolicyForWebhooks adds the policy that allows traffic to the webhook server
// to config/network-policy/kustomization.yaml
func addNetworkPolicyForWebhooks() {
	err := pluginutil.InsertCodeIfNotExist(networkPolicyKustomizeFilePath,
		"resources:", "\n- allow-webhook-traffic.yaml")
	if err != nil {
		log.Error("failed to add the line '- allow-webhook-traffic.yaml' to allow webhook traffic",
			"file", networkPolicyKustomizeFilePath, "error", err)
	}
}

// hasCAInjectionTargets reports whether config/default/kustomization.yaml has the CA injection
// targets of the CRD of the resource enabled, in the current layout or in the legacy one
func hasCAInjectionTargets(res resource.Resource) bool {
	content, err := os.ReadFile(kustomizeFilePath)
	if err != nil {
		return false
	}
	crdName := conversionCRDName(res)
	return hasLines(string(content), uncommented(kdefault.CAInjectionTarget(crdName, 0))) ||
		hasLines(string(content), uncommented(kdefault.LegacyCAInjectionTarget(crdName, 0)))
}

// conversionCRDName returns the name of the CRD of the resource, which the CA injection targets select
func conversionCRDName(res resource.Resource) string {
	return fmt.Sprintf("%s.%s", res.Plural, res.QualifiedGroup())
}

// hasLegacyReplacements reports whether config/default/kustomization.yaml has the conversion
// replacements as older releases scaffolded them, commented or not
func hasLegacyReplacements() bool {
	content, err := os.ReadFile(kustomizeFilePath)
	if err != nil {
		return false
	}
	// Only the legacy layout has the key three columns after the start of the line, or after its "#"
	const legacyTargets = "   targets: # Do not remove or uncomment the following scaffold marker"
	return strings.Contains(string(content), "\n#"+legacyTargets) ||
		strings.Contains(string(content), "\n"+legacyTargets)
}

// Deprecated: remove it when go/v4 and/or kustomize/v2 be removed
// validateScaffoldedProject will output a message to help users fix their scaffold
func validateScaffoldedProject() {
	hasCertManagerPatch, _ := pluginutil.HasFileContentWith(kustomizeFilePath,
		"crdkustomizecainjectionpatch")

	if hasCertManagerPatch {
		log.Warn(`

1. **Remove the CERTMANAGER Section from config/crd/kustomization.yaml:**

   Delete the CERTMANAGER section to prevent unintended CA injection patches for CRDs.
   Ensure the following lines are removed or commented out:

   # [CERTMANAGER] To enable cert-manager, uncomment all the sections with [CERTMANAGER] prefix.
   # patches here are for enabling the CA injection for each CRD
   #- path: patches/cainjection_in_firstmates.yaml
   # +kubebuilder:scaffold:crdkustomizecainjectionpatch

2. **Ensure CA Injection Configuration in config/default/kustomization.yaml:**

   Under the [CERTMANAGER] replacement in config/default/kustomization.yaml,
   add the following code for proper CA injection generation:

   **NOTE:** You must ensure that the code contains the following target markers:
   - +kubebuilder:scaffold:crdkustomizecainjectionns
   - +kubebuilder:scaffold:crdkustomizecainjectioname

   #- source: # Uncomment the following block if you have a ConversionWebhook (--conversion)
   #    kind: Certificate
   #    group: cert-manager.io
   #    version: v1
   #    name: serving-cert # This name should match the one in certificate.yaml
   #    fieldPath: .metadata.namespace # Namespace of the certificate CR
   #  targets: # Do not remove or uncomment the following scaffold marker; required to generate code for target CRD.
   # +kubebuilder:scaffold:crdkustomizecainjectionns
   #- source:
   #    kind: Certificate
   #    group: cert-manager.io
   #    version: v1
   #    name: serving-cert # This name should match the one in certificate.yaml
   #    fieldPath: .metadata.name
   #  targets: # Do not remove or uncomment the following scaffold marker; required to generate code for target CRD.
   # +kubebuilder:scaffold:crdkustomizecainjectioname

3. **Ensure Only Conversion Webhook Patches in config/crd/patches:**

   The config/crd/patches directory and the corresponding entries in config/crd/kustomization.yaml should only 
   contain files for conversion webhooks. Previously, a bug caused the patch file to be generated for any webhook, 
   but only patches for webhooks created with the --conversion option should be included.

For further guidance, you can refer to examples in the testdata/ directory in the Kubebuilder repository.

**Alternatively**: You can use the 'alpha generate' command to re-generate the project from scratch using the latest
release available. Afterward, you can re-add only your code implementation on top to ensure your project includes all
the latest bug fixes and enhancements.

`)
	}
}

// certManagerChartWorkflowStep is the commented cert-manager install step in test-chart.yml.
const certManagerChartWorkflowStep = `#      - name: Install cert-manager via Helm (wait for readiness)
#        run: |
#          helm repo add jetstack https://charts.jetstack.io
#          helm repo update
#          helm install cert-manager jetstack/cert-manager \
#            --version "${CERT_MANAGER_VERSION}" \
#            --namespace cert-manager \
#            --create-namespace \
#            --set crds.enabled=true \
#            --wait \
#            --timeout 300s`

// legacyCertManagerChartWorkflowStep is the same step without a pinned version, as older projects have.
const legacyCertManagerChartWorkflowStep = `#      - name: Install cert-manager via Helm (wait for readiness)
#        run: |
#          helm repo add jetstack https://charts.jetstack.io
#          helm repo update
#          helm install cert-manager jetstack/cert-manager \
#            --namespace cert-manager \
#            --create-namespace \
#            --set crds.enabled=true \
#            --wait \
#            --timeout 300s`
