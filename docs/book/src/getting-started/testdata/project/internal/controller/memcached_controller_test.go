/*
Copyright 2026 The Kubernetes authors.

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

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	cachev1alpha1 "example.com/memcached/api/v1alpha1"
)

var _ = Describe("Memcached Controller", func() {
	Context("When reconciling a resource", func() {
		var typeNamespacedName types.NamespacedName

		BeforeEach(func(ctx SpecContext) {
			const (
				resourceNamePrefix = "test-resource-"
				resourceNamespace  = "default"
			)

			By("creating the custom resource for the Kind Memcached")
			resource := &cachev1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: resourceNamePrefix,
				},
				Spec: cachev1alpha1.MemcachedSpec{
					Size: new(int32(1)),
				},
			}
			namespaced, err := k8sClient.IsObjectNamespaced(resource)
			Expect(err).NotTo(HaveOccurred(),
				"If the Memcached CRD is missing, run 'make manifests' to generate it in config/crd/bases.")

			if namespaced {
				resource.Namespace = resourceNamespace
			}
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			typeNamespacedName = types.NamespacedName{Name: resource.Name, Namespace: resource.Namespace}

			DeferCleanup(func(ctx SpecContext) {
				By("deleting the Memcached resource")
				// By default, envtest does not run the Kubernetes garbage collector.
				// TODO(user): Remove any finalizers your controller adds and delete resources it creates.
				// See https://book.kubebuilder.io/reference/envtest.html#testing-considerations
				Expect(k8sClient.Delete(ctx, resource)).To(Or(Succeed(), Satisfy(apierrors.IsNotFound)))
			})
		})
		It("should successfully reconcile the resource", func(ctx SpecContext) {
			By("Reconciling the created resource")
			controllerReconciler := &MemcachedReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			By("Checking if Deployment was successfully created in the reconciliation")
			Eventually(func(g Gomega) {
				found := &appsv1.Deployment{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			}).Should(Succeed())

			By("Reconciling the custom resource again")
			_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("Checking the latest Status Condition added to the Memcached instance")
			memcached := &cachev1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, memcached)).To(Succeed())
			var conditions []metav1.Condition
			Expect(memcached.Status.Conditions).To(ContainElement(
				HaveField("Type", Equal(typeAvailableMemcached)), &conditions))
			Expect(conditions).To(HaveLen(1), "Multiple conditions of type %s", typeAvailableMemcached)
			Expect(conditions[0].Status).To(Equal(metav1.ConditionTrue), "condition %s", typeAvailableMemcached)
			Expect(conditions[0].Reason).To(Equal(reasonReconciling), "condition %s", typeAvailableMemcached)
		})
	})
})
