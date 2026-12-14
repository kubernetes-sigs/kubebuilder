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
	"path/filepath"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

var _ machinery.Template = &ControllerTest{}

// ControllerTest scaffolds the file that defines tests for the controller for a CRD or a builtin resource
//

type ControllerTest struct {
	machinery.TemplateMixin
	machinery.MultiGroupMixin
	machinery.BoilerplateMixin
	machinery.ResourceMixin

	Port string
}

// SetTemplateDefaults implements machinery.Template
func (f *ControllerTest) SetTemplateDefaults() error {
	if f.Path == "" {
		if f.MultiGroup && f.Resource.Group != "" {
			f.Path = filepath.Join("internal", "controller", "%[group]", "%[kind]_controller_test.go")
		} else {
			f.Path = filepath.Join("internal", "controller", "%[kind]_controller_test.go")
		}
	}
	f.Path = f.Resource.Replacer().Replace(f.Path)
	log.Info(f.Path)

	f.IfExistsAction = machinery.OverwriteFile

	log.Info("creating import for resource", "resource", f.Resource.Path)
	f.TemplateBody = controllerTestTemplate

	return nil
}

const controllerTestTemplate = `{{ .Boilerplate }}

{{if and .MultiGroup .Resource.Group }}
package {{ .Resource.PackageName }}
{{else}}
package controller
{{end}}

import (
	"context"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	{{ if not (isEmptyStr .Resource.Path) -}}
	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
)

var _ = Describe("{{ .Resource.Kind }} controller", func() {
	Context("{{ .Resource.Kind }} controller test", func() {

		const {{ .Resource.Kind }}Name = "test-{{ lower .Resource.Kind }}"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:      {{ .Resource.Kind }}Name,
				Namespace: {{ .Resource.Kind }}Name,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      {{ .Resource.Kind }}Name,
			Namespace: {{ .Resource.Kind }}Name,
		}
		{{ lower .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}

		SetDefaultEventuallyTimeout(2 * time.Minute)
		SetDefaultEventuallyPollingInterval(time.Second)

		BeforeEach(func() {
			By("Creating the Namespace to perform the tests")
			err := k8sClient.Create(ctx, namespace);
			Expect(err).NotTo(HaveOccurred())

			By("Setting the Image ENV VAR which stores the Operand image")
			previousImage, imageWasSet := os.LookupEnv("{{ upper .Resource.Kind }}_IMAGE")
			DeferCleanup(func() {
				By("Restoring the Image ENV VAR to its previous value")
				if imageWasSet {
					Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", previousImage)).To(Succeed())
					return
				}
				Expect(os.Unsetenv("{{ upper .Resource.Kind }}_IMAGE")).To(Succeed())
			})
			err= os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image:test")
			Expect(err).NotTo(HaveOccurred())

			By("creating the custom resource for the Kind {{ .Resource.Kind }}")
			err = k8sClient.Get(ctx, typeNamespacedName, {{ lower .Resource.Kind }})
			if err != nil && errors.IsNotFound(err) {
				// Let's mock our custom resource at the same way that we would
				// apply on the cluster the manifest under config/samples
				{{ lower .Resource.Kind }} = &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
					ObjectMeta: metav1.ObjectMeta{
						Name:      {{ .Resource.Kind }}Name,
						Namespace: namespace.Name,
					},
					Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
						Size: new(int32(1)),
						{{ if not (isEmptyStr .Port) -}}
						ContainerPort: {{ .Port }},
						{{- end }}
					},
				}

				err = k8sClient.Create(ctx, {{ lower .Resource.Kind }})
				Expect(err).NotTo(HaveOccurred())
			}
		})

		AfterEach(func() {
			By("removing the custom resource for the Kind {{ .Resource.Kind }}")
			found := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			err := k8sClient.Get(ctx, typeNamespacedName, found)
			Expect(err).To(Or(Succeed(), Satisfy(errors.IsNotFound)))
			if err == nil {
				By("Removing the finalizer, because envtest runs no controller to remove it")
				found.Finalizers = nil
				Expect(k8sClient.Update(ctx, found)).To(Succeed())
				Expect(k8sClient.Delete(ctx, found)).To(Succeed())
			}

			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Deployment, because envtest has no garbage collector to delete it")
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      {{ .Resource.Kind }}Name,
					Namespace: namespace.Name,
				},
			}
			Expect(k8sClient.Delete(ctx, deployment)).To(Or(Succeed(), Satisfy(errors.IsNotFound)))

			// TODO(user): Attention if you improve this code by adding other context test you MUST
			// be aware of the current delete namespace limitations.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace to perform the tests")
			_ = k8sClient.Delete(ctx, namespace);
		})

		It("should successfully reconcile a custom resource for {{ .Resource.Kind }}", func() {
			By("Checking if the custom resource was successfully created")
			Eventually(func(g Gomega) {
				found := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			}).Should(Succeed())

			By("Reconciling the custom resource created")
			{{ lower .Resource.Kind }}Reconciler := &{{ .Resource.Kind }}Reconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("Checking if Deployment was successfully created in the reconciliation")
			Eventually(func(g Gomega) {
				found := &appsv1.Deployment{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			}).Should(Succeed())

			// The Pods have the version label. The selector does not, because it cannot change after
			// the Deployment is created, and it has the instance label, so that the Pods of two {{ .Resource.Kind }}s
			// in the same namespace are kept apart.
			By("Checking the labels of the Deployment")
			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "test"))
			Expect(deployment.Spec.Selector.MatchLabels).NotTo(HaveKey("app.kubernetes.io/version"))
			Expect(deployment.Spec.Selector.MatchLabels).To(
				HaveKeyWithValue("app.kubernetes.io/instance", {{ .Resource.Kind }}Name))

			By("Reconciling the custom resource again")
			_, err = {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("Checking the latest Status Condition added to the {{ .Resource.Kind }} instance")
			Expect(k8sClient.Get(ctx, typeNamespacedName, {{ lower .Resource.Kind }})).To(Succeed())
			var conditions []metav1.Condition
			Expect({{ lower .Resource.Kind }}.Status.Conditions).To(ContainElement(
				HaveField("Type", Equal(typeAvailable{{ .Resource.Kind }})), &conditions))
			Expect(conditions).To(HaveLen(1), "Multiple conditions of type %s", typeAvailable{{ .Resource.Kind }})
			Expect(conditions[0].Status).To(Equal(metav1.ConditionTrue), "condition %s", typeAvailable{{ .Resource.Kind }})
			Expect(conditions[0].Reason).To(Equal(reasonReconciling), "condition %s", typeAvailable{{ .Resource.Kind }})
		})

	})

	// This Context uses its own Namespace and {{ .Resource.Kind }}, which another finalizer keeps until the spec ends
	Context("when the {{ .Resource.Kind }} is already being deleted", func() {
		const {{ .Resource.Kind }}Name = "test-{{ lower .Resource.Kind }}-deleting"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: {{ .Resource.Kind }}Name,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      {{ .Resource.Kind }}Name,
			Namespace: {{ .Resource.Kind }}Name,
		}

		It("should not add the finalizer, because the API server rejects it", func() {
			By("Creating the Namespace to perform the tests")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Creating a {{ .Resource.Kind }} with another finalizer, and deleting it")
			{{ lower .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
				ObjectMeta: metav1.ObjectMeta{
					Name:       {{ .Resource.Kind }}Name,
					Namespace:  namespace.Name,
					Finalizers: []string{"example.com/hold"},
				},
				Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
					Size: new(int32(1)),
					{{ if not (isEmptyStr .Port) -}}
					ContainerPort: {{ .Port }},
					{{- end }}
				},
			}
			Expect(k8sClient.Create(ctx, {{ lower .Resource.Kind }})).To(Succeed())
			DeferCleanup(func() {
				By("Removing the other finalizer, so that the {{ .Resource.Kind }} is deleted")
				found := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
				found.Finalizers = nil
				Expect(k8sClient.Update(ctx, found)).To(Succeed())
				_ = k8sClient.Delete(ctx, namespace)
			})
			Expect(k8sClient.Delete(ctx, {{ lower .Resource.Kind }})).To(Succeed())

			By("Reconciling the {{ .Resource.Kind }}")
			{{ lower .Resource.Kind }}Reconciler := &{{ .Resource.Kind }}Reconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())

			By("Checking that the controller did not add its finalizer")
			found := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			Expect(found.Finalizers).To(ConsistOf("example.com/hold"))
		})
	})

	Context("when building the Deployment of a {{ .Resource.Kind }}", func() {
		It("should leave the version label out when the image has no tag", func() {
			GinkgoT().Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image")

			{{ lower .Resource.Kind }}Reconciler := &{{ .Resource.Kind }}Reconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			{{ lower .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-{{ lower .Resource.Kind }}",
				},
				Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
					Size: new(int32(1)),
					{{ if not (isEmptyStr .Port) -}}
					ContainerPort: {{ .Port }},
					{{- end }}
				},
			}
			deployment, err := {{ lower .Resource.Kind }}Reconciler.deploymentFor{{ .Resource.Kind }}({{ lower .Resource.Kind }})

			Expect(err).NotTo(HaveOccurred())
			Expect(deployment.Spec.Template.Spec.Containers).To(ContainElement(HaveField("Image", "example.com/image")))
			Expect(deployment.Spec.Template.Labels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should give two {{ .Resource.Kind }}s with long names labels that do not match each other", func() {
			// Both names are longer than the 63 characters of a label value, and they differ only after them
			longName := "test-{{ lower .Resource.Kind }}-with-a-name-longer-than-the-63-characters-of-a-label-value"
			primary := labelsFor{{ .Resource.Kind }}(longName + "-primary")
			replica := labelsFor{{ .Resource.Kind }}(longName + "-replica")

			Expect(validation.IsValidLabelValue(primary["app.kubernetes.io/instance"])).To(BeEmpty())
			Expect(validation.IsValidLabelValue(replica["app.kubernetes.io/instance"])).To(BeEmpty())
			Expect(primary).NotTo(Equal(replica))
		})

		// The Pods have the version label only when the image has a tag that is a valid label value
		DescribeTable("should use the tag of the image as the version label",
			func(image, tag string) {
				version, found := versionLabelFor{{ .Resource.Kind }}(image)
				Expect(found).To(BeTrue())
				Expect(version).To(Equal(tag))
			},
			Entry("image with a tag", "example.com/image:test", "test"),
			Entry("image with a tag and a digest", "example.com/image:test@sha256:"+strings.Repeat("a", 64), "test"),
			Entry("registry with a port and a tag", "example.com:5000/image:test", "test"),
		)

		DescribeTable("should find no version label",
			func(image string) {
				_, found := versionLabelFor{{ .Resource.Kind }}(image)
				Expect(found).To(BeFalse())
			},
			Entry("image without a tag", "example.com/image"),
			Entry("image with only a digest", "example.com/image@sha256:"+strings.Repeat("a", 64)),
			Entry("registry with a port and no tag", "example.com:5000/image"),
			Entry("tag that is not a valid label value", "example.com/image:_dev"),
			Entry("tag longer than 63 characters", "example.com/image:"+strings.Repeat("a", 64)),
		)
	})
})
`
