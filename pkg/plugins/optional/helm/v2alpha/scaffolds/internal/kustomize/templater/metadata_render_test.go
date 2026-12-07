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

package templater

import (
	"encoding/json"
	"maps"
	"strings"
	"text/template"

	. "github.com/onsi/gomega"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	charttemplates "sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds/internal/templates/chart-templates"
)

// Keys of the chart values.
const (
	crdValuesKey     = "crd"
	enabledKey       = "enabled"
	managerValuesKey = "manager"
	annotationsKey   = "annotations"
	nameLabelKey     = "app.kubernetes.io/name"
	controlPlaneKey  = "control-plane"
	keepKey          = "keep"
	managerName      = "controller-manager"
)

// renderedMetadata is the metadata of a rendered resource.
type renderedMetadata struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

// chartFile executes the scaffold template of a chart file for test-project.
func chartFile(file machinery.Template) []byte {
	ExpectWithOffset(2, file.SetTemplateDefaults()).To(Succeed())
	var out strings.Builder
	ExpectWithOffset(2, template.Must(template.New("").Parse(file.GetBody())).Execute(&out, file)).To(Succeed())
	return []byte(out.String())
}

// renderMetadata renders the metadata of a templated resource, in release "captain" and namespace
// "ns", with the chart's helpers and values merged into fixed defaults (crd.keep, certManager.enabled,
// serviceAccount.enabled and empty rbac.roleNamespaces, prometheus and manager maps).
func renderMetadata(templated string, values map[string]any) renderedMetadata {
	lines := strings.Split(templated, "\n")
	start := -1
	var metadata []string
	for i, line := range lines {
		if line == "metadata:" {
			start = i
			continue
		}
		if start >= 0 && line != "" && !strings.HasPrefix(line, " ") {
			metadata = lines[start:i]
			break
		}
	}
	if start >= 0 && metadata == nil {
		metadata = lines[start:]
	}
	ExpectWithOffset(1, metadata).NotTo(BeEmpty(), "no metadata in:\n%s", templated)

	// When the metadata ends the resource, it holds the end of the resource's conditional.
	metadataText := strings.TrimSuffix(strings.TrimRight(strings.Join(metadata, "\n"), "\n"), "{{- end }}")
	project := machinery.ProjectNameMixin{ProjectName: testProjectName}
	c := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: testProjectName, Version: "0.1.0"},
		Templates: []*chart.File{
			{Name: "templates/_helpers.tpl", Data: chartFile(&charttemplates.HelmHelpers{ProjectNameMixin: project})},
			{Name: "templates/_labels.tpl", Data: chartFile(&charttemplates.HelmLabels{ProjectNameMixin: project})},
			{Name: "templates/resource.yaml", Data: []byte(metadataText)},
		},
	}
	all := map[string]any{
		crdValuesKey:     map[string]any{keepKey: true},
		"certManager":    map[string]any{enabledKey: true},
		"rbac":           map[string]any{"roleNamespaces": map[string]any{}},
		"serviceAccount": map[string]any{enabledKey: true},
		"prometheus":     map[string]any{},
		managerValuesKey: map[string]any{},
	}
	for key, value := range values {
		defaults, isMap := all[key].(map[string]any)
		set, setsMap := value.(map[string]any)
		if isMap && setsMap {
			merged := maps.Clone(defaults)
			maps.Copy(merged, set)
			value = merged
		}
		all[key] = value
	}
	renderValues, err := chartutil.ToRenderValues(c, all, chartutil.ReleaseOptions{Name: "captain", Namespace: "ns"}, nil)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	out, err := engine.Render(c, renderValues)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "template:\n%s", metadataText)

	// Strict decoding fails on a key rendered twice.
	rendered := out[testProjectName+"/templates/resource.yaml"]
	data, err := yaml.YAMLToJSONStrict([]byte(rendered))
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), rendered)
	var resource struct {
		Metadata renderedMetadata `json:"metadata"`
	}
	ExpectWithOffset(1, json.Unmarshal(data, &resource)).To(Succeed())
	return resource.Metadata
}
