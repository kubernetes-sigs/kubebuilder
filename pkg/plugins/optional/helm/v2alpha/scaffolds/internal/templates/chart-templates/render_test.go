/*
Copyright 2025 The Kubernetes Authors.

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
	"fmt"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

const (
	testChartName    = "test-project"
	valuesKeyEnabled = "enabled"
	valuesKeyName    = "name"
)

// renderChart scaffolds _helpers.tpl, _labels.tpl and builders for test-project, renders the
// chart with values, and returns the rendered files by path, such as "templates/helper.yaml".
func renderChart(values map[string]any, builders ...machinery.Builder) map[string]string {
	rendered, err := tryRenderChart(values, builders...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return rendered
}

// tryRenderChart is renderChart, but returns the render error.
func tryRenderChart(values map[string]any, builders ...machinery.Builder) (map[string]string, error) {
	cfg := cfgv3.New()
	ExpectWithOffset(1, cfg.SetProjectName(testChartName)).To(Succeed())
	fs := afero.NewMemMapFs()
	scaffold := machinery.NewScaffold(machinery.Filesystem{FS: fs}, machinery.WithConfig(cfg))
	all := append([]machinery.Builder{
		&HelmHelpers{OutputDir: helmChartOutputDir},
		&HelmLabels{OutputDir: helmChartOutputDir},
	}, builders...)
	ExpectWithOffset(1, scaffold.Execute(all...)).To(Succeed())

	chartDir := filepath.Join(helmChartOutputDir, "chart")
	c := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: testChartName, Version: "0.1.0"},
	}
	ExpectWithOffset(1, afero.Walk(fs, chartDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := afero.ReadFile(fs, path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		name, err := filepath.Rel(chartDir, path)
		if err != nil {
			return fmt.Errorf("finding %s in the chart: %w", path, err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: filepath.ToSlash(name), Data: data})
		return nil
	})).To(Succeed())

	renderValues, err := chartutil.ToRenderValues(c, values,
		chartutil.ReleaseOptions{Name: "release", Namespace: "ns"}, nil)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	out, err := engine.Render(c, renderValues)
	if err != nil {
		return nil, fmt.Errorf("rendering the chart: %w", err)
	}
	rendered := map[string]string{}
	for name, content := range out {
		rendered[strings.TrimPrefix(name, testChartName+"/")] = content
	}
	return rendered, nil
}

// helperTemplate renders body between two markers, so a test sees the exact output of a helper.
type helperTemplate struct {
	machinery.TemplateMixin
	body string
}

// SetTemplateDefaults implements machinery.Template.
func (f *helperTemplate) SetTemplateDefaults() error {
	f.Path = filepath.Join(helmChartOutputDir, "chart", "templates", "helper.yaml")
	f.TemplateBody = "{{`begin[" + f.body + "]end`}}"
	return nil
}

// helperOutput returns the text between the markers added by helperTemplate.
func helperOutput(rendered map[string]string) string {
	output := rendered["templates/helper.yaml"]
	ExpectWithOffset(1, output).To(HavePrefix("begin["))
	ExpectWithOffset(1, output).To(HaveSuffix("]end"))
	return strings.TrimSuffix(strings.TrimPrefix(output, "begin["), "]end")
}
