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

// Condition types and reasons shared by the controllers of this package. Conditions are how users
// and tools, such as kubectl wait, see the state of a custom resource without reading its Deployment
// and Pods. Each condition is True, False or Unknown, and has a reason, a CamelCase identifier of why
// its status last changed, and a message for humans.
// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

// Condition types
const (
	// typeAvailable follows the Available condition of the Deployment of the custom resource: True
	// when the Deployment has at least the minimum number of available Pods that its rollout
	// strategy requires. It does not tell whether the latest rollout has finished: see typeProgressing.
	typeAvailable = "Available"
	// typeProgressing reports whether the Deployment of the custom resource is rolling out its Pods
	// or has finished.
	typeProgressing = "Progressing"
)

// Condition reasons
const (
	// reasonReconciling is set when the controller has started to reconcile the custom resource
	// and does not know yet the state of its Deployment.
	reasonReconciling = "Reconciling"
	// reasonDeploymentAvailable is set when the Deployment reports that it is available.
	reasonDeploymentAvailable = "DeploymentAvailable"
	// reasonDeploymentUnavailable is set when the Deployment reports that it is not available.
	reasonDeploymentUnavailable = "DeploymentUnavailable"
	// reasonDeploymentNotObserved is set until the Deployment controller observes the latest
	// spec of the Deployment.
	reasonDeploymentNotObserved = "DeploymentNotObserved"
	// reasonDeploymentCreateFailed is set when the Deployment cannot be defined or created.
	reasonDeploymentCreateFailed = "DeploymentCreateFailed"
	// reasonDeploymentUpdateFailed is set when the Deployment cannot be updated.
	reasonDeploymentUpdateFailed = "DeploymentUpdateFailed"
)

// Event reasons. Like the reason of a condition, the reason of an Event is a CamelCase identifier
// of what happened, so that users and tools can filter Events by it.
// More info: https://kubernetes.io/docs/reference/kubernetes-api/cluster-resources/event-v1/
const (
	// reasonFinalizing is set on the Event raised while the finalizer operations of a custom
	// resource run, before the custom resource is deleted.
	reasonFinalizing = "Finalizing"
)
