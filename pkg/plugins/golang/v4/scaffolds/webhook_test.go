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
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

var _ = Describe("Webhook Incremental Scaffolding", func() {
	var kbc *utils.TestContext

	BeforeEach(func() {
		var err error
		kbc, err = utils.NewTestContext(pluginutil.KubebuilderBinName, "GO111MODULE=on",
			"KUBECONFIG="+filepath.Join(GinkgoT().TempDir(), "missing-kubeconfig"))
		Expect(err).NotTo(HaveOccurred())
		Expect(kbc.Prepare()).To(Succeed())

		By("initializing a project")
		err = kbc.Init(
			"--domain", "test.io",
			"--repo", "test.io/webhooktest",
		)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		By("removing working directory")
		kbc.Destroy()
	})

	Context("When multiple kinds share the same webhook suite", func() {
		It("should register the scheme of every kind in the suite", func() {
			By("creating two APIs in the same group and version, each with a defaulting webhook")
			for _, kind := range []string{"Captain", "FirstMate"} {
				err := kbc.CreateAPI(
					"--group", "crew",
					"--version", "v1",
					"--kind", kind,
					"--resource", "--controller",
					"--make=false",
				)
				Expect(err).NotTo(HaveOccurred())

				err = kbc.CreateWebhook(
					"--group", "crew",
					"--version", "v1",
					"--kind", kind,
					"--defaulting",
					"--make=false",
				)
				Expect(err).NotTo(HaveOccurred())
			}

			By("creating a webhook for an external type in the same version")
			err := kbc.CreateWebhook(
				"--group", "cert-manager.io",
				"--version", "v1",
				"--kind", "Issuer",
				"--defaulting",
				"--external-api-path", "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1",
				// Pin the module, because a newer cert-manager can require a newer Go than the one that runs the tests
				"--external-api-module", "github.com/cert-manager/cert-manager@v1.21.3",
				"--external-api-domain", "cert-manager.io",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying the suite registers the scheme of the local and the external kinds")
			suiteFile := filepath.Join(kbc.Dir, "internal/webhook/v1/webhook_suite_test.go")
			content, err := os.ReadFile(suiteFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("err = crewv1.AddToScheme(scheme.Scheme)"))
			Expect(string(content)).To(ContainSubstring("err = certmanageriov1.AddToScheme(scheme.Scheme)"))
			Expect(strings.Count(string(content), "crewv1.AddToScheme(scheme.Scheme)")).To(Equal(1))

			By("verifying each webhook is registered once directly in main")
			expectUnconditionalWebhookSetup(kbc.Dir,
				"SetupCaptainWebhookWithManager", "SetupFirstMateWebhookWithManager", "SetupIssuerWebhookWithManager")
		})
	})

	Context("When creating webhooks in multiple groups", func() {
		It("should register each webhook once directly in main", func() {
			By("enabling the multigroup layout")
			Expect(kbc.AllowProjectBeMultiGroup()).To(Succeed())

			By("creating APIs and webhooks in different groups")
			resources := []struct {
				group string
				kind  string
			}{
				{group: "crew", kind: "Captain"},
				{group: "ships", kind: "Vessel"},
			}
			for _, resource := range resources {
				Expect(kbc.CreateAPI(
					"--group", resource.group,
					"--version", "v1",
					"--kind", resource.kind,
					"--resource", "--controller",
					"--make=false",
				)).To(Succeed())
				Expect(kbc.CreateWebhook(
					"--group", resource.group,
					"--version", "v1",
					"--kind", resource.kind,
					"--defaulting",
					"--make=false",
				)).To(Succeed())
			}

			expectUnconditionalWebhookSetup(kbc.Dir, "SetupCaptainWebhookWithManager", "SetupVesselWebhookWithManager")
		})
	})

	Context("When creating webhooks incrementally", func() {
		It("should support adding validation to existing defaulting webhook", func() {
			By("creating an API")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestIncremental",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating defaulting webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestIncremental",
				"--defaulting",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("adding validation webhook WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestIncremental",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying both webhooks are present in test file")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testincremental_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("defaulter TestIncrementalDefaulter"))
			Expect(string(content)).To(ContainSubstring("validator TestIncrementalValidator"))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestIncremental under Defaulting Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating or updating TestIncremental under Validating Webhook\""))

			By("verifying incremental scaffolding registers the webhook once directly in main")
			expectUnconditionalWebhookSetup(kbc.Dir, "SetupTestIncrementalWebhookWithManager")
		})

		It("should support adding defaulting to existing validation webhook", func() {
			By("creating an API")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestReverse",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating validation webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestReverse",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("adding defaulting webhook WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestReverse",
				"--defaulting",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying both webhooks are present")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testreverse_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("validator TestReverseValidator"))
			Expect(string(content)).To(ContainSubstring("defaulter TestReverseDefaulter"))

			By("verifying incremental scaffolding registers the webhook once directly in main")
			expectUnconditionalWebhookSetup(kbc.Dir, "SetupTestReverseWebhookWithManager")
		})

		It("should support conversion-only webhooks without defaulting/validation", func() {
			By("creating API v1")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestConversion",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating API v2")
			err = kbc.CreateAPI(
				"--group", "test",
				"--version", "v2",
				"--kind", "TestConversion",
				"--resource=false", "--controller=false",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating conversion webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestConversion",
				"--conversion",
				"--spoke", "v2",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying conversion test context is created")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testconversion_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestConversion under Conversion Webhook\""))
			Expect(string(content)).NotTo(ContainSubstring("defaulter"))
			Expect(string(content)).NotTo(ContainSubstring("validator"))

			By("verifying webhook file was created with minimal setup")
			webhookFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testconversion_webhook.go")
			webhookContent, err := os.ReadFile(webhookFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(webhookContent)).To(ContainSubstring("SetupTestConversionWebhookWithManager"))
			Expect(string(webhookContent)).To(ContainSubstring("NewWebhookManagedBy(mgr, &testv1.TestConversion{})"))
			Expect(string(webhookContent)).To(ContainSubstring("Complete()"))
			Expect(string(webhookContent)).NotTo(ContainSubstring("TestConversionDefaulter"))
			Expect(string(webhookContent)).NotTo(ContainSubstring("TestConversionValidator"))

			By("verifying the conversion webhook is registered once directly in main")
			expectUnconditionalWebhookSetup(kbc.Dir, "SetupTestConversionWebhookWithManager")

			By("verifying e2e test has conversion CA injection check")
			e2eFile := filepath.Join(kbc.Dir, "test/e2e/e2e_test.go")
			e2eContent, err := os.ReadFile(e2eFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(e2eContent)).To(ContainSubstring("CA injection for TestConversion conversion webhook"))

			By("verifying webhook suite test was created")
			suiteFile := filepath.Join(kbc.Dir, "internal/webhook/v1/webhook_suite_test.go")
			_, err = os.Stat(suiteFile)
			Expect(err).NotTo(HaveOccurred(), "Webhook suite test file should exist")
		})

		It("should support multiversion scenario: conversion then defaulting/validation", func() {
			By("creating API v1")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMulti",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating API v2")
			err = kbc.CreateAPI(
				"--group", "test",
				"--version", "v2",
				"--kind", "TestMulti",
				"--resource=false", "--controller=false",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating conversion webhook first")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMulti",
				"--conversion",
				"--spoke", "v2",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("adding defaulting and validation webhooks WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMulti",
				"--defaulting",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying all three webhook types are present")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testmulti_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("defaulter TestMultiDefaulter"))
			Expect(string(content)).To(ContainSubstring("validator TestMultiValidator"))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestMulti under Conversion Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestMulti under Defaulting Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating or updating TestMulti under Validating Webhook\""))

			By("verifying conversion and admission webhooks share one registration directly in main")
			expectUnconditionalWebhookSetup(kbc.Dir, "SetupTestMultiWebhookWithManager")
		})
	})

	Context("When user customizes webhook files", func() {
		It("should preserve customizations when adding new webhook types", func() {
			By("creating an API")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestCustom",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating defaulting webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestCustom",
				"--defaulting",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("simulating user customizations to test file")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testcustom_webhook_test.go")
			testContent, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			By("customizing: renaming variables obj->myObj, oldObj->oldMyObj")
			modified := strings.ReplaceAll(string(testContent), "obj       *testv1.TestCustom", "myObj     *testv1.TestCustom")
			modified = strings.ReplaceAll(modified, "oldObj    *testv1.TestCustom", "oldMyObj  *testv1.TestCustom")
			modified = strings.ReplaceAll(modified, "obj = &testv1.TestCustom{}", "myObj = &testv1.TestCustom{}")
			modified = strings.ReplaceAll(modified, "oldObj = &testv1.TestCustom{}", "oldMyObj = &testv1.TestCustom{}")
			modified = strings.ReplaceAll(modified, "Expect(oldObj)", "Expect(oldMyObj)")
			modified = strings.ReplaceAll(modified, "Expect(obj)", "Expect(myObj)")

			By("customizing: adding custom setup code to BeforeEach")
			customCode := `		// Custom test setup
		myObj.Name = "my-test-object"
		myObj.Namespace = "test-ns"
		oldMyObj.Name = "old-object"
	})`
			modified = strings.Replace(modified, "	})\n\n	AfterEach(func() {", customCode+"\n\n	AfterEach(func() {", 1)

			err = os.WriteFile(testFile, []byte(modified), 0o644)
			Expect(err).NotTo(HaveOccurred())

			By("customizing: adding custom implementation to webhook")
			webhookFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testcustom_webhook.go")
			webhookContent, err := os.ReadFile(webhookFile)
			Expect(err).NotTo(HaveOccurred())

			modifiedWebhook := strings.ReplaceAll(string(webhookContent),
				"// TODO(user): fill in your defaulting logic.",
				`// My custom defaulting logic
	if obj.Spec.Foo == nil {
		value := "defaulted"
		obj.Spec.Foo = &value
	}`)

			By("simulating a renamed package logger from an older scaffold")
			modifiedWebhook = strings.Replace(modifiedWebhook,
				`logf.FromContext(ctx).WithName("testcustom-resource")`, "customLog", 1)
			modifiedWebhook += "\nvar customLog = logf.Log.WithName(\"custom\")\n"

			err = os.WriteFile(webhookFile, []byte(modifiedWebhook), 0o644)
			Expect(err).NotTo(HaveOccurred())

			By("adding validation webhook WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestCustom",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying validator was added to test file")
			testContent, err = os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(testContent)).To(ContainSubstring("validator TestCustomValidator"))
			Expect(string(testContent)).To(ContainSubstring("Context(\"When creating or updating TestCustom under Validating Webhook\""))

			By("verifying user's renamed variables are preserved")
			Expect(string(testContent)).To(ContainSubstring("myObj     *testv1.TestCustom"))
			Expect(string(testContent)).To(ContainSubstring("oldMyObj  *testv1.TestCustom"))

			By("verifying user's custom BeforeEach code is preserved")
			Expect(string(testContent)).To(ContainSubstring("myObj.Name = \"my-test-object\""))
			Expect(string(testContent)).To(ContainSubstring("myObj.Namespace = \"test-ns\""))
			Expect(string(testContent)).To(ContainSubstring("oldMyObj.Name = \"old-object\""))

			By("verifying user's webhook implementation is preserved")
			webhookContent, err = os.ReadFile(webhookFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(webhookContent)).To(ContainSubstring("// My custom defaulting logic"))
			Expect(string(webhookContent)).To(ContainSubstring("obj.Spec.Foo = &value"))

			By("verifying validator implementation was added")
			Expect(string(webhookContent)).To(ContainSubstring("type TestCustomValidator struct"))
			Expect(string(webhookContent)).To(ContainSubstring("func (v *TestCustomValidator) ValidateCreate"))
			Expect(string(webhookContent)).To(ContainSubstring(`customLog.Info("Defaulting for TestCustom")`))
			Expect(strings.Count(string(webhookContent), "logf.FromContext(ctx)")).To(Equal(3))
			Expect(kbc.Make("build")).To(Succeed())
		})

		It("should build, keep user code, and serve both handlers when a webhook is extended", func() {
			const (
				defaultingFlag = "--defaulting"
				validationFlag = "--programmatic-validation"
			)
			steps := map[string][]string{
				"Frigate": {defaultingFlag, validationFlag},
				"Cruiser": {validationFlag, defaultingFlag},
			}
			userCode := map[string][2]string{
				defaultingFlag: {
					"// TODO(user): fill in your defaulting logic.",
					"if obj.Spec.Foo == nil {\n\t\tdefaultFoo := DEFAULT_VALUE\n\t\tobj.Spec.Foo = &defaultFoo\n\t}",
				},
				validationFlag: {
					"// TODO(user): fill in your validation logic upon object creation.",
					"if obj.Spec.Foo != nil && *obj.Spec.Foo == \"not-allowed\" {\n\t\treturn nil, errors.New(VALIDATION_ERR)\n\t}",
				},
			}

			for kind := range steps {
				Expect(kbc.CreateAPI(
					"--group", "ship",
					"--version", "v1",
					"--kind", kind,
					"--resource", "--controller",
					"--make=false",
				)).To(Succeed())
			}

			for kind, options := range steps {
				name := strings.ToLower(kind)
				webhookFile := filepath.Join(kbc.Dir, "internal", "webhook", "v1", name+"_webhook.go")

				defaultExpr := `"set-by-defaulter"`
				validationErrExpr := `"spec.foo value is not allowed"`
				var helperFunc string
				if options[0] == defaultingFlag {
					helperName := name + "DefaultFoo"
					defaultExpr = helperName + "()"
					helperFunc = "func " + helperName + "() string { return \"set-by-defaulter\" }"
				} else {
					helperName := name + "ValidationErr"
					validationErrExpr = helperName + "()"
					helperFunc = "func " + helperName + "() string { return \"spec.foo value is not allowed\" }"
				}

				for i, option := range options {
					By("running create webhook " + option + " for " + kind)
					Expect(kbc.CreateWebhook(
						"--group", "ship",
						"--version", "v1",
						"--kind", kind,
						option,
						"--make=false",
					)).To(Succeed())

					By("filling in the new handler")
					body := strings.ReplaceAll(userCode[option][1], "DEFAULT_VALUE", defaultExpr)
					body = strings.ReplaceAll(body, "VALIDATION_ERR", validationErrExpr)
					Expect(pluginutil.ReplaceInFile(
						webhookFile, userCode[option][0], body,
					)).To(Succeed())

					if option == validationFlag {
						Expect(pluginutil.InsertCode(
							webhookFile, "import (", "\n\t\"errors\"",
						)).To(Succeed())
					}

					if i == 0 {
						By("adding a helper function called by the first handler before extending the webhook")
						Expect(pluginutil.AppendCodeAtTheEnd(
							webhookFile, "\n"+helperFunc+"\n",
						)).To(Succeed())
					}
				}

				By("filling in test cases in the scaffolded test file for " + kind)
				testFile := filepath.Join(kbc.Dir, "internal", "webhook", "v1", name+"_webhook_test.go")
				Expect(pluginutil.InsertCode(
					testFile, "import (", "\n\t\"context\"\n\tmetav1 \"k8s.io/apimachinery/pkg/apis/meta/v1\"",
				)).To(Succeed())

				defaultingTest := strings.ReplaceAll(`It("applies the defaulting webhook", func() {
			obj := &shipv1.KIND{ObjectMeta: metav1.ObjectMeta{Name: "gets-defaults", Namespace: "default"}}
			Expect(k8sClient.Create(context.Background(), obj)).To(Succeed())
			Expect(obj.Spec.Foo).NotTo(BeNil())
			Expect(*obj.Spec.Foo).To(Equal("set-by-defaulter"))
		})`, "KIND", kind)

				validatingTest := strings.ReplaceAll(`It("applies the validating webhook", func() {
			value := "not-allowed"
			obj := &shipv1.KIND{
				ObjectMeta: metav1.ObjectMeta{Name: "gets-rejected", Namespace: "default"},
				Spec:       shipv1.KINDSpec{Foo: &value},
			}
			err := k8sClient.Create(context.Background(), obj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("spec.foo value is not allowed"))
		})`, "KIND", kind)

				Expect(pluginutil.ReplaceInFile(
					testFile,
					"// TODO (user): Add logic for defaulting webhooks",
					defaultingTest,
				)).To(Succeed())

				Expect(pluginutil.ReplaceInFile(
					testFile,
					"// TODO (user): Add logic for validating webhooks",
					validatingTest,
				)).To(Succeed())
			}

			By("building the project and running its tests under envtest")
			Expect(kbc.Make("test")).To(Succeed())
		})

		It("should work when user removes TODO comments", func() {
			By("creating an API")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestNoTODO",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating validation webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestNoTODO",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("simulating user removing TODO comments")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testnotodo_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			modified := strings.ReplaceAll(string(content), "// TODO (user): Add any setup logic common to all tests\n", "")
			modified = strings.ReplaceAll(modified, "// TODO (user): Add any teardown logic common to all tests\n", "")

			err = os.WriteFile(testFile, []byte(modified), 0o644)
			Expect(err).NotTo(HaveOccurred())

			By("adding defaulting webhook WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestNoTODO",
				"--defaulting",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying defaulter was added despite missing TODO comments")
			content, err = os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("defaulter TestNoTODODefaulter"))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestNoTODO under Defaulting Webhook\""))
		})

		It("should support adding defaulting/validation to existing conversion webhook", func() {
			By("creating API v1")
			err := kbc.CreateAPI(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMultiversion",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating API v2")
			err = kbc.CreateAPI(
				"--group", "test",
				"--version", "v2",
				"--kind", "TestMultiversion",
				"--resource", "--controller=false",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating conversion webhook")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMultiversion",
				"--conversion",
				"--spoke", "v2",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying only conversion test context exists initially")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testmultiversion_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestMultiversion under Conversion Webhook\""))
			Expect(string(content)).NotTo(ContainSubstring("defaulter"))
			Expect(string(content)).NotTo(ContainSubstring("validator"))

			By("adding defaulting and validation webhooks WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "test",
				"--version", "v1",
				"--kind", "TestMultiversion",
				"--defaulting",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying all three webhook types are now present")
			content, err = os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("defaulter TestMultiversionDefaulter"))
			Expect(string(content)).To(ContainSubstring("validator TestMultiversionValidator"))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestMultiversion under Conversion Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating TestMultiversion under Defaulting Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating or updating TestMultiversion under Validating Webhook\""))

			By("verifying the webhook implementation imports context")
			webhookFile := filepath.Join(kbc.Dir, "internal/webhook/v1/testmultiversion_webhook.go")
			content, err = os.ReadFile(webhookFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(ContainSubstring(`"context"`))
			Expect(strings.Count(string(content), "logf.FromContext(ctx)")).To(Equal(4))

			By("building and linting the project with all webhook types")
			Expect(kbc.Make("all")).To(Succeed())
			Expect(kbc.Make("lint")).To(Succeed())
		})

		It("should correctly scaffold conversion webhook and storage version marker", func() {
			By("creating API v1")
			err := kbc.CreateAPI(
				"--group", "batch",
				"--version", "v1",
				"--kind", "CronJob",
				"--resource", "--controller",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating defaulting and validation webhooks for v1")
			err = kbc.CreateWebhook(
				"--group", "batch",
				"--version", "v1",
				"--kind", "CronJob",
				"--defaulting",
				"--programmatic-validation",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("creating API v2 without controller")
			err = kbc.CreateAPI(
				"--group", "batch",
				"--version", "v2",
				"--kind", "CronJob",
				"--resource=false", "--controller=false",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("adding conversion webhook to v1 WITHOUT --force")
			err = kbc.CreateWebhook(
				"--group", "batch",
				"--version", "v1",
				"--kind", "CronJob",
				"--conversion",
				"--spoke", "v2",
				"--make=false",
			)
			Expect(err).NotTo(HaveOccurred())

			By("verifying v1 has all three webhook test contexts")
			testFile := filepath.Join(kbc.Dir, "internal/webhook/v1/cronjob_webhook_test.go")
			content, err := os.ReadFile(testFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(content)).To(ContainSubstring("Context(\"When creating CronJob under Defaulting Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating or updating CronJob under Validating Webhook\""))
			Expect(string(content)).To(ContainSubstring("Context(\"When creating CronJob under Conversion Webhook\""))

			By("verifying hub and spoke files were created")
			hubFile := filepath.Join(kbc.Dir, "api/v1/cronjob_conversion.go")
			spokeFile := filepath.Join(kbc.Dir, "api/v2/cronjob_conversion.go")

			_, err = os.Stat(hubFile)
			Expect(err).NotTo(HaveOccurred(), "Hub file should exist")

			_, err = os.Stat(spokeFile)
			Expect(err).NotTo(HaveOccurred(), "Spoke file should exist")

			By("verifying storage version marker was added")
			typesFile := filepath.Join(kbc.Dir, "api/v1/cronjob_types.go")
			typesContent, err := os.ReadFile(typesFile)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(typesContent)).To(ContainSubstring("// +kubebuilder:storageversion"))
		})
	})
})

func expectUnconditionalWebhookSetup(projectDirectory string, setupFunctions ...string) {
	GinkgoHelper()

	mainFile := filepath.Join(projectDirectory, "cmd", "main.go")
	content, err := os.ReadFile(mainFile)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(content)).NotTo(ContainSubstring("ENABLE_WEBHOOKS"))
	Expect(string(content)).NotTo(ContainSubstring("nolint:goconst"))

	parsedFile, err := parser.ParseFile(token.NewFileSet(), mainFile, content, 0)
	Expect(err).NotTo(HaveOccurred())
	var directCalls []string
	for _, declaration := range parsedFile.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "main" {
			continue
		}
		for _, statement := range function.Body.List {
			registration, ok := statement.(*ast.IfStmt)
			if !ok || registration.Init == nil {
				continue
			}
			ast.Inspect(registration.Init, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
					directCalls = append(directCalls, selector.Sel.Name)
				}
				return true
			})
		}
	}
	for _, setupFunction := range setupFunctions {
		Expect(strings.Count(string(content), setupFunction+"(")).To(Equal(1))
		Expect(directCalls).To(ContainElement(setupFunction))
	}
}
