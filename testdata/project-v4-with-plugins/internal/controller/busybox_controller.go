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
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"os"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	examplecomv1alpha1 "sigs.k8s.io/kubebuilder/testdata/project-v4-with-plugins/api/v1alpha1"
)

const busyboxFinalizer = "example.com.testproject.org/finalizer"

const busyboxContainerName = "busybox"

// BusyboxReconciler reconciles a Busybox object
type BusyboxReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder
}

// controller-gen generates the RBAC rules in config/rbac from the following markers when you run
// make manifests. The controller reads the Busybox, updates its finalizer and writes its status, so
// it does not need to create or delete it.
// More info: https://book.kubebuilder.io/reference/markers.html

// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=busyboxes,verbs=get;list;watch;update
// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=busyboxes/status,verbs=update
// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=busyboxes/finalizers,verbs=update
// +kubebuilder:rbac:groups=events.k8s.io,namespace=project-v4-with-plugins-system,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,namespace=project-v4-with-plugins-system,resources=deployments,verbs=get;list;watch;create;update

// Reconcile moves the current state of the cluster closer to the desired state of the Busybox.
// It must be idempotent: it reads the current state on each run, so running it many times gives the
// same result as running it once.
// More info:
// - About Operator Pattern: https://kubernetes.io/docs/concepts/extend-kubernetes/operator/
// - About Controllers: https://kubernetes.io/docs/concepts/architecture/controller/
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/reconcile
func (r *BusyboxReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the Busybox
	crBusybox := &examplecomv1alpha1.Busybox{}
	err := r.Get(ctx, req.NamespacedName, crBusybox)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The Busybox was deleted, so there is nothing to reconcile
			log.Info("Busybox resource not found, ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		// The returned error runs the reconcile again
		log.Error(err, "Failed to get busybox")
		return ctrl.Result{}, err
	}

	// Set the conditions to Unknown the first time that the controller sees the Busybox
	if len(crBusybox.Status.Conditions) == 0 {
		for _, conditionType := range []string{typeAvailable, typeProgressing, typeDegraded} {
			meta.SetStatusCondition(&crBusybox.Status.Conditions, metav1.Condition{Type: conditionType,
				Status: metav1.ConditionUnknown, Reason: reasonReconciling, Message: "Starting reconciliation",
				ObservedGeneration: crBusybox.Generation})
		}
		if err = r.Status().Update(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to update Busybox status")
			return ctrl.Result{}, err
		}

		// Fetch the Busybox again, so that the next update uses its latest version
		if err := r.Get(ctx, req.NamespacedName, crBusybox); err != nil {
			log.Error(err, "Failed to re-fetch busybox")
			return ctrl.Result{}, err
		}
	}

	// Add the finalizer, so that the controller can run its cleanup before the Busybox is deleted.
	// The API server rejects a new finalizer on an object that is being deleted.
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if crBusybox.GetDeletionTimestamp() == nil && !controllerutil.ContainsFinalizer(crBusybox, busyboxFinalizer) {
		log.Info("Adding finalizer for Busybox")
		controllerutil.AddFinalizer(crBusybox, busyboxFinalizer)
		if err = r.Update(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to update custom resource to add finalizer")
			return ctrl.Result{}, err
		}
	}

	// A Busybox that is being deleted has its deletionTimestamp set
	isBusyboxMarkedToBeDeleted := crBusybox.GetDeletionTimestamp() != nil
	if isBusyboxMarkedToBeDeleted {
		return r.finalizeBusybox(ctx, crBusybox)
	}

	// Create the Deployment if it does not exist
	found := &appsv1.Deployment{}
	err = r.Get(ctx, types.NamespacedName{Name: crBusybox.Name, Namespace: crBusybox.Namespace}, found)
	if apierrors.IsNotFound(err) {
		// Define a new Deployment
		dep, err := r.deploymentForBusybox(crBusybox)
		if err != nil {
			log.Error(err, "Failed to define new Deployment resource for Busybox")
			if statusErr := r.setFailedConditionsForBusybox(ctx, crBusybox, false, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s). See the controller logs for the error", crBusybox.Name),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update Busybox status")
			}
			return ctrl.Result{}, err
		}

		log.Info("Creating a new Deployment",
			"Deployment.Namespace", dep.Namespace, "Deployment.Name", dep.Name)
		if err = r.Create(ctx, dep); err != nil {
			// The cache can be behind the API server, so the Deployment may already exist. Run the
			// reconcile again, without reporting a failure.
			if apierrors.IsAlreadyExists(err) {
				return ctrl.Result{}, err
			}
			log.Error(err, "Failed to create new Deployment",
				"Deployment.Namespace", dep.Namespace, "Deployment.Name", dep.Name)
			if statusErr := r.setFailedConditionsForBusybox(ctx, crBusybox, false, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s). See the controller logs for the error", crBusybox.Name),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update Busybox status")
			}
			return ctrl.Result{}, err
		}
		// The new Deployment has no status yet, so Available and Progressing are Unknown. Degraded is
		// False, which clears a failure that an earlier reconcile reported. The controller watches the
		// Deployment (see SetupWithManager), so a change of its status runs the reconcile again.
		if setConditionsForBusybox(crBusybox, dep) {
			if err := r.Status().Update(ctx, crBusybox); err != nil {
				log.Error(err, "Failed to update Busybox status")
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}
	if err != nil {
		log.Error(err, "Failed to get Deployment")
		// The returned error runs the reconcile again
		return ctrl.Result{}, err
	}

	// Update only the fields that the Busybox owns (see setOwnedFieldsForBusybox)
	// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-api-machinery/controllers.md
	var dep *appsv1.Deployment
	if !metav1.IsControlledBy(found, crBusybox) {
		// Never change a Deployment that this Busybox does not control
		err = fmt.Errorf("the Deployment %s/%s is not controlled by the Busybox %s",
			found.Namespace, found.Name, crBusybox.Name)
	} else {
		dep, err = r.deploymentForBusybox(crBusybox)
	}
	if err == nil {
		// Change a copy, so that it can be compared with the Deployment that was read
		desired := found.DeepCopy()
		setOwnedFieldsForBusybox(desired, dep)
		if !equality.Semantic.DeepEqual(found.Spec, desired.Spec) {
			log.Info("Updating the Deployment",
				"Deployment.Namespace", desired.Namespace, "Deployment.Name", desired.Name)
			if err = r.Update(ctx, desired); err == nil {
				// Update returns the Deployment with its new generation. Report the status from it,
				// so that the status of the previous rollout is not reported for the new spec.
				found = desired
			}
		}
	}
	if err != nil {
		// A conflict means that the Deployment changed since it was read, for example its status.
		// Run the reconcile again with the latest Deployment, without reporting a failure.
		// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#concurrency-control-and-consistency
		if apierrors.IsConflict(err) {
			return ctrl.Result{}, err
		}
		log.Error(err, "Failed to update Deployment",
			"Deployment.Namespace", found.Namespace, "Deployment.Name", found.Name)
		// The Deployment is not changed. When the Busybox controls it, its Pods keep running, so
		// Available still follows it and only Progressing is False. Degraded is True in both cases.
		conditionTypes := []string{typeAvailable, typeProgressing}
		changed := false
		if metav1.IsControlledBy(found, crBusybox) {
			available := availableConditionForBusybox(found)
			available.ObservedGeneration = crBusybox.Generation
			changed = meta.SetStatusCondition(&crBusybox.Status.Conditions, available)
			conditionTypes = []string{typeProgressing}
		}
		if statusErr := r.setFailedConditionsForBusybox(ctx, crBusybox, changed, reasonDeploymentUpdateFailed,
			fmt.Sprintf("Failed to update the Deployment for the custom resource (%s). See the controller logs for the error", crBusybox.Name),
			conditionTypes...); statusErr != nil {
			log.Error(statusErr, "Failed to update Busybox status")
		}
		return ctrl.Result{}, err
	}

	// Copy the status of the Deployment to the conditions of the Busybox. Write the status only when a
	// condition changed, because every write runs the reconcile again.
	if setConditionsForBusybox(crBusybox, found) {
		if err := r.Status().Update(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to update Busybox status")
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// finalizeBusybox runs the finalizer operations of a Busybox that is being deleted, and then removes
// its finalizer, so that the API server deletes it.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/
func (r *BusyboxReconciler) finalizeBusybox(ctx context.Context, crBusybox *examplecomv1alpha1.Busybox) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if controllerutil.ContainsFinalizer(crBusybox, busyboxFinalizer) {
		log.Info("Performing finalizer operations for Busybox before deleting CR")

		// Run the finalizer operations. The API server deletes the Busybox only after the finalizer
		// is removed.
		if err := r.doFinalizerOperationsForBusybox(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to perform finalizer operations for Busybox")
			// Set Degraded to True, so that users see why the custom resource is not deleted. Write the
			// status only when it changed, because every write runs the reconcile again. The finalizer
			// stays, and the returned error runs the reconcile again after a delay.
			if meta.SetStatusCondition(&crBusybox.Status.Conditions, metav1.Condition{Type: typeDegraded,
				Status: metav1.ConditionTrue, Reason: reasonFinalizerFailed,
				Message:            fmt.Sprintf("Failed to perform finalizer operations for the custom resource %s. See the controller logs for the error", crBusybox.Name),
				ObservedGeneration: crBusybox.Generation}) {
				if statusErr := r.Status().Update(ctx, crBusybox); statusErr != nil {
					log.Error(statusErr, "Failed to update Busybox status")
				}
			}
			return ctrl.Result{}, err
		}

		// Fetch the Busybox again, so that the next update uses its latest version
		if err := r.Get(ctx, client.ObjectKeyFromObject(crBusybox), crBusybox); err != nil {
			log.Error(err, "Failed to re-fetch busybox")
			return ctrl.Result{}, err
		}

		meta.SetStatusCondition(&crBusybox.Status.Conditions, metav1.Condition{Type: typeDegraded,
			Status: metav1.ConditionFalse, Reason: reasonFinalizing,
			Message:            fmt.Sprintf("Finalizer operations for the custom resource %s succeeded", crBusybox.Name),
			ObservedGeneration: crBusybox.Generation})

		if err := r.Status().Update(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to update Busybox status")
			return ctrl.Result{}, err
		}

		log.Info("Removing finalizer for Busybox after successfully performing the operations")
		if ok := controllerutil.RemoveFinalizer(crBusybox, busyboxFinalizer); !ok {
			err := fmt.Errorf("finalizer for Busybox was not removed")
			log.Error(err, "Failed to remove finalizer for Busybox")
			return ctrl.Result{}, err
		}

		if err := r.Update(ctx, crBusybox); err != nil {
			log.Error(err, "Failed to remove finalizer for Busybox")
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// doFinalizerOperationsForBusybox runs the cleanup that must finish before the Busybox is deleted
func (r *BusyboxReconciler) doFinalizerOperationsForBusybox(ctx context.Context,
	crBusybox *examplecomv1alpha1.Busybox) error {
	// Do not start the cleanup when the reconcile was canceled, for example because the manager stops.
	// The returned error keeps the finalizer, and a later reconcile runs the cleanup.
	if err := ctx.Err(); err != nil {
		return err
	}

	log := logf.FromContext(ctx)
	log.Info("Running the finalizer operations")

	// TODO(user): Add the cleanup steps, for example take a backup or delete resources that the Busybox
	// does not own, such as a PersistentVolumeClaim. Pass ctx to the calls they make, so that they stop when
	// the reconcile is canceled. Return an error when a step fails, so that the finalizer stays and Degraded
	// is set to True.

	// Note: Do not use the finalizer to delete the resources that the Busybox owns, such as the
	// Deployment. The Deployment has an ownerRef to the Busybox (see ctrl.SetControllerReference), so
	// Kubernetes deletes it.
	// More info: https://kubernetes.io/docs/tasks/administer-cluster/use-cascading-deletion/

	// Raise an Event
	r.Recorder.Eventf(crBusybox, nil, corev1.EventTypeNormal, reasonFinalizing, "DeleteCR",
		"Custom Resource %s is being deleted from the namespace %s",
		crBusybox.Name,
		crBusybox.Namespace)
	return nil
}

// deploymentForBusybox returns the Deployment of the Busybox
func (r *BusyboxReconciler) deploymentForBusybox(
	crBusybox *examplecomv1alpha1.Busybox) (*appsv1.Deployment, error) {
	// Get the Operand image
	image, err := imageForBusybox()
	if err != nil {
		return nil, err
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      crBusybox.Name,
			Namespace: crBusybox.Namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: crBusybox.Spec.Size,
			// The selector cannot change after the Deployment is created, so it has no version label
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#label-selector-updates
			Selector: &metav1.LabelSelector{
				MatchLabels: labelsForBusybox(crBusybox.Name),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labelsWithVersionForBusybox(crBusybox.Name, image),
				},
				Spec: corev1.PodSpec{
					// TODO(user): Uncomment the following code to configure the nodeAffinity expression
					// with the platforms that the Operand image supports. To list them, run
					// docker manifest inspect <image>.
					// More info: https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#node-affinity
					// Affinity: &corev1.Affinity{
					//	 NodeAffinity: &corev1.NodeAffinity{
					//		 RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
					//			 NodeSelectorTerms: []corev1.NodeSelectorTerm{
					//				 {
					//					 MatchExpressions: []corev1.NodeSelectorRequirement{
					//						 {
					//							 Key:      "kubernetes.io/arch",
					//							 Operator: "In",
					//							 Values:   []string{"amd64", "arm64", "ppc64le", "s390x"},
					//						 },
					//						 {
					//							 Key:      "kubernetes.io/os",
					//							 Operator: "In",
					//							 Values:   []string{"linux"},
					//						 },
					//					 },
					//				 },
					//		 	 },
					//		 },
					//	 },
					// },
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: new(true),
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					// TODO(user): To let end users configure another value of the container, such as its resources,
					// add a field to the Busybox spec and set the value from it here. A value that the
					// Busybox spec does not expose comes from this code, and a change made by hand is
					// lost at the next reconcile. Also set a field that the API server sets by default, such as the
					// protocol of a port, so that a reconcile with nothing to change does not update the Deployment.
					Containers: []corev1.Container{{
						Image:           image,
						Name:            busyboxContainerName,
						ImagePullPolicy: corev1.PullIfNotPresent,
						// The API server sets these fields when they are empty. Set them, so that a reconcile with
						// nothing to change does not update the Deployment.
						TerminationMessagePath:   corev1.TerminationMessagePathDefault,
						TerminationMessagePolicy: corev1.TerminationMessageReadFile,
						// Ensure restrictive context for the container
						// More info: https://kubernetes.io/docs/concepts/security/pod-security-standards/#restricted
						SecurityContext: &corev1.SecurityContext{
							RunAsNonRoot:             new(true),
							AllowPrivilegeEscalation: new(false),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{
									"ALL",
								},
							},
						},
					}},
				},
			},
		},
	}

	// Set the ownerRef for the Deployment
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/
	if err := ctrl.SetControllerReference(crBusybox, dep, r.Scheme); err != nil {
		return nil, err
	}
	return dep, nil
}

// setFailedConditionsForBusybox sets the given conditions to False and Degraded to True, because the
// reconcile failed. It writes the status only when a condition changed, so a reconcile that fails
// again in the same way does not write it again. changed is true when the caller already changed a
// condition.
func (r *BusyboxReconciler) setFailedConditionsForBusybox(ctx context.Context, crBusybox *examplecomv1alpha1.Busybox,
	changed bool, reason, message string, conditionTypes ...string) error {
	for _, conditionType := range conditionTypes {
		if meta.SetStatusCondition(&crBusybox.Status.Conditions, metav1.Condition{Type: conditionType,
			Status: metav1.ConditionFalse, Reason: reason, Message: message,
			ObservedGeneration: crBusybox.Generation}) {
			changed = true
		}
	}
	if meta.SetStatusCondition(&crBusybox.Status.Conditions, metav1.Condition{Type: typeDegraded,
		Status: metav1.ConditionTrue, Reason: reason, Message: message,
		ObservedGeneration: crBusybox.Generation}) {
		changed = true
	}
	if !changed {
		return nil
	}
	return r.Status().Update(ctx, crBusybox)
}

// setConditionsForBusybox sets the conditions from the Deployment, and returns true when one of them
// changed. observedGeneration is the generation of the Busybox they were set from.
// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties
func setConditionsForBusybox(crBusybox *examplecomv1alpha1.Busybox, deployment *appsv1.Deployment) bool {
	changed := false
	// TODO(user): To report another condition, add its type and reasons in conditions.go, a function
	// that returns it, and a call to that function to this list.
	for _, condition := range []metav1.Condition{
		availableConditionForBusybox(deployment),
		progressingConditionForBusybox(deployment),
		degradedConditionForBusybox(deployment),
	} {
		condition.ObservedGeneration = crBusybox.Generation
		if meta.SetStatusCondition(&crBusybox.Status.Conditions, condition) {
			changed = true
		}
	}
	return changed
}

// degradedConditionForBusybox returns Degraded for a reconcile that did not fail: True while the
// Deployment reports that it cannot create its Pods, for example when a ResourceQuota refuses them, and
// False otherwise. A ReplicaFailure of a spec the Deployment controller did not observe yet is not reported.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
func degradedConditionForBusybox(deployment *appsv1.Deployment) metav1.Condition {
	if deployment.Status.ObservedGeneration >= deployment.Generation {
		for _, deploymentCondition := range deployment.Status.Conditions {
			if deploymentCondition.Type == appsv1.DeploymentReplicaFailure &&
				deploymentCondition.Status == corev1.ConditionTrue {
				return metav1.Condition{Type: typeDegraded, Status: metav1.ConditionTrue,
					Reason: reasonDeploymentReplicaFailure,
					Message: conditionMessageForBusybox(fmt.Sprintf("Deployment (%s) cannot create its Pods: %s",
						deployment.Name, deploymentCondition.Message))}
			}
		}
	}
	return metav1.Condition{Type: typeDegraded, Status: metav1.ConditionFalse, Reason: reasonReconciled,
		Message: "The Busybox was reconciled"}
}

// availableConditionForBusybox returns Available as the Deployment reports it, or Unknown until it does
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
func availableConditionForBusybox(deployment *appsv1.Deployment) metav1.Condition {
	condition := metav1.Condition{Type: typeAvailable,
		Status: metav1.ConditionUnknown, Reason: reasonReconciling,
		Message: fmt.Sprintf("Waiting for the Deployment (%s) to report its availability", deployment.Name)}
	for _, deploymentCondition := range deployment.Status.Conditions {
		if deploymentCondition.Type != appsv1.DeploymentAvailable {
			continue
		}
		switch deploymentCondition.Status {
		case corev1.ConditionUnknown:
			// Keep the initial Unknown condition until the Deployment reports availability.
			continue
		case corev1.ConditionTrue:
			condition.Status = metav1.ConditionTrue
			condition.Reason = reasonDeploymentAvailable
			condition.Message = fmt.Sprintf("Deployment (%s) is available with %d available replicas",
				deployment.Name, deployment.Status.AvailableReplicas)
		case corev1.ConditionFalse:
			condition.Status = metav1.ConditionFalse
			condition.Reason = reasonDeploymentUnavailable
			condition.Message = fmt.Sprintf("Deployment (%s) is not available. Check the status of its Pods",
				deployment.Name)
		}
	}
	return condition
}

// progressingConditionForBusybox returns Progressing as the Deployment reports it. It is Unknown until the
// Deployment controller observes the latest spec, because until then the Deployment reports the
// previous rollout.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
func progressingConditionForBusybox(deployment *appsv1.Deployment) metav1.Condition {
	condition := metav1.Condition{Type: typeProgressing,
		Status: metav1.ConditionUnknown, Reason: reasonReconciling,
		Message: fmt.Sprintf("Waiting for the Deployment (%s) to report its progress", deployment.Name)}
	if deployment.Status.ObservedGeneration < deployment.Generation {
		condition.Reason = reasonDeploymentNotObserved
		condition.Message = fmt.Sprintf("Waiting for the Deployment (%s) controller to observe the latest spec", deployment.Name)
		return condition
	}
	for _, deploymentCondition := range deployment.Status.Conditions {
		if deploymentCondition.Type == appsv1.DeploymentProgressing {
			// The Deployment controller keeps NewReplicaSetAvailable from the last rollout until the Pods of a
			// new one are updated, such as after a rollback to an earlier image. Report it only when every
			// replica is updated and no old replica is left, as kubectl rollout status does.
			if deploymentCondition.Reason == reasonNewReplicaSetAvailable && deployment.Spec.Replicas != nil &&
				(deployment.Status.UpdatedReplicas < *deployment.Spec.Replicas ||
					deployment.Status.Replicas > deployment.Status.UpdatedReplicas) {
				continue
			}
			condition.Status = metav1.ConditionStatus(deploymentCondition.Status)
			// A condition must have a reason
			if deploymentCondition.Reason != "" {
				condition.Reason = deploymentCondition.Reason
			}
			condition.Message = conditionMessageForBusybox(fmt.Sprintf("Deployment (%s): %s", deployment.Name,
				deploymentCondition.Message))
		}
	}
	return condition
}

// conditionMessageForBusybox cuts a message to the 32768 bytes that a condition message holds. The
// Deployment controller copies errors of the API server into its conditions with no limit, such as the refusal
// of an admission webhook, and the API server refuses the whole status write of a Busybox with a
// longer message.
func conditionMessageForBusybox(message string) string {
	const maxLength = 32768
	if len(message) <= maxLength {
		return message
	}
	// The cut can split a character, and ToValidUTF8 drops its bytes, so the message stays valid UTF-8
	return strings.ToValidUTF8(message[:maxLength], "")
}

// setOwnedFieldsForBusybox sets on the Deployment the fields that the Busybox owns, with the
// values that deploymentForBusybox returns:
//   - From the Busybox spec: the replicas.
//     When the spec changes, its new value is applied.
//   - From the code: the labels that it sets on the Pod template, runAsNonRoot and the seccomp profile of the Pod,
//     and the rest of the container, such as its image (from the BUSYBOX_IMAGE environment
//     variable of the manager), image pull policy and security settings.
//
// A change made by hand to these fields, such as another image pull policy, a port or resources added to the
// container, is set back at the next reconcile. The environment variables of the container are kept, such as one set
// with kubectl set env, and so are the other fields of the Deployment, such as kubectl rollout pause, a label added to
// the Pod template, the fsGroup of the Pod, a toleration or another container. The selector cannot change after the
// Deployment is created, so it is not set.
func setOwnedFieldsForBusybox(deployment, desired *appsv1.Deployment) {
	deployment.Spec.Replicas = desired.Spec.Replicas
	// Remove the version label first, because the new image may have no tag
	delete(deployment.Spec.Template.Labels, "app.kubernetes.io/version")
	maps.Copy(deployment.Spec.Template.Labels, desired.Spec.Template.Labels)

	// Set only the security settings of the Pod that deploymentForBusybox sets, so that the ones that
	// others add, such as fsGroup, are kept
	podSecurity := deployment.Spec.Template.Spec.SecurityContext
	podSecurity.RunAsNonRoot = desired.Spec.Template.Spec.SecurityContext.RunAsNonRoot
	podSecurity.SeccompProfile = desired.Spec.Template.Spec.SecurityContext.SeccompProfile

	operand := *desired.Spec.Template.Spec.Containers[0].DeepCopy()
	for i := range deployment.Spec.Template.Spec.Containers {
		container := &deployment.Spec.Template.Spec.Containers[i]
		if container.Name != operand.Name {
			continue
		}
		// Keep the environment variables that others add, such as with kubectl set env. One that
		// deploymentForBusybox sets wins over one of the same name.
		env := container.Env
		for _, envVar := range operand.Env {
			found := false
			for j := range env {
				if env[j].Name == envVar.Name {
					env[j], found = envVar, true
				}
			}
			if !found {
				env = append(env, envVar)
			}
		}
		operand.Env = env
		*container = operand
		return
	}
	// The container was removed or renamed, so add it again
	deployment.Spec.Template.Spec.Containers = append(deployment.Spec.Template.Spec.Containers, operand)
}

// labelsForBusybox returns the labels that select the Pods of the Deployment. They must never change,
// because the selector cannot change. The instance label keeps apart the Pods of two Busyboxs in the
// same namespace. Its value is the name of the Busybox. A label value has at most 63 characters, so a
// longer name is cut and gets a hash of the whole name, which keeps two long names apart. The "_" before the hash
// cannot be in the name of a Busybox, so the result is never the name of another one.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/common-labels/
func labelsForBusybox(name string) map[string]string {
	if len(name) > 63 {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(name))
		name = fmt.Sprintf("%s_%08x", name[:54], hash.Sum32())
	}
	return map[string]string{
		"app.kubernetes.io/name":     "project-v4-with-plugins",
		"app.kubernetes.io/instance": name,
	}
}

// labelsWithVersionForBusybox returns the selector labels and, when the image has a tag, the version label
func labelsWithVersionForBusybox(name, image string) map[string]string {
	labels := labelsForBusybox(name)
	if version, ok := versionLabelForBusybox(image); ok {
		labels["app.kubernetes.io/version"] = version
	}
	return labels
}

// versionLabelForBusybox returns the tag of the image. It returns false when the image has no tag, such
// as example.com/image, or when the tag is not a valid label value.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set
func versionLabelForBusybox(image string) (string, bool) {
	// Remove the digest, such as @sha256:<digest>
	if i := strings.LastIndex(image, "@"); i >= 0 {
		image = image[:i]
	}
	// The tag is after the last ":" of the image name. In example.com:5000/image, 5000 is a port.
	name := image[strings.LastIndex(image, "/")+1:]
	i := strings.LastIndex(name, ":")
	if i < 0 {
		return "", false
	}
	tag := name[i+1:]
	if tag == "" || len(validation.IsValidLabelValue(tag)) > 0 {
		return "", false
	}
	return tag, true
}

// imageForBusybox returns the Operand image. config/manager/manager.yaml sets it on the manager, in the
// BUSYBOX_IMAGE environment variable.
func imageForBusybox() (string, error) {
	var imageEnvVar = "BUSYBOX_IMAGE"
	image, found := os.LookupEnv(imageEnvVar)
	// An empty value sets no image, so it is reported as a failure, as when the variable is not set
	if !found || strings.TrimSpace(image) == "" {
		return "", fmt.Errorf("the %s environment variable with the image is not set or empty", imageEnvVar)
	}
	return image, nil
}

// SetupWithManager sets up the controller with the Manager. The controller watches the Busybox and
// the Deployment that the Busybox owns. A change of either of them runs the reconcile.
func (r *BusyboxReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorder("busybox")
	}

	return ctrl.NewControllerManagedBy(mgr).
		// Run the reconcile when a Busybox is created, updated or deleted
		For(&examplecomv1alpha1.Busybox{}).
		Named("busybox").
		// Run the reconcile when the Deployment of a Busybox changes. Owns finds the Busybox from the
		// ownerRef of the Deployment.
		// TODO(user): For each other resource that the controller creates, such as a Service, set its
		// ownerRef, watch it here with Owns, and add an RBAC marker for it.
		// More info: https://book.kubebuilder.io/reference/watching-resources
		Owns(&appsv1.Deployment{}).
		Complete(r)
}
