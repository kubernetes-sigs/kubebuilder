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

package resource

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Controller", func() {
	const (
		controller1        = "controller-1"
		controller2        = "controller-2"
		captain            = "captain"
		captainBackup      = "captainbackup"
		captainBackupKebab = "captain-backup"
		crewGroup          = "crew"
		captainKind        = "Captain"
		captainsPlural     = "captains"
		myKind             = "MyKind"
		myKindCtrl         = "mykind"
		myKindKebab        = "my-kind"
		myKindsPlural      = "mykinds"
	)

	DescribeTable("Validate should succeed for valid names",
		func(name string) {
			Expect(Controller{Name: name}.Validate()).To(Succeed())
		},
		Entry("a hyphenated name", "my-controller"),
		Entry("a name with numbers", controller1),
	)

	DescribeTable("Validate should fail for invalid names",
		func(name string) {
			Expect(Controller{Name: name}.Validate()).NotTo(Succeed())
		},
		Entry("an empty name", ""),
		Entry("a name with uppercase characters", "MyController"),
		Entry("a name with an underscore", "my_controller"),
		Entry("a name starting with a hyphen", "-controller"),
		Entry("a name longer than 63 characters", strings.Repeat("a", 64)),
	)

	DescribeTable("should always write the name key",
		func(controller Controller, expected string) {
			content, err := json.Marshal(controller)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(Equal(expected))
		},
		Entry("for a named controller", Controller{Name: captain}, `{"name":"captain"}`),
		Entry("for an unnamed controller", Controller{}, `{"name":""}`),
	)

	Context("Controllers", func() {
		DescribeTable("Validate should succeed",
			func(controllers *Controllers) {
				Expect(controllers.Validate()).To(Succeed())
			},
			Entry("for nil controllers", nil),
			Entry("for empty controllers", &Controllers{}),
			Entry("for distinct names", &Controllers{{Name: controller1}, {Name: controller2}}),
		)

		DescribeTable("Validate should fail",
			func(controllers *Controllers) {
				Expect(controllers.Validate()).NotTo(Succeed())
			},
			Entry("for duplicate names", &Controllers{{Name: controller1}, {Name: controller1}}),
			Entry("for an invalid name", &Controllers{{Name: "Controller-1"}}),
		)

		DescribeTable("HasController should report whether a name is present",
			func(name string, expected bool) {
				controllers := &Controllers{{Name: controller1}, {Name: controller2}}
				Expect(controllers.HasController(name)).To(Equal(expected))
			},
			Entry("for the first controller", controller1, true),
			Entry("for the second controller", controller2, true),
			Entry("for an absent controller", "controller-3", false),
		)

		Context("AddController", func() {
			It("should fail on nil controllers", func() {
				var controllers *Controllers
				Expect(controllers.AddController(controller1)).NotTo(Succeed())
			})

			It("should append valid controllers in order", func() {
				controllers := &Controllers{}
				Expect(controllers.AddController(controller1)).To(Succeed())
				Expect(controllers.AddController(controller2)).To(Succeed())
				Expect(controllers.GetControllerNames()).To(Equal([]string{controller1, controller2}))
			})

			It("should reject a duplicate controller", func() {
				controllers := &Controllers{{Name: controller1}}
				Expect(controllers.AddController(controller1)).NotTo(Succeed())
				Expect(*controllers).To(HaveLen(1))
			})

			It("should reject an invalid name", func() {
				controllers := &Controllers{}
				Expect(controllers.AddController("Controller_1")).NotTo(Succeed())
				Expect(*controllers).To(BeEmpty())
			})
		})
	})

	Context("Resource.Validate reconciler names", func() {
		validate := func(kind string, names ...string) error {
			controllers := make(Controllers, 0, len(names))
			for _, name := range names {
				controllers = append(controllers, Controller{Name: name})
			}

			res := Resource{
				GVK:         GVK{Group: crewGroup, Version: "v1", Kind: kind},
				Plural:      captainsPlural,
				Controllers: &controllers,
			}

			return res.validateReconcilerNames()
		}

		It("should accept names differing only by a hyphen", func() {
			// These names generate CaptainbackupReconciler and CaptainBackupReconciler.
			Expect(validate(captainKind, captainBackup, captainBackupKebab)).To(Succeed())
		})

		It("should reject names generating the same reconciler", func() {
			Expect(validate(captainKind, captainBackupKebab, "captain--backup")).NotTo(Succeed())
		})

		It("should reject a name colliding with the kind-based default", func() {
			// Both names generate MyKindReconciler.
			Expect(validate(myKind, myKindCtrl, myKindKebab)).NotTo(Succeed())
		})

		It("should reject collisions with an unmigrated legacy controller", func() {
			res := Resource{
				GVK:    GVK{Group: crewGroup, Version: "v1", Kind: myKind},
				Plural: myKindsPlural, Controller: true, Controllers: &Controllers{{Name: myKindKebab}},
			}
			Expect(res.Validate()).To(MatchError(ContainSubstring("both generate MyKindReconciler")))
		})

		It("should surface the collision through Resource.Validate", func() {
			res := Resource{
				GVK:         GVK{Group: crewGroup, Version: "v1", Kind: myKind},
				Plural:      myKindsPlural,
				Controllers: &Controllers{{Name: myKindCtrl}, {Name: myKindKebab}},
			}
			Expect(res.Validate()).NotTo(Succeed())
		})
	})

	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	Context("Resource.Normalize", func() {
		It("should keep its v4.16 signature", func() {
			Expect((*Resource).Normalize).To(BeAssignableToTypeOf(func(*Resource) {}))
		})

		It("should accept a nil receiver", func() {
			var res *Resource
			Expect(res.Normalize).NotTo(Panic())
		})

		DescribeTable("should leave the resource unchanged",
			func(res Resource) {
				before := res.Copy()
				res.Normalize()
				Expect(res).To(Equal(before))
			},
			Entry("without a kind", Resource{Controller: true}),
			Entry("with only a legacy controller", Resource{GVK: GVK{Kind: captainKind}, Controller: true}),
			Entry("with an empty list", Resource{
				GVK: GVK{Kind: captainKind}, Controller: true, Controllers: &Controllers{},
			}),
			Entry("with only named controllers", Resource{
				GVK: GVK{Kind: captainKind}, Controllers: &Controllers{{Name: captainBackupKebab}},
			}),
		)

		It("should keep only the explicit controller when both fields are set", func() {
			res := Resource{
				GVK: GVK{Kind: captainKind}, Controller: true,
				Controllers: &Controllers{{Name: captainBackupKebab}},
			}
			res.Normalize()
			Expect(res.Controller).To(BeFalse())
			Expect(res.GetControllerNames()).To(Equal([]string{captainBackupKebab}))
		})
	})

	// TODO: remove when Kubebuilder 5.x is released if no other migrations are needed.
	Context("Resource.Migrate", func() {
		It("should accept a nil receiver", func() {
			var res *Resource
			Expect(res.Migrate()).To(Succeed())
		})

		DescribeTable("should leave a failed migration unchanged",
			func(res Resource, message string) {
				before := res.Copy()
				Expect(res.Migrate()).To(MatchError(ContainSubstring(message)))
				Expect(res).To(Equal(before))
			},
			Entry("a missing kind", Resource{Controller: true}, "kind cannot be empty"),
			Entry("an invalid default name", Resource{GVK: GVK{Kind: "Invalid_Kind"}, Controller: true},
				`kind "Invalid_Kind"`),
			Entry("a default reconciler collision", Resource{
				GVK: GVK{Kind: myKind}, Controller: true,
				Controllers: &Controllers{{Name: myKindKebab}},
			}, "both generate MyKindReconciler"),
			Entry("invalid existing controllers", Resource{
				GVK: GVK{Kind: captainKind}, Controller: true,
				Controllers: &Controllers{{Name: "Invalid"}},
			}, "invalid controller name"),
		)

		It("should not duplicate an already recorded default controller", func() {
			res := Resource{
				GVK: GVK{Kind: captainKind}, Controller: true,
				Controllers: &Controllers{{Name: captain}},
			}
			Expect(res.Migrate()).To(Succeed())
			Expect(res.Controller).To(BeFalse())
			Expect(res.GetControllerNames()).To(Equal([]string{captain}))
		})

		// Add a row for each deprecated field that Migrate replaces.
		DescribeTable("should replace a deprecated field",
			func(res, expected Resource) {
				Expect(res.Migrate()).To(Succeed())
				Expect(res).To(Equal(expected))
			},
			Entry("controller: true becomes a controller named after the kind",
				Resource{GVK: GVK{Kind: captainKind}, Controller: true},
				Resource{GVK: GVK{Kind: captainKind}, Controllers: &Controllers{{Name: captain}}}),
			Entry("controller: true keeps the controllers already recorded",
				Resource{
					GVK: GVK{Kind: captainKind}, Controller: true,
					Controllers: &Controllers{{Name: captainBackupKebab}},
				},
				Resource{
					GVK:         GVK{Kind: captainKind},
					Controllers: &Controllers{{Name: captainBackupKebab}, {Name: captain}},
				}),
		)

		It("should leave the resource unchanged when a later step fails", func() {
			original := migrations
			DeferCleanup(func() { migrations = original })
			migrations = append(slices.Clone(original), func(*Resource) error {
				return errors.New("later step failed")
			})
			res := Resource{GVK: GVK{Kind: captainKind}, Controller: true}
			before := res.Copy()

			Expect(res.Migrate()).To(MatchError("later step failed"))
			Expect(res).To(Equal(before))
		})

		It("should be a no-op for a resource with no controller", func() {
			res := Resource{GVK: GVK{Kind: captainKind}}

			Expect(res.Migrate()).To(Succeed())
			Expect(res.HasController()).To(BeFalse())
			Expect(res.Controllers).To(BeNil())
		})

		It("should leave named controllers unchanged", func() {
			res := Resource{GVK: GVK{Kind: captainKind}, Controllers: &Controllers{{Name: captainBackupKebab}}}
			before := res.Copy()
			Expect(res.Migrate()).To(Succeed())
			Expect(res).To(Equal(before))
		})

		It("should be idempotent", func() {
			res := Resource{GVK: GVK{Kind: captainKind}, Controller: true}

			Expect(res.Migrate()).To(Succeed())
			Expect(res.Migrate()).To(Succeed())
			Expect(res.GetControllerNames()).To(Equal([]string{captain}))
		})
	})

	Context("Resource.Update", func() {
		var gvk GVK

		BeforeEach(func() {
			gvk = GVK{Group: crewGroup, Version: "v1", Kind: captainKind}
		})

		It("should not share the controller list with the merged resource", func() {
			res := Resource{GVK: gvk, Plural: "captains", Controllers: &Controllers{{Name: captain}}}
			incoming := Resource{GVK: gvk, Plural: "captains", Controllers: &Controllers{{Name: captainBackupKebab}}}

			Expect(res.Update(incoming)).To(Succeed())
			(*res.Controllers)[1].Name = "changed"
			Expect(res.Controllers.AddController("captain-nightly")).To(Succeed())

			Expect(incoming.GetControllerNames()).To(Equal([]string{captainBackupKebab}))
		})

		DescribeTable("should reject collisions introduced by merging controllers",
			func(legacy bool) {
				res := Resource{
					GVK:    GVK{Group: crewGroup, Version: "v1", Kind: myKind},
					Plural: myKindsPlural, Controllers: &Controllers{{Name: myKindKebab}},
				}
				other := Resource{GVK: res.GVK, Plural: res.Plural, Controller: legacy}
				if !legacy {
					other.Controllers = &Controllers{{Name: myKindCtrl}}
				}
				before := res.Copy()
				Expect(res.Update(other)).To(MatchError(ContainSubstring("both generate MyKindReconciler")))
				Expect(res).To(Equal(before))
			},
			Entry("with an incoming legacy controller", true),
			Entry("with an incoming named controller", false),
		)

		DescribeTable("should refuse invalid incoming controllers and leave the resource unchanged",
			func(incoming Controllers, expected string) {
				res := Resource{
					GVK: gvk, Plural: captainsPlural,
					Controllers: &Controllers{{Name: captain}, {Name: captainBackupKebab}},
				}
				before := res.Copy()
				other := Resource{GVK: gvk, Plural: captainsPlural, Controllers: &incoming}

				Expect(res.Update(other)).To(MatchError(ContainSubstring(expected)))
				Expect(res).To(Equal(before))
			},
			Entry("a name that is not a DNS label", Controllers{{Name: "Captain_Backup"}}, "invalid controller name"),
			Entry("a name listed twice", Controllers{{Name: controller1}, {Name: controller1}},
				"duplicate controller name"),
			Entry("a name generating the reconciler of a recorded one", Controllers{{Name: "captain--backup"}},
				"both generate"),
		)

		It("should adopt the controllers of the other resource", func() {
			res := Resource{GVK: gvk, Plural: captainsPlural}
			other := Resource{
				GVK:         gvk,
				Plural:      captainsPlural,
				Controllers: &Controllers{{Name: captainBackupKebab}},
			}

			Expect(res.Update(other)).To(Succeed())
			Expect(res.GetControllerNames()).To(Equal([]string{captainBackupKebab}))
		})

		It("should merge controllers from both resources", func() {
			res := Resource{GVK: gvk, Plural: captainsPlural, Controllers: &Controllers{{Name: captain}}}
			other := Resource{
				GVK:         gvk,
				Plural:      captainsPlural,
				Controllers: &Controllers{{Name: captainBackupKebab}},
			}

			Expect(res.Update(other)).To(Succeed())
			Expect(res.GetControllerNames()).To(Equal([]string{captain, captainBackupKebab}))
		})

		It("should keep its controllers when the other resource has none", func() {
			res := Resource{GVK: gvk, Plural: captainsPlural, Controllers: &Controllers{{Name: captain}}}
			other := Resource{GVK: gvk, Plural: captainsPlural}

			Expect(res.Update(other)).To(Succeed())
			Expect(res.GetControllerNames()).To(Equal([]string{captain}))
		})

		// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
		// and is kept only for backwards compatibility.
		Context("updating the legacy Controller flag", func() {
			It("should migrate a legacy controller into the controllers list", func() {
				res := Resource{GVK: gvk, Plural: captainsPlural, Controller: true}
				other := Resource{
					GVK:         gvk,
					Plural:      captainsPlural,
					Controllers: &Controllers{{Name: captainBackupKebab}},
				}

				Expect(res.Update(other)).To(Succeed())
				Expect(res.Controller).To(BeFalse())
				Expect(res.GetControllerNames()).To(Equal([]string{captain, captainBackupKebab}))
			})

			It("should keep the legacy flag when adding a webhook", func() {
				res := Resource{GVK: gvk, Controller: true}
				other := Resource{GVK: gvk, Webhooks: &Webhooks{WebhookVersion: "v1", Defaulting: true}}

				Expect(res.Update(other)).To(Succeed())
				Expect(res.HasDefaultingWebhook()).To(BeTrue())
				Expect(res.Controller).To(BeTrue())
				Expect(res.Controllers).To(BeNil())
			})

			It("should migrate a legacy controller coming from the other resource", func() {
				res := Resource{GVK: gvk, Plural: captainsPlural}
				other := Resource{GVK: gvk, Plural: captainsPlural, Controller: true}

				Expect(res.Update(other)).To(Succeed())
				Expect(res.Controller).To(BeTrue())
				Expect(res.GetControllerNames()).To(Equal([]string{captain}))

				Expect(res.Migrate()).To(Succeed())
				Expect(res.Controller).To(BeFalse())
				Expect(res.GetControllerNames()).To(Equal([]string{captain}))
			})
		})
	})

	DescribeTable("Resource.GetControllerNames",
		func(res Resource, expected []string) {
			Expect(res.GetControllerNames()).To(Equal(expected))
		},
		Entry("returns the names from the controllers list",
			Resource{
				GVK:         GVK{Kind: myKind},
				Controllers: &Controllers{{Name: controller1}, {Name: controller2}},
			},
			[]string{controller1, controller2}),
		Entry("returns the kind-based default for a legacy controller",
			Resource{GVK: GVK{Kind: myKind}, Controller: true},
			[]string{myKindCtrl}),
		Entry("returns nil when there is no controller",
			Resource{GVK: GVK{Kind: myKind}},
			nil),
		Entry("reports the legacy controller alongside the list",
			Resource{
				GVK:         GVK{Kind: myKind},
				Controller:  true,
				Controllers: &Controllers{{Name: "custom-controller"}},
			},
			[]string{"custom-controller", myKindCtrl}),
		Entry("does not repeat a legacy controller already in the list",
			Resource{
				GVK:         GVK{Kind: myKind},
				Controller:  true,
				Controllers: &Controllers{{Name: myKindCtrl}},
			},
			[]string{myKindCtrl}),
		Entry("keeps a legacy default that differs from a listed name only by a hyphen",
			Resource{
				GVK:         GVK{Kind: "Captainbackup"},
				Controller:  true,
				Controllers: &Controllers{{Name: captainBackupKebab}},
			},
			[]string{captainBackupKebab, "captainbackup"}),
	)

	It("should report the same controllers that Migrate records", func() {
		for _, res := range []Resource{
			{GVK: GVK{Kind: captainKind}, Controller: true},
			{GVK: GVK{Kind: captainKind}, Controllers: &Controllers{{Name: captainBackupKebab}}},
			{GVK: GVK{Kind: captainKind}, Controller: true, Controllers: &Controllers{{Name: captainBackupKebab}}},
			{GVK: GVK{Kind: captainKind}},
		} {
			before := res.GetControllerNames()
			Expect(res.Migrate()).To(Succeed())
			Expect(res.GetControllerNames()).To(ConsistOf(before))
		}
	})

	DescribeTable("NormalizeReconcilerName",
		func(controllerName, kind, expected string) {
			Expect(NormalizeReconcilerName(controllerName, kind)).To(Equal(expected))
		},
		Entry("falls back to the kind when no name is given", "", captainKind, "CaptainReconciler"),
		Entry("falls back to the kind when the name matches it", captain, captainKind, "CaptainReconciler"),
		Entry("converts a hyphenated name to PascalCase",
			captainBackupKebab, captainKind, "CaptainBackupReconciler"),
	)

	DescribeTable("GetControllerName",
		func(controllerName, kind, group string, multiGroup bool, expected string) {
			Expect(GetControllerName(controllerName, kind, group, multiGroup)).To(Equal(expected))
		},
		Entry("uses the lowercase kind when no name is given", "", captainKind, crewGroup, false, captain),
		Entry("uses the given name", captainBackupKebab, captainKind, crewGroup, false, captainBackupKebab),
		Entry("prefixes the group in multigroup projects", captain, captainKind, crewGroup, true, "crew-captain"),
		Entry("skips the prefix when there is no group", captain, captainKind, "", true, captain),
	)

	DescribeTable("NormalizeFileName",
		func(controllerName, expected string) {
			Expect(NormalizeFileName(controllerName)).To(Equal(expected))
		},
		Entry("leaves a plain name untouched", captain, captain),
		Entry("replaces hyphens with underscores", captainBackupKebab, "captain_backup"),
	)

	DescribeTable("DefaultControllerName",
		func(kind, expected string) {
			Expect(DefaultControllerName(kind)).To(Equal(expected))
		},
		Entry("lowercases a single-word kind", captainKind, captain),
		Entry("lowercases a multi-word kind", myKind, myKindCtrl),
	)
})
