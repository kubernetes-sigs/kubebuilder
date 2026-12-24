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

package extractor

import (
	"fmt"
	"maps"

	"k8s.io/apimachinery/pkg/util/validation"
)

// extractContainerEnv converts the manager variables to a map and keeps envFrom as a list.
func extractContainerEnv(container, config map[string]any) error {
	entries, err := envEntries(container, "env")
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		values := make(map[string]any, len(entries))
		for i, entry := range entries {
			name := getStringValue(entry, "name")
			if len(validation.IsRelaxedEnvVarName(name)) > 0 {
				return fmt.Errorf("manager.env[%d]: invalid name %q", i, name)
			}
			if _, found := values[name]; found {
				return fmt.Errorf("manager.env: duplicate name %q", name)
			}
			if err = validateEnvEntry(entry); err != nil {
				return fmt.Errorf("manager.env[%d] %q: %w", i, name, err)
			}
			if source := entry["valueFrom"]; source != nil {
				values[name] = source
			} else {
				values[name] = getStringValue(entry, "value")
			}
		}
		config["env"] = values
	}

	imports, err := envEntries(container, "envFrom")
	if err != nil {
		return err
	}
	if len(imports) > 0 {
		for i, entry := range imports {
			removeNullSelectors(entry)
			if err = validateEnvImport(entry); err != nil {
				return fmt.Errorf("manager.envFrom[%d]: %w", i, err)
			}
		}
		config["envFrom"] = imports
	}
	return nil
}

func envEntries(container map[string]any, field string) ([]map[string]any, error) {
	if container[field] == nil {
		return nil, nil
	}
	items, ok := container[field].([]any)
	if !ok {
		return nil, fmt.Errorf("manager.%s must be a list", field)
	}
	entries := make([]map[string]any, len(items))
	for i, raw := range items {
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("manager.%s[%d] must be an object", field, i)
		}
		entries[i] = maps.Clone(entry)
	}
	return entries, nil
}

func validateEnvEntry(entry map[string]any) error {
	for key := range entry {
		switch key {
		case "name", "value", "valueFrom":
		default:
			return fmt.Errorf("unknown field %q", key)
		}
	}
	value, ok := entry["value"].(string)
	if !ok && entry["value"] != nil {
		return fmt.Errorf("value must be a string")
	}
	if entry["valueFrom"] == nil {
		return nil
	}
	if value != "" {
		return fmt.Errorf("cannot set both value and valueFrom")
	}
	source, _ := entry["valueFrom"].(map[string]any)
	source = maps.Clone(source)
	removeNullSelectors(source)
	entry["valueFrom"] = source
	if len(source) != 1 {
		return fmt.Errorf("valueFrom requires one source")
	}
	for key, raw := range source {
		if ref, _ := raw.(map[string]any); len(ref) == 0 {
			return fmt.Errorf("valueFrom.%s must be a nonempty object", key)
		}
	}
	return nil
}

func validateEnvImport(entry map[string]any) error {
	if _, ok := entry["prefix"].(string); !ok && entry["prefix"] != nil {
		return fmt.Errorf("prefix must be a string")
	}
	count := 0
	for key, raw := range entry {
		if key == "prefix" {
			continue
		}
		ref, _ := raw.(map[string]any)
		name, _ := ref["name"].(string)
		if name == "" {
			return fmt.Errorf("%s requires a name", key)
		}
		count++
	}
	if count != 1 {
		return fmt.Errorf("specify one source")
	}
	return nil
}

// A patch can clear a selector by setting it to null. Only the remaining selectors count.
func removeNullSelectors(source map[string]any) {
	maps.DeleteFunc(source, func(_ string, value any) bool { return value == nil })
}
