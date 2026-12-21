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

package golang

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var _ = Describe("HasDeployImageResource", func() {
	var (
		projectConfig config.Config
		captain       resource.GVK
	)

	// recordDeployImageResource stores the resource as the deploy-image plugin does, with its options.
	recordDeployImageResource := func(key string, gvk resource.GVK) {
		Expect(projectConfig.EncodePluginConfig(key, map[string]any{
			"resources": []map[string]any{{
				"group": gvk.Group, "domain": gvk.Domain, "version": gvk.Version, "kind": gvk.Kind,
				"options": map[string]any{"image": "memcached:1.6"},
			}},
		})).To(Succeed())
	}

	BeforeEach(func() {
		projectConfig = cfgv3.New()
		captain = resource.GVK{Group: "cache", Domain: "my.domain", Version: "v1alpha1", Kind: "Captain"}
	})

	It("should be false when the project has no deploy-image configuration", func() {
		Expect(HasDeployImageResource(projectConfig, captain)).To(BeFalse())
	})

	It("should be true for a resource recorded under the deploy-image key", func() {
		recordDeployImageResource("deploy-image.go.kubebuilder.io/v1-alpha", captain)

		Expect(HasDeployImageResource(projectConfig, captain)).To(BeTrue())
	})

	It("should be false for another kind", func() {
		recordDeployImageResource("deploy-image.go.kubebuilder.io/v1-alpha", captain)

		sailor := captain
		sailor.Kind = "Sailor"
		Expect(HasDeployImageResource(projectConfig, sailor)).To(BeFalse())
	})

	It("should be false for the same group, version and kind in another domain", func() {
		recordDeployImageResource("deploy-image.go.kubebuilder.io/v1-alpha", captain)

		external := captain
		external.Domain = "external.io"
		Expect(HasDeployImageResource(projectConfig, external)).To(BeFalse())
	})

	It("should be true for a resource recorded under the key of a bundle in the plugin chain", func() {
		Expect(projectConfig.SetPluginChain([]string{"go.kubebuilder.io/v4", "deploy-image.my-domain/v1-alpha"})).
			To(Succeed())
		recordDeployImageResource("deploy-image.my-domain/v1-alpha", captain)

		Expect(HasDeployImageResource(projectConfig, captain)).To(BeTrue())
	})
})
