/*
Copyright 2026 The Kubernetes Authors.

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

// Package common provides shared constants for the Helm v2-alpha plugin.
package common

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

// PodTemplateLabels returns the labels of the pod template of a workload, or nil. A null value reads
// as an empty string, as Kubernetes reads it, so one null entry does not hide the other labels.
func PodTemplateLabels(workload map[string]any) map[string]string {
	labels, _, _ := unstructured.NestedNullCoercingStringMap(workload, "spec", "template", "metadata", "labels")
	return labels
}

// PodTemplateAnnotations returns the annotations of the pod template of a workload, or nil. A null
// value reads as an empty string, as Kubernetes reads it.
func PodTemplateAnnotations(workload map[string]any) map[string]string {
	annotations, _, _ := unstructured.NestedNullCoercingStringMap(
		workload, "spec", "template", "metadata", "annotations")
	return annotations
}
