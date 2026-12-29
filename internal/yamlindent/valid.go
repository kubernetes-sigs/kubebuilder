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

package yamlindent

import (
	"errors"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// KeepsValid reports whether editing the YAML content before into after keeps
// it valid: after is valid YAML, or before was not valid YAML either, such as a
// Helm template.
//
// The helpers that adjust edits for indentation check this, because their
// heuristics can find a target that an exact search would not, and then insert
// or uncomment code at a column that breaks the file. Such an edit must fail
// as it did before, rather than write invalid YAML.
func KeepsValid(before, after string) bool {
	return !valid(before) || valid(after)
}

// valid reports whether every document in the content is valid YAML
func valid(content string) bool {
	decoder := yaml.NewDecoder(strings.NewReader(content))
	for {
		var node yaml.Node
		err := decoder.Decode(&node)
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil {
			return false
		}
	}
}
