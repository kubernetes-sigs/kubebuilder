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
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var _ machinery.Template = &ControllerTest{}

// ControllerTest scaffolds the complete test suite for one deploy-image controller.
type ControllerTest struct {
	Controller
}

// SetTemplateDefaults implements machinery.Template.
func (f *ControllerTest) SetTemplateDefaults() error {
	f.setDefaults("_controller_test.go", controllerTestTemplate)
	return nil
}

// TestName preserves the default namespaces. For named controllers, put the context
// first so a name such as worker-not-created cannot overlap another controller's test.
func (f *ControllerTest) TestName(role string) string {
	if f.ControllerName == resource.DefaultControllerName(f.Resource.Kind) {
		name := "test-" + f.ControllerName
		if role != "reconcile" {
			name += "-" + role
		}
		return boundedName(name)
	}
	return boundedName(role + "-" + f.ControllerName)
}

//nolint:lll
const controllerTestTemplate = `{{ .Boilerplate }}

{{if and .MultiGroup .Resource.Group }}
package {{ .Resource.PackageName }}
{{else}}
package controller
{{end}}

import (
	"context"
	"maps"
	"os"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	{{ if not (isEmptyStr .Resource.Path) -}}
	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
)

// These specs call Reconcile against a real API server started by envtest (see suite_test.go),
// and check the Deployment and the conditions of the {{ .Resource.Kind }}. envtest has no Deployment controller
// and no garbage collector: the specs set the Deployment status themselves, and the specs of a
// Context share one {{ .Resource.Kind }} and run in order.
// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
var _ = Describe("{{ .ControllerIdentifier }} controller", func() {
	Context("when reconciling a {{ .Resource.Kind }}", Ordered, func() {
		const {{ .Resource.Kind }}Name = "{{ .TestName "reconcile" }}"

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: {{ .Resource.Kind }}Name,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      {{ .Resource.Kind }}Name,
			Namespace: {{ .Resource.Kind }}Name,
		}

		var {{ lower .Resource.Kind }}Reconciler *{{ .ReconcilerName }}

		// recorder keeps the Events raised by the controller
		var recorder *events.FakeRecorder

		// reconcile{{ .Resource.Kind }} runs one reconcile, as the manager does after each change. A reconcile is
		// idempotent, so the specs can run it as many times as they need.
		reconcile{{ .Resource.Kind }} := func(ctx context.Context) {
			GinkgoHelper()
			By("Reconciling the {{ .Resource.Kind }}")
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
		}

		// getDeployment returns the Deployment of the {{ .Resource.Kind }}
		getDeployment := func(ctx context.Context) *appsv1.Deployment {
			GinkgoHelper()
			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			return deployment
		}

		{{ if not (isEmptyStr .Port) -}}
		// portAddedByHand is a port that someone adds to the container by hand, such as one for metrics
		portAddedByHand := corev1.ContainerPort{Name: "example-metrics", ContainerPort: 9100, Protocol: corev1.ProtocolTCP}

		{{ end -}}
		// setDeploymentStatus sets the status that the Deployment controller reports in a cluster
		// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
		setDeploymentStatus := func(ctx context.Context, available, progressing corev1.ConditionStatus, progressingReason string) {
			GinkgoHelper()
			deployment := getDeployment(ctx)
			deployment.Status.ObservedGeneration = deployment.Generation
			// Every replica is updated, as when the last rollout is complete
			deployment.Status.Replicas = *deployment.Spec.Replicas
			deployment.Status.UpdatedReplicas = *deployment.Spec.Replicas
			deployment.Status.Conditions = []appsv1.DeploymentCondition{
				{Type: appsv1.DeploymentAvailable, Status: available, Reason: "SetByTest"},
				{Type: appsv1.DeploymentProgressing, Status: progressing, Reason: progressingReason},
			}
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
		}

		// setDeploymentReplicaFailure sets the status that the Deployment controller reports when it cannot create
		// the Pods, with the given message
		setDeploymentReplicaFailure := func(ctx context.Context, message string) {
			GinkgoHelper()
			setDeploymentStatus(ctx, corev1.ConditionFalse, corev1.ConditionTrue, "ReplicaSetUpdated")
			deployment := getDeployment(ctx)
			deployment.Status.Conditions = append(deployment.Status.Conditions, appsv1.DeploymentCondition{
				Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Reason: "FailedCreate",
				Message: message,
			})
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
		}

		// expectCondition checks a condition of the {{ .Resource.Kind }}, including that it was set from the latest
		// generation of the {{ .Resource.Kind }}
		expectCondition := func(ctx context.Context, conditionType string, status metav1.ConditionStatus, reason string) {
			GinkgoHelper()
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			condition := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, conditionType)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(status))
			Expect(condition.Reason).To(Equal(reason))
			Expect(condition.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
		}

		BeforeAll(func(ctx SpecContext) {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			// The controller reads the Operand image from this environment variable, which
			// config/manager/manager.yaml sets on the manager
			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable with the Operand image")
			set{{ .ControllerIdentifier }}ImageEnv("example.com/image:test")

			By("Creating the {{ .Resource.Kind }}, as config/samples does")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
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
			Expect(k8sClient.Create(ctx, cr{{ .Resource.Kind }})).To(Succeed())

			// The fake recorder replaces the Event recorder of the manager
			recorder = events.NewFakeRecorder(10)
			{{ lower .Resource.Kind }}Reconciler = &{{ .ReconcilerName }}{
				Client:   k8sClient,
				Scheme:   k8sClient.Scheme(),
				Recorder: recorder,
			}
		})

		AfterAll(func(ctx SpecContext) {
			// The last spec deletes the {{ .Resource.Kind }}. Delete it here if a spec failed before.
			By("Deleting the {{ .Resource.Kind }} and its Deployment")
			delete{{ .ControllerIdentifier }}AndDeployment(ctx, typeNamespacedName)

			// TODO(user): Use a Namespace of its own for each Context that you add. envtest does not
			// remove a deleted Namespace, which stays in the Terminating phase.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())
		})

		It("should create a Deployment that runs the Operand image", func(ctx SpecContext) {
			// The first reconcile adds the finalizer, creates the Deployment and reports its status.
			// The selector has no version label, because a selector cannot change.
			reconcile{{ .Resource.Kind }}(ctx)

			deployment := getDeployment(ctx)
			Expect(deployment.Spec.Replicas).To(HaveValue(Equal(int32(1))))
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:test"))
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "test"))
			Expect(deployment.Spec.Selector.MatchLabels).NotTo(HaveKey("app.kubernetes.io/version"))
			Expect(deployment.Spec.Selector.MatchLabels).To(HaveKeyWithValue("app.kubernetes.io/instance", {{ .Resource.Kind }}Name))

			By("Checking that Available and Progressing are Unknown, as the new Deployment has no status yet")
			expectCondition(ctx, typeAvailable, metav1.ConditionUnknown, reasonReconciling)
			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, reasonDeploymentNotObserved)
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonReconciled)
		})

		It("should report Available as False while the Deployment is not available", func(ctx SpecContext) {
			By("Setting the Deployment as not available, as when its Pods cannot pull the image")
			setDeploymentStatus(ctx, corev1.ConditionFalse, corev1.ConditionTrue, "ReplicaSetUpdated")
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeAvailable, metav1.ConditionFalse, reasonDeploymentUnavailable)
		})

		It("should report Available as True once the Deployment is available", func(ctx SpecContext) {
			By("Setting the Deployment as available, as when its Pods are running")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(ctx, typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		It("should not report a complete rollout while the Pods of a new rollout are not updated", func(ctx SpecContext) {
			// After a rollback to an earlier image, the Deployment controller observes the new spec but keeps
			// NewReplicaSetAvailable from the last rollout until it updates the Pods
			By("Setting the Deployment as observed, with NewReplicaSetAvailable and no updated replica")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			deployment := getDeployment(ctx)
			deployment.Status.UpdatedReplicas = 0
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, reasonReconciling)

			By("Setting every replica as updated while an old replica still runs")
			deployment = getDeployment(ctx)
			deployment.Status.UpdatedReplicas = *deployment.Spec.Replicas
			deployment.Status.Replicas = *deployment.Spec.Replicas + 1
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, reasonReconciling)

			By("Setting every replica as updated, as when the rollout is complete")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		It("should not update the Deployment when nothing changed", func(ctx SpecContext) {
			// A reconcile without changes does not update the Deployment, and keeps the fields that the
			// controller does not set, such as a node selector added by hand
			By("Setting a field that the controller does not set")
			deployment := getDeployment(ctx)
			deployment.Spec.Template.Spec.NodeSelector = map[string]string{"example.com/test": "kept"}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			resourceVersion := getDeployment(ctx).ResourceVersion
			reconcile{{ .Resource.Kind }}(ctx)

			deployment = getDeployment(ctx)
			Expect(deployment.ResourceVersion).To(Equal(resourceVersion))
			Expect(deployment.Spec.Template.Spec.NodeSelector).To(HaveKeyWithValue("example.com/test", "kept"))
		})

		It("should report Degraded as True and keep the Deployment while the Operand image is empty", func(ctx SpecContext) {
			// An empty value sets no image, so the Deployment cannot be updated. Its Pods keep running, and
			// Degraded reports the failure until the environment variable is set again.
			image := getDeployment(ctx).Spec.Template.Spec.Containers[0].Image
			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable to an empty value")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "")).To(Succeed())
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())
			Expect(getDeployment(ctx).Spec.Template.Spec.Containers[0].Image).To(Equal(image))
			expectCondition(ctx, typeDegraded, metav1.ConditionTrue, reasonDeploymentUpdateFailed)

			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable with the Operand image again")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", image)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonReconciled)
		})

		It("should roll out the new image when the Operand image changes", func(ctx SpecContext) {
			// A new release of the Operator changes the Operand image, and the Deployment rolls out
			// new Pods
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#updating-a-deployment
			By("Changing the {{ upper .Resource.Kind }}_IMAGE environment variable, as a new release of the Operator does")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image:v2")).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			deployment := getDeployment(ctx)
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:v2"))
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "v2"))
			Expect(deployment.Spec.Selector.MatchLabels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should remove the version label when the tag of the new image is not a valid label value", func(ctx SpecContext) {
			// A registry accepts tags that are not valid label values, such as _dev
			// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set
			By("Changing the {{ upper .Resource.Kind }}_IMAGE environment variable to an image whose tag is not a valid label value")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image:_dev")).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			deployment := getDeployment(ctx)
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image:_dev"))
			Expect(deployment.Spec.Template.Labels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should remove the version label when the new image has no tag", func(ctx SpecContext) {
			// An image without a tag, such as example.com/image, has no version
			By("Changing the {{ upper .Resource.Kind }}_IMAGE environment variable to an image with a tag")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image:v3")).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)
			Expect(getDeployment(ctx).Spec.Template.Labels).To(HaveKeyWithValue("app.kubernetes.io/version", "v3"))

			By("Changing the {{ upper .Resource.Kind }}_IMAGE environment variable to an image without a tag")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image")).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			deployment := getDeployment(ctx)
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/image"))
			Expect(deployment.Spec.Template.Labels).NotTo(HaveKey("app.kubernetes.io/version"))
		})

		It("should report Progressing as Unknown until the Deployment controller observes the new image", func(ctx SpecContext) {
			// Until the Deployment controller observes the new spec, Progressing is Unknown. The old Pods
			// keep running, so the {{ .Resource.Kind }} stays Available.
			By("Setting the Deployment as available, as when the previous rollout is complete")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)

			By("Changing the {{ upper .Resource.Kind }}_IMAGE environment variable to a new image")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "example.com/image:v4")).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, reasonDeploymentNotObserved)
		})

		It("should report Progressing as False when the new image cannot roll out in time", func(ctx SpecContext) {
			// When the new Pods are not ready within progressDeadlineSeconds, the Deployment reports
			// Progressing as False with the reason ProgressDeadlineExceeded
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
			By("Setting the Deployment as still available but not progressing, as when the old Pods keep " +
				"running and the new Pods cannot pull the image")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionFalse, "ProgressDeadlineExceeded")
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(ctx, typeProgressing, metav1.ConditionFalse, "ProgressDeadlineExceeded")
		})

		It("should report Progressing as Unknown while the rollout of the Deployment is paused", func(ctx SpecContext) {
			// kubectl rollout pause makes the Deployment report Progressing as Unknown with the reason
			// DeploymentPaused, and the {{ .Resource.Kind }} reports it the same way
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#pausing-and-resuming-a-deployment
			By("Setting the Deployment as paused")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionUnknown, "DeploymentPaused")
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, "DeploymentPaused")

			By("Setting the Deployment as resumed, with its rollout complete")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		It("should report Degraded as True while the Deployment cannot create its Pods", func(ctx SpecContext) {
			// The Deployment reports ReplicaFailure when its Pods cannot be created, for example when a
			// ResourceQuota refuses them
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
			By("Setting the Deployment as unable to create its Pods")
			setDeploymentReplicaFailure(ctx, "pods \"example\" is forbidden: exceeded quota")
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeDegraded, metav1.ConditionTrue, reasonDeploymentReplicaFailure)

			By("Setting the Deployment as available, once its Pods can be created")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonReconciled)
		})

		It("should report the failure of the Deployment also when its message is longer than a condition holds", func(ctx SpecContext) {
			// A condition message holds at most 32768 bytes, and the API server refuses a status write with a longer
			// one. The Deployment controller copies errors of the API server into its conditions with no limit, such
			// as the refusal of an admission webhook.
			longMessage := "admission webhook \"example.com\" denied the request: " + strings.Repeat("x", 32768)

			By("Setting the Deployment as unable to create its Pods, with a long message")
			setDeploymentReplicaFailure(ctx, longMessage)
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeDegraded, metav1.ConditionTrue, reasonDeploymentReplicaFailure)

			By("Setting the Deployment as unable to create its new ReplicaSet, with a long message")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionFalse, "ReplicaSetCreateError")
			deployment := getDeployment(ctx)
			deployment.Status.Conditions[1].Message = longMessage
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeProgressing, metav1.ConditionFalse, "ReplicaSetCreateError")

			By("Setting the Deployment as available, with its rollout complete")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)
			expectCondition(ctx, typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonReconciled)
		})

		It("should set back the fields it owns and keep the others", func(ctx SpecContext) {
			// The {{ .Resource.Kind }} owns its container, its labels of the Pod and the security settings of the Pod
			// that the controller sets, so a change made by hand to them, for example with kubectl edit, is
			// set back. The environment variables of the container, the other security settings of the Pod,
			// another container, and labels and annotations added by hand are kept.
			By("Changing the Deployment directly")
			deployment := getDeployment(ctx)
			owned := deployment.Spec.Template.Spec.Containers[0].DeepCopy()
			container := &deployment.Spec.Template.Spec.Containers[0]
			container.Image = "example.com/image:changed"
			container.ImagePullPolicy = corev1.PullAlways
			container.Command = append(append([]string{}, container.Command...), "--example-changed")
			container.SecurityContext.ReadOnlyRootFilesystem = new(true)
			{{ if not (isEmptyStr .Port) -}}
			container.Ports = append(container.Ports, portAddedByHand)
			{{ end -}}
			container.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")}
			envVar := corev1.EnvVar{Name: "EXAMPLE_DEBUG", Value: "true"}
			container.Env = append(container.Env, envVar)
			podSecurity := deployment.Spec.Template.Spec.SecurityContext
			podSecurity.RunAsNonRoot = new(false)
			podSecurity.SeccompProfile = &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}
			podSecurity.FSGroup = new(int64(2000))
			deployment.Spec.Template.Labels["example.com/team"] = "operand"
			// The labels of the Pod that the reconcile must leave: its own ones and the one added by hand
			podLabels := maps.Clone(deployment.Spec.Template.Labels)
			deployment.Spec.Template.Labels["app.kubernetes.io/version"] = "changed"
			sidecar := corev1.Container{Name: "example-sidecar", Image: "example.com/sidecar:1"}
			deployment.Spec.Template.Spec.Containers = append(deployment.Spec.Template.Spec.Containers, sidecar)
			deployment.Spec.Template.Annotations = map[string]string{"example.com/restartedAt": "now"}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			By("Checking that the container is set back and keeps only the new environment variable")
			deployment = getDeployment(ctx)
			owned.Env = append(owned.Env, envVar)
			Expect(deployment.Spec.Template.Spec.Containers[0]).To(Equal(*owned))

			By("Checking that the security settings of the Pod are set back and fsGroup is kept")
			podSecurity = deployment.Spec.Template.Spec.SecurityContext
			Expect(podSecurity.RunAsNonRoot).To(HaveValue(BeTrue()))
			Expect(podSecurity.SeccompProfile).To(HaveValue(HaveField("Type", corev1.SeccompProfileTypeRuntimeDefault)))
			Expect(podSecurity.FSGroup).To(HaveValue(Equal(int64(2000))))

			By("Checking that the other container is kept")
			Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(2))
			Expect(deployment.Spec.Template.Spec.Containers[1].Name).To(Equal(sidecar.Name))

			By("Checking that the labels of the Pod are set back, and the label and annotation added by hand are kept")
			Expect(deployment.Spec.Template.Labels).To(Equal(podLabels))
			Expect(deployment.Spec.Template.Annotations).To(HaveKeyWithValue("example.com/restartedAt", "now"))
		})

		It("should find its container by name, also after another container is put first or its own is removed", func(ctx SpecContext) {
			// findContainer returns the container of the Deployment with the given name, or nil
			findContainer := func(deployment *appsv1.Deployment, name string) *corev1.Container {
				for i := range deployment.Spec.Template.Spec.Containers {
					if deployment.Spec.Template.Spec.Containers[i].Name == name {
						return &deployment.Spec.Template.Spec.Containers[i]
					}
				}
				return nil
			}

			// The previous spec added a sidecar after the container of the {{ .Resource.Kind }}
			deployment := getDeployment(ctx)
			Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(2))
			owned := deployment.Spec.Template.Spec.Containers[0].DeepCopy()
			sidecar := deployment.Spec.Template.Spec.Containers[1]

			By("Putting the sidecar first and changing the image of the container of the {{ .Resource.Kind }} by hand")
			changed := owned.DeepCopy()
			changed.Image = "example.com/image:moved"
			deployment.Spec.Template.Spec.Containers = []corev1.Container{sidecar, *changed}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			By("Checking that only the container of the {{ .Resource.Kind }} is set back")
			deployment = getDeployment(ctx)
			Expect(findContainer(deployment, owned.Name)).To(HaveValue(Equal(*owned)))
			Expect(findContainer(deployment, sidecar.Name)).To(HaveValue(Equal(sidecar)))

			By("Removing the container of the {{ .Resource.Kind }} by hand")
			deployment.Spec.Template.Spec.Containers = []corev1.Container{sidecar}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			By("Checking that the container of the {{ .Resource.Kind }} is added again and the sidecar is kept")
			deployment = getDeployment(ctx)
			restored := findContainer(deployment, owned.Name)
			Expect(restored).NotTo(BeNil())
			Expect(restored.Image).To(Equal(owned.Image))
			Expect(findContainer(deployment, sidecar.Name)).To(HaveValue(Equal(sidecar)))

			By("Putting the container of the {{ .Resource.Kind }} first again, as the next specs read it there")
			deployment.Spec.Template.Spec.Containers = []corev1.Container{*restored, sidecar}
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)
		})

		It("should scale the Deployment and report the new generation when the size changes", func(ctx SpecContext) {
			// A change of the spec raises the generation of the {{ .Resource.Kind }}, and the conditions record it
			By("Setting the Deployment as observed and available, as when the previous rollout is complete")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)

			By("Changing the size of the {{ .Resource.Kind }}")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			cr{{ .Resource.Kind }}.Spec.Size = new(int32(2))
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			Expect(getDeployment(ctx).Spec.Replicas).To(HaveValue(Equal(int32(2))))

			// The Deployment still reports the previous rollout, which must not be reported for the new size
			By("Checking that Progressing is Unknown until the Deployment controller observes the new size")
			expectCondition(ctx, typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(ctx, typeProgressing, metav1.ConditionUnknown, reasonDeploymentNotObserved)

			By("Setting the Deployment as available with the new size")
			setDeploymentStatus(ctx, corev1.ConditionTrue, corev1.ConditionTrue, "NewReplicaSetAvailable")
			reconcile{{ .Resource.Kind }}(ctx)

			expectCondition(ctx, typeAvailable, metav1.ConditionTrue, reasonDeploymentAvailable)
			expectCondition(ctx, typeProgressing, metav1.ConditionTrue, "NewReplicaSetAvailable")
		})

		{{ if not (isEmptyStr .Port) -}}
		It("should apply a new container port of the {{ .Resource.Kind }} over a port changed by hand", func(ctx SpecContext) {
			By("Changing the port of the container by hand and adding another port")
			deployment := getDeployment(ctx)
			deployment.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort = 1234
			deployment.Spec.Template.Spec.Containers[0].Ports = append(deployment.Spec.Template.Spec.Containers[0].Ports,
				portAddedByHand)
			Expect(k8sClient.Update(ctx, deployment)).To(Succeed())

			By("Changing the container port of the {{ .Resource.Kind }}")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			// Use the next port, or the previous one when the port is the highest valid port
			newPort := cr{{ .Resource.Kind }}.Spec.ContainerPort + 1
			if newPort > 65535 {
				newPort = cr{{ .Resource.Kind }}.Spec.ContainerPort - 1
			}
			cr{{ .Resource.Kind }}.Spec.ContainerPort = newPort
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			// The ports of the container come from the {{ .Resource.Kind }}, so the port changed by hand and the
			// port added by hand are gone
			ports := getDeployment(ctx).Spec.Template.Spec.Containers[0].Ports
			Expect(ports).To(HaveLen(1))
			Expect(ports[0].ContainerPort).To(Equal(newPort))
		})

		{{ end -}}
		It("should keep apart the Pods of two {{ .Resource.Kind }}s whose long names differ after 63 characters", func(ctx SpecContext) {
			// A label value has at most 63 characters, but the name of a {{ .Resource.Kind }} can be longer
			instances := map[string]string{}
			for _, suffix := range []string{"primary", "replica"} {
				By("Creating and reconciling a {{ .Resource.Kind }} with a long name that ends with " + suffix)
				longName := types.NamespacedName{Name: strings.Repeat("a", 63) + "-" + suffix, Namespace: namespace.Name}
				cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
					ObjectMeta: metav1.ObjectMeta{
						Name:      longName.Name,
						Namespace: longName.Namespace,
					},
					Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
						Size: new(int32(1)),
						{{ if not (isEmptyStr .Port) -}}
						ContainerPort: {{ .Port }},
						{{- end }}
					},
				}
				Expect(k8sClient.Create(ctx, cr{{ .Resource.Kind }})).To(Succeed())
				DeferCleanup(delete{{ .ControllerIdentifier }}AndDeployment, longName)

				_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: longName})
				Expect(err).NotTo(HaveOccurred())

				deployment := &appsv1.Deployment{}
				Expect(k8sClient.Get(ctx, longName, deployment)).To(Succeed())
				Expect(deployment.Spec.Selector.MatchLabels).To(HaveKey("app.kubernetes.io/instance"))
				instances[suffix] = deployment.Spec.Selector.MatchLabels["app.kubernetes.io/instance"]
			}

			Expect(instances["primary"]).NotTo(Equal(instances["replica"]))
		})

		It("should not add the finalizer to a {{ .Resource.Kind }} that is already being deleted", func(ctx SpecContext) {
			// The API server rejects a new finalizer on an object that is being deleted. Another
			// finalizer keeps this {{ .Resource.Kind }} until the end of the spec.
			By("Creating and deleting a {{ .Resource.Kind }} that has another finalizer")
			deletedName := types.NamespacedName{Name: {{ .Resource.Kind }}Name + "-deleted", Namespace: namespace.Name}
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
				ObjectMeta: metav1.ObjectMeta{
					Name:       deletedName.Name,
					Namespace:  deletedName.Namespace,
					Finalizers: []string{"example.com/hold"},
				},
				Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
					Size: new(int32(1)),
					{{ if not (isEmptyStr .Port) -}}
					ContainerPort: {{ .Port }},
					{{- end }}
				},
			}
			Expect(k8sClient.Create(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			DeferCleanup(delete{{ .ControllerIdentifier }}AndDeployment, deletedName)
			Expect(k8sClient.Delete(ctx, cr{{ .Resource.Kind }})).To(Succeed())

			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: deletedName})
			Expect(err).NotTo(HaveOccurred())

			Expect(k8sClient.Get(ctx, deletedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ConsistOf("example.com/hold"))
		})

		It("should not run the finalizer operations when the reconcile was canceled", func(ctx SpecContext) {
			// The manager cancels the context of a reconcile when it stops. The finalizer operations then
			// return the error of the context, so that the finalizer stays and a later reconcile runs them.
			canceledCtx, cancel := context.WithCancel(ctx)
			cancel()

			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			err := {{ lower .Resource.Kind }}Reconciler.doFinalizerOperationsFor{{ .Resource.Kind }}(canceledCtx, cr{{ .Resource.Kind }})
			Expect(err).To(MatchError(context.Canceled))

			By("Checking that no Event of the finalizer operations was raised")
			Expect(recorder.Events).NotTo(Receive())
		})

		It("should run the finalizer operations and let the {{ .Resource.Kind }} be deleted", func(ctx SpecContext) {
			// Deleting the {{ .Resource.Kind }} sets its deletionTimestamp. The API server keeps the {{ .Resource.Kind }} until the
			// controller runs the finalizer operations and removes the finalizer.
			// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/
			By("Adding another finalizer, so that the {{ .Resource.Kind }} can be checked after the controller removes its own")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ContainElement({{ .ConstantPrefix }}Finalizer))
			cr{{ .Resource.Kind }}.Finalizers = append(cr{{ .Resource.Kind }}.Finalizers, "example.com/hold")
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())

			By("Deleting the {{ .Resource.Kind }}")
			Expect(k8sClient.Delete(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			reconcile{{ .Resource.Kind }}(ctx)

			By("Checking the Event raised by the finalizer operations")
			Expect(recorder.Events).To(Receive(ContainSubstring(reasonFinalizing)))

			By("Checking that the finalizer of the controller is removed and Degraded is False")
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ConsistOf("example.com/hold"))
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonFinalizing)

			By("Reconciling again, to check that the finalizer operations do not run a second time")
			reconcile{{ .Resource.Kind }}(ctx)
			Expect(recorder.Events).NotTo(Receive())
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ConsistOf("example.com/hold"))
			expectCondition(ctx, typeDegraded, metav1.ConditionFalse, reasonFinalizing)

			By("Removing the other finalizer, so that the {{ .Resource.Kind }} is deleted")
			cr{{ .Resource.Kind }}.Finalizers = nil
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			err := k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})
			Expect(err).To(Satisfy(apierrors.IsNotFound))

			// A reconcile for a {{ .Resource.Kind }} that no longer exists does nothing
			reconcile{{ .Resource.Kind }}(ctx)

			// The garbage collector deletes the Deployment, because the {{ .Resource.Kind }} owns it. envtest has no
			// garbage collector, so the spec checks the owner instead.
			// More info: https://kubernetes.io/docs/concepts/architecture/garbage-collection/#cascading-deletion
			By("Checking that the {{ .Resource.Kind }} owns the Deployment, so that Kubernetes deletes it")
			ownerReference := metav1.GetControllerOf(getDeployment(ctx))
			Expect(ownerReference).NotTo(BeNil())
			Expect(ownerReference.Kind).To(Equal("{{ .Resource.Kind }}"))
			Expect(ownerReference.Name).To(Equal({{ .Resource.Kind }}Name))
		})
	})

	// This Context uses its own Namespace, because the Deployment must not exist yet
	Context("when the Deployment cannot be created", Ordered, func() {
		const {{ .Resource.Kind }}Name = "{{ .TestName "not-created" }}"

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: {{ .Resource.Kind }}Name,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      {{ .Resource.Kind }}Name,
			Namespace: {{ .Resource.Kind }}Name,
		}

		BeforeAll(func(ctx SpecContext) {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Removing the {{ upper .Resource.Kind }}_IMAGE environment variable, so the Deployment cannot be defined")
			set{{ .ControllerIdentifier }}ImageEnv("")

			By("Creating the {{ .Resource.Kind }}, as config/samples does")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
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
			Expect(k8sClient.Create(ctx, cr{{ .Resource.Kind }})).To(Succeed())
		})

		AfterAll(func(ctx SpecContext) {
			By("Deleting the {{ .Resource.Kind }}")
			delete{{ .ControllerIdentifier }}AndDeployment(ctx, typeNamespacedName)

			// TODO(user): Use a Namespace of its own for each Context that you add. envtest does not
			// remove a deleted Namespace, which stays in the Terminating phase.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())
		})

		It("should report Available and Progressing as False when the {{ upper .Resource.Kind }}_IMAGE environment variable is not set", func(ctx SpecContext) {
			// Without the Operand image, the Deployment cannot be defined. The returned error runs the
			// reconcile again with a backoff.
			By("Reconciling the {{ .Resource.Kind }}")
			{{ lower .Resource.Kind }}Reconciler := &{{ .ReconcilerName }}{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())

			err = k8sClient.Get(ctx, typeNamespacedName, &appsv1.Deployment{})
			Expect(err).To(Satisfy(apierrors.IsNotFound))

			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			for _, conditionType := range []string{typeAvailable, typeProgressing} {
				condition := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal(reasonDeploymentCreateFailed))
				Expect(condition.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
			}

			By("Checking that Degraded is True, because the reconcile failed")
			degraded := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, typeDegraded)
			Expect(degraded).NotTo(BeNil())
			Expect(degraded.Status).To(Equal(metav1.ConditionTrue))
			Expect(degraded.Reason).To(Equal(reasonDeploymentCreateFailed))
			Expect(degraded.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
		})

		It("should report Available and Progressing as False when the {{ upper .Resource.Kind }}_IMAGE environment variable is empty", func(ctx SpecContext) {
			// An empty value sets no image, the same as a variable that is not set
			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable to an empty value")
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", "")).To(Succeed())
			DeferCleanup(func() {
				Expect(os.Unsetenv("{{ upper .Resource.Kind }}_IMAGE")).To(Succeed())
			})

			// A {{ .Resource.Kind }} of its own, so its conditions come from this reconcile only
			By("Creating a {{ .Resource.Kind }} of its own")
			emptyImageName := types.NamespacedName{Name: {{ .Resource.Kind }}Name + "-empty", Namespace: namespace.Name}
			Expect(k8sClient.Create(ctx, &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
				ObjectMeta: metav1.ObjectMeta{
					Name:      emptyImageName.Name,
					Namespace: emptyImageName.Namespace,
				},
				Spec: {{ .Resource.ImportAlias }}.{{ .Resource.Kind }}Spec{
					Size: new(int32(1)),
					{{ if not (isEmptyStr .Port) -}}
					ContainerPort: {{ .Port }},
					{{- end }}
				},
			})).To(Succeed())
			DeferCleanup(delete{{ .ControllerIdentifier }}AndDeployment, emptyImageName)

			By("Reconciling the {{ .Resource.Kind }}")
			{{ lower .Resource.Kind }}Reconciler := &{{ .ReconcilerName }}{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: emptyImageName})
			// The error names the environment variable, so the controller logs say what to fix
			Expect(err).To(MatchError(ContainSubstring("{{ upper .Resource.Kind }}_IMAGE")))
			err = k8sClient.Get(ctx, emptyImageName, &appsv1.Deployment{})
			Expect(err).To(Satisfy(apierrors.IsNotFound))

			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, emptyImageName, cr{{ .Resource.Kind }})).To(Succeed())
			for _, conditionType := range []string{typeAvailable, typeProgressing} {
				condition := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal(reasonDeploymentCreateFailed))
			}
		})

		It("should report Degraded as False again once the Deployment can be created", func(ctx SpecContext) {
			{{ lower .Resource.Kind }}Reconciler := &{{ .ReconcilerName }}{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}

			// A reconcile that fails again in the same way does not write the status again
			By("Reconciling the {{ .Resource.Kind }} while the Deployment still cannot be created")
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			resourceVersion := cr{{ .Resource.Kind }}.ResourceVersion
			_, err = {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.ResourceVersion).To(Equal(resourceVersion))
			degraded := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, typeDegraded)
			Expect(degraded).NotTo(BeNil())
			Expect(degraded.Status).To(Equal(metav1.ConditionTrue))
			Expect(degraded.Reason).To(Equal(reasonDeploymentCreateFailed))

			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable with the Operand image")
			set{{ .ControllerIdentifier }}ImageEnv("example.com/image:test")

			// The reconcile creates the Deployment and reports its status
			By("Reconciling the {{ .Resource.Kind }}")
			_, err = {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, typeNamespacedName, &appsv1.Deployment{})).To(Succeed())

			By("Checking that the failure is no longer reported")
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			for conditionType, status := range map[string]metav1.ConditionStatus{
				typeAvailable:   metav1.ConditionUnknown,
				typeProgressing: metav1.ConditionUnknown,
				typeDegraded:    metav1.ConditionFalse,
			} {
				condition := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(status), "condition %s", conditionType)
				Expect(condition.Reason).NotTo(Equal(reasonDeploymentCreateFailed), "condition %s", conditionType)
				Expect(condition.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
			}
			Expect(meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, typeDegraded).Reason).To(Equal(reasonReconciled))
		})

		It("should let the {{ .Resource.Kind }} be deleted when the {{ upper .Resource.Kind }}_IMAGE environment variable is no longer set", func(ctx SpecContext) {
			// The cleanup does not need the Operand image, so a manager without it still lets a {{ .Resource.Kind }} go
			// set{{ .ControllerIdentifier }}ImageEnv sets the variable back when the spec ends
			By("Removing the {{ upper .Resource.Kind }}_IMAGE environment variable")
			set{{ .ControllerIdentifier }}ImageEnv("")

			By("Adding another finalizer, so that the {{ .Resource.Kind }} can be checked after the controller removes its own")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ContainElement({{ .ConstantPrefix }}Finalizer))
			cr{{ .Resource.Kind }}.Finalizers = append(cr{{ .Resource.Kind }}.Finalizers, "example.com/hold")
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())

			By("Deleting the {{ .Resource.Kind }}")
			Expect(k8sClient.Delete(ctx, cr{{ .Resource.Kind }})).To(Succeed())
			{{ lower .Resource.Kind }}Reconciler := &{{ .ReconcilerName }}{
				Client:   k8sClient,
				Scheme:   k8sClient.Scheme(),
				Recorder: events.NewFakeRecorder(10),
			}
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())

			By("Checking that the finalizer of the controller is removed")
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			Expect(cr{{ .Resource.Kind }}.Finalizers).To(ConsistOf("example.com/hold"))

			By("Removing the other finalizer, so that the {{ .Resource.Kind }} is deleted")
			cr{{ .Resource.Kind }}.Finalizers = nil
			Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())
		})
	})

	// A Deployment with the name of the {{ .Resource.Kind }} exists, for example created by hand. The controller
	// must not change it.
	Context("when a Deployment that the {{ .Resource.Kind }} does not control has its name", Ordered, func() {
		const {{ .Resource.Kind }}Name = "{{ .TestName "not-controlled" }}"

		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: {{ .Resource.Kind }}Name,
			},
		}

		typeNamespacedName := types.NamespacedName{
			Name:      {{ .Resource.Kind }}Name,
			Namespace: {{ .Resource.Kind }}Name,
		}

		BeforeAll(func(ctx SpecContext) {
			By("Creating the Namespace")
			Expect(k8sClient.Create(ctx, namespace)).To(Succeed())

			By("Setting the {{ upper .Resource.Kind }}_IMAGE environment variable with the Operand image")
			set{{ .ControllerIdentifier }}ImageEnv("example.com/image:test")

			// The Deployment selects the Pods with the labels of the {{ .Resource.Kind }}, so the API server accepts an
			// update of it, and only the controller can keep it unchanged
			By("Creating a Deployment with the name and the labels of the {{ .Resource.Kind }}, without an ownerRef")
			labels := labelsFor{{ .ControllerIdentifier }}({{ .Resource.Kind }}Name)
			container := corev1.Container{Name: "{{ lower .Resource.Kind }}-created-by-hand", Image: "example.com/other:1"}
			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      {{ .Resource.Kind }}Name,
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

			By("Setting the Deployment as available, so its status cannot pass for the status of the {{ .Resource.Kind }}")
			deployment.Status.ObservedGeneration = deployment.Generation
			deployment.Status.Conditions = []appsv1.DeploymentCondition{
				{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue, Reason: "MinimumReplicasAvailable"},
			}
			Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())

			By("Creating the {{ .Resource.Kind }}, as config/samples does")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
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
			Expect(k8sClient.Create(ctx, cr{{ .Resource.Kind }})).To(Succeed())
		})

		AfterAll(func(ctx SpecContext) {
			By("Deleting the {{ .Resource.Kind }} and the Deployment")
			delete{{ .ControllerIdentifier }}AndDeployment(ctx, typeNamespacedName)

			// TODO(user): Use a Namespace of its own for each Context that you add. envtest does not
			// remove a deleted Namespace, which stays in the Terminating phase.
			// More info: https://book.kubebuilder.io/reference/envtest.html#testing-considerations
			By("Deleting the Namespace")
			Expect(k8sClient.Delete(ctx, namespace)).To(Succeed())
		})

		It("should not change the Deployment and report Available and Progressing as False", func(ctx SpecContext) {
			By("Reconciling the {{ .Resource.Kind }}")
			{{ lower .Resource.Kind }}Reconciler := &{{ .ReconcilerName }}{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err := {{ lower .Resource.Kind }}Reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).To(HaveOccurred())

			By("Checking that the Deployment was not changed")
			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(deployment.Spec.Template.Spec.Containers).To(HaveLen(1))
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("example.com/other:1"))
			Expect(deployment.OwnerReferences).To(BeEmpty())

			// That Deployment does not run the Operand of the {{ .Resource.Kind }}
			By("Checking that the {{ .Resource.Kind }} reports why the Deployment cannot be updated")
			cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, cr{{ .Resource.Kind }})).To(Succeed())
			for _, conditionType := range []string{typeAvailable, typeProgressing} {
				condition := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, conditionType)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal(reasonDeploymentUpdateFailed))
				Expect(condition.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
			}

			By("Checking that Degraded is True, because the reconcile failed")
			degraded := meta.FindStatusCondition(cr{{ .Resource.Kind }}.Status.Conditions, typeDegraded)
			Expect(degraded).NotTo(BeNil())
			Expect(degraded.Status).To(Equal(metav1.ConditionTrue))
			Expect(degraded.Reason).To(Equal(reasonDeploymentUpdateFailed))
			Expect(degraded.ObservedGeneration).To(Equal(cr{{ .Resource.Kind }}.Generation))
		})
	})

	// The Pods have the version label only when the image has a tag that is a valid label value
	DescribeTable("should use the tag of the image as the version label",
		func(image, tag string) {
			labels := labelsWithVersionFor{{ .ControllerIdentifier }}("sample", image)
			Expect(labels).To(HaveKeyWithValue("app.kubernetes.io/version", tag))
		},
		Entry("image with a tag", "example.com/image:test", "test"),
		Entry("tag with dots and a hyphen", "memcached:1.6.26-alpine3.19", "1.6.26-alpine3.19"),
		Entry("image with a tag and a digest", "example.com/image:test@sha256:"+strings.Repeat("a", 64), "test"),
		Entry("registry with a port and a tag", "example.com:5000/image:test", "test"),
		Entry("registry with a port, a tag and a digest",
			"localhost:5000/team/busybox:v1_rc1@sha256:"+strings.Repeat("a", 64), "v1_rc1"),
		Entry("tag of 63 characters", "busybox:"+strings.Repeat("a", 63), strings.Repeat("a", 63)),
	)

	DescribeTable("should keep only the selector labels",
		func(image string) {
			labels := labelsWithVersionFor{{ .ControllerIdentifier }}("sample", image)
			Expect(labels).To(Equal(labelsFor{{ .ControllerIdentifier }}("sample")))
		},
		Entry("bare image name", "busybox"),
		Entry("image without a tag", "example.com/image"),
		Entry("image with only a digest", "example.com/image@sha256:"+strings.Repeat("a", 64)),
		Entry("registry with a port and no tag", "localhost:5000/busybox"),
		Entry("registry with a port and only a digest", "localhost:5000/busybox@sha256:"+strings.Repeat("a", 64)),
		Entry("empty tag", "busybox:"),
		Entry("tag starting with an underscore", "busybox:_dev"),
		Entry("tag ending with a hyphen", "busybox:dev-"),
		Entry("tag containing a colon", "busybox:dev:v2"),
		Entry("tag longer than 63 characters", "example.com/image:"+strings.Repeat("a", 64)),
	)
})

// set{{ .ControllerIdentifier }}ImageEnv sets the {{ upper .Resource.Kind }}_IMAGE environment variable, from which the controller reads the
// Operand image, or removes it when image is empty. The previous value is restored when the Context ends.
func set{{ .ControllerIdentifier }}ImageEnv(image string) {
	GinkgoHelper()
	previous, wasSet := os.LookupEnv("{{ upper .Resource.Kind }}_IMAGE")
	DeferCleanup(func() {
		if wasSet {
			Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", previous)).To(Succeed())
			return
		}
		Expect(os.Unsetenv("{{ upper .Resource.Kind }}_IMAGE")).To(Succeed())
	})
	if image == "" {
		Expect(os.Unsetenv("{{ upper .Resource.Kind }}_IMAGE")).To(Succeed())
		return
	}
	Expect(os.Setenv("{{ upper .Resource.Kind }}_IMAGE", image)).To(Succeed())
}

// delete{{ .ControllerIdentifier }}AndDeployment deletes the {{ .Resource.Kind }} and its Deployment. envtest runs no controller to remove
// the finalizers and no garbage collector to delete the Deployment, so the test does both.
func delete{{ .ControllerIdentifier }}AndDeployment(ctx context.Context, namespacedName types.NamespacedName) {
	GinkgoHelper()
	cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
	err := k8sClient.Get(ctx, namespacedName, cr{{ .Resource.Kind }})
	Expect(err).To(Or(Succeed(), Satisfy(apierrors.IsNotFound)))
	if err == nil {
		cr{{ .Resource.Kind }}.Finalizers = nil
		Expect(k8sClient.Update(ctx, cr{{ .Resource.Kind }})).To(Succeed())
		// A {{ .Resource.Kind }} that was already being deleted is gone once its last finalizer is removed
		Expect(k8sClient.Delete(ctx, cr{{ .Resource.Kind }})).To(Or(Succeed(), Satisfy(apierrors.IsNotFound)))
	}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: namespacedName.Name, Namespace: namespacedName.Namespace},
	}
	Expect(k8sClient.Delete(ctx, deployment)).To(Or(Succeed(), Satisfy(apierrors.IsNotFound)))
}
`
