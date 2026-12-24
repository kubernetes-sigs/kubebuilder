//go:build integration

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

package test

import (
	"cmp"
	"fmt"
	iofs "io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds"
)

const (
	// sampleProject is scaffolded with --namespaced: its manager has a Role in its own namespace.
	sampleProject = "project-v4-with-plugins"
	// clusterScopedProject has the default manager scope: its manager has a ClusterRole.
	clusterScopedProject = "project-v4"
	releaseName          = "captain"
	setByValues          = "from-values"
	setFlag              = "--set"
	overrideName         = "fleet"
	enableMetrics        = "metrics.enabled=" + "true"

	kindServiceAccount = "ServiceAccount"
	kindServiceMonitor = "ServiceMonitor"
	kindDeployment     = "Deployment"
	kindCRD            = "CustomResourceDefinition"
)

// kustomizeOverlay holds edits to config/default/kustomization.yaml and an overlay on top of it.
type kustomizeOverlay struct {
	// project is the sample project under testdata/ whose config/ is built, or sampleProject.
	project string
	prefix  string
	edits   map[string]string
	overlay string
	// namespace overrides the scaffolded namespace of the kustomize output.
	namespace string
	// resources are added next to config/default, outside its namePrefix.
	resources string
}

// chartOptions are the values a user passes to helm.
type chartOptions struct {
	args []string
	// collide sets in the values every label and annotation that kustomize wrote.
	collide                            bool
	name                               string
	noServiceAccount, noServiceMonitor bool
	noCRDs                             bool
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "..", "..")
}

// kustomizeBuild runs kustomize on a copy of the sample project's config/ with the customization.
func kustomizeBuild(customization kustomizeOverlay) string {
	fSys := filesys.MakeFsInMemory()
	root := filepath.Join(repoRoot(), "testdata", cmp.Or(customization.project, sampleProject), "config")
	Expect(filepath.WalkDir(root, func(path string, entry iofs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("finding %s under %s: %w", path, root, err)
		}
		return fSys.WriteFile(filepath.Join("/config", rel), data)
	})).To(Succeed())

	const kustomization = "/config/default/kustomization.yaml"
	data, err := fSys.ReadFile(kustomization)
	Expect(err).NotTo(HaveOccurred())
	content := string(data)
	for old, replacement := range customization.edits {
		Expect(content).To(ContainSubstring(old))
		content = strings.Replace(content, old, replacement, 1)
	}
	Expect(fSys.WriteFile(kustomization, []byte(content))).To(Succeed())
	overlay := overlayBase
	if customization.resources != "" {
		Expect(fSys.WriteFile("/config/overlay/extra.yaml", []byte(customization.resources))).To(Succeed())
		overlay += "- extra.yaml\n"
	}
	Expect(fSys.WriteFile("/config/overlay/kustomization.yaml",
		[]byte(overlay+customization.overlay))).To(Succeed())

	resources, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(fSys, "/config/overlay")
	Expect(err).NotTo(HaveOccurred())
	out, err := resources.AsYaml()
	Expect(err).NotTo(HaveOccurred())
	return string(out)
}

// suffix returns name without the namePrefix, which the chart replaces.
func suffix(name, prefix string) string {
	return strings.TrimPrefix(name, prefix)
}

// findRendered returns the rendered object for a kustomize object, if the chart renders it.
func findRendered(rendered []*unstructured.Unstructured, kind, nameSuffix string) (*unstructured.Unstructured, bool) {
	for _, object := range rendered {
		if object.GetKind() == kind &&
			(object.GetName() == nameSuffix || strings.HasSuffix(object.GetName(), "-"+nameSuffix)) {
			return object, true
		}
	}
	return nil, false
}

// labelSelector returns the pod selector of object, or nil when it has none.
func labelSelector(object *unstructured.Unstructured) labels.Selector {
	fields := []string{"spec", "selector"}
	if object.GetKind() == "NetworkPolicy" {
		fields = []string{"spec", "podSelector"}
	}
	if _, found, err := unstructured.NestedMap(object.Object, fields...); err != nil || !found {
		return nil
	}
	if object.GetKind() == "Service" {
		return labels.SelectorFromSet(stringMapAt(object, fields...))
	}
	return selectorAt(object, fields...)
}

// Paths to the labels and annotations of a pod template.
var (
	podLabelsFields      = []string{"spec", "template", "metadata", "labels"}
	podAnnotationsFields = []string{"spec", "template", "metadata", "annotations"}
)

// isManager reports whether object is the manager Deployment.
func isManager(object *unstructured.Unstructured) bool {
	return object.GetKind() == kindDeployment && strings.Contains(object.GetName(), "controller-manager")
}

// helmOwnedKey reports whether key is a Helm label, whose value the chart sets.
func helmOwnedKey(key string) bool {
	return slices.Contains(helmLabels, key)
}

// chartOwned reports whether the chart rewrites a label or annotation from config/, such as a Helm
// label or a value that names a prefixed object or namespace.
func chartOwned(key, value, prefix, namespace string) bool {
	switch key {
	case "app.kubernetes.io/managed-by", "app.kubernetes.io/instance", "helm.sh/chart":
		return true
	case "app.kubernetes.io/name":
		return value == strings.TrimSuffix(prefix, "-")
	}
	return strings.Contains(value, prefix) || strings.Contains(value, namespace)
}

var _ = Describe("Labels and annotations from kustomize customizations (rendered)", func() {
	var tmpDir string

	BeforeEach(func() {
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm binary not found on PATH; skipping render-based test")
		}
		tmpDir = inTempDir("helm-labels-test-*")
	})

	// render scaffolds the chart of project from manifests and runs helm template with args.
	render := func(project, manifests string, args ...string) string {
		manifestsFile := filepath.Join(tmpDir, "dist", "install.yaml")
		Expect(os.MkdirAll(filepath.Dir(manifestsFile), 0o755)).To(Succeed())
		Expect(os.WriteFile(manifestsFile, []byte(manifests), 0o644)).To(Succeed())

		projectConfig := cfgv3.New()
		Expect(projectConfig.SetProjectName(project)).To(Succeed())
		Expect(projectConfig.SetDomain("testproject.org")).To(Succeed())
		scaffolder := scaffolds.NewChartScaffolder(projectConfig, true, manifestsFile, "dist")
		scaffolder.InjectFS(machinery.Filesystem{FS: afero.NewBasePathFs(afero.NewOsFs(), tmpDir)})
		Expect(scaffolder.Scaffold()).To(Succeed())

		helmArgs := append([]string{
			"template", releaseName, filepath.Join(tmpDir, "dist", "chart"),
			"--namespace", "captain-system",
		}, args...)
		out, err := exec.Command("helm", helmArgs...).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
		return string(out)
	}

	// keepsAndReplaces renders the chart for one customization and one set of options.
	keepsAndReplaces := func(customization kustomizeOverlay, options chartOptions) {
		manifests := kustomizeBuild(customization)
		source := decodeStrict(manifests)
		project := cmp.Or(customization.project, sampleProject)
		namespace := cmp.Or(customization.namespace, project+"-system")

		args := append([]string{
			setFlag, enableMetrics, setFlag, "prometheus.enabled=true", setFlag, "networkPolicy.enabled=true",
		}, options.args...)

		// collide sets every key from config/, including the Helm labels, plus a new key.
		type metadataValues struct {
			Labels      map[string]string `yaml:"labels"`
			Annotations map[string]string `yaml:"annotations"`
		}
		collide := func(labels, annotations map[string]string) metadataValues {
			values := metadataValues{
				Labels:      map[string]string{"crew.testproject.org/added": setByValues},
				Annotations: map[string]string{"crew.testproject.org/added": setByValues},
			}
			for key := range labels {
				values.Labels[key] = setByValues
			}
			for key := range annotations {
				values.Annotations[key] = setByValues
			}
			return values
		}
		valuesFor := map[string]metadataValues{}
		if options.collide {
			values := map[string]any{}
			for _, object := range source {
				switch {
				case object.GetKind() == kindServiceAccount:
					valuesFor[kindServiceAccount] = collide(object.GetLabels(), object.GetAnnotations())
					values["serviceAccount"] = valuesFor[kindServiceAccount]
				case object.GetKind() == kindServiceMonitor:
					valuesFor[kindServiceMonitor] = collide(object.GetLabels(), object.GetAnnotations())
					values["prometheus"] = valuesFor[kindServiceMonitor]
				case object.GetKind() == kindCRD:
					// One set of values reaches every CRD.
					crd := collide(object.GetLabels(), object.GetAnnotations())
					maps.Copy(crd.Labels, valuesFor[kindCRD].Labels)
					maps.Copy(crd.Annotations, valuesFor[kindCRD].Annotations)
					valuesFor[kindCRD] = crd
					values["crd"] = crd
				case isManager(object):
					valuesFor[kindDeployment] = collide(object.GetLabels(), object.GetAnnotations())
					// The chart fails when the values set a label that selectors use to find the pods.
					podLabels := maps.Clone(stringMapAt(object, podLabelsFields...))
					for _, key := range podSelectorKeys(source, podLabels) {
						delete(podLabels, key)
					}
					valuesFor["Pod"] = collide(podLabels, stringMapAt(object, podAnnotationsFields...))
					values["manager"] = map[string]any{
						"labels":      valuesFor[kindDeployment].Labels,
						"annotations": valuesFor[kindDeployment].Annotations,
						"pod":         valuesFor["Pod"],
					}
				}
			}
			data, err := yaml.Marshal(values)
			Expect(err).NotTo(HaveOccurred())
			valuesFile := filepath.Join(tmpDir, "values.yaml")
			Expect(os.WriteFile(valuesFile, data, 0o644)).To(Succeed())
			args = append(args, "-f", valuesFile)
		}

		rendered := decodeStrict(render(project, manifests, args...))

		// renamed maps a value from config/ that names a prefixed object to the name the chart renders.
		var renamed func(string) string
		for _, object := range source {
			if !isManager(object) {
				continue
			}
			nameSuffix := suffix(object.GetName(), customization.prefix)
			manager, ok := findRendered(rendered, kindDeployment, nameSuffix)
			Expect(ok).To(BeTrue(), "the manager Deployment is not in the chart")
			renderedPrefix := strings.TrimSuffix(manager.GetName(), nameSuffix)
			// Each part of a <namespace>/<name> value is the namespace or a prefixed name. A namespace that
			// another overlay left out of date stays as written.
			renamed = func(value string) string {
				parts := strings.Split(value, "/")
				for i, part := range parts {
					switch {
					case part == namespace:
						parts[i] = "captain-system"
					case strings.HasPrefix(part, customization.prefix) && !strings.HasSuffix(part, "-system"):
						parts[i] = renderedPrefix + strings.TrimPrefix(part, customization.prefix)
					}
				}
				return strings.Join(parts, "/")
			}
		}
		Expect(renamed).NotTo(BeNil())

		// check compares a rendered map with what config/, the values and the chart set. chartKeys are the
		// keys the chart may add.
		check := func(where string, got, fromConfig, fromValues map[string]string, chartKeys ...string) {
			want := map[string]string{}
			for key, value := range fromConfig {
				if chartOwned(key, value, customization.prefix, namespace) {
					chartKeys = append(chartKeys, key)
					// A value that names a prefixed object or namespace names the rendered one. The
					// cert-manager annotation is absent when cert-manager is off.
					_, setByValues := fromValues[key]
					if _, present := got[key]; present && !setByValues && !helmOwnedKey(key) {
						Expect(got).To(HaveKeyWithValue(key, renamed(value)), "%s", where)
					}
				} else {
					want[key] = value
				}
				// The cert-manager annotation needs cert-manager.
				if key != certManagerInjectCA {
					Expect(got).To(HaveKey(key), "%s", where)
				}
			}
			maps.Copy(want, fromValues)
			for key, value := range want {
				Expect(got).To(HaveKeyWithValue(key, value), "%s", where)
			}
			for key := range got {
				_, wanted := want[key]
				Expect(wanted || slices.Contains(chartKeys, key)).To(BeTrue(),
					"%s: %s comes from neither config/, the values nor the chart", where, key)
			}
		}

		// Every resource has the Helm labels, with the chart's values unless the values replace them.
		for _, object := range rendered {
			where := object.GetKind() + " " + object.GetName()
			setByValuesMap := map[string]bool{}
			switch {
			case object.GetKind() == kindServiceAccount, object.GetKind() == kindServiceMonitor,
				object.GetKind() == kindCRD, isManager(object):
				kind := object.GetKind()
				if isManager(object) {
					kind = kindDeployment
				}
				for key := range valuesFor[kind].Labels {
					setByValuesMap[key] = true
				}
			}
			got := object.GetLabels()
			for _, key := range helmLabels {
				Expect(got).To(HaveKey(key), "%s", where)
			}
			if !setByValuesMap["app.kubernetes.io/managed-by"] {
				Expect(got).To(HaveKeyWithValue("app.kubernetes.io/managed-by", "Helm"), "%s", where)
			}
			if !setByValuesMap["app.kubernetes.io/instance"] {
				Expect(got).To(HaveKeyWithValue("app.kubernetes.io/instance", releaseName), "%s", where)
			}
		}

		var sourcePods, renderedPods map[string]string
		for _, object := range source {
			nameSuffix := suffix(object.GetName(), customization.prefix)
			got, ok := findRendered(rendered, object.GetKind(), nameSuffix)
			notCreated := object.GetKind() == kindServiceAccount && options.noServiceAccount ||
				object.GetKind() == kindServiceMonitor && options.noServiceMonitor ||
				object.GetKind() == kindCRD && options.noCRDs
			if notCreated {
				Expect(ok).To(BeFalse(), "%s %s is rendered though the values turn it off", object.GetKind(), nameSuffix)
				continue
			}
			if !ok {
				Expect(slices.Contains([]string{kindServiceAccount, kindServiceMonitor, kindDeployment, kindCRD},
					object.GetKind())).To(BeFalse(), "%s %s is not in the chart", object.GetKind(), nameSuffix)
				continue
			}
			where := object.GetKind() + " " + nameSuffix
			values := valuesFor[object.GetKind()]
			if object.GetKind() == kindDeployment && !isManager(object) {
				values = metadataValues{}
			}
			check(where+" labels", got.GetLabels(), object.GetLabels(), values.Labels, helmLabels...)
			if value, ok := object.GetLabels()["app.kubernetes.io/name"]; ok &&
				value == strings.TrimSuffix(customization.prefix, "-") && values.Labels["app.kubernetes.io/name"] == "" {
				Expect(got.GetLabels()).To(HaveKeyWithValue("app.kubernetes.io/name", options.name), "%s", where)
			}
			var chartAnnotations []string
			if object.GetKind() == kindCRD {
				chartAnnotations = []string{"helm.sh/resource-policy"}
			}
			check(where+" annotations", got.GetAnnotations(), object.GetAnnotations(),
				values.Annotations, chartAnnotations...)
			if isManager(object) {
				sourcePods, renderedPods = stringMapAt(object, podLabelsFields...), stringMapAt(got, podLabelsFields...)
				pod := valuesFor["Pod"]
				check(where+" pod labels", renderedPods, sourcePods, pod.Labels, helmLabels...)
				check(where+" pod annotations", stringMapAt(got, podAnnotationsFields...),
					stringMapAt(object, podAnnotationsFields...), pod.Annotations)
			}
		}
		Expect(renderedPods).NotTo(BeEmpty())

		// Every selector that matches the manager pods in config/ matches them in the chart.
		selectors := 0
		for _, object := range source {
			selector := labelSelector(object)
			if object.GetKind() == kindServiceMonitor || selector == nil || !selector.Matches(labels.Set(sourcePods)) {
				continue
			}
			got, ok := findRendered(rendered, object.GetKind(), suffix(object.GetName(), customization.prefix))
			if !ok {
				// The values can turn off the policies, or the metrics or webhooks they are for.
				turnedOff := slices.Contains(options.args, policiesOff) ||
					slices.Contains(options.args, metricsOff) && strings.Contains(object.GetName(), "metrics") ||
					slices.Contains(options.args, webhooksOff) && strings.Contains(object.GetName(), "webhook")
				Expect(object.GetKind() == "NetworkPolicy" && !turnedOff).To(
					BeFalse(), "NetworkPolicy %s is not in the chart", object.GetName())
				continue
			}
			selectors++
			Expect(labelSelector(got).Matches(labels.Set(renderedPods))).To(BeTrue(),
				"%s %s does not select the manager pods %v", got.GetKind(), got.GetName(), renderedPods)
			// A selector that leaves out pods with no labels in config/ still leaves them out.
			if !selector.Matches(labels.Set{}) {
				Expect(labelSelector(got).Matches(labels.Set{})).To(BeFalse(),
					"%s %s selects pods with no labels", got.GetKind(), got.GetName())
			}
		}
		Expect(selectors).To(BeNumerically(">", 0))

		// The chart adds a metrics NetworkPolicy when config/ has a metrics Service but no policy.
		hasSourcePolicy := slices.ContainsFunc(source, func(object *unstructured.Unstructured) bool {
			return object.GetKind() == "NetworkPolicy"
		})
		hasMetricsService := slices.ContainsFunc(source, func(object *unstructured.Unstructured) bool {
			return object.GetKind() == "Service" && strings.HasSuffix(object.GetName(), "-metrics-service")
		})
		if !hasSourcePolicy && hasMetricsService &&
			!slices.Contains(options.args, policiesOff) && !slices.Contains(options.args, metricsOff) {
			_, added := findRendered(rendered, "NetworkPolicy", "allow-metrics-traffic")
			Expect(added).To(BeTrue(), "the chart does not add the metrics NetworkPolicy")
		}

		// So do the NetworkPolicies the chart adds, and the ServiceMonitor selects the metrics Service.
		var metricsService map[string]string
		for _, object := range rendered {
			if object.GetKind() == "Service" && strings.Contains(object.GetName(), "metrics") {
				metricsService = object.GetLabels()
			}
		}
		for _, object := range rendered {
			switch {
			case object.GetKind() == "NetworkPolicy" && strings.Contains(object.GetName(), "-traffic"):
				Expect(labelSelector(object).Matches(labels.Set(renderedPods))).To(BeTrue(),
					"NetworkPolicy %s does not select the manager pods %v", object.GetName(), renderedPods)
			case object.GetKind() == kindServiceMonitor:
				Expect(metricsService).NotTo(BeEmpty(), "the ServiceMonitor needs a metrics Service")
				Expect(labelSelector(object).Matches(labels.Set(metricsService))).To(BeTrue(),
					"the ServiceMonitor does not select the metrics Service %v", metricsService)
			}
		}
	}

	DescribeTable("keeps every label and annotation from config/, and the values replace them",
		append([]any{keepsAndReplaces}, customizationEntries()...)...)

	// The table above builds sampleProject, whose manager is namespace-scoped. A project with the
	// default scope has a ClusterRole and a ClusterRoleBinding for its manager, which the chart
	// renders as they are, or as a Role and a RoleBinding with rbac.namespaced.
	DescribeTable("does the same for a project whose manager is cluster-scoped",
		func(overlay kustomizeOverlay, options chartOptions, wantManagerRole string) {
			overlay.project, overlay.prefix = clusterScopedProject, clusterScopedProject+"-"
			options.name = cmp.Or(options.name, clusterScopedProject)
			keepsAndReplaces(overlay, options)

			rendered := decodeStrict(render(clusterScopedProject, kustomizeBuild(overlay), options.args...))
			_, found := findRendered(rendered, wantManagerRole, "manager-role")
			Expect(found).To(BeTrue(), "the chart does not render the manager role as a %s", wantManagerRole)
		},
		Entry("as scaffolded, default values", kustomizeOverlay{}, chartOptions{}, "ClusterRole"),
		Entry("as scaffolded, values that set every key", kustomizeOverlay{}, chartOptions{collide: true}, "ClusterRole"),
		Entry("as scaffolded, namespaced RBAC, values that set every key", kustomizeOverlay{},
			chartOptions{collide: true, args: []string{setFlag, "rbac.namespaced=" + "true"}}, "Role"),
		Entry("Prometheus and NetworkPolicies from config/, values that set every key", kustomizeOverlay{
			edits: map[string]string{"#- ../prometheus": "- ../prometheus", "#- ../network-policy": "- ../network-policy"},
		}, chartOptions{collide: true}, "ClusterRole"),
		Entry("labels that kustomize also adds to selectors, nameOverride, values that set every key",
			kustomizeOverlay{overlay: labelsWithSelectors},
			chartOptions{name: overrideName, collide: true, args: []string{setFlag, "nameOverride=" + overrideName}},
			"ClusterRole"),
	)

	It("builds a sample project of each manager scope", func() {
		managerRoleKind := func(project string) string {
			for _, object := range decodeStrict(kustomizeBuild(kustomizeOverlay{project: project})) {
				if object.GetName() == project+"-manager-role" {
					return object.GetKind()
				}
			}
			return ""
		}
		Expect(managerRoleKind(sampleProject)).To(Equal("Role"), "sampleProject is not namespace-scoped")
		Expect(managerRoleKind(clusterScopedProject)).To(Equal("ClusterRole"), "clusterScopedProject is not cluster-scoped")
	})
})

// helmLabels are the labels Helm recommends, which the chart adds to every resource.
var helmLabels = []string{
	"app.kubernetes.io/managed-by", "app.kubernetes.io/name", "app.kubernetes.io/instance", "helm.sh/chart",
}

const policiesOff = "networkPolicy.enabled=false"

const webhooksOff = "webhook.enabled=false"

const metricsOff = "metrics.enabled=false"

// certManagerInjectCA is the annotation that asks cert-manager for the CA bundle.
const certManagerInjectCA = "cert-manager.io/inject-ca-from"

// podSelectorKeys returns the label keys that the selectors in source use to find pods.
func podSelectorKeys(source []*unstructured.Unstructured, pods map[string]string) []string {
	var keys []string
	for _, object := range source {
		selector := labelSelector(object)
		if object.GetKind() == kindServiceMonitor || selector == nil || selector.Empty() ||
			!selector.Matches(labels.Set(pods)) {
			continue
		}
		requirements, _ := selector.Requirements()
		for _, requirement := range requirements {
			if !slices.Contains(keys, requirement.Key()) {
				keys = append(keys, requirement.Key())
			}
		}
	}
	return keys
}

// Overlays on top of the sample project's config/default.
const (
	overlayBase = `resources:
- ../default
`
	labelsOnMetadata = `
labels:
- pairs:
    crew.testproject.org/team: deck
`
	labelsWithSelectors = `
labels:
- pairs:
    crew.testproject.org/team: deck
  includeSelectors: true
`
	labelsWithTemplates = `
labels:
- pairs:
    crew.testproject.org/team: deck
  includeTemplates: true
`
	commonLabels = `
commonLabels:
  crew.testproject.org/team: deck
`
	commonAnnotations = `
commonAnnotations:
  crew.testproject.org/note: |
    line one
    line two
  "on": original
`
	nameSuffix = `
nameSuffix: -deck
`
	otherNamespace = `
namespace: crew-system
`
	// selectorWithMoreLabels adds a label to the manager Deployment selector and pods.
	selectorWithMoreLabels = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /spec/selector/matchLabels/crew.testproject.org~1shard
      value: primary
    - op: add
      path: /spec/template/metadata/labels/crew.testproject.org~1shard
      value: primary
`
	// selectorWithExpressions adds matchExpressions to the manager Deployment selector.
	selectorWithExpressions = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /spec/selector/matchExpressions
      value:
      - key: crew.testproject.org/shard
        operator: In
        values: [primary, secondary]
      - key: app.kubernetes.io/name
        operator: In
        values: [project-v4-with-plugins]
    - op: add
      path: /spec/template/metadata/labels/crew.testproject.org~1shard
      value: primary
`
	// labelThatNamesAResource adds a label whose value the chart templates.
	labelThatNamesAResource = `
labels:
- pairs:
    appName: project-v4-with-plugins-operator
  includeSelectors: true
`
	// podLabelOnlyAServiceSelects adds a manager pod label that only a Service selects.
	podLabelOnlyAServiceSelects = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /spec/template/metadata/labels/crew.testproject.org~1tier
      value: backend
`
	serviceByTier = `apiVersion: v1
kind: Service
metadata:
  name: sailor-service
spec:
  ports:
  - port: 9000
  selector:
    crew.testproject.org/tier: backend
`
	// moreSelectors select the manager pods, plus a workload that shares a label with them.
	moreSelectors = `apiVersion: v1
kind: Service
metadata:
  name: sailor-service
spec:
  ports:
  - port: 9000
  selector:
    control-plane: controller-manager
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget
spec:
  minAvailable: 1
  selector:
    matchLabels:
      control-plane: controller-manager
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sailor-policy
spec:
  podSelector:
    matchExpressions:
    - key: control-plane
      operator: In
      values: [controller-manager]
  policyTypes: [Ingress]
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: sailor-helper
  labels:
    app.kubernetes.io/name: project-v4-with-plugins
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: project-v4-with-plugins
      component: sailor-helper
  template:
    metadata:
      labels:
        app.kubernetes.io/name: project-v4-with-plugins
        component: sailor-helper
    spec:
      containers:
      - name: sailor-helper
        image: example.com/sailor-helper:v1
`
	// everyShapePatches adds labels and annotations of unusual shapes to the ServiceAccount,
	// ServiceMonitor, manager Deployment, and its pods.
	everyShapePatches = `
patches:
- target:
    kind: ServiceAccount
  patch: |-
    apiVersion: v1
    kind: ServiceAccount
    metadata:
      name: controller-manager
      labels:
        crew.testproject.org/tier: backend
        crew.testproject.org/number: "007"
        Upper_Case-key.1: "true"
      annotations:
        crew.testproject.org/note: |
          line one
          labels:
        "on": original
        crew.testproject.org/empty: ""
- target:
    kind: ServiceMonitor
  patch: |-
    apiVersion: monitoring.coreos.com/v1
    kind: ServiceMonitor
    metadata:
      name: controller-manager
      labels:
        crew.testproject.org/tier: backend
        crew.testproject.org/number: "007"
        Upper_Case-key.1: "true"
      annotations:
        crew.testproject.org/note: |
          line one
          labels:
        "on": original
        crew.testproject.org/empty: ""
- target:
    kind: Deployment
  patch: |-
    apiVersion: apps/v1
    kind: Deployment
    metadata:
      name: controller-manager
      labels:
        crew.testproject.org/tier: backend
        crew.testproject.org/number: "007"
        Upper_Case-key.1: "true"
      annotations:
        crew.testproject.org/note: |
          line one
          labels:
        "on": original
        crew.testproject.org/empty: ""
    spec:
      template:
        metadata:
          labels:
            crew.testproject.org/tier: backend
          annotations:
            crew.testproject.org/note: |
              line one
              spec:
`
)

// customizationEntries crosses each kustomize customization with each set of chart options.
func customizationEntries() []any {
	prefix := sampleProject + "-"
	withPrometheus := map[string]string{"#- ../prometheus": "- ../prometheus"}
	edits := func(more map[string]string) map[string]string {
		merged := maps.Clone(withPrometheus)
		maps.Copy(merged, more)
		return merged
	}
	overlay := func(content string) kustomizeOverlay {
		return kustomizeOverlay{prefix: prefix, edits: edits(nil), overlay: content}
	}

	customizations := []struct {
		name string
		kustomizeOverlay
	}{
		{"as scaffolded", overlay("")},
		{"the ServiceMonitor the chart adds", kustomizeOverlay{prefix: prefix}},
		{"NetworkPolicies from config/", kustomizeOverlay{prefix: prefix, edits: edits(map[string]string{
			"#- ../network-policy": "- ../network-policy",
		})}},
		{"another namePrefix", kustomizeOverlay{prefix: "deck-", edits: edits(map[string]string{
			"namePrefix: " + prefix: "namePrefix: deck-",
		})}},
		{"another namePrefix, the ServiceMonitor the chart adds", kustomizeOverlay{
			prefix: "deck-", edits: map[string]string{"namePrefix: " + prefix: "namePrefix: deck-"},
		}},
		{"labels on metadata only", overlay(labelsOnMetadata)},
		{"labels with includeSelectors", overlay(labelsWithSelectors)},
		{"labels with includeTemplates", overlay(labelsWithTemplates)},
		{"commonLabels", overlay(commonLabels)},
		{"commonAnnotations", overlay(commonAnnotations)},
		{"patches with labels and annotations of every shape", overlay(everyShapePatches)},
		{"nameSuffix", overlay(nameSuffix)},
		{"another namespace", kustomizeOverlay{
			prefix: prefix, edits: edits(nil), overlay: otherNamespace, namespace: "crew-system",
		}},
		{"a selector with more labels", overlay(selectorWithMoreLabels)},
		{"a selector with matchExpressions", overlay(selectorWithExpressions)},
		{"more resources that select the manager pods", kustomizeOverlay{
			prefix: prefix, edits: edits(nil), resources: moreSelectors,
		}},
		{"a Service that selects a pod label the Deployment does not", kustomizeOverlay{
			prefix: prefix, edits: edits(nil), overlay: podLabelOnlyAServiceSelects, resources: serviceByTier,
		}},
		{"a label that names a resource, the resources the chart adds", kustomizeOverlay{
			prefix: prefix, overlay: labelThatNamesAResource,
		}},
		{"no metrics Service", kustomizeOverlay{prefix: prefix, edits: map[string]string{
			"- metrics_service.yaml": "#- metrics_service.yaml",
		}}},
		{"a different namePrefix without a metrics Service", kustomizeOverlay{prefix: "deck-", edits: edits(map[string]string{
			"namePrefix: " + prefix:  "namePrefix: deck-",
			"- metrics_service.yaml": "#- metrics_service.yaml",
		})}},
	}

	set := func(values ...string) []string {
		args := make([]string, 0, 2*len(values))
		for _, value := range values {
			args = append(args, setFlag, value)
		}
		return args
	}
	optionSets := []struct {
		name string
		chartOptions
	}{
		{"no values", chartOptions{name: sampleProject}},
		{"values that set every key", chartOptions{name: sampleProject, collide: true}},
		{"nameOverride", chartOptions{name: overrideName, args: set("nameOverride=" + overrideName)}},
		{"nameOverride, values that set every key", chartOptions{
			name: overrideName, collide: true, args: set("nameOverride=" + overrideName),
		}},
		{"fullnameOverride, values that set every key", chartOptions{
			name: sampleProject, collide: true, args: set("fullnameOverride=fleet-manager"),
		}},
		{"an existing ServiceAccount, values that set every key", chartOptions{
			name: sampleProject, collide: true, noServiceAccount: true,
			args: set("serviceAccount.enabled="+"false", "serviceAccount.name=existing"),
		}},
		{"no Prometheus and no NetworkPolicies, values that set every key", chartOptions{
			name: sampleProject, collide: true, noServiceMonitor: true,
			args: set("prometheus.enabled="+"false", policiesOff),
		}},
		{"CRDs not kept and no cert-manager, values that set every key", chartOptions{
			name: sampleProject, collide: true, args: set("crd.keep="+"false", "certManager.enabled="+"false"),
		}},
		{"no metrics, values that set every key", chartOptions{
			name: sampleProject, collide: true, noServiceMonitor: true, args: set(metricsOff),
		}},
		{"metrics over plain HTTP, values that set every key", chartOptions{
			name: sampleProject, collide: true, args: set("metrics.secure=" + "false"),
		}},
		{"RBAC helpers, values that set every key", chartOptions{
			name: sampleProject, collide: true, args: set("rbac.helpers.enabled=" + "true"),
		}},
		{"namespaced RBAC, values that set every key", chartOptions{
			name: sampleProject, collide: true, args: set("rbac.namespaced=" + "true"),
		}},
		{"no webhooks and no CRDs, values that set every key", chartOptions{
			name: sampleProject, collide: true, noCRDs: true,
			args: set(webhooksOff, "crd.enabled="+"false"),
		}},
	}

	entries := make([]any, 0, len(customizations)*len(optionSets))
	for _, customization := range customizations {
		for _, options := range optionSets {
			entries = append(entries, Entry(customization.name+", "+options.name,
				customization.kustomizeOverlay, options.chartOptions))
		}
	}
	return entries
}
