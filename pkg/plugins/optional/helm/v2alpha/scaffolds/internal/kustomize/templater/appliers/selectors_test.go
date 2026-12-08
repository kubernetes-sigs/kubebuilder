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
		customSelectorRequirement = `spec:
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

	// The name follows the chart name in every selector of pods, whatever namespaces the term selects.
	DescribeTable("follows the chart name in a pod affinity term, whatever namespaces it selects",
		func(template, namespaces string) {
			Expect(applyNameAppliers(testChartName, testChartName,
				fmt.Sprintf(template, testChartName, namespaces))).To(
				Equal(fmt.Sprintf(template, chartNameAction, namespaces)))
		},
		Entry("a term with an empty list of namespaces", podAffinityInNamespaces, "namespaces: []"),
		Entry("a term with a null namespaceSelector", podAffinityInNamespaces, "namespaceSelector: null"),
		Entry("a weighted term with no namespaces", weightedPodAffinityInNamespaces, "namespaces: []"),
		Entry("a term that lists its namespaces", podAffinityInNamespaces, "namespaces:\n        - shared"),
		Entry("a term with a namespaceSelector", podAffinityInNamespaces,
			"namespaceSelector:\n          matchLabels:\n            team: deck"),
		Entry("a term with a namespaceSelector that selects every namespace", podAffinityInNamespaces,
			"namespaceSelector: {}"),
		Entry("a weighted term with namespaces", weightedPodAffinityInNamespaces,
			"namespaces:\n          - shared"),
	)

	DescribeTable("follows the chart name and writes Helm in managed-by in the matchLabels of a pod affinity term",
		func(namespaces string) {
			input := fmt.Sprintf(podAffinityByLabelsInNamespaces, testChartName, namespaces)
			Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(strings.NewReplacer(
				"managed-by: kustomize", "managed-by: {{ .Release.Service | quote }}",
				"name: "+testChartName, "name: "+chartNameAction,
			).Replace(input)))
		},
		Entry("a term without namespaces", "namespaces: []"),
		Entry("a term that lists its namespaces", "namespaces:\n        - shared"),
	)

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
		Entry("an In requirement with the project name in a selector of another name, such as one of a custom resource",
			fmt.Sprintf(customSelectorRequirement, testChartName),
			fmt.Sprintf(customSelectorRequirement, chartNameAction)),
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
		func(requirements string, podLabels string, want []string) {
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

			Expect(SelectorExcludedHelmLabels(deployment, nil)).To(Equal(want))
		},
		Entry("DoesNotExist and NotIn, each of which excludes its label",
			"    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}\n"+
				"    - {key: helm.sh/chart, operator: NotIn, values: [project-0.2.0]}", "",
			[]string{common.LabelAppManagedBy, common.LabelHelmChart}),
		Entry("a NotIn on the name label",
			"    - {key: app.kubernetes.io/name, operator: NotIn, values: [sidecar]}", "",
			[]string{common.LabelAppName}),
		Entry("DoesNotExist and NotIn on the same label, which excludes it once",
			"    - {key: app.kubernetes.io/instance, operator: DoesNotExist}\n"+
				"    - {key: app.kubernetes.io/instance, operator: NotIn, values: [captain]}", "",
			[]string{common.LabelAppInstance}),
		Entry("a requirement on another label", "    - {key: crew.testproject.org/team, operator: DoesNotExist}", "",
			[]string(nil)),
		Entry("an In or Exists requirement on a Helm label",
			"    - {key: app.kubernetes.io/name, operator: Exists}\n"+
				"    - {key: app.kubernetes.io/instance, operator: In, values: [captain]}", "", []string(nil)),
		Entry("a NotIn on a Helm label the pods already have, which config/ decides",
			"    - {key: app.kubernetes.io/name, operator: NotIn, values: [sidecar]}",
			"        app.kubernetes.io/name: project\n", []string(nil)),
	)

	DescribeTable("returns the Helm labels that a selector of another resource excludes, when it matches the pods",
		func(other string, want []string) {
			manager, object := &unstructured.Unstructured{}, &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(managerWithTier), &manager.Object)).To(Succeed())
			Expect(yaml.Unmarshal([]byte(other), &object.Object)).To(Succeed())

			Expect(SelectorExcludedHelmLabels(manager, []*unstructured.Unstructured{object})).To(Equal(want))
		},
		Entry("a budget that excludes managed-by", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, []string{common.LabelAppManagedBy}),
		Entry("a NetworkPolicy whose podSelector excludes instance", `kind: NetworkPolicy
spec:
  podSelector:
    matchLabels:
      control-plane: controller-manager
    matchExpressions:
    - {key: app.kubernetes.io/instance, operator: NotIn, values: [first-mate]}
`, []string{common.LabelAppInstance}),
		// The chart reads the selector of a resource itself, not the peers of a policy or the terms of
		// a pod affinity.
		Entry("a NetworkPolicy peer that excludes instance, which the chart does not read", `kind: NetworkPolicy
spec:
  podSelector: {}
  ingress:
  - from:
    - podSelector:
        matchLabels:
          control-plane: controller-manager
        matchExpressions:
        - {key: app.kubernetes.io/instance, operator: NotIn, values: [first-mate]}
`, []string(nil)),
		Entry("a budget that selects other pods, which the manager pods do not affect", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: frontend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, []string(nil)),
		Entry("a volume claim, whose selector selects volumes", `kind: PersistentVolumeClaim
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`, []string(nil)),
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

// Kubernetes reads a null label or annotation as an empty string, so the other entries of the map
// still count.
var _ = Describe("pod labels with a null entry", func() {
	var manager *unstructured.Unstructured

	BeforeEach(func() {
		manager = &unstructured.Unstructured{}
		Expect(yaml.Unmarshal([]byte(managerWithTier+"        crew.testproject.org/optional: null\n"),
			&manager.Object)).To(Succeed())
	})

	It("adds the keys of a Service selector that matches the other pod labels", func() {
		service := &unstructured.Unstructured{}
		Expect(yaml.Unmarshal([]byte("kind: Service\nspec:\n  selector:\n    crew.testproject.org/tier: backend\n"),
			&service.Object)).To(Succeed())

		Expect(PodSelectorKeys(manager, []*unstructured.Unstructured{service})).To(
			Equal([]string{controlPlaneKey, tierLabelKey}))
	})

	It("leaves out a Helm label that a budget matching the other pod labels excludes", func() {
		budget := &unstructured.Unstructured{}
		Expect(yaml.Unmarshal([]byte(`kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`), &budget.Object)).To(Succeed())

		Expect(SelectorExcludedHelmLabels(manager, []*unstructured.Unstructured{budget})).To(
			Equal([]string{common.LabelAppManagedBy}))
	})
})

var _ = Describe("PodSelectorKeys with selectors of other resources", func() {
	DescribeTable("adds the keys of the selector of a resource that matches the manager pods",
		func(other string, want []string) {
			manager, object := &unstructured.Unstructured{}, &unstructured.Unstructured{}
			Expect(yaml.Unmarshal([]byte(managerWithTier), &manager.Object)).To(Succeed())
			Expect(yaml.Unmarshal([]byte(other), &object.Object)).To(Succeed())

			Expect(PodSelectorKeys(manager, []*unstructured.Unstructured{object})).To(Equal(want))
		},
		Entry("a Service", `kind: Service
spec:
  selector:
    crew.testproject.org/tier: backend
`, []string{controlPlaneKey, tierLabelKey}),
		Entry("a NetworkPolicy", `kind: NetworkPolicy
spec:
  podSelector:
    matchLabels:
      crew.testproject.org/tier: backend
`, []string{controlPlaneKey, tierLabelKey}),
		Entry("a budget", `kind: PodDisruptionBudget
spec:
  selector:
    matchExpressions:
    - {key: crew.testproject.org/tier, operator: In, values: [backend]}
`, []string{controlPlaneKey, tierLabelKey}),
		Entry("a budget that selects other pods", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: frontend
`, []string{controlPlaneKey}),
		Entry("a NetworkPolicy that selects every pod, which names no label", `kind: NetworkPolicy
spec:
  podSelector: {}
`, []string{controlPlaneKey}),
		Entry("a volume claim, whose selector selects volumes, not pods", `kind: PersistentVolumeClaim
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
`, []string{controlPlaneKey}),
		// The pods do not have the instance label in config/, so the selector does not match them there.
		Entry("a budget that also needs a Helm label the pods do not have in config/", `kind: PodDisruptionBudget
spec:
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
      crew.testproject.org/tier: backend
`, []string{controlPlaneKey}),
		// The chart reads the selector of a resource itself, not the peers of a policy or the terms of
		// a pod affinity.
		Entry("a pod affinity term of another workload, which the chart does not read", `kind: StatefulSet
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
`, []string{controlPlaneKey}),
		Entry("a NetworkPolicy peer, which the chart does not read", `kind: NetworkPolicy
spec:
  podSelector: {}
  ingress:
  - from:
    - podSelector:
        matchLabels:
          crew.testproject.org/tier: backend
`, []string{controlPlaneKey}),
	)
})

// The chart renames the name label of the objects it creates, so a selector of those follows the
// chart name in both of its forms. A selector of namespaces, nodes or volumes selects objects that
// the chart does not create, so it keeps the value of config/ in both forms.
var _ = Describe("the name label in the matchLabels and matchExpressions forms of a selector", func() {
	// forms returns holder with the selector at that indent, in each of its two forms. A holder that
	// ends with a list item marker has the selector as the first key of the item.
	forms := func(holder string, indent int) []string {
		pad := strings.Repeat(" ", indent)
		first := pad
		if strings.HasSuffix(holder, "- ") {
			first = ""
		}
		return []string{
			holder + first + "matchLabels:\n" + pad + "  app.kubernetes.io/name: test-project\n",
			holder + first + "matchExpressions:\n" + pad + "- key: app.kubernetes.io/name\n" +
				pad + "  operator: In\n" + pad + "  values:\n" + pad + "  - test-project\n",
		}
	}

	DescribeTable("follows the chart name where the selector selects objects of the chart",
		func(holder string, indent int) {
			for _, input := range forms(holder, indent) {
				result := applyNameAppliers(testChartName, testChartName, input)
				Expect(result).To(ContainSubstring(`include "test-project.name" .`), input)
				Expect(result).NotTo(ContainSubstring(": test-project\n"), input)
				Expect(result).NotTo(ContainSubstring("- test-project\n"), input)
			}
		},
		Entry("the aggregation rule of a ClusterRole",
			"kind: ClusterRole\naggregationRule:\n  clusterRoleSelectors:\n  - ", 4),
		Entry("the selector of a PodDisruptionBudget", "kind: PodDisruptionBudget\nspec:\n  selector:\n", 4),
		Entry("the podSelector of a NetworkPolicy peer after its namespaceSelector", `kind: NetworkPolicy
spec:
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          team: deck
      podSelector:
`, 8),
		Entry("the labelSelector of a topology spread constraint", `kind: Deployment
spec:
  template:
    spec:
      topologySpreadConstraints:
      - labelSelector:
`, 10),
	)

	DescribeTable("keeps the value of config/ where the selector selects objects the chart does not create",
		func(holder string, indent int) {
			for _, input := range forms(holder, indent) {
				Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(input))
			}
		},
		Entry("a namespaceSelector, which selects namespaces", `kind: NetworkPolicy
spec:
  ingress:
  - from:
    - namespaceSelector:
`, 8),
		Entry("a node affinity term, which selects nodes", `kind: Deployment
spec:
  template:
    spec:
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - `, 14),
		Entry("the selector of a PersistentVolumeClaim, which selects volumes",
			"kind: PersistentVolumeClaim\nspec:\n  selector:\n", 4),
		Entry("the selector of the claim of an ephemeral volume, which selects volumes", `kind: Deployment
spec:
  template:
    spec:
      volumes:
      - ephemeral:
          volumeClaimTemplate:
            spec:
              selector:
`, 16),
		Entry("the selector of a claim template of a StatefulSet, which selects volumes", `kind: StatefulSet
spec:
  volumeClaimTemplates:
  - spec:
      selector:
`, 8),
	)

	It("keeps the nodeSelector of a pod, which selects nodes, as config/ has it", func() {
		input := "kind: Deployment\nspec:\n  template:\n    spec:\n      nodeSelector:\n" +
			"        app.kubernetes.io/name: test-project\n"

		Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(input))
	})

	// The claim of an ephemeral volume is part of the pod template, so its labels can change. The
	// claim templates of a StatefulSet cannot.
	It("makes the name label of the claim of an ephemeral volume follow the chart name", func() {
		result := applyNameAppliers(testChartName, testChartName, `kind: Deployment
spec:
  template:
    spec:
      volumes:
      - ephemeral:
          volumeClaimTemplate:
            metadata:
              labels:
                app.kubernetes.io/name: test-project
`)

		Expect(result).To(ContainSubstring(`app.kubernetes.io/name: {{ include "test-project.name" .`))
	})

	It("keeps the name label of a claim template of a StatefulSet as config/ has it", func() {
		input := `kind: StatefulSet
spec:
  volumeClaimTemplates:
  - metadata:
      labels:
        app.kubernetes.io/name: test-project
`

		Expect(applyNameAppliers(testChartName, testChartName, input)).To(Equal(input))
	})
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
