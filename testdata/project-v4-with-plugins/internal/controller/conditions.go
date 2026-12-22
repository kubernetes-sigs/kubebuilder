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

// Condition types and reasons shared by the controllers of this package. Users and tools, such as
// kubectl wait, read the conditions to see the state of a custom resource.
// More info: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

// Condition types
const (
	// typeAvailable is True when the Deployment has the minimum number of available Pods
	typeAvailable = "Available"
	// typeProgressing reports the rollout of the Deployment
	typeProgressing = "Progressing"
	// typeDegraded is True when the last reconcile failed: the Deployment cannot be created or updated, or
	// the finalizer operations fail, so the custom resource cannot be deleted. It is also True while the
	// Deployment cannot create its Pods
	typeDegraded = "Degraded"
)

// Condition reasons
const (
	// reasonReconciling is used until the Deployment reports its status
	reasonReconciling = "Reconciling"
	// reasonDeploymentAvailable is used when the Deployment is available
	reasonDeploymentAvailable = "DeploymentAvailable"
	// reasonDeploymentUnavailable is used when the Deployment is not available
	reasonDeploymentUnavailable = "DeploymentUnavailable"
	// reasonDeploymentNotObserved is used until the Deployment controller observes the latest spec
	reasonDeploymentNotObserved = "DeploymentNotObserved"
	// reasonDeploymentCreateFailed is used when the Deployment cannot be created
	reasonDeploymentCreateFailed = "DeploymentCreateFailed"
	// reasonDeploymentUpdateFailed is used when the Deployment cannot be updated
	reasonDeploymentUpdateFailed = "DeploymentUpdateFailed"
	// reasonFinalizing is used for the finalizer operations, on the Degraded condition and their Event
	reasonFinalizing = "Finalizing"
	// reasonFinalizerFailed is used when the finalizer operations fail
	reasonFinalizerFailed = "FinalizerFailed"
	// reasonReconciled is used when Degraded is False, because the last reconcile did not fail
	reasonReconciled = "Reconciled"
	// reasonDeploymentReplicaFailure is used when the Deployment reports that it cannot create its Pods
	reasonDeploymentReplicaFailure = "DeploymentReplicaFailure"
)

// Reasons that the Deployment controller sets
const (
	// reasonNewReplicaSetAvailable is set on Progressing when the rollout of the Deployment is complete
	reasonNewReplicaSetAvailable = "NewReplicaSetAvailable"
)
