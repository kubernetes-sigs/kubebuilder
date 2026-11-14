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
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/internal/common"
	charttemplates "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates/chart-templates"
)

// deploymentMetadataSlice returns the metadata of the Deployment, up to its spec.
func deploymentMetadataSlice(rendered string) string {
	return rendered[strings.Index(rendered, "metadata:"):strings.Index(rendered, "\nspec:")]
}

// The ServiceAccount metadata reaching the applier depends on what config/kustomize produced:
// the base always ships block-style labels, and commonAnnotations or edits to service_account.yaml
// can add annotations, drop labels, add empty-value keys, or emit inline empty maps.
const (
	// A labels key outside metadata, at the indentation of the metadata children.
	saNestedNonMetadataLabels = `apiVersion: v1
imagePullSecrets:
- labels:
    crew.testproject.org/team: deck
  name: my-registry
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/name: test-project
  name: controller-manager`
)

var _ = Describe("templateServiceAccountMetadata", func() {
	It("only templates labels/annotations that are direct children of metadata", func() {
		rendered := templateServiceAccountMetadata("test-project", saNestedNonMetadataLabels)

		Expect(rendered).To(HavePrefix("apiVersion: v1\nimagePullSecrets:\n- labels:\n" +
			"    crew.testproject.org/team: deck\n  name: my-registry\n"))
	})
})

var _ = Describe("extractMapKeys", func() {
	DescribeTable("returns the keys of the block in order",
		func(body string, want []string) {
			Expect(extractMapKeys(strings.Split(strings.TrimSuffix(body, "\n"), "\n"))).To(Equal(want))
		},
		Entry("a quoted key",
			"    \"on\": original\n", []string{"on"}),
		Entry("YAML text inside a multi-line value",
			"    example.com/config: |\n      metadata:\n        labels:\n          foo: bar\n",
			[]string{"example.com/config"}),
		Entry("Helm expressions in values",
			"    foo: {{ .Values.foo }}\n    bar: {{ include \"something\" . }}\n"+
				"    baz: \"{{ .Values.baz }}\"\n    qux: prefix-{{ .Values.qux | quote }}\n",
			[]string{"foo", "bar", "baz", "qux"}),
		Entry("an escaped literal template in a quoted value",
			"    \"on\": \"{{ \"{{ .Spec.Branch }}\" }}\\t\"\n", []string{"on"}),
		Entry("an escaped literal template on the first line of a multi-line value",
			"    note: |\n      {{ \"{{ .Spec.Branch }}\" }}\n        nested text\n      labels:\n",
			[]string{"note"}),
		Entry("a block that is not valid YAML, through the line-based fallback",
			"    example.com/keep: value\n    example.com/broken: [unclosed\n",
			[]string{"example.com/keep", "example.com/broken"}),
		Entry("a quoted key in a block with Helm conditionals",
			"    {{- if .Values.crd.keep }}\n    \"helm.sh/resource-policy\": keep\n    {{- end }}\n"+
				"    controller-gen.kubebuilder.io/version: v0.23.0\n",
			[]string{"helm.sh/resource-policy", "controller-gen.kubebuilder.io/version"}),
		Entry("an empty block", "", []string{}),
	)
})

// A ServiceMonitor's metadata.labels carries the Helm labels that TemplateHelmLabelValues adds
// before this applier runs. Kustomize commonAnnotations add an annotations
// block, which sorts before labels.
const (
	smStandardLabelsOnly = `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  labels:
    app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
    app.kubernetes.io/name: {{ include "test-project.name" . | quote }}
    helm.sh/chart: {{ include "test-project.chartNameAndVersion" . | quote }}
    app.kubernetes.io/instance: {{ .Release.Name | quote }}
    control-plane: controller-manager
  name: controller-manager-metrics-monitor
  namespace: system
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: {{ include "test-project.name" . }}
      control-plane: controller-manager`

	smAnnotationsThenLabels = `apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  annotations:
    example.com/existing-annotation: keep
  labels:
    app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
    app.kubernetes.io/name: {{ include "test-project.name" . | quote }}
    helm.sh/chart: {{ include "test-project.chartNameAndVersion" . | quote }}
    app.kubernetes.io/instance: {{ .Release.Name | quote }}
    control-plane: controller-manager
  name: controller-manager-metrics-monitor
  namespace: system`
)

var _ = Describe("templateServiceMonitorMetadata", func() {
	It("keeps an existing annotation with a quoted key", func() {
		input := strings.Replace(smAnnotationsThenLabels,
			"    example.com/existing-annotation: keep\n", "    \"on\": original\n", 1)

		resource := rawResource(must(renderTemplate(templateServiceMonitorMetadata(testChartName, input), nil)))

		annotations, _ := stringMap(resource, metadataKey, annotationsField)
		Expect(annotations).To(Equal(map[string]string{"on": "original"}))
	})

	It("leaves the spec.selector.matchLabels block untouched", func() {
		rendered := templateServiceMonitorMetadata("test-project", smStandardLabelsOnly)

		Expect(rendered).To(ContainSubstring(
			"  selector:\n    matchLabels:\n      app.kubernetes.io/name: " +
				`{{ include "test-project.name" . }}` + "\n      control-plane: controller-manager"))
	})
})

// A CRD's OpenAPI schema has nested metadata, labels and annotations keys that belong to the
// schema, not to the CRD's own metadata, so they must be left untouched.
const crdSchema = `spec:
  versions:
  - name: v1
    schema:
      openAPIV3Schema:
        properties:
          metadata:
            type: object
          spec:
            properties:
              template:
                properties:
                  metadata:
                    properties:
                      annotations:
                        additionalProperties:
                          type: string
                        type: object
                      labels:
                        additionalProperties:
                          type: string
                        type: object
                    type: object
                type: object
            type: object
        type: object
`

// helmLabelValues are the Helm labels of test-project in release captain.
var helmLabelValues = map[string]string{
	managedByKey: "Helm", appNameKey: testChartName,
	common.LabelHelmChart: testChartName + "-0.1.0", "app.kubernetes.io/instance": testReleaseName,
}

// renderMetadata runs the name label and metadata steps on input and renders it with values.
func renderMetadata(input string, resourceValues, podValues MetadataValues, values map[string]any) map[string]any {
	content := TemplateHelmLabelValues(testChartName, testChartName, input)
	if podValues != (MetadataValues{}) {
		// The manager pod values read $managerPodValues, which the manager Deployment declares.
		content = TemplateManagerPodValues(testChartName, content, nil, nil, common.OmittedHelmLabels{})
	}
	generated := TemplateMetadata(testChartName, content, resourceValues, podValues)
	rendered, err := renderTemplate(generated, values)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "template:\n%s", generated)
	return rawResource(rendered)
}

// stringMap returns the string map at path in resource, and whether it is there.
func stringMap(resource map[string]any, path ...string) (map[string]string, bool) {
	entries, found, err := unstructured.NestedStringMap(resource, path...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return entries, found
}

var _ = Describe("TemplateMetadata", func() {
	It("renders the Helm labels and the labels from config/ on the resource's own metadata", func() {
		resource := renderMetadata("apiVersion: v1\nkind: ServiceAccount\nmetadata:\n  labels:\n"+
			"    app.kubernetes.io/managed-by: kustomize\n    app.kubernetes.io/name: test-project\n"+
			"    crew.testproject.org/team: deck\n  name: controller-manager\n", MetadataValues{}, MetadataValues{}, nil)

		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(withShapes(helmLabelValues, map[string]string{teamKey: teamDeck})))
		_, found := stringMap(resource, metadataKey, annotationsField)
		Expect(found).To(BeFalse(), "no annotations key without annotations or values")
	})

	It("adds the labels to metadata that has none, and the annotations only when values merge into them", func() {
		input := "apiVersion: v1\nkind: ServiceAccount\nmetadata:\n  name: controller-manager\n"

		resource := renderMetadata(input, MetadataValues{}, MetadataValues{}, nil)
		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(helmLabelValues))
		_, found := stringMap(resource, metadataKey, annotationsField)
		Expect(found).To(BeFalse())

		resource = renderMetadata(input, serviceAccountValues, MetadataValues{}, map[string]any{
			serviceAccountKey: map[string]any{annotationsField: map[string]any{newKey: shiftNight}},
		})
		annotations, _ := stringMap(resource, metadataKey, annotationsField)
		Expect(annotations).To(Equal(map[string]string{newKey: shiftNight}))
	})

	DescribeTable("renders the Helm labels on a nested metadata only when its labels have the name label",
		func(podLabels string, want map[string]string) {
			resource := renderMetadata("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: sailor\n"+
				"spec:\n  template:\n    metadata:\n      labels:\n"+podLabels+"    spec:\n      containers: []\n",
				MetadataValues{}, MetadataValues{}, nil)

			labels, _ := stringMap(resource, specKey, k8sObjectTemplateField, metadataKey, labelsField)
			Expect(labels).To(Equal(want))
		},
		Entry("a pod template with the name label",
			"        app.kubernetes.io/name: test-project\n", helmLabelValues),
		Entry("a pod template with more labels before the name label than a few lines",
			strings.Repeat("        crew.testproject.org/tier: backend\n", 1)+manyLabels(12)+
				"        app.kubernetes.io/name: test-project\n",
			withShapes(withShapes(helmLabelValues, map[string]string{tierLabelKey: tierBackend}), manyLabelValues(12))),
		Entry("a pod template without the name label", "        app: sailor\n", map[string]string{"app": workerName}),
	)

	// Kubernetes does not allow changing the claim templates of a StatefulSet, and helm.sh/chart
	// changes with each chart version, so a claim gets no Helm labels and no values.
	It("renders only the labels from config/ on a StatefulSet volume claim template, "+
		"with the name label following the chart name", func() {
		const renamed = "fleet"
		input := "apiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: sailor-store\n" +
			"spec:\n  template:\n    metadata:\n      labels:\n        app.kubernetes.io/name: test-project\n" +
			"  volumeClaimTemplates:\n  - metadata:\n      labels:\n        app.kubernetes.io/name: test-project\n" +
			"        crew.testproject.org/disk: fast\n      name: sailor-claim\n"
		generated := TemplateMetadata(testChartName, TemplateHelmLabelValues(testChartName, testChartName, input),
			MetadataValues{}, MetadataValues{})
		resource := rawResource(must(renderRelease(generated, nil, releaseWithName(renamed))))

		podLabels, _ := stringMap(resource, specKey, k8sObjectTemplateField, metadataKey, labelsField)
		Expect(podLabels).To(HaveKeyWithValue(common.LabelAppName, renamed))
		Expect(podLabels).To(HaveKey(common.LabelHelmChart), "the pod template gets the Helm labels")
		claims, _, err := unstructured.NestedSlice(resource, specKey, "volumeClaimTemplates")
		Expect(err).NotTo(HaveOccurred())
		labels, _, err := unstructured.NestedStringMap(claims[0].(map[string]any), metadataKey, labelsField)
		Expect(err).NotTo(HaveOccurred())
		Expect(labels).To(Equal(map[string]string{common.LabelAppName: renamed, "crew.testproject.org/disk": "fast"}))
	})

	DescribeTable("leaves out an annotation from config/ whose action renders null, "+
		"and keeps one that renders an empty string",
		func(values map[string]any, want map[string]string) {
			resource := renderMetadata("apiVersion: v1\nkind: ServiceAccount\nmetadata:\n  annotations:\n"+
				"    crew.testproject.org/team: '{{ .Values.team }}'\n    crew.testproject.org/owner: deck\n"+
				"  name: controller-manager\n",
				MetadataValues{}, MetadataValues{}, values)

			annotations, _ := stringMap(resource, metadataKey, annotationsField)
			Expect(annotations).To(Equal(withShapes(keepEntry, want)))
		},
		Entry("a value that is not set", nil, map[string]string{}),
		Entry("an empty string", map[string]any{teamValue: ""}, map[string]string{teamKey: ""}),
		Entry("a string", map[string]any{teamValue: teamEngine}, map[string]string{teamKey: teamEngine}),
	)

	It("renders a config/ action that pipes the value without spaces", func() {
		resource := renderMetadata("apiVersion: v1\nkind: ServiceAccount\nmetadata:\n  labels:\n"+
			"    crew.testproject.org/team: '{{ .Values.team|upper }}'\n  name: controller-manager\n",
			serviceAccountValues, MetadataValues{}, map[string]any{teamValue: teamEngine})
		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(HaveKeyWithValue(teamKey, "ENGINE"))
	})

	// A selector from config/ renders the same action as an empty string, so the label must match it.
	It("renders a label from config/ whose action renders null as an empty string, even a Helm label", func() {
		resource := renderMetadata("apiVersion: v1\nkind: ServiceAccount\nmetadata:\n  labels:\n"+
			"    app.kubernetes.io/instance: '{{ .Values.team }}'\n    crew.testproject.org/shift: '{{ .Values.shift }}'\n"+
			"  name: controller-manager\n",
			MetadataValues{}, MetadataValues{}, nil)

		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(withShapes(helmLabelValues,
			map[string]string{"app.kubernetes.io/instance": "", "crew.testproject.org/shift": ""})))
	})

	It("renders the values and the Helm labels on the manager pod template without the name label", func() {
		resource := renderMetadata("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: sailor\n"+
			"spec:\n  template:\n    metadata:\n      labels:\n        app: sailor\n    spec:\n      containers: []\n",
			managerValues, managerPodValues, map[string]any{managerVal: map[string]any{podField: map[string]any{
				labelsField: map[string]any{newKey: shiftNight}, annotationsField: map[string]any{newKey: "day"},
			}}})

		labels, _ := stringMap(resource, specKey, k8sObjectTemplateField, metadataKey, labelsField)
		Expect(labels).To(Equal(withShapes(helmLabelValues, map[string]string{"app": workerName, newKey: shiftNight})))
		annotations, _ := stringMap(resource, specKey, k8sObjectTemplateField, metadataKey, annotationsField)
		Expect(annotations).To(Equal(map[string]string{newKey: "day"}))
	})

	It("renders the resource's own metadata, not a nested one before it", func() {
		resource := renderMetadata("apiVersion: crew.testproject.org/v1\nkind: Captain\nconfig:\n  template:\n"+
			"    metadata:\n      labels:\n        crew.testproject.org/role: sailor\nmetadata:\n  name: captain\n",
			MetadataValues{}, MetadataValues{}, nil)

		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(helmLabelValues))
		nested, _ := stringMap(resource, "config", k8sObjectTemplateField, metadataKey, labelsField)
		Expect(nested).To(Equal(map[string]string{"crew.testproject.org/role": workerName}))
	})

	It("keeps a multi-line annotation that holds metadata and label text as it is", func() {
		text := "metadata:\n  labels:\n    app.kubernetes.io/name: test-project\n" +
			"app.kubernetes.io/name: test-project-webhook\napp.kubernetes.io/managed-by: kustomize\n"
		resource := renderMetadata(pluginYAML(map[string]any{
			apiVersionKey: "v1", kindKey: "ServiceAccount",
			metadataKey: withMetadata(map[string]any{nameKey: common.ControlPlaneManager},
				baseLabels, map[string]string{"crew.testproject.org/description": text}),
		}), MetadataValues{}, MetadataValues{}, nil)

		annotations, _ := stringMap(resource, metadataKey, annotationsField)
		Expect(annotations).To(Equal(map[string]string{"crew.testproject.org/description": text}))
		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(helmLabelValues))
	})

	It("leaves the metadata in a CRD schema as it is", func() {
		input := "kind: CustomResourceDefinition\nmetadata:\n  name: cronjobs.batch.tutorial.kubebuilder.io\n" + crdSchema

		generated := TemplateMetadata(testChartName, input, crdValues, MetadataValues{})

		Expect(generated).To(HaveSuffix(crdSchema))
		resource := rawResource(must(renderTemplate(generated, nil)))
		labels, _ := stringMap(resource, metadataKey, labelsField)
		Expect(labels).To(Equal(helmLabelValues))
	})
})

// manyLabels returns count pod label lines, and manyLabelValues the labels they set.
func manyLabels(count int) string {
	var lines strings.Builder
	for i := range count {
		fmt.Fprintf(&lines, "        crew.testproject.org/label-%02d: value\n", i)
	}
	return lines.String()
}

func manyLabelValues(count int) map[string]string {
	labels := map[string]string{}
	for i := range count {
		labels[fmt.Sprintf("crew.testproject.org/label-%02d", i)] = envValueKey
	}
	return labels
}

// must returns value, failing the spec on err.
func must[T any](value T, err error) T {
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return value
}

const (
	labelsField      = "labels"
	annotationsField = "annotations"
	podField         = "pod"
	matchLabelsField = "matchLabels"
	selectorField    = "selector"
	controlPlaneKey  = "control-plane"
	appNameKey       = "app.kubernetes.io/name"
	managedByKey     = "app.kubernetes.io/managed-by"
	testChartName    = "test-project"
	otherValue       = "sidecar"
	appsV1           = "apps/v1"
)

// Valid labels and annotations for keys that config/ already has.
var (
	annotationShapes = map[string]string{
		"crew.testproject.org/plain":          "plain",
		"crew.testproject.org/empty":          "",
		"crew.testproject.org/bool":           "true",
		"crew.testproject.org/number":         "007",
		"crew.testproject.org/null":           "null",
		"crew.testproject.org/colon":          "a: b # c",
		"crew.testproject.org/spaces":         "  padded  ",
		"crew.testproject.org/json":           `{"a":1}`,
		"crew.testproject.org/quotes":         `it's "quoted"`,
		"crew.testproject.org/unicode":        "café ✓",
		"crew.testproject.org/tab":            "a\tb",
		"crew.testproject.org/multi-line":     "line one\nline two\n",
		"crew.testproject.org/no-final-break": "line one\nline two",
		"crew.testproject.org/blank-line":     "first\n\n",
		"crew.testproject.org/blank-lines":    "first\n\n\n",
		"crew.testproject.org/leading-spaces": "  leading spaces\n",
		"crew.testproject.org/key-like-lines": "labels:\n  app.kubernetes.io/name: fleet\nspec:\n" +
			"metadata:\nendpoint: api\n",
		"crew.testproject.org/template-text":    "{{ .Spec.Branch }}",
		"crew.testproject.org/carriage-return":  "a\rb",
		"crew.testproject.org/large":            strings.Repeat("x", 64*1024),
		longKey:                                 "long key",
		"on":                                    "original",
		"123":                                   "digits",
		"crew.testproject.org/Upper_Case-key.1": "upper",
		managedByKey:                            "annotation",
	}
	labelShapes = map[string]string{
		tierLabelKey:                  tierBackend,
		"crew.testproject.org/empty":  "",
		"crew.testproject.org/bool":   "true",
		"crew.testproject.org/number": "007",
		"on":                          teamDeck,
		"123":                         "digits",
		"Upper_Case-key.1":            "V_1-x.y",
		"crew.testproject.org/y":      "y",
		"crew.testproject.org/float":  "1e3",
		"crew.testproject.org/hex":    "0x1F",
		"crew.testproject.org/max":    strings.Repeat("v", 63),
		longKey:                       "long-key",
	}
	// longKey has the longest prefix (253) and name (63) Kubernetes accepts.
	longKey = strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("a", 61) + "/" + strings.Repeat("n", 63)
	// chartLabels are the labels the chart writes.
	chartLabels = []string{
		managedByKey, appNameKey, common.LabelAppInstance, common.LabelHelmChart, controlPlaneKey,
	}

	baseLabels     = map[string]string{managedByKey: "kustomize", appNameKey: testChartName}
	managerLabels  = withShapes(baseLabels, map[string]string{controlPlaneKey: common.ControlPlaneManager})
	podLabels      = map[string]string{controlPlaneKey: common.ControlPlaneManager}
	podAnnotations = map[string]string{common.DefaultContainerAnnotation: managerVal}

	serviceAccountMaps = []metadataMap{
		{valuesPath: []string{serviceAccountKey, labelsField}, get: labelsOf, labels: true},
		{valuesPath: []string{serviceAccountKey, annotationsField}, get: annotationsOf},
	}
	serviceMonitorMaps = []metadataMap{
		{valuesPath: []string{prometheusKey, labelsField}, get: labelsOf, labels: true},
		{valuesPath: []string{prometheusKey, annotationsField}, get: annotationsOf},
	}
	managerMaps = []metadataMap{
		{valuesPath: []string{managerVal, labelsField}, get: labelsOf, labels: true},
		{valuesPath: []string{managerVal, annotationsField}, get: annotationsOf},
		{valuesPath: []string{managerVal, podField, labelsField}, get: podLabelsOf, labels: true},
		{valuesPath: []string{managerVal, podField, annotationsField}, get: podAnnotationsOf},
	}
)

var (
	labelValues      = slices.Sorted(maps.Values(labelShapes))
	annotationValues = slices.Sorted(maps.Values(annotationShapes))
	// addedKeys are keys config/ does not have.
	addedKeys = []string{"crew.testproject.org/added", "y", "1e3", "Upper.Key_1", "added-" + strings.Repeat("k", 57)}
)

// valueForm is how the values set a labels or annotations map.
type valueForm int

const (
	formMissing valueForm = iota
	formNull
	formEmpty
	formEveryKey
	formEveryOtherKey
	formCount
)

// metadataMap is a labels or annotations map of a resource and its path in the values.
type metadataMap struct {
	valuesPath []string
	get        func(renderedResource) map[string]string
	labels     bool
}

type objectMeta struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type renderedResource struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Template struct {
			Metadata objectMeta `json:"metadata"`
		} `json:"template"`
	} `json:"spec"`
}

func labelsOf(r renderedResource) map[string]string      { return r.Metadata.Labels }
func annotationsOf(r renderedResource) map[string]string { return r.Metadata.Annotations }
func podLabelsOf(r renderedResource) map[string]string   { return r.Spec.Template.Metadata.Labels }
func podAnnotationsOf(r renderedResource) map[string]string {
	return r.Spec.Template.Metadata.Annotations
}

// The values maps of each kind, as Templater.ApplyHelmSubstitutions passes them to TemplateMetadata.
var (
	serviceAccountValues = MetadataValues{
		Labels: common.ValuesServiceAccountLabels, Annotations: common.ValuesServiceAccountAnnotations,
	}
	serviceMonitorValues = MetadataValues{
		Labels: common.ValuesPrometheusLabels, Annotations: common.ValuesPrometheusAnnotations,
	}
	crdValues        = MetadataValues{Labels: common.ValuesCRDLabels, Annotations: common.ValuesCRDAnnotations}
	managerValues    = MetadataValues{Labels: common.ValuesManagerLabels, Annotations: common.ValuesManagerAnnotations}
	managerPodValues = MetadataValues{
		Labels: common.ValuesManagerPodLabels, Annotations: common.ValuesManagerPodAnnotations,
	}
)

func templateServiceAccountMetadata(chartName, content string) string {
	return TemplateMetadata(chartName, content, serviceAccountValues, MetadataValues{})
}

func templateServiceMonitorMetadata(chartName, content string) string {
	return TemplateMetadata(chartName, content, serviceMonitorValues, MetadataValues{})
}

func templateCRDMetadata(chartName, content string) string {
	return TemplateMetadata(chartName, content, crdValues, MetadataValues{})
}

// templateManagerMetadata templates a manager Deployment with no selector keys.
func templateManagerMetadata(chartName, content string) string {
	return templateManagerDeployment(chartName, content, nil)
}

// Keys of the values maps, and values that tests share.
const (
	crdKey            = "crd"
	serviceAccountKey = "serviceAccount"
	prometheusKey     = "prometheus"
	workerName        = "sailor"
	envValueKey       = "value"
)

// templateManagerDeployment runs the steps that Templater.ApplyHelmSubstitutions runs for the
// labels and annotations of a manager Deployment.
func templateManagerDeployment(chartName, content string, selectorKeys []string) string {
	return TemplateMetadata(chartName, TemplateManagerPodValues(chartName, content, selectorKeys, nil,
		common.OmittedHelmLabels{}),
		managerValues, managerPodValues)
}

func withShapes(base, shapes map[string]string) map[string]string {
	merged := maps.Clone(base)
	maps.Copy(merged, shapes)
	return merged
}

// pluginYAML marshals resource as the plugin does before templating it.
func pluginYAML(resource map[string]any) string {
	// Round-trip through JSON to get the types the plugin reads from install.yaml.
	data, err := json.Marshal(resource)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	var object map[string]any
	ExpectWithOffset(1, json.Unmarshal(data, &object)).To(Succeed())
	out, err := sigsyaml.Marshal(object)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return string(out)
}

// withMetadata adds the non-nil labels and annotations to metadata.
func withMetadata(metadata map[string]any, labels, annotations map[string]string) map[string]any {
	if labels != nil {
		metadata[labelsField] = labels
	}
	if annotations != nil {
		metadata[annotationsField] = annotations
	}
	return metadata
}

func serviceAccountYAML(labels, annotations map[string]string) string {
	return pluginYAML(map[string]any{
		apiVersionKey: "v1", kindKey: "ServiceAccount",
		metadataKey: withMetadata(map[string]any{nameKey: common.ControlPlaneManager}, labels, annotations),
	})
}

func serviceMonitorYAML(annotations map[string]string) string {
	return pluginYAML(map[string]any{
		apiVersionKey: "monitoring.coreos.com/v1", kindKey: "ServiceMonitor",
		metadataKey:        withMetadata(map[string]any{nameKey: "metrics-monitor"}, managerLabels, annotations),
		k8sObjectSpecField: map[string]any{selectorField: map[string]any{matchLabelsField: podLabels}},
	})
}

func deploymentYAML(labels, annotations, podLabels, podAnnotations map[string]string) string {
	return pluginYAML(map[string]any{
		apiVersionKey: appsV1, kindKey: common.KindDeployment,
		metadataKey: withMetadata(map[string]any{nameKey: common.ControlPlaneManager}, labels, annotations),
		k8sObjectSpecField: map[string]any{
			selectorField: map[string]any{matchLabelsField: map[string]string{controlPlaneKey: common.ControlPlaneManager}},
			k8sObjectTemplateField: map[string]any{
				metadataKey:        withMetadata(map[string]any{}, podLabels, podAnnotations),
				k8sObjectSpecField: map[string]any{"containers": []any{map[string]any{nameKey: managerVal}}},
			},
		},
	})
}

// nameHelper defines the chart's name helper.
const nameHelper = `{{- define "test-project.name" -}}test-project{{- end -}}`

// scaffoldedLabelsTpl returns the _labels.tpl the chart scaffolds for test-project.
func scaffoldedLabelsTpl() string {
	labels := &charttemplates.HelmLabels{ProjectNameMixin: machinery.ProjectNameMixin{ProjectName: testChartName}}
	ExpectWithOffset(1, labels.SetTemplateDefaults()).To(Succeed())
	var out strings.Builder
	ExpectWithOffset(1, template.Must(template.New("").Parse(labels.TemplateBody)).Execute(&out, nil)).To(Succeed())
	return out.String()
}

// renderTemplate renders tmpl with the Helm engine in a chart named test-project.
func renderTemplate(tmpl string, values map[string]any) (string, error) {
	return renderRelease(tmpl, values,
		release{chartName: testChartName, chartVersion: "0.1.0", name: testReleaseName, helpers: nameHelper})
}

// releaseWithName returns the release that renderTemplate uses, with the chart name name.
func releaseWithName(name string) release {
	return release{
		chartName: testChartName, chartVersion: "0.1.0", name: testReleaseName,
		helpers: `{{- define "test-project.name" -}}` + name + `{{- end -}}`,
	}
}

// release is the chart and release that renderRelease uses.
type release struct {
	chartName, chartVersion, name string
	// helpers is the content of _helpers.tpl.
	helpers string
}

// renderRelease renders tmpl with the Helm engine for the chart and release in r. As in the
// scaffolded values.yaml, the maps that hold labels and annotations are set when values leaves them
// out.
func renderRelease(tmpl string, values map[string]any, r release) (string, error) {
	values = maps.Clone(values)
	if values == nil {
		values = map[string]any{}
	}
	for _, key := range []string{serviceAccountKey, prometheusKey, crdKey, managerVal} {
		if _, set := values[key]; !set {
			values[key] = map[string]any{}
		}
	}
	c := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: r.chartName, Version: r.chartVersion},
		Templates: []*chart.File{
			{Name: "templates/_helpers.tpl", Data: []byte(r.helpers)},
			{Name: "templates/_labels.tpl", Data: []byte(scaffoldedLabelsTpl())},
			{Name: "templates/resource.yaml", Data: []byte(tmpl)},
		},
	}
	renderValues, err := chartutil.ToRenderValues(c, values, chartutil.ReleaseOptions{Name: r.name, Namespace: "ns"}, nil)
	if err != nil {
		return "", fmt.Errorf("building the render values: %w", err)
	}
	out, err := engine.Render(c, renderValues)
	if err != nil {
		return "", fmt.Errorf("rendering the template: %w", err)
	}
	return out[r.chartName+"/templates/resource.yaml"], nil
}

// decodeResource decodes a render with sigs.k8s.io/yaml, as Helm and kubectl do. Strict decoding
// fails on a duplicated key.
func decodeResource(rendered string) renderedResource {
	data, err := sigsyaml.YAMLToJSONStrict([]byte(rendered))
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "got:\n%s", rendered)
	// A null entry decodes as an empty string, so check that each entry is a string first.
	var raw map[string]any
	ExpectWithOffset(1, json.Unmarshal(data, &raw)).To(Succeed())
	for _, fields := range [][]string{{metadataKey}, {"spec", k8sObjectTemplateField, metadataKey}} {
		for _, mapKey := range []string{"labels", annotationsField} {
			entries, _, err := unstructured.NestedMap(raw, append(fields, mapKey)...)
			ExpectWithOffset(1, err).NotTo(HaveOccurred(), "got:\n%s", rendered)
			for key, value := range entries {
				ExpectWithOffset(1, value).To(BeAssignableToTypeOf(""), "%s %q in:\n%s", mapKey, key, rendered)
			}
		}
	}
	var resource renderedResource
	ExpectWithOffset(1, json.Unmarshal(data, &resource)).To(Succeed())
	return resource
}

// differentKeys lists the keys whose rendered value differs from the wanted one.
func differentKeys(got, want map[string]string) []string {
	var diffs []string
	for _, key := range slices.Sorted(maps.Keys(maps.Collect(func(yield func(string, string) bool) {
		for k, v := range got {
			yield(k, v)
		}
		for k, v := range want {
			yield(k, v)
		}
	}))) {
		gotValue, inGot := got[key]
		wantValue, inWant := want[key]
		if inGot != inWant || gotValue != wantValue {
			diffs = append(diffs, fmt.Sprintf("%s: got %.80q (%t), want %.80q (%t)", key, gotValue, inGot, wantValue, inWant))
		}
	}
	return diffs
}

// setValue sets value at path in values, creating the maps on the way.
func setValue(values map[string]any, path []string, value any) {
	for _, key := range path[:len(path)-1] {
		next, ok := values[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			values[key] = next
		}
		values = next
	}
	values[path[len(path)-1]] = value
}

// valuesFor returns what form sets, if anything, and the wanted rendered map.
func valuesFor(
	form valueForm, keys, setValues []string, config map[string]string,
) (any, bool, map[string]string) {
	want := maps.Clone(config)
	if want == nil {
		want = map[string]string{}
	}
	switch form {
	case formMissing:
		return nil, false, want
	case formNull:
		return nil, true, want
	case formEmpty:
		return map[string]any{}, true, want
	}
	set := map[string]any{}
	for i, key := range keys {
		if form == formEveryKey || i%2 == 0 {
			value := setValues[i%len(setValues)]
			set[key] = value
			want[key] = value
		}
	}
	return set, true, want
}

var _ = Describe("labels and annotations set in the values", func() {
	DescribeTable("render each key once, with the value set or, when none is set, the one from config/",
		func(input string, apply func(string, string) string, metadataMaps []metadataMap, inputs ...map[string]string) {
			// Same steps and order as Templater.ApplyHelmSubstitutions.
			templated := applyNameAppliers(testChartName, testChartName,
				EscapeExistingTemplateSyntax(input))
			generated := CollapseBlankLineAfterIf(apply(testChartName, templated))

			// With no values, the chart renders the labels and annotations from config/.
			original, err := renderTemplate(generated, nil)
			Expect(err).NotTo(HaveOccurred())
			config := decodeResource(original)

			for i, entries := range inputs {
				for key, value := range entries {
					Expect(metadataMaps[i].get(config)).To(HaveKeyWithValue(key, value), "%v", metadataMaps[i].valuesPath)
				}
			}

			combinations := 1
			for range metadataMaps {
				combinations *= int(formCount)
			}
			for combination := range combinations {
				values := map[string]any{}
				for _, m := range metadataMaps {
					values[m.valuesPath[0]] = map[string]any{}
				}
				wants := make([]map[string]string, len(metadataMaps))
				forms := make([]valueForm, len(metadataMaps))
				rest := combination
				for i, m := range metadataMaps {
					forms[i] = valueForm(rest % int(formCount))
					rest /= int(formCount)

					keys := append(slices.Collect(maps.Keys(m.get(config))), addedKeys...)
					setValues := annotationValues
					if m.labels {
						keys = append(keys, chartLabels...)
						setValues = labelValues
					}
					slices.Sort(keys)
					value, set, want := valuesFor(forms[i], slices.Compact(keys), setValues, m.get(config))
					if set {
						setValue(values, m.valuesPath, value)
					}
					wants[i] = want
				}

				rendered, err := renderTemplate(generated, values)
				Expect(err).NotTo(HaveOccurred(), "forms %v, template:\n%s", forms, generated)
				got := decodeResource(rendered)
				for i, m := range metadataMaps {
					gotMap := m.get(got)
					if gotMap == nil {
						gotMap = map[string]string{}
					}
					Expect(differentKeys(gotMap, wants[i])).To(BeEmpty(), "%v with forms %v", m.valuesPath, forms)
				}
			}
		},
		Entry("a ServiceAccount as scaffolded",
			serviceAccountYAML(baseLabels, nil), templateServiceAccountMetadata, serviceAccountMaps),
		Entry("a ServiceAccount with labels and annotations in every value form: "+
			"quoted, multi-line, Unicode and number-like",
			serviceAccountYAML(withShapes(baseLabels, labelShapes), annotationShapes),
			templateServiceAccountMetadata, serviceAccountMaps, labelShapes, annotationShapes),
		Entry("a ServiceAccount with no labels or annotations",
			serviceAccountYAML(nil, nil), templateServiceAccountMetadata, serviceAccountMaps),
		Entry("a ServiceAccount with empty labels and annotations",
			serviceAccountYAML(map[string]string{}, map[string]string{}),
			templateServiceAccountMetadata, serviceAccountMaps),
		Entry("a ServiceMonitor as scaffolded",
			serviceMonitorYAML(nil), templateServiceMonitorMetadata, serviceMonitorMaps),
		Entry("a ServiceMonitor with annotations in every value form: "+
			"quoted, multi-line, Unicode and number-like",
			serviceMonitorYAML(annotationShapes), templateServiceMonitorMetadata, serviceMonitorMaps,
			nil, annotationShapes),
		Entry("a ServiceMonitor with empty annotations",
			serviceMonitorYAML(map[string]string{}), templateServiceMonitorMetadata, serviceMonitorMaps),
		Entry("a manager Deployment as scaffolded",
			deploymentYAML(managerLabels, nil, podLabels, podAnnotations), templateManagerMetadata, managerMaps),
		Entry("a manager Deployment with labels and annotations in every value form: "+
			"quoted, multi-line, Unicode and number-like",
			deploymentYAML(withShapes(managerLabels, labelShapes), annotationShapes,
				withShapes(podLabels, labelShapes), withShapes(podAnnotations, annotationShapes)),
			templateManagerMetadata, managerMaps, labelShapes, annotationShapes, labelShapes, annotationShapes),
		Entry("a manager Deployment with no labels",
			deploymentYAML(nil, nil, podLabels, podAnnotations), templateManagerMetadata, managerMaps),
		Entry("a manager Deployment with no pod annotations",
			deploymentYAML(managerLabels, nil, podLabels, nil), templateManagerMetadata, managerMaps),
		Entry("a manager Deployment with empty annotations",
			deploymentYAML(managerLabels, map[string]string{}, podLabels, map[string]string{}),
			templateManagerMetadata, managerMaps),
	)
})

var _ = Describe("a value set for a key", func() {
	DescribeTable("renders as a string, and null means the key is not set",
		func(value any, want string) {
			// Values replace one-line and multi-line annotations the same way.
			config := map[string]string{
				"crew.testproject.org/plain":         "plain",
				"crew.testproject.org/multi-line":    "line one\nline two\n",
				"crew.testproject.org/blank-line":    "first\n\n",
				"crew.testproject.org/unicode":       "caf\u00e9",
				"crew.testproject.org/template-text": "{{ .Spec.Branch }}",
			}
			generated := CollapseBlankLineAfterIf(templateServiceAccountMetadata(testChartName,
				EscapeExistingTemplateSyntax(serviceAccountYAML(nil, config))))
			set := map[string]any{newKey: value}
			wants := maps.Clone(config)
			if value != nil {
				wants[newKey] = want
			}
			for key := range config {
				set[key] = value
				if value != nil {
					wants[key] = want
				}
			}

			rendered, err := renderTemplate(generated, map[string]any{
				serviceAccountMaps[1].valuesPath[0]: map[string]any{annotationsField: set},
			})
			Expect(err).NotTo(HaveOccurred(), "template:\n%s", generated)
			Expect(differentKeys(annotationsOf(decodeResource(rendered)), wants)).To(BeEmpty())
		},
		Entry("a string", teamEngine, teamEngine),
		Entry("an empty string", "", ""),
		Entry("a string that reads as a number", "007", "007"),
		Entry("an integer", int64(123), "123"),
		Entry("a number from a values file", float64(1000000), "1000000"),
		Entry("a decimal", 1.5, "1.5"),
		Entry("a boolean", true, "true"),
		Entry("null, which sets nothing", nil, ""),
	)
})

// newKey is a key that config/ does not have.
const newKey = "crew.testproject.org/shift"

// Values of the labels and annotations in these tests, and the release they render in.
const (
	// teamDeck is the team from config/, and teamEngine the team that the values change it to.
	teamDeck   = "deck"
	teamEngine = "engine"
	// tierBackend is the tier from config/, and tierFrontend the tier that the values change it to.
	tierBackend  = "backend"
	tierFrontend = "frontend"
	shiftNight   = "night"
	tierLabelKey = "crew.testproject.org/tier"
	// testReleaseName is the name of the release that renderTemplate renders.
	testReleaseName = "captain"
)

// CRD annotations that values do not replace, and a regular key.
const (
	policy   = "helm.sh/resource-policy"
	version  = "controller-gen.kubebuilder.io/version"
	injectCA = "cert-manager.io/inject-ca-from"
	teamKey  = "crew.testproject.org/team"
	// teamValue is the name of the value that the config/ actions in these tests read.
	teamValue = "team"
	// deletePolicy and otherVersion replace the CRD annotations from config/.
	deletePolicy = "delete"
	otherVersion = "v0.0.0"
	otherCert    = "crew-system/serving-cert"
)

var _ = Describe("labels and annotations set in the values for the CRDs", func() {
	const crd = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  annotations:
    {{- if .Values.crd.keep }}
    "helm.sh/resource-policy": keep
    {{- end }}
    crew.testproject.org/owner: deck
    {{- if .Values.certManager.enabled }}
    cert-manager.io/inject-ca-from: ns/serving-cert
    {{- end }}
    controller-gen.kubebuilder.io/version: v0.23.0
    crew.testproject.org/team: deck
  labels:
    crew.testproject.org/tier: backend
  name: cronjobs.batch.tutorial.kubebuilder.io
`
	const (
		ownerKey       = "crew.testproject.org/owner"
		ownerValue     = teamDeck
		certManagerKey = "certManager"
		keepKey        = "keep"
	)

	It("adds the annotations the values set to a CRD that does not have them", func() {
		withoutTools := "kind: CustomResourceDefinition\nmetadata:\n  annotations:\n    " + teamKey + ": deck\n" +
			"  name: cronjobs.batch.tutorial.kubebuilder.io\n"
		set := map[string]any{policy: deletePolicy, injectCA: otherCert, version: otherVersion, newKey: shiftNight}
		withoutMetadata := "kind: CustomResourceDefinition\nmetadata:\n  name: captains.crew.testproject.org\n"
		for _, input := range []string{withoutTools, withoutMetadata} {
			rendered, err := renderTemplate(templateCRDMetadata(testChartName, input), map[string]any{
				crdKey: map[string]any{annotationsField: set},
			})
			Expect(err).NotTo(HaveOccurred())
			got := annotationsOf(decodeResource(rendered))
			for key, value := range set {
				Expect(got).To(HaveKeyWithValue(key, value))
			}
		}
	})

	It("replaces every key from config/", func() {
		rendered, err := renderTemplate(templateCRDMetadata(testChartName, crd), map[string]any{
			certManagerKey: map[string]any{"enabled": true},
			crdKey: map[string]any{
				keepKey:     true,
				labelsField: map[string]any{tierLabelKey: tierFrontend, newKey: shiftNight},
				annotationsField: map[string]any{
					policy:   deletePolicy,
					injectCA: otherCert,
					version:  otherVersion,
					teamKey:  teamEngine,
					newKey:   shiftNight,
				},
			},
		})
		Expect(err).NotTo(HaveOccurred())

		got := decodeResource(rendered)
		Expect(labelsOf(got)).To(Equal(withShapes(helmLabelValues,
			map[string]string{tierLabelKey: tierFrontend, newKey: shiftNight})))
		Expect(annotationsOf(got)).To(Equal(map[string]string{
			ownerKey: ownerValue,
			policy:   deletePolicy,
			injectCA: otherCert,
			version:  otherVersion,
			teamKey:  teamEngine,
			newKey:   shiftNight,
		}))
	})
})

var _ = Describe("a pod label the Deployment selector names", func() {
	const tierKey = "tier"
	const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-project-controller-manager
spec:
  selector:
    matchExpressions:
    - key: tier
      operator: DoesNotExist
    matchLabels:
      control-plane: controller-manager
  template:
    metadata:
      labels:
        control-plane: controller-manager
        crew.testproject.org/team: deck
    spec:
      containers:
      - name: manager
`

	It("checks the pod name label when the Deployment selector does not use it, "+
		"as the selectors the chart adds do", func() {
		resource := &unstructured.Unstructured{}
		Expect(sigsyaml.Unmarshal([]byte(strings.Replace(deployment, "        crew.testproject.org/team: deck\n",
			"        crew.testproject.org/team: deck\n        app.kubernetes.io/name: test-project\n", 1)),
			&resource.Object)).To(Succeed())

		Expect(selectorKeysOf(resource, nil)).To(Equal([]string{controlPlaneKey, tierKey, common.LabelAppName}))
	})

	It("checks a pod label that a NetworkPolicy peer selects the manager pods by", func() {
		resource := &unstructured.Unstructured{}
		Expect(sigsyaml.Unmarshal([]byte(deployment), &resource.Object)).To(Succeed())
		policy := &unstructured.Unstructured{}
		Expect(sigsyaml.Unmarshal([]byte(`kind: NetworkPolicy
spec:
  podSelector:
    matchLabels:
      app: database
  ingress:
  - from:
    - podSelector:
        matchLabels:
          crew.testproject.org/team: deck
    - podSelector:
        matchLabels:
          crew.testproject.org/shift: night
    - namespaceSelector:
        matchLabels:
          crew.testproject.org/zone: harbor
`), &policy.Object)).To(Succeed())

		Expect(selectorKeysOf(resource, []*unstructured.Unstructured{policy})).To(
			Equal([]string{controlPlaneKey, tierKey, teamKey}))
	})

	DescribeTable("fails the render when the values set it, so the selectors keep finding the pods",
		func(set map[string]any, want map[string]string, wantError string) {
			resource := &unstructured.Unstructured{}
			Expect(sigsyaml.Unmarshal([]byte(deployment), &resource.Object)).To(Succeed())
			Expect(selectorKeysOf(resource, nil)).To(Equal([]string{controlPlaneKey, tierKey}))

			rendered, err := renderTemplate(
				templateManagerDeployment(testChartName, deployment, selectorKeysOf(resource, nil)),
				map[string]any{managerVal: map[string]any{podField: map[string]any{labelsField: set}}})
			if wantError != "" {
				Expect(err).To(MatchError(ContainSubstring(wantError)))
				return
			}
			Expect(err).NotTo(HaveOccurred())
			// The manager pods also have the Helm labels.
			Expect(podLabelsOf(decodeResource(rendered))).To(Equal(withShapes(helmLabelValues, want)))
		},
		Entry("no values: the pod labels from config/ render", nil,
			map[string]string{controlPlaneKey: common.ControlPlaneManager, teamKey: teamDeck}, ""),
		Entry("a label the selector requires", map[string]any{controlPlaneKey: otherValue}, nil,
			`cannot set "control-plane" in manager.pod.labels because the chart's selectors use this label to find `+
				`the manager pods, so the chart sets its value. Remove "control-plane" from manager.pod.labels`),
		Entry("a label the selector requires to be absent", map[string]any{tierKey: tierFrontend}, nil,
			`cannot set "tier" in manager.pod.labels`),
		Entry("null for a label the selector requires, which sets nothing", map[string]any{controlPlaneKey: nil},
			map[string]string{controlPlaneKey: common.ControlPlaneManager, teamKey: teamDeck}, ""),
		Entry("a pod label from config/ that no selector uses, which renders", map[string]any{teamKey: teamEngine},
			map[string]string{controlPlaneKey: common.ControlPlaneManager, teamKey: teamEngine}, ""),
		Entry("a new label that no selector uses, which renders", map[string]any{newKey: shiftNight},
			map[string]string{controlPlaneKey: common.ControlPlaneManager, teamKey: teamDeck, newKey: shiftNight}, ""),
	)
})

// rawResource decodes a render strictly and keeps null values.
func rawResource(rendered string) map[string]any {
	data, err := sigsyaml.YAMLToJSONStrict([]byte(rendered))
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "got:\n%s", rendered)
	var resource map[string]any
	ExpectWithOffset(1, json.Unmarshal(data, &resource)).To(Succeed())
	return resource
}

// expectNoEmptyMetadataMap fails when a labels or annotations key renders with no value, or when
// a line has only whitespace.
func expectNoEmptyMetadataMap(rendered string) {
	for line := range strings.SplitSeq(rendered, "\n") {
		ExpectWithOffset(1, line != "" && strings.TrimSpace(line) == "").To(BeFalse(),
			"a line with only whitespace in:\n%s", rendered)
	}
	resource := rawResource(rendered)
	metadatas := []any{resource[metadataKey]}
	if spec, ok := resource[specKey].(map[string]any); ok {
		if podTemplate, ok := spec[k8sObjectTemplateField].(map[string]any); ok {
			metadatas = append(metadatas, podTemplate[metadataKey])
		}
	}
	for _, metadata := range metadatas {
		fields, _ := metadata.(map[string]any)
		for _, field := range []string{labelsField, annotationsField} {
			if value, ok := fields[field]; ok {
				entries, _ := value.(map[string]any)
				ExpectWithOffset(1, entries).NotTo(BeEmpty(), "an empty %s key in:\n%s", field, rendered)
			}
		}
	}
}

// emptyValues returns values that set none of the maps.
func emptyValues(metadataMaps []metadataMap) map[string]any {
	values := map[string]any{}
	for _, m := range metadataMaps {
		values[m.valuesPath[0]] = map[string]any{}
	}
	return values
}

func crdYAML(labels, annotations map[string]string) string {
	return pluginYAML(map[string]any{
		apiVersionKey: "apiextensions.k8s.io/v1", kindKey: "CustomResourceDefinition",
		metadataKey: withMetadata(map[string]any{nameKey: "cronjobs.batch.tutorial.kubebuilder.io"}, labels, annotations),
	})
}

// keepEntry is an entry from config/ that the values do not set.
var keepEntry = map[string]string{"crew.testproject.org/owner": teamDeck}

var crdMaps = []metadataMap{
	{valuesPath: []string{crdKey, labelsField}, get: labelsOf, labels: true},
	{valuesPath: []string{crdKey, annotationsField}, get: annotationsOf},
}

var _ = Describe("labels and annotations the values leave empty", func() {
	const (
		nullKey = "crew.testproject.org/shift"
		setKey  = "crew.testproject.org/team"
	)
	// An empty header would render as a null key.
	DescribeTable("render as no values do, and a null value is left out",
		func(input string, apply func(string, string) string, metadataMaps []metadataMap) {
			generated := CollapseBlankLineAfterIf(apply(testChartName,
				applyNameAppliers(testChartName, testChartName, EscapeExistingTemplateSyntax(input))))
			none, err := renderTemplate(generated, emptyValues(metadataMaps))
			Expect(err).NotTo(HaveOccurred(), "template:\n%s", generated)
			expectNoEmptyMetadataMap(none)
			config := decodeResource(none)

			for _, m := range metadataMaps {
				for _, set := range []map[string]any{{nullKey: nil}, {}} {
					values := emptyValues(metadataMaps)
					setValue(values, m.valuesPath, set)
					rendered, err := renderTemplate(generated, values)
					Expect(err).NotTo(HaveOccurred())
					Expect(rendered).To(Equal(none), "%v set to %v, template:\n%s", m.valuesPath, set, generated)
				}

				values := emptyValues(metadataMaps)
				setValue(values, m.valuesPath, map[string]any{nullKey: nil, setKey: teamDeck})
				rendered, err := renderTemplate(generated, values)
				Expect(err).NotTo(HaveOccurred())
				expectNoEmptyMetadataMap(rendered)
				want := map[string]string{setKey: teamDeck}
				maps.Copy(want, m.get(config))
				Expect(differentKeys(m.get(decodeResource(rendered)), want)).To(BeEmpty(), "%v", m.valuesPath)
			}
		},
		Entry("a ServiceAccount with labels and annotations",
			serviceAccountYAML(baseLabels, keepEntry), templateServiceAccountMetadata, serviceAccountMaps),
		Entry("a ServiceAccount with no labels or annotations",
			serviceAccountYAML(nil, nil), templateServiceAccountMetadata, serviceAccountMaps),
		Entry("a CRD with labels and annotations",
			crdYAML(keepEntry, keepEntry), templateCRDMetadata, crdMaps),
		Entry("a CRD with no labels or annotations",
			crdYAML(nil, nil), templateCRDMetadata, crdMaps),
		Entry("a ServiceMonitor with annotations",
			serviceMonitorYAML(keepEntry), templateServiceMonitorMetadata, serviceMonitorMaps),
		Entry("a ServiceMonitor with no annotations",
			serviceMonitorYAML(nil), templateServiceMonitorMetadata, serviceMonitorMaps),
		Entry("a manager Deployment with labels and annotations",
			deploymentYAML(managerLabels, keepEntry, podLabels, withShapes(podAnnotations, keepEntry)),
			templateManagerMetadata, managerMaps),
		Entry("a manager Deployment with no labels or annotations",
			deploymentYAML(nil, nil, podLabels, nil), templateManagerMetadata, managerMaps),
	)
})

var _ = Describe("a selector written as text in a multi-line value", func() {
	It("leaves a name requirement in the text of a ConfigMap as it is", func() {
		configMapWithSelectorText := `apiVersion: v1
data:
  policy.yaml: |
    selector:
      matchExpressions:
      - key: app.kubernetes.io/name
        operator: In
        values:
        - test-project
kind: ConfigMap
metadata:
  name: policy
`

		Expect(applyNameAppliers(testChartName, testChartName, configMapWithSelectorText)).To(
			HavePrefix(strings.Split(configMapWithSelectorText, "kind:")[0]))
	})
})

var _ = Describe("TemplateHelmLabelValues", func() {
	DescribeTable("cuts the chart name of a name label with a suffix, so the label fits in 63 characters",
		func(nameLength int, suffix string, wantNameLength int) {
			longName := strings.Repeat("n", nameLength)
			content := TemplateHelmLabelValues(testChartName, testChartName,
				"    app.kubernetes.io/name: test-project"+suffix)
			rendered, err := renderRelease("labels:\n"+content+"\n", nil, releaseWithName(longName))
			Expect(err).NotTo(HaveOccurred())
			Expect(rendered).To(Equal("labels:\n    app.kubernetes.io/name: \"" +
				longName[:wantNameLength] + suffix + "\"\n"))
		},
		Entry("a 63-character name and a hyphen suffix", 63, "-webhook", 55),
		Entry("a suffix with a dot", 60, "-x.y", 59),
		Entry("a suffix with an underscore", 60, "-a_b", 59),
		Entry("a suffix with two hyphens", 61, "--x", 60),
		Entry("a name and a suffix that fit", 50, "-webhook", 50),
	)

	It("keeps two names with different suffixes different when it cuts the chart name", func() {
		longName := strings.Repeat("n", 63)
		render := func(suffix string) string {
			content := TemplateHelmLabelValues(testChartName, testChartName, "    app.kubernetes.io/name: test-project"+suffix)
			rendered, err := renderRelease("labels:\n"+content+"\n", nil, releaseWithName(longName))
			Expect(err).NotTo(HaveOccurred())
			return rendered
		}
		Expect(render("-webhook")).NotTo(Equal(render("-metrics")))
	})

	It("quotes a name label with a suffix after the chart name, so a number suffix stays a string", func() {
		content := TemplateHelmLabelValues(testChartName, testChartName,
			"    app.kubernetes.io/name: test-project42")

		Expect(content).To(Equal(
			`    app.kubernetes.io/name: {{ print (include "test-project.name" . | trunc 61) "42" | quote }}`))
		rendered, err := renderTemplate("labels:\n"+content+"\n", nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(rendered).To(Equal("labels:\n    app.kubernetes.io/name: \"test-project42\"\n"))
	})

	It("leaves name label text inside an annotation value as it is", func() {
		line := "    note: 'example app.kubernetes.io/name: test-project'"

		Expect(TemplateHelmLabelValues(testChartName, testChartName, line)).To(Equal(line))
	})
})

var _ = Describe("MakeWebhookAnnotationsConditional", func() {
	It("leaves an inject-ca-from line inside a multi-line description as text", func() {
		content := "description: |-\n  For example:\n    cert-manager.io/inject-ca-from: ns/cert\n"

		Expect(MakeWebhookAnnotationsConditional(content)).To(Equal(content))
	})
})
