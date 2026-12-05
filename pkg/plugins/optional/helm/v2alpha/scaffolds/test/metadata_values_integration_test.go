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
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"
	"github.com/spf13/afero"
	"go.yaml.in/yaml/v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	metav1validation "k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation/field"
	sigsyaml "sigs.k8s.io/yaml"

	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/optional/helm/v2alpha/scaffolds"
)

const (
	nameLabelKey        = "app.kubernetes.io/name"
	controlPlaneKey     = "control-plane"
	controllerManager   = "controller-manager"
	defaultContainerKey = "kubectl.kubernetes.io/default-container"
	metricsServiceName  = "controller-manager-metrics-service"
	samplePrefix        = sampleProject + "-"
	withoutPrometheus   = ""
	// crewTeamLabel is a label and annotation of the project, and deckCrew its first value.
	crewTeamLabel = "crew.testproject.org/team"
	deckCrew      = "deck"
)

// decodeStrict decodes helm template output into objects and fails on a duplicated key.
func decodeStrict(stream string) []*unstructured.Unstructured {
	var objects []*unstructured.Unstructured
	for doc := range strings.SplitSeq(stream, "\n---") {
		data, err := sigsyaml.YAMLToJSONStrict([]byte(doc))
		ExpectWithOffset(1, err).NotTo(HaveOccurred(), "document:\n%s", doc)
		var object map[string]any
		ExpectWithOffset(1, json.Unmarshal(data, &object)).To(Succeed())
		if object["kind"] != nil {
			objects = append(objects, &unstructured.Unstructured{Object: object})
		}
	}
	return objects
}

// objectNamed returns the object of kind whose name ends in nameSuffix.
func objectNamed(objects []*unstructured.Unstructured, kind, nameSuffix string) *unstructured.Unstructured {
	object, found := findRendered(objects, kind, nameSuffix)
	if !found {
		Fail("no " + kind + " named *" + nameSuffix + " in the render")
	}
	return object
}

// objectsOfKind returns the objects of that kind.
func objectsOfKind(objects []*unstructured.Unstructured, kind string) []*unstructured.Unstructured {
	var found []*unstructured.Unstructured
	for _, object := range objects {
		if object.GetKind() == kind {
			found = append(found, object)
		}
	}
	return found
}

// stringMapAt returns the map at fields. It fails when a value is not a string.
func stringMapAt(object *unstructured.Unstructured, fields ...string) map[string]string {
	values, _, err := unstructured.NestedStringMap(object.Object, fields...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "every value at %v must be a string", fields)
	return values
}

// selectorAt returns the label selector at fields.
func selectorAt(object *unstructured.Unstructured, fields ...string) labels.Selector {
	raw, found, err := unstructured.NestedMap(object.Object, fields...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, found).To(BeTrue(), "%s %s has no %v", object.GetKind(), object.GetName(), fields)
	data, err := json.Marshal(raw)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	var selector metav1.LabelSelector
	ExpectWithOffset(1, json.Unmarshal(data, &selector)).To(Succeed())
	converted, err := metav1.LabelSelectorAsSelector(&selector)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return converted
}

// managerContainer returns the container named manager of the Deployment.
func managerContainer(deployment *unstructured.Unstructured) map[string]any {
	containers, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	for _, raw := range containers {
		if container, ok := raw.(map[string]any); ok && container["name"] == "manager" {
			return container
		}
	}
	Fail("the Deployment has no manager container")
	return nil
}

// patchDeployment returns an overlay with JSON patch operations on the manager Deployment.
func patchDeployment(operations string) string {
	return `
patches:
- target:
    kind: Deployment
  patch: |-
` + operations
}

// everyOption returns values that set every labels and annotations option to body.
func everyOption(body string) string {
	return strings.NewReplacer("BODY", body).Replace(`manager:
  labels: BODY
  annotations: BODY
  pod:
    labels: BODY
    annotations: BODY
serviceAccount:
  labels: BODY
  annotations: BODY
prometheus:
  labels: BODY
  annotations: BODY
crd:
  labels: BODY
  annotations: BODY
`)
}

// metadataOption is a labels or annotations option and the objects it reaches.
type metadataOption struct {
	path   string
	kind   string
	name   string
	fields []string
}

// metadataOptions are the labels and annotations options of the values.
var metadataOptions = []metadataOption{
	{"manager.labels", kindDeployment, controllerManager, []string{"metadata", "labels"}},
	{"manager.annotations", kindDeployment, controllerManager, []string{"metadata", "annotations"}},
	{"manager.pod.labels", kindDeployment, controllerManager, []string{"spec", "template", "metadata", "labels"}},
	{
		"manager.pod.annotations", kindDeployment, controllerManager,
		[]string{"spec", "template", "metadata", "annotations"},
	},
	{"serviceAccount.labels", kindServiceAccount, controllerManager, []string{"metadata", "labels"}},
	{"serviceAccount.annotations", kindServiceAccount, controllerManager, []string{"metadata", "annotations"}},
	{"prometheus.labels", kindServiceMonitor, "", []string{"metadata", "labels"}},
	{"prometheus.annotations", kindServiceMonitor, "", []string{"metadata", "annotations"}},
	{"crd.labels", kindCRD, "", []string{"metadata", "labels"}},
	{"crd.annotations", kindCRD, "", []string{"metadata", "annotations"}},
}

// reached returns the objects the option sets labels or annotations on.
func (o metadataOption) reached(objects []*unstructured.Unstructured) []*unstructured.Unstructured {
	if o.name != "" {
		return []*unstructured.Unstructured{objectNamed(objects, o.kind, o.name)}
	}
	found := objectsOfKind(objects, o.kind)
	ExpectWithOffset(1, found).NotTo(BeEmpty(), "no %s in the render", o.kind)
	return found
}

// Overlays and edits of the sample project's config/.
const (
	// teamLabelAndAnnotation sets a label and an annotation on every object, its pods included.
	teamLabelAndAnnotation = `
labels:
- pairs:
    crew.testproject.org/team: deck
  includeTemplates: true
commonAnnotations:
  crew.testproject.org/team: deck
`
	// selectorByControlPlaneOnly leaves the name label out of the Deployment selector. The pods keep it.
	selectorByControlPlaneOnly = `    - op: remove
      path: /spec/selector/matchLabels/app.kubernetes.io~1name
`
	// storeWithNodeAffinity is a StatefulSet that runs only on the nodes labeled with the project name.
	storeWithNodeAffinity = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
  namespace: project-v4-with-plugins-system
spec:
  serviceName: sailor-store
  selector:
    matchLabels:
      app: sailor-store
  template:
    metadata:
      labels:
        app: sailor-store
    spec:
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values:
                - project-v4-with-plugins
      containers:
      - name: sailor-store
        image: sailor-store:latest
`
	// workerWithAffinity is a Deployment whose pod spec ends with "affinity:", for a test to add the terms.
	workerWithAffinity = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: sailor-worker
  namespace: project-v4-with-plugins-system
spec:
  selector:
    matchLabels:
      app: sailor-worker
  template:
    metadata:
      labels:
        app: sailor-worker
    spec:
      containers:
      - name: sailor-worker
        image: example.com/sailor-worker:v1
      affinity:`
	// workerNearReleaseInEveryNamespace runs next to the pods of the release captain that kustomize
	// manages, in any namespace.
	workerNearReleaseInEveryNamespace = workerWithAffinity + `
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - topologyKey: kubernetes.io/hostname
            namespaceSelector: {}
            labelSelector:
              matchLabels:
                app.kubernetes.io/instance: captain
                app.kubernetes.io/managed-by: kustomize
`
	// auxMetricsService is a Service of another component whose name also ends in -metrics-service.
	auxMetricsService = `apiVersion: v1
kind: Service
metadata:
  name: project-v4-with-plugins-aux-metrics-service
  labels:
    app.kubernetes.io/name: aux-exporter
    app.kubernetes.io/component: aux
spec:
  ports:
  - port: 9100
  selector:
    app.kubernetes.io/component: aux
`
	// multiLineAnnotations adds a multi-line annotation and another annotation to the ServiceAccount,
	// the manager Deployment, and its pods. VALUE is the YAML text of the value.
	multiLineAnnotations = `
patches:
- target:
    kind: ServiceAccount
  patch: |-
    apiVersion: v1
    kind: ServiceAccount
    metadata:
      name: any
      annotations:
        crew.testproject.org/description: VALUE
        crew.testproject.org/note: deck-crew
- target:
    kind: Deployment
  patch: |-
    apiVersion: apps/v1
    kind: Deployment
    metadata:
      name: any
      annotations:
        crew.testproject.org/description: VALUE
        crew.testproject.org/note: deck-crew
    spec:
      template:
        metadata:
          annotations:
            crew.testproject.org/description: VALUE
            crew.testproject.org/note: deck-crew
`
)

// startDir is the working directory when the suite starts.
var startDir, errStartDir = os.Getwd()

// inTempDir creates a temporary working directory for the spec. After the spec, it restores
// startDir and removes the directory.
func inTempDir(pattern string) string {
	GinkgoHelper()
	Expect(errStartDir).NotTo(HaveOccurred())
	dir, err := os.MkdirTemp("", pattern)
	Expect(err).NotTo(HaveOccurred())
	Expect(os.Chdir(dir)).To(Succeed())
	DeferCleanup(func() {
		Expect(os.Chdir(startDir)).To(Succeed())
		Expect(os.RemoveAll(dir)).To(Succeed())
	})
	return dir
}

var _ = Describe("Labels, annotations and selectors set from the values (rendered)", func() {
	var tmpDir string

	BeforeEach(func() {
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm binary not found on PATH; skipping render-based test")
		}
		tmpDir = inTempDir("helm-metadata-values-test-*")
	})

	// generate runs the plugin on the kustomize output in manifests.
	generate := func(manifests string, force bool) {
		manifestsFile := filepath.Join(tmpDir, "dist", "install.yaml")
		Expect(os.MkdirAll(filepath.Dir(manifestsFile), 0o755)).To(Succeed())
		Expect(os.WriteFile(manifestsFile, []byte(manifests), 0o644)).To(Succeed())

		projectConfig := cfgv3.New()
		Expect(projectConfig.SetProjectName(sampleProject)).To(Succeed())
		Expect(projectConfig.SetDomain("testproject.org")).To(Succeed())
		scaffolder := scaffolds.NewChartScaffolder(projectConfig, force, manifestsFile, "dist")
		scaffolder.InjectFS(machinery.Filesystem{FS: afero.NewBasePathFs(afero.NewOsFs(), tmpDir)})
		Expect(scaffolder.Scaffold()).To(Succeed())
	}

	// templateOutput runs helm template on the generated chart and returns its output and error.
	templateOutput := func(release string, args ...string) (string, error) {
		helmArgs := append([]string{
			"template", release, filepath.Join(tmpDir, "dist", "chart"), "--namespace", "captain-system",
		}, args...)
		out, err := exec.Command("helm", helmArgs...).CombinedOutput()
		return string(out), err
	}

	// templateRelease runs helm template on the generated chart for the given release.
	templateRelease := func(release string, args ...string) string {
		out, err := templateOutput(release, args...)
		Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
		return out
	}

	template := func(args ...string) string {
		return templateRelease(releaseName, args...)
	}

	// render generates the chart from manifests and returns the rendered objects.
	render := func(manifests string, args ...string) []*unstructured.Unstructured {
		generate(manifests, true)
		return decodeStrict(template(args...))
	}

	// valuesFile writes a values file and returns the helm flags for it.
	valuesFile := func(content string) []string {
		path := filepath.Join(tmpDir, "values-under-test.yaml")
		Expect(os.WriteFile(path, []byte(content), 0o644)).To(Succeed())
		return []string{"-f", path}
	}

	// project returns the kustomize output of the sample project with an overlay. prometheus is the
	// edit that enables the ServiceMonitor, or withoutPrometheus.
	project := func(prefix, prometheus, overlay, resources string) string {
		edits := map[string]string{}
		if prometheus != withoutPrometheus {
			edits["#- ../prometheus"] = prometheus
		}
		if prefix != samplePrefix {
			edits["namePrefix: "+samplePrefix] = "namePrefix: " + prefix
		}
		return kustomizeBuild(kustomizeOverlay{prefix: prefix, edits: edits, overlay: overlay, resources: resources})
	}

	// The chart finds the manager container by the annotations from config/, so the values can
	// replace the annotations without changing the container the chart templates.
	DescribeTable("templates the manager container when the Deployment metadata names a default container",
		func(deploymentValue string, args []string, wantDeployment, wantPod string) {
			manifests := project(samplePrefix, withoutPrometheus, patchDeployment(`    - op: add
      path: /metadata/annotations
      value:
        kubectl.kubernetes.io/default-container: `+deploymentValue+"\n"), "")
			args = append(valuesFile(`manager:
  image:
    repository: example.com/captain
    tag: v9
  args: [--zap-devel]
  env:
  - name: EXTRA
    value: "yes"
  resources:
    limits:
      cpu: 900m
`), args...)
			deployment := objectNamed(render(manifests, args...), kindDeployment, controllerManager)

			Expect(stringMapAt(deployment, "metadata", "annotations")).To(
				Equal(map[string]string{defaultContainerKey: wantDeployment}))
			Expect(stringMapAt(deployment, "spec", "template", "metadata", "annotations")).To(
				HaveKeyWithValue(defaultContainerKey, wantPod))
			container := managerContainer(deployment)
			Expect(container).To(HaveKeyWithValue("image", "example.com/captain:v9"))
			Expect(container["args"]).To(ContainElement("--zap-devel"))
			Expect(container["env"]).To(ContainElement(map[string]any{"name": "EXTRA", "value": "yes"}))
			cpu, _, err := unstructured.NestedString(container, "resources", "limits", "cpu")
			Expect(err).NotTo(HaveOccurred())
			Expect(cpu).To(Equal("900m"))
		},
		Entry("the Deployment and the pods both name the container manager", "manager", nil, "manager", "manager"),
		Entry("the Deployment and the pods name manager, and manager.annotations names log-shipper on the Deployment",
			"manager",
			[]string{setFlag, "manager.annotations.kubectl\\.kubernetes\\.io/default-container=log-shipper"},
			"log-shipper", "manager"),
		Entry("the Deployment and the pods name manager, and manager.pod.annotations names log-shipper on the pods",
			"manager",
			[]string{setFlag, "manager.pod.annotations.kubectl\\.kubernetes\\.io/default-container=log-shipper"},
			"manager", "log-shipper"),
		Entry("the Deployment names the container log-shipper and the pods name manager", "log-shipper", nil,
			"log-shipper", "manager"),
	)

	// The project name in an In list follows the chart name, as the name label of the pods does.
	DescribeTable("renders a matchExpressions requirement on the name label that matches the pods",
		func(prefix, operator, values string, args []string, want []any) {
			manifests := project(prefix, withoutPrometheus, patchDeployment(`    - op: add
      path: /spec/selector/matchExpressions
      value:
      - key: app.kubernetes.io/name
        operator: `+operator+`
        values: `+values+"\n"), "")
			deployment := objectNamed(render(manifests, args...), kindDeployment, controllerManager)

			expressions, _, err := unstructured.NestedSlice(deployment.Object, "spec", "selector", "matchExpressions")
			Expect(err).NotTo(HaveOccurred())
			Expect(expressions).To(Equal([]any{map[string]any{
				"key": nameLabelKey, "operator": operator, "values": want,
			}}))
			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
				"the selector does not match the pods %v", pods)
		},
		Entry("NotIn with the namePrefix and no values set: the namePrefix stays",
			"overlay-prefix-", "NotIn", "[overlay-prefix]",
			nil, []any{"overlay-prefix"}),
		Entry("In with the project name and another name, nameOverride set to the other name: "+
			"both values are that name", samplePrefix, "In", "["+sampleProject+", sailor]",
			[]string{setFlag, "nameOverride=sailor"}, []any{"sailor", "sailor"}),
		Entry("In with the project name and another name, nameOverride set to a third name: "+
			"the project name becomes the nameOverride", samplePrefix, "In", "["+sampleProject+", sailor]",
			[]string{setFlag, "nameOverride=" + overrideName}, []any{overrideName, "sailor"}),
		Entry("In with the project name and another name, no values set: both names stay",
			samplePrefix, "In", "["+sampleProject+", sailor]",
			nil, []any{sampleProject, "sailor"}),
		Entry("NotIn with the namePrefix and another name, nameOverride set: both names stay",
			"overlay-prefix-", "NotIn", "[overlay-prefix, sailor]",
			[]string{setFlag, "nameOverride=" + overrideName}, []any{"overlay-prefix", "sailor"}),
		Entry("In with only the project name, nameOverride set: the value is the nameOverride",
			samplePrefix, "In", "["+sampleProject+"]",
			[]string{setFlag, "nameOverride=" + overrideName}, []any{overrideName}),
	)

	DescribeTable("leaves out of the manager pods a Helm label that the Deployment selector excludes",
		func(requirement string, excluded string) {
			manifests := project(samplePrefix, withoutPrometheus, patchDeployment(selectorByControlPlaneOnly+
				`    - op: remove
      path: /spec/template/metadata/labels/app.kubernetes.io~1name
    - op: add
      path: /spec/selector/matchExpressions
      value:
      - `+requirement+"\n"), "")
			deployment := objectNamed(render(manifests), kindDeployment, controllerManager)

			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).NotTo(HaveKey(excluded))
			Expect(pods).To(HaveKey("helm.sh/chart"), "the other Helm labels stay")
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
				"the selector does not match the pods %v", pods)
		},
		Entry("managed-by with DoesNotExist", "{key: app.kubernetes.io/managed-by, operator: DoesNotExist}",
			"app.kubernetes.io/managed-by"),
		Entry("instance with NotIn", "{key: app.kubernetes.io/instance, operator: NotIn, values: [captain]}",
			"app.kubernetes.io/instance"),
	)

	DescribeTable("keeps the suffix of a name in a matchExpressions requirement, as the pod name label does",
		func(args []string, wantName string) {
			const suffix = "-webhook"
			manifests := project(samplePrefix, withoutPrometheus, patchDeployment(selectorByControlPlaneOnly+
				`    - op: replace
      path: /spec/template/metadata/labels/app.kubernetes.io~1name
      value: `+sampleProject+suffix+`
    - op: add
      path: /spec/selector/matchExpressions
      value:
      - key: app.kubernetes.io/name
        operator: In
        values: [`+sampleProject+suffix+"]\n"), "")
			deployment := objectNamed(render(manifests, args...), kindDeployment, controllerManager)

			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).To(HaveKeyWithValue(nameLabelKey, wantName+suffix))
			expressions, _, err := unstructured.NestedSlice(deployment.Object, "spec", "selector", "matchExpressions")
			Expect(err).NotTo(HaveOccurred())
			Expect(expressions).To(Equal([]any{map[string]any{
				"key": nameLabelKey, "operator": "In", "values": []any{wantName + suffix},
			}}))
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
				"the selector does not match the pods %v", pods)
		},
		Entry("no values set: the project name and the suffix", nil, sampleProject),
		Entry("nameOverride set: the nameOverride and the suffix",
			[]string{setFlag, "nameOverride=" + overrideName}, overrideName),
	)

	// The name label keeps the policies off the manager of another project in the namespace.
	DescribeTable("selects only the manager pods with the NetworkPolicies the chart adds",
		func(prefix, operations string, args []string) {
			overlay := ""
			if operations != "" {
				overlay = patchDeployment(operations)
			}
			rendered := render(project(prefix, withoutPrometheus, overlay, ""),
				append([]string{setFlag, enableNetworkPolicy}, args...)...)
			deployment := objectNamed(rendered, kindDeployment, controllerManager)
			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).To(HaveKey(nameLabelKey))
			deploymentSelector := stringMapAt(deployment, "spec", "selector", "matchLabels")
			otherManager := labels.Set{controlPlaneKey: controllerManager}
			// A non-manager pod with the same labels but another control-plane.
			otherComponent := maps.Clone(pods)
			otherComponent[controlPlaneKey] = "another-component"

			policies := objectsOfKind(rendered, "NetworkPolicy")
			Expect(policies).NotTo(BeEmpty())
			for _, policy := range policies {
				Expect(stringMapAt(policy, "spec", "podSelector", "matchLabels")).To(
					HaveKeyWithValue(nameLabelKey, pods[nameLabelKey]), policy.GetName())
				selector := selectorAt(policy, "spec", "podSelector")
				Expect(selector.Matches(labels.Set(pods))).To(BeTrue(),
					"%s does not select the manager pods %v", policy.GetName(), pods)
				Expect(selector.Matches(otherManager)).To(BeFalse(),
					"%s selects the manager of another project", policy.GetName())
				Expect(selector.Matches(labels.Set(otherComponent))).To(BeFalse(),
					"%s selects a pod of this project that is not the manager", policy.GetName())
				// The policies keep each label of the Deployment selector, such as one config/ adds.
				for key := range deploymentSelector {
					changed := maps.Clone(pods)
					changed[key] = "another-value"
					Expect(selector.Matches(labels.Set(changed))).To(BeFalse(),
						"%s does not require the label %s of the Deployment selector", policy.GetName(), key)
				}
			}
		},
		Entry("a Deployment selector with only the control-plane label", samplePrefix, selectorByControlPlaneOnly, nil),
		Entry("a Deployment selector with only the name label", samplePrefix, `    - op: remove
      path: /spec/selector/matchLabels/control-plane
`, nil),
		Entry("a Deployment selector with only the name label, with nameOverride set", samplePrefix, `    - op: remove
      path: /spec/selector/matchLabels/control-plane
`, []string{setFlag, "nameOverride=" + overrideName}),
		Entry("a Deployment selector with only the control-plane label, another namePrefix and nameOverride",
			"deck-", selectorByControlPlaneOnly, []string{setFlag, "nameOverride=" + overrideName}),
		Entry("a namePrefix other than the project name, with nameOverride set", "deck-", "",
			[]string{setFlag, "nameOverride=" + overrideName}),
		Entry("a selector label whose value starts with the namePrefix", samplePrefix, `    - op: add
      path: /spec/selector/matchLabels/name
      value: `+samplePrefix+`manager
    - op: add
      path: /spec/template/metadata/labels/name
      value: `+samplePrefix+`manager
`, nil),
	)

	It("selects the manager pods with the matchExpressions of the Deployment selector", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, patchDeployment(`    - op: add
      path: /spec/selector/matchExpressions
      value:
      - key: tier
        operator: In
        values: [backend]
    - op: add
      path: /spec/template/metadata/labels/tier
      value: backend
`), ""), setFlag, enableNetworkPolicy)
		deployment := objectNamed(rendered, kindDeployment, controllerManager)
		pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
		Expect(pods).To(HaveKeyWithValue("tier", "backend"))
		withoutTier := maps.Clone(pods)
		delete(withoutTier, "tier")

		policies := objectsOfKind(rendered, "NetworkPolicy")
		Expect(policies).NotTo(BeEmpty())
		for _, policy := range policies {
			selector := selectorAt(policy, "spec", "podSelector")
			Expect(selector.Matches(labels.Set(pods))).To(BeTrue(),
				"%s does not select the manager pods %v", policy.GetName(), pods)
			Expect(selector.Matches(labels.Set(withoutTier))).To(BeFalse(),
				"%s selects pods the Deployment selector leaves out", policy.GetName())
		}
	})

	// serviceMonitorSelects checks that the ServiceMonitor selects the metrics Service.
	serviceMonitorSelects := func(rendered []*unstructured.Unstructured) (*unstructured.Unstructured, labels.Selector) {
		service := objectNamed(rendered, kindService, metricsServiceName)
		monitors := objectsOfKind(rendered, kindServiceMonitor)
		ExpectWithOffset(1, monitors).To(HaveLen(1))
		selector := selectorAt(monitors[0], "spec", "selector")
		ExpectWithOffset(1, selector.Matches(labels.Set(service.GetLabels()))).To(BeTrue(),
			"the ServiceMonitor %v does not select the metrics Service %v", selector, service.GetLabels())
		return monitors[0], selector
	}
	addTeamToMetricsService := func(team string) string {
		return `
patches:
- target:
    kind: Service
    name: controller-manager-metrics-service
  patch: |-
    - op: add
      path: /metadata/labels/crew.testproject.org~1team
      value: ` + team + "\n"
	}

	DescribeTable("selects the metrics Service of the manager with the ServiceMonitor the chart adds",
		func(prefix, overlay string, auxFirst bool, args []string) {
			manifests := project(prefix, withoutPrometheus, overlay, "")
			if auxFirst {
				// The other Service comes first in the manifests.
				managerService := strings.Index(manifests, "  name: "+prefix+metricsServiceName+"\n")
				Expect(managerService).To(BeNumerically(">", 0))
				document := strings.LastIndex(manifests[:managerService], "---\n") + len("---\n")
				manifests = manifests[:document] + auxMetricsService + "---\n" + manifests[document:]
			}
			rendered := render(manifests, append(prometheusOn, args...)...)
			monitor, selector := serviceMonitorSelects(rendered)
			Expect(stringMapAt(monitor, "spec", "selector", "matchLabels")).To(
				And(HaveLen(2), HaveKey(nameLabelKey), HaveKey(controlPlaneKey)))
			if auxFirst {
				aux := objectNamed(rendered, kindService, "aux-metrics-service")
				Expect(selector.Matches(labels.Set(aux.GetLabels()))).To(BeFalse(),
					"the ServiceMonitor selects the Service %s", aux.GetName())
			}
		},
		Entry("a metrics Service that also has a team label", samplePrefix, addTeamToMetricsService(deckCrew), false, nil),
		Entry("another Service named *-metrics-service listed before the manager one", samplePrefix, "", true, nil),
		Entry("a namePrefix other than the project name, with nameOverride set", "deck-", "", false,
			[]string{setFlag, "nameOverride=" + overrideName}),
	)

	DescribeTable("applies the values and keeps the selectors for another release name",
		func(release string) {
			generate(project(samplePrefix, withoutPrometheus, "", ""), true)
			rendered := decodeStrict(templateRelease(release, setFlag, enablePrometheus, setFlag, enableNetworkPolicy,
				setStringFlag, "serviceAccount.annotations.crew\\.testproject\\.org/team=7",
				setStringFlag, "manager.pod.annotations.crew\\.testproject\\.org/team=7"))

			Expect(objectNamed(rendered, kindServiceAccount, controllerManager).GetAnnotations()).To(
				HaveKeyWithValue(crewTeamLabel, "7"))
			deployment := objectNamed(rendered, kindDeployment, controllerManager)
			Expect(stringMapAt(deployment, "spec", "template", "metadata", "annotations")).To(
				HaveKeyWithValue(crewTeamLabel, "7"))
			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue())
			policies := objectsOfKind(rendered, "NetworkPolicy")
			Expect(policies).NotTo(BeEmpty())
			for _, policy := range policies {
				Expect(selectorAt(policy, "spec", "podSelector").Matches(labels.Set(pods))).To(BeTrue(),
					"%s does not select the manager pods", policy.GetName())
			}
			serviceMonitorSelects(rendered)
		},
		Entry("a release named like the chart", sampleProject),
		Entry("a release with a short name", "ship"),
	)

	// Among the Services whose name ends in -metrics-service, the chart picks the one that selects the
	// manager pods, wherever it is in the manifests.
	It("selects the metrics Service of the manager among the -metrics-service Services, with another one before it",
		func() {
			manifests := project(samplePrefix, withoutPrometheus, "", "")
			const renamed = "operator-metrics-service"
			Expect(manifests).To(ContainSubstring("  name: " + samplePrefix + metricsServiceName + "\n"))
			manifests = strings.ReplaceAll(manifests, samplePrefix+metricsServiceName, samplePrefix+renamed)
			managerService := strings.Index(manifests, "  name: "+samplePrefix+renamed+"\n")
			document := strings.LastIndex(manifests[:managerService], "---\n") + len("---\n")
			manifests = manifests[:document] + auxMetricsService + "---\n" + manifests[document:]

			rendered := render(manifests, prometheusOn...)
			monitors := objectsOfKind(rendered, kindServiceMonitor)
			Expect(monitors).To(HaveLen(1))
			selector := selectorAt(monitors[0], "spec", "selector")
			Expect(selector.Matches(labels.Set(objectNamed(rendered, kindService, renamed).GetLabels()))).To(BeTrue(),
				"the ServiceMonitor %v does not select the renamed metrics Service", selector)
			Expect(selector.Matches(labels.Set(objectNamed(rendered, kindService, "aux-metrics-service").GetLabels()))).To(
				BeFalse(), "the ServiceMonitor %v selects the other Service", selector)
		})

	// The chart writes the metadata of these pods and claims as config/ has it.
	It("keeps an annotation with a line separator and template text in other pods and claims", func() {
		value := "start\n\u2028end {{ printf \"%s\" .Spec.Name }}"
		store := strings.ReplaceAll(storeWithAnnotations, "VALUE", strconv.Quote(value))
		rendered := render(project(samplePrefix, withoutPrometheus, "", store))
		statefulSet := objectNamed(rendered, "StatefulSet", "sailor-store")
		Expect(stringMapAt(statefulSet, "spec", "template", "metadata", "annotations")).To(
			HaveKeyWithValue("crew.testproject.org/note", value))
		claims, found, err := unstructured.NestedSlice(statefulSet.Object, "spec", "volumeClaimTemplates")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(stringMapAt(&unstructured.Unstructured{Object: claims[0].(map[string]any)}, "metadata", "annotations")).To(
			HaveKeyWithValue("crew.testproject.org/note", value))
	})

	// A node affinity term reads node labels, so nameOverride does not change it.
	It("keeps a name requirement of a volume claim selector as config/ has it", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, "", storeWithClaimSelector),
			setFlag, "nameOverride="+overrideName)
		claims, found, err := unstructured.NestedSlice(objectNamed(rendered, "StatefulSet", "sailor-store").Object,
			"spec", "volumeClaimTemplates")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		expressions, _, err := unstructured.NestedSlice(claims[0].(map[string]any), "spec", "selector", "matchExpressions")
		Expect(err).NotTo(HaveOccurred())
		Expect(expressions).To(Equal([]any{map[string]any{
			"key": nameLabelKey, "operator": "In", "values": []any{sampleProject},
		}}))
	})

	// Kubernetes does not allow changing the volume claim templates of a StatefulSet, so a new chart
	// version must render them the same.
	It("renders the volume claim templates of a StatefulSet the same for every chart version", func() {
		generate(project(samplePrefix, withoutPrometheus, "", storeWithTypedClaim), true)
		claimTemplates := func() []any {
			claims, found, err := unstructured.NestedSlice(
				objectNamed(decodeStrict(template()), "StatefulSet", "sailor-store").Object, "spec", "volumeClaimTemplates")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			return claims
		}
		before := claimTemplates()
		chartFile := filepath.Join(tmpDir, "dist", "chart", "Chart.yaml")
		content, err := os.ReadFile(chartFile)
		Expect(err).NotTo(HaveOccurred())
		updated := strings.Replace(string(content), "version: 0.1.0", "version: 0.2.0", 1)
		Expect(updated).NotTo(Equal(string(content)), "the chart version did not change")
		Expect(os.WriteFile(chartFile, []byte(updated), 0o644)).To(Succeed())

		Expect(claimTemplates()).To(Equal(before))
		Expect(before[0]).To(HaveKeyWithValue("metadata", map[string]any{
			"name": "sailor-claim", "labels": map[string]any{nameLabelKey: sampleProject},
		}))
	})

	It("keeps a name requirement of a node affinity term as config/ has it", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, "", storeWithNodeAffinity),
			setFlag, "nameOverride="+overrideName)
		terms, found, err := unstructured.NestedSlice(objectNamed(rendered, "StatefulSet", "sailor-store").Object,
			"spec", "template", "spec", "affinity", "nodeAffinity",
			"requiredDuringSchedulingIgnoredDuringExecution", "nodeSelectorTerms")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(terms).To(Equal([]any{map[string]any{"matchExpressions": []any{map[string]any{
			"key": nameLabelKey, "operator": "In", "values": []any{sampleProject},
		}}}}))
	})

	// The term follows the chart name whatever labels the pods of its own workload carry.
	It("makes a pod affinity term on the manager pods follow the chart name", func() {
		store := strings.Replace(storeWithNodeAffinity, `        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values:
                - project-v4-with-plugins
`, `        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - topologyKey: kubernetes.io/hostname
            labelSelector:
              matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values:
                - project-v4-with-plugins
`, 1)
		Expect(store).NotTo(Equal(storeWithNodeAffinity))
		rendered := render(project(samplePrefix, withoutPrometheus, "", store), setFlag, "nameOverride="+overrideName)

		terms, found, err := unstructured.NestedSlice(objectNamed(rendered, "StatefulSet", "sailor-store").Object,
			"spec", "template", "spec", "affinity", "podAffinity", "requiredDuringSchedulingIgnoredDuringExecution")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(terms).To(HaveLen(1))
		term, ok := terms[0].(map[string]any)
		Expect(ok).To(BeTrue())
		managerPods := stringMapAt(objectNamed(rendered, kindDeployment, controllerManager),
			"spec", "template", "metadata", "labels")
		Expect(selectorAt(&unstructured.Unstructured{Object: term}, "labelSelector").Matches(
			labels.Set(managerPods))).To(BeTrue(), "the term %v does not select the manager pods %v", term, managerPods)
	})

	// A term with namespaces or a namespaceSelector can select pods of other namespaces, which the chart
	// does not rename, so its selector stays as config/ has it. A term without them selects the pods
	// of the release namespace, whose name label follows the chart name.
	DescribeTable("renders the selector of a pod affinity term by the namespaces it selects",
		func(affinity string, want, wantScope map[string]any) {
			rendered := render(project(samplePrefix, withoutPrometheus, "", workerWithAffinity+affinity),
				setFlag, "nameOverride="+overrideName)

			terms := podAffinityTerms(objectNamed(rendered, kindDeployment, "sailor-worker"))
			Expect(terms).To(HaveLen(1))
			Expect(terms[0]["labelSelector"]).To(Equal(want))
			scope := map[string]any{}
			for _, key := range []string{"namespaces", "namespaceSelector"} {
				if value, found := terms[0][key]; found {
					scope[key] = value
				}
			}
			Expect(scope).To(Equal(wantScope), "the namespaces the term selects")
		},
		Entry("namespaces and a matchExpressions on the project name: the project name stays", `
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - topologyKey: kubernetes.io/hostname
            namespaces: [shared]
            labelSelector:
              matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values: [project-v4-with-plugins]
`, nameRequirementSelector("In", sampleProject), map[string]any{"namespaces": []any{"shared"}}),
		Entry("namespaces and a matchLabels with the project name: the project name stays", `
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                app.kubernetes.io/name: project-v4-with-plugins
            namespaces: [shared]
            topologyKey: kubernetes.io/hostname
`, map[string]any{"matchLabels": map[string]any{nameLabelKey: sampleProject}},
			map[string]any{"namespaces": []any{"shared"}}),
		Entry("a namespaceSelector in a preferred anti-affinity term: the project name stays", `
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 1
            podAffinityTerm:
              topologyKey: kubernetes.io/hostname
              labelSelector:
                matchExpressions:
                - key: app.kubernetes.io/name
                  operator: NotIn
                  values: [project-v4-with-plugins]
              namespaceSelector:
                matchLabels:
                  crew.testproject.org/team: deck
`, nameRequirementSelector("NotIn", sampleProject), map[string]any{
			"namespaceSelector": map[string]any{"matchLabels": map[string]any{crewTeamLabel: deckCrew}},
		}),
		Entry("no namespaces: the name follows nameOverride", `
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - topologyKey: kubernetes.io/hostname
            labelSelector:
              matchExpressions:
              - key: app.kubernetes.io/name
                operator: In
                values: [project-v4-with-plugins]
`, nameRequirementSelector("In", overrideName), map[string]any{}),
	)

	// The selector must not match a Service that only shares the control-plane label.
	It("selects a metrics Service that has no name label by its own labels", func() {
		manifests := project(samplePrefix, withoutPrometheus, `patches:
- target:
    kind: Service
    name: controller-manager-metrics-service
  patch: |-
    - op: remove
      path: /metadata/labels/app.kubernetes.io~1name
    - op: add
      path: /metadata/labels/crew.testproject.org~1team
      value: deck
`, "")
		rendered := render(manifests, prometheusOn...)
		monitor, selector := serviceMonitorSelects(rendered)
		Expect(stringMapAt(monitor, "spec", "selector", "matchLabels")).To(
			HaveKeyWithValue(crewTeamLabel, deckCrew))
		Expect(selector.Matches(labels.Set{controlPlaneKey: controllerManager})).To(BeFalse(),
			"the ServiceMonitor selects a Service that only has the control-plane label")
	})

	It("keeps selecting the metrics Service when its other labels change and the plugin runs again", func() {
		generate(project(samplePrefix, withoutPrometheus, addTeamToMetricsService(deckCrew), ""), false)
		serviceMonitorSelects(decodeStrict(template(prometheusOn...)))

		// Without --force, the plugin keeps the ServiceMonitor and rewrites the Service.
		monitorPath := filepath.Join(tmpDir, "dist", "chart", "templates", "prometheus",
			"controller-manager-metrics-monitor.yaml")
		const marker = "{{- /* kept without --force */}}\n"
		monitorTemplate, err := os.ReadFile(monitorPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(monitorPath, append([]byte(marker), monitorTemplate...), 0o644)).To(Succeed())
		generate(project(samplePrefix, withoutPrometheus, addTeamToMetricsService("engine"), ""), false)
		monitorTemplate, err = os.ReadFile(monitorPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(monitorTemplate)).To(HavePrefix(marker), "the plugin rewrote the ServiceMonitor without --force")
		rendered := decodeStrict(template(prometheusOn...))
		Expect(objectNamed(rendered, kindService, metricsServiceName).GetLabels()).To(
			HaveKeyWithValue(crewTeamLabel, "engine"))
		serviceMonitorSelects(rendered)
	})

	// config/ writes the map as {}, as null, or not at all.
	DescribeTable("renders the manager Deployment labels and annotations config/ leaves empty",
		func(field, form string) {
			manifests := project(samplePrefix, withoutPrometheus, "", "")
			const metadata = "kind: Deployment\nmetadata:\n"
			const configLabels = metadata + `  labels:
    app.kubernetes.io/managed-by: kustomize
    app.kubernetes.io/name: project-v4-with-plugins
    control-plane: controller-manager
`
			Expect(manifests).To(ContainSubstring(configLabels))
			if field == "labels" {
				manifests = strings.Replace(manifests, configLabels, metadata+form, 1)
			} else {
				manifests = strings.Replace(manifests, metadata, metadata+form, 1)
			}

			generate(manifests, true)
			deployment := objectNamed(decodeStrict(template(setFlag, "manager."+field+".team=deck")),
				kindDeployment, controllerManager)
			Expect(stringMapAt(deployment, "metadata", field)).To(HaveKeyWithValue("team", deckCrew))

			deployment = objectNamed(decodeStrict(template()), kindDeployment, controllerManager)
			metadataMap, _, err := unstructured.NestedMap(deployment.Object, "metadata")
			Expect(err).NotTo(HaveOccurred())
			if field == "labels" {
				// The chart adds the Helm labels to every resource.
				Expect(deployment.GetLabels()).To(HaveLen(4), "metadata: %v", metadataMap)
				Expect(deployment.GetLabels()).NotTo(HaveKey("team"))
			} else {
				Expect(metadataMap).NotTo(HaveKey(field), "metadata: %v", metadataMap)
			}
		},
		Entry("config/ sets labels: {}", "labels", "  labels: {}\n"),
		Entry("config/ sets labels: null", "labels", "  labels: null\n"),
		Entry("config/ has no labels key", "labels", ""),
		Entry("config/ sets annotations: {}", "annotations", "  annotations: {}\n"),
		Entry("config/ sets annotations: null", "annotations", "  annotations: null\n"),
		Entry("config/ has no annotations key", "annotations", ""),
	)

	// The value starts a line with a YAML line break, which YAML reads as part of the value.
	DescribeTable("keeps an annotation whose value breaks a line, and the values replace it or add another",
		append([]any{func(valueYAML, value string, option metadataOption) {
			manifests := project(samplePrefix, withoutPrometheus,
				strings.ReplaceAll(multiLineAnnotations, "VALUE", valueYAML), "")
			generate(manifests, true)

			annotations := func(args ...string) map[string]string {
				got := stringMapAt(objectNamed(decodeStrict(template(args...)), option.kind, option.name),
					option.fields...)
				delete(got, defaultContainerKey)
				return got
			}
			Expect(annotations()).To(Equal(map[string]string{
				"crew.testproject.org/description": value, "crew.testproject.org/note": "deck-crew",
			}))
			setDescription := option.path + ".crew\\.testproject\\.org/description=engine-crew"
			Expect(annotations(setStringFlag, setDescription)).To(Equal(map[string]string{
				"crew.testproject.org/description": "engine-crew", "crew.testproject.org/note": "deck-crew",
			}))
			setMotto := option.path + ".crew\\.testproject\\.org/motto=steady"
			Expect(annotations(setStringFlag, setMotto)).To(Equal(map[string]string{
				"crew.testproject.org/description": value, "crew.testproject.org/note": "deck-crew",
				"crew.testproject.org/motto": "steady",
			}))
		}}, multiLineAnnotationEntries()...)...,
	)

	// YAML reads U+2028 and U+2029 as line breaks, and the YAML encoder writes them as they are: the
	// text after one is a line of its own for YAML. decodeStrict fails on a second labels key.
	DescribeTable("keeps a common annotation with a line or paragraph separator on every object, "+
		"with the Helm labels and the annotations after it",
		func(valueYAML, value string) {
			generate(project(samplePrefix, withoutPrometheus, `
commonAnnotations:
  crew.testproject.org/note: `+valueYAML+`
  crew.testproject.org/shift: night
`, ""), true)
			for _, args := range [][]string{nil, {
				setStringFlag, "serviceAccount.annotations.crew\\.testproject\\.org/motto=steady",
				setStringFlag, "manager.annotations.crew\\.testproject\\.org/motto=steady",
			}} {
				rendered := decodeStrict(template(args...))
				Expect(rendered).NotTo(BeEmpty())
				for _, object := range rendered {
					where := object.GetKind() + " " + object.GetName()
					annotations := stringMapAt(object, "metadata", "annotations")
					Expect(annotations).To(HaveKeyWithValue("crew.testproject.org/note", value), where)
					Expect(annotations).To(HaveKeyWithValue("crew.testproject.org/shift", "night"), where)
					objectLabels := stringMapAt(object, "metadata", "labels")
					Expect(objectLabels).NotTo(HaveKey("crew.testproject.org/shift"), where)
					for _, key := range helmLabels {
						Expect(objectLabels).To(HaveKey(key), where)
					}
				}
				if args != nil {
					for _, kind := range []string{kindServiceAccount, kindDeployment} {
						Expect(stringMapAt(objectNamed(rendered, kind, controllerManager), "metadata", "annotations")).
							To(HaveKeyWithValue("crew.testproject.org/motto", "steady"), kind)
					}
				}
			}
		},
		Entry("a final line feed and line separator, which put the next annotation on the same line of the file",
			`"deck crew\n\u2028"`, "deck crew\n\u2028"),
		Entry("a paragraph separator, then a final line feed and line separator",
			`"deck\u2029crew\n\u2028"`, "deck\u2029crew\n\u2028"),
		Entry("a line separator inside one line", `"deck\u2028crew"`, "deck\u2028crew"),
		Entry("a line feed, then a line separator and template text with a quote",
			`"start\n\u2028end {{ printf \"%s\" .Spec.Name }}"`, "start\n\u2028end {{ printf \"%s\" .Spec.Name }}"),
	)

	DescribeTable("renders values with only null entries or empty maps as no values",
		func(prometheus, overlay, body string) {
			generate(project(samplePrefix, prometheus, overlay, ""), true)
			withoutValues := template(prometheusOn...)
			withValues := template(append(prometheusOn, valuesFile(everyOption(body))...)...)

			Expect(blankLineRegex.FindAllString(withValues, -1)).To(BeEmpty(), "a line of spaces in:\n%s", withValues)
			Expect(withValues).To(Equal(withoutValues))
		},
		Entry("the scaffolded project, values with only null entries", withoutPrometheus, "", "{team: null}"),
		Entry("the scaffolded project, values with only empty maps", withoutPrometheus, "", "{}"),
		Entry("config/ sets every labels and annotations block, values with only null entries",
			"- ../prometheus", teamLabelAndAnnotation, "{team: null}"),
		Entry("config/ sets every labels and annotations block, values with only empty maps",
			"- ../prometheus", teamLabelAndAnnotation, "{}"),
	)

	It("renders numbers and booleans from a values file as strings on every option", func() {
		generate(project(samplePrefix, "- ../prometheus", teamLabelAndAnnotation, ""), true)
		rendered := decodeStrict(template(append(prometheusOn, valuesFile(everyOption(
			`{crew.testproject.org/team: 123, ratio: 1.5, "on": true, build: 20261127}`))...)...))

		for _, option := range metadataOptions {
			want := map[string]string{crewTeamLabel: "123", "ratio": "1.5", "on": "true", "build": "20261127"}
			for _, object := range option.reached(rendered) {
				got := stringMapAt(object, option.fields...)
				for key, value := range want {
					Expect(got).To(HaveKeyWithValue(key, value), "%s on %s %s", option.path, object.GetKind(),
						object.GetName())
				}
			}
		}
	})

	It("keeps the value from config/ when the values set a key to null, on every option", func() {
		generate(project(samplePrefix, "- ../prometheus", teamLabelAndAnnotation, ""), true)
		rendered := decodeStrict(template(append(prometheusOn,
			valuesFile(everyOption(`{crew.testproject.org/team: null}`))...)...))

		for _, option := range metadataOptions {
			for _, object := range option.reached(rendered) {
				Expect(stringMapAt(object, option.fields...)).To(HaveKeyWithValue(crewTeamLabel, deckCrew),
					"%s on %s %s", option.path, object.GetKind(), object.GetName())
			}
		}
	})

	DescribeTable("fails the render when manager.pod.labels sets a label that selectors use to find the pods",
		func(overlay, resources, key string) {
			generate(project(samplePrefix, withoutPrometheus, overlay, resources), true)
			out, err := templateOutput(releaseName, setFlag, "manager.pod.labels."+strings.ReplaceAll(key, ".", "\\.")+"=engine")
			Expect(err).To(HaveOccurred())
			Expect(out).To(ContainSubstring(`cannot set "` + key + `" in manager.pod.labels because the chart's ` +
				`selectors use this label to find the manager pods, so the chart sets its value. Remove "` + key +
				`" from manager.pod.labels`))

			_, err = templateOutput(releaseName, setFlag, "manager.pod.labels.crew\\.testproject\\.org/shift=night")
			Expect(err).NotTo(HaveOccurred(), "a pod label no selector uses can be set")
		},
		Entry("a label of the Deployment selector", "", "", "control-plane"),
		Entry("a label only a Service from config/ selects", podLabelOnlyAServiceSelects, serviceByTier,
			"crew.testproject.org/tier"),
		Entry("a label only a PodDisruptionBudget selects", podLabelOnlyAServiceSelects, budgetByTier,
			"crew.testproject.org/tier"),
		Entry("a label only a NetworkPolicy from config/ selects", podLabelOnlyAServiceSelects, policyByTier,
			"crew.testproject.org/tier"),
		Entry("a label only another Deployment selects", podLabelOnlyAServiceSelects, deploymentByTier,
			"crew.testproject.org/tier"),
		Entry("a label only a NetworkPolicy ingress peer selects", podLabelOnlyAServiceSelects, policyPeerByTier,
			"crew.testproject.org/tier"),
		Entry("a label only a pod affinity term of another workload selects", podLabelOnlyAServiceSelects,
			storeNextToTier, "crew.testproject.org/tier"),
		Entry("a label only a topology spread constraint of the manager selects", podLabelAndSpreadByTier, "",
			"crew.testproject.org/tier"),
		Entry("a label only a pod anti-affinity term of the manager selects", podLabelAndAntiAffinityByTier, "",
			"crew.testproject.org/tier"),
		Entry("a label a budget selects with the instance label the chart adds", podLabelOnlyAServiceSelects,
			budgetByReleaseAndTier, "crew.testproject.org/tier"),
		Entry("a Helm label the Deployment selector excludes", patchDeployment(selectorByControlPlaneOnly+managedByExcluded),
			"", "app.kubernetes.io/managed-by"),
		Entry("a Helm label a budget from config/ excludes", "", budgetWithoutManagedBy, "app.kubernetes.io/managed-by"),
		Entry("the control-plane label, which only the NetworkPolicies the chart adds select",
			selectorsWithoutControlPlane, "", "control-plane"),
	)

	// A selector in config/ that only has Helm labels the pods do not have in config/ matches them only
	// once the chart adds those labels, so the chart checks it against the release it renders.
	DescribeTable("fails the render for a selector that finds the pods only by the Helm labels, "+
		"when it matches the release",
		func(resources, release string, wantError bool) {
			generate(project(samplePrefix, withoutPrometheus, "", resources), true)
			// quartermaster is neither the release nor a value that a selector uses.
			out, err := templateOutput(release, setFlag, "manager.pod.labels.app\\.kubernetes\\.io/instance=quartermaster")
			if wantError {
				Expect(err).To(HaveOccurred())
				Expect(out).To(ContainSubstring(`cannot set "` + instanceLabelKey + `" in manager.pod.labels`))
			} else {
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
				Expect(stringMapAt(objectNamed(decodeStrict(out), kindDeployment, controllerManager),
					"spec", "template", "metadata", "labels")).To(HaveKeyWithValue(instanceLabelKey, "quartermaster"))
			}

			_, err = templateOutput(release, setFlag, "manager.pod.labels.crew\\.testproject\\.org/shift=night")
			Expect(err).NotTo(HaveOccurred(), "a pod label no selector uses can be set")
		},
		Entry("a Service that selects the release", serviceByRelease, releaseName, true),
		Entry("a Service that selects another release", serviceByRelease, "first-mate", false),
		Entry("a NetworkPolicy peer that selects the release",
			strings.ReplaceAll(policyPeerByInstance, "PEER", releaseName), releaseName, true),
		Entry("a NetworkPolicy peer that selects the pods of another app",
			strings.ReplaceAll(policyPeerByInstance, "PEER", "my-postgres"), releaseName, false),
		// The check does not compare the value of managed-by, which config/ may set to anything, so
		// a selector of the release with any managed-by requirement counts.
		Entry("a budget that selects the release and the pods that Helm does not manage",
			budgetByReleaseNotHelm, releaseName, true),
		Entry("a budget that selects the release and the pods that kustomize does not manage",
			strings.ReplaceAll(budgetByReleaseAndKustomize, "OPERATOR", "NotIn"), releaseName, true),
		Entry("a budget that selects the release and the pods that kustomize manages",
			strings.ReplaceAll(budgetByReleaseAndKustomize, "OPERATOR", "In"), releaseName, true),
		Entry("a budget that selects another release and the pods that kustomize manages",
			strings.ReplaceAll(budgetByReleaseAndKustomize, "OPERATOR", "In"), "first-mate", false),
		Entry("a pod affinity term in every namespace that selects the release and a managed-by value",
			workerNearReleaseInEveryNamespace, releaseName, true),
		Entry("a pod affinity term in every namespace that selects another release and a managed-by value",
			workerNearReleaseInEveryNamespace, "first-mate", false),
		Entry("a peer that selects the release and pods without a Helm label the pods leave out",
			budgetWithoutManagedBy+"---\n"+strings.ReplaceAll(policyPeerByReleaseAndManagedBy, "OPERATOR", "DoesNotExist"),
			releaseName, true),
		Entry("a peer that selects the release and pods with a Helm label the pods leave out",
			budgetWithoutManagedBy+"---\n"+strings.ReplaceAll(policyPeerByReleaseAndManagedBy, "OPERATOR", "Exists"),
			releaseName, false),
	)

	// The pods do not have the name label in config/, so the chart adds it, and the budget's name,
	// which starts with the project name, follows the chart name as the label does.
	DescribeTable("fails the render for a budget that finds the pods only by the name label the chart adds",
		func(args ...string) {
			generate(project(samplePrefix, withoutPrometheus, selectorsWithoutNameLabel, budgetByProjectName), true)
			out, err := templateOutput(releaseName,
				append(args, setFlag, "manager.pod.labels.app\\.kubernetes\\.io/name=first-mate")...)
			Expect(err).To(HaveOccurred(), "rendered:\n%s", out)
			Expect(out).To(ContainSubstring(`cannot set "` + nameLabelKey + `" in manager.pod.labels`))
		},
		Entry("without nameOverride"),
		Entry("with nameOverride", setFlag, "nameOverride="+overrideName),
	)

	// The chart writes Helm in place of kustomize in the managed-by label of a selector and of the pods.
	It("fails the render for a budget that finds the pods by the name and managed-by labels the chart adds",
		func() {
			generate(project(samplePrefix, withoutPrometheus, selectorsWithoutNameLabel, captainBudgetByManagedBy), true)
			out, err := templateOutput(releaseName, setFlag, "manager.pod.labels.app\\.kubernetes\\.io/name=first-mate")
			Expect(err).To(HaveOccurred(), "rendered:\n%s", out)
			Expect(out).To(ContainSubstring(`cannot set "` + nameLabelKey + `" in manager.pod.labels`))
		})

	// A value from config/ renders as its template code renders it, as Helm rendered it before.
	It("keeps the quote function that a config/ annotation writes in its action", func() {
		generate(project(samplePrefix, withoutPrometheus, patchDeployment(`    - op: add
      path: /metadata/annotations
      value:
        crew.testproject.org/note: '{{ .Values.crew.team | quote }}'
`), ""), true)
		deployment := objectNamed(decodeStrict(template(setFlag, "crew.team=deck")), kindDeployment, controllerManager)

		Expect(stringMapAt(deployment, "metadata", "annotations")).To(
			HaveKeyWithValue("crew.testproject.org/note", `"deck"`))
	})

	// The order stays the same on every render, so a diff of two renders shows only real changes.
	It("renders the keys of each labels and annotations map in key order", func() {
		generate(project(samplePrefix, "- ../prometheus", teamLabelAndAnnotation, ""), true)
		out := template(append(prometheusOn, valuesFile(everyOption(
			`{crew.testproject.org/watch: night, crew.testproject.org/deck: main}`))...)...)

		checked := 0
		decoder := yaml.NewDecoder(strings.NewReader(out))
		for {
			var document yaml.Node
			if err := decoder.Decode(&document); err != nil {
				Expect(err).To(MatchError(io.EOF))
				break
			}
			for _, keys := range metadataMapKeys(&document, false) {
				Expect(slices.IsSorted(keys)).To(BeTrue(), "keys out of order: %v", keys)
				checked++
			}
		}
		Expect(checked).To(BeNumerically(">", 10), "too few labels and annotations maps in the render")
	})

	It("renders manager.pod.annotations when config/ has no pod annotations", func() {
		generate(project(samplePrefix, withoutPrometheus, patchDeployment(`    - op: remove
      path: /spec/template/metadata/annotations
`), ""), true)
		deployment := objectNamed(decodeStrict(template(setFlag, "manager.pod.annotations.team=deck")),
			kindDeployment, controllerManager)
		Expect(stringMapAt(deployment, "spec", "template", "metadata", "annotations")).To(
			Equal(map[string]string{"team": deckCrew}))
	})

	// The chart finds the manager container by the default-container annotation from config/.
	DescribeTable("follows manager.healthProbeBindAddress on the manager container",
		func(overlay, container, address string, args []string, wantPort int64) {
			generate(project(samplePrefix, withoutPrometheus, overlay, ""), true)
			args = append([]string{setStringFlag, "manager.healthProbeBindAddress=" + address}, args...)
			manager := containerNamed(objectNamed(decodeStrict(template(args...)), kindDeployment, controllerManager),
				container)

			Expect(manager["args"]).To(ContainElement("--health-probe-bind-address=" + address))
			ports, _, err := unstructured.NestedSlice(manager, "ports")
			Expect(err).NotTo(HaveOccurred())
			var healthPorts []any
			for _, port := range ports {
				if port.(map[string]any)["name"] == healthPortName {
					healthPorts = append(healthPorts, port.(map[string]any)["containerPort"])
				}
			}
			if wantPort == 0 {
				Expect(healthPorts).To(BeEmpty())
				for _, probe := range managerProbes {
					Expect(manager).NotTo(HaveKey(probe))
				}
				return
			}
			Expect(healthPorts).To(ConsistOf(BeNumerically("==", wantPort)))
			for _, probe := range managerProbes {
				port, _, err := unstructured.NestedFieldNoCopy(manager, probe, "httpGet", "port")
				Expect(err).NotTo(HaveOccurred())
				Expect(port).To(Equal(healthPortName), probe)
			}
		},
		Entry("the scaffolded manager container, another port", "", "manager", ":9090", nil, int64(9090)),
		Entry("the scaffolded manager container, 0 to turn the server off", "", "manager", "0", nil, int64(0)),
		Entry("the scaffolded manager container, the values set the pod default-container to another name",
			"", "manager", ":9090",
			[]string{setFlag, otherPodDefaultContainer}, int64(9090)),
		Entry("a manager container named only by the Deployment annotation, another port",
			operatorContainer, "operator", ":9090",
			nil, int64(9090)),
		Entry("a manager container named only by the Deployment annotation, 0 to turn the server off",
			operatorContainer, "operator", "0",
			nil, int64(0)),
		Entry("a manager container named only by the Deployment annotation, "+
			"the values set the pod default-container to another name",
			operatorContainer, "operator", ":9090",
			[]string{setFlag, otherPodDefaultContainer}, int64(9090)),
	)

	It("keeps a multi-line pod annotation with template text, with and without nameOverride", func() {
		manifests := project(samplePrefix, withoutPrometheus,
			strings.ReplaceAll(multiLineAnnotations, "VALUE", `"watch {{ .Shift }}\nend\n"`), "")
		generate(manifests, true)
		for _, args := range [][]string{nil, {setFlag, "nameOverride=" + overrideName}} {
			deployment := objectNamed(decodeStrict(template(args...)), kindDeployment, controllerManager)
			Expect(stringMapAt(deployment, "spec", "template", "metadata", "annotations")).To(Equal(map[string]string{
				defaultContainerKey: "manager", "crew.testproject.org/description": "watch {{ .Shift }}\nend\n", "crew.testproject.org/note": "deck-crew",
			}), "args %v", args)
		}
	})

	It("keeps a multi-line annotation whose text looks like pod spec fields, and still templates the manager fields",
		func() {
			note := "line one\nspec:\n  affinity: {}\nnodeSelector: {}\ntolerations: []\n"
			manifests := project(samplePrefix, withoutPrometheus,
				strings.ReplaceAll(multiLineAnnotations, "VALUE", strconv.Quote(note)), "")
			deployment := objectNamed(render(manifests, valuesFile("manager:\n"+
				"  nodeSelector:\n    disk: ssd\n"+
				"  tolerations:\n  - key: dedicated\n    operator: Exists\n"+
				"  affinity:\n    podAntiAffinity: {}\n")...), kindDeployment, controllerManager)

			Expect(stringMapAt(deployment, "spec", "template", "metadata", "annotations")).To(Equal(map[string]string{
				defaultContainerKey: "manager", "crew.testproject.org/description": note, "crew.testproject.org/note": "deck-crew",
			}), "the annotation text stays as written")
			Expect(stringMapAt(deployment, "metadata", "annotations")).To(Equal(map[string]string{
				"crew.testproject.org/description": note, "crew.testproject.org/note": "deck-crew",
			}))
			podSpec, _, _ := unstructured.NestedMap(deployment.Object, "spec", "template", "spec")
			Expect(podSpec).To(HaveKeyWithValue("nodeSelector", map[string]any{"disk": "ssd"}))
			Expect(podSpec).To(HaveKeyWithValue("affinity", map[string]any{"podAntiAffinity": map[string]any{}}))
			Expect(podSpec).To(HaveKeyWithValue("tolerations",
				[]any{map[string]any{"key": "dedicated", "operator": "Exists"}}))
		})

	DescribeTable("renders a null map in the values as no values",
		func(values string) {
			generate(project(samplePrefix, "- ../prometheus", teamLabelAndAnnotation, ""), true)
			Expect(template(append(prometheusOn, valuesFile(values)...)...)).To(Equal(template(prometheusOn...)))
		},
		Entry("every labels and annotations option", everyOption("null")),
		Entry("manager.pod set to null", "manager:\n  pod: null\n"),
	)

	It("renders a selector label in manager.pod.labels when the manager is off", func() {
		generate(project(samplePrefix, "- ../prometheus", "", ""), true)
		rendered := decodeStrict(template(append(prometheusOn, setFlag, enableNetworkPolicy,
			setFlag, "manager.enabled=false", setFlag, "manager.pod.labels.control-plane=operator")...))

		Expect(objectsOfKind(rendered, kindDeployment)).To(BeEmpty())
		Expect(rendered).NotTo(BeEmpty())
		for _, object := range rendered {
			for _, key := range helmLabels {
				Expect(object.GetLabels()).To(HaveKey(key), "%s %s", object.GetKind(), object.GetName())
			}
		}
	})

	// The values decode as numbers or booleans when the chart does not quote them.
	DescribeTable("renders the release and chart names as strings, and the selectors still match",
		func(name string) {
			generate(project(samplePrefix, withoutPrometheus, "", ""), true)
			rendered := decodeStrict(templateRelease("123", append(prometheusOn,
				setFlag, enableNetworkPolicy, setStringFlag, "nameOverride="+name)...))

			for _, object := range rendered {
				where := object.GetKind() + " " + object.GetName()
				objectLabels := stringMapAt(object, "metadata", "labels")
				Expect(objectLabels).To(HaveKeyWithValue(instanceLabelKey, "123"), where)
				Expect(objectLabels).To(HaveKeyWithValue(nameLabelKey, name), where)
			}
			deployment := objectNamed(rendered, kindDeployment, controllerManager)
			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).To(HaveKeyWithValue(nameLabelKey, name))
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue())
			policies := objectsOfKind(rendered, "NetworkPolicy")
			Expect(policies).NotTo(BeEmpty())
			for _, policy := range policies {
				Expect(selectorAt(policy, "spec", "podSelector").Matches(labels.Set(pods))).To(BeTrue(),
					"%s does not select the manager pods", policy.GetName())
			}
			serviceMonitorSelects(rendered)
		},
		Entry("a nameOverride that reads as a hexadecimal number", "0x1F"),
		Entry("a nameOverride that reads as a boolean", "true"),
	)

	DescribeTable("renders the CA injection annotation of the CRDs",
		func(args []string, want types.GomegaMatcher) {
			generate(project(samplePrefix, withoutPrometheus, crdWithCAInjection, ""), true)
			rendered := decodeStrict(template(args...))
			if want == nil {
				// The annotation names the serving Certificate that the chart renders.
				certificate := objectNamed(rendered, "Certificate", "serving-cert")
				want = HaveKeyWithValue(certManagerInjectCA, certificate.GetNamespace()+"/"+certificate.GetName())
			}
			crds := objectsOfKind(rendered, kindCRD)
			Expect(crds).NotTo(BeEmpty())
			for _, crd := range crds {
				Expect(stringMapAt(crd, "metadata", "annotations")).To(want, crd.GetName())
			}
		},
		Entry("with cert-manager turned on", nil, nil),
		Entry("with cert-manager turned off", []string{setFlag, certManagerOff}, Not(HaveKey(certManagerInjectCA))),
		Entry("without cert-manager, set in crd.annotations",
			[]string{
				setFlag, certManagerOff,
				setFlag, "crd.annotations.cert-manager\\.io/inject-ca-from=captain-system/captain-ca",
			},
			HaveKeyWithValue(certManagerInjectCA, "captain-system/captain-ca")),
	)

	// withDeploymentAnnotations returns the kustomize output of the sample project with entries,
	// written as they are, as the annotations of the manager Deployment.
	withDeploymentAnnotations := func(entries string) string {
		const deploymentMetadata = "kind: Deployment\nmetadata:\n"
		manifests := project(samplePrefix, withoutPrometheus, "", "")
		Expect(strings.Count(manifests, deploymentMetadata)).To(Equal(1))
		return strings.Replace(manifests, deploymentMetadata, deploymentMetadata+"  annotations:\n"+entries, 1)
	}

	It("renders each config/ annotation value as a string, and leaves out a null one", func() {
		deployment := objectNamed(render(withDeploymentAnnotations(`    crew.testproject.org/empty:
    crew.testproject.org/tilde: ~
    crew.testproject.org/null: null
    crew.testproject.org/decimal: 1.5
    crew.testproject.org/big: 12345678901234567890
    crew.testproject.org/bool: true
    crew.testproject.org/team: deck
`)), kindDeployment, controllerManager)

		Expect(stringMapAt(deployment, "metadata", "annotations")).To(Equal(map[string]string{
			"crew.testproject.org/decimal": "1.5", "crew.testproject.org/big": "12345678901234567890",
			"crew.testproject.org/bool": "true", crewTeamLabel: deckCrew,
		}))
	})

	It("keeps a config/ annotations map whose keys have template text as config/ wrote it", func() {
		deployment := objectNamed(render(withDeploymentAnnotations(`    '{{ .Release.Name }}/team': deck
    '{{ .Spec.Ship }}/deck': engine
    '{{ .Spec.Fleet }}/deck': night
`)), kindDeployment, controllerManager)

		Expect(stringMapAt(deployment, "metadata", "annotations")).To(Equal(map[string]string{
			releaseName + "/team": deckCrew, "{{ .Spec.Ship }}/deck": "engine", "{{ .Spec.Fleet }}/deck": "night",
		}))
	})

	// kustomize writes a value that has an action in quotes, so YAML escapes in it, such as '' for a
	// single quote, and the line breaks of a long value are read as YAML reads them.
	DescribeTable("renders a config/ annotation that has an action as YAML reads its text",
		func(entry, want string) {
			deployment := objectNamed(render(withDeploymentAnnotations(entry)), kindDeployment, controllerManager)

			Expect(stringMapAt(deployment, "metadata", "annotations")).To(
				HaveKeyWithValue("crew.testproject.org/motto", want))
		},
		Entry("an action with a single quote in a single-quoted value",
			"    crew.testproject.org/motto: '{{ .Values.motto | default \"it''s our ship\" }}'\n",
			"it's our ship"),
		Entry("text and an action with a single quote in a single-quoted value",
			"    crew.testproject.org/motto: 'Motto: {{ .Values.motto | default \"it''s our ship\" }}'\n",
			"Motto: it's our ship"),
		Entry("an action with escaped double quotes in a double-quoted value",
			"    crew.testproject.org/motto: \"{{ .Values.motto | default \\\"all hands on deck\\\" }}\"\n",
			"all hands on deck"),
		Entry("a long action that kustomize wraps over two lines",
			"    crew.testproject.org/motto: '{{ .Values.motto | default \"the captain commands the ship and\n"+
				"      its crew\" }}'\n",
			"the captain commands the ship and its crew"),
	)

	It("fails the render when the values set a config/ annotations map whose keys have template text", func() {
		generate(withDeploymentAnnotations("    '{{ .Release.Name }}/crew': deck\n"), true)

		out, err := templateOutput(releaseName, setFlag, "manager.annotations.crew\\.testproject\\.org/note=night shift")
		Expect(err).To(HaveOccurred(), "rendered:\n%s", out)
		Expect(out).To(ContainSubstring("cannot apply manager.annotations because a key of this map in config/ " +
			"has Helm template text"))

		_, err = templateOutput(releaseName)
		Expect(err).NotTo(HaveOccurred(), "the chart renders when the values do not set the map")
	})

	It("merges the values into config/ annotations whose text has the placeholder of an action", func() {
		generate(withDeploymentAnnotations("    crew.testproject.org/doc: see __helm_action_0__ in the docs\n"), true)
		deployment := objectNamed(decodeStrict(template(setFlag, "manager.annotations.crew\\.testproject\\.org/team=deck")),
			kindDeployment, controllerManager)

		Expect(stringMapAt(deployment, "metadata", "annotations")).To(Equal(map[string]string{
			"crew.testproject.org/doc": "see __helm_action_0__ in the docs", crewTeamLabel: deckCrew,
		}))
	})

	DescribeTable("fails the render for a values label or annotation that does not render as the text set",
		func(args []string, wantError string) {
			generate(project(samplePrefix, withoutPrometheus, "", ""), true)
			out, err := templateOutput(releaseName, args...)
			Expect(err).To(HaveOccurred(), out)
			Expect(out).To(ContainSubstring(wantError))
		},
		Entry("a key with dots that --set reads as a map",
			[]string{setFlag, "serviceAccount.annotations.crew.testproject.org/team=deck"},
			`cannot set the label or annotation "crew" to a map or a list`),
		Entry("a map of pod labels from --set-json",
			[]string{"--set-json", `manager.pod.labels={"team":{"name":"deck"}}`},
			`cannot set the label or annotation "team" to a map or a list`),
		Entry("a list of Deployment annotations from --set-json",
			[]string{"--set-json", `manager.annotations={"team":["deck","engine"]}`},
			`cannot set the label or annotation "team" to a map or a list`),
		Entry("a number over 2^53 from --set-json", []string{"--set-json", "crd.labels.big=12345678901234567890"},
			`the label or annotation "big" is a number that does not render as the text you set`),
		Entry("a number with an exponent from --set-json", []string{"--set-json", "serviceAccount.labels.exp=1e21"},
			`the label or annotation "exp" is a number that does not render as the text you set`),
	)

	It("fails the render for a number over 2^53 in a values file", func() {
		generate(project(samplePrefix, withoutPrometheus, "", ""), true)
		out, err := templateOutput(releaseName, valuesFile("serviceAccount:\n  labels:\n    big: 12345678901234567890\n")...)
		Expect(err).To(HaveOccurred(), out)
		Expect(out).To(ContainSubstring(`the label or annotation "big" is a number that does not render as the text you set`))
	})

	It("lets manager.pod.labels set a pod label that only a volume claim selector uses", func() {
		generate(project(samplePrefix, withoutPrometheus, podLabelOnlyAServiceSelects, claimByTier), true)
		deployment := objectNamed(
			decodeStrict(template(setFlag, "manager.pod.labels.crew\\.testproject\\.org/tier=frontend")),
			kindDeployment, controllerManager)

		Expect(stringMapAt(deployment, "spec", "template", "metadata", "labels")).To(
			HaveKeyWithValue("crew.testproject.org/tier", "frontend"))
	})

	DescribeTable("keeps a suffixed name label valid and matching with a long nameOverride",
		func(suffix string, nameLength, wantNameLength int) {
			longName := strings.Repeat("n", nameLength)
			manifests := project(samplePrefix, withoutPrometheus, patchDeployment(selectorByControlPlaneOnly+
				`    - op: replace
      path: /spec/template/metadata/labels/app.kubernetes.io~1name
      value: `+sampleProject+suffix+`
    - op: add
      path: /spec/selector/matchExpressions
      value:
      - key: app.kubernetes.io/name
        operator: In
        values: [`+sampleProject+suffix+"]\n"), "")
			deployment := objectNamed(render(manifests, setFlag, "nameOverride="+longName),
				kindDeployment, controllerManager)

			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).To(HaveKeyWithValue(nameLabelKey, longName[:wantNameLength]+suffix))
			Expect(metav1validation.ValidateLabels(pods, field.NewPath("labels"))).To(BeEmpty())
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
				"the selector does not match the pods %v", pods)
		},
		Entry("a 63-character nameOverride and a hyphen suffix", "-webhook", 63, 55),
		Entry("a suffix with a dot", "-x.y", 60, 59),
		Entry("a suffix with an underscore", "-a_b", 60, 59),
		Entry("a suffix with two hyphens", "--x", 61, 60),
	)

	It("keeps a Service from config/ off pods with a suffixed name label, with a 63-character nameOverride", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, "", helperByName+"---\n"+serviceByName),
			setFlag, "nameOverride="+strings.Repeat("n", 63))
		helperPods := stringMapAt(objectNamed(rendered, kindDeployment, "sailor-helper"),
			"spec", "template", "metadata", "labels")
		managerPods := stringMapAt(objectNamed(rendered, kindDeployment, controllerManager),
			"spec", "template", "metadata", "labels")
		service := labels.SelectorFromSet(
			stringMapAt(objectNamed(rendered, kindService, "sailor-service"), "spec", "selector"))

		Expect(service.Matches(labels.Set(managerPods))).To(BeTrue(), "the Service does not select the manager pods")
		Expect(service.Matches(labels.Set(helperPods))).To(BeFalse(),
			"the Service selects the sailor-helper pods %v", helperPods)
		Expect(metav1validation.ValidateLabels(helperPods, field.NewPath("labels"))).To(BeEmpty())
	})

	DescribeTable("leaves out the instance label of the manager pods only when a NotIn in config/ names the release",
		func(excludedRelease string, wantInstance bool) {
			rendered := render(project(samplePrefix, withoutPrometheus, "",
				strings.ReplaceAll(budgetNotInRelease, "EXCLUDED", excludedRelease)))
			pods := stringMapAt(objectNamed(rendered, kindDeployment, controllerManager),
				"spec", "template", "metadata", "labels")

			if wantInstance {
				Expect(pods).To(HaveKeyWithValue(instanceLabelKey, releaseName))
			} else {
				Expect(pods).NotTo(HaveKey(instanceLabelKey))
			}
			Expect(selectorAt(objectNamed(rendered, "PodDisruptionBudget", "sailor-budget-not-in-release"), "spec", "selector").
				Matches(labels.Set(pods))).To(BeTrue(), "the budget does not match the pods %v", pods)
		},
		Entry("a NotIn that names the release", releaseName, false),
		Entry("a NotIn that names another release", "first-mate", true),
	)

	It("leaves out of the manager pods a Helm label that a budget from config/ excludes", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, "", budgetWithoutManagedBy))
		pods := stringMapAt(objectNamed(rendered, kindDeployment, controllerManager),
			"spec", "template", "metadata", "labels")

		Expect(pods).NotTo(HaveKey("app.kubernetes.io/managed-by"))
		Expect(pods).To(HaveKey(chartLabelKey), "the other Helm labels stay")
		budget := objectNamed(rendered, "PodDisruptionBudget", "sailor-budget-without-managed-by")
		Expect(selectorAt(budget, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
			"the budget does not match the pods %v", pods)
	})

	DescribeTable("keeps a NetworkPolicy from config/ that leaves out the manager by name off the manager pods",
		func(args []string) {
			rendered := render(project(samplePrefix, withoutPrometheus, "", policyNotManager), args...)
			pods := stringMapAt(objectNamed(rendered, kindDeployment, controllerManager),
				"spec", "template", "metadata", "labels")

			Expect(selectorAt(objectNamed(rendered, "NetworkPolicy", "sailor-policy-not-manager"), "spec", "podSelector").
				Matches(labels.Set(pods))).To(BeFalse(), "the policy selects the manager pods %v", pods)
		},
		Entry("no values set", nil),
		Entry("nameOverride set", []string{setFlag, "nameOverride=" + overrideName}),
	)

	It("merges the serviceAccount values into the ServiceAccount that the manager runs as in config/", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, patchDeployment(`    - op: replace
      path: /spec/template/spec/serviceAccountName
      value: sailor
`), sailorServiceAccount),
			setFlag, "serviceAccount.labels.crew\\.testproject\\.org/team=deck",
			setFlag, "serviceAccount.annotations.crew\\.testproject\\.org/note=Maintained by the deck crew")

		sailor := objectNamed(rendered, kindServiceAccount, "sailor")
		manager := objectNamed(rendered, kindDeployment, controllerManager)
		serviceAccountName, _, err := unstructured.NestedString(manager.Object,
			"spec", "template", "spec", "serviceAccountName")
		Expect(err).NotTo(HaveOccurred())
		Expect(serviceAccountName).To(Equal(sailor.GetName()), "the manager does not run as the ServiceAccount checked")
		Expect(sailor.GetLabels()).To(HaveKeyWithValue(crewTeamLabel, deckCrew))
		Expect(sailor.GetAnnotations()).To(HaveKeyWithValue("crew.testproject.org/note", "Maintained by the deck crew"))
	})

	It("adds the Helm labels to the job and pod templates of a CronJob from config/", func() {
		rendered := render(project(samplePrefix, withoutPrometheus, "", cleanupCronJob),
			setFlag, "nameOverride="+overrideName)
		cronJob := objectNamed(rendered, "CronJob", "deck-cleanup")

		for _, fields := range [][]string{
			{"spec", "jobTemplate", "metadata", "labels"},
			{"spec", "jobTemplate", "spec", "template", "metadata", "labels"},
		} {
			got := stringMapAt(cronJob, fields...)
			Expect(got).To(HaveKeyWithValue(nameLabelKey, overrideName), "%v", fields)
			Expect(got).To(HaveKeyWithValue(instanceLabelKey, releaseName), "%v", fields)
			Expect(got).To(HaveKeyWithValue("crew.testproject.org/job", "deck-cleanup"), "%v", fields)
		}
	})

	It("restores templates/_labels.tpl when the plugin runs again without --force", func() {
		manifests := project(samplePrefix, withoutPrometheus, "", "")
		generate(manifests, false)
		labelsHelpers := filepath.Join(tmpDir, "dist", "chart", "templates", "_labels.tpl")
		original, err := os.ReadFile(labelsHelpers)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(labelsHelpers, []byte("{{/* edited by hand */}}\n"), 0o644)).To(Succeed())

		generate(manifests, false)

		Expect(os.ReadFile(labelsHelpers)).To(Equal(original))
		Expect(decodeStrict(template())).NotTo(BeEmpty())
	})

	// Kubernetes does not allow a plus sign in a label value, and Helm writes it as an underscore.
	It("renders a chart version with build metadata in helm.sh/chart with an underscore", func() {
		generate(project(samplePrefix, withoutPrometheus, "", ""), true)
		chartFile := filepath.Join(tmpDir, "dist", "chart", "Chart.yaml")
		content, err := os.ReadFile(chartFile)
		Expect(err).NotTo(HaveOccurred())
		updated := strings.Replace(string(content), "version: 0.1.0", "version: 0.1.0+build.1", 1)
		Expect(updated).NotTo(Equal(string(content)), "the chart version did not change")
		Expect(os.WriteFile(chartFile, []byte(updated), 0o644)).To(Succeed())

		objects := decodeStrict(template())
		Expect(objects).NotTo(BeEmpty())
		for _, object := range objects {
			Expect(object.GetLabels()).To(HaveKeyWithValue(chartLabelKey, sampleProject+"-0.1.0_build.1"),
				"%s %s", object.GetKind(), object.GetName())
		}
	})

	// A label value ends with a letter or a digit, so the API server accepts it.
	DescribeTable("renders a long chart version in helm.sh/chart without the separator where it is cut",
		func(separator string) {
			generate(project(samplePrefix, withoutPrometheus, "", ""), true)
			prefix := sampleProject + "-0.1.0-"
			// The separator is the 63rd character, where the label value is cut.
			version := "0.1.0-" + strings.Repeat("a", 62-len(prefix)) + separator + "b"
			chartFile := filepath.Join(tmpDir, "dist", "chart", "Chart.yaml")
			content, err := os.ReadFile(chartFile)
			Expect(err).NotTo(HaveOccurred())
			updated := strings.Replace(string(content), "version: 0.1.0", "version: "+version, 1)
			Expect(updated).NotTo(Equal(string(content)), "the chart version did not change")
			Expect(os.WriteFile(chartFile, []byte(updated), 0o644)).To(Succeed())

			want := prefix + strings.Repeat("a", 62-len(prefix))
			objects := decodeStrict(template())
			Expect(objects).NotTo(BeEmpty())
			for _, object := range objects {
				Expect(object.GetLabels()).To(HaveKeyWithValue(chartLabelKey, want),
					"%s %s", object.GetKind(), object.GetName())
			}
		},
		Entry("a dot of a pre-release version", "."),
		Entry("a plus of build metadata, which the chart writes as an underscore", "+"),
		Entry("a hyphen of a pre-release version", "-"),
	)

	It("lets manager.labels and manager.pod.labels replace the Helm labels that no selector uses", func() {
		helmValues := map[string]string{
			instanceLabelKey:               "first-mate",
			chartLabelKey:                  "fleet-0.2.0",
			"app.kubernetes.io/managed-by": "argocd",
		}
		var args []string
		for key, value := range helmValues {
			escaped := strings.ReplaceAll(key, ".", "\\.")
			args = append(args, setFlag, "manager.pod.labels."+escaped+"="+value,
				setFlag, "manager.labels."+escaped+"="+value)
		}
		deployment := objectNamed(render(project(samplePrefix, withoutPrometheus, "", ""), args...),
			kindDeployment, controllerManager)

		pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
		for key, value := range helmValues {
			Expect(pods).To(HaveKeyWithValue(key, value))
			Expect(deployment.GetLabels()).To(HaveKeyWithValue(key, value))
		}
		Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue())
	})

	// A selector renders a config/ action that returns null as an empty string, so the labels of the
	// pods it selects must render that action as an empty string too. The values set crew.team, so
	// crew.shift is a key that is not set rather than a field of a missing map.
	DescribeTable("keeps the selectors matching the manager pods for a config/ selector label set by an action",
		func(labelKey, want string, args ...string) {
			manifests := project(samplePrefix, withoutPrometheus, `
labels:
- pairs:
    `+labelKey+`: '{{ .Values.crew.shift }}'
  includeSelectors: true
  includeTemplates: true
`, "")
			rendered := render(manifests,
				append([]string{setFlag, enableNetworkPolicy, setFlag, "crew.team=" + deckCrew}, args...)...)

			deployment := objectNamed(rendered, kindDeployment, controllerManager)
			pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
			Expect(pods).To(HaveKeyWithValue(labelKey, want))
			Expect(stringMapAt(deployment, "spec", "selector", "matchLabels")).To(HaveKeyWithValue(labelKey, want))
			Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
				"the Deployment selector does not match its pod labels %v", pods)
			services := objectsOfKind(rendered, kindService)
			Expect(services).NotTo(BeEmpty())
			for _, service := range services {
				Expect(stringMapAt(service, "spec", "selector")).To(HaveKeyWithValue(labelKey, want),
					"Service %s", service.GetName())
				Expect(labels.SelectorFromSet(stringMapAt(service, "spec", "selector")).Matches(labels.Set(pods))).To(
					BeTrue(), "Service %s does not select the manager pods %v", service.GetName(), pods)
			}
			policies := objectsOfKind(rendered, "NetworkPolicy")
			Expect(policies).NotTo(BeEmpty())
			for _, policy := range policies {
				Expect(stringMapAt(policy, "spec", "podSelector", "matchLabels")).To(HaveKeyWithValue(labelKey, want),
					"NetworkPolicy %s", policy.GetName())
				Expect(selectorAt(policy, "spec", "podSelector").Matches(labels.Set(pods))).To(BeTrue(),
					"NetworkPolicy %s does not select the manager pods %v", policy.GetName(), pods)
			}
		},
		Entry("a label of the project with no value set", shiftLabelKey, ""),
		Entry("a label of the project with a value set", shiftLabelKey, "night", setFlag, "crew.shift=night"),
		Entry("the instance label with no value set", instanceLabelKey, ""),
		Entry("the instance label with a value set", instanceLabelKey, "night", setFlag, "crew.shift=night"),
	)

	// An operator author may change the managed-by label of config/ or remove it. The chart does not
	// depend on its value.
	DescribeTable("renders a chart whose selectors match the manager pods, whatever managed-by config/ has",
		func(overlay string, selectorUsesManagedBy bool) {
			manifests := project(samplePrefix, withoutPrometheus, overlay, "")
			for _, args := range [][]string{nil, {setFlag, "nameOverride=" + overrideName}} {
				rendered := render(manifests, append([]string{setFlag, enableNetworkPolicy}, args...)...)
				deployment := objectNamed(rendered, kindDeployment, controllerManager)
				pods := stringMapAt(deployment, "spec", "template", "metadata", "labels")
				Expect(selectorAt(deployment, "spec", "selector").Matches(labels.Set(pods))).To(BeTrue(),
					"the Deployment selector does not match its pod labels %v", pods)
				services := objectsOfKind(rendered, kindService)
				Expect(services).NotTo(BeEmpty())
				for _, service := range services {
					Expect(stringMapAt(service, "spec", "selector")).NotTo(BeEmpty(), "Service %s has no selector", service.GetName())
					Expect(labels.SelectorFromSet(stringMapAt(service, "spec", "selector")).Matches(labels.Set(pods))).To(
						BeTrue(), "Service %s does not select the manager pods %v", service.GetName(), pods)
				}
			}

			out, err := templateOutput(releaseName, setFlag,
				"manager.pod.labels.app\\.kubernetes\\.io/managed-by=fleet-ops")
			if selectorUsesManagedBy {
				Expect(err).To(HaveOccurred(), "rendered:\n%s", out)
				Expect(out).To(ContainSubstring(`cannot set "app.kubernetes.io/managed-by" in manager.pod.labels`))
			} else {
				Expect(err).NotTo(HaveOccurred(), "helm template failed: %s", out)
			}
		},
		Entry("a managed-by value of the operator author on every object and selector", `
labels:
- pairs:
    app.kubernetes.io/managed-by: deck-crew
  includeSelectors: true
  includeTemplates: true
`, true),
		Entry("no managed-by label", `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: remove
      path: /metadata/labels/app.kubernetes.io~1managed-by
- target:
    kind: Service
  patch: |-
    - op: remove
      path: /metadata/labels/app.kubernetes.io~1managed-by
`, false),
	)

	It("applies the manager values to the container that only the Deployment annotation names, after a sidecar",
		func() {
			generate(project(samplePrefix, withoutPrometheus, operatorContainer+`    - op: add
      path: /spec/template/spec/containers/0
      value:
        name: log-shipper
        image: example.com/log-shipper:v1
`, ""), true)
			deployment := objectNamed(decodeStrict(template(valuesFile(`manager:
  image:
    repository: example.com/captain
    tag: v2
  args: [--zap-devel]
`)...)), kindDeployment, controllerManager)

			operator := containerNamed(deployment, "operator")
			Expect(operator).To(HaveKeyWithValue("image", "example.com/captain:v2"))
			Expect(operator["args"]).To(ContainElement("--zap-devel"))
			sidecar := containerNamed(deployment, "log-shipper")
			Expect(sidecar).To(HaveKeyWithValue("image", "example.com/log-shipper:v1"))
			Expect(sidecar).NotTo(HaveKey("args"))
		})

	// kustomize quotes a container name that YAML would read as a number or a boolean, such as
	// name: "123", so the chart must compare the decoded name with the annotation.
	DescribeTable("applies the manager values to a manager container whose name YAML reads as a number or a boolean",
		func(overlay, container string) {
			generate(project(samplePrefix, withoutPrometheus, overlay, ""), true)
			deployment := objectNamed(decodeStrict(template(valuesFile(`manager:
  image:
    repository: example.com/captain
    tag: v2
  args: [--zap-devel]
  resources:
    limits:
      memory: 256Mi
`)...)), kindDeployment, controllerManager)

			manager := containerNamed(deployment, container)
			Expect(manager).To(HaveKeyWithValue("image", "example.com/captain:v2"))
			Expect(manager["args"]).To(ContainElement("--zap-devel"))
			memory, _, err := unstructured.NestedString(manager, "resources", "limits", "memory")
			Expect(err).NotTo(HaveOccurred())
			Expect(memory).To(Equal("256Mi"))
		},
		Entry("123, named by the pod template annotation", renamedManagerContainer("123", false), "123"),
		Entry("123, named by the Deployment annotation", renamedManagerContainer("123", true), "123"),
		Entry("yes, named by the pod template annotation", renamedManagerContainer("yes", false), "yes"),
		Entry("yes, named by the Deployment annotation", renamedManagerContainer("yes", true), "yes"),
		Entry("true, named by the pod template annotation", renamedManagerContainer("true", false), "true"),
		Entry("true, named by the Deployment annotation", renamedManagerContainer("true", true), "true"),
	)
})

// renamedManagerContainer returns an overlay that renames the manager container to name and names
// it in the default-container annotation of the pod template, or only in the one of the Deployment.
func renamedManagerContainer(name string, onDeployment bool) string {
	rename := `    - op: replace
      path: /spec/template/spec/containers/0/name
      value: "` + name + `"
`
	if !onDeployment {
		return patchDeployment(rename + `    - op: replace
      path: /spec/template/metadata/annotations/kubectl.kubernetes.io~1default-container
      value: "` + name + `"
`)
	}
	return patchDeployment(rename + `    - op: remove
      path: /spec/template/metadata/annotations
    - op: add
      path: /metadata/annotations
      value:
        kubectl.kubernetes.io/default-container: "` + name + `"
`)
}

const (
	instanceLabelKey = "app.kubernetes.io/instance"
	chartLabelKey    = "helm.sh/chart"
	shiftLabelKey    = "crew.testproject.org/shift"
	kindService      = "Service"
	setStringFlag    = "--set-string"
	// enablePrometheus and enableNetworkPolicy turn on the ServiceMonitor and the NetworkPolicies.
	enablePrometheus    = "prometheus.enabled=true"
	enableNetworkPolicy = "networkPolicy.enabled=true"
)

// prometheusOn turns on the ServiceMonitor.
var prometheusOn = []string{setFlag, enablePrometheus}

// multiLineAnnotationEntries crosses each multi-line value with each annotations option that
// reaches the ServiceAccount or the manager Deployment.
func multiLineAnnotationEntries() []any {
	values := []struct{ name, yaml, value string }{
		{"a line feed", `"start\n end"`, "start\n end"},
		{"a final line feed", `"start\nend\n"`, "start\nend\n"},
		{"blank lines at the end", `"start\n\n\n"`, "start\n\n\n"},
		{"text that looks like the start of a block", `"note: |\nfirst\nsecond"`, "note: |\nfirst\nsecond"},
		// YAML reads U+2028 and U+2029 as line breaks, and the YAML encoder writes them as they are.
		{"a line feed, then a line separator and an indented word", `"start\n\u2028 end"`, "start\n\u2028 end"},
		{"a line feed, then a line separator and a final space", `"start\n\u2028end "`, "start\n\u2028end "},
		{"a line separator inside one line", `"deck\u2028crew"`, "deck\u2028crew"},
		{"a paragraph separator inside one line", `"deck\u2029crew"`, "deck\u2029crew"},
		{
			"a line feed, then a line separator and template text with a quote",
			`"start\n\u2028end {{ printf \"%s\" .Spec.Name }}"`, "start\n\u2028end {{ printf \"%s\" .Spec.Name }}",
		},
	}
	var entries []any
	for _, value := range values {
		for _, option := range metadataOptions {
			if strings.HasSuffix(option.path, ".annotations") && option.name != "" {
				entries = append(entries, Entry(value.name+", "+option.path, value.yaml, value.value, option))
			}
		}
	}
	return entries
}

const (
	healthPortName = "health"
	certManagerOff = "certManager.enabled=false"
	// otherPodDefaultContainer replaces the default-container annotation of the manager pods.
	otherPodDefaultContainer = "manager.pod.annotations.kubectl\\.kubernetes\\.io/default-container=log-shipper"
)

// managerProbes are the probes of the manager container.
var managerProbes = []string{"livenessProbe", "readinessProbe"}

const (
	// budgetByTier, policyByTier and deploymentByTier select the pods by a label of the manager pods
	// that the manager Deployment does not select by.
	budgetByTier = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget
spec:
  minAvailable: 1
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
`
	// claimByTier claims a volume labeled crew.testproject.org/tier: backend. It selects volumes, not pods.
	claimByTier = `apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: sailor-claim
spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 1Gi
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
`
	// helperByName is a Deployment whose pods have the project name with the suffix -helper.
	helperByName = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: sailor-helper
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: project-v4-with-plugins-helper
  template:
    metadata:
      labels:
        app.kubernetes.io/name: project-v4-with-plugins-helper
    spec:
      containers:
      - name: sailor-helper
        image: busybox
`
	// serviceByName selects the pods with the project name, which only the manager pods have.
	serviceByName = `apiVersion: v1
kind: Service
metadata:
  name: sailor-service
spec:
  selector:
    app.kubernetes.io/name: project-v4-with-plugins
  ports:
  - port: 80
`
	// serviceByRelease selects the pods of the release named captain, by the instance label only.
	serviceByRelease = `apiVersion: v1
kind: Service
metadata:
  name: sailor-service-by-release
spec:
  selector:
    app.kubernetes.io/instance: captain
  ports:
  - port: 80
`
	// policyPeerByInstance lets in the pods whose instance label is PEER.
	policyPeerByInstance = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sailor-policy-from-instance
spec:
  podSelector:
    matchLabels:
      crew.testproject.org/app: database
  ingress:
  - from:
    - podSelector:
        matchLabels:
          app.kubernetes.io/instance: PEER
  policyTypes: [Ingress]
`
	// podLabelAndSpreadByTier labels the manager pods crew.testproject.org/tier: backend and spreads them by that label.
	podLabelAndSpreadByTier = podLabelOnlyAServiceSelects + `- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /spec/template/spec/topologySpreadConstraints
      value:
      - maxSkew: 1
        topologyKey: kubernetes.io/hostname
        whenUnsatisfiable: ScheduleAnyway
        labelSelector:
          matchLabels:
            crew.testproject.org/tier: backend
`
	// captainBudgetByManagedBy selects the pods with the project name that kustomize manages.
	captainBudgetByManagedBy = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: captain-budget
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: project-v4-with-plugins
      app.kubernetes.io/managed-by: kustomize
`
	// podLabelAndAntiAffinityByTier labels the manager pods crew.testproject.org/tier: backend and keeps them apart
	// by that label.
	podLabelAndAntiAffinityByTier = podLabelOnlyAServiceSelects + `- target:
    kind: Deployment
  patch: |-
    - op: add
      path: /spec/template/spec/affinity
      value:
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 1
            podAffinityTerm:
              topologyKey: kubernetes.io/hostname
              labelSelector:
                matchLabels:
                  crew.testproject.org/tier: backend
`
	// sailorServiceAccount is the ServiceAccount of the sailor component of the project.
	sailorServiceAccount = `apiVersion: v1
kind: ServiceAccount
metadata:
  name: sailor
  namespace: project-v4-with-plugins-system
`
	// cleanupCronJob is a CronJob whose job and pod templates have the name label.
	cleanupCronJob = `apiVersion: batch/v1
kind: CronJob
metadata:
  name: deck-cleanup
  namespace: project-v4-with-plugins-system
spec:
  schedule: "0 * * * *"
  jobTemplate:
    metadata:
      labels:
        app.kubernetes.io/name: project-v4-with-plugins
        crew.testproject.org/job: deck-cleanup
    spec:
      template:
        metadata:
          labels:
            app.kubernetes.io/name: project-v4-with-plugins
            crew.testproject.org/job: deck-cleanup
        spec:
          restartPolicy: OnFailure
          containers:
          - name: deck-cleanup
            image: example.com/deck-cleanup:v1
`
	// selectorsWithoutNameLabel removes the name label from the manager pods and from the selectors
	// of the Deployment and the Services, so only the chart adds it to the pods.
	selectorsWithoutNameLabel = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: remove
      path: /spec/selector/matchLabels/app.kubernetes.io~1name
    - op: remove
      path: /spec/template/metadata/labels/app.kubernetes.io~1name
- target:
    kind: Service
  patch: |-
    - op: remove
      path: /spec/selector/app.kubernetes.io~1name
`
	// budgetByProjectName selects the pods whose name label is the project name.
	budgetByProjectName = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-by-name
spec:
  minAvailable: 1
  selector:
    matchExpressions:
    - {key: app.kubernetes.io/name, operator: In, values: [project-v4-with-plugins]}
`
	// selectorsWithoutControlPlane removes the control-plane label from the Deployment selector and
	// the Service selectors, so no selector in config/ uses it.
	selectorsWithoutControlPlane = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: remove
      path: /spec/selector/matchLabels/control-plane
- target:
    kind: Service
  patch: |-
    - op: remove
      path: /spec/selector/control-plane
`
	// policyPeerByReleaseAndManagedBy lets in the pods of the release named captain whose
	// app.kubernetes.io/managed-by label matches OPERATOR, Exists or DoesNotExist.
	policyPeerByReleaseAndManagedBy = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sailor-policy-from-release
spec:
  podSelector:
    matchLabels:
      crew.testproject.org/app: database
  ingress:
  - from:
    - podSelector:
        matchLabels:
          app.kubernetes.io/instance: captain
        matchExpressions:
        - {key: app.kubernetes.io/managed-by, operator: OPERATOR}
  policyTypes: [Ingress]
`
	// budgetByReleaseNotHelm selects the pods of the release named captain that Helm does not manage.
	budgetByReleaseNotHelm = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-not-helm
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: NotIn, values: [Helm]}
`
	// budgetByReleaseAndKustomize selects the pods of the release captain by the managed-by kustomize
	// with OPERATOR.
	budgetByReleaseAndKustomize = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-kustomize
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: OPERATOR, values: [kustomize]}
`
	// budgetNotInRelease selects the manager pods that are not of the release EXCLUDED.
	budgetNotInRelease = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-not-in-release
spec:
  minAvailable: 1
  selector:
    matchLabels:
      control-plane: controller-manager
    matchExpressions:
    - {key: app.kubernetes.io/instance, operator: NotIn, values: [EXCLUDED]}
`
	// budgetWithoutManagedBy selects the manager pods that do not have the managed-by label.
	budgetWithoutManagedBy = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-without-managed-by
spec:
  minAvailable: 1
  selector:
    matchLabels:
      control-plane: controller-manager
    matchExpressions:
    - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`
	// policyNotManager selects every pod but the manager pods, by their name label.
	policyNotManager = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sailor-policy-not-manager
spec:
  podSelector:
    matchExpressions:
    - key: app.kubernetes.io/name
      operator: NotIn
      values: [project-v4-with-plugins]
  policyTypes: [Ingress]
`
	// budgetByReleaseAndTier needs the instance label, which the chart adds to the pods at install.
	budgetByReleaseAndTier = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: sailor-budget-by-release
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: captain
      crew.testproject.org/tier: backend
`
	// storeNextToTier runs only on the nodes that have the pods with crew.testproject.org/tier: backend.
	storeNextToTier = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
spec:
  serviceName: sailor-store
  selector:
    matchLabels:
      app: sailor-store
  template:
    metadata:
      labels:
        app: sailor-store
    spec:
      affinity:
        podAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                crew.testproject.org/tier: backend
            topologyKey: kubernetes.io/hostname
      containers:
      - name: sailor-store
        image: sailor-store:latest
`
	// storeWithAnnotations has the annotation VALUE on its pods and its volume claims.
	storeWithAnnotations = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
spec:
  serviceName: sailor-store
  selector:
    matchLabels:
      app: sailor-store
  template:
    metadata:
      annotations:
        crew.testproject.org/note: VALUE
      labels:
        app: sailor-store
    spec:
      containers:
      - name: sailor-store
        image: sailor-store:latest
  volumeClaimTemplates:
  - metadata:
      name: sailor-claim
      annotations:
        crew.testproject.org/note: VALUE
    spec:
      accessModes: [ReadWriteOnce]
      resources:
        requests:
          storage: 1Gi
`
	// storeWithClaimSelector claims a volume labeled with the project name.
	storeWithClaimSelector = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
spec:
  serviceName: sailor-store
  selector:
    matchLabels:
      app: sailor-store
  template:
    metadata:
      labels:
        app: sailor-store
    spec:
      containers:
      - name: sailor-store
        image: sailor-store:latest
  volumeClaimTemplates:
  - metadata:
      name: sailor-claim
    spec:
      accessModes: [ReadWriteOnce]
      resources:
        requests:
          storage: 1Gi
      selector:
        matchExpressions:
        - key: app.kubernetes.io/name
          operator: In
          values:
          - project-v4-with-plugins
`
	// storeWithTypedClaim is a StatefulSet whose volume claim template writes its apiVersion and kind,
	// so metadata is not the first key of the list item.
	storeWithTypedClaim = `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: sailor-store
spec:
  serviceName: sailor-store
  selector:
    matchLabels:
      app: sailor-store
  template:
    metadata:
      labels:
        app: sailor-store
    spec:
      containers:
      - name: sailor-store
        image: sailor-store:latest
  volumeClaimTemplates:
  - apiVersion: v1
    kind: PersistentVolumeClaim
    metadata:
      name: sailor-claim
      labels:
        app.kubernetes.io/name: project-v4-with-plugins
    spec:
      accessModes: [ReadWriteOnce]
      resources:
        requests:
          storage: 1Gi
`
	// policyPeerByTier allows ingress to a database from the pods with crew.testproject.org/tier: backend.
	policyPeerByTier = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: database-from-tier
spec:
  podSelector:
    matchLabels:
      app: database
  ingress:
  - from:
    - podSelector:
        matchLabels:
          crew.testproject.org/tier: backend
  policyTypes: [Ingress]
`
	// managedByExcluded makes the Deployment selector exclude the managed-by label, and leaves the
	// name label out of the pods.
	managedByExcluded = `    - op: remove
      path: /spec/template/metadata/labels/app.kubernetes.io~1name
    - op: add
      path: /spec/selector/matchExpressions
      value:
      - {key: app.kubernetes.io/managed-by, operator: DoesNotExist}
`
	policyByTier = `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sailor-policy
spec:
  podSelector:
    matchLabels:
      crew.testproject.org/tier: backend
  policyTypes: [Ingress]
`
	deploymentByTier = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: sailor-helper
spec:
  selector:
    matchLabels:
      crew.testproject.org/tier: backend
  template:
    metadata:
      labels:
        crew.testproject.org/tier: backend
    spec:
      containers:
      - name: sailor-helper
        image: example.com/sailor-helper:v1
`
	// operatorContainer renames the manager container and names it only on the Deployment.
	operatorContainer = `
patches:
- target:
    kind: Deployment
  patch: |-
    - op: replace
      path: /spec/template/spec/containers/0/name
      value: operator
    - op: remove
      path: /spec/template/metadata/annotations
    - op: add
      path: /metadata/annotations
      value:
        kubectl.kubernetes.io/default-container: operator
`
	// crdWithCAInjection asks cert-manager for the CA bundle of every CRD.
	crdWithCAInjection = `
patches:
- target:
    kind: CustomResourceDefinition
  patch: |-
    - op: add
      path: /metadata/annotations
      value:
        cert-manager.io/inject-ca-from: project-v4-with-plugins-system/project-v4-with-plugins-serving-cert
`
)

// containerNamed returns the container of the Deployment with that name.
// nameRequirementSelector returns a label selector with one requirement on the name label.
func nameRequirementSelector(operator, value string) map[string]any {
	return map[string]any{"matchExpressions": []any{map[string]any{
		"key": nameLabelKey, "operator": operator, "values": []any{value},
	}}}
}

// podAffinityTermSelectors returns the labelSelector of each pod affinity and anti-affinity term of
// workload, required or preferred.
func podAffinityTermSelectors(workload *unstructured.Unstructured) []any {
	var selectors []any
	for _, term := range podAffinityTerms(workload) {
		selectors = append(selectors, term["labelSelector"])
	}
	return selectors
}

// podAffinityTerms returns the pod affinity and anti-affinity terms of workload, required or preferred.
func podAffinityTerms(workload *unstructured.Unstructured) []map[string]any {
	affinity, _, err := unstructured.NestedMap(workload.Object, "spec", "template", "spec", "affinity")
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	var terms []map[string]any
	for _, kind := range []string{"podAffinity", "podAntiAffinity"} {
		termLists, _ := affinity[kind].(map[string]any)
		for _, termList := range termLists {
			list, _ := termList.([]any)
			for _, term := range list {
				termMap, _ := term.(map[string]any)
				if weighted, isWeighted := termMap["podAffinityTerm"].(map[string]any); isWeighted {
					termMap = weighted
				}
				terms = append(terms, termMap)
			}
		}
	}
	return terms
}

func containerNamed(deployment *unstructured.Unstructured, name string) map[string]any {
	containers, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	for _, raw := range containers {
		if container, ok := raw.(map[string]any); ok && container["name"] == name {
			return container
		}
	}
	Fail("the Deployment has no container named " + name)
	return nil
}

// blankLineRegex matches a line of only spaces.
var blankLineRegex = regexp.MustCompile(`(?m)^ +$`)

// metadataMapKeys returns the keys, in the order they render, of each labels and annotations map
// with more than one key under a metadata key in node. inMetadata is set when node is a metadata map.
func metadataMapKeys(node *yaml.Node, inMetadata bool) [][]string {
	var maps [][]string
	if node.Kind != yaml.MappingNode {
		for _, child := range node.Content {
			maps = append(maps, metadataMapKeys(child, false)...)
		}
		return maps
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		if inMetadata && (key == "labels" || key == "annotations") && len(value.Content) >= 4 {
			var keys []string
			for j := 0; j < len(value.Content); j += 2 {
				keys = append(keys, value.Content[j].Value)
			}
			maps = append(maps, keys)
		}
		maps = append(maps, metadataMapKeys(value, key == "metadata")...)
	}
	return maps
}
