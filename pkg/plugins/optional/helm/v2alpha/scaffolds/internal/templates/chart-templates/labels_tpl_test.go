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

package charttemplates

import (
	"maps"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const (
	nameLabelKey      = "app.kubernetes.io/name"
	controlPlaneKey   = "control-plane"
	controllerManager = "controller-manager"
	teamLabelKey      = "crew.testproject.org/team"
	// teamDeck is the team in the manifest, and teamEngine the team that a value changes it to.
	teamDeck   = "deck"
	teamEngine = "engine"
	// tierBackend is the tier in the manifest.
	tierBackend = "backend"
	// teamKey and tierKey are annotations in the manifest of the mergedAnnotations calls.
	teamKey = "team"
	tierKey = "tier"
	// templatedNameSelector is the name label as the chart renders it in a selector.
	templatedNameSelector = `app.kubernetes.io/name: {{ include "test-project.name" . | quote }}`
	controlPlaneSelector  = `control-plane: controller-manager`
	valuesKeyMetrics      = "metrics"
	valuesKeySecure       = "secure"
	valuesKeyPrometheus   = "prometheus"
	valuesKeyPort         = "port"
	testMetricsService    = "test-project-controller-manager-metrics-service"
	valuesKeyLabels       = "labels"
)

// chartLabels are the labels that the chart sets on every resource, for the release "release".
var chartLabels = map[string]string{
	"app.kubernetes.io/managed-by": "Helm",
	nameLabelKey:                   testChartName,
	"app.kubernetes.io/instance":   "release",
	chartLabelKey:                  testChartName + "-0.1.0",
}

// renderedObject is the part of a rendered resource that the tests check.
type renderedObject struct {
	Metadata struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
	} `json:"spec"`
}

// decodeRendered decodes a rendered resource strictly, so a key rendered twice fails the test, and
// checks that each label, annotation and matchLabels value is a YAML string, as Kubernetes requires.
func decodeRendered(content string) renderedObject {
	var anyObject map[string]any
	ExpectWithOffset(1, yaml.UnmarshalStrict([]byte(content), &anyObject)).To(Succeed(), content)
	stringMaps := [][]string{{"metadata", "labels"}, {"metadata", "annotations"}, {"spec", "selector", "matchLabels"}}
	for _, path := range stringMaps {
		entries, _, err := unstructured.NestedMap(anyObject, path...)
		ExpectWithOffset(1, err).NotTo(HaveOccurred(), content)
		for key, value := range entries {
			ExpectWithOffset(1, value).To(BeAssignableToTypeOf(""), "%v %q is not a string:\n%s", path, key, content)
		}
	}
	var object renderedObject
	ExpectWithOffset(1, yaml.Unmarshal([]byte(content), &object)).To(Succeed())
	return object
}

// renderHelper renders body with .Values.labels set to labels, and returns the helper output.
func renderHelper(body string, labels any) string {
	rendered := renderChart(map[string]any{valuesKeyLabels: labels}, &helperTemplate{body: body})
	output := rendered["templates/helper.yaml"]
	ExpectWithOffset(1, output).To(HavePrefix("begin["))
	ExpectWithOffset(1, output).To(HaveSuffix("]end"))
	return strings.TrimSuffix(strings.TrimPrefix(output, "begin["), "]end")
}

// decodeHelperMap decodes the map a helper renders, and checks that every value is a YAML string.
func decodeHelperMap(output string) map[string]string {
	var decoded map[string]any
	ExpectWithOffset(1, yaml.UnmarshalStrict([]byte(output), &decoded)).To(Succeed(), output)
	entries := make(map[string]string, len(decoded))
	for key, value := range decoded {
		text, isString := value.(string)
		ExpectWithOffset(1, isString).To(BeTrue(), "the value of %q is not a string: %v", key, value)
		entries[key] = text
	}
	return entries
}

const (
	// mergedAnnotationsCall merges .Values.labels into manifest keys, one of them nil, as a value from
	// config/ that is one Helm action and renders nothing is.
	mergedAnnotationsCall = `{{ include "test-project.mergedAnnotations" ` +
		`(dict "manifest" (dict "team" "deck" "tier" "backend" "shift" nil) "values" .Values.labels) }}`
	// mergedLabelsCall merges a label from config/ and .Values.labels into the Helm labels.
	mergedLabelsCall = `{{ include "test-project.mergedLabels" ` +
		`(dict "context" $ "manifest" (dict "crew.testproject.org/team" "deck") "values" .Values.labels) }}`
)

var _ = Describe("HelmLabels", func() {
	It("writes the helpers to templates/_labels.tpl", func() {
		labels := &HelmLabels{}

		Expect(labels.SetTemplateDefaults()).To(Succeed())

		Expect(labels.Path).To(Equal(filepath.Join("dist", "chart", "templates", "_labels.tpl")))
	})

	DescribeTable("renders the mergedAnnotations helper: the manifest keys, replaced and extended by the values",
		func(values any, want map[string]string) {
			Expect(decodeHelperMap(renderHelper(mergedAnnotationsCall, values))).To(Equal(want))
		},
		Entry("no values: the manifest keys, without the nil one", nil,
			map[string]string{teamKey: teamDeck, tierKey: tierBackend}),
		Entry("an empty values map", map[string]any{}, map[string]string{teamKey: teamDeck, tierKey: tierBackend}),
		Entry("a value replaces a manifest key", map[string]any{teamKey: teamEngine},
			map[string]string{teamKey: teamEngine, tierKey: tierBackend}),
		Entry("a null value keeps the manifest key", map[string]any{teamKey: nil, "owner": nil},
			map[string]string{teamKey: teamDeck, tierKey: tierBackend}),
		Entry("a value sets a manifest key that is nil", map[string]any{"shift": "night"},
			map[string]string{teamKey: teamDeck, tierKey: tierBackend, "shift": "night"}),
		Entry("numbers and booleans render as strings",
			map[string]any{"int": 123, "float": float64(20261127), "decimal": 1.5, "bool": true, "empty": ""},
			map[string]string{
				teamKey: teamDeck, tierKey: tierBackend,
				"int": "123", "float": "20261127", "decimal": "1.5", "bool": "true", "empty": "",
			}),
	)

	// noteAnnotationKey is an annotation whose value the table sets.
	const noteAnnotationKey = "crew.testproject.org/note"

	DescribeTable("keeps the exact text of a value in an annotations block, whatever characters it has",
		func(value string) {
			body := "metadata:\n" +
				`  {{- with include "test-project.mergedAnnotations" (dict "values" .Values.labels) }}` + "\n" +
				"  annotations:\n" +
				"    {{- . | nindent 4 }}\n" +
				"  {{- end }}\n" +
				"  name: captain"
			var resource struct {
				Metadata struct {
					Annotations map[string]string `json:"annotations"`
					Name        string            `json:"name"`
				} `json:"metadata"`
			}
			output := renderHelper(body, map[string]any{noteAnnotationKey: value, teamLabelKey: teamDeck})

			Expect(yaml.UnmarshalStrict([]byte(output), &resource)).To(Succeed(), output)
			Expect(resource.Metadata.Annotations).To(Equal(
				map[string]string{noteAnnotationKey: value, teamLabelKey: teamDeck}), output)
			Expect(resource.Metadata.Name).To(Equal("captain"), output)
		},
		Entry("a value that ends with a line break", "first\n"),
		Entry("a value that ends with blank lines", "first\n\n\n"),
		Entry("a multi-line value without a final line break", "line one\nline two"),
		Entry("a value with template text", "{{ .Spec.Branch }}"),
	)

	DescribeTable("renders no text when nothing is set, so a guarded annotations key is left out",
		func(body string, values any) {
			Expect(renderHelper(body, values)).To(BeEmpty())
		},
		Entry("no manifest keys or values", `{{ include "test-project.mergedAnnotations" (dict) }}`, nil),
		Entry("only nil manifest keys and null values",
			`{{ include "test-project.mergedAnnotations" (dict "manifest" (dict "team" nil) "values" .Values.labels) }}`,
			map[string]any{teamKey: nil}),
	)

	DescribeTable("renders the mergedLabels helper: the Helm labels, then the manifest keys, then the values",
		func(values any, want map[string]string) {
			Expect(decodeHelperMap(renderHelper(mergedLabelsCall, values))).To(Equal(want))
		},
		Entry("no values: the Helm labels and the manifest keys", nil,
			withLabels(map[string]string{teamLabelKey: teamDeck})),
		Entry("a value replaces a label from config/", map[string]any{teamLabelKey: teamEngine},
			withLabels(map[string]string{teamLabelKey: teamEngine})),
		Entry("a value replaces a Helm label", map[string]any{chartLabelKey: "test-project-0.2.0"},
			withLabels(map[string]string{teamLabelKey: teamDeck, chartLabelKey: "test-project-0.2.0"})),
		Entry("a null value keeps the Helm label", map[string]any{nameLabelKey: nil},
			withLabels(map[string]string{teamLabelKey: teamDeck})),
	)

	It("leaves out the Helm labels in omitHelmLabels, and keeps the others", func() {
		call := `{{ include "test-project.mergedLabels" (dict "context" $ "omitHelmLabels" ` +
			`(list "app.kubernetes.io/managed-by" "app.kubernetes.io/instance")) }}`
		Expect(decodeHelperMap(renderHelper(call, nil))).To(Equal(map[string]string{
			nameLabelKey: testChartName, chartLabelKey: testChartName + "-0.1.0",
		}))
	})

	DescribeTable("fails for a value that does not render as the text set, so it is never changed silently",
		func(values map[string]any, wantError string) {
			for _, call := range []string{mergedAnnotationsCall, mergedLabelsCall} {
				_, err := tryRenderChart(map[string]any{valuesKeyLabels: values}, &helperTemplate{body: call})
				Expect(err).To(MatchError(ContainSubstring(wantError)), call)
			}
		},
		Entry("a map, as --set gives for a key whose dots are not escaped",
			map[string]any{"crew": map[string]any{"testproject": map[string]any{"org/team": teamDeck}}},
			`cannot set the label or annotation "crew" to a map or a list`),
		Entry("a list", map[string]any{teamKey: []any{teamDeck, teamEngine}},
			`cannot set the label or annotation "team" to a map or a list`),
		Entry("a number over 2^53, which a float cannot hold exactly", map[string]any{"big": float64(12345678901234567890)},
			`the label or annotation "big" is a number that does not render as the text you set`),
		Entry("a negative number over 2^53", map[string]any{"big": float64(-12345678901234567890)},
			`the label or annotation "big" is a number that does not render as the text you set`),
		Entry("a number that renders with an exponent", map[string]any{"exp": 1e21},
			`the label or annotation "exp" is a number that does not render as the text you set`),
		Entry("a small number that renders with an exponent", map[string]any{"exp": 1e-7},
			`the label or annotation "exp" is a number that does not render as the text you set`),
	)

	It("renders a whole number just under 2^53 as its digits", func() {
		Expect(decodeHelperMap(renderHelper(mergedAnnotationsCall, map[string]any{"size": float64(9007199254740991)}))).
			To(HaveKeyWithValue("size", "9007199254740991"))
	})

	DescribeTable("leaves out a Helm label in omitHelmLabelsIfValueIn only when its value is in the list",
		func(excludedValues string, wantOmitted bool) {
			call := `{{ include "test-project.mergedLabels" (dict "context" $ "omitHelmLabelsIfValueIn" ` +
				`(dict "app.kubernetes.io/instance" (list ` + excludedValues + `))) }}`
			want := maps.Clone(chartLabels)
			if wantOmitted {
				delete(want, "app.kubernetes.io/instance")
			}
			Expect(decodeHelperMap(renderHelper(call, nil))).To(Equal(want))
		},
		Entry("the release name is in the list", `"first-mate" "release"`, true),
		Entry("the release name is not in the list", `"first-mate"`, false),
	)

	// A selector renders a Helm action that returns nothing as an empty string, so the label does too.
	It("renders a label that the manifest sets to nil as an empty string, even a Helm label", func() {
		call := `{{ include "test-project.mergedLabels" (dict "context" $ "manifest" (dict "` + nameLabelKey + `" nil)) }}`
		want := maps.Clone(chartLabels)
		want[nameLabelKey] = ""
		Expect(decodeHelperMap(renderHelper(call, nil))).To(Equal(want))
	})
})

// chartLabelKey is the label with the chart name and version.
const chartLabelKey = "helm.sh/chart"

// withLabels returns the Helm labels with labels added.
func withLabels(labels map[string]string) map[string]string {
	all := maps.Clone(chartLabels)
	maps.Copy(all, labels)
	return all
}
