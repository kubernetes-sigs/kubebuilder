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
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	rootPackage = regexp.MustCompile(`^sigs\.k8s\.io/kubebuilder/v[0-9]+(_test)?$`)
	modulePath  = regexp.MustCompile(`^(sigs\.k8s\.io/)?kubebuilder(/v[0-9]+)?$`)
)

type buildDir struct {
	pkg      string
	explicit bool
}

func buildsKubebuilder(info *types.Info, args []ast.Expr, pkg string) bool {
	// Go accepts -C immediately before or after the subcommand.
	rest, dir := buildDirectory(info, args, pkg)
	if len(rest) == 0 {
		return false
	}
	command := stringValue(info, rest[0])
	run := command == "run"
	if !run && command != "build" && command != "install" {
		return false
	}
	flags := rest[1:]
	if !dir.explicit {
		flags, dir = buildDirectory(info, flags, pkg)
	}
	targets := buildTargets(info, flags)
	if run {
		targets = runTargets(info, targets)
	} else if len(targets) == 0 {
		return rootPackage.MatchString(dir.pkg)
	}
	for _, target := range targets {
		if isKubebuilder(info, target, dir, !run) {
			return true
		}
	}
	return false
}

// go run consumes one package or a list of Go files before the program arguments.
func runTargets(info *types.Info, args []ast.Expr) []ast.Expr {
	for i, arg := range args {
		if !strings.HasSuffix(stringValue(info, arg), ".go") {
			return args[:max(1, i)]
		}
	}
	return args
}

func buildDirectory(info *types.Info, args []ast.Expr, pkg string) ([]ast.Expr, buildDir) {
	if len(args) == 0 {
		return args, buildDir{pkg: pkg}
	}
	name, dir, inline := strings.Cut(flagArgument(info, args[0]), "=")
	if name != "-C" && name != "--C" {
		return args, buildDir{pkg: pkg}
	}
	args = args[1:]
	if !inline {
		if len(args) == 0 {
			return nil, buildDir{explicit: true}
		}
		dir = stringValue(info, args[0])
		args = args[1:]
	}
	if dir == "" || filepath.IsAbs(dir) {
		return args, buildDir{explicit: true}
	}
	return args, buildDir{pkg: path.Join(pkg, filepath.ToSlash(dir)), explicit: true}
}

// Recognize inline flags such as "-o="+dir+"/binary" without guessing the value.
func flagArgument(info *types.Info, expr ast.Expr) string {
	if info.Types[expr].Value != nil {
		return stringValue(info, expr)
	}
	for {
		add, ok := ast.Unparen(expr).(*ast.BinaryExpr)
		if !ok {
			return ""
		}
		expr = add.X
		if name, _, found := strings.Cut(stringValue(info, expr), "="); found {
			return name + "="
		}
	}
}

// buildTargets skips Go build flags and their values.
func buildTargets(info *types.Info, args []ast.Expr) []ast.Expr {
	for len(args) > 0 {
		arg := flagArgument(info, args[0])
		if arg == "--" {
			return args[1:]
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			break
		}
		args = args[1:]
		name, _, inline := strings.Cut(strings.TrimPrefix(arg[1:], "-"), "=")
		if inline {
			continue
		}
		switch name {
		case "asmflags", "buildmode", "compiler", "covermode", "coverpkg", "exec", "gccgoflags",
			"gcflags", "installsuffix", "ldflags", "mod", "modfile", "o", "overlay", "p", "pgo",
			"pkgdir", "tags", "toolexec":
			if len(args) > 0 {
				args = args[1:]
			}
		}
	}
	return args
}

func isKubebuilder(info *types.Info, expr ast.Expr, dir buildDir, allowSets bool) bool {
	if info.Types[expr].Value == nil {
		return isBinary(info, expr)
	}
	target, _, _ := strings.Cut(stringValue(info, expr), "@")
	// Go accepts backslashes in package patterns on every platform.
	if strings.HasSuffix(target, ".go") {
		target = filepath.ToSlash(target)
	} else {
		target = strings.ReplaceAll(target, `\`, "/")
	}
	if allowSets {
		switch target {
		case "all", "...", "sigs.k8s.io/...":
			return true
		}
		target = strings.TrimSuffix(target, "/...")
	}
	if modulePath.MatchString(target) {
		return true
	}
	target = strings.TrimSuffix(target, "/main.go")
	if target == "main.go" {
		target = "."
	}
	return dir.pkg != "" && strings.HasPrefix(target, ".") && rootPackage.MatchString(path.Join(dir.pkg, target))
}
