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
	"go/types"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"
)

var ginkgoAnalyzer = &analysis.Analyzer{
	Name: "ginkgosuite",
	Doc:  "require Go tests to start a Ginkgo v2 suite with Gomega",
	Run:  checkGinkgoSuites,
}

// Like go test, accept Test itself and Test followed by any non-lowercase rune.
var goTestName = regexp.MustCompile(`^Test($|[^\p{Ll}])`)

func checkGinkgoSuites(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !strings.HasSuffix(pass.Fset.PositionFor(file.Pos(), false).Filename, "_test.go") {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !goTestName.MatchString(fn.Name.Name) {
				continue
			}
			sig := pass.TypesInfo.Defs[fn.Name].(*types.Func).Signature()
			if sig.Params().Len() != 1 || sig.Results().Len() != 0 || !isTestingT(sig.Params().At(0).Type()) {
				continue
			}
			if !isGinkgoSuite(pass.TypesInfo, fn.Body, sig.Params().At(0)) {
				pass.Reportf(fn.Name.Pos(), "testMustUseGinkgo: %s must contain only RegisterFailHandler(Fail) "+
					"followed by RunSpecs(t, ...). Move suite setup to BeforeSuite and write test cases as "+
					"Ginkgo specs with Gomega assertions", fn.Name.Name)
			}
		}
	}
	return nil, nil
}

func isTestingT(t types.Type) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing" && named.Obj().Name() == "T"
}

func isGinkgoSuite(info *types.Info, body *ast.BlockStmt, param *types.Var) bool {
	if body == nil || len(body.List) != 2 {
		return false
	}
	register := suiteCall(body.List[0])
	run := suiteCall(body.List[1])
	if register == nil || len(register.Args) != 1 || run == nil || len(run.Args) < 2 {
		return false
	}
	arg, ok := ast.Unparen(run.Args[0]).(*ast.Ident)
	return ok && info.Uses[arg] == param &&
		functionName(info, register.Fun) == "github.com/onsi/gomega.RegisterFailHandler" &&
		functionName(info, register.Args[0]) == "github.com/onsi/ginkgo/v2.Fail" &&
		functionName(info, run.Fun) == "github.com/onsi/ginkgo/v2.RunSpecs"
}

func suiteCall(stmt ast.Stmt) *ast.CallExpr {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, _ := ast.Unparen(expr.X).(*ast.CallExpr)
	return call
}

// Resolve both dot imports and qualified names, including import aliases.
func functionName(info *types.Info, expr ast.Expr) string {
	expr = ast.Unparen(expr)
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		expr = sel.Sel
	}
	id, _ := expr.(*ast.Ident)
	if fn, ok := info.Uses[id].(*types.Func); ok {
		return fn.FullName()
	}
	return ""
}
