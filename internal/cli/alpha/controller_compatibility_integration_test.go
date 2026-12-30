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

package alpha

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/h2non/gock"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update"
	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
// and is kept only for backwards compatibility.
// The release stand-ins check the PROJECT input and simulate a scaffold change.
// The installed CLI reads and writes PROJECT, and Git performs the merge.
var _ = Describe("Upgrading PROJECT files with controller: true to the latest release", func() {
	const mockLatest = "4.99.0"
	const generator = `#!/bin/sh
set -eu
git show main:Makefile > Makefile
`
	const project = `version: "3"
domain: example.com
repo: example.com/project
projectName: example
layout:
- go.kubebuilder.io/v4
resources:
- api:
    crdVersion: v1
    namespaced: true
  %s
  domain: example.com
  group: batch
  kind: CronJob
  path: example.com/project/api/v1
  version: v1
  webhooks:
    defaulting: true
    validation: true
    webhookVersion: v1
- api:
    crdVersion: v1
    namespaced: true
  %s
  domain: example.com
  group: batch
  kind: Backup
  path: example.com/project/api/v1
  version: v1
`
	const (
		legacy   = "controller: true"
		cronJob  = "controllers:\n  - name: cronjob"
		backup   = "controllers:\n  - name: backup"
		custom   = "controllers:\n  - name: nightly-backup"
		multiple = backup + "\n  - name: backup-cleanup"
	)

	var projectDir string
	BeforeEach(func() {
		projectDir = GinkgoT().TempDir()
		GinkgoT().Chdir(projectDir)
		GinkgoT().Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		GinkgoT().Setenv("GIT_AUTHOR_NAME", "Kubebuilder")
		GinkgoT().Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
		GinkgoT().Setenv("GIT_COMMITTER_NAME", "Kubebuilder")
		GinkgoT().Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
		DeferCleanup(gock.Off)
	})

	commitProject := func() {
		GinkgoHelper()
		Expect(helpers.GitCmd(nil, "init", "-b", "main").Run()).To(Succeed())
		Expect(helpers.GitCmd(nil, "add", ".").Run()).To(Succeed())
		Expect(helpers.GitCmd(nil, "commit", "-m", "test: create project").Run()).To(Succeed())
	}

	DescribeTable("restores the original controller names if the older generator fails",
		func(source, expectedAncestor string) {
			original := []byte(source)
			Expect(os.WriteFile("PROJECT", original, 0o600)).To(Succeed())
			commitProject()

			// Keep links to both files so an in-place write would change the saved copy.
			snapshots := GinkgoT().TempDir()
			before := filepath.Join(snapshots, "before")
			ancestor := filepath.Join(snapshots, "ancestor")
			Expect(os.Link("PROJECT", before)).To(Succeed())
			GinkgoT().Setenv("ANCESTOR_PROJECT", ancestor)

			opts := update.Update{FromBranch: "main", FromVersion: "v4.13.1", ToVersion: "v" + mockLatest}
			gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
ln PROJECT "$ANCESTOR_PROJECT"
exit 1
`)
			Expect(opts.Update()).To(MatchError(ContainSubstring("failed to run alpha generate")))
			Expect(os.ReadFile(before)).To(Equal(original))
			Expect(os.ReadFile(ancestor)).To(MatchYAML(expectedAncestor))
			Expect(os.ReadFile("PROJECT")).To(Equal(original))
			Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal(original))
		},
		Entry("with a plugin referencing a controller name",
			fmt.Sprintf(project, "controllers:\n  - name: &controller cronjob", multiple)+
				"plugins:\n  example:\n    name: *controller\n    release: 2026-01-02\n",
			fmt.Sprintf(project, legacy, legacy)+
				"plugins:\n  example:\n    name: cronjob\n    release: '2026-01-02'\n"),
		Entry("with mixed-case keys accepted by the PROJECT loader", `version: "3"
Resources:
- Kind: CronJob
  version: v1
  controllers: [{name: cronjob}]
- kind: Backup
  version: v1
  Controllers: [{Name: backup}]
- kind: Widget
  version: v1
  Controller: true
  controllers: [{name: custom}]
- kind: Task
  version: v1
  Controllers: [{Name: custom}]
`, `version: "3"
resources:
- kind: CronJob
  version: v1
  controller: true
- kind: Backup
  version: v1
  controller: true
- kind: Widget
  version: v1
  controller: true
- kind: Task
  version: v1
`),
	)

	const withConversion = project + `- api:
    crdVersion: v1
    namespaced: true
  %s
  domain: example.com
  group: batch
  kind: Schedule
  path: example.com/project/api/v1
  version: v1
  webhooks:
    conversion: true
    spoke:
    - v2
    webhookVersion: v1
- api:
    crdVersion: v1
    namespaced: true
  domain: example.com
  group: batch
  kind: Schedule
  path: example.com/project/api/v2
  version: v2
`

	DescribeTable("upgrades a project with three customized controllers",
		func(version string, savedWithCurrentCLI bool) {
			incompleteTests := version == "4.16.0"
			cli, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
			Expect(err).NotTo(HaveOccurred())
			cli.Dir = projectDir

			By("generating a fixture outside the project without downloading releases or build tools")
			bin := GinkgoT().TempDir()
			for _, tool := range []string{"go", "make"} {
				Expect(os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\nexit 0\n"), 0o755)).To(Succeed())
			}
			GinkgoT().Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			GinkgoT().Setenv("TARGET_PATH", os.Getenv("PATH"))
			GinkgoT().Setenv("TARGET_CLI", cli.BinaryName)
			GinkgoT().Setenv("KUBEBUILDER_TEST_VERSION", "v"+mockLatest)
			legacyProject := "cliVersion: " + version + "\n" + fmt.Sprintf(withConversion, legacy, legacy, legacy)
			source := []byte(legacyProject)
			Expect(os.WriteFile("PROJECT", source, 0o600)).To(Succeed())
			ancestor := GinkgoT().TempDir()
			GinkgoT().Setenv("OLD_SCAFFOLD", ancestor)
			Expect(cli.Regenerate("--output-dir", ancestor)).To(Succeed())

			By("customizing the APIs, reconcilers, tests, admission webhook and both conversion directions")
			for _, dir := range []string{"api", "cmd", "internal"} {
				Expect(os.CopyFS(dir, os.DirFS(filepath.Join(ancestor, dir)))).To(Succeed())
			}
			customizeControllerProject()
			expected, newTests := prepareControllerScaffolds(ancestor, incompleteTests)
			Expect(os.ReadFile("PROJECT")).To(Equal(source))
			want := fmt.Sprintf(withConversion, cronJob, backup, "controllers:\n  - name: schedule")
			if savedWithCurrentCLI {
				By("saving PROJECT with the current CLI before the upgrade")
				Expect(cli.Edit("--license=none")).To(Succeed())
				source, err = os.ReadFile("PROJECT")
				Expect(err).NotTo(HaveOccurred())
				Expect(source).To(MatchYAML("cliVersion: " + version + "\n" + want))
			}
			commitProject()

			By("upgrading with the installed CLI as the latest generator")
			opts := update.Update{FromBranch: "main", OutputBranch: "updated"}
			gock.New("https://api.github.com").
				Get("/repos/kubernetes-sigs/kubebuilder/releases/latest").
				Reply(200).JSON(map[string]string{"tag_name": "v" + mockLatest})
			Expect(opts.Prepare()).To(Succeed())
			gock.New(helpers.BuildReleaseURL("v" + version)).Reply(200).BodyString(`#!/bin/sh
set -eu
cp PROJECT "$OLD_SCAFFOLD/input"
cp -R "$OLD_SCAFFOLD/api" "$OLD_SCAFFOLD/cmd" "$OLD_SCAFFOLD/internal" .
`)
			gock.New(helpers.BuildReleaseURL("v" + mockLatest)).Reply(200).BodyString(`#!/bin/sh
set -eu
git show main:PROJECT | cmp - PROJECT
export PATH="$TARGET_PATH"
exec "$TARGET_CLI" "$@"
`)
			if incompleteTests {
				Expect(opts.Update()).To(MatchError(ContainSubstring("merge stopped due to conflicts")))
				unmerged, diffErr := helpers.GitCmd(nil, "diff", "--name-only", "--diff-filter=U").Output()
				Expect(diffErr).NotTo(HaveOccurred())
				Expect(newTests).To(HaveLen(3))
				Expect(strings.Fields(string(unmerged))).To(ConsistOf(slices.Collect(maps.Keys(newTests))))
			} else {
				Expect(opts.Update()).To(Succeed())
				Expect(helpers.GitCmd(nil, "status", "--porcelain").Output()).To(BeEmpty())
			}
			Expect(gock.IsDone()).To(BeTrue())

			By("checking the old generator's input, the three names, the spoke and all webhook settings")
			Expect(os.ReadFile(filepath.Join(ancestor, "input"))).To(MatchYAML(legacyProject))
			Expect(os.ReadFile("PROJECT")).To(MatchYAML("cliVersion: " + mockLatest + "\n" + want))
			Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal(source))

			By("checking every customized file and both complete versions of each conflicted test")
			files, err := helpers.GitCmd(nil, "ls-files", "--deduplicate", "--", "api", "cmd", "internal").Output()
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Fields(string(files))).To(ConsistOf(slices.Collect(maps.Keys(expected))))
			for path, content := range expected {
				if generated, conflict := newTests[path]; conflict {
					// Git keeps the upgrade in stage 2 and the user's complete file in stage 3.
					Expect(helpers.GitCmd(nil, "show", ":2:"+path).Output()).To(Equal(generated), path)
					Expect(helpers.GitCmd(nil, "show", ":3:"+path).Output()).To(Equal(content), path)
					Expect(os.ReadFile(path)).To(And(ContainSubstring(`Region: "west"`),
						ContainSubstring("Expect(current.Spec.Region).To(Equal(DefaultRegion))")), path)
					continue
				}
				Expect(os.ReadFile(path)).To(Equal(content), path)
			}
		},
		Entry("with an untouched v4.13.1 PROJECT", "4.13.1", false),
		Entry("after saving a v4.13.1 PROJECT with the current CLI", "4.13.1", true),
		Entry("with incomplete controller tests from the v4.14-v4.16 generator", "4.16.0", false),
	)

	DescribeTable("should preserve controllers, webhooks and user changes",
		func(fromVersion, recordedVersion, backupControllers, ancestorCronJob, ancestorBackup string) {
			cli, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
			Expect(err).NotTo(HaveOccurred())
			cli.Dir = projectDir

			opts := update.Update{FromBranch: "main", OutputBranch: "updated"}
			version := ""
			if recordedVersion == "" {
				opts.FromVersion = fromVersion
			} else {
				version = "cliVersion: " + recordedVersion + "\n"
			}
			By("saving the current format even when the project was created with an older CLI")
			source := version + fmt.Sprintf(project, legacy, backupControllers)
			Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
			Expect(cli.Edit("--multigroup")).To(Succeed())
			before, err := os.ReadFile("PROJECT")
			Expect(err).NotTo(HaveOccurred())
			saved := "multigroup: true\n" + fmt.Sprintf(project, cronJob, backupControllers)
			Expect(before).To(MatchYAML(version + saved))

			Expect(os.WriteFile("Makefile", []byte("manifests generate fmt vet lint-fix: ;\n"), 0o600)).To(Succeed())
			Expect(os.WriteFile("controller.go", []byte("old\nshared\ncustom\n"), 0o600)).To(Succeed())
			commitProject()

			By("checking the input to each generator during the three-way merge")
			gock.New("https://api.github.com").
				Get("/repos/kubernetes-sigs/kubebuilder/releases/latest").
				Reply(200).JSON(map[string]string{"tag_name": "v" + mockLatest})
			Expect(opts.Prepare()).To(Succeed())
			Expect(opts.FromVersion).To(Equal(fromVersion))
			Expect(opts.ToVersion).To(Equal("v" + mockLatest))

			ancestor := filepath.Join(GinkgoT().TempDir(), "PROJECT")
			GinkgoT().Setenv("ANCESTOR_PROJECT", ancestor)
			gock.New(helpers.BuildReleaseURL(fromVersion)).Reply(200).BodyString(generator + `
cp PROJECT "$ANCESTOR_PROJECT"
printf 'old\nshared\nplaceholder\n' > controller.go
`)
			gock.New(helpers.BuildReleaseURL(opts.ToVersion)).Reply(200).BodyString(generator + `
git show main:PROJECT | cmp - PROJECT
{ echo 'cliVersion: ` + mockLatest + `'; sed '/^cliVersion:/d' PROJECT; } > PROJECT.new
mv PROJECT.new PROJECT
printf 'new\nshared\nplaceholder\n' > controller.go
`)
			Expect(opts.Update()).To(Succeed())
			Expect(gock.IsDone()).To(BeTrue())

			Expect(os.ReadFile(ancestor)).To(MatchYAML(version + "multigroup: true\n" +
				fmt.Sprintf(project, ancestorCronJob, ancestorBackup)))
			upgraded := "cliVersion: " + mockLatest + "\n" + saved
			Expect(os.ReadFile("PROJECT")).To(MatchYAML(upgraded))
			Expect(os.ReadFile("controller.go")).To(Equal([]byte("new\nshared\ncustom\n")))
			Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal(before))
			Expect(helpers.GitCmd(nil, "status", "--porcelain").Output()).To(BeEmpty())

			By("saving the upgraded project with the current CLI")
			Expect(cli.Edit("--multigroup")).To(Succeed())
			Expect(os.ReadFile("PROJECT")).To(MatchYAML(upgraded))
		},
		Entry("with an explicit source version", "v4.5.0", "", backup, legacy, legacy),
		Entry("with a prefixed cliVersion", "v4.10.1", "v4.10.1", backup, legacy, legacy),
		Entry("with an unprefixed cliVersion", "v4.13.1", "4.13.1", backup, legacy, legacy),
		Entry("without inventing a default for a custom name", "v4.13.1", "4.13.1", custom, legacy, ""),
		Entry("with an additional controller in an older project", "v4.13.1", "4.13.1", multiple, legacy, legacy),
		Entry("at the first release with named controllers", "v4.14.0", "4.14.0", backup, cronJob, backup),
		Entry("with a custom controller in v4.15", "v4.15.0", "4.15.0", custom, cronJob, custom),
		Entry("with two controllers for one API in v4.16", "v4.16.0", "4.16.0", multiple, cronJob, multiple),
	)
})

func customizeControllerProject() {
	GinkgoHelper()
	addRegion := func(path, kind string) {
		GinkgoHelper()
		spec := "type " + kind + "Spec struct {"
		Expect(util.ReplaceInFile(path, spec, spec+"\n\tRegion string `json:\"region,omitempty\"`")).To(Succeed())
	}
	const reconcileTest = `It("should successfully reconcile the resource",`
	const regionTest = `It("keeps the region after reconciliation", func(ctx SpecContext) {
			reconciler := &%[1]sReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
			_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			var current batchv1.%[1]s
			Expect(k8sClient.Get(ctx, typeNamespacedName, &current)).To(Succeed())
			Expect(current.Spec.Region).To(Equal(DefaultRegion))
		})`
	for _, kind := range []string{"CronJob", "Backup", "Schedule"} {
		name := strings.ToLower(kind)
		addRegion("api/v1/"+name+"_types.go", kind)
		controller := "internal/controller/" + name + "_controller"
		Expect(util.ReplaceInFile(controller+".go", "// TODO(user): your logic here",
			`logf.FromContext(ctx).Info("Reconciling `+kind+`")`)).To(Succeed())
		Expect(util.ReplaceInFile(controller+"_test.go", "// TODO(user): Specify other spec details if needed.",
			`Spec: batchv1.`+kind+`Spec{Region: "west"},`)).To(Succeed())
		Expect(util.ReplaceInFile(controller+"_test.go", reconcileTest,
			fmt.Sprintf(regionTest, kind)+"\n\t\t"+reconcileTest)).To(Succeed())
	}
	addRegion("api/v2/schedule_types.go", "Schedule")
	const hub = "func (*Schedule) Hub() {}"
	Expect(util.ReplaceInFile("api/v1/schedule_conversion.go", hub,
		hub+"\n\nfunc (s *Schedule) Region() string { return s.Spec.Region }")).To(Succeed())
	const spoke = "api/v2/schedule_conversion.go"
	Expect(util.ReplaceInFile(spoke, "// TODO(user): Implement conversion logic from v2 to v1",
		"dst.Spec.Region = src.Spec.Region")).To(Succeed())
	Expect(util.ReplaceInFile(spoke, "// TODO(user): Implement conversion logic from v1 to v2",
		"dst.Spec.Region = src.Region()")).To(Succeed())
	const webhook = "internal/webhook/v1/cronjob_webhook"
	Expect(util.ReplaceInFile(webhook+".go", "// TODO(user): fill in your defaulting logic.",
		`if obj.Spec.Region == "" { obj.Spec.Region = "west" }`)).To(Succeed())
	Expect(util.ReplaceInFile(webhook+".go", "// TODO(user): fill in your validation logic upon object creation.",
		`if obj.Spec.Region == "" { return admission.Warnings{"missing region"}, nil }`)).To(Succeed())
	Expect(util.ReplaceInFile(webhook+"_test.go", "// TODO (user): Add logic for defaulting webhooks",
		`It("defaults the region", func(ctx SpecContext) {
			Expect(defaulter.Default(ctx, obj)).To(Succeed())
			Expect(obj.Spec.Region).To(Equal("west"))
		})`)).To(Succeed())
	Expect(util.ReplaceInFile("cmd/main.go", "flag.Parse()",
		"flag.String(\"region\", \"west\", \"Default region\")\n\tflag.Parse()")).To(Succeed())
}

// Use the installed templates for both versions, with an old header to detect stale files.
// Only the working copy gets the user edits. The ancestor stays uncustomized.
func prepareControllerScaffolds(ancestor string, incompleteTests bool) (expected, newTests map[string][]byte) {
	GinkgoHelper()
	expected = make(map[string][]byte)
	newTests = make(map[string][]byte)
	for _, pattern := range []string{"api/*/*.go", "cmd/*.go", "internal/controller/*.go", "internal/webhook/v1/*.go"} {
		files, err := filepath.Glob(pattern)
		Expect(err).NotTo(HaveOccurred())
		Expect(files).NotTo(BeEmpty(), pattern)
		for _, path := range files {
			content, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			oldPath := filepath.Join(ancestor, path)
			old, err := os.ReadFile(oldPath)
			Expect(err).NotTo(HaveOccurred())
			const header = "// old scaffold\n"
			original := append([]byte(header), content...)
			expected[path] = content
			if incompleteTests && strings.HasSuffix(path, "_controller_test.go") {
				// v4.14-v4.16 alpha generate omitted the test body produced by create api (#6323).
				newTests[path] = old
				old = []byte("package controller\n\n// Empty controller test\n")
				expected[path] = original
			}
			Expect(os.WriteFile(oldPath, append([]byte(header), old...), 0o600)).To(Succeed())
			Expect(os.WriteFile(path, original, 0o600)).To(Succeed())
		}
	}
	const settings = "internal/controller/settings.go"
	expected[settings] = []byte("package controller\n\nconst DefaultRegion = \"west\"\n")
	Expect(os.WriteFile(settings, expected[settings], 0o600)).To(Succeed())
	return expected, newTests
}
