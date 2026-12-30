/*
Copyright 2018 The Kubernetes Authors.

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
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Resource contains the information required to scaffold files for a resource.
type Resource struct {
	// GVK contains the resource's Group-Version-Kind triplet.
	GVK `json:",inline"`

	// Plural is the resource's kind plural form.
	Plural string `json:"plural,omitempty"`

	// Path is the path to the go package where the types are defined.
	Path string `json:"path,omitempty"`

	// API holds the information related to the resource API.
	API *API `json:"api,omitempty"`

	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.

	// Controller records a default controller in the legacy PROJECT format.
	// It can be false after saving and reloading PROJECT even when a controller exists.
	//
	// Deprecated: use [Resource.HasController] and [Resource.GetControllerNames] to
	// read either format. Add new controllers to Controllers.
	Controller bool `json:"controller,omitempty"`

	// Controllers holds named controllers for this resource.
	Controllers *Controllers `json:"controllers,omitempty"`

	// Webhooks holds the information related to the associated webhooks.
	Webhooks *Webhooks `json:"webhooks,omitempty"`

	// External specifies if the resource is defined externally.
	External bool `json:"external,omitempty"`

	// Module specifies the Go module path for external API dependencies.
	// Can optionally include @version to pin the dependency (e.g., "github.com/org/repo@v1.2.3").
	// This is only used when External is true.
	Module string `json:"module,omitempty"`

	// Core specifies if the resource is from Kubernetes API.
	Core bool `json:"core,omitempty"`
}

// Validate checks that the Resource is valid.
func (r Resource) Validate() error {
	// Validate the GVK
	if err := r.GVK.Validate(); err != nil {
		return err
	}

	// Validate the Plural
	// NOTE: IsDNS1035Label returns a slice of strings instead of an error, so no wrapping
	if errors := validation.IsDNS1035Label(r.Plural); len(errors) != 0 {
		return fmt.Errorf("invalid Plural: %#v", errors)
	}

	if r.External {
		if r.Path == "" {
			return fmt.Errorf("invalid Path: external resources must specify a path " +
				"(e.g., github.com/org/repo/api/v1)")
		}
		if strings.Contains(r.Path, "@") {
			return fmt.Errorf("invalid Path: version specifiers belong in the module field, not the path")
		}
		if err := module.CheckImportPath(r.Path); err != nil {
			return fmt.Errorf("invalid Path: must be a valid Go import path: %w", err)
		}
		first, rest, _ := strings.Cut(r.Path, "/")
		if !strings.Contains(first, ".") || strings.HasPrefix(first, ".") {
			return fmt.Errorf("invalid Path: must be a fully-qualified Go import path " +
				"(e.g., github.com/org/repo/api/v1)")
		}
		if rest == "" {
			return fmt.Errorf("invalid Path: must include a package sub-path " +
				"(e.g., github.com/org/repo/api/v1)")
		}
	} else if r.Path != "" {
		if err := module.CheckImportPath(r.Path); err != nil {
			return fmt.Errorf("invalid Path: %w", err)
		}
	}

	// Validate the API
	if r.API != nil && !r.API.IsEmpty() {
		if err := r.API.Validate(); err != nil {
			return fmt.Errorf("invalid API: %w", err)
		}
	}

	// Validate the Webhooks
	if r.Webhooks != nil && !r.Webhooks.IsEmpty() {
		if err := r.Webhooks.Validate(); err != nil {
			return fmt.Errorf("invalid Webhooks: %w", err)
		}
	}

	return r.validateControllers()
}

// validateControllers checks controller names and the Go identifiers they generate.
func (r Resource) validateControllers() error {
	if err := r.Controllers.Validate(); err != nil {
		return fmt.Errorf("invalid Controllers: %w", err)
	}
	if err := r.validateReconcilerNames(); err != nil {
		return fmt.Errorf("invalid Controllers: %w", err)
	}
	return nil
}

// validateReconcilerNames rejects names that generate the same reconciler struct.
func (r Resource) validateReconcilerNames() error {
	names := r.GetControllerNames()
	reconcilers := make(map[string]string, len(names))
	for _, name := range names {
		reconciler := NormalizeReconcilerName(name, r.Kind)
		if existing, found := reconcilers[reconciler]; found {
			return fmt.Errorf("controller name %q conflicts with %q: both generate %s",
				name, existing, reconciler)
		}
		reconcilers[reconciler] = name
	}

	return nil
}

// migrations lists the steps Migrate runs, in order. Each step replaces one deprecated field.
// To deprecate a field, add its step here.
var migrations = []func(*Resource) error{
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	(*Resource).migrateControllers,
}

// Migrate validates controller names and converts the legacy Controller flag.
// If Controller is true, Migrate adds the lowercase kind to Controllers once
// and clears the flag. On error, the resource is unchanged.
//
// Deprecated: Kubebuilder handles migration when saving PROJECT. Use
// [Resource.HasController] or [Resource.GetControllerNames] to read either format
// and [Resource.Controllers] to record new controllers.
func (r *Resource) Migrate() error {
	// TODO: remove when Kubebuilder 5.x is released if no other migrations are needed.
	// Keep controller validation when saving PROJECT and merging resources.
	if r == nil {
		return nil
	}

	migrated := r.Copy()
	for _, migrate := range migrations {
		if err := migrate(&migrated); err != nil {
			return err
		}
	}
	if err := migrated.validateControllers(); err != nil {
		return err
	}
	*r = migrated

	return nil
}

// Normalize clears the legacy Controller flag only when Controllers is nonempty.
//
// Deprecated: use [Resource.HasController] or [Resource.GetControllerNames]
// to read either format. Kubebuilder handles migration when saving PROJECT.
func (r *Resource) Normalize() {
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	if r != nil && r.Controller && !r.Controllers.IsEmpty() {
		r.Controller = false
	}
}

// migrateControllers records the deprecated Controller field as a controller named after the kind.
//
// Deprecated: it exists only for the Controller field.
// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
// and is kept only for backwards compatibility.
func (r *Resource) migrateControllers() error {
	if !r.Controller {
		return nil
	}

	if r.Kind == "" {
		return fmt.Errorf("cannot migrate legacy controller: kind cannot be empty")
	}

	if r.Controllers == nil {
		r.Controllers = &Controllers{}
	}
	name := DefaultControllerName(r.Kind)
	if !r.Controllers.HasController(name) {
		if err := r.Controllers.AddController(name); err != nil {
			return fmt.Errorf("cannot migrate controller of kind %q: %w", r.Kind, err)
		}
	}
	r.Controller = false
	if err := r.validateControllers(); err != nil {
		return fmt.Errorf("cannot migrate controller of kind %q: %w", r.Kind, err)
	}

	return nil
}

// PackageName returns a name valid to be used for Go packages.
func (r Resource) PackageName() string {
	if r.Group == "" {
		return safeImport(r.Domain)
	}

	return safeImport(r.Group)
}

// ImportAlias returns a identifier usable as an import alias for this resource.
func (r Resource) ImportAlias() string {
	if r.Group == "" {
		return safeImport(r.Domain + r.Version)
	}

	return safeImport(r.Group + r.Version)
}

// HasAPI returns true if the resource has an associated API.
func (r Resource) HasAPI() bool {
	return r.API != nil && r.API.CRDVersion != ""
}

// HasController returns true if the resource has at least one associated controller.
// It also accepts the legacy Controller field.
func (r Resource) HasController() bool {
	// Deprecated: the Controller check reads legacy PROJECT files.
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	return r.Controller || !r.Controllers.IsEmpty()
}

// HasControllerWithName returns true if the resource has a controller with the given name.
// It also accepts the legacy Controller field, whose controller has the default name.
func (r Resource) HasControllerWithName(name string) bool {
	return slices.Contains(r.GetControllerNames(), name)
}

// ControllerCollides reports whether the controller name of r and the controller otherName of other
// generate the same controller file or reconciler struct in one controller package. Each group has
// its own controller package in a multigroup project, so controllers of 2 groups never collide there.
func (r Resource) ControllerCollides(name string, other Resource, otherName string, multiGroup bool) bool {
	if multiGroup && r.Group != other.Group {
		return false
	}

	return NormalizeFileName(name) == NormalizeFileName(otherName) ||
		NormalizeReconcilerName(name, r.Kind) == NormalizeReconcilerName(otherName, other.Kind)
}

// HasDefaultingWebhook returns true if the resource has an associated defaulting webhook.
func (r Resource) HasDefaultingWebhook() bool {
	return r.Webhooks != nil && r.Webhooks.Defaulting
}

// HasValidationWebhook returns true if the resource has an associated validation webhook.
func (r Resource) HasValidationWebhook() bool {
	return r.Webhooks != nil && r.Webhooks.Validation
}

// HasConversionWebhook returns true if the resource has an associated conversion webhook.
func (r Resource) HasConversionWebhook() bool {
	return r.Webhooks != nil && r.Webhooks.Conversion
}

// IsExternal returns true if the resource was scaffold as external.
func (r Resource) IsExternal() bool {
	return r.External
}

// IsRegularPlural returns true if the plural is the regular plural form for the kind.
func (r Resource) IsRegularPlural() bool {
	return r.Plural == RegularPlural(r.Kind)
}

// GetControllerNames returns the names of all controllers for this resource.
// Legacy controllers use the default name for their kind.
// Returns nil if the resource has no controllers.
func (r Resource) GetControllerNames() []string {
	names := r.Controllers.GetControllerNames()

	// Deprecated: preserve the legacy controller when both formats are present.
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	if name := DefaultControllerName(r.Kind); r.Controller && !r.Controllers.HasController(name) {
		names = append(names, name)
	}

	return names
}

// Copy returns a deep copy of the Resource that can be safely modified without affecting the original.
func (r Resource) Copy() Resource {
	// As this function doesn't use a pointer receiver, r is already a shallow copy.
	// Any field that is a pointer, slice or map needs to be deep copied.
	if r.API != nil {
		api := r.API.Copy()
		r.API = &api
	}
	if r.Controllers != nil {
		controllers := r.Controllers.Copy()
		r.Controllers = &controllers
	}
	if r.Webhooks != nil {
		webhooks := r.Webhooks.Copy()
		r.Webhooks = &webhooks
	}
	return r
}

// Update combines fields of two resources that have matching GVK favoring the receiver's values.
// If neither resource lists named controllers, Update preserves the legacy Controller flag.
// Use [Resource.HasController] to check the result in either format.
func (r *Resource) Update(other Resource) error {
	// If self is nil, return an error
	if r == nil {
		return fmt.Errorf("cannot update a nil resource")
	}

	// Make sure we are not merging resources for different GVKs.
	if !r.IsEqualTo(other.GVK) {
		return fmt.Errorf("cannot update a resource (GVK %+v) with another with non-matching GVK %+v", r.GVK, other.GVK)
	}

	if r.Plural != other.Plural {
		return fmt.Errorf("cannot update resource (Plural %q) with another with non-matching Plural %q",
			r.Plural, other.Plural)
	}

	// Merge into a copy so a rejected update leaves the receiver unchanged.
	merged := r.Copy()

	if other.Path != "" && merged.Path != other.Path {
		if merged.Path == "" {
			merged.Path = other.Path
		} else {
			return fmt.Errorf("cannot update resource (Path %q) with another with non-matching Path %q", r.Path, other.Path)
		}
	}

	// Update API.
	if merged.API == nil && other.API != nil {
		merged.API = &API{}
	}
	if err := merged.API.Update(other.API); err != nil {
		return err
	}

	if err := merged.updateControllers(other); err != nil {
		return err
	}

	// Update Webhooks.
	if merged.Webhooks == nil && other.Webhooks != nil {
		merged.Webhooks = &Webhooks{}
	}
	if err := merged.Webhooks.Update(other.Webhooks); err != nil {
		return err
	}

	*r = merged
	return nil
}

// updateControllers keeps the legacy flag until a named controller needs to be merged.
func (r *Resource) updateControllers(other Resource) error {
	// Validate the merged copy before changing the original resource.
	merged := r.Copy()
	if err := merged.Migrate(); err != nil {
		return err
	}
	incoming := other.Copy()
	if err := incoming.Migrate(); err != nil {
		return err
	}

	// Validate both inputs above, but preserve the v4.16 flag for callers that
	// only use Controller. Saving PROJECT handles the format conversion.
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	if r.Controllers.IsEmpty() && other.Controllers.IsEmpty() {
		r.Controller = r.Controller || other.Controller
		return nil
	}

	if !incoming.Controllers.IsEmpty() {
		if merged.Controllers == nil {
			merged.Controllers = &Controllers{}
		}
		if err := merged.Controllers.Update(incoming.Controllers); err != nil {
			return err
		}
	}
	if err := merged.validateControllers(); err != nil {
		return fmt.Errorf("cannot update controllers of kind %q: %w", r.Kind, err)
	}
	// Deprecated: the Controller field is kept until it is removed.
	// TODO: remove when Kubebuilder 5.x is released. This should no longer be part of 5.x
	// and is kept only for backwards compatibility.
	r.Controller = merged.Controller
	r.Controllers = merged.Controllers

	return nil
}

func wrapKey(key string) string {
	return fmt.Sprintf("%%[%s]", key)
}

// Replacer returns a strings.Replacer that replaces resource keywords with values.
func (r Resource) Replacer() *strings.Replacer {
	replacements := make([]string, 0, 10)

	replacements = append(replacements, wrapKey("group"), r.Group)
	replacements = append(replacements, wrapKey("version"), r.Version)
	replacements = append(replacements, wrapKey("kind"), strings.ToLower(r.Kind))
	replacements = append(replacements, wrapKey("plural"), strings.ToLower(r.Plural))
	replacements = append(replacements, wrapKey("package-name"), r.PackageName())

	return strings.NewReplacer(replacements...)
}
