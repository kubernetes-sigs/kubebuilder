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

var _ machinery.Template = &YAMLFmt{}

// YAMLFmt scaffolds the configuration of yamlfmt, so that formatting the manifests in config/
// keeps them as they are scaffolded and as later commands expect to find them
type YAMLFmt struct {
	machinery.TemplateMixin
}

// SetTemplateDefaults implements machinery.Template
func (f *YAMLFmt) SetTemplateDefaults() error {
	if f.Path == "" {
		f.Path = ".yamlfmt"
	}

	f.TemplateBody = yamlFmtTemplate

	// Keep the configuration that users have
	f.IfExistsAction = machinery.SkipFile

	return nil
}

const yamlFmtTemplate = `# Configuration for yamlfmt (https://github.com/google/yamlfmt).
#
# It keeps the manifests in config/ in the style used by kubectl, kustomize and controller-gen:
# list items at the same column as their key.
#
#   resources:
#   - manager.yaml
#
# Kubebuilder scaffolds the manifests in this style and edits them when you create APIs and webhooks.
# Formatters that indent list items, such as Prettier, change the layout that those edits expect.
# If you use one, exclude config/ from it.
doublestar: true
include:
- config/**/*.yaml
exclude:
# Written by controller-gen when you run "make manifests"
- config/crd/bases/**
- config/rbac/role.yaml
- config/webhook/manifests.yaml
# Samples of your APIs, which Kubebuilder does not edit
- config/samples/*_*.yaml
formatter:
  type: basic
  indentless_arrays: true
  retain_line_breaks: true
`
