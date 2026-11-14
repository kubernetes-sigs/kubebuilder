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

package helpers

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2" //nolint:staticcheck
	. "github.com/onsi/gomega"    //nolint:staticcheck
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

// The labels and annotations that SetHelmMetadataValues sets in the values of the chart.
const (
	teamLabelKey      = "crew.testproject.org/team"
	tierLabelKey      = "crew.testproject.org/tier"
	sizeLabelKey      = "crew.testproject.org/size"
	noteAnnotationKey = "crew.testproject.org/note"
	controlPlaneKey   = "control-plane"
	controllerManager = "controller-manager"
	tierLabelValue    = "backend"
)

// metadataTeam returns the value of the team label, which names the test, so a CRD that another
// test kept does not match it.
func metadataTeam(kbc *utils.TestContext) string {
	return "e2e-" + kbc.TestSuffix
}

// SetHelmMetadataValues sets labels and annotations in the values.yaml of the chart in kbc.Dir: on
// the manager Deployment, its Pods, the ServiceAccount, and the CRDs. The size label is a number,
// which the chart renders as a string.
func SetHelmMetadataValues(kbc *utils.TestContext) {
	valuesPath := filepath.Join(kbc.Dir, "dist", "chart", "values.yaml")
	team := metadataTeam(kbc)
	edits := []struct{ commented, set string }{
		{
			"  ## Custom Deployment labels\n  ##\n  # labels: {}",
			"  labels:\n    " + teamLabelKey + ": " + team,
		},
		{
			"  ## Custom Deployment annotations\n  ##\n  # annotations: {}",
			"  annotations:\n    " + noteAnnotationKey + ": deployment",
		},
		{
			"  # pod:\n  #   labels: {}\n  #   annotations: {}",
			"  pod:\n    labels:\n      " + tierLabelKey + ": " + tierLabelValue + "\n      " + sizeLabelKey +
				": 3\n    annotations:\n      " + noteAnnotationKey + ": pod",
		},
		{
			"  ## Custom ServiceAccount annotations\n  ##\n  # annotations: {}",
			"  annotations:\n    " + noteAnnotationKey + ": service-account",
		},
		{
			"  ## Custom CRD labels\n  ##\n  # labels: {}",
			"  labels:\n    " + teamLabelKey + ": " + team,
		},
	}
	for _, edit := range edits {
		ExpectWithOffset(1, pluginutil.ReplaceInFile(valuesPath, edit.commented, edit.set)).To(Succeed(),
			"values.yaml has no %q", edit.commented)
	}
}

// jsonPathKey returns key as a field of a kubectl jsonpath, with its dots escaped.
func jsonPathKey(key string) string {
	return strings.ReplaceAll(key, ".", `\.`)
}

// expectField checks that the field at jsonPath of the object in the manager namespace has the value
// want.
func expectField(kbc *utils.TestContext, jsonPath, want string, object ...string) {
	out, err := kbc.Kubectl.Get(true, append(object, "-o", "jsonpath="+jsonPath)...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, out).To(Equal(want), "%s of %v", jsonPath, object)
}

// ValidateHelmMetadataValues checks that the live objects of the release have the labels and
// annotations that SetHelmMetadataValues set, so the API server accepted what the chart rendered.
// namePrefix is the start of the resource names, as Run computes it.
func ValidateHelmMetadataValues(kbc *utils.TestContext, namePrefix string) {
	deployment := namePrefix + "-controller-manager"
	team := metadataTeam(kbc)

	By("verifying the manager Deployment has the labels and annotations from the values")
	expectField(kbc, "{.metadata.labels."+jsonPathKey(teamLabelKey)+"}", team, "deployment", deployment)
	expectField(kbc, "{.metadata.annotations."+jsonPathKey(noteAnnotationKey)+"}", "deployment",
		"deployment", deployment)

	By("verifying the manager Pods have the labels and annotations from the values, and their selector label")
	pod := GetControllerPodName(kbc)
	expectField(kbc, "{.metadata.labels."+jsonPathKey(tierLabelKey)+"}", tierLabelValue, "pod", pod)
	expectField(kbc, "{.metadata.labels."+jsonPathKey(sizeLabelKey)+"}", "3", "pod", pod)
	expectField(kbc, "{.metadata.annotations."+jsonPathKey(noteAnnotationKey)+"}", "pod", "pod", pod)
	expectField(kbc, "{.metadata.labels."+jsonPathKey(controlPlaneKey)+"}", controllerManager, "pod", pod)

	By("verifying the ServiceAccount has the annotation from the values")
	expectField(kbc, "{.metadata.annotations."+jsonPathKey(noteAnnotationKey)+"}", "service-account",
		"serviceaccount", namePrefix+"-controller-manager")

	By("verifying every CRD of the release has the label from the values and keeps helm.sh/resource-policy")
	crdsJSON, err := kbc.Kubectl.Get(false, "crd", "-o", "json")
	Expect(err).NotTo(HaveOccurred())
	var crds struct {
		Items []struct {
			metav1.ObjectMeta `json:"metadata"`
		} `json:"items"`
	}
	Expect(json.Unmarshal([]byte(crdsJSON), &crds)).To(Succeed())
	release := "e2e-" + kbc.TestSuffix
	var releaseCRDs []string
	for _, crd := range crds.Items {
		// Helm records the release of each object it installs in this annotation.
		if crd.Annotations["meta.helm.sh/release-name"] != release {
			continue
		}
		releaseCRDs = append(releaseCRDs, crd.Name)
		Expect(crd.Labels).To(HaveKeyWithValue(teamLabelKey, team), "CRD %s", crd.Name)
		Expect(crd.Annotations).To(HaveKeyWithValue("helm.sh/resource-policy", "keep"), "CRD %s", crd.Name)
	}
	Expect(releaseCRDs).NotTo(BeEmpty(), "the release %s installed no CRD", release)
}

// ValidateHelmUpgradeOfPodLabel upgrades the release with another value for a Pod label, and checks
// that the upgrade keeps the Deployment selector, which Kubernetes does not allow to change, and
// that the new Pods have the label and turn ready.
func ValidateHelmUpgradeOfPodLabel(kbc *utils.TestContext, namePrefix string) {
	const nextTier = "frontend"
	deployment := namePrefix + "-controller-manager"
	selectorBefore, err := kbc.Kubectl.Get(true, "deployment", deployment, "-o", "jsonpath={.spec.selector}")
	Expect(err).NotTo(HaveOccurred())

	By("upgrading the release with another value for a Pod label")
	Expect(kbc.HelmUpgradeRelease("manager.pod.labels." + jsonPathKey(tierLabelKey) + "=" + nextTier)).To(Succeed())

	By("waiting for the manager Pods to roll out with the new label")
	_, err = kbc.Kubectl.CommandInNamespace("rollout", "status", "deployment/"+deployment,
		"--timeout="+fmt.Sprint(DefaultTimeout))
	Expect(err).NotTo(HaveOccurred())
	_, err = kbc.Kubectl.Wait(true, "--for=condition=Ready", "pod",
		"-l", fmt.Sprintf("%s=%s,%s=%s", tierLabelKey, nextTier, controlPlaneKey, controllerManager),
		"--timeout="+fmt.Sprint(DefaultTimeout))
	Expect(err).NotTo(HaveOccurred())
	expectField(kbc, "{.metadata.labels."+jsonPathKey(tierLabelKey)+"}", nextTier,
		"pod", GetControllerPodName(kbc))

	By("verifying the upgrade kept the Deployment selector")
	expectField(kbc, "{.spec.selector}", selectorBefore, "deployment", deployment)
}

// ValidateNetworkPoliciesSelectManagerPods checks that the podSelector of each NetworkPolicy in the
// manager namespace, with its matchLabels and matchExpressions, selects exactly the manager Pod among
// the Pods of the namespace, and that the Pod has the name label nameLabel.
func ValidateNetworkPoliciesSelectManagerPods(kbc *utils.TestContext, nameLabel string) {
	pod := GetControllerPodName(kbc)
	expectField(kbc, "{.metadata.labels.app\\.kubernetes\\.io/name}", nameLabel, "pod", pod)

	podsJSON, err := kbc.Kubectl.Get(true, "pods", "-o", "json")
	Expect(err).NotTo(HaveOccurred())
	var pods struct {
		Items []struct {
			metav1.ObjectMeta `json:"metadata"`
		} `json:"items"`
	}
	Expect(json.Unmarshal([]byte(podsJSON), &pods)).To(Succeed())

	policiesJSON, err := kbc.Kubectl.Get(true, "networkpolicy", "-o", "json")
	Expect(err).NotTo(HaveOccurred())
	var policies struct {
		Items []struct {
			metav1.ObjectMeta `json:"metadata"`
			Spec              struct {
				PodSelector metav1.LabelSelector `json:"podSelector"`
			} `json:"spec"`
		} `json:"items"`
	}
	Expect(json.Unmarshal([]byte(policiesJSON), &policies)).To(Succeed())
	Expect(policies.Items).NotTo(BeEmpty())

	for _, policy := range policies.Items {
		selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
		Expect(err).NotTo(HaveOccurred(), "%s has an invalid podSelector", policy.Name)
		Expect(selector.Empty()).To(BeFalse(), "%s selects every Pod in the namespace", policy.Name)

		var selected []string
		for _, candidate := range pods.Items {
			if candidate.DeletionTimestamp == nil && selector.Matches(labels.Set(candidate.Labels)) {
				selected = append(selected, candidate.Name)
			}
		}
		Expect(selected).To(Equal([]string{pod}),
			"%s with podSelector %s must select exactly the manager Pod", policy.Name, selector)
	}
}
