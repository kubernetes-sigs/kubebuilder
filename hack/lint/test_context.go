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
	"go/ast"
	"go/constant"
	"go/types"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

var testContextAnalyzer = &analysis.Analyzer{
	Name: "testcontext",
	Doc:  "check that tests use Kubebuilder through the test context",
	Run:  checkTests,
}

func checkTests(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !strings.HasSuffix(pass.Fset.PositionFor(file.Pos(), false).Filename, "_test.go") {
			continue
		}
		for node := range ast.Preorder(file) {
			if call, ok := node.(*ast.CallExpr); ok {
				checkCall(pass, call)
			}
		}
	}
	return nil, nil
}

func checkCall(pass *analysis.Pass, call *ast.CallExpr) {
	info := pass.TypesInfo
	fn := typeutil.StaticCallee(info, call)
	if fn == nil || len(call.Args) == 0 {
		return
	}
	const buildMessage = `testBuildsKubebuilder: use utils.NewTestContext(util.KubebuilderBinName, ` +
		`"GO111MODULE=on") instead of building Kubebuilder in a test`
	args := call.Args
	switch fn.FullName() {
	case "sigs.k8s.io/kubebuilder/v4/test/e2e/utils.NewTestContext":
		if info.Types[args[0]].Value == nil || !isTestContextName(info, args[0]) {
			pass.Reportf(call.Pos(), "testRunsKubebuilderByName: pass util.KubebuilderBinName to utils.NewTestContext")
		}
		return
	case "os/exec.LookPath":
		if isBinary(info, args[0]) || isTestContextName(info, args[0]) {
			pass.Reportf(call.Pos(), "testFindsKubebuilder: get the Kubebuilder binary from utils.NewTestContext")
		}
		return
	case "github.com/onsi/gomega/gexec.Build":
		// gexec.Build takes the package first and the build flags after it.
		_, dir := buildDirectory(info, args[1:], pass.Pkg.Path())
		if isKubebuilder(info, args[0], dir, false) {
			pass.Reportf(call.Pos(), buildMessage)
		}
		return
	case "os/exec.CommandContext":
		args = args[1:]
	case "os/exec.Command":
	default:
		return
	}
	if len(args) == 0 {
		return
	}
	if stringValue(info, args[0]) == "go" {
		if buildsKubebuilder(info, args[1:], pass.Pkg.Path()) {
			pass.Reportf(call.Pos(), buildMessage)
		}
		return
	}
	if isTestContextName(info, args[0]) {
		pass.Reportf(call.Pos(), "testRunsKubebuilderDirectly: use a test context method such as RunKubebuilder")
		return
	}
	if isBinary(info, args[0]) {
		pass.Reportf(call.Pos(), "testRunsKubebuilderByName: run Kubebuilder through the test context")
	}
}

func isTestContextName(info *types.Info, expr ast.Expr) bool {
	name, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	obj := info.Uses[name.Sel]
	if obj == nil || obj.Pkg() == nil {
		return false
	}
	switch obj.Name() {
	case "KubebuilderBinName":
		return obj.Pkg().Path() == "sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	case "BinaryName":
		return obj.Pkg().Path() == "sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
	}
	return false
}

func stringValue(info *types.Info, expr ast.Expr) string {
	if v := info.Types[expr].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v)
	}
	return ""
}

func isBinary(info *types.Info, expr ast.Expr) bool {
	if info.Types[expr].Value != nil {
		name := filepath.Base(stringValue(info, expr))
		return name == "kubebuilder" || name == "kubebuilder.exe"
	}
	// Keep the name check for targets computed at runtime.
	var name string
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		name = x.Name
	case *ast.SelectorExpr:
		name = x.Sel.Name
	}
	return strings.Contains(name, "Kubebuilder") || strings.Contains(name, "kubebuilder")
}
