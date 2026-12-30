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

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/common"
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
		manifest, err := filepath.Abs("../../../testdata/project-v4-with-plugins/dist/install.yaml")
		Expect(err).NotTo(HaveOccurred())
		GinkgoT().Setenv("INSTALL_MANIFEST", manifest)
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

	// Use the installed generator and a checked-in manifest, without downloading build tools.
	useHelmGenerator := func() *utils.TestContext {
		GinkgoHelper()
		cli, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
		Expect(err).NotTo(HaveOccurred())
		bin := GinkgoT().TempDir()
		Expect(os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nexit 0\n"), 0o755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(bin, "make"), []byte(`#!/bin/sh
set -eu
# build-installer depends on manifests, which requires a storage version for each multiversion CRD.
if [ "$1" = manifests ] || [ "$1" = build-installer ]; then
  if [ -f api/v1/backup_types.go ] && [ -f api/v2/backup_types.go ]; then
    grep -q '^// +kubebuilder:storageversion$' api/v2/backup_types.go
    grep -q '^// +kubebuilder:storageversion$' api/v1beta1/restore_types.go
  fi
fi
if [ "$1" = manifests ] && [ -n "${V1_CRD_BASES:-}" ] && grep -q 'helm.kubebuilder.io/v1-alpha:' PROJECT; then
  mkdir -p config/crd/bases
  cp "$V1_CRD_BASES"/*.yaml config/crd/bases/
fi
if [ "$1" = build-installer ]; then mkdir -p dist; cp "$INSTALL_MANIFEST" dist/install.yaml; fi
`), 0o755)).To(Succeed())
		GinkgoT().Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		GinkgoT().Setenv("TARGET_PATH", os.Getenv("PATH"))
		GinkgoT().Setenv("TARGET_CLI", cli.BinaryName)
		GinkgoT().Setenv("TARGET_PROJECT", filepath.Join(bin, "PROJECT"))
		GinkgoT().Setenv("TARGET_CHART_WORKFLOW", filepath.Join(bin, "test-chart.yml"))
		GinkgoT().Setenv("KUBEBUILDER_TEST_VERSION", "v"+mockLatest)
		gock.New(helpers.BuildReleaseURL("v" + mockLatest)).Reply(200).BodyString(`#!/bin/sh
set -eu
if [ "$1" = alpha ]; then cp PROJECT "$TARGET_PROJECT"; fi
export PATH="$TARGET_PATH"
"$TARGET_CLI" "$@"
if [ -f .github/workflows/test-chart.yml ]; then
  cp .github/workflows/test-chart.yml "$TARGET_CHART_WORKFLOW"
fi
`)
		return cli
	}

	// With cliVersion 4.15.0 and only helm/v1-alpha under plugins, alpha generate
	// reads the original PROJECT and migrates the chart directly. Alpha update
	// first runs v4.15.0, which drops the plugin. Unless we restore PROJECT, the
	// update can finish successfully with the user's v1 chart still in place.
	It("generates the same v2 chart with alpha generate and alpha update from v4.15.0", func() {
		cli := useHelmGenerator()
		cli.Dir = projectDir
		const source = `cliVersion: 4.15.0
domain: example.com
layout:
- go.kubebuilder.io/v4
plugins:
  helm.kubebuilder.io/v1-alpha: {}
projectName: example
repo: example.com/project
version: "3"
`
		Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
		Expect(os.MkdirAll("dist/chart", 0o755)).To(Succeed())
		const chart = "dist/chart/Chart.yaml"
		Expect(os.WriteFile(chart, []byte("name: old-chart\n"), 0o600)).To(Succeed())
		commitProject()

		By("generating v2 directly from the original PROJECT")
		output := GinkgoT().TempDir()
		Expect(cli.Regenerate("--output-dir", output)).To(Succeed())
		generated, err := os.ReadFile(filepath.Join(output, "PROJECT"))
		Expect(err).NotTo(HaveOccurred())
		Expect(generated).To(And(ContainSubstring("helm.kubebuilder.io/v2-alpha:"),
			Not(ContainSubstring("helm.kubebuilder.io/v1-alpha:"))))

		By("simulating the v4.15.0 generator dropping the only plugin from the merge base")
		opts := update.Update{FromBranch: "main", ToVersion: "v" + mockLatest}
		Expect(opts.Prepare()).To(Succeed())
		Expect(opts.FromVersion).To(Equal("v4.15.0"))
		gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
set -eu
test "$*" = "alpha generate"
sed '/^plugins:/d; /helm.kubebuilder.io\/v1-alpha:/d' PROJECT > PROJECT.new
mv PROJECT.new PROJECT
`)
		err = opts.Update()
		Expect(os.ReadFile(os.Getenv("TARGET_PROJECT"))).To(MatchYAML(source),
			"the target CLI needs the original Helm v1 entry to generate the v2 chart")
		Expect(err).To(MatchError(ContainSubstring("merge stopped due to conflicts")))
		Expect(gock.IsDone()).To(BeTrue())

		By("checking the upgrade side of the merge against the direct generation")
		Expect(helpers.GitCmd(nil, "show", "HEAD:PROJECT").Output()).To(MatchYAML(generated))
		for _, path := range []string{chart, "dist/chart/values.yaml", ".github/workflows/test-chart.yml"} {
			want, readErr := os.ReadFile(filepath.Join(output, path))
			Expect(readErr).NotTo(HaveOccurred())
			Expect(helpers.GitCmd(nil, "show", "HEAD:"+path).Output()).To(Equal(want), path)
		}
		Expect(helpers.GitCmd(nil, "show", ":3:"+chart).Output()).To(Equal([]byte("name: old-chart\n")))
	})

	DescribeTable("keeps unrelated plugin settings when the old generator drops Helm v1 and unknown plugins",
		func(version, pluginsKey, resources string) {
			useHelmGenerator()
			source := "cliVersion: " + version + `
domain: example.com
layout:
- go.kubebuilder.io/v4
` + pluginsKey + `:
  helm.kubebuilder.io/v1-alpha: {}
  other.example.org/v1:
    settings:
      tags: [custom, retained]
projectName: example
repo: example.com/project
version: "3"
` + resources
			Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
			commitProject()
			opts := update.Update{FromBranch: "main", ToVersion: "v" + mockLatest}
			Expect(opts.Prepare()).To(Succeed())
			gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
set -eu
sed '/^[Pp]lugins:/,/^projectName:/{ /^projectName:/!d; }' PROJECT > PROJECT.new
mv PROJECT.new PROJECT
`)
			err := opts.Update()
			Expect(gock.IsDone()).To(BeTrue())
			target := os.Getenv("TARGET_PROJECT")
			Expect(os.ReadFile(target)).To(And(
				ContainSubstring("helm.kubebuilder.io/v1-alpha:"), Not(ContainSubstring("other.example.org/v1:"))))
			if resources != "" {
				Expect(os.ReadFile(target)).To(ContainSubstring("name: nightly-backup"))
			}
			// Adjacent plugin entries can conflict. The user's configuration must
			// remain available for review instead of being silently deleted.
			if err != nil {
				Expect(err).To(MatchError(ContainSubstring("merge stopped due to conflicts")))
				Expect(helpers.GitCmd(nil, "show", ":3:PROJECT").Output()).To(MatchYAML(source))
			}
			Expect(os.ReadFile("PROJECT")).To(And(ContainSubstring("helm.kubebuilder.io/v2-alpha:"),
				ContainSubstring("other.example.org/v1:"), ContainSubstring("tags: [custom, retained]")))
			Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal([]byte(source)))
		},
		Entry("from v4.16", "4.16.0", "plugins", ""),
		Entry("with a capitalized Plugins field from v4.16", "4.16.0", "Plugins", ""),
		Entry("with named controllers saved after v4.13", "4.13.1", "Plugins", `resources:
- controllers:
  - name: nightly-backup
  domain: example.com
  group: batch
  kind: Backup
  version: v1
`),
	)

	It("removes a stale Helm v1 entry during alpha update without losing v2 settings", func() {
		useHelmGenerator()
		const source = `cliVersion: 4.16.0
domain: example.com
layout: [go.kubebuilder.io/v4]
plugins:
  helm.kubebuilder.io/v1-alpha: {}
  helm.kubebuilder.io/v2-alpha:
    manifests: dist/install.yaml
    output: charts
  other.example.org/v1: {enabled: true}
projectName: example
repo: example.com/project
version: "3"
`
		Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
		commitProject()
		opts := update.Update{FromBranch: "main", ToVersion: "v" + mockLatest}
		Expect(opts.Prepare()).To(Succeed())
		// v4.16 regenerates v2 and drops v1. Git must not merge the deleted key back in.
		gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
set -eu
git show main:PROJECT | grep -v -e 'helm.kubebuilder.io/v1-alpha:' -e 'other.example.org/v1:' > PROJECT
`)
		Expect(opts.Update()).To(Succeed())
		Expect(gock.IsDone()).To(BeTrue())
		Expect(os.ReadFile(os.Getenv("TARGET_PROJECT"))).NotTo(ContainSubstring("other.example.org/v1:"))
		Expect(os.ReadFile("PROJECT")).To(And(
			Not(ContainSubstring("helm.kubebuilder.io/v1-alpha")),
			ContainSubstring("other.example.org/v1: {enabled: true}"),
			ContainSubstring("helm.kubebuilder.io/v2-alpha:"), ContainSubstring("output: charts")))
		Expect("charts/chart/values.yaml").To(BeAnExistingFile())
	})

	DescribeTable("builds the Helm chart from the deploy-image API during alpha update",
		func(helmPlugin string) {
			By("recording a deploy-image API and Helm in a v4.16 project")
			cli, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
			Expect(err).NotTo(HaveOccurred())
			cli.Dir = GinkgoT().TempDir()
			Expect(cli.Init("--domain=example.com", "--repo=example.com/project", "--project-name=example",
				"--fetch-deps=false")).To(Succeed())
			Expect(cli.CreateAPI("--group=cache", "--version=v1", "--kind=Memcached",
				"--plugins=deploy-image/v1-alpha", "--image=memcached:1.6", "--image-container-port=11211",
				"--make=false", "--manifests=false")).To(Succeed())
			projectConfig, err := common.LoadProjectConfig(cli.Dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(projectConfig.Config().SetCliVersion("4.16.0")).To(Succeed())
			// The ancestor and the user's project have the same CLI version.
			// The old generator omits only the v1 entry.
			Expect(projectConfig.SaveTo(filepath.Join(cli.Dir, "PROJECT"))).To(Succeed())
			Expect(projectConfig.Config().EncodePluginConfig(helmPlugin, map[string]any{})).To(Succeed())
			Expect(projectConfig.SaveTo("PROJECT")).To(Succeed())
			commitProject()

			By("simulating the v4.16 generator dropping only Helm v1 and running the real target generator")
			opts := update.Update{FromBranch: "main", ToVersion: "v" + mockLatest}
			Expect(opts.Prepare()).To(Succeed())
			GinkgoT().Setenv("DEPLOY_IMAGE_PROJECT", filepath.Join(cli.Dir, "PROJECT"))
			GinkgoT().Setenv("TARGET_PATH", os.Getenv("PATH"))
			GinkgoT().Setenv("KUBEBUILDER_TEST_VERSION", "v"+mockLatest)
			gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
set -eu
if grep -q 'helm.kubebuilder.io/v1-alpha:' PROJECT; then cp "$DEPLOY_IMAGE_PROJECT" PROJECT; fi
`)
			gock.New(helpers.BuildReleaseURL(opts.ToVersion)).Reply(200).BodyString(`#!/bin/sh
export PATH="$TARGET_PATH"
exec kubebuilder "$@"
`)
			Expect(opts.Update()).To(Succeed())
			Expect(gock.IsDone()).To(BeTrue())

			By("checking the chart generated from the real manifests")
			Expect(os.ReadFile("PROJECT")).To(And(ContainSubstring("helm.kubebuilder.io/v2-alpha:"),
				Not(ContainSubstring("helm.kubebuilder.io/v1-alpha"))))
			Expect(os.ReadFile("dist/chart/templates/crd/memcacheds.cache.example.com.yaml")).To(And(
				ContainSubstring("size:"), ContainSubstring("containerPort:"), Not(ContainSubstring("foo:"))))
			Expect(os.ReadFile("dist/chart/templates/rbac/manager-role.yaml")).To(ContainSubstring("- deployments"))
			Expect(os.ReadFile("dist/chart/values.yaml")).To(ContainSubstring(`MEMCACHED_IMAGE: "memcached:1.6"`))
		},
		Entry("migrating Helm v1", "helm.kubebuilder.io/v1-alpha"),
		Entry("regenerating Helm v2", "helm.kubebuilder.io/v2-alpha"),
	)

	// v4.5 through v4.9 retain Helm v1 in the ancestor. v4.10 through v4.16 omit both the
	// chart and its workflow, so Git can report conflicts even for generated
	// files. Both sides must remain available to resolve those conflicts.
	DescribeTable("migrates the Helm v1 chart, Makefile and workflows to v2 with the controllers",
		func(version string, preserveAutoUpdate bool) {
			By("committing a project with an old chart, workflows and a custom template")
			useHelmGenerator()
			const autoUpdate = ".github/workflows/auto_update.yml"
			const testChart = ".github/workflows/test-chart.yml"
			const plugins = `plugins:
  autoupdate.kubebuilder.io/v1-alpha: {}
`
			resources := fmt.Sprintf(project, legacy, legacy)
			if version == "4.13.1" {
				// A save with the current CLI records names that the original CLI cannot read.
				resources = fmt.Sprintf(project, cronJob, backup)
			}
			source := "cliVersion: " + version + "\n" + resources + plugins + "  helm.kubebuilder.io/v1-alpha: {}\n"
			Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
			for _, path := range []string{
				"Makefile", "dist/chart/Chart.yaml",
				autoUpdate, ".github/workflows/test-e2e.yml",
			} {
				Expect(os.MkdirAll(filepath.Dir(path), 0o755)).To(Succeed())
				Expect(os.WriteFile(path, []byte("# old scaffold\n"), 0o600)).To(Succeed())
			}
			// Use the CRD names in INSTALL_MANIFEST. Only the Memcached template has a user edit.
			const crds = "dist/chart/templates/crd/"
			const stockCRD = crds + "example.com.testproject.org_busyboxes.yaml"
			const customCRD = crds + "example.com.testproject.org_memcacheds.yaml"
			const manifest = "---\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n"
			const busybox = manifest + "  name: busyboxes.example.com.testproject.org\n"
			const memcached = manifest + "  name: memcacheds.example.com.testproject.org\n"
			const wrapper = "{{- if .Values.crd.enable }}\n%s{{- end -}}\n"
			edited := []byte(fmt.Sprintf(wrapper, memcached+"  annotations:\n    example.com/custom: keep\n"))
			Expect(os.MkdirAll(crds, 0o755)).To(Succeed())
			Expect(os.WriteFile(stockCRD, []byte(fmt.Sprintf(wrapper, busybox)), 0o600)).To(Succeed())
			generatesV1 := version == "4.5.2" || version == "4.9.0"
			if generatesV1 {
				Expect(os.WriteFile(customCRD, edited, 0o600)).To(Succeed())
				bases := GinkgoT().TempDir()
				GinkgoT().Setenv("V1_CRD_BASES", bases)
				Expect(os.WriteFile(filepath.Join(bases, filepath.Base(stockCRD)), []byte(busybox), 0o600)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(bases, filepath.Base(customCRD)), []byte(memcached), 0o600)).To(Succeed())
			}
			const customWorkflow = ".github/workflows/release-chart.yml"
			const trigger = "  workflow_dispatch:\n"
			workflow := "name: Test Chart\n\non:\n  push:\n  pull_request:\n\npermissions: {}\n\njobs:\n" +
				"  test-e2e:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make install-helm\n"
			opts := update.Update{FromBranch: "main", ToVersion: "v" + mockLatest, ShowCommits: !preserveAutoUpdate}
			if preserveAutoUpdate {
				opts.RestorePath = []string{autoUpdate}
				workflow = strings.Replace(workflow, "on:\n", "on:\n"+trigger, 1)
				Expect(os.WriteFile(customWorkflow, []byte("# user workflow\n"), 0o600)).To(Succeed())
			}
			Expect(os.WriteFile(testChart, []byte(workflow), 0o600)).To(Succeed())
			const customTemplate = "dist/chart/templates/custom.yaml"
			const customContent = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: custom\n"
			Expect(os.WriteFile(customTemplate, []byte(customContent), 0o600)).To(Succeed())
			commitProject()

			By("reproducing how the original CLI handles Helm during alpha generate")
			Expect(opts.Prepare()).To(Succeed())
			gock.New(helpers.BuildReleaseURL("v" + version)).Reply(200).BodyString(`#!/bin/sh
set -eu
if [ "$*" = "edit --plugins=helm/v1-alpha" ]; then
  # The old generator can copy the CRDs only after make manifests has produced the bases.
  mkdir -p dist/chart/templates/crd
  for base in config/crd/bases/*.yaml; do
    {
      echo '{{- if .Values.crd.enable }}'
      cat "$base"
      echo '{{- end -}}'
    } > "dist/chart/templates/crd/${base##*/}"
  done
  exit 0
fi
test "$*" = "alpha generate"
git checkout main -- Makefile .github/workflows/auto_update.yml .github/workflows/test-e2e.yml
if [ -n "${V1_CRD_BASES:-}" ]; then
  git checkout main -- dist/chart/Chart.yaml .github/workflows/test-chart.yml
else
  if grep -q '^cliVersion: 4.13.1' PROJECT; then
    test "$(grep -c 'controller: true' PROJECT)" = 2
  fi
  sed '/helm.kubebuilder.io\/v1-alpha:/d' PROJECT > PROJECT.new
  mv PROJECT.new PROJECT
fi
`)
			err := opts.Update()
			if generatesV1 {
				Expect(err).NotTo(HaveOccurred())
				By("dropping only the unchanged v1 CRD and keeping the user's template byte for byte")
				Expect(os.ReadFile(customCRD)).To(Equal(edited))
				Expect(helpers.GitCmd(nil, "show", "main:"+stockCRD).Output()).To(Equal([]byte(fmt.Sprintf(wrapper, busybox))))
			} else {
				By("keeping both versions of files the old generator omitted from the merge base")
				Expect(err).To(MatchError(ContainSubstring("merge stopped due to conflicts")))
				Expect(helpers.GitCmd(nil, "show", ":3:"+testChart).Output()).To(Equal([]byte(workflow)))
				Expect(helpers.GitCmd(nil, "show", ":2:"+testChart).Output()).To(ContainSubstring("make helm\n"))
				Expect(helpers.GitCmd(nil, "show", ":3:dist/chart/Chart.yaml").Output()).To(Equal([]byte("# old scaffold\n")))
				Expect(helpers.GitCmd(nil, "show", ":2:dist/chart/Chart.yaml").Output()).To(ContainSubstring("name: example"))
			}
			Expect(gock.IsDone()).To(BeTrue())
			Expect(os.ReadFile(os.Getenv("TARGET_PROJECT"))).To(Equal([]byte(source)))
			Expect(os.ReadFile(customTemplate)).To(Equal([]byte(customContent)))
			if preserveAutoUpdate {
				Expect(os.ReadFile(customWorkflow)).To(Equal([]byte("# user workflow\n")))
			}

			By("checking the v2 configuration and the generated Helm targets")
			want := "cliVersion: " + mockLatest + "\n" + fmt.Sprintf(project, cronJob, backup) +
				plugins + "  helm.kubebuilder.io/v2-alpha:\n    manifests: dist/install.yaml\n    output: dist\n"
			Expect(os.ReadFile("PROJECT")).To(MatchYAML(want))
			Expect(os.ReadFile("Makefile")).To(ContainSubstring("\nhelm:"))
			Expect(filepath.Glob(".github/workflows/*.yml")).To(ContainElements(
				".github/workflows/lint.yml", ".github/workflows/test.yml",
				".github/workflows/test-e2e.yml", ".github/workflows/test-chart.yml"))
			if !generatesV1 {
				By("resolving the chart conflicts with the v2 files and reapplying the user template")
				Expect(helpers.GitCmd(nil, "restore", "--source=HEAD", "--staged", "--worktree", "--",
					"dist/chart", testChart).Run()).To(Succeed())
				Expect(helpers.GitCmd(nil, "restore", "--source=main", "--", customTemplate).Run()).To(Succeed())
				Expect(helpers.GitCmd(nil, "diff", "--name-only", "--diff-filter=U").Output()).To(BeEmpty())
			}
			Expect(stockCRD).NotTo(BeAnExistingFile())
			for _, name := range []string{"busyboxes", "memcacheds"} {
				Expect(os.ReadFile(crds + name + ".example.com.testproject.org.yaml")).To(ContainSubstring(".Values.crd.enabled"))
			}
			chartWorkflow, err := os.ReadFile(os.Getenv("TARGET_CHART_WORKFLOW"))
			Expect(err).NotTo(HaveOccurred())
			Expect(os.ReadFile(testChart)).To(Equal(chartWorkflow))
			Expect(os.ReadFile("dist/chart/Chart.yaml")).To(ContainSubstring("name: example"))
			Expect(os.ReadFile(customTemplate)).To(Equal([]byte(customContent)))
			Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal([]byte(source)))
		},
		// Early versions ran Helm before make manifests, so the ancestor can lack the CRD template.
		Entry("from v4.5.2 before Helm had the generated manifests", "4.5.2", false),
		Entry("from v4.9 before Helm had the generated manifests", "4.9.0", false),
		// v4.10 is the first affected release series.
		Entry("from v4.10.1 when alpha generate started skipping Helm v1", "4.10.1", false),
		// The pre-v4.14 controller conversion must also preserve the Helm entry.
		Entry("from v4.13.1 after saving controller names with the current CLI", "4.13.1", false),
		// v4.16 is the last affected release. Test both the default merge and
		// preserving only auto_update.yml while updating the chart workflow.
		Entry("from v4.16", "4.16.0", false),
		Entry("from v4.16 with a customized chart workflow", "4.16.0", true),
	)

	// PROJECT does not record manual storage markers. A single-version API can
	// recover them in the merge. With multiple versions the target can fail
	// before the merge, so the original branch must retain the user's choices.
	DescribeTable("treats manual storage markers as user customizations", func(multiversion bool) {
		cli := useHelmGenerator()
		cli.Dir = projectDir
		const marker = "// +kubebuilder:storageversion"
		const types = "api/v2/backup_types.go"
		const restoreTypes = "api/v1beta1/restore_types.go"
		source := `version: "3"
cliVersion: 4.16.0
domain: example.com
repo: example.com/project
projectName: example
layout: [go.kubebuilder.io/v4]
resources:
- {group: batch, version: v2, kind: Backup, api: {crdVersion: v1, namespaced: true}}
- {group: batch, version: v1beta1, kind: Restore, api: {crdVersion: v1, namespaced: true}}
`
		if multiversion {
			source += `- {group: batch, version: v1, kind: Backup, api: {crdVersion: v1, namespaced: true}}
- {group: batch, version: v1, kind: Restore, api: {crdVersion: v1, namespaced: true}}
`
		}
		original := source + "plugins:\n  helm.kubebuilder.io/v1-alpha: {}\n"

		By("committing the user's storage markers only in the original project")
		Expect(os.WriteFile("PROJECT", []byte(source), 0o600)).To(Succeed())
		ancestor := GinkgoT().TempDir()
		GinkgoT().Setenv("OLD_SCAFFOLD", ancestor)
		Expect(cli.Regenerate("--output-dir", ancestor)).To(Succeed())
		Expect(os.CopyFS("api", os.DirFS(filepath.Join(ancestor, "api")))).To(Succeed())
		Expect(os.WriteFile("PROJECT", []byte(original), 0o600)).To(Succeed())
		Expect(util.InsertCode(types, "// +kubebuilder:object:root=true", "\n"+marker)).To(Succeed())
		Expect(util.InsertCode(restoreTypes, "// +kubebuilder:object:root=true", "\n"+marker)).To(Succeed())
		Expect(util.AppendCodeAtTheEnd(types, "\nconst CustomRetentionDays = 30\n")).To(Succeed())
		originalTypes, err := os.ReadFile(types)
		Expect(err).NotTo(HaveOccurred())
		Expect(cli.Make("manifests")).To(Succeed())
		commitProject()

		By("regenerating from PROJECT without the user's changes")
		opts := update.Update{FromBranch: "main", FromVersion: "v4.16.0", ToVersion: "v" + mockLatest}
		gock.New(helpers.BuildReleaseURL(opts.FromVersion)).Reply(200).BodyString(`#!/bin/sh
set -eu
test "$*" = "alpha generate"
cp -R "$OLD_SCAFFOLD/api" .
sed '/helm.kubebuilder.io\/v1-alpha:/d' PROJECT > PROJECT.new
mv PROJECT.new PROJECT
`)
		err = opts.Update()
		Expect(helpers.GitCmd(nil, "show", "main:PROJECT").Output()).To(Equal([]byte(original)))
		Expect(helpers.GitCmd(nil, "show", "main:"+types).Output()).To(Equal(originalTypes))
		Expect(helpers.GitCmd(nil, "show", "main:"+restoreTypes).Output()).To(ContainSubstring(marker))
		if multiversion {
			By("letting the target generator report its own build failure without guessing a storage version")
			Expect(os.ReadFile(os.Getenv("TARGET_PROJECT"))).To(Equal([]byte(original)))
			Expect(err).To(MatchError(ContainSubstring("failed to run alpha generate for version " + opts.ToVersion)))
			Expect(os.ReadFile(types)).NotTo(ContainSubstring(marker))
			Expect(os.ReadFile(restoreTypes)).NotTo(ContainSubstring(marker))
			return
		}

		By("keeping the user's markers and custom code through the three-way merge")
		Expect(err).NotTo(HaveOccurred())
		Expect(gock.IsDone()).To(BeTrue())
		Expect(os.ReadFile(types)).To(Equal(originalTypes))
		Expect(os.ReadFile(restoreTypes)).To(ContainSubstring(marker))
		Expect(os.ReadFile("PROJECT")).To(And(ContainSubstring("helm.kubebuilder.io/v2-alpha:"),
			Not(ContainSubstring("helm.kubebuilder.io/v1-alpha:"))))
		Expect(os.ReadFile(".github/workflows/test-chart.yml")).To(ContainSubstring("make helm"))
	},
		Entry("when the generated APIs each have a single version", false),
		Entry("when the generated APIs have multiple versions and no conversion webhook", true),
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
