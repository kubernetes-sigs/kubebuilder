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
package scaffolds

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	pluginutil "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

// Users format the manifests of their projects. Formatters such as Prettier, or yamlfmt with
// its default settings, indent the items of the lists that Kubebuilder scaffolds at column 0.
// The commands that edit those manifests later must still produce the same configuration.
var _ = Describe("Manifests that a formatter indented", func() {
	// scaffold creates a project with APIs and every kind of webhook, and returns its
	// manifests. It calls format between the commands that edit the manifests.
	scaffold := func(format func(dir string)) map[string]any {
		kbc, err := utils.NewTestContext(pluginutil.KubebuilderBinName, "GO111MODULE=on")
		Expect(err).NotTo(HaveOccurred())
		Expect(kbc.Prepare()).To(Succeed())
		DeferCleanup(kbc.Destroy)

		// The same name in every project, so that their manifests can be compared
		Expect(kbc.Init("--domain", "example.com", "--project-name", "demo", "--skip-go-version-check")).To(Succeed())
		format(kbc.Dir)

		for _, version := range []string{"v1", "v2"} {
			Expect(kbc.CreateAPI("--group", "crew", "--version", version, "--kind", "Captain",
				"--resource", "--controller="+boolFlag(version == "v1"), "--make=false")).To(Succeed())
		}
		format(kbc.Dir)

		Expect(kbc.CreateWebhook("--group", "crew", "--version", "v1", "--kind", "Captain",
			"--defaulting", "--conversion", "--spoke", "v2", "--make=false")).To(Succeed())
		format(kbc.Dir)

		// A second kind adds items to the lists and targets to the replacements enabled above
		for _, version := range []string{"v1", "v2"} {
			Expect(kbc.CreateAPI("--group", "crew", "--version", version, "--kind", "Sailor",
				"--resource", "--controller="+boolFlag(version == "v1"), "--make=false")).To(Succeed())
		}
		Expect(kbc.CreateWebhook("--group", "crew", "--version", "v1", "--kind", "Sailor",
			"--programmatic-validation", "--conversion", "--spoke", "v2", "--make=false")).To(Succeed())

		return readManifests(filepath.Join(kbc.Dir, "config"))
	}

	It("should end with the same configuration as manifests that were never formatted", func() {
		expected := scaffold(func(string) {})

		By("checking that the project scaffolded without formatting has what the webhooks need")
		kustomization := expected[filepath.Join("default", "kustomization.yaml")]
		Expect(kustomization).To(HaveKeyWithValue("resources", ContainElements("../webhook", "../certmanager")))
		Expect(replacementTargets(kustomization)).To(ContainElements(
			"MutatingWebhookConfiguration", "ValidatingWebhookConfiguration",
			"captains.crew.example.com", "sailors.crew.example.com"))

		By("scaffolding the same project with its top-level lists indented between the commands")
		expectSameManifests(scaffold(indentLists), expected)

		By("scaffolding the same project with every list indented and its comments moved between the commands")
		expectSameManifests(scaffold(reformat), expected)
	})
})

// expectSameManifests checks that both sets of manifests configure the same
func expectSameManifests(actual, expected map[string]any) {
	GinkgoHelper()
	Expect(actual).To(HaveLen(len(expected)))
	for path, manifest := range expected {
		Expect(actual).To(HaveKeyWithValue(path, manifest), path)
	}
}

// boolFlag returns the value of a boolean flag
func boolFlag(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

// replacementTargets returns the kinds and the names selected by the targets of the replacements
func replacementTargets(kustomization any) []any {
	var selected []any
	replacements, _ := kustomization.(map[string]any)["replacements"].([]any)
	for _, replacement := range replacements {
		targets, _ := replacement.(map[string]any)["targets"].([]any)
		for _, target := range targets {
			selector, _ := target.(map[string]any)["select"].(map[string]any)
			selected = append(selected, selector["kind"], selector["name"])
		}
	}
	return selected
}

// readManifests returns the YAML files under dir by their path, decoded,
// so that they are compared by what they configure and not by their layout
func readManifests(dir string) map[string]any {
	manifests := map[string]any{}
	Expect(filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".yaml" {
			return err
		}
		content, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())

		var manifest any
		Expect(yaml.Unmarshal(content, &manifest)).To(Succeed(), "%s is not valid YAML:\n%s", path, content)

		relative, err := filepath.Rel(dir, path)
		Expect(err).NotTo(HaveOccurred())
		manifests[relative] = manifest
		return nil
	})).To(Succeed())
	return manifests
}

// indentLists indents the items of the top-level lists of the kustomization files under dir
// by two spaces, as formatters do. Comments stay where they are, as yamlfmt leaves them.
func indentLists(dir string) {
	Expect(filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "kustomization.yaml" {
			return err
		}
		content, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())

		inList := false
		lines := strings.Split(string(content), "\n")
		for i, line := range lines {
			switch {
			case line == "" || strings.HasPrefix(line, "#"):
				continue
			case strings.HasPrefix(line, "- "):
				inList = true
			case !strings.HasPrefix(line, " "):
				// A key at column 0 ends the list before it
				inList = false
			}
			if inList {
				lines[i] = "  " + line
			}
		}
		return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
	})).To(Succeed())
}

// reformat rewrites the kustomization files under dir as formatters that parse the YAML do:
// the items of every list are indented under their key, at any depth, comments move to the
// indentation of what follows them, and blank lines are dropped. It is what the yamlfmt of
// Kubernetes (sigs.k8s.io/yaml/yamlfmt) does.
func reformat(dir string) {
	Expect(filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "kustomization.yaml" {
			return err
		}
		content, err := os.ReadFile(path)
		Expect(err).NotTo(HaveOccurred())

		var document yaml.Node
		Expect(yaml.Unmarshal(content, &document)).To(Succeed(), "%s is not valid YAML:\n%s", path, content)

		var formatted bytes.Buffer
		encoder := yaml.NewEncoder(&formatted)
		encoder.SetIndent(2)
		Expect(encoder.Encode(&document)).To(Succeed())
		Expect(encoder.Close()).To(Succeed())
		return os.WriteFile(path, formatted.Bytes(), 0o644)
	})).To(Succeed())
}
