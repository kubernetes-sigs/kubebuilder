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

package appliers

import (
	"fmt"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
)

// applyNameAppliers runs the appliers that make the name label and the name requirements follow
// the chart name, on a resource of the kind input names, or a Deployment.
func applyNameAppliers(detectedPrefix, chartName, input string) string {
	resource := &unstructured.Unstructured{}
	Expect(yaml.Unmarshal([]byte(input), &resource.Object)).To(Succeed())
	if resource.GetKind() == "" {
		resource.SetKind("Deployment")
	}
	return TemplateNameMatchExpressions(detectedPrefix, chartName,
		TemplateHelmLabelValues(detectedPrefix, chartName, input), resource)
}

var _ = Describe("a matchExpressions requirement on the name label", func() {
	// requirement is a matchExpressions item, as sigs.k8s.io/yaml writes it.
	requirement := func(key, operator string, values ...string) string {
		item := fmt.Sprintf(`    - key: %s
      operator: %s
`, key, operator)
		if len(values) > 0 {
			item += "      values:\n      - " + strings.Join(values, "\n      - ") + "\n"
		}
		return item
	}
	selector := func(field string, requirements ...string) string {
		return fmt.Sprintf(`spec:
  %s:
    matchExpressions:
`, field) + strings.Join(requirements, "")
	}
	const chartNameAction = `{{ include "test-project.name" . | quote }}`

	// Selectors with an In requirement on the name label; %s is its value.
	const (
		// A namespaceSelector reads namespace labels, not pod labels.
		namespaceSelectorRequirement = `spec:
  ingress:
  - from:
    - namespaceSelector:
        matchExpressions:
        - key: app.kubernetes.io/name
          operator: In
          values:
          - %s
`
		podSelectorNextToNamespaceSelector = `spec:
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          team: deck
      podSelector:
        matchExpressions:
        - key: app.kubernetes.io/name
          operator: In
          values:
          - %s
`
		// A node affinity term reads node labels, not pod labels.
		nodeAffinityRequirement = `spec:
  affinity:
    nodeAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
        nodeSelectorTerms:
        - matchExpressions:
          - key: app.kubernetes.io/name
            operator: In
            values:
            - %s
`
		notPodSelectorRequirement = `spec:
  storageSelector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - %s
`
		crdSchemaDefaultRequirement = `kind: CustomResourceDefinition
spec:
  default:
    selector:
      matchExpressions:
      - key: app.kubernetes.io/name
        operator: In
        values:
        - %s
`
		podAffinityRequirement = `spec:
  affinity:
    podAntiAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector:
          matchExpressions:
          - key: app.kubernetes.io/name
            operator: In
            values:
            - %s
`
		// A pod affinity term; the second %s sets its namespaces.
		podAffinityInNamespaces = `spec:
  affinity:
    podAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector:
          matchExpressions:
          - key: app.kubernetes.io/name
            operator: In
            values:
            - %s
        %s
        topologyKey: kubernetes.io/hostname
`
		// A pod affinity term that selects by matchLabels; the second %s sets its namespaces.
		podAffinityByLabelsInNamespaces = `spec:
  affinity:
    podAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector:
          matchLabels:
            app.kubernetes.io/managed-by: kustomize
            app.kubernetes.io/name: %s
        %s
        topologyKey: kubernetes.io/hostname
`
		// A weighted term, whose labelSelector is not its first line.
		weightedPodAffinityInNamespaces = `spec:
  affinity:
    podAffinity:
      preferredDuringSchedulingIgnoredDuringExecution:
      - podAffinityTerm:
          labelSelector:
            matchExpressions:
            - key: app.kubernetes.io/name
              operator: In
              values:
              - %s
          %s
          topologyKey: kubernetes.io/hostname
        weight: 1
`
	)

	// A term with namespaces or a namespaceSelector can select pods of other namespaces, which the
	// chart does not rename, so its selector stays as config/ has it.
	DescribeTable("stays as config/ has it in a pod affinity term that selects other namespaces",
		func(template, namespaces string) {
			input := fmt.Sprintf(template, testChartName, namespaces)
			Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(input))
		},
		Entry("a term that lists its namespaces", podAffinityInNamespaces, "namespaces:\n        - shared"),
		Entry("a term that lists its namespaces in flow style", podAffinityInNamespaces, "namespaces: [shared]"),
		Entry("a term with a namespaceSelector", podAffinityInNamespaces,
			"namespaceSelector:\n          matchLabels:\n            team: deck"),
		Entry("a term with a namespaceSelector that selects every namespace", podAffinityInNamespaces,
			"namespaceSelector: {}"),
		Entry("a weighted term with namespaces", weightedPodAffinityInNamespaces,
			"namespaces:\n          - shared"),
	)

	// The chart writes Helm in place of kustomize in managed-by everywhere, as it did before.
	It("keeps the project name in the matchLabels of a pod affinity term that selects other namespaces, "+
		"and writes Helm in its managed-by", func() {
		input := fmt.Sprintf(podAffinityByLabelsInNamespaces, testChartName, "namespaces:\n        - shared")
		Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(strings.Replace(input,
			"managed-by: kustomize", "managed-by: {{ .Release.Service | quote }}", 1)))
	})

	// The namespace of the pod is the release namespace, whose pods the chart renames.
	DescribeTable("follows the chart name in a pod affinity term that selects the namespace of the pod",
		func(template, namespaces string) {
			Expect(applyNameAppliers(testChartName, testChartName,
				fmt.Sprintf(template, testChartName, namespaces))).To(
				Equal(fmt.Sprintf(template, chartNameAction, namespaces)))
		},
		Entry("a term with an empty list of namespaces", podAffinityInNamespaces, "namespaces: []"),
		Entry("a term with a null namespaceSelector", podAffinityInNamespaces, "namespaceSelector: null"),
		Entry("a weighted term with no namespaces", weightedPodAffinityInNamespaces, "namespaces: []"),
	)

	It("follows the chart name in the matchLabels of a pod affinity term without namespaces", func() {
		input := fmt.Sprintf(podAffinityByLabelsInNamespaces, testChartName, "namespaces: []")
		Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(strings.NewReplacer(
			"managed-by: kustomize", "managed-by: {{ .Release.Service | quote }}",
			"name: "+testChartName, "name: "+chartNameAction,
		).Replace(input)))
	})

	// Other forms stay as is: changing them changes what an immutable Deployment selector matches.
	DescribeTable("makes the name in an In requirement of a pod selector follow the chart name, and leaves the rest",
		func(input, want string) {
			Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(want))
		},
		Entry("an In requirement whose only value is the project name",
			selector(selectorField, requirement(appNameKey, "In", testChartName)),
			selector(selectorField, requirement(appNameKey, "In", chartNameAction))),
		Entry("an In requirement whose first value is the project name",
			selector(selectorField, requirement(appNameKey, "In", testChartName, otherValue)),
			selector(selectorField, requirement(appNameKey, "In", chartNameAction, otherValue))),
		Entry("an In requirement whose last value is the project name",
			selector(selectorField, requirement(appNameKey, "In", otherValue, testChartName)),
			selector(selectorField, requirement(appNameKey, "In", otherValue, chartNameAction))),
		Entry("an In requirement with the project name between two other values",
			selector(selectorField, requirement(appNameKey, "In", "admiral", testChartName, "sailor")),
			selector(selectorField,
				requirement(appNameKey, "In", "admiral", chartNameAction, "sailor"))),
		Entry("an In requirement without the project name, which stays",
			selector(selectorField, requirement(appNameKey, "In", "admiral", otherValue)),
			selector(selectorField, requirement(appNameKey, "In", "admiral", otherValue))),
		Entry("an In requirement with the project name and a quoted value",
			selector(selectorField, requirement(appNameKey, "In", testChartName, `"123"`)),
			selector(selectorField, requirement(appNameKey, "In", chartNameAction, `"123"`))),
		Entry("an In requirement with the project name in a namespaceSelector, which reads namespace labels and stays",
			fmt.Sprintf(namespaceSelectorRequirement, testChartName),
			fmt.Sprintf(namespaceSelectorRequirement, testChartName)),
		Entry("an In requirement with the project name in the podSelector next to a namespaceSelector",
			fmt.Sprintf(podSelectorNextToNamespaceSelector, testChartName),
			fmt.Sprintf(podSelectorNextToNamespaceSelector, chartNameAction)),
		Entry("an In requirement with the project name in a node affinity term, which reads node labels and stays",
			fmt.Sprintf(nodeAffinityRequirement, testChartName),
			fmt.Sprintf(nodeAffinityRequirement, testChartName)),
		Entry("an In requirement with the project name under a key that does not select pods, which stays",
			fmt.Sprintf(notPodSelectorRequirement, testChartName),
			fmt.Sprintf(notPodSelectorRequirement, testChartName)),
		Entry("an In requirement with the project name in a default of a CRD schema, which stays",
			fmt.Sprintf(crdSchemaDefaultRequirement, testChartName),
			fmt.Sprintf(crdSchemaDefaultRequirement, testChartName)),
		Entry("an In requirement with the project name in the labelSelector of a pod affinity term",
			fmt.Sprintf(podAffinityRequirement, testChartName),
			fmt.Sprintf(podAffinityRequirement, chartNameAction)),
		Entry("a NotIn requirement with the project name and another value, which leaves out the same pods",
			selector(selectorField, requirement(appNameKey, "NotIn", testChartName, otherValue)),
			selector(selectorField, requirement(appNameKey, "NotIn", chartNameAction, otherValue))),
		Entry("a NotIn requirement whose only value is the project name, which leaves out the same pods",
			selector(selectorField, requirement(appNameKey, "NotIn", testChartName)),
			selector(selectorField, requirement(appNameKey, "NotIn", chartNameAction))),
		Entry("a NotIn requirement with another value only, which stays",
			selector(selectorField, requirement(appNameKey, "NotIn", otherValue)),
			selector(selectorField, requirement(appNameKey, "NotIn", otherValue))),
		Entry("an Exists requirement on the name label, which has no values and stays",
			selector(selectorField, requirement(appNameKey, "Exists")),
			selector(selectorField, requirement(appNameKey, "Exists"))),
		Entry("a DoesNotExist requirement on the name label, which has no values and stays",
			selector(selectorField, requirement(appNameKey, "DoesNotExist")),
			selector(selectorField, requirement(appNameKey, "DoesNotExist"))),
		Entry("an In requirement whose value is the project name and a suffix, which keeps the suffix",
			selector(selectorField, requirement(appNameKey, "In", testChartName+"-proxy")),
			selector(selectorField, requirement(appNameKey, "In",
				`{{ print (include "test-project.name" . | trunc 57) "-proxy" | quote }}`))),
		Entry("an In requirement on another label whose value is the project name, which stays",
			selector(selectorField, requirement("tier", "In", testChartName)),
			selector(selectorField, requirement("tier", "In", testChartName))),
		Entry("a selector with the name requirement before another requirement",
			selector(selectorField, requirement(appNameKey, "In", testChartName), requirement("tier", "In", testChartName)),
			selector(selectorField, requirement(appNameKey, "In", chartNameAction), requirement("tier", "In", testChartName))),
		Entry("a selector with the name requirement after another requirement",
			selector(selectorField,
				requirement("tier", "NotIn", testChartName), requirement(appNameKey, "In", testChartName)),
			selector(selectorField,
				requirement("tier", "NotIn", testChartName), requirement(appNameKey, "In", chartNameAction))),
		Entry("a selector with two In requirements on the name label, each with the project name",
			selector(selectorField,
				requirement(appNameKey, "In", testChartName, otherValue), requirement(appNameKey, "In", testChartName)),
			selector(selectorField,
				requirement(appNameKey, "In", chartNameAction, otherValue),
				requirement(appNameKey, "In", chartNameAction))),
		Entry("an In requirement with the project name in the podSelector of a NetworkPolicy",
			selector("podSelector", requirement(appNameKey, "In", testChartName)),
			selector("podSelector", requirement(appNameKey, "In", chartNameAction))),
		Entry("a NotIn requirement with the project name in the podSelector of a NetworkPolicy, "+
			"which leaves out the same pods",
			selector("podSelector", requirement(appNameKey, "NotIn", testChartName)),
			selector("podSelector", requirement(appNameKey, "NotIn", chartNameAction))),
		Entry("an In requirement with another value and the project name in the selector of a PodDisruptionBudget",
			"kind: PodDisruptionBudget\n"+selector(selectorField, requirement(appNameKey, "In", otherValue, testChartName)),
			"kind: PodDisruptionBudget\n"+selector(selectorField,
				requirement(appNameKey, "In", otherValue, chartNameAction))),
	)
})

var _ = Describe("a chart named differently from the resource prefix", func() {
	It("makes the name requirement follow the chart name", func() {
		input := `spec:
  selector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - project
`

		Expect(applyNameAppliers("project", "mychart", input)).To(ContainSubstring(
			"      values:\n      - {{ include \"mychart.name\" . | quote }}\n"))
	})
})

var _ = Describe("a workload whose pods carry another name label", func() {
	// workload is a Deployment that selects test-project or sailor, with pods named podName.
	workload := func(podName string) string {
		return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: controller-manager
spec:
  selector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - test-project
      - sailor
  template:
    metadata:
      labels:
        app.kubernetes.io/name: ` + podName + "\n"
	}

	It("keeps the name requirement when the pods carry another name", func() {
		Expect(applyNameAppliers(testChartName, testChartName, workload("sailor"))).To(
			ContainSubstring("      values:\n      - test-project\n      - sailor\n"))
	})

	// A pod affinity term selects other pods, such as the manager pods, which the chart renames.
	It("follows the chart name in a pod affinity term, also when the pods carry another name", func() {
		storeWithPodAffinity := `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
spec:
  selector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - test-project
      - sailor-store
  template:
    metadata:
      labels:
        app.kubernetes.io/name: sailor-store
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values:
                - test-project
            topologyKey: kubernetes.io/hostname
`

		got := applyNameAppliers(testChartName, testChartName, storeWithPodAffinity)
		Expect(got).To(ContainSubstring("      values:\n      - test-project\n      - sailor-store\n  template:"),
			"the selector of the workload stays as config/ has it")
		Expect(got).To(ContainSubstring(
			"                values:\n                - {{ include \"test-project.name\" . | quote }}\n"),
			"the pod affinity term follows the chart name")
	})
})

var _ = Describe("a project name that YAML quotes", func() {
	It("stays in the name label and in the name requirement alike", func() {
		quotedName := `metadata:
  labels:
    app.kubernetes.io/name: "123"
spec:
  selector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - "123"
      - alternate
`

		got := applyNameAppliers("123", testChartName, quotedName)
		Expect(got).To(ContainSubstring("    app.kubernetes.io/name: \"123\"\n"))
		Expect(got).To(HaveSuffix("      values:\n      - \"123\"\n      - alternate\n"))
	})
})

// newKey is a key config/ does not have.

var _ = Describe("SelectorExcludedHelmLabels", func() {
	DescribeTable("returns the Helm labels that the selector excludes and the pods do not have",
		func(requirements string, podLabels string, want common.OmittedHelmLabels) {
			deployment := &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(`kind: Deployment
spec:
  selector:
    matchExpressions:
`+requirements+`
  template:
    metadata:
      labels:
        control-plane: controller-manager
`+podLabels), &deployment.Object)).To(Succeed())

			Expect(SelectorExcludedHelmLabels(deployment, nil, "project")).To(Equal(want))
		},
		Entry("DoesNotExist, which excludes the label always, and NotIn, which excludes its values",
			"    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}\n"+
				"    - {key: helm.sh/chart, operator: NotIn, values: [project-0.2.0]}", "",
			common.OmittedHelmLabels{
				Always:    []string{common.LabelAppManagedBy},
				IfValueIn: map[string][]string{common.LabelHelmChart: {"project-0.2.0"}},
			}),
		Entry("a NotIn on the name label with the project name, which follows the chart name and excludes it always",
			"    - {key: app.kubernetes.io/name, operator: NotIn, values: [project, sidecar]}", "",
			common.OmittedHelmLabels{Always: []string{common.LabelAppName}}),
		Entry("a NotIn on the name label with other names only, which excludes those names",
			"    - {key: app.kubernetes.io/name, operator: NotIn, values: [sidecar]}", "",
			common.OmittedHelmLabels{IfValueIn: map[string][]string{common.LabelAppName: {otherValue}}}),
		Entry("DoesNotExist and NotIn on the same label, which excludes it always",
			"    - {key: app.kubernetes.io/instance, operator: DoesNotExist}\n"+
				"    - {key: app.kubernetes.io/instance, operator: NotIn, values: [captain]}", "",
			common.OmittedHelmLabels{Always: []string{common.LabelAppInstance}}),
		Entry("a requirement on another label", "    - {key: crew.testproject.org/team, operator: DoesNotExist}", "",
			common.OmittedHelmLabels{}),
		Entry("an In or Exists requirement on a Helm label",
			"    - {key: app.kubernetes.io/name, operator: Exists}\n"+
				"    - {key: app.kubernetes.io/instance, operator: In, values: [captain]}", "", common.OmittedHelmLabels{}),
		Entry("a NotIn on a Helm label the pods already have, which config/ decides",
			"    - {key: app.kubernetes.io/name, operator: NotIn, values: [sidecar]}",
			"        app.kubernetes.io/name: project\n", common.OmittedHelmLabels{}),
	)

	DescribeTable("returns the Helm labels that a selector of another resource excludes, when it matches the pods",
		func(other string, want common.OmittedHelmLabels) {
			manager, object := &unstructured.Unstructured{}, &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(managerWithTier), &manager.Object)).To(Succeed())
			Expect(yaml.Unmarshal([]byte(other), &object.Object)).To(Succeed())

			Expect(SelectorExcludedHelmLabels(manager, []*unstructured.Unstructured{object}, "project")).To(Equal(want))
		},
		Entry("a budget that excludes managed-by", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, common.OmittedHelmLabels{Always: []string{common.LabelAppManagedBy}}),
		Entry("a NetworkPolicy peer that excludes instance", `kind: NetworkPolicy
spec:
  podSelector: {}
  ingress:
  - from:
    - podSelector:
        matchLabels:
          control-plane: controller-manager
        matchExpressions:
        - {key: app.kubernetes.io/instance, operator: NotIn, values: [first-mate]}
`, common.OmittedHelmLabels{IfValueIn: map[string][]string{common.LabelAppInstance: {"first-mate"}}}),
		Entry("a pod affinity term of another workload that excludes helm.sh/chart", `kind: StatefulSet
spec:
  template:
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                crew.testproject.org/tier: backend
              matchExpressions:
              - {key: helm.sh/chart, operator: DoesNotExist}
            topologyKey: kubernetes.io/hostname
`, common.OmittedHelmLabels{Always: []string{common.LabelHelmChart}}),
		// The term stays as config/ has it, so its project name does not follow the chart name.
		Entry("a pod affinity term in other namespaces with a NotIn on the project name, "+
			"which excludes the name only when it is the project name", `kind: StatefulSet
spec:
  template:
    spec:
      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                crew.testproject.org/tier: backend
              matchExpressions:
              - {key: app.kubernetes.io/name, operator: NotIn, values: [project]}
            namespaces: [shared]
            topologyKey: kubernetes.io/hostname
`, common.OmittedHelmLabels{IfValueIn: map[string][]string{common.LabelAppName: {"project"}}}),
		Entry("a budget that selects other pods, which the manager pods do not affect", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: frontend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, common.OmittedHelmLabels{}),
		Entry("a volume claim, whose selector selects volumes", `kind: PersistentVolumeClaim
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, common.OmittedHelmLabels{}),
	)
})

// managerWithTier is a manager Deployment whose pods also have crew.testproject.org/tier: backend.
const managerWithTier = `kind: Deployment
spec:
  selector:
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
        crew.testproject.org/tier: backend
`

var _ = Describe("PodSelectorKeys with selectors of other resources", func() {
	DescribeTable("adds the keys of a selector that matches the manager pods",
		func(other string, want []string) {
			manager, object := &unstructured.Unstructured{}, &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(managerWithTier), &manager.Object)).To(Succeed())
			Expect(yaml.Unmarshal([]byte(other), &object.Object)).To(Succeed())

			Expect(selectorKeysOf(manager, []*unstructured.Unstructured{object})).To(Equal(want))
		},
		Entry("a required pod affinity term of another workload", `kind: StatefulSet
spec:
  template:
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                crew.testproject.org/tier: backend
            topologyKey: kubernetes.io/hostname
`, []string{controlPlaneKey, tierLabelKey}),
		Entry("a preferred pod anti-affinity term of another workload", `kind: Deployment
spec:
  template:
    spec:
      affinity:
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 1
            podAffinityTerm:
              labelSelector:
                matchLabels:
                  crew.testproject.org/tier: backend
              topologyKey: kubernetes.io/hostname
`, []string{controlPlaneKey, tierLabelKey}),
		Entry("a volume claim, whose selector selects volumes, not pods", `kind: PersistentVolumeClaim
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
`, []string{controlPlaneKey}),
		Entry("a pod affinity term that selects other pods", `kind: StatefulSet
spec:
  template:
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                crew.testproject.org/tier: frontend
            topologyKey: kubernetes.io/hostname
`, []string{controlPlaneKey}),
		Entry("a budget that also needs the instance label, which the chart adds at install", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
      crew.testproject.org/tier: backend
`, []string{controlPlaneKey, common.LabelAppInstance, tierLabelKey}),
		Entry("a budget that needs only the instance label, which cannot be checked before install",
			`kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
`, []string{controlPlaneKey}),
	)
})

var _ = Describe("a name requirement in a selector of volumes", func() {
	DescribeTable("stays as config/ has it, as volumes keep their labels",
		func(input string) {
			resource := &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(input), &resource.Object)).To(Succeed())

			Expect(TemplateNameMatchExpressions(testChartName, testChartName, input, resource)).To(Equal(input))
		},
		Entry("the selector of a volume claim template of a StatefulSet", `kind: StatefulSet
spec:
  volumeClaimTemplates:
  - metadata:
      name: sailor-claim
    spec:
      selector:
        matchExpressions:
        - key: app.kubernetes.io/name
          operator: In
          values:
          - test-project
`),
		Entry("the selector of the claim template of an ephemeral volume of a Deployment", `kind: Deployment
spec:
  template:
    spec:
      volumes:
      - name: scratch
        ephemeral:
          volumeClaimTemplate:
            spec:
              selector:
                matchExpressions:
                - key: app.kubernetes.io/name
                  operator: In
                  values:
                  - test-project
`),
		Entry("the selector of a PersistentVolumeClaim", `kind: PersistentVolumeClaim
spec:
  selector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: In
      values:
      - test-project
`),
	)
})

var _ = Describe("PodSelectorKeys with selectors that find the pods only by the Helm labels", func() {
	DescribeTable("returns the selector for the chart to check against the release",
		func(other string, wantKeys []string, want [][]common.LabelRequirement) {
			manager, object := &unstructured.Unstructured{}, &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(managerWithTier), &manager.Object)).To(Succeed())
			Expect(yaml.Unmarshal([]byte(other), &object.Object)).To(Succeed())

			others := []*unstructured.Unstructured{object}
			keys, releaseSelectors := PodSelectorKeys(manager, others, testChartName, testChartName)
			Expect(keys).To(Equal(wantKeys))
			Expect(releaseSelectors).To(Equal(want))
		},
		Entry("a Service that selects by the instance label", `kind: Service
spec:
  selector:
    app.kubernetes.io/instance: captain
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
			{Key: common.LabelAppInstance, Operator: "In", Values: []string{quotedCaptain}},
		}}),
		// The check does not compare the value of managed-by, which config/ may set to anything.
		Entry("a budget whose matchLabels has a managed-by value",
			`kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
      app.kubernetes.io/managed-by: kustomize
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
				{Key: common.LabelAppInstance, Operator: "In", Values: []string{quotedCaptain}},
				{Key: common.LabelAppManagedBy, Operator: operatorNotIn, Values: []string{}},
			}}),
		Entry("a budget whose matchExpressions has a managed-by value",
			`kind: PodDisruptionBudget
spec:
  selector:
    matchExpressions:
    - {key: app.kubernetes.io/instance, operator: In, values: [captain]}
    - {key: app.kubernetes.io/managed-by, operator: NotIn, values: [kustomize]}
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
				{Key: common.LabelAppInstance, Operator: "In", Values: []string{quotedCaptain}},
				{Key: common.LabelAppManagedBy, Operator: operatorNotIn, Values: []string{}},
			}}),
		Entry("a budget on the name label, whose project name follows the chart name", `kind: PodDisruptionBudget
spec:
  selector:
    matchExpressions:
    - {key: app.kubernetes.io/name, operator: In, values: [test-project, test-project-webhook, sidecar]}
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
			{Key: common.LabelAppName, Operator: "In", Values: []string{
				`"sidecar"`,
				`(include "test-project.name" .)`,
				`(print (include "test-project.name" . | trunc 55) "-webhook")`,
			}},
		}}),
		// The term stays as config/ has it, so the chart checks the values as config/ has them.
		Entry("a pod affinity term in other namespaces whose matchLabels has a managed-by value", `kind: Deployment
spec:
  template:
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - topologyKey: kubernetes.io/hostname
            namespaceSelector: {}
            labelSelector:
              matchLabels:
                app.kubernetes.io/instance: captain
                app.kubernetes.io/managed-by: kustomize
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
			{Key: common.LabelAppInstance, Operator: "In", Values: []string{quotedCaptain}},
			{Key: common.LabelAppManagedBy, Operator: operatorNotIn, Values: []string{}},
		}}),
		Entry("a pod affinity term in other namespaces on the name label, whose project name stays", `kind: Deployment
spec:
  template:
    spec:
      affinity:
        podAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 1
            podAffinityTerm:
              labelSelector:
                matchExpressions:
                - {key: app.kubernetes.io/name, operator: In, values: [test-project]}
                - {key: app.kubernetes.io/managed-by, operator: In, values: [kustomize]}
              namespaceSelector: {}
              topologyKey: kubernetes.io/hostname
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
			{Key: common.LabelAppManagedBy, Operator: operatorNotIn, Values: []string{}},
			{Key: common.LabelAppName, Operator: "In", Values: []string{`"test-project"`}},
		}}),
		Entry("a budget with each operator", `kind: PodDisruptionBudget
spec:
  selector:
    matchExpressions:
    - {key: app.kubernetes.io/instance, operator: NotIn, values: [first-mate, captain]}
    - {key: app.kubernetes.io/managed-by, operator: Exists}
    - {key: helm.sh/chart, operator: DoesNotExist}
`, []string{controlPlaneKey}, [][]common.LabelRequirement{{
			{Key: common.LabelAppInstance, Operator: operatorNotIn, Values: []string{quotedCaptain, `"first-mate"`}},
			{Key: common.LabelAppManagedBy, Operator: "Exists", Values: []string{}},
			{Key: common.LabelHelmChart, Operator: "DoesNotExist", Values: []string{}},
		}}),
		Entry("a selector that also has a label the pods have, which counts it as written", `kind: Service
spec:
  selector:
    app.kubernetes.io/instance: captain
    crew.testproject.org/tier: backend
`, []string{controlPlaneKey, common.LabelAppInstance, tierLabelKey}, nil),
		Entry("a selector with a label the pods do not have", `kind: Service
spec:
  selector:
    crew.testproject.org/tier: frontend
`, []string{controlPlaneKey}, nil),
	)
})

// quotedCaptain is the release captain as a Helm argument.
var quotedCaptain = strconv.Quote(testReleaseName)

// selectorKeysOf returns the label keys PodSelectorKeys returns, without the release selectors.
func selectorKeysOf(deployment *unstructured.Unstructured, others []*unstructured.Unstructured) []string {
	keys, _ := PodSelectorKeys(deployment, others, testChartName, testChartName)
	return keys
}
