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

// Package yamledit keeps the text edits that Kubebuilder makes to YAML files safe.
//
// Kubebuilder scaffolds list items at the column of their key ("resources:\n- role.yaml"),
// as kubectl, kustomize and controller-gen write them, and edits those files as text.
// Formatters such as prettier, or yamlfmt with its default settings, indent the items
// ("resources:\n  - role.yaml"). An item added at column 0 to such a list breaks the file.
//
// The package does three things for the helpers that edit files:
//   - Find finds text that a formatter moved to the indentation of what surrounds it.
//   - AlignWithList indents the code of an edit as the list it lands in, at any depth.
//   - Check refuses an edit that turns valid YAML into invalid YAML.
//
// All of them treat files that are not YAML as plain text.
package yamledit

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// AlignWithList returns code indented as the list it lands in when it is added at offset
// to the content of the file at path.
//
// Code is written for the layout that Kubebuilder scaffolds, with the items of a list at
// the column of its key. When a formatter indented the items of the list that the code
// joins, at any depth, every line of the code moves by the same amount: the items it adds
// and what is nested in them.
//
// Code that starts a new top-level key is returned as it is, and so is code added where
// the file has the layout that the code was written for. Only Kubernetes manifests (.yaml)
// are scaffolded with that layout: code for other files is returned as it is.
func AlignWithList(path, content string, offset int, code string) string {
	if !isManifest(path) || !joinsList(code) || !startsLine(content, offset, code) {
		return code
	}
	first := firstContentLine(code)
	column := indentOf(first)
	line := entry{column: column, item: isItem(strings.TrimLeft(first, " "))}
	shift := destination(content, offset, line) - column
	if shift <= 0 {
		return code
	}

	lines := strings.Split(code, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			lines[i] = strings.Repeat(" ", shift) + line
		}
	}
	return strings.Join(lines, "\n")
}

// Find returns where target is in the content of the file at path: the offsets of its
// start and of its end, and whether it was found.
//
// In YAML files, formatters move whole blocks to the indentation of what surrounds them,
// comments included. Target is then also found when every one of its lines has the same
// indentation before it. The start is at that indentation, not after it.
func Find(path, content, target string) (start, end int, found bool) {
	if start = strings.Index(content, target); start != -1 {
		return start, start + len(target), true
	}
	if !isYAML(path) || strings.TrimSpace(target) == "" {
		return 0, 0, false
	}

	wanted := strings.Split(strings.Trim(target, "\n"), "\n")
	position := 0
	lines := strings.SplitAfter(content, "\n")
	for i, line := range lines {
		if end, found = matchIndented(lines[i:], wanted); found {
			return position, position + end, true
		}
		position += len(line)
	}
	return 0, 0, false
}

// matchIndented reports whether the lines start with the wanted lines, all with the same
// indentation before them, and returns the length of the text that matches
func matchIndented(lines, wanted []string) (length int, matches bool) {
	if len(lines) < len(wanted) {
		return 0, false
	}
	indent := strings.Repeat(" ", indentOf(lines[0]))
	if indent == "" {
		return 0, false
	}
	for i, want := range wanted {
		line := strings.TrimRight(lines[i], "\r\n")
		last := i == len(wanted)-1
		switch {
		case strings.TrimSpace(want) == "" && strings.TrimSpace(line) == "":
			length += len(line)
		case last && strings.HasPrefix(line, indent+want):
			length += len(indent) + len(want)
		case !last && line == indent+want:
			length += len(line)
		default:
			return 0, false
		}
		if !last {
			length += len(lines[i]) - len(line)
		}
	}
	return length, true
}

// Check returns an error when editing the file at path from before to after turns
// valid YAML into invalid YAML. Content that was not valid YAML before the edit,
// such as a Helm template with "{{- if }}" lines, is not checked.
func Check(path, before, after string) error {
	if !isYAML(path) || !valid(before) || valid(after) {
		return nil
	}
	return fmt.Errorf("editing %q would leave it with invalid YAML. The file may have been reformatted "+
		"or changed in a way that the edit does not expect. Make the change manually", path)
}

// isManifest reports whether the path is a Kubernetes manifest, which Kubebuilder scaffolds
// with list items at the column of their key. They have the .yaml extension. The .yml files
// that Kubebuilder scaffolds are GitHub workflows and the configuration of tools: their list
// items are indented under their key, and the code that edits them is written for that layout.
func isManifest(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".yaml")
}

// isYAML reports whether the path is a YAML file
func isYAML(path string) bool {
	extension := strings.ToLower(filepath.Ext(path))
	return extension == ".yaml" || extension == ".yml"
}

// valid reports whether every document in the content is YAML that kubectl and kustomize
// accept: it parses, and no mapping has the same key twice
func valid(content string) bool {
	decoder := yaml.NewDecoder(strings.NewReader(content))
	for {
		var document yaml.Node
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil || hasDuplicateKeys(&document) {
			return false
		}
	}
}

// hasDuplicateKeys reports whether a mapping in the node has the same key twice, as when an
// edit adds a second "patches:" to a file. The YAML decoder accepts it into a node.
func hasDuplicateKeys(node *yaml.Node) bool {
	if node.Kind == yaml.MappingNode {
		keys := make(map[string]struct{}, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag == mergeTag {
				continue
			}
			if _, found := keys[key.Value]; found {
				return true
			}
			keys[key.Value] = struct{}{}
		}
	}
	return slices.ContainsFunc(node.Content, hasDuplicateKeys)
}

// mergeTag is the tag of the "<<" key, which a mapping may have more than once
const mergeTag = "!!merge"

// entry is a line of YAML content: a key or a list item
type entry struct {
	// column is the indentation that the line has in the file
	column int
	// scaffolded is the indentation that the line has in the layout that Kubebuilder
	// scaffolds for Kubernetes manifests: list items at the column of their key, and
	// maps indented by two spaces
	scaffolded int
	// item tells whether the line is a list item
	item bool
	// opens tells whether the line ends with its key, so that its value is on the lines after it
	opens bool
}

// destination returns the column that the line of an edit has in the content when it is
// added at offset. The line is written for the scaffolded layout, and it joins the list
// items or the keys that enclose offset. Its column is returned as it is when nothing
// around offset tells where the line goes.
func destination(content string, offset int, line entry) int {
	enclosing := enclosingEntries(content[:offset])
	for i, found := range slices.Backward(enclosing) {
		switch {
		case found.item == line.item && found.scaffolded == line.column:
			// A list item or a key next to the line
			return found.column
		case line.item && found.opens && i == len(enclosing)-1 && found.scaffolded == line.column:
			// The key of the list, which has no item before offset
			return firstItemColumn(content[offset:], found.column)
		case !line.item && found.item && found.scaffolded == line.column-mapIndent:
			// The list item that holds the key
			return found.column + mapIndent
		}
	}
	return line.column
}

// newEntry returns the entry of a line that holds YAML content
func newEntry(line string) entry {
	text, _, _ := strings.Cut(line, " #")
	return entry{
		column: indentOf(line),
		item:   isItem(strings.TrimLeft(line, " ")),
		opens:  strings.HasSuffix(strings.TrimRight(text, " "), ":"),
	}
}

// mapIndent is the indentation of the keys of a map under their parent
const mapIndent = 2

// enclosingEntries returns the keys and list items that enclose the end of the content,
// the outermost first, with the indentation that each has in the scaffolded layout
func enclosingEntries(content string) []entry {
	var enclosing []entry
	lines := strings.Split(content, "\n")
	for _, raw := range slices.Backward(lines) {
		line := strings.TrimRight(raw, "\r")
		if !hasContent(line) {
			continue
		}
		current := newEntry(line)
		if opensBlockScalar(line) {
			// The lines found under it are its text
			enclosing = slices.DeleteFunc(enclosing, func(inner entry) bool { return inner.column > current.column })
		}
		if len(enclosing) > 0 && !encloses(current, enclosing[0]) {
			continue
		}
		enclosing = slices.Insert(enclosing, 0, current)
		if current.column == 0 && !current.item {
			break
		}
	}

	for i := range enclosing {
		switch {
		case i == 0:
			enclosing[i].scaffolded = enclosing[i].column
		case enclosing[i].item && !enclosing[i-1].item:
			enclosing[i].scaffolded = enclosing[i-1].scaffolded
		default:
			enclosing[i].scaffolded = enclosing[i-1].scaffolded + mapIndent
		}
	}
	return enclosing
}

// encloses reports whether the outer line, which comes before the inner one in the file,
// is its parent: it is indented less, or it is the key of the list item at its own column
func encloses(outer, inner entry) bool {
	return outer.column < inner.column || (outer.column == inner.column && inner.item && !outer.item)
}

// firstItemColumn returns the column of the items that the list of a key at keyColumn has
// in the content that follows the key, or keyColumn when the list has no items there
func firstItemColumn(content string, keyColumn int) int {
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimRight(line, "\r")
		if !hasContent(line) {
			continue
		}
		if column := indentOf(line); column >= keyColumn && isItem(strings.TrimLeft(line, " ")) {
			return column
		}
		break
	}
	return keyColumn
}

// firstContentLine returns the first line of the code that is not blank or a comment
func firstContentLine(code string) string {
	for line := range strings.SplitSeq(code, "\n") {
		if hasContent(line) {
			return strings.TrimRight(line, "\r")
		}
	}
	return ""
}

// indentOf returns the number of spaces that start the line
func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

// joinsList reports whether the code is part of a list: its first line with content
// is a list item or is nested in one. Comments are not content, and a key at column 0
// starts a mapping of its own.
func joinsList(code string) bool {
	for line := range strings.SplitSeq(code, "\n") {
		if hasContent(line) {
			return isItem(line) || strings.HasPrefix(line, " ")
		}
	}
	return false
}

// startsLine reports whether code added at offset begins at the start of a line,
// so that its indentation is the one it was written with
func startsLine(content string, offset int, code string) bool {
	return strings.HasPrefix(code, "\n") || strings.HasPrefix(code, "\r\n") ||
		offset == 0 || content[offset-1] == '\n'
}

// hasContent reports whether the line holds YAML content rather than being blank or a comment
func hasContent(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed != "" && !strings.HasPrefix(trimmed, "#")
}

// blockScalarHeader matches the end of a line that opens a block scalar, such as "patch: |-"
var blockScalarHeader = regexp.MustCompile(`:\s+[|>][-+1-9]*\s*(#.*)?$`)

// opensBlockScalar reports whether the lines after the line are the text of a block scalar
func opensBlockScalar(line string) bool {
	return blockScalarHeader.MatchString(strings.TrimRight(line, "\r\n"))
}

// isItem reports whether the text starts with a list item, such as "- role.yaml"
// or a "-" whose value is on the following lines
func isItem(text string) bool {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimRight(line, "\r")
	return line == "-" || strings.HasPrefix(line, "- ")
}
