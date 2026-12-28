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

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
)

const (
	exampleDomain       = "example.com"
	testIODomain        = "test.io"
	pluginGoKubebuilder = "go.kubebuilder.io/v4"
	pluginDeployImage   = "deploy-image.go.kubebuilder.io/v1-alpha"
)

var _ = DescribeTable("GetPluginKeyForConfig",
	func(pluginChain []string, expectedKey string) {
		Expect(plugin.GetPluginKeyForConfig(pluginChain, Plugin{})).To(Equal(expectedKey))
	},
	Entry("uses the plugin key when the plugin is listed directly",
		[]string{pluginGoKubebuilder, pluginDeployImage}, pluginDeployImage),
	Entry("uses the bundle key for a custom domain",
		[]string{pluginGoKubebuilder, "deploy-image.custom-domain/v1-alpha"}, "deploy-image.custom-domain/v1-alpha"),
	Entry("uses the bundle key for the Operator SDK domain",
		[]string{pluginGoKubebuilder, "deploy-image.operator-sdk.io/v1-alpha"}, "deploy-image.operator-sdk.io/v1-alpha"),
	Entry("falls back to the plugin key when the chain has no matching bundle",
		[]string{pluginGoKubebuilder}, pluginDeployImage),
	Entry("falls back to the plugin key when the bundle version differs",
		[]string{pluginGoKubebuilder, "deploy-image.custom-domain/v2-alpha"}, pluginDeployImage),
	Entry("falls back to the plugin key when the bundle base name differs",
		[]string{pluginGoKubebuilder, "other-plugin.custom-domain/v1-alpha"}, pluginDeployImage),
	Entry("uses the first matching bundle key",
		[]string{"deploy-image.bundle-a.example.com/v1-alpha", "deploy-image.bundle-b.example.com/v1-alpha"},
		"deploy-image.bundle-a.example.com/v1-alpha"),
)
