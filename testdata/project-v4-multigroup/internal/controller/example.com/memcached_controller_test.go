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

package examplecom

import (
	"context"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	examplecomv1alpha1 "sigs.k8s.io/kubebuilder/testdata/project-v4-multigroup/api/example.com/v1alpha1"
)

// These specs test the reconcile logic of the Memcached controller against a real API server, started by
// envtest in suite_test.go. In a cluster, the manager calls Reconcile every time the Memcached or the
// Deployment it owns changes (see SetupWithManager). Here, no manager runs, so each spec calls
// Reconcile itself and then checks what the controller did: the Deployment it created or updated,
// and the conditions it reported on the status of the Memcached.
//
// envtest runs only the API server and etcd. There is no Deployment controller, so no ReplicaSet or
// Pod is ever created and the Deployment status stays empty unless a spec sets it, as the Deployment
// controller does in a cluster. There is no garbage collector either, so a Namespace is never fully
// deleted. That is why the specs below share one Memcached and its Deployment, and run in order.
// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
var _ = Describe("Memcached controller", func() {
	Context("when reconciling a Memcached", Ordered, func() {
		const MemcachedName = "test-memcached"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: MemcachedName,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      MemcachedName,
			Namespace: MemcachedName,
		}

		var memcachedReconciler *MemcachedReconciler

		// recorder keeps the Events that the controller raises, so that the specs can check them
		var recorder *events.FakeRecorder

		// reconcileMemcached runs one reconcile, as the manager does in a cluster after each change of the
		// Memcached or its Deployment. A reconcile must be idempotent: calling it again with the same
		// state must give the same result, so the specs can call it as many times as they need.
		reconcileMemcached := func() {
			GinkgoHelper()
			By("Reconciling the Memcached")
			_, err := memcachedReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
		}

		// getDeployment returns the Deployment of the Memcached
		getDeployment := func() *appsv1.Deployment {
			GinkgoHelper()
			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			return deployment
		}

		// setDeploymentStatus writes the status that the Deployment controller reports in a cluster once
		// it has observed the latest spec of the Deployment: status.observedGeneration reaches
		// metadata.generation, and the Available and Progressing conditions describe its Pods.
		// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
		setDeploymentStatus := func(available, progressing corev1.ConditionStatus, progressingReason string) {
			GinkgoHelper()
			deployment := getDeployment()
			deployment.Status.ObservedGeneration = deployment.Generation
			deployment.Status.Conditions = []appsv1.DeploymentCondition{
				{Type: appsv1.DeploymentAvailable, Status: available, Reason: "SetByTest"},
				{Type: appsv1.DeploymentProgressing, Status: progressing, Reason: progressingReason},
			}
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
		}

		// expectCondition checks the status and reason of a condition of the Memcached. Conditions are how
		// users and tools, such as kubectl wait, see the state of the Memcached. The check also makes sure
		// that the condition records the generation of the Memcached it was set from, so that a reader can
		// tell whether the condition is about the latest spec. See the condition types in conditions.go.
		expectCondition := func(conditionType string, status metav1.ConditionStatus, reason string) {
			GinkgoHelper()
			found := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			condition := meta.FindStatusCondition(found.Status.Conditions, conditionType)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(status))
			Expect(condition.Reason).To(Equal(reason))
			Expect(condition.ObservedGeneration).To(Equal(found.Generation))
		}

		BeforeAll(func() {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			// The controller reads the Operand image from this environment variable, which is set on
			// the manager in config/manager/manager.yaml. The tag "test" becomes the version label.
			By("Setting the MEMCACHED_IMAGE environment variable with the Operand image")
			Expect(os.Setenv("MEMCACHED_IMAGE", "example.com/image:test")).To(Succeed())

			// Let's mock our custom resource in the same way that we would apply on the cluster
			// the manifest under config/samples
			By("Creating the Memcached, as config/samples does")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
				Spec: examplecomv1alpha1.MemcachedSpec{
					Size:          new(int32(1)),
					ContainerPort: 11211,
				},
			}
			Expect(k8sClient.Create(ctx, memcached)).To(Succeed())

			// The reconciler uses the same client and scheme as the manager would give it. The fake
			// recorder replaces the Event recorder of the manager.
			recorder = events.NewFakeRecorder(10)
			memcachedReconciler = &MemcachedReconciler{
				Client:   k8sClient,
				Scheme:   k8sClient.Scheme(),
				Recorder: recorder,
			}
		})

		AfterAll(func() {
			// The last spec deletes the Memcached. If a spec failed before it, delete the Memcached here.
			By("Deleting the Memcached, if a spec did not delete it")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
			}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, memcached))).To(Succeed())

			// TODO(user): Attention if you improve this code by adding other context test you MUST
			// be aware of the current delete namespace limitations: envtest has no namespace
			// controller, so this Namespace stays Terminating and its name cannot be used again.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())

			By("Removing the MEMCACHED_IMAGE environment variable")
			Expect(os.Unsetenv("MEMCACHED_IMAGE")).To(Succeed())
		})

		It("should create a Deployment that runs the Operand image", func() {
			// The first reconcile adds the finalizer, sets the conditions as Unknown and creates the
			// Deployment. The version label is not in the selector, because a selector cannot change.
			reconcileMemcached()

			deployment := getDeployment()
			Expect(deployment.Spec.Replicas).To(HaveValue(Equal(int32(1))))
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:test"))
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "test"))
			Expect(deployment.Spec.Selector.MatchLabels).NotTo(HaveKey("app.kubernetes.io/version"))
			Expect(deployment.Spec.Selector.MatchLabels).To(HaveKeyWithValue("app.kubernetes.io/instance", MemcachedName))
		})

		It("should report Available and Progressing as Unknown until the Deployment reports its status", func() {
			// The Deployment exists, but no Deployment controller has observed it yet, so the
			// controller cannot know whether its Pods run
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionUnknown, reasonReconciling)
			expectCondition(typeProgressing, metav1.ConditionUnknown, reasonDeploymentNotObserved)
		})

		It("should report Available as False while the Deployment is not available", func() {
			By("Setting the Deployment as not available, as when its Pods cannot pull the image")
			setDeploymentStatus(corev1.ConditionFalse, corev1.ConditionTrue, "ReplicaSetUpdated")
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionFalse, reasonDeploymentUnavailable)
		})

		It("should report Available as True once the Deployment is available", func() {
			By("Setting the Deployment as available, as when its Pods are running")
			setDeploymentStatus(corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		It("should not update the Deployment when nothing changed", func() {
			// The controller sets only the fields it owns and keeps the values that the API server
			// defaults, so a reconcile without changes does not change the Deployment: its
			// resourceVersion stays the same, and no new reconcile is triggered.
			resourceVersion := getDeployment().ResourceVersion
			reconcileMemcached()

			Expect(getDeployment().ResourceVersion).To(Equal(resourceVersion))
		})

		It("should roll out the new image when the Operand image changes", func() {
			// A new release of the Operator changes the Operand image of the manager. The controller
			// updates the Pod template, and the Deployment rolls out new Pods with the new image.
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#updating-a-deployment
			By("Changing the MEMCACHED_IMAGE environment variable, as a new release of the Operator does")
			Expect(os.Setenv("MEMCACHED_IMAGE", "example.com/image:v2")).To(Succeed())
			reconcileMemcached()

			deployment := getDeployment()
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:v2"))
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "v2"))
			Expect(deployment.Spec.Selector.MatchLabels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should remove the version label when the new image has no tag", func() {
			// An image without a tag, such as busybox, has no version to show. The controller must
			// not fail on it, and removes the version label that the previous image had.
			By("Changing the MEMCACHED_IMAGE environment variable to an image without a tag")
			Expect(os.Setenv("MEMCACHED_IMAGE", "example.com/image")).To(Succeed())
			reconcileMemcached()

			deployment := getDeployment()
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image"))
			Expect(deployment.Labels).NotTo(HaveKey("app.kubernetes.io/version"))
			Expect(deployment.Spec.Template.Labels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should report Progressing as Unknown until the Deployment controller observes the new image", func() {
			// The update raised the metadata.generation of the Deployment. Until its
			// status.observedGeneration catches up, its Progressing condition is about the previous
			// rollout, so the controller does not copy it. The old Pods keep running, so the
			// Memcached stays Available.
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(typeProgressing, metav1.ConditionUnknown, reasonDeploymentNotObserved)
		})

		It("should report Progressing as False when the new image cannot roll out in time", func() {
			// When the new Pods do not become ready within progressDeadlineSeconds, the Deployment
			// controller sets Progressing to False with reason ProgressDeadlineExceeded
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
			By("Setting the Deployment as still available but not progressing, as when the old Pods keep " +
				"running and the new Pods cannot pull the image")
			setDeploymentStatus(corev1.ConditionTrue, corev1.ConditionFalse, "ProgressDeadlineExceeded")
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(typeProgressing, metav1.ConditionFalse, "ProgressDeadlineExceeded")
		})

		It("should revert direct changes to the fields it owns and keep the others", func() {
			// The Memcached is the source of truth for the fields that the controller owns. A change made
			// directly to the Deployment, for example with kubectl edit, is reverted on the next
			// reconcile. The fields that the controller does not own, such as other labels and the
			// annotations, are kept.
			By("Changing the Deployment directly")
			deployment := getDeployment()
			image := deployment.Spec.Template.Spec.Containers[0].Image
			deployment.Spec.Template.Spec.Containers[0].Image = "example.com/image:changed"
			deployment.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways
			deployment.Labels["app.kubernetes.io/managed-by"] = "changed"
			deployment.Labels["example.com/team"] = "operand"
			deployment.Spec.Template.Annotations = map[string]string{"example.com/restartedAt": "now"}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			reconcileMemcached()

			deployment = getDeployment()
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal(image))
			Expect(deployment.Spec.Template.Spec.Containers[0].ImagePullPolicy).To(Equal(corev1.PullIfNotPresent))
			Expect(deployment.Labels).To(HaveKeyWithValue("app.kubernetes.io/managed-by",
				labelsForMemcached(MemcachedName)["app.kubernetes.io/managed-by"]))
			Expect(deployment.Labels).To(HaveKeyWithValue("example.com/team", "operand"))
			Expect(deployment.Spec.Template.Annotations).To(HaveKeyWithValue("example.com/restartedAt", "now"))
		})

		It("should scale the Deployment and report the new generation when the size changes", func() {
			// Every change of the spec raises the metadata.generation of the Memcached. The conditions
			// record that new generation once the controller reconciles it.
			By("Changing the size of the Memcached")
			memcached := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, memcached)).To(Succeed())
			memcached.Spec.Size = new(int32(2))
			Expect(k8sClient.Update(ctx, memcached)).To(Succeed())
			reconcileMemcached()

			Expect(getDeployment().Spec.Replicas).To(HaveValue(Equal(int32(2))))

			By("Setting the Deployment as available with the new size")
			setDeploymentStatus(corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcileMemcached()

			expectCondition(typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		It("should apply a new container port of the Memcached", func() {
			By("Changing the container port of the Memcached")
			memcached := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, memcached)).To(Succeed())
			// Use the next port, or the previous one when the port is the highest valid port
			newPort := memcached.Spec.ContainerPort + 1
			if newPort > 65535 {
				newPort = memcached.Spec.ContainerPort - 1
			}
			memcached.Spec.ContainerPort = newPort
			Expect(k8sClient.Update(ctx, memcached)).To(Succeed())
			reconcileMemcached()

			ports := getDeployment().Spec.Template.Spec.Containers[0].Ports
			Expect(ports).To(HaveLen(1))
			Expect(ports[0].ContainerPort).To(Equal(newPort))
			Expect(ports[0].Protocol).To(Equal(corev1.ProtocolTCP))
		})

		It("should run the finalizer operations and let the Memcached be deleted", func() {
			// The first reconcile added a finalizer to the Memcached. Deleting the Memcached only sets its
			// metadata.deletionTimestamp: the API server keeps it until the controller has run its
			// finalizer operations and removed the finalizer.
			// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/
			By("Deleting the Memcached")
			found := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			Expect(found.Finalizers).To(ContainElement(memcachedFinalizer))
			Expect(k8sClient.Delete(ctx, found)).To(Succeed())
			reconcileMemcached()

			By("Checking the Event raised by the finalizer operations")
			Expect(recorder.Events).To(Receive(ContainSubstring(reasonFinalizing)))

			By("Checking that the Memcached is deleted once its finalizer is removed")
			err := k8sClient.Get(ctx, typeNamespacedName, found)
			Expect(apierrors.IsNotFound(err)).To(BeTrue())

			// The finalizer operations do not delete the Deployment: the Memcached is its controller owner,
			// so in a cluster the garbage collector deletes it (cascading deletion). envtest has no
			// garbage collector, so the Deployment stays here, and the spec checks its owner instead.
			// More info: https://kubernetes.io/docs/concepts/architecture/garbage-collection/#cascading-deletion
			By("Checking that the Memcached owns the Deployment, so that Kubernetes deletes it")
			ownerReference := metav1.GetControllerOf(getDeployment())
			Expect(ownerReference).NotTo(BeNil())
			Expect(ownerReference.Kind).To(Equal("Memcached"))
			Expect(ownerReference.Name).To(Equal(MemcachedName))
		})
	})

	// This Context uses a new Memcached in its own Namespace, because the Deployment must not exist yet
	Context("when the MEMCACHED_IMAGE environment variable is not set", Ordered, func() {
		const MemcachedName = "test-memcached-without-image"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: MemcachedName,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      MemcachedName,
			Namespace: MemcachedName,
		}

		BeforeAll(func() {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Removing the MEMCACHED_IMAGE environment variable, so the Deployment cannot be defined")
			Expect(os.Unsetenv("MEMCACHED_IMAGE")).To(Succeed())

			// Let's mock our custom resource in the same way that we would apply on the cluster
			// the manifest under config/samples
			By("Creating the Memcached, as config/samples does")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
				Spec: examplecomv1alpha1.MemcachedSpec{
					Size:          new(int32(1)),
					ContainerPort: 11211,
				},
			}
			Expect(k8sClient.Create(ctx, memcached)).To(Succeed())
		})

		AfterAll(func() {
			By("Deleting the Memcached")
			found := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			Expect(k8sClient.Delete(ctx, found)).To(Succeed())

			// TODO(user): Attention if you improve this code by adding other context test you MUST
			// be aware of the current delete namespace limitations.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())
		})

		It("should report Available and Progressing as False because the Deployment cannot be created", func() {
			// Without the Operand image, the controller cannot define the Deployment. Reconcile
			// returns the error, so that the manager runs it again with a backoff, and the conditions
			// tell users why nothing runs.
			By("Reconciling the Memcached")
			memcachedReconciler := &MemcachedReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := memcachedReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())

			found := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			for _, conditionType := range []string{typeAvailable, typeProgressing} {
				condition := meta.FindStatusCondition(found.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal(reasonDeploymentCreateFailed))
				Expect(condition.ObservedGeneration).To(Equal(found.Generation))
			}
		})
	})

	// A Deployment with the name of the Memcached exists, but the Memcached does not control it,
	// for example because it was created by hand. The controller must not change it or
	// take it over.
	Context("when a Deployment that the Memcached does not control has its name", Ordered, func() {
		const MemcachedName = "test-memcached-not-controlled"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: MemcachedName,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      MemcachedName,
			Namespace: MemcachedName,
		}

		BeforeAll(func() {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Setting the MEMCACHED_IMAGE environment variable with the Operand image")
			Expect(os.Setenv("MEMCACHED_IMAGE", "example.com/image:test")).To(Succeed())

			By("Creating a Deployment with the name of the Memcached, without an ownerRef")
			name := "memcached-created-by-hand"
			labels := map[string]string{"app": name}
			container := corev1.Container{Name: name, Image: "example.com/other:1"}
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
				Spec: appsv1.DeploymentSpec{
					Selector: &metav1.LabelSelector{MatchLabels: labels},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: labels},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{container},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, deployment)).To(Succeed())

			// Let's mock our custom resource in the same way that we would apply on the cluster
			// the manifest under config/samples
			By("Creating the Memcached, as config/samples does")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
				Spec: examplecomv1alpha1.MemcachedSpec{
					Size:          new(int32(1)),
					ContainerPort: 11211,
				},
			}
			Expect(k8sClient.Create(ctx, memcached)).To(Succeed())
		})

		AfterAll(func() {
			By("Deleting the Memcached")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
			}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, memcached))).To(Succeed())

			// TODO(user): Attention if you improve this code by adding other context test you MUST
			// be aware of the current delete namespace limitations.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())

			By("Removing the MEMCACHED_IMAGE environment variable")
			Expect(os.Unsetenv("MEMCACHED_IMAGE")).To(Succeed())
		})

		It("should not change the Deployment and report Available and Progressing as False", func() {
			By("Reconciling the Memcached")
			memcachedReconciler := &MemcachedReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := memcachedReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())

			By("Checking that the Deployment was not changed")
			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/other:1"))
			Expect(metav1.GetControllerOf(deployment)).To(BeNil())

			// The Deployment does not run the Operand of the Memcached, so the Memcached is not available
			By("Checking that the Memcached reports why the Deployment cannot be updated")
			found := &examplecomv1alpha1.Memcached{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, found)).To(Succeed())
			for _, conditionType := range []string{typeAvailable, typeProgressing} {
				condition := meta.FindStatusCondition(found.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal(reasonDeploymentUpdateFailed))
			}
		})
	})

	// An older version of this controller added the version label to the selector of the Deployment.
	// A selector cannot change, so the controller keeps that label in the Pod template, and a new
	// image still rolls out.
	Context("when the Deployment has the version label in its selector", Ordered, func() {
		const MemcachedName = "test-memcached-old-selector"

		ctx := context.Background()

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: MemcachedName,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      MemcachedName,
			Namespace: MemcachedName,
		}

		BeforeAll(func() {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Setting the MEMCACHED_IMAGE environment variable with the Operand image")
			Expect(os.Setenv("MEMCACHED_IMAGE", "example.com/image:test")).To(Succeed())

			// Let's mock our custom resource in the same way that we would apply on the cluster
			// the manifest under config/samples
			By("Creating the Memcached, as config/samples does")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
				Spec: examplecomv1alpha1.MemcachedSpec{
					Size:          new(int32(1)),
					ContainerPort: 11211,
				},
			}
			Expect(k8sClient.Create(ctx, memcached)).To(Succeed())

			By("Creating the Deployment as an older version of the controller did")
			// The older version did not set the app.kubernetes.io/instance label
			labels := labelsForMemcached(MemcachedName)
			delete(labels, "app.kubernetes.io/instance")
			labels["app.kubernetes.io/version"] = "old"
			ownerReference := metav1.NewControllerRef(memcached, examplecomv1alpha1.GroupVersion.WithKind("Memcached"))
			container := corev1.Container{Name: memcachedContainerName, Image: "example.com/image:old"}
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:            MemcachedName,
					Namespace:       namespace.Name,
					Labels:          labels,
					OwnerReferences: []metav1.OwnerReference{*ownerReference},
				},
				Spec: appsv1.DeploymentSpec{
					Selector: &metav1.LabelSelector{MatchLabels: labels},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: labels},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{container},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, deployment)).To(Succeed())
		})

		AfterAll(func() {
			By("Deleting the Memcached")
			memcached := &examplecomv1alpha1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      MemcachedName,
					Namespace: namespace.Name,
				},
			}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, memcached))).To(Succeed())

			// TODO(user): Attention if you improve this code by adding other context test you MUST
			// be aware of the current delete namespace limitations.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())

			By("Removing the MEMCACHED_IMAGE environment variable")
			Expect(os.Unsetenv("MEMCACHED_IMAGE")).To(Succeed())
		})

		It("should roll out the new image and keep the selector labels in the Pod template", func() {
			By("Reconciling the Memcached")
			memcachedReconciler := &MemcachedReconciler{
				Client:   k8sClient,
				Scheme:   k8sClient.Scheme(),
				Recorder: events.NewFakeRecorder(10),
			}
			_, err := memcachedReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())

			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:test"))
			Expect(deployment.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "test"))
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "old"))
		})
	})
})
