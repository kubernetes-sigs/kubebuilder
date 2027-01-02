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

package controllers

import (
	log "log/slog"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var _ machinery.Template = &ControllerTest{}

// ControllerTest scaffolds a controller test.
type ControllerTest struct {
	machinery.TemplateMixin
	machinery.MultiGroupMixin
	machinery.BoilerplateMixin
	machinery.ResourceMixin

	// Force overwrites an existing controller test.
	Force bool

	// ControllerName defaults to the lowercase kind.
	ControllerName string
}

// ReconcilerName returns the name of the reconciler struct under test.
func (f *ControllerTest) ReconcilerName() string {
	return resource.NormalizeReconcilerName(f.ControllerName, f.Resource.Kind)
}

// Description identifies the controller in test output.
func (f *ControllerTest) Description() string {
	description := f.Resource.Kind + " Controller"
	if f.ControllerName != "" && f.ControllerName != resource.DefaultControllerName(f.Resource.Kind) {
		description += " (" + f.ControllerName + ")"
	}
	return description
}

// SetTemplateDefaults implements machinery.Template
func (f *ControllerTest) SetTemplateDefaults() error {
	if f.Path == "" {
		f.Path = controllerPath(f.MultiGroup, f.Resource.Group, controllerFileStem(f.ControllerName)+"_test.go")
	}

	f.Path = f.Resource.Replacer().Replace(f.Path)
	log.Info(f.Path)

	f.TemplateBody = controllerTestTemplate

	if f.Force {
		f.IfExistsAction = machinery.OverwriteFile
	}

	return nil
}

const controllerTestTemplate = `{{ .Boilerplate }}

{{if and .MultiGroup .Resource.Group }}
package {{ .Resource.PackageName }}
{{else}}
package controller
{{end}}

import (
	. "github.com/onsi/ginkgo/v2"
	{{ if .Resource.HasAPI -}}

	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	{{ if not (isEmptyStr .Resource.Path) -}}
	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
	{{- end }}
)

var _ = Describe("{{ .Description }}", func() {
	Context("When reconciling a resource", func() {
		{{ if .Resource.HasAPI -}}
		var typeNamespacedName types.NamespacedName

		BeforeEach(func(ctx SpecContext) {
			const (
				resourceNamePrefix = "test-resource-"
				resourceNamespace = "default"
			)

			By("creating the custom resource for the Kind {{ .Resource.Kind }}")
			resource := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: resourceNamePrefix,
				},
				// TODO(user): Specify other spec details if needed.
			}
			namespaced, err := k8sClient.IsObjectNamespaced(resource)
			Expect(err).NotTo(HaveOccurred(),
				"If the {{ .Resource.Kind }} CRD is missing, run 'make manifests' to generate it in config/crd/bases.")

			if namespaced {
				resource.Namespace = resourceNamespace
			}
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			typeNamespacedName = types.NamespacedName{Name: resource.Name, Namespace: resource.Namespace}

			DeferCleanup(func(ctx SpecContext) {
				By("deleting the {{ .Resource.Kind }} resource")
				// By default, envtest does not run the Kubernetes garbage collector.
				// TODO(user): Remove any finalizers your controller adds and delete resources it creates.
				// See https://book.kubebuilder.io/reference/envtest.html#testing-considerations
				Expect(k8sClient.Delete(ctx, resource)).To(Or(Succeed(), Satisfy(apierrors.IsNotFound)))
			})
		})

		{{- end }}
		It("should successfully reconcile the resource", func({{ if .Resource.HasAPI }}ctx SpecContext{{ end }}) {
			{{ if .Resource.HasAPI -}}
			By("Reconciling the created resource")
			controllerReconciler := &{{ .ReconcilerName }}{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			{{- end }}
			// TODO(user): Add more specific assertions depending on your controller's reconciliation logic.
			// Example: If you expect a certain status condition after reconciliation, verify it here.
		})
	})
})
`
