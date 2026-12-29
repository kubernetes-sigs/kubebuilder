/*
Copyright 2020 The Kubernetes Authors.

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

package resource

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Resource", func() {
	const (
		group         = "group"
		domain        = "test.io"
		version       = "v1"
		kind          = "Kind"
		plural        = "kinds"
		v1beta1       = "v1beta1"
		invalidPlural = "plural"
	)

	var (
		gvk GVK
		res Resource
	)

	BeforeEach(func() {
		gvk = GVK{
			Group:   group,
			Domain:  domain,
			Version: version,
			Kind:    kind,
		}
		res = Resource{
			GVK:    gvk,
			Plural: plural,
		}
	})

	Context("Validate", func() {
		It("should succeed for a valid Resource", func() {
			Expect(res.Validate()).To(Succeed())
		})

		It("should succeed with empty API", func() {
			Expect(Resource{GVK: gvk, Plural: plural, API: &API{}}.Validate()).To(Succeed())
		})

		It("should succeed with empty Webhooks", func() {
			Expect(Resource{GVK: gvk, Plural: plural, Webhooks: &Webhooks{}}.Validate()).To(Succeed())
		})

		It("should succeed with nil API", func() {
			Expect(Resource{GVK: gvk, Plural: plural, API: nil}.Validate()).To(Succeed())
		})

		It("should succeed with nil Webhooks", func() {
			Expect(Resource{GVK: gvk, Plural: plural, Webhooks: nil}.Validate()).To(Succeed())
		})

		It("should fail for invalid Plural with specific error", func() {
			r := Resource{GVK: gvk, Plural: "Plural"}
			err := r.Validate()
			Expect(err).NotTo(Succeed())
			Expect(err.Error()).To(ContainSubstring("invalid Plural"))
		})

		It("should fail for invalid API with wrapped error", func() {
			r := Resource{GVK: gvk, Plural: plural, API: &API{CRDVersion: "1"}}
			err := r.Validate()
			Expect(err).NotTo(Succeed())
			Expect(err.Error()).To(ContainSubstring("invalid API"))
		})

		It("should fail for invalid Webhooks with wrapped error", func() {
			r := Resource{GVK: gvk, Plural: plural, Webhooks: &Webhooks{WebhookVersion: "1"}}
			err := r.Validate()
			Expect(err).NotTo(Succeed())
			Expect(err.Error()).To(ContainSubstring("invalid Webhooks"))
		})

		DescribeTable("should fail for invalid Resources",
			func(res Resource) { Expect(res.Validate()).NotTo(Succeed()) },
			// Ensure that the rest of the fields are valid to check each part
			Entry("invalid GVK", Resource{GVK: GVK{}, Plural: invalidPlural}),
			Entry("invalid Plural", Resource{GVK: gvk, Plural: "Plural"}),
			Entry("invalid API", Resource{GVK: gvk, Plural: invalidPlural, API: &API{CRDVersion: "1"}}),
			Entry("invalid Webhooks", Resource{GVK: gvk, Plural: invalidPlural, Webhooks: &Webhooks{WebhookVersion: "1"}}),
		)

		DescribeTable("should succeed for valid Paths",
			func(p string) {
				Expect(Resource{GVK: gvk, Plural: plural, Path: p}.Validate()).To(Succeed())
			},
			Entry("empty path (partial resource)", ""),
			Entry("simple relative path", "api/v1"),
			Entry("full module import path", "github.com/org/repo/api/v1"),
			Entry("mixed-case import path", "GitHub.com/Org/Repo/api/v1"),
			Entry("versioned domain", "gopkg.in/yaml.v3"),
			Entry("multi-segment path with hyphen", "github.com/my-org/my-repo/api/v1"),
			Entry("k8s core path", "k8s.io/api/core/v1"),
		)

		DescribeTable("should succeed for valid external Paths",
			func(p string) {
				Expect(Resource{GVK: gvk, Plural: plural, External: true, Path: p}.Validate()).To(Succeed())
			},
			Entry("full module import path", "github.com/org/repo/api/v1"),
			Entry("k8s core path", "k8s.io/api/core/v1"),
		)

		DescribeTable("should fail for invalid Paths",
			func(p, message string) {
				err := Resource{GVK: gvk, Plural: plural, Path: p}.Validate()
				Expect(err).NotTo(Succeed())
				Expect(err.Error()).To(ContainSubstring("invalid Path"))
				Expect(err.Error()).To(ContainSubstring(message))
			},
			Entry("absolute filesystem path", "/absolute/path", "empty path element"),
			Entry("path traversal", "../traversal", `invalid path element ".."`),
			Entry("double slash", "a//b", "double slash"),
			Entry("trailing slash", "path/", "trailing slash"),
		)

		DescribeTable("should fail for invalid external Paths",
			func(p, message string) {
				err := Resource{GVK: gvk, Plural: plural, External: true, Path: p}.Validate()
				Expect(err).NotTo(Succeed())
				Expect(err.Error()).To(ContainSubstring("invalid Path"))
				Expect(err.Error()).To(ContainSubstring(message))
			},
			Entry("empty path", "", "external resources must specify a path"),
			Entry("bare domain", "example.com", "must include a package sub-path"),
			Entry("absolute filesystem path", "/absolute/path", "must be a valid Go import path"),
			Entry("relative package path", "api/v1", "must be a fully-qualified Go import path"),
			Entry("leading-dot pseudo-domain", ".com/api/v1", "must be a fully-qualified Go import path"),
			Entry("module version in path", "github.com/org/repo@v1.0.0", "version specifiers belong in the module field"),
		)
	})

	Context("compound field", func() {
		const (
			safeDomain    = "testio"
			groupVersion  = group + version
			domainVersion = safeDomain + version
			safeGroup     = "mygroup"
			safeAlias     = safeGroup + version
		)

		var (
			resNoGroup     Resource
			resNoDomain    Resource
			resHyphenGroup Resource
			resDotGroup    Resource
		)

		BeforeEach(func() {
			resNoGroup = Resource{
				GVK: GVK{
					// Empty group
					Domain:  domain,
					Version: version,
					Kind:    kind,
				},
			}
			resNoDomain = Resource{
				GVK: GVK{
					Group: group,
					// Empty domain
					Version: version,
					Kind:    kind,
				},
			}
			resHyphenGroup = Resource{
				GVK: GVK{
					Group:   "my-group",
					Domain:  domain,
					Version: version,
					Kind:    kind,
				},
			}
			resDotGroup = Resource{
				GVK: GVK{
					Group:   "my.group",
					Domain:  domain,
					Version: version,
					Kind:    kind,
				},
			}
		})

		DescribeTable("PackageName should return the correct string",
			func(getRes func() Resource, expected string) {
				Expect(getRes().PackageName()).To(Equal(expected))
			},
			Entry("fully qualified resource", func() Resource { return res }, group),
			Entry("empty group name", func() Resource { return resNoGroup }, safeDomain),
			Entry("empty domain", func() Resource { return resNoDomain }, group),
			Entry("hyphen-containing group", func() Resource { return resHyphenGroup }, safeGroup),
			Entry("dot-containing group", func() Resource { return resDotGroup }, safeGroup),
		)

		DescribeTable("ImportAlias",
			func(getRes func() Resource, expected string) {
				Expect(getRes().ImportAlias()).To(Equal(expected))
			},
			Entry("fully qualified resource", func() Resource { return res }, groupVersion),
			Entry("empty group name", func() Resource { return resNoGroup }, domainVersion),
			Entry("empty domain", func() Resource { return resNoDomain }, groupVersion),
			Entry("hyphen-containing group", func() Resource { return resHyphenGroup }, safeAlias),
			Entry("dot-containing group", func() Resource { return resDotGroup }, safeAlias),
		)
	})

	Context("part check", func() {
		Context("HasAPI", func() {
			It("should return true if the API is scaffolded", func() {
				Expect(Resource{API: &API{CRDVersion: "v1"}}.HasAPI()).To(BeTrue())
			})

			DescribeTable("should return false if the API is not scaffolded",
				func(res Resource) { Expect(res.HasAPI()).To(BeFalse()) },
				Entry("nil API", Resource{API: nil}),
				Entry("empty CRD version", Resource{API: &API{}}),
			)
		})

		Context("HasController", func() {
			It("should return true if the controller is scaffolded", func() {
				Expect(Resource{Controller: true}.HasController()).To(BeTrue())
			})

			It("should return false if the controller is not scaffolded", func() {
				Expect(Resource{Controller: false}.HasController()).To(BeFalse())
			})
		})

		Context("HasControllerWithName", func() {
			const (
				defaultName = "captain"
				otherName   = "captain-backup"
			)

			DescribeTable("should report whether the resource has a controller with the name",
				func(res Resource, name string, want bool) {
					res.Kind = "Captain"

					Expect(res.HasControllerWithName(name)).To(Equal(want))
				},
				Entry("for the default name of a legacy controller", Resource{Controller: true}, defaultName, true),
				Entry("for a listed name", Resource{Controllers: &Controllers{{Name: otherName}}}, otherName, true),
				Entry("for the default name beside a listed name",
					Resource{Controller: true, Controllers: &Controllers{{Name: otherName}}}, defaultName, true),
				Entry("for a name the resource does not have",
					Resource{Controllers: &Controllers{{Name: defaultName}}}, otherName, false),
				Entry("for a resource with no controller", Resource{}, defaultName, false),
			)
		})
		Context("ControllerCollides", func() {
			const (
				sailorKind = "Sailor"
				backupName = "backup"
			)

			DescribeTable("should report whether 2 controllers generate the same file or reconciler in 1 package",
				func(name string, other Resource, otherName string, multiGroup, want bool) {
					captain := Resource{GVK: GVK{Group: group, Domain: domain, Version: version, Kind: "Captain"}}

					Expect(captain.ControllerCollides(name, other, otherName, multiGroup)).To(Equal(want))
				},
				Entry("for the same name, which gives the same file", backupName,
					Resource{GVK: GVK{Group: group, Domain: domain, Version: version, Kind: sailorKind}}, backupName, false, true),
				Entry("for 2 files that give the same reconciler", "my-kind",
					Resource{GVK: GVK{Group: group, Domain: domain, Version: version, Kind: "MyKind"}}, "mykind", false, true),
				Entry("for a name that gives another kind's default reconciler", "sailor",
					Resource{GVK: GVK{Group: group, Domain: domain, Version: version, Kind: sailorKind}}, "sailor", false, true),
				Entry("for different names and reconcilers", "captain",
					Resource{GVK: GVK{Group: group, Domain: domain, Version: version, Kind: sailorKind}}, "sailor", false, false),
				Entry("for the same name in 2 groups of a multigroup project", backupName,
					Resource{GVK: GVK{Group: "ship", Domain: domain, Version: version, Kind: sailorKind}}, backupName, true, false),
				Entry("for the same name in 2 groups of a single-group project", backupName,
					Resource{GVK: GVK{Group: "ship", Domain: domain, Version: version, Kind: sailorKind}}, backupName, false, true),
			)
		})

		Context("HasDefaultingWebhook", func() {
			It("should return true if the defaulting webhook is scaffolded", func() {
				Expect(Resource{Webhooks: &Webhooks{Defaulting: true}}.HasDefaultingWebhook()).To(BeTrue())
			})

			DescribeTable("should return false if the defaulting webhook is not scaffolded",
				func(res Resource) { Expect(res.HasDefaultingWebhook()).To(BeFalse()) },
				Entry("nil webhooks", Resource{Webhooks: nil}),
				Entry("no defaulting", Resource{Webhooks: &Webhooks{Defaulting: false}}),
			)
		})

		Context("HasValidationWebhook", func() {
			It("should return true if the validation webhook is scaffolded", func() {
				Expect(Resource{Webhooks: &Webhooks{Validation: true}}.HasValidationWebhook()).To(BeTrue())
			})

			DescribeTable("should return false if the validation webhook is not scaffolded",
				func(res Resource) { Expect(res.HasValidationWebhook()).To(BeFalse()) },
				Entry("nil webhooks", Resource{Webhooks: nil}),
				Entry("no validation", Resource{Webhooks: &Webhooks{Validation: false}}),
			)
		})

		Context("HasConversionWebhook", func() {
			It("should return true if the conversion webhook is scaffolded", func() {
				Expect(Resource{Webhooks: &Webhooks{Conversion: true}}.HasConversionWebhook()).To(BeTrue())
			})

			DescribeTable("should return false if the conversion webhook is not scaffolded",
				func(res Resource) { Expect(res.HasConversionWebhook()).To(BeFalse()) },
				Entry("nil webhooks", Resource{Webhooks: nil}),
				Entry("no conversion", Resource{Webhooks: &Webhooks{Conversion: false}}),
			)
		})

		Context("IsRegularPlural", func() {
			It("should return true if the regular plural form is used", func() {
				Expect(res.IsRegularPlural()).To(BeTrue())
			})

			It("should return false if an irregular plural form is used", func() {
				Expect(Resource{GVK: gvk, Plural: "types"}.IsRegularPlural()).To(BeFalse())
			})
		})

		Context("IsExternal", func() {
			It("should return true if the resource is external", func() {
				Expect(Resource{External: true}.IsExternal()).To(BeTrue())
			})

			It("should return false if the resource is not external", func() {
				Expect(Resource{External: false}.IsExternal()).To(BeFalse())
			})
		})
	})

	Context("Copy", func() {
		const (
			path           = "api/v1"
			crdVersion     = "v1"
			webhookVersion = "v1"
		)

		BeforeEach(func() {
			res = Resource{
				GVK:    gvk,
				Plural: plural,
				Path:   path,
				API: &API{
					CRDVersion: crdVersion,
					Namespaced: true,
				},
				Controller: true,
				Webhooks: &Webhooks{
					WebhookVersion: webhookVersion,
					Defaulting:     true,
					Validation:     true,
					Conversion:     true,
				},
			}
		})

		It("should return an exact copy", func() {
			other := res.Copy()
			Expect(other.Group).To(Equal(res.Group))
			Expect(other.Domain).To(Equal(res.Domain))
			Expect(other.Version).To(Equal(res.Version))
			Expect(other.Kind).To(Equal(res.Kind))
			Expect(other.Plural).To(Equal(res.Plural))
			Expect(other.Path).To(Equal(res.Path))
			Expect(other.API).NotTo(BeNil())
			Expect(other.API.CRDVersion).To(Equal(res.API.CRDVersion))
			Expect(other.API.Namespaced).To(Equal(res.API.Namespaced))
			Expect(other.Controller).To(Equal(res.Controller))
			Expect(other.Webhooks).NotTo(BeNil())
			Expect(other.Webhooks.WebhookVersion).To(Equal(res.Webhooks.WebhookVersion))
			Expect(other.Webhooks.Defaulting).To(Equal(res.Webhooks.Defaulting))
			Expect(other.Webhooks.Validation).To(Equal(res.Webhooks.Validation))
			Expect(other.Webhooks.Conversion).To(Equal(res.Webhooks.Conversion))
			Expect(other.Webhooks.Spoke).To(Equal(res.Webhooks.Spoke))
		})

		It("modifying the copy should not affect the original", func() {
			other := res.Copy()
			other.Group = "group2"
			other.Domain = "other.domain"
			other.Version = "v2"
			other.Kind = "kind2"
			other.Plural = "kind2s"
			other.Path = "api/v2"
			other.API.CRDVersion = v1beta1
			other.API.Namespaced = false
			other.API = nil // Change fields before changing pointer
			other.Controller = false
			other.Webhooks.WebhookVersion = v1beta1
			other.Webhooks.Defaulting = false
			other.Webhooks.Validation = false
			other.Webhooks.Conversion = false
			other.Webhooks = nil // Change fields before changing pointer

			Expect(res.Group).To(Equal(group))
			Expect(res.Domain).To(Equal(domain))
			Expect(res.Version).To(Equal(version))
			Expect(res.Kind).To(Equal(kind))
			Expect(res.Plural).To(Equal(plural))
			Expect(res.Path).To(Equal(path))
			Expect(res.API).NotTo(BeNil())
			Expect(res.API.CRDVersion).To(Equal(crdVersion))
			Expect(res.API.Namespaced).To(BeTrue())
			Expect(res.Controller).To(BeTrue())
			Expect(res.Webhooks).NotTo(BeNil())
			Expect(res.Webhooks.WebhookVersion).To(Equal(webhookVersion))
			Expect(res.Webhooks.Defaulting).To(BeTrue())
			Expect(res.Webhooks.Validation).To(BeTrue())
			Expect(res.Webhooks.Conversion).To(BeTrue())
		})

		It("should not share the controller list with the copy", func() {
			res.Controllers = &Controllers{{Name: "captain"}, {Name: "captain-backup"}}

			other := res.Copy()
			(*other.Controllers)[0].Name = "changed"
			Expect(other.Controllers.AddController("captain-nightly")).To(Succeed())
			other.Controllers = nil

			Expect(res.Controllers).To(Equal(&Controllers{{Name: "captain"}, {Name: "captain-backup"}}))
		})
	})

	Context("Update", func() {
		var r, other Resource

		It("should fail for nil objects", func() {
			var nilResource *Resource
			Expect(nilResource.Update(other)).NotTo(Succeed())
		})

		It("should fail for different GVKs", func() {
			r = Resource{GVK: gvk}
			other = Resource{
				GVK: GVK{
					Group:   group,
					Domain:  domain,
					Version: version,
					Kind:    "OtherKind",
				},
			}
			Expect(r.Update(other)).NotTo(Succeed())
		})

		It("should fail for different Plurals", func() {
			r = Resource{
				GVK:    gvk,
				Plural: plural,
			}
			other = Resource{
				GVK:    gvk,
				Plural: "types",
			}
			Expect(r.Update(other)).NotTo(Succeed())
		})

		It("should work for a new path", func() {
			const path = "api/v1"
			r = Resource{GVK: gvk}
			other = Resource{
				GVK:  gvk,
				Path: path,
			}
			Expect(r.Update(other)).To(Succeed())
			Expect(r.Path).To(Equal(path))
		})

		It("should fail for different Paths", func() {
			r = Resource{
				GVK:  gvk,
				Path: "api/v1",
			}
			other = Resource{
				GVK:  gvk,
				Path: "apis/group/v1",
			}
			Expect(r.Update(other)).NotTo(Succeed())
		})

		Context("API", func() {
			It("should work with nil APIs", func() {
				r = Resource{GVK: gvk}
				other = Resource{
					GVK: gvk,
					API: &API{CRDVersion: v1},
				}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.API).NotTo(BeNil())
				Expect(r.API.CRDVersion).To(Equal(v1))
			})

			It("should fail if API.Update fails", func() {
				r = Resource{
					GVK: gvk,
					API: &API{CRDVersion: v1},
				}
				other = Resource{
					GVK: gvk,
					API: &API{CRDVersion: v1beta1},
				}
				Expect(r.Update(other)).NotTo(Succeed())
			})

			// The rest of the cases are tested in API.Update
		})

		// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
		// and is kept only for backwards compatibility.
		Context("legacy Controller flag", func() {
			It("should record the controller if provided and not previously set", func() {
				r = Resource{GVK: gvk}
				other = Resource{
					GVK:        gvk,
					Controller: true,
				}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.HasController()).To(BeTrue())
				Expect(r.Controller).To(BeTrue())
				Expect(r.Controllers).To(BeNil())

				Expect(r.Migrate()).To(Succeed())
				Expect(r.Controller).To(BeFalse())
				Expect(r.GetControllerNames()).To(Equal([]string{strings.ToLower(kind)}))
			})

			It("should keep the controller if previously set", func() {
				r = Resource{
					GVK:        gvk,
					Controller: true,
				}

				By("not providing it")
				other = Resource{GVK: gvk}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.HasController()).To(BeTrue())
				Expect(r.Controller).To(BeTrue())
				Expect(r.GetControllerNames()).To(Equal([]string{strings.ToLower(kind)}))

				By("providing it")
				other = Resource{
					GVK:        gvk,
					Controller: true,
				}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.HasController()).To(BeTrue())
				Expect(r.Controller).To(BeTrue())
				Expect(r.Controllers).To(BeNil())

				Expect(r.Migrate()).To(Succeed())
				Expect(r.Controller).To(BeFalse())
				Expect(r.GetControllerNames()).To(Equal([]string{strings.ToLower(kind)}))
			})

			It("should not set the controller flag if not provided and not previously set", func() {
				r = Resource{GVK: gvk}
				other = Resource{GVK: gvk}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.Controller).To(BeFalse())
			})
		})

		Context("Controller", func() {
			It("should leave the resource unchanged if the merged controllers are invalid", func() {
				r = Resource{
					GVK:         gvk,
					Controllers: &Controllers{{Name: "kind-backup"}},
				}
				original := r.Copy()
				other = Resource{
					GVK:         gvk,
					Path:        "api/v1",
					API:         &API{CRDVersion: v1, Namespaced: true},
					Controllers: &Controllers{{Name: "kind--backup"}},
				}
				Expect(r.Update(other)).NotTo(Succeed())
				Expect(r).To(Equal(original))
			})
		})

		Context("Webhooks", func() {
			It("should work with nil Webhooks", func() {
				r = Resource{GVK: gvk}
				other = Resource{
					GVK:      gvk,
					Webhooks: &Webhooks{WebhookVersion: v1},
				}
				Expect(r.Update(other)).To(Succeed())
				Expect(r.Webhooks).NotTo(BeNil())
				Expect(r.Webhooks.WebhookVersion).To(Equal(v1))
			})

			It("should fail if Webhooks.Update fails", func() {
				r = Resource{
					GVK:      gvk,
					Webhooks: &Webhooks{WebhookVersion: v1},
				}
				other = Resource{
					GVK:      gvk,
					Webhooks: &Webhooks{WebhookVersion: v1beta1},
				}
				Expect(r.Update(other)).NotTo(Succeed())
			})

			// The rest of the cases are tested in Webhooks.Update
		})
	})

	Context("Replacer", func() {
		var replacer *strings.Replacer

		BeforeEach(func() {
			replacer = res.Replacer()
		})

		DescribeTable("should replace the following strings",
			func(pattern string, expected func() string) {
				Expect(replacer.Replace(pattern)).To(Equal(expected()))
			},
			Entry("no pattern", "version", func() string { return "version" }),
			Entry("pattern `%[group]`", "%[group]", func() string { return res.Group }),
			Entry("pattern `%[version]`", "%[version]", func() string { return res.Version }),
			Entry("pattern `%[kind]`", "%[kind]", func() string { return "kind" }),
			Entry("pattern `%[plural]`", "%[plural]", func() string { return res.Plural }),
			Entry("pattern `%[package-name]`", "%[package-name]", func() string { return res.PackageName() }),
		)
	})
})
