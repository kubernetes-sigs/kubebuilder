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
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	examplecomv1alpha1 "sigs.k8s.io/kubebuilder/testdata/project-v4-with-plugins/api/v1alpha1"
)

const memcachedFinalizer = "example.com.testproject.org/finalizer"

const memcachedContainerName = "memcached"

// MemcachedReconciler reconciles a Memcached object. It runs the Operand image in a Deployment
// and keeps that Deployment as the Memcached describes.
type MemcachedReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder
}

// The following markers are used to generate the rules permissions (RBAC) on config/rbac using controller-gen
// when the command <make manifests> is executed.
// To know more about markers see: https://book.kubebuilder.io/reference/markers.html

// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=memcacheds,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=memcacheds/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=example.com.testproject.org,namespace=project-v4-with-plugins-system,resources=memcacheds/finalizers,verbs=update
// +kubebuilder:rbac:groups=events.k8s.io,namespace=project-v4-with-plugins-system,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,namespace=project-v4-with-plugins-system,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,namespace=project-v4-with-plugins-system,resources=pods,verbs=get;list;watch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state. For the Memcached, it creates the
// Deployment that runs the Operand, keeps the fields it owns (such as the size, the image and the
// container port) as the Memcached and the manager describe, and reports on the status of the Memcached
// whether the Operand is available and whether its rollout progresses.
//
// It is essential for the controller's reconciliation loop to be idempotent: Reconcile runs again
// after every change and every error, and running it twice with the same state must give the same
// result. By following the Operator pattern you will create Controllers which provide a reconcile
// function responsible for synchronizing resources until the desired state is reached on the cluster.
// Breaking this recommendation goes against the design principles of controller-runtime
// and may lead to unforeseen consequences such as resources becoming stuck and requiring manual intervention.
// For further info:
// - About Operator Pattern: https://kubernetes.io/docs/concepts/extend-kubernetes/operator/
// - About Controllers: https://kubernetes.io/docs/concepts/architecture/controller/
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/reconcile
func (r *MemcachedReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the Memcached instance
	// The purpose is check if the Custom Resource for the Kind Memcached
	// is applied on the cluster if not we return nil to stop the reconciliation
	memcached := &examplecomv1alpha1.Memcached{}
	err := r.Get(ctx, req.NamespacedName, memcached)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// If the custom resource is not found then it usually means that it was deleted or not created
			// In this way, we will stop the reconciliation
			log.Info("Memcached resource not found, ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		// Error reading the object - requeue the request.
		log.Error(err, "Failed to get memcached")
		return ctrl.Result{}, err
	}

	// Let's just set the status as Unknown when no status is available. The conditions are set on
	// the first visit, so that clients know that the controller reports them and has started to
	// reconcile the Memcached. Each condition records the generation of the Memcached it was set from.
	if len(memcached.Status.Conditions) == 0 {
		for _, conditionType := range []string{typeAvailable, typeProgressing} {
			meta.SetStatusCondition(&memcached.Status.Conditions, metav1.Condition{Type: conditionType,
				Status: metav1.ConditionUnknown, Reason: reasonReconciling, Message: "Starting reconciliation",
				ObservedGeneration: memcached.Generation})
		}
		if err = r.Status().Update(ctx, memcached); err != nil {
			log.Error(err, "Failed to update Memcached status")
			return ctrl.Result{}, err
		}

		// Let's re-fetch the memcached Custom Resource after updating the status
		// so that we have the latest state of the resource on the cluster and we will avoid
		// raising the error "the object has been modified, please apply
		// your changes to the latest version and try again" which would re-trigger the reconciliation
		// if we try to update it again in the following operations
		if err := r.Get(ctx, req.NamespacedName, memcached); err != nil {
			log.Error(err, "Failed to re-fetch memcached")
			return ctrl.Result{}, err
		}
	}

	// Let's add a finalizer. Then, we can define some operations which should
	// occur before the custom resource is deleted.
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(memcached, memcachedFinalizer) {
		log.Info("Adding finalizer for Memcached")
		controllerutil.AddFinalizer(memcached, memcachedFinalizer)
		if err = r.Update(ctx, memcached); err != nil {
			log.Error(err, "Failed to update custom resource to add finalizer")
			return ctrl.Result{}, err
		}
	}

	// Check if the Memcached instance is marked to be deleted, which is
	// indicated by the deletion timestamp being set.
	isMemcachedMarkedToBeDeleted := memcached.GetDeletionTimestamp() != nil
	if isMemcachedMarkedToBeDeleted {
		if controllerutil.ContainsFinalizer(memcached, memcachedFinalizer) {
			log.Info("Performing finalizer operations for Memcached before deleting CR")

			// Perform all operations required before removing the finalizer and allow
			// the Kubernetes API to remove the custom resource.
			//
			// No condition reports the deletion. While the finalizer is on the Memcached, users see that
			// it is being deleted from its metadata.deletionTimestamp, and from the logs and the
			// Events of the controller. Once the finalizer is removed, the Memcached is gone, so a
			// condition set here could not be read anyway.
			// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/#how-finalizers-work
			r.doFinalizerOperationsForMemcached(memcached)

			// TODO(user): If you add operations to the doFinalizerOperationsForMemcached method
			// then you need to ensure that all worked fine before removing the finalizer.
			// Otherwise, return the error so that the reconcile runs again and the finalizer stays.

			log.Info("Removing finalizer for Memcached after successfully performing the operations")
			if ok := controllerutil.RemoveFinalizer(memcached, memcachedFinalizer); !ok {
				err = fmt.Errorf("finalizer for Memcached was not removed")
				log.Error(err, "Failed to remove finalizer for Memcached")
				return ctrl.Result{}, err
			}

			if err := r.Update(ctx, memcached); err != nil {
				log.Error(err, "Failed to remove finalizer for Memcached")
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	// Check if the Deployment already exists, if not create a new one
	found := &appsv1.Deployment{}
	err = r.Get(ctx, req.NamespacedName, found)
	if err != nil && apierrors.IsNotFound(err) {
		// Define a new Deployment
		dep, err := r.deploymentForMemcached(memcached)
		if err != nil {
			log.Error(err, "Failed to define new Deployment resource for Memcached")
			// No Deployment runs the Operand, so it is neither available nor progressing
			if statusErr := r.setFailedConditionsForMemcached(ctx, memcached, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s): (%s)", memcached.Name, err),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update Memcached status")
			}
			return ctrl.Result{}, err
		}

		log.Info("Creating a new Deployment",
			"Deployment.Namespace", dep.Namespace, "Deployment.Name", dep.Name)
		if err = r.Create(ctx, dep); err != nil {
			log.Error(err, "Failed to create new Deployment",
				"Deployment.Namespace", dep.Namespace, "Deployment.Name", dep.Name)
			if statusErr := r.setFailedConditionsForMemcached(ctx, memcached, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s): (%s)", memcached.Name, err),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update Memcached status")
			}
			return ctrl.Result{}, err
		}
		found = dep
	} else if err != nil {
		log.Error(err, "Failed to get Deployment")
		// Let's return the error for the reconciliation be re-triggered again
		return ctrl.Result{}, err
	} else {
		// The Deployment exists. Set on a copy the fields that the controller owns, as
		// deploymentForMemcached defines them, and update the Deployment only when one of them changed.
		// So a change of the Memcached (such as its size or container port) or of the Operand image is
		// applied, a direct change to an owned field (for example with kubectl edit) is reverted,
		// and a reconcile without changes writes nothing.
		//
		// The fields are set on a copy: the object read with r.Get comes from the cache of the
		// manager and must never be changed, and the copy is compared with it to find out whether
		// an update is needed. A Deployment that this Memcached does not control is never changed.
		//
		// If the Deployment changed since it was read, the API server rejects the update with a
		// conflict error (optimistic concurrency). The error is returned, so the reconcile runs
		// again with the latest Deployment.
		// More info:
		// - https://github.com/kubernetes/community/blob/master/contributors/devel/sig-api-machinery/controllers.md
		// - https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#concurrency-control-and-consistency
		desired := found.DeepCopy()
		err = r.setOwnedFieldsForMemcached(memcached, desired)
		if err == nil && !equality.Semantic.DeepEqual(found, desired) {
			log.Info("Updating the Deployment",
				"Deployment.Namespace", desired.Namespace, "Deployment.Name", desired.Name)
			err = r.Update(ctx, desired)
		}
		if err != nil {
			log.Error(err, "Failed to update Deployment",
				"Deployment.Namespace", found.Namespace, "Deployment.Name", found.Name)
			// The current Deployment and its Pods are not changed, so Available still follows the
			// Deployment. Only Progressing reports that the new spec cannot roll out. Once the Deployment is
			// updated, the following reconcile copies its Progressing condition again.
			// A Deployment that this Memcached does not control does not run its Operand: Available is
			// False too, and the status of that Deployment is not copied.
			conditionTypes := []string{typeProgressing}
			if metav1.IsControlledBy(found, memcached) {
				availableCondition := availableConditionForMemcached(found)
				availableCondition.ObservedGeneration = memcached.Generation
				meta.SetStatusCondition(&memcached.Status.Conditions, availableCondition)
			} else {
				conditionTypes = append(conditionTypes, typeAvailable)
			}
			if statusErr := r.setFailedConditionsForMemcached(ctx, memcached, reasonDeploymentUpdateFailed,
				fmt.Sprintf("Failed to update the Deployment for the custom resource (%s): (%s)", memcached.Name, err),
				conditionTypes...); statusErr != nil {
				log.Error(statusErr, "Failed to update Memcached status")
			}
			return ctrl.Result{}, err
		}
		found = desired
	}

	// There is no need to requeue: the controller watches the Deployment it owns (see
	// SetupWithManager), so every change of the Deployment, including its status, triggers a new
	// reconcile. An error returned by Reconcile also triggers a new reconcile, with a backoff.

	// The conditions of the Memcached follow its Deployment. The status is written through the status
	// subresource, so it never changes the spec, and only when a condition changed: a write that
	// changes nothing would trigger another reconcile for no reason.
	// More info: https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#status-subresource
	if setConditionsForMemcached(memcached, found) {
		if err := r.Status().Update(ctx, memcached); err != nil {
			log.Error(err, "Failed to update Memcached status")
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// doFinalizerOperationsForMemcached runs the cleanup that must finish before the Memcached is deleted.
func (r *MemcachedReconciler) doFinalizerOperationsForMemcached(cr *examplecomv1alpha1.Memcached) {
	// TODO(user): Add the cleanup steps that the operator
	// needs to do before the CR can be deleted. Examples
	// of finalizers include performing backups and deleting
	// resources that are not owned by this CR, like a PVC.

	// Note: It is not recommended to use finalizers with the purpose of deleting resources which are
	// created and managed in the reconciliation. These ones, such as the Deployment created on this reconcile,
	// are defined as dependent of the custom resource. See that we use the method ctrl.SetControllerReference.
	// to set the ownerRef which means that the Deployment will be deleted by the Kubernetes API.
	// More info: https://kubernetes.io/docs/tasks/administer-cluster/use-cascading-deletion/

	// The following implementation will raise an event, so that users see in the Events of the
	// custom resource that it is being deleted
	r.Recorder.Eventf(cr, nil, corev1.EventTypeWarning, reasonFinalizing, "DeleteCR",
		"Custom Resource %s is being deleted from the namespace %s",
		cr.Name,
		cr.Namespace)
}

// deploymentForMemcached returns the Deployment that runs the Operand image. The Memcached owns it,
// so Kubernetes deletes the Deployment when the Memcached is deleted.
func (r *MemcachedReconciler) deploymentForMemcached(
	memcached *examplecomv1alpha1.Memcached) (*appsv1.Deployment, error) {
	// Get the Operand image
	image, err := imageForMemcached()
	if err != nil {
		return nil, err
	}

	// If the size is not defined in the Custom Resource then we will set the desired replicas to 0.
	// The value is always set, so that the value defaulted by the API server is not seen as a change.
	var replicas int32 = 0
	if memcached.Spec.Size != nil {
		replicas = *memcached.Spec.Size
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      memcached.Name,
			Namespace: memcached.Namespace,
			Labels:    labelsWithVersionForMemcached(memcached.Name, image),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			// The selector cannot change after the Deployment is created, so it only has labels
			// that do not change. More info:
			// https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#label-selector-updates
			Selector: &metav1.LabelSelector{
				MatchLabels: labelsForMemcached(memcached.Name),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labelsWithVersionForMemcached(memcached.Name, image),
				},
				Spec: corev1.PodSpec{
					// TODO(user): Uncomment the following code to configure the nodeAffinity expression
					// according to the platforms which are supported by your solution. It is considered
					// best practice to support multiple architectures. build your manager image using the
					// makefile target docker-buildx. Also, you can use docker manifest inspect <image>
					// to check what are the platforms supported.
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
						// IMPORTANT: seccomProfile was introduced with Kubernetes 1.19
						// If you are looking for to produce solutions to be supported
						// on lower versions you must remove this option.
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Containers: []corev1.Container{{
						Image:           image,
						Name:            memcachedContainerName,
						ImagePullPolicy: corev1.PullIfNotPresent,
						// Ensure restrictive context for the container
						// More info: https://kubernetes.io/docs/concepts/security/pod-security-standards/#restricted
						SecurityContext: &corev1.SecurityContext{
							RunAsNonRoot:             new(true),
							RunAsUser:                new(int64(1001)),
							AllowPrivilegeEscalation: new(false),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{
									"ALL",
								},
							},
						},
						Ports: []corev1.ContainerPort{{
							ContainerPort: memcached.Spec.ContainerPort,
							Name:          memcachedContainerName,
							// Set the protocol, so that the value defaulted by the API server
							// is not seen as a change on every reconcile
							Protocol: corev1.ProtocolTCP,
						}},
						Command: []string{"memcached", "--memory-limit=64", "-o", "modern", "-v"},
					}},
				},
			},
		},
	}

	// Set the ownerRef for the Deployment. The Memcached becomes its controller owner, so:
	// - Kubernetes deletes the Deployment when the Memcached is deleted (cascading deletion);
	// - the watch Owns(&appsv1.Deployment{}) in SetupWithManager triggers a reconcile of the Memcached
	//   when the Deployment changes.
	// TODO(user): Do the same for every other resource that the controller creates for the Memcached.
	// More info:
	// - https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/
	// - https://kubernetes.io/docs/concepts/architecture/garbage-collection/#cascading-deletion
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/controller/controllerutil#SetControllerReference
	if err := ctrl.SetControllerReference(memcached, dep, r.Scheme); err != nil {
		return nil, err
	}
	return dep, nil
}

// setOwnedFieldsForMemcached sets on the existing Deployment the fields that the controller owns, as
// deploymentForMemcached defines them: the managed labels, the replicas, the Pod security context and, on
// its container, the image, pull policy, command, ports and security context.
//
// It keeps all the other fields: the fields that the API server defaults (such as strategy and
// revisionHistoryLimit), the annotations (such as the one that kubectl rollout restart adds), and the
// containers added by others. Replacing the whole spec would drop those values, so every reconcile
// would see a change and send an update. For the same reason, deploymentForMemcached sets the values that
// the API server would otherwise default on the fields it owns, such as the replicas and the port protocol.
// The selector is not set: it cannot change after the Deployment is created.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#label-selector-updates
func (r *MemcachedReconciler) setOwnedFieldsForMemcached(memcached *examplecomv1alpha1.Memcached, deployment *appsv1.Deployment) error {
	// Only update a Deployment that this Memcached controls, and never take over another one
	if !metav1.IsControlledBy(deployment, memcached) {
		return fmt.Errorf("the Deployment %s/%s is not controlled by the Memcached %s",
			deployment.Namespace, deployment.Name, memcached.Name)
	}

	desired, err := r.deploymentForMemcached(memcached)
	if err != nil {
		return err
	}

	deployment.Labels = mergeLabelsForMemcached(deployment.Labels, desired.Labels)
	deployment.Spec.Replicas = desired.Spec.Replicas
	deployment.Spec.Template.Labels = mergeLabelsForMemcached(deployment.Spec.Template.Labels, desired.Spec.Template.Labels)
	// The Pod template must keep every label of the selector, which cannot change. A Deployment
	// created by an older version of this controller has the version label in its selector, so that
	// label keeps its value in the Pod template. To get a selector without it, delete the Deployment
	// once: the controller creates it again with the selector of labelsForMemcached.
	maps.Copy(deployment.Spec.Template.Labels, deployment.Spec.Selector.MatchLabels)
	deployment.Spec.Template.Spec.SecurityContext = desired.Spec.Template.Spec.SecurityContext
	for _, container := range desired.Spec.Template.Spec.Containers {
		setContainerForMemcached(&deployment.Spec.Template.Spec, container)
	}
	return nil
}

// mergeLabelsForMemcached returns the labels with the keys that the controller manages set as desired,
// and the other keys kept. The version label is removed when the desired labels do not have it,
// for example after the image changes to one without a tag.
func mergeLabelsForMemcached(current, desired map[string]string) map[string]string {
	labels := make(map[string]string, len(current)+len(desired))
	maps.Copy(labels, current)
	delete(labels, "app.kubernetes.io/version")
	maps.Copy(labels, desired)
	return labels
}

// setContainerForMemcached sets the fields that the controller owns on its container, found by name, and
// keeps the other fields, such as the ones that the API server defaults. A change of the container,
// such as a new image, makes the Deployment roll out new Pods.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#updating-a-deployment
func setContainerForMemcached(podSpec *corev1.PodSpec, desired corev1.Container) {
	for i := range podSpec.Containers {
		if podSpec.Containers[i].Name != desired.Name {
			continue
		}
		container := &podSpec.Containers[i]
		container.Image = desired.Image
		container.ImagePullPolicy = desired.ImagePullPolicy
		container.Command = desired.Command
		container.Ports = desired.Ports
		container.SecurityContext = desired.SecurityContext
		return
	}
	podSpec.Containers = append(podSpec.Containers, desired)
}

// setFailedConditionsForMemcached sets the given conditions of the Memcached as False, with the reason and the
// message of a failure, and writes the status. The reason is a CamelCase identifier of the failure,
// and the message has the error.
func (r *MemcachedReconciler) setFailedConditionsForMemcached(ctx context.Context, memcached *examplecomv1alpha1.Memcached,
	reason, message string, conditionTypes ...string) error {
	for _, conditionType := range conditionTypes {
		meta.SetStatusCondition(&memcached.Status.Conditions, metav1.Condition{Type: conditionType,
			Status: metav1.ConditionFalse, Reason: reason, Message: message,
			ObservedGeneration: memcached.Generation})
	}
	return r.Status().Update(ctx, memcached)
}

// setConditionsForMemcached sets the Available and Progressing conditions of the Memcached from its
// Deployment. Each condition records the generation of the Memcached it was set from, so a client can
// tell whether it is about the latest spec. It returns true when a condition changed.
// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties
func setConditionsForMemcached(memcached *examplecomv1alpha1.Memcached, deployment *appsv1.Deployment) bool {
	availableCondition := availableConditionForMemcached(deployment)
	availableCondition.ObservedGeneration = memcached.Generation
	progressingCondition := progressingConditionForMemcached(deployment)
	progressingCondition.ObservedGeneration = memcached.Generation
	available := meta.SetStatusCondition(&memcached.Status.Conditions, availableCondition)
	progressing := meta.SetStatusCondition(&memcached.Status.Conditions, progressingCondition)
	return available || progressing
}

// availableConditionForMemcached returns the Available condition of the Memcached, copied from its
// Deployment: Unknown until the Deployment reports it, False while its Pods cannot run (for
// example, the image cannot be pulled), and True once they run. A change in the Deployment
// status triggers a new reconcile, so the condition follows it.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
func availableConditionForMemcached(deployment *appsv1.Deployment) metav1.Condition {
	condition := metav1.Condition{Type: typeAvailable,
		Status: metav1.ConditionUnknown, Reason: reasonReconciling,
		Message: fmt.Sprintf("Waiting for the Deployment (%s) to report its availability", deployment.Name)}
	for _, deploymentCondition := range deployment.Status.Conditions {
		if deploymentCondition.Type != appsv1.DeploymentAvailable {
			continue
		}
		switch deploymentCondition.Status {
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

// progressingConditionForMemcached returns the Progressing condition of the Memcached, copied from its
// Deployment. It is False with reason ProgressDeadlineExceeded when new Pods cannot roll out in time,
// for example after the image changes to one that cannot be pulled, while the old Pods keep running.
// It is Unknown until the Deployment controller observes the latest spec of the Deployment, because
// until then the condition of the Deployment is about the previous rollout. kubectl rollout status
// waits for the same thing.
// More info:
// - https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
// - https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
func progressingConditionForMemcached(deployment *appsv1.Deployment) metav1.Condition {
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
			condition.Status = metav1.ConditionStatus(deploymentCondition.Status)
			// The reason of a condition must not be empty, so keep the default one when the
			// Deployment does not set it
			if deploymentCondition.Reason != "" {
				condition.Reason = deploymentCondition.Reason
			}
			condition.Message = fmt.Sprintf("Deployment (%s): %s", deployment.Name, deploymentCondition.Message)
		}
	}
	return condition
}

// labelsForMemcached returns the labels that select the Pods of the Deployment of the Memcached with the given
// name. A selector cannot change after the Deployment is created, so these labels must never change.
// The app.kubernetes.io/instance label has the name of the Memcached, so that the Deployments of two
// Memcacheds in the same namespace never select the Pods of each other. A label value has at most 63
// characters, so a Memcached with a longer name cannot get a Deployment: keep the names short.
// More info:
// - https://kubernetes.io/docs/concepts/overview/working-with-objects/common-labels/
// - https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#selector
func labelsForMemcached(name string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "project-v4-with-plugins",
		"app.kubernetes.io/instance":   name,
		"app.kubernetes.io/managed-by": "MemcachedController",
	}
}

// labelsWithVersionForMemcached returns the labels of the Deployment and its Pods: the selector
// labels, plus app.kubernetes.io/version when the image has a tag that can be a label value.
func labelsWithVersionForMemcached(name, image string) map[string]string {
	labels := labelsForMemcached(name)
	if version, ok := versionLabelForMemcached(image); ok {
		labels["app.kubernetes.io/version"] = version
	}
	return labels
}

// versionLabelForMemcached returns the tag of the image, for the app.kubernetes.io/version label.
// It returns false when the image has no tag, such as busybox, or when the tag is not a valid
// label value, such as _dev.
// More info:
// - About image names and tags: https://kubernetes.io/docs/concepts/containers/images/#image-names
// - About label values: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set
func versionLabelForMemcached(image string) (string, bool) {
	// Remove the digest, such as @sha256:<digest>
	if i := strings.LastIndex(image, "@"); i >= 0 {
		image = image[:i]
	}
	// The tag is after the last ":" of the last path element, so the port of a registry,
	// such as localhost:5000/busybox, is not a tag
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

// imageForMemcached returns the Operand image from the MEMCACHED_IMAGE environment variable,
// which is set on the manager in config/manager/manager.yaml. The image is defined by the Operator,
// not by the Memcached: each release of the Operator manages a known version of the Operand, and
// changing the image of the manager rolls it out to every Memcached.
func imageForMemcached() (string, error) {
	var imageEnvVar = "MEMCACHED_IMAGE"
	image, found := os.LookupEnv(imageEnvVar)
	if !found {
		return "", fmt.Errorf("unable to find %s environment variable with the image", imageEnvVar)
	}
	return image, nil
}

// SetupWithManager sets up the controller with the Manager.
// The whole idea is to be watching the resources that matter for the controller.
// When a resource that the controller is interested in changes, the Watch triggers
// the controller’s reconciliation loop, ensuring that the actual state of the resource
// matches the desired state as defined in the controller’s logic.
//
// Notice how we configured the Manager to monitor events such as the creation, update,
// or deletion of a Custom Resource (CR) of the Memcached kind, as well as any changes
// to the Deployment that the controller manages and owns, including its status. That is how
// the conditions of the Memcached follow the Deployment.
func (r *MemcachedReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		// Watch the Memcached CR(s) and trigger reconciliation whenever it
		// is created, updated, or deleted
		For(&examplecomv1alpha1.Memcached{}).
		Named("memcached").
		// Watch the Deployment managed by the MemcachedReconciler. If any changes occur to the Deployment
		// owned and managed by this controller, it will trigger reconciliation, ensuring that the cluster
		// state aligns with the desired state. See that the ownerRef was set when the Deployment was created:
		// Owns uses it to find the Memcached that owns the Deployment.
		//
		// TODO(user): If the controller creates other resources for the Memcached, such as a Service or a
		// ConfigMap, then for each one:
		// 1. Set the ownerRef in its definition with ctrl.SetControllerReference, as deploymentForMemcached
		//    does, so that it is deleted with the Memcached (cascading deletion) and can be watched.
		// 2. Watch it here, for example with Owns(&corev1.Service{}).
		// 3. Add a +kubebuilder:rbac marker for it, as the one for deployments above Reconcile.
		// More info:
		// - https://book.kubebuilder.io/reference/watching-resources
		// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/builder#TypedBuilder.Owns
		// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/builder#TypedBuilder.Watches
		Owns(&appsv1.Deployment{}).
		// TODO(user): Uncomment the following lines to watch a resource that the controller does not
		// create, but that the Memcached refers to by name, such as a ConfigMap or a Secret with the
		// configuration of the Operand. The user creates it, so it has no ownerRef that Owns could
		// follow: a map function finds the Memcacheds that refer to it, and each of them is reconciled
		// when it changes. See findMemcachedsForConfigMap below.
		// Watches(
		// 	&corev1.ConfigMap{},
		// 	handler.EnqueueRequestsFromMapFunc(r.findMemcachedsForConfigMap),
		// ).
		Complete(r)
}

// TODO(user): Uncomment and adapt the following function to watch a ConfigMap that the Memcached refers to by
// name, for example with a new field spec.configMapName in the Memcached API (see SetupWithManager).
// To watch a Secret instead, use &corev1.Secret{} and spec.secretName in the same way.
// Also add an RBAC marker above Reconcile, so that the manager can watch the resource: for a ConfigMap,
// with groups=core, resources=configmaps and verbs=get;list;watch.
// With many Memcacheds, index the field with mgr.GetFieldIndexer().IndexField and list them with
// client.MatchingFields, instead of filtering them all as below.
// More info:
// - https://book.kubebuilder.io/reference/watching-resources/secondary-resources-not-owned
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.3/pkg/handler#EnqueueRequestsFromMapFunc
//
// findMemcachedsForConfigMap returns a reconcile request for each Memcached that refers to the ConfigMap.
// func (r *MemcachedReconciler) findMemcachedsForConfigMap(ctx context.Context, configMap client.Object) []reconcile.Request {
// 	list := &examplecomv1alpha1.MemcachedList{}
// 	if err := r.List(ctx, list, client.InNamespace(configMap.GetNamespace())); err != nil {
// 		return nil
// 	}
// 	var requests []reconcile.Request
// 	for _, item := range list.Items {
// 		if item.Spec.ConfigMapName == configMap.GetName() {
// 			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&item)})
// 		}
// 	}
// 	return requests
// }
