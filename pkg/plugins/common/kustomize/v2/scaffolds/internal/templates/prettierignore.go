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

package templates

import (
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
)

var _ machinery.Template = &PrettierIgnore{}

// PrettierIgnore scaffolds the file that keeps Prettier away from the Kubernetes manifests.
// Prettier always indents list items and has no option to keep them at the column of their key.
type PrettierIgnore struct {
	machinery.TemplateMixin
}

// SetTemplateDefaults implements machinery.Template
func (f *PrettierIgnore) SetTemplateDefaults() error {
	if f.Path == "" {
		f.Path = ".prettierignore"
	}

	f.TemplateBody = prettierIgnoreTemplate

	// Keep the configuration that users have
	f.IfExistsAction = machinery.SkipFile

	return nil
}

const prettierIgnoreTemplate = `# Kubernetes manifests keep list items at the same column as their key, as kubectl,
# kustomize and controller-gen write them. Prettier cannot keep that style, and Kubebuilder
# edits these files when you create APIs and webhooks. Use yamlfmt with the .yamlfmt of this
# project to format them.
config/
# Generated manifests and charts
dist/
`
