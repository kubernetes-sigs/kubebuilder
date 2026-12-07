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

package appliers

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	sigsyaml "sigs.k8s.io/yaml"
)

// yamlLineBreaks are the characters, besides the line feed and the carriage return, that YAML reads
// as a line break. The YAML encoder writes them as they are in single-quoted and block scalars.
const yamlLineBreaks = "\u0085\u2028\u2029"

// QuoteValuesWithYAMLLineBreaks writes each single-quoted or block scalar of yamlContent that holds
// one of yamlLineBreaks as a double-quoted string on one line, where those characters are escaped.
// The appliers read the content line by line, split on line feeds only: a raw YAML line break would
// make the text after it a line of its own for YAML but not for them. The decoded content does not
// change: when it would, or when the content does not parse, yamlContent is returned as it is.
func QuoteValuesWithYAMLLineBreaks(yamlContent string) string {
	if !strings.ContainsAny(yamlContent, yamlLineBreaks) {
		return yamlContent
	}
	var document yaml.Node
	if yaml.Unmarshal([]byte(yamlContent), &document) != nil {
		return yamlContent
	}
	lineStarts := logicalLineStarts(yamlContent)
	type replacement struct {
		start, end int
		text       string
	}
	var replacements []replacement
	walkScalars(&document, -1, func(node *yaml.Node, parentIndent int) {
		if node.Line > len(lineStarts) {
			return
		}
		start := offsetOfColumn(yamlContent, lineStarts[node.Line-1], node.Column)
		end := -1
		switch node.Style {
		case yaml.SingleQuotedStyle:
			end = singleQuotedEnd(yamlContent, start)
		case yaml.LiteralStyle, yaml.FoldedStyle:
			end = blockScalarEnd(yamlContent, lineStarts, node.Line, parentIndent)
		}
		// The text, not the value, as YAML reads U+0085 in a block scalar as a line feed.
		if end < 0 || !strings.ContainsAny(yamlContent[start:end], yamlLineBreaks) {
			return
		}
		quoted, ok := doubleQuoted(node.Value)
		if !ok {
			return
		}
		if node.Style != yaml.SingleQuotedStyle {
			quoted += "\n"
		}
		replacements = append(replacements, replacement{start: start, end: end, text: quoted})
	})
	if len(replacements) == 0 {
		return yamlContent
	}
	result := yamlContent
	// From the last to the first, so the offsets of the ones before stay valid.
	for _, change := range slices.Backward(replacements) {
		result = result[:change.start] + change.text + result[change.end:]
	}
	var before, after any
	if sigsyaml.Unmarshal([]byte(yamlContent), &before) != nil ||
		sigsyaml.Unmarshal([]byte(result), &after) != nil || !reflect.DeepEqual(before, after) {
		return yamlContent
	}
	return result
}

// walkScalars calls visit, in document order, for each scalar value under node with the
// indentation of the mapping or sequence that holds it.
func walkScalars(node *yaml.Node, parentIndent int, visit func(*yaml.Node, int)) {
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			walkScalars(child, -1, visit)
		}
	case yaml.MappingNode:
		for i := 1; i < len(node.Content); i += 2 {
			// The value of a block mapping entry is indented deeper than its key.
			walkScalars(node.Content[i], node.Content[i-1].Column-1, visit)
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			walkScalars(child, node.Column-1, visit)
		}
	case yaml.ScalarNode:
		visit(node, parentIndent)
	}
}

// logicalLineStarts returns the offset in content of each line as YAML counts lines: each line
// feed and each of yamlLineBreaks ends one.
func logicalLineStarts(content string) []int {
	starts := []int{0}
	for offset, char := range content {
		if char == '\n' || strings.ContainsRune(yamlLineBreaks, char) {
			starts = append(starts, offset+utf8.RuneLen(char))
		}
	}
	return starts
}

// offsetOfColumn returns the offset in content of the 1-based column, counted in characters, of the
// line that starts at lineStart.
func offsetOfColumn(content string, lineStart, column int) int {
	offset := lineStart
	for range column - 1 {
		_, size := utf8.DecodeRuneInString(content[offset:])
		offset += size
	}
	return min(offset, len(content))
}

// singleQuotedEnd returns the offset after the single-quoted scalar that starts at start, or -1.
// Two single quotes in a row are one quote of the value.
func singleQuotedEnd(content string, start int) int {
	for offset := start + 1; offset < len(content); offset++ {
		if content[offset] != '\'' {
			continue
		}
		if offset+1 < len(content) && content[offset+1] == '\'' {
			offset++
			continue
		}
		return offset + 1
	}
	return -1
}

// blockScalarEnd returns the offset of the first line, as YAML counts lines, after the block
// scalar whose header is on the 1-based headerLine: the first line that is not blank and is
// indented no deeper than the mapping or sequence that holds the scalar. That line can follow a
// YAML line break of the value, on the same line of the file.
func blockScalarEnd(content string, lineStarts []int, headerLine, parentIndent int) int {
	for line := headerLine; line < len(lineStarts); line++ {
		text := content[lineStarts[line]:]
		if end := strings.IndexAny(text, "\n"+yamlLineBreaks); end >= 0 {
			text = text[:end]
		}
		indent := len(text) - len(strings.TrimLeft(text, " "))
		if strings.TrimSpace(text) != "" && indent <= parentIndent {
			return lineStarts[line]
		}
	}
	return len(content)
}

// doubleQuoted returns value as a YAML double-quoted string on one line, with yamlLineBreaks
// escaped. A JSON string is a YAML double-quoted string, and JSON escapes U+2028 and U+2029. The YAML
// marshaller writes U+0085 as a space, so the content never has it.
func doubleQuoted(value string) (string, bool) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return "", false
	}
	return strings.TrimSuffix(buffer.String(), "\n"), true
}
