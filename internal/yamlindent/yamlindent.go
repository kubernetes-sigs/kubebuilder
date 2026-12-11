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

// Package yamlindent lets the scaffolding helpers edit YAML files that a
// formatter such as yamlfmt or prettier has re-indented.
//
// Kubebuilder scaffolds top-level sequence items at column 0 ("- role.yaml"),
// while those formatters indent them ("  - role.yaml"). Code inserted at
// column 0 into an indented list mixes indentation levels and makes the file
// invalid YAML, and text looked up with its original indentation is no longer
// found. Formatters also indent comments, so commented blocks must be lined up
// with the YAML around them when they are uncommented.
package yamlindent

import (
	"path/filepath"
	"slices"
	"strings"
)

// IsYAML reports whether the path is a YAML file
func IsYAML(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".yaml" || ext == ".yml"
}

// significant returns the line without its indentation, the width of that
// indentation, and whether the line holds YAML content rather than being blank
// or a comment
func significant(line string) (trimmed string, indent int, ok bool) {
	trimmed = strings.TrimLeft(line, " ")
	return trimmed, len(line) - len(trimmed), strings.TrimSpace(trimmed) != "" && !strings.HasPrefix(trimmed, "#")
}

// isItem reports whether the line, without its indentation, starts a sequence
// item, including a bare "-" whose value is on the following lines
func isItem(trimmed string) bool {
	return trimmed == "-" || strings.HasPrefix(trimmed, "- ")
}

// opensBlock reports whether the line, without its indentation, is a key whose
// value is on the following lines, such as "key:" or "key: # comment". That
// includes a key whose value only holds properties, such as an anchor
// ("key: &name") or a tag ("key: !!map"), or the header of a block scalar
// ("key: |-"), whose lines are text rather than YAML.
func opensBlock(trimmed string) bool {
	trimmed, _, _ = strings.Cut(trimmed, " #")
	trimmed = strings.TrimSpace(trimmed)
	if len(trimmed) > 1 && strings.HasSuffix(trimmed, ":") {
		return true
	}
	key, value, ok := strings.Cut(trimmed, ": ")
	if !ok || key == "" {
		return false
	}
	for property := range strings.FieldsSeq(value) {
		if !strings.HasPrefix(property, "&") && !strings.HasPrefix(property, "!") &&
			!isBlockScalarHeader(property) {
			return false
		}
	}
	return true
}

// opensBlockScalar reports whether the line, without its indentation, is a key
// whose value is a block scalar, such as "patch: |-"
func opensBlockScalar(trimmed string) bool {
	trimmed, _, _ = strings.Cut(trimmed, " #")
	_, value, ok := strings.Cut(strings.TrimSpace(trimmed), ": ")
	return ok && slices.ContainsFunc(strings.Fields(value), isBlockScalarHeader)
}

// isBlockScalarHeader reports whether the value starts a block scalar: "|" or ">",
// followed by an optional chomping indicator ("-" or "+") and an optional
// indentation digit from 1 to 9, in any order
func isBlockScalarHeader(value string) bool {
	if value == "" || (value[0] != '|' && value[0] != '>') {
		return false
	}
	chomping, digits := 0, 0
	for _, indicator := range value[1:] {
		switch {
		case indicator == '-' || indicator == '+':
			chomping++
		case indicator >= '1' && indicator <= '9':
			digits++
		default:
			return false
		}
	}
	return chomping <= 1 && digits <= 1
}
