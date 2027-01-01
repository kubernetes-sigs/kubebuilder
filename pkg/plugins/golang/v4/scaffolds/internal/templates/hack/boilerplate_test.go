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

package hack_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"
	"github.com/spf13/afero"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4/scaffolds/internal/templates/hack"
)

func TestBoilerplate(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Boilerplate Template Suite")
}

var _ = Describe("Boilerplate", func() {
	DescribeTable("should omit the year and use only the supplied owner in built-in headers",
		func(license, owner string, expected types.GomegaMatcher) {
			fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
			bp := &hack.Boilerplate{License: license, Owner: owner}
			Expect(machinery.NewScaffold(fs).Execute(bp)).To(Succeed())
			header, err := afero.ReadFile(fs.FS, hack.DefaultBoilerplatePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(header)).To(expected)
		},
		Entry("default license", "", "", HavePrefix("/*\nCopyright.\n\nLicensed under the Apache License")),
		Entry("Apache 2.0 with an owner", "apache2", "Example Co",
			HavePrefix("/*\nCopyright Example Co.\n\nLicensed under the Apache License")),
		Entry("copyright only", "copyright", "", Equal("/*\nCopyright.\n*/")),
		Entry("copyright only with an owner", "copyright", "Example Co", Equal("/*\nCopyright Example Co.\n*/")),
	)

	It("should keep the literal YEAR placeholder in a custom header", func() {
		const custom = "/*\nCopyright YEAR Example Co.\n*/"
		fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
		bp := &hack.Boilerplate{HasCustomBoilerplate: true, CustomBoilerplateContent: custom}
		Expect(machinery.NewScaffold(fs).Execute(bp)).To(Succeed())
		header, err := afero.ReadFile(fs.FS, hack.DefaultBoilerplatePath)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(header)).To(Equal(custom))
	})
})
