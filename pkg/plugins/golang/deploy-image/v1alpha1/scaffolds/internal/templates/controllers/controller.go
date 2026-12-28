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
	"fmt"
	"hash/fnv"
	log "log/slog"
	"path/filepath"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var _ machinery.Template = &Controller{}

// Controller scaffolds the file that defines the controller for a CRD or a builtin resource
//

type Controller struct {
	machinery.TemplateMixin
	machinery.MultiGroupMixin
	machinery.BoilerplateMixin
	machinery.ResourceMixin
	machinery.ProjectNameMixin
	machinery.NamespacedMixin

	ControllerRuntimeVersion string

	// Port is the container port of the operand, empty when the custom resource has none
	Port string

	// ControllerName is the name of the controller, empty for the default one: the kind in lowercase
	ControllerName string
}

// SetTemplateDefaults implements machinery.Template
func (f *Controller) SetTemplateDefaults() error {
	f.setDefaults("_controller.go", controllerTemplate)
	return nil
}

func (f *Controller) setDefaults(suffix, body string) {
	if f.ControllerName == "" {
		f.ControllerName = resource.DefaultControllerName(f.Resource.Kind)
	}
	if f.Path == "" {
		file := resource.NormalizeFileName(f.ControllerName) + suffix
		if f.MultiGroup && f.Resource.Group != "" {
			f.Path = filepath.Join("internal", "controller", "%[group]", file)
		} else {
			f.Path = filepath.Join("internal", "controller", file)
		}
	}
	f.Path = f.Resource.Replacer().Replace(f.Path)
	log.Info(f.Path)
	f.TemplateBody = body
	f.IfExistsAction = machinery.OverwriteFile
}

// ControllerRuntimeName matches the name go/v4 passes to Named.
func (f *Controller) ControllerRuntimeName() string {
	return resource.GetControllerName(f.ControllerName, f.Resource.Kind, f.Resource.Group, f.MultiGroup)
}

// ReconcilerName returns the name of the reconciler struct, as the go/v4 plugin names it.
func (f *Controller) ReconcilerName() string {
	return resource.NormalizeReconcilerName(f.ControllerName, f.Resource.Kind)
}

// ControllerIdentifier scopes package-level helpers to the generated reconciler.
func (f *Controller) ControllerIdentifier() string {
	return strings.TrimSuffix(f.ReconcilerName(), "Reconciler")
}

// ConstantPrefix is the unexported prefix for this controller's constants.
func (f *Controller) ConstantPrefix() string {
	name := f.ControllerIdentifier()
	return strings.ToLower(name[:1]) + name[1:]
}

// RecorderName keeps the controller name unless the group prefix makes it too long for an Event.
func (f *Controller) RecorderName() string {
	return boundedName(f.ControllerRuntimeName())
}

// Event reportingController names without a slash and test namespaces have a 63-byte limit.
// Keep a hash of the full name so names that differ only at the end stay distinct.
func boundedName(name string) string {
	if len(name) <= 63 {
		return name
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(name))
	return fmt.Sprintf("%s-%08x", name[:54], hash.Sum32())
}

//nolint:lll
const controllerTemplate = `{{ .Boilerplate }}

{{if and .MultiGroup .Resource.Group }}
package {{ .Resource.PackageName }}
{{else}}
package controller
{{end}}

import (
	"context"
	"hash/fnv"
	"strings"
	"fmt"
	"maps"
	"os"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	{{ if not (isEmptyStr .Resource.Path) -}}
	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
)

const {{ .ConstantPrefix }}Finalizer = "{{ .Resource.Group }}.{{ .Resource.Domain }}/finalizer"

const {{ .ConstantPrefix }}ContainerName = "{{ lower .Resource.Kind }}"

// {{ .ReconcilerName }} reconciles a {{ .Resource.Kind }} object
type {{ .ReconcilerName }} struct {
	client.Client
	Scheme *runtime.Scheme
	Recorder events.EventRecorder
}

// controller-gen generates the RBAC rules in config/rbac from the following markers when you run
// make manifests. The controller reads the {{ .Resource.Kind }}, updates its finalizer and writes its status, so
// it does not need to create or delete it.
// More info: https://book.kubebuilder.io/reference/markers.html

{{ if .Namespaced -}}
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},namespace={{ .ProjectName }}-system,resources={{ .Resource.Plural }},verbs=get;list;watch;update
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},namespace={{ .ProjectName }}-system,resources={{ .Resource.Plural }}/status,verbs=update
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},namespace={{ .ProjectName }}-system,resources={{ .Resource.Plural }}/finalizers,verbs=update
// +kubebuilder:rbac:groups=events.k8s.io,namespace={{ .ProjectName }}-system,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,namespace={{ .ProjectName }}-system,resources=deployments,verbs=get;list;watch;create;update
{{- else -}}
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }},verbs=get;list;watch;update
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }}/status,verbs=update
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }}/finalizers,verbs=update
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update
{{- end }}

// Reconcile moves the current state of the cluster closer to the desired state of the {{ .Resource.Kind }}.
// It must be idempotent: it reads the current state on each run, so running it many times gives the
// same result as running it once.
// More info:
// - About Operator Pattern: https://kubernetes.io/docs/concepts/extend-kubernetes/operator/
// - About Controllers: https://kubernetes.io/docs/concepts/architecture/controller/
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@{{ .ControllerRuntimeVersion }}/pkg/reconcile
func (r *{{ .ReconcilerName }}) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Fetch the {{ .Resource.Kind }}
	cr{{ .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
	err := r.Get(ctx, req.NamespacedName, cr{{ .Resource.Kind }})
	if err != nil {
		if apierrors.IsNotFound(err) {
			// The {{ .Resource.Kind }} was deleted, so there is nothing to reconcile
			log.Info("{{ .Resource.Kind }} resource not found, ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		// The returned error runs the reconcile again
		log.Error(err, "Failed to get {{ lower .Resource.Kind }}")
		return ctrl.Result{}, err
	}

	// Set the conditions to Unknown the first time that the controller sees the {{ .Resource.Kind }}
	if len(cr{{ .Resource.Kind }}.Status.Conditions) == 0 {
		for _, conditionType := range []string{typeAvailable, typeProgressing, typeDegraded} {
			meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, metav1.Condition{Type: conditionType,
				Status: metav1.ConditionUnknown, Reason: reasonReconciling, Message: "Starting reconciliation",
				ObservedGeneration: cr{{ .Resource.Kind }}.Generation})
		}
		if err = r.Status().Update(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to update {{ .Resource.Kind }} status")
			return ctrl.Result{}, err
		}

		// Fetch the {{ .Resource.Kind }} again, so that the next update uses its latest version
		if err := r.Get(ctx, req.NamespacedName, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to re-fetch {{ lower .Resource.Kind }}")
			return ctrl.Result{}, err
		}
	}

	// Add the finalizer, so that the controller can run its cleanup before the {{ .Resource.Kind }} is deleted.
	// The API server rejects a new finalizer on an object that is being deleted.
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if cr{{ .Resource.Kind }}.GetDeletionTimestamp() == nil && !controllerutil.ContainsFinalizer(cr{{ .Resource.Kind }}, {{ .ConstantPrefix }}Finalizer) {
		log.Info("Adding finalizer for {{ .Resource.Kind }}")
		controllerutil.AddFinalizer(cr{{ .Resource.Kind }}, {{ .ConstantPrefix }}Finalizer)
		if err = r.Update(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to update custom resource to add finalizer")
			return ctrl.Result{}, err
		}
	}

	// A {{ .Resource.Kind }} that is being deleted has its deletionTimestamp set
	is{{ .Resource.Kind }}MarkedToBeDeleted := cr{{ .Resource.Kind }}.GetDeletionTimestamp() != nil
	if is{{ .Resource.Kind }}MarkedToBeDeleted {
		return r.finalize{{ .Resource.Kind }}(ctx, cr{{ .Resource.Kind }})
	}

	// Create the Deployment if it does not exist
	found := &appsv1.Deployment{}
	err = r.Get(ctx, types.NamespacedName{Name: cr{{ .Resource.Kind }}.Name, Namespace: cr{{ .Resource.Kind }}.Namespace}, found)
	if apierrors.IsNotFound(err) {
		// Define a new Deployment
		dep, err := r.deploymentFor{{ .Resource.Kind }}(cr{{ .Resource.Kind }})
		if err != nil {
			log.Error(err, "Failed to define new Deployment resource for {{ .Resource.Kind }}")
			if statusErr := r.setFailedConditionsFor{{ .Resource.Kind }}(ctx, cr{{ .Resource.Kind }}, false, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s). See the controller logs for the error", cr{{ .Resource.Kind }}.Name),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update {{ .Resource.Kind }} status")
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
			if statusErr := r.setFailedConditionsFor{{ .Resource.Kind }}(ctx, cr{{ .Resource.Kind }}, false, reasonDeploymentCreateFailed,
				fmt.Sprintf("Failed to create the Deployment for the custom resource (%s). See the controller logs for the error", cr{{ .Resource.Kind }}.Name),
				typeAvailable, typeProgressing); statusErr != nil {
				log.Error(statusErr, "Failed to update {{ .Resource.Kind }} status")
			}
			return ctrl.Result{}, err
		}
		// The new Deployment has no status yet, so Available and Progressing are Unknown. Degraded is
		// False, which clears a failure that an earlier reconcile reported. The controller watches the
		// Deployment (see SetupWithManager), so a change of its status runs the reconcile again.
		if setConditionsFor{{ .ControllerIdentifier }}(cr{{ .Resource.Kind }}, dep) {
			if err := r.Status().Update(ctx, cr{{ .Resource.Kind }}); err != nil {
				log.Error(err, "Failed to update {{ .Resource.Kind }} status")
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

	// Update only the fields that the {{ .Resource.Kind }} owns (see setOwnedFieldsFor{{ .ControllerIdentifier }})
	// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-api-machinery/controllers.md
	var dep *appsv1.Deployment
	if !metav1.IsControlledBy(found, cr{{ .Resource.Kind }}) {
		// Never change a Deployment that this {{ .Resource.Kind }} does not control
		err = fmt.Errorf("the Deployment %s/%s is not controlled by the {{ .Resource.Kind }} %s",
			found.Namespace, found.Name, cr{{ .Resource.Kind }}.Name)
	} else {
		dep, err = r.deploymentFor{{ .Resource.Kind }}(cr{{ .Resource.Kind }})
	}
	if err == nil {
		// Change a copy, so that it can be compared with the Deployment that was read
		desired := found.DeepCopy()
		setOwnedFieldsFor{{ .ControllerIdentifier }}(desired, dep)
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
		// The Deployment is not changed. When the {{ .Resource.Kind }} controls it, its Pods keep running, so
		// Available still follows it and only Progressing is False. Degraded is True in both cases.
		conditionTypes := []string{typeAvailable, typeProgressing}
		changed := false
		if metav1.IsControlledBy(found, cr{{ .Resource.Kind }}) {
			available := availableConditionFor{{ .ControllerIdentifier }}(found)
			available.ObservedGeneration = cr{{ .Resource.Kind }}.Generation
			changed = meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, available)
			conditionTypes = []string{typeProgressing}
		}
		if statusErr := r.setFailedConditionsFor{{ .Resource.Kind }}(ctx, cr{{ .Resource.Kind }}, changed, reasonDeploymentUpdateFailed,
			fmt.Sprintf("Failed to update the Deployment for the custom resource (%s). See the controller logs for the error", cr{{ .Resource.Kind }}.Name),
			conditionTypes...); statusErr != nil {
			log.Error(statusErr, "Failed to update {{ .Resource.Kind }} status")
		}
		return ctrl.Result{}, err
	}

	// Copy the status of the Deployment to the conditions of the {{ .Resource.Kind }}. Write the status only when a
	// condition changed, because every write runs the reconcile again.
	if setConditionsFor{{ .ControllerIdentifier }}(cr{{ .Resource.Kind }}, found) {
		if err := r.Status().Update(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to update {{ .Resource.Kind }} status")
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// finalize{{ .Resource.Kind }} runs the finalizer operations of a {{ .Resource.Kind }} that is being deleted, and then removes
// its finalizer, so that the API server deletes it.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers/
func (r *{{ .ReconcilerName }}) finalize{{ .Resource.Kind }}(ctx context.Context, cr{{ .Resource.Kind }} *{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if controllerutil.ContainsFinalizer(cr{{ .Resource.Kind }}, {{ .ConstantPrefix }}Finalizer) {
		log.Info("Performing finalizer operations for {{ .Resource.Kind }} before deleting CR")

		// Run the finalizer operations. The API server deletes the {{ .Resource.Kind }} only after the finalizer
		// is removed.
		if err := r.doFinalizerOperationsFor{{ .Resource.Kind }}(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to perform finalizer operations for {{ .Resource.Kind }}")
			// Set Degraded to True, so that users see why the custom resource is not deleted. Write the
			// status only when it changed, because every write runs the reconcile again. The finalizer
			// stays, and the returned error runs the reconcile again after a delay.
			if meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, metav1.Condition{Type: typeDegraded,
				Status: metav1.ConditionTrue, Reason: reasonFinalizerFailed,
				Message: fmt.Sprintf("Failed to perform finalizer operations for the custom resource %s. See the controller logs for the error", cr{{ .Resource.Kind }}.Name),
				ObservedGeneration: cr{{ .Resource.Kind }}.Generation}) {
				if statusErr := r.Status().Update(ctx, cr{{ .Resource.Kind }}); statusErr != nil {
					log.Error(statusErr, "Failed to update {{ .Resource.Kind }} status")
				}
			}
			return ctrl.Result{}, err
		}

		// Fetch the {{ .Resource.Kind }} again, so that the next update uses its latest version
		if err := r.Get(ctx, client.ObjectKeyFromObject(cr{{ .Resource.Kind }}), cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to re-fetch {{ lower .Resource.Kind }}")
			return ctrl.Result{}, err
		}

		meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, metav1.Condition{Type: typeDegraded,
			Status: metav1.ConditionFalse, Reason: reasonFinalizing,
			Message: fmt.Sprintf("Finalizer operations for the custom resource %s succeeded", cr{{ .Resource.Kind }}.Name),
			ObservedGeneration: cr{{ .Resource.Kind }}.Generation})

		if err := r.Status().Update(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to update {{ .Resource.Kind }} status")
			return ctrl.Result{}, err
		}

		log.Info("Removing finalizer for {{ .Resource.Kind }} after successfully performing the operations")
		if ok:= controllerutil.RemoveFinalizer(cr{{ .Resource.Kind }}, {{ .ConstantPrefix }}Finalizer); !ok{
			err := fmt.Errorf("finalizer for {{ .Resource.Kind }} was not removed")
			log.Error(err, "Failed to remove finalizer for {{ .Resource.Kind }}")
			return ctrl.Result{}, err
		}

		if err := r.Update(ctx, cr{{ .Resource.Kind }}); err != nil {
			log.Error(err, "Failed to remove finalizer for {{ .Resource.Kind }}")
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// doFinalizerOperationsFor{{ .Resource.Kind }} runs the cleanup that must finish before the {{ .Resource.Kind }} is deleted
func (r *{{ .ReconcilerName }}) doFinalizerOperationsFor{{ .Resource.Kind }}(ctx context.Context,
	cr{{ .Resource.Kind }} *{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}) error {
	// Do not start the cleanup when the reconcile was canceled, for example because the manager stops.
	// The returned error keeps the finalizer, and a later reconcile runs the cleanup.
	if err := ctx.Err(); err != nil {
		return err
	}

	log := logf.FromContext(ctx)
	log.Info("Running the finalizer operations")

	// TODO(user): Add the cleanup steps, for example take a backup or delete resources that the {{ .Resource.Kind }}
	// does not own, such as a PersistentVolumeClaim. Pass ctx to the calls they make, so that they stop when
	// the reconcile is canceled. Return an error when a step fails, so that the finalizer stays and Degraded
	// is set to True.

	// Note: Do not use the finalizer to delete the resources that the {{ .Resource.Kind }} owns, such as the
	// Deployment. The Deployment has an ownerRef to the {{ .Resource.Kind }} (see ctrl.SetControllerReference), so
	// Kubernetes deletes it.
	// More info: https://kubernetes.io/docs/tasks/administer-cluster/use-cascading-deletion/

	// Raise an Event
	r.Recorder.Eventf(cr{{ .Resource.Kind }}, nil, corev1.EventTypeNormal, reasonFinalizing, "DeleteCR",
		"Custom Resource %s is being deleted from the namespace %s",
		cr{{ .Resource.Kind }}.Name,
		cr{{ .Resource.Kind }}.Namespace)
	return nil
}

// deploymentFor{{ .Resource.Kind }} returns the Deployment of the {{ .Resource.Kind }}
func (r *{{ .ReconcilerName }}) deploymentFor{{ .Resource.Kind }}(
	cr{{ .Resource.Kind }} *{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}) (*appsv1.Deployment, error) {
	// Get the Operand image
	image, err := imageFor{{ .ControllerIdentifier }}()
	if err != nil {
    	return nil, err
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cr{{ .Resource.Kind }}.Name,
			Namespace: cr{{ .Resource.Kind }}.Namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: cr{{ .Resource.Kind }}.Spec.Size,
			// The selector cannot change after the Deployment is created, so it has no version label
			// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#label-selector-updates
			Selector: &metav1.LabelSelector{
				MatchLabels: labelsFor{{ .ControllerIdentifier }}(cr{{ .Resource.Kind }}.Name),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labelsWithVersionFor{{ .ControllerIdentifier }}(cr{{ .Resource.Kind }}.Name, image),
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
					// add a field to the {{ .Resource.Kind }} spec and set the value from it here. A value that the
					// {{ .Resource.Kind }} spec does not expose comes from this code, and a change made by hand is
					// lost at the next reconcile. Also set a field that the API server sets by default, such as the
					// protocol of a port, so that a reconcile with nothing to change does not update the Deployment.
					//TODO: scaffold container,
				},
			},
		},
	}

	// Set the ownerRef for the Deployment
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/
	if err := ctrl.SetControllerReference(cr{{ .Resource.Kind }}, dep, r.Scheme); err != nil {
		return nil, err
	}
	return dep, nil
}

// setFailedConditionsFor{{ .Resource.Kind }} sets the given conditions to False and Degraded to True, because the
// reconcile failed. It writes the status only when a condition changed, so a reconcile that fails
// again in the same way does not write it again. changed is true when the caller already changed a
// condition.
func (r *{{ .ReconcilerName }}) setFailedConditionsFor{{ .Resource.Kind }}(ctx context.Context, cr{{ .Resource.Kind }} *{{ .Resource.ImportAlias }}.{{ .Resource.Kind }},
	changed bool, reason, message string, conditionTypes ...string) error {
	for _, conditionType := range conditionTypes {
		if meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, metav1.Condition{Type: conditionType,
			Status: metav1.ConditionFalse, Reason: reason, Message: message,
			ObservedGeneration: cr{{ .Resource.Kind }}.Generation}) {
			changed = true
		}
	}
	if meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, metav1.Condition{Type: typeDegraded,
		Status: metav1.ConditionTrue, Reason: reason, Message: message,
		ObservedGeneration: cr{{ .Resource.Kind }}.Generation}) {
		changed = true
	}
	if !changed {
		return nil
	}
	return r.Status().Update(ctx, cr{{ .Resource.Kind }})
}

// setConditionsFor{{ .ControllerIdentifier }} sets the conditions from the Deployment, and returns true when one of them
// changed. observedGeneration is the generation of the {{ .Resource.Kind }} they were set from.
// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties
func setConditionsFor{{ .ControllerIdentifier }}(cr{{ .Resource.Kind }} *{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}, deployment *appsv1.Deployment) bool {
	changed := false
	// TODO(user): To report another condition, add its type and reasons in conditions.go, a function
	// that returns it, and a call to that function to this list.
	for _, condition := range []metav1.Condition{
		availableConditionFor{{ .ControllerIdentifier }}(deployment),
		progressingConditionFor{{ .ControllerIdentifier }}(deployment),
		degradedConditionFor{{ .ControllerIdentifier }}(deployment),
	} {
		condition.ObservedGeneration = cr{{ .Resource.Kind }}.Generation
		if meta.SetStatusCondition(&cr{{ .Resource.Kind }}.Status.Conditions, condition) {
			changed = true
		}
	}
	return changed
}

// degradedConditionFor{{ .ControllerIdentifier }} returns Degraded for a reconcile that did not fail: True while the
// Deployment reports that it cannot create its Pods, for example when a ResourceQuota refuses them, and
// False otherwise. A ReplicaFailure of a spec the Deployment controller did not observe yet is not reported.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
func degradedConditionFor{{ .ControllerIdentifier }}(deployment *appsv1.Deployment) metav1.Condition {
	if deployment.Status.ObservedGeneration >= deployment.Generation {
		for _, deploymentCondition := range deployment.Status.Conditions {
			if deploymentCondition.Type == appsv1.DeploymentReplicaFailure &&
				deploymentCondition.Status == corev1.ConditionTrue {
				return metav1.Condition{Type: typeDegraded, Status: metav1.ConditionTrue,
					Reason: reasonDeploymentReplicaFailure,
					Message: conditionMessageFor{{ .ControllerIdentifier }}(fmt.Sprintf("Deployment (%s) cannot create its Pods: %s",
						deployment.Name, deploymentCondition.Message))}
			}
		}
	}
	return metav1.Condition{Type: typeDegraded, Status: metav1.ConditionFalse, Reason: reasonReconciled,
		Message: "The {{ .Resource.Kind }} was reconciled"}
}

// availableConditionFor{{ .ControllerIdentifier }} returns Available as the Deployment reports it, or Unknown until it does
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#deployment-status
func availableConditionFor{{ .ControllerIdentifier }}(deployment *appsv1.Deployment) metav1.Condition {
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

// progressingConditionFor{{ .ControllerIdentifier }} returns Progressing as the Deployment reports it. It is Unknown until the
// Deployment controller observes the latest spec, because until then the Deployment reports the
// previous rollout.
// More info: https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#failed-deployment
func progressingConditionFor{{ .ControllerIdentifier }}(deployment *appsv1.Deployment) metav1.Condition {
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
			condition.Message = conditionMessageFor{{ .ControllerIdentifier }}(fmt.Sprintf("Deployment (%s): %s", deployment.Name,
				deploymentCondition.Message))
		}
	}
	return condition
}

// conditionMessageFor{{ .ControllerIdentifier }} cuts a message to the 32768 bytes that a condition message holds. The
// Deployment controller copies errors of the API server into its conditions with no limit, such as the refusal
// of an admission webhook, and the API server refuses the whole status write of a {{ .Resource.Kind }} with a
// longer message.
func conditionMessageFor{{ .ControllerIdentifier }}(message string) string {
	const maxLength = 32768
	if len(message) <= maxLength {
		return message
	}
	// The cut can split a character, and ToValidUTF8 drops its bytes, so the message stays valid UTF-8
	return strings.ToValidUTF8(message[:maxLength], "")
}

// setOwnedFieldsFor{{ .ControllerIdentifier }} sets on the Deployment the fields that the {{ .Resource.Kind }} owns, with the
// values that deploymentFor{{ .Resource.Kind }} returns:
//   - From the {{ .Resource.Kind }} spec: the replicas{{ if not (isEmptyStr .Port) }} and the container port{{ end }}.
//     When the spec changes, its new value is applied.
//   - From the code: the labels that it sets on the Pod template, runAsNonRoot and the seccomp profile of the Pod,
//     and the rest of the container, such as its image (from the {{ upper .Resource.Kind }}_IMAGE environment
//     variable of the manager), image pull policy and security settings.
//
// A change made by hand to these fields, such as another image pull policy, a port or resources added to the
// container, is set back at the next reconcile. The environment variables of the container are kept, such as one set
// with kubectl set env, and so are the other fields of the Deployment, such as kubectl rollout pause, a label added to
// the Pod template, the fsGroup of the Pod, a toleration or another container. The selector cannot change after the
// Deployment is created, so it is not set.
func setOwnedFieldsFor{{ .ControllerIdentifier }}(deployment, desired *appsv1.Deployment) {
	deployment.Spec.Replicas = desired.Spec.Replicas
	// Remove the version label first, because the new image may have no tag
	delete(deployment.Spec.Template.Labels, "app.kubernetes.io/version")
	maps.Copy(deployment.Spec.Template.Labels, desired.Spec.Template.Labels)

	// Set only the security settings of the Pod that deploymentFor{{ .Resource.Kind }} sets, so that the ones that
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
		// deploymentFor{{ .Resource.Kind }} sets wins over one of the same name.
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

// labelsFor{{ .ControllerIdentifier }} returns the labels that select the Pods of the Deployment. They must never change,
// because the selector cannot change. The instance label keeps apart the Pods of two {{ .Resource.Kind }}s in the
// same namespace. Its value is the name of the {{ .Resource.Kind }}. A label value has at most 63 characters, so a
// longer name is cut and gets a hash of the whole name, which keeps two long names apart. The "_" before the hash
// cannot be in the name of a {{ .Resource.Kind }}, so the result is never the name of another one.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/common-labels/
func labelsFor{{ .ControllerIdentifier }}(name string) map[string]string {
	if len(name) > 63 {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(name))
		name = fmt.Sprintf("%s_%08x", name[:54], hash.Sum32())
	}
	return map[string]string{
		"app.kubernetes.io/name": "{{ .ProjectName }}",
		"app.kubernetes.io/instance": name,
	}
}

// labelsWithVersionFor{{ .ControllerIdentifier }} returns the selector labels and, when the image has a tag, the version label
func labelsWithVersionFor{{ .ControllerIdentifier }}(name, image string) map[string]string {
	labels := labelsFor{{ .ControllerIdentifier }}(name)
	if version, ok := versionLabelFor{{ .ControllerIdentifier }}(image); ok {
		labels["app.kubernetes.io/version"] = version
	}
	return labels
}

// versionLabelFor{{ .ControllerIdentifier }} returns the tag of the image. It returns false when the image has no tag, such
// as example.com/image, or when the tag is not a valid label value.
// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set
func versionLabelFor{{ .ControllerIdentifier }}(image string) (string, bool) {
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

// imageFor{{ .ControllerIdentifier }} returns the Operand image. config/manager/manager.yaml sets it on the manager, in the
// {{ upper .Resource.Kind }}_IMAGE environment variable.
func imageFor{{ .ControllerIdentifier }}() (string, error) {
	var imageEnvVar = "{{ upper .Resource.Kind }}_IMAGE"
    image, found := os.LookupEnv(imageEnvVar)
	// An empty value sets no image, so it is reported as a failure, as when the variable is not set
    if !found || strings.TrimSpace(image) == "" {
        return "", fmt.Errorf("the %s environment variable with the image is not set or empty", imageEnvVar)
    }
    return image, nil
}

// SetupWithManager sets up the controller with the Manager. The controller watches the {{ .Resource.Kind }} and
// the Deployment that the {{ .Resource.Kind }} owns. A change of either of them runs the reconcile.
func (r *{{ .ReconcilerName }}) SetupWithManager(mgr ctrl.Manager) error {
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorder("{{ .RecorderName }}")
	}

	return ctrl.NewControllerManagedBy(mgr).
		{{ if not (isEmptyStr .Resource.Path) -}}
		// Run the reconcile when a {{ .Resource.Kind }} is created, updated or deleted
		For(&{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}).
		{{- else -}}
		// Uncomment the following line adding a pointer to an instance of the controlled resource as an argument
		// For().
		{{- end }}
		Named("{{ .ControllerRuntimeName }}").
		// Run the reconcile when the Deployment of a {{ .Resource.Kind }} changes. Owns finds the {{ .Resource.Kind }} from the
		// ownerRef of the Deployment.
		// TODO(user): For each other resource that the controller creates, such as a Service, set its
		// ownerRef, watch it here with Owns, and add an RBAC marker for it.
		// More info: https://book.kubebuilder.io/reference/watching-resources
		Owns(&appsv1.Deployment{}).
		Complete(r)
}
`
