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
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"helm.sh/helm/v3/pkg/action"
	sigsyaml "sigs.k8s.io/yaml"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/kustomize/templater/appliers"
)

const (
	webhookIntegrationMatchLabelsKey = "matchLabels"
	helmTemplateSubcmd               = "template"
	webhookPinnedVal                 = "yes"
)

func execHelmTemplateCLI(chartPath string, extraArgs ...string) (string, string, error) {
	args := append([]string{helmTemplateSubcmd, "webhook-test", chartPath}, extraArgs...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func runHelmTemplateCLI(chartPath string, extraArgs ...string) string {
	stdout, stderr, err := execHelmTemplateCLI(chartPath, extraArgs...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "helm template %s %v failed: %s", chartPath, extraArgs, stderr)
	return stdout
}

func decodeRenderedDocuments(rendered string) []map[string]any {
	var docs []map[string]any
	for part := range strings.SplitSeq(rendered, "\n---") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		// Skip comment-only chunks.
		hasContent := false
		for line := range strings.SplitSeq(trimmed, "\n") {
			l := strings.TrimSpace(line)
			if l != "" && !strings.HasPrefix(l, "#") && l != "---" {
				hasContent = true
				break
			}
		}
		if !hasContent {
			continue
		}
		jsonBytes, err := sigsyaml.YAMLToJSONStrict([]byte(trimmed))
		ExpectWithOffset(1, err).NotTo(HaveOccurred(), "invalid YAML:\n%s", trimmed)
		var doc map[string]any
		ExpectWithOffset(1, json.Unmarshal(jsonBytes, &doc)).To(Succeed())
		docs = append(docs, doc)
	}
	return docs
}

func findDocByKind(docs []map[string]any, kind string) map[string]any {
	for _, doc := range docs {
		if doc["kind"] == kind {
			return doc
		}
	}
	return nil
}

var _ = Describe("Webhook Admission Settings Integration", func() {
	const testWebhookManifests = `apiVersion: v1
kind: Namespace
metadata:
  name: admission-test-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: admission-test-controller-manager
  namespace: admission-test-system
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
        ports:
        - containerPort: 9443
          name: webhook-server
          protocol: TCP
---
apiVersion: v1
kind: Service
metadata:
  name: admission-test-webhook-service
  namespace: admission-test-system
spec:
  ports:
  - port: 443
    protocol: TCP
    targetPort: 9443
  selector:
    control-plane: controller-manager
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingWebhookConfiguration
metadata:
  name: admission-test-validating-webhook-configuration
  annotations:
    cert-manager.io/inject-ca-from: admission-test-system/admission-test-serving-cert
webhooks:
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: admission-test-webhook-service
      namespace: admission-test-system
      path: /validate-patched
  failurePolicy: Fail
  name: vpatched.kb.io
  namespaceSelector:
    matchLabels:
      pinned: "yes"
  timeoutSeconds: 5
  sideEffects: None
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: admission-test-webhook-service
      namespace: admission-test-system
      path: /validate-unpatched
  failurePolicy: Fail
  name: vunpatched.kb.io
  sideEffects: None
---
apiVersion: admissionregistration.k8s.io/v1
kind: MutatingWebhookConfiguration
metadata:
  name: admission-test-mutating-webhook-configuration
  annotations:
    cert-manager.io/inject-ca-from: admission-test-system/admission-test-serving-cert
webhooks:
- admissionReviewVersions:
  - v1
  clientConfig:
    service:
      name: admission-test-webhook-service
      namespace: admission-test-system
      path: /mutate-foo
  failurePolicy: Fail
  name: mfoo.kb.io
  sideEffects: None
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: admission-test-serving-cert
  namespace: admission-test-system
spec:
  dnsNames:
  - admission-test-webhook-service.admission-test-system.svc
  issuerRef:
    kind: Issuer
    name: admission-test-selfsigned-issuer
  secretName: webhook-server-cert
---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: admission-test-selfsigned-issuer
  namespace: admission-test-system
spec:
  selfSigned: {}
`

	var (
		tmpDir    string
		chartPath string
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "helm-webhook-admission-test-*")
		Expect(err).NotTo(HaveOccurred())

		manifestsFile := filepath.Join(tmpDir, "dist", "install.yaml")
		Expect(os.MkdirAll(filepath.Dir(manifestsFile), 0o755)).To(Succeed())
		Expect(os.WriteFile(manifestsFile, []byte(testWebhookManifests), 0o644)).To(Succeed())

		projectConfig := cfgv3.New()
		Expect(projectConfig.SetProjectName("admission-test")).To(Succeed())
		Expect(projectConfig.SetDomain("test.io")).To(Succeed())

		fs := machinery.Filesystem{
			FS: afero.NewBasePathFs(afero.NewOsFs(), tmpDir),
		}
		scaffolder := scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, "dist")
		scaffolder.InjectFS(fs)
		Expect(scaffolder.Scaffold()).To(Succeed())

		chartPath = filepath.Join(tmpDir, "dist", "chart")
	})

	AfterEach(func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		}
	})

	It("renders configurable timeouts when admission webhooks are added to an existing chart", func() {
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm binary not found on PATH; skipping render-based test")
		}
		regenerationDir := filepath.Join(tmpDir, "regeneration")
		chartDir := filepath.Join(regenerationDir, "dist", "chart")
		manifestsFile := filepath.Join(regenerationDir, "dist", "install.yaml")
		Expect(os.MkdirAll(filepath.Dir(manifestsFile), 0o755)).To(Succeed())

		projectConfig := cfgv3.New()
		Expect(projectConfig.SetProjectName("admission-test")).To(Succeed())
		Expect(projectConfig.SetDomain("test.io")).To(Succeed())
		regenerate := func(manifests string) {
			Expect(os.WriteFile(manifestsFile, []byte(manifests), 0o644)).To(Succeed())
			scaffolder := scaffolds.NewChartScaffolder(projectConfig, false, manifestsFile, "dist")
			scaffolder.InjectFS(machinery.Filesystem{FS: afero.NewBasePathFs(afero.NewOsFs(), regenerationDir)})
			Expect(scaffolder.Scaffold()).To(Succeed())
		}

		By("generating a chart without admission webhook configurations")
		var initial []string
		for part := range strings.SplitSeq(testWebhookManifests, "\n---\n") {
			if !strings.Contains(part, "\nkind: ValidatingWebhookConfiguration\n") &&
				!strings.Contains(part, "\nkind: MutatingWebhookConfiguration\n") {
				initial = append(initial, part)
			}
		}
		regenerate(strings.Join(initial, "\n---\n"))
		helpersPath := filepath.Join(chartDir, "templates", "_helpers.tpl")
		helpers, err := os.ReadFile(helpersPath)
		Expect(err).NotTo(HaveOccurred())
		helpers = append(helpers, []byte("\n{{/* local chart customization */}}\n")...)
		Expect(os.WriteFile(helpersPath, helpers, 0o644)).To(Succeed())

		By("adding admission webhooks and regenerating without force")
		regenerate(strings.Replace(testWebhookManifests, "  timeoutSeconds: 5\n", "", 1))
		preserved, err := os.ReadFile(helpersPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(preserved).To(Equal(helpers))

		By("rendering valid boundary and ordinary timeout values")
		for _, tc := range []struct {
			value string
			want  int
		}{{"1", 1}, {"15", 15}, {"30", 30}} {
			docs := decodeRenderedDocuments(runHelmTemplateCLI(chartDir, setFlag, "webhook.enabled=true",
				setFlag, "webhook.timeoutSeconds="+tc.value))
			for _, kind := range []string{common.KindValidatingWebhook, common.KindMutatingWebhook} {
				doc := findDocByKind(docs, kind)
				Expect(doc).NotTo(BeNil())
				for _, webhook := range doc["webhooks"].([]any) {
					Expect(webhook.(map[string]any)[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", tc.want))
				}
			}
		}

		By("rendering default webhook configuration with the optional timeout unset")
		docs := decodeRenderedDocuments(runHelmTemplateCLI(chartDir, setFlag, "webhook.enabled=true"))
		for _, kind := range []string{common.KindValidatingWebhook, common.KindMutatingWebhook} {
			doc := findDocByKind(docs, kind)
			Expect(doc).NotTo(BeNil())
			for _, webhook := range doc["webhooks"].([]any) {
				Expect(webhook.(map[string]any)).NotTo(HaveKey(appliers.WebhookFieldTimeoutSeconds))
			}
		}
	})

	It("renders valid webhook values and rejects invalid timeoutSeconds via helm CLI", func() {
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm binary not found on PATH; skipping render-based test")
		}

		By("linting the scaffolded chart")
		lintResult := action.NewLint().Run([]string{chartPath}, nil)
		Expect(lintResult.Errors).To(BeEmpty(), "helm lint failed: %v", lintResult.Errors)

		By("rendering with default values.yaml")
		defaultDocs := decodeRenderedDocuments(runHelmTemplateCLI(chartPath))
		vwcDefault := findDocByKind(defaultDocs, common.KindValidatingWebhook)
		Expect(vwcDefault).NotTo(BeNil())
		vwDefaultHooks := vwcDefault["webhooks"].([]any)
		Expect(vwDefaultHooks).To(HaveLen(2))

		patchedDefault := vwDefaultHooks[0].(map[string]any)
		Expect(patchedDefault["namespaceSelector"]).To(Equal(map[string]any{
			webhookIntegrationMatchLabelsKey: map[string]any{"pinned": webhookPinnedVal},
		}))
		Expect(patchedDefault[appliers.WebhookFieldTimeoutSeconds]).To(BeNumerically("==", 5))
		Expect(patchedDefault).NotTo(HaveKey("objectSelector"))
		Expect(patchedDefault).NotTo(HaveKey("matchConditions"))

		unpatchedDefault := vwDefaultHooks[1].(map[string]any)
		Expect(unpatchedDefault).NotTo(HaveKey("namespaceSelector"))
		Expect(unpatchedDefault).NotTo(HaveKey("objectSelector"))
		Expect(unpatchedDefault).NotTo(HaveKey("matchConditions"))
		Expect(unpatchedDefault).NotTo(HaveKey(appliers.WebhookFieldTimeoutSeconds))

		By("rejecting Helm values that conflict with fields already defined in config/")
		_, stderr, err := execHelmTemplateCLI(chartPath, setFlag, "webhook.timeoutSeconds=15")
		Expect(err).To(HaveOccurred())
		Expect(stderr).To(ContainSubstring("webhook.timeoutSeconds conflicts with"))

		By("rejecting invalid timeoutSeconds values via values files and --set flags")
		zeroValuesPath := filepath.Join(tmpDir, "zero-timeout.yaml")
		Expect(os.WriteFile(zeroValuesPath, []byte("webhook:\n  enabled: true\n  timeoutSeconds: 0\n"), 0o644)).To(Succeed())
		floatValuesPath := filepath.Join(tmpDir, "float-timeout.yaml")
		Expect(os.WriteFile(
			floatValuesPath, []byte("webhook:\n  enabled: true\n  timeoutSeconds: 1.5\n"), 0o644,
		)).To(Succeed())

		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "zero via values file", args: []string{"-f", zeroValuesPath}},
			{name: "non-integer float via values file", args: []string{"-f", floatValuesPath}},
			{name: "above max via --set", args: []string{setFlag, "webhook.timeoutSeconds=31"}},
			{name: "string via --set-string", args: []string{setStringFlag, "webhook.timeoutSeconds=15"}},
		} {
			_, stderr, err := execHelmTemplateCLI(chartPath, tc.args...)
			Expect(err).To(HaveOccurred(), "expected %s to fail helm template", tc.name)
			Expect(stderr).To(ContainSubstring("webhook.timeoutSeconds must be an integer between 1 and 30"))
		}

		By("omitting webhook configurations cleanly when webhook.enabled is false")
		disabledDocs := decodeRenderedDocuments(runHelmTemplateCLI(chartPath, setFlag, "webhook.enabled=false",
			setFlag, "webhook.timeoutSeconds=15"))
		Expect(findDocByKind(disabledDocs, common.KindValidatingWebhook)).To(BeNil())
		Expect(findDocByKind(disabledDocs, common.KindMutatingWebhook)).To(BeNil())
	})
})
