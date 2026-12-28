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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/tools/go/analysis/analysistest"
)

var _ = Describe("Ginkgo suite entry points", func() {
	It("allows Ginkgo and Gomega bootstraps and reports standalone Go tests", func() {
		dir, cleanup, err := analysistest.WriteFiles(map[string]string{
			"github.com/onsi/ginkgo/v2/ginkgo.go": `package ginkgo
func Fail(message string, skip ...int)
func RunSpecs(t any, description string, args ...any) bool
`,
			"github.com/onsi/gomega/gomega.go": `package gomega
func RegisterFailHandler(handler func(string, ...int))
`,
			"example/helper.go": `package example
import "testing"

func TestHelper(t *testing.T) {}
`,
			"example/suite_test.go": `package example
import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestSuite(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Example")
}

func Test(*testing.T) {} // want "testMustUseGinkgo"
func Test_Something(t *testing.T) { // want "testMustUseGinkgo"
	t.Run("case", func(t *testing.T) { t.Error("failure") })
}
func TestMissingHandler(t *testing.T) { // want "testMustUseGinkgo"
	RunSpecs(t, "Example")
}
func TestSetup(t *testing.T) { // want "TestSetup must contain only RegisterFailHandler.*RunSpecs.*BeforeSuite"
	RegisterFailHandler(Fail)
	t.Setenv("MODE", "test")
	RunSpecs(t, "Example")
}
func TestMixed(t *testing.T) { // want "testMustUseGinkgo"
	RegisterFailHandler(Fail)
	t.Run("case", func(t *testing.T) {})
	RunSpecs(t, "Example")
}

type helper struct{}
func (helper) TestMethod(t *testing.T) {}
func Testhelper(t *testing.T) {}
func TestMain(m *testing.M) {}
func BenchmarkExample(b *testing.B) {}
`,
			"example/external_test.go": `package example_test
import (
	tt "testing"

	g "github.com/onsi/ginkgo/v2"
	omega "github.com/onsi/gomega"
)

func TestExternal(test *tt.T) {
	omega.RegisterFailHandler(g.Fail)
	g.RunSpecs(test, "Example", "options")
}

func TestPlain(t *tt.T) {} // want "testMustUseGinkgo"
func TestWrongArgument(t *tt.T) { // want "testMustUseGinkgo"
	omega.RegisterFailHandler(g.Fail)
	g.RunSpecs(nil, "Example")
}
func TestLocalHandler(t *tt.T) { // want "testMustUseGinkgo"
	omega.RegisterFailHandler(Fail)
	g.RunSpecs(t, "Example")
}
func TestLocalRunner(t *tt.T) { // want "testMustUseGinkgo"
	omega.RegisterFailHandler(g.Fail)
	RunSpecs(t, "Example")
}
func Fail(message string, skip ...int) {}
func RunSpecs(t *tt.T, description string) {}
`,
		})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(cleanup)
		analysistest.Run(GinkgoT(), dir, ginkgoAnalyzer, "example")
	})
})
