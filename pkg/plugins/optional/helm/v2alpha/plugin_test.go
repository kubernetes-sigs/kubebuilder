/*
Copyright 2025 The Kubernetes Authors.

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

package v2alpha

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
)

var _ = Describe("Plugin", func() {
	var p Plugin

	BeforeEach(func() {
		p = Plugin{}
	})

	Context("the plugin name", func() {
		It("should be helm.kubebuilder.io", func() {
			Expect(p.Name()).To(Equal("helm.kubebuilder.io"))
		})
	})

	Context("the plugin version", func() {
		It("should be 2-alpha", func() {
			version := p.Version()
			Expect(version.Number).To(Equal(2))
			Expect(version.Stage.String()).To(Equal("alpha"))
		})
	})

	Context("the supported project versions", func() {
		It("should support project version 3", func() {
			versions := p.SupportedProjectVersions()
			expectedVersion := config.Version{Number: 3}
			Expect(versions).To(ContainElement(expectedVersion))
		})
	})

	Context("the edit subcommand", func() {
		It("should be provided", func() {
			subcommand := p.GetEditSubcommand()
			Expect(subcommand).NotTo(BeNil())
		})
	})

	Context("the deprecation warning", func() {
		It("should be empty since v2-alpha is not deprecated", func() {
			warning := p.DeprecationWarning()
			Expect(warning).To(BeEmpty())
		})
	})
})
