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

package main

import (
	"path/filepath"
	"strconv"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestProjectRules(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Kubebuilder project rules")
}

var _ = Describe("Tests that use Kubebuilder", func() {
	It("reports Kubebuilder targets and allows helper programs", func() {
		checkTestContext(map[string]string{
			"github.com/onsi/gomega/gexec/build.go": `package gexec
func Build(packagePath string, args ...string) (string, error)
`,
			"sigs.k8s.io/kubebuilder/v4/build_test.go": `package main
import (
	"context"
	"os/exec"

	"github.com/onsi/gomega/gexec"
)

func builds(ctx context.Context) {
	const flag = "-trimpath"
	const helper = "./testdata/" + "helper"
	_ = exec.Command("go", "build", flag, helper).Run()
	_ = exec.CommandContext(ctx, "go", "install", flag, helper).Start()
	_ = exec.Command("go", "build", flag) // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "install", flag) // want "testBuildsKubebuilder"

	const output = "-o"
	_ = exec.Command("go", "build", output, "kubebuilder", helper)
	_ = exec.Command("go", "build", "-C", helper, ".")
	_ = exec.Command("go", "build", "./...") // want "testBuildsKubebuilder"
	_ = exec.Command("go", "-C", ".", "build", "./...") // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "-C", helper, "build", "./...")
	_ = exec.Command("go", "-C="+helper, "build")
	_ = exec.Command("go", "-C", helper+"/sub", "build", "..")
	_ = exec.Command("go", "build", "-C", helper, "../..") // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "--C=.", "install") // want "testBuildsKubebuilder"
	_, _ = gexec.Build(".", "-C", helper)
	_, _ = gexec.Build(helper, "-tags", "kubebuilder")
	_, _ = gexec.Build(".", flag) // want "testBuildsKubebuilder"

	_ = exec.Command("go", "run", "vars.go", "main.go") // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "run", "a.go", "b.go", "./main.go") // want "testBuildsKubebuilder"
	_ = exec.Command("go", "run", "helper.go", "--", "main.go")
	_ = exec.CommandContext(ctx, "go", "run", "helper.go", "arg", "main.go")
	_ = exec.Command("go", "run", helper, "main.go")
}
`,
			"sigs.k8s.io/kubebuilder/v4/pkg/sub/build_test.go": `package sub_test
import (
	"context"
	"os/exec"
	"strings"

	"github.com/onsi/gomega/gexec"
)

const module = "sigs.k8s.io/" + "kubebuilder/v4"

func builds(ctx context.Context, packages []string) {
	const pkg = "../.."
	const nativeDir = ` + strconv.Quote(filepath.FromSlash("../..")) + `
	_ = exec.Command("go", "build", pkg).Run() // want "testBuildsKubebuilder"
	_ = exec.Command("go", "build", "..\\..") // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "install", "..\\..\\...") // want "testBuildsKubebuilder"
	_ = exec.Command("go", "build", "..\\..\\hack\\lint")
	const target = "../" + ".."
	_, _ = exec.CommandContext(ctx, "go", "install", target).CombinedOutput() // want "testBuildsKubebuilder"
	_ = exec.Command("go", "build", packages[0], module) // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "run", "-tags", "integration", pkg).Run() // want "testBuildsKubebuilder"
	_ = exec.Command("go", "run", "-ldflags=-X main.v="+packages[0]+" -s", pkg) // want "testBuildsKubebuilder"

	_ = exec.Command("go", "build", "-C", pkg, ".") // want "testBuildsKubebuilder"
	_ = exec.Command("go", "-C", nativeDir, "build", ".") // want "testBuildsKubebuilder"
	_ = exec.CommandContext(ctx, "go", "build", "-C="+pkg) // want "testBuildsKubebuilder"
	_ = exec.Command("go", "--C", pkg, "run", "vars.go", "main.go") // want "testBuildsKubebuilder"
	_, _ = gexec.Build(".", "-C", pkg) // want "testBuildsKubebuilder"
	_, _ = gexec.Build(".", "-C", "..")
	_ = exec.Command("go", "build", "-C", pkg, "./helper")
	_ = exec.Command("go", "build", "..")
	_ = exec.CommandContext(ctx, "go", "run", "../main.go")
	_, _ = gexec.Build("..")
	_ = exec.CommandContext(ctx, "go", "run", "vars.go", "main.go")
	_ = exec.Command("go", "run", "./helper", pkg).Run()
	_ = exec.CommandContext(ctx, "go", "build", "-tags", strings.Join(packages, ","), "./helper")
	_ = exec.Command("go", "install", "-trimpath")
	_ = exec.Command("go", "build", ".")
	{
		const pkg = "./helper"
		_ = exec.CommandContext(ctx, "go", "build", pkg).Run()
	}
}
`,
		})
	})

	It("reports binary lookups, custom names, and commands run outside the test context", func() {
		checkTestContext(map[string]string{
			"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util/util.go": `package util
const KubebuilderBinName = "kubebuilder"
`,
			"sigs.k8s.io/kubebuilder/v4/test/e2e/utils/context.go": `package utils
import "os/exec"
type TestContext struct { BinaryName string }
func NewTestContext(name string, env ...string) (*TestContext, error)
func (*TestContext) Run(cmd *exec.Cmd) ([]byte, error)
func (*TestContext) RunKubebuilder(args ...string) ([]byte, error)
func (*TestContext) Init(args ...string) error
`,
			"sigs.k8s.io/kubebuilder/v4/main.go": `package main
import "os/exec"
func main() {
	_, _ = exec.LookPath("kubebuilder")
	_ = exec.Command("go", "build", ".")
}
`,
			"sigs.k8s.io/kubebuilder/v4/exec_test.go": `package main
import (
	"context"
	"os/exec"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

func commands(ctx context.Context, kbc *utils.TestContext, kubebuilder string) {
	_, _ = utils.NewTestContext("kubebuilder", "GO111MODULE=on") // want "testRunsKubebuilderByName"
	_, _ = utils.NewTestContext(kbc.BinaryName, "GO111MODULE=on") // want "testRunsKubebuilderByName"
	_, _ = utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on", "KUBECONFIG=/tmp/config")

	_, _ = exec.LookPath("kubebuilder") // want "testFindsKubebuilder"
	_, _ = exec.LookPath("./bin/kubebuilder") // want "testFindsKubebuilder"
	_, _ = exec.LookPath(util.KubebuilderBinName) // want "testFindsKubebuilder"
	_, _ = exec.LookPath(kbc.BinaryName) // want "testFindsKubebuilder"
	_, _ = exec.LookPath("helper")

	_ = exec.Command("kubebuilder", "init") // want "testRunsKubebuilderByName"
	_ = exec.Command("./bin/kubebuilder", "version") // want "testRunsKubebuilderByName"
	_ = exec.CommandContext(ctx, "/usr/local/bin/kubebuilder", "version") // want "testRunsKubebuilderByName"
	_ = exec.Command("./bin/kubebuilder.exe", "version") // want "testRunsKubebuilderByName"
	_ = exec.Command("./bin/kubebuilder-helper", "version")
	_ = exec.CommandContext(ctx, "/tmp/kubebuilder/bin/plugin")
	_ = exec.CommandContext(ctx, kubebuilder).Run() // want "testRunsKubebuilderByName"

	cmd := exec.Command(kbc.BinaryName, "init") // want "testRunsKubebuilderDirectly"
	_, _ = kbc.Run(cmd)
	_ = exec.Command(util.KubebuilderBinName, "init").Run() // want "testRunsKubebuilderDirectly"
	_ = exec.CommandContext(ctx, util.KubebuilderBinName).Start() // want "testRunsKubebuilderDirectly"
	_, _ = kbc.Run(exec.Command(kbc.BinaryName, "version")) // want "testRunsKubebuilderDirectly"
	_ = kbc.Init("--domain", "example.com")
	_, _ = kbc.RunKubebuilder("alpha", "generate", "--help")
	_, _ = kbc.Run(exec.Command("git", "status"))
	_ = exec.Command("helper").Run()
}
`,
		})
	})
})

func checkTestContext(files map[string]string) {
	GinkgoHelper()
	dir, cleanup, err := analysistest.WriteFiles(files)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(cleanup)
	analysistest.Run(GinkgoT(), dir, testContextAnalyzer, "sigs.k8s.io/kubebuilder/v4/...")
}
