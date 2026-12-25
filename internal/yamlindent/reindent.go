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
	"slices"
	"strings"
)

// ReindentAt re-indents code that will be inserted at the offset of content
// with the indentation of the sequence around it. The code is
// returned unchanged when its first line would not start at column 0.
// Code left of the sequence is moved right to it, but code deeper than the
// sequence is left alone, because its caller placed it there on purpose, such
// as under "patch: |-".
func ReindentAt(content string, offset int, code string) string {
	indent, _, ok := sequenceAt(content, offset, code)
	if !ok {
		return code
	}
	return indentTo(code, indent)
}

// alignAt lines up code that was uncommented at the offset of content with the
// sequence around it. Unlike ReindentAt, it also moves items deeper than the
// sequence back to it, as described on dedentTo.
func alignAt(content string, offset int, code string) string {
	indent, preceding, ok := sequenceAt(content, offset, code)
	if !ok {
		return code
	}
	if column, ok := sequenceColumn(code); ok && column > indent {
		return dedentTo(code, column, indent, preceding)
	}
	return indentTo(code, indent)
}

// sequenceAt returns the column of the items of the sequence that code
// inserted at the offset of content belongs to, and the lines of the content
// before the code. ok is false when the code would not start at the start of a
// line, or there is no such sequence.
func sequenceAt(content string, offset int, code string) (indent int, preceding []string, ok bool) {
	midLine := offset > 0 && content[offset-1] != '\n'
	if midLine && !strings.HasPrefix(code, "\n") {
		return 0, nil, false
	}
	before := strings.Count(content[:offset], "\n")
	if midLine {
		// The offset is in the middle of a line and the code starts with a
		// newline, so that whole line comes before the code too
		before++
	}
	lines := strings.Split(content, "\n")
	indent, ok = itemColumn(lines, before)
	return indent, lines[:before], ok
}

// indentTo moves the items in code right to indent, the column of the
// sequence in the content, when they are left of it
func indentTo(code string, indent int) string {
	column, ok := sequenceColumn(code)
	if !ok || column >= indent {
		return code
	}
	lines := strings.Split(code, "\n")
	for i, line := range lines {
		// Empty lines are the ends of the lines around the code, which must not
		// get trailing or extra spaces
		if line != "" {
			lines[i] = strings.Repeat(" ", indent-column) + line
		}
	}
	return strings.Join(lines, "\n")
}

// dedentTo moves the items in code, at the column, back to indent, the column
// of the sequence in the content. preceding holds the lines of the content
// before the code.
//   - Items one column right of the sequence move back, as uncommenting
//     "# - source:" leaves them one column too deep.
//   - Items further right move back too, as when a formatter indented a
//     commented item deeper than the sequence. They only stay where they are
//     when the lines before them nest them there, such as under a key.
func dedentTo(code string, column, indent int, preceding []string) string {
	if column > indent+1 && nestedAt(preceding, column, indent) {
		return code
	}
	lines := strings.Split(code, "\n")
	for i, line := range lines {
		lines[i] = trimSpaces(line, column-indent)
	}
	return strings.Join(lines, "\n")
}

// nestedAt reports whether code inserted after the preceding lines, with its
// items at the column, is nested in those lines, so it must not be moved. The
// code is nested when it follows an item at the same column or follows a key such
// as "target:", or when it is anywhere under a block scalar such as "patch: |-".
func nestedAt(preceding []string, column, indent int) bool {
	// limit is the deepest column that can still hold a line enclosing the items
	limit := column
	first := true
	for _, line := range slices.Backward(preceding) {
		trimmed, current, ok := significant(line)
		if !ok || current > limit {
			continue
		}
		switch {
		case first && current == column && isItem(trimmed):
			return true
		case first && opensBlock(trimmed), opensBlockScalar(trimmed):
			return true
		case current <= indent:
			// The sequence or its key: nothing nests the items in between
			return false
		}
		// A line holding a value, which cannot hold the items, but a line left of
		// it can, such as the header of a block scalar
		first, limit = false, current-1
	}
	return false
}

// trimSpaces removes up to n spaces from the start of the line
func trimSpaces(line string, n int) string {
	trimmed := strings.TrimLeft(line, " ")
	return line[min(n, len(line)-len(trimmed)):]
}

// sequenceColumn returns the column of the items when the code is made of
// sequence items at the same column, optionally with comments between them and
// more indented lines that continue an item
func sequenceColumn(code string) (column int, ok bool) {
	hasItem := false
	for line := range strings.SplitSeq(code, "\n") {
		trimmed, current, significant := significant(line)
		if !significant {
			continue
		}
		switch {
		case !hasItem && isItem(trimmed):
			column, hasItem = current, true
		case !hasItem:
			return 0, false
		case current < column || (current == column && !isItem(trimmed)):
			return 0, false
		}
	}
	return column, hasItem
}

// itemColumn returns the column of the items of the list that code inserted
// before lines[before] belongs to, so the code can be indented to match them.
// That list is the value of the last top-level key before that line, such as
// "resources:", and runs until the next top-level key. Its items are the least
// indented lines under the key, as deeper items belong to nested lists. ok is
// false when the value is not a list, such as a mapping, or the list has no
// items yet.
func itemColumn(lines []string, before int) (column int, ok bool) {
	before = min(max(before, 0), len(lines))

	// Find the top-level key that the position belongs to
	start := 0
	for i := before - 1; i >= 0; i-- {
		if trimmed, indent, ok := significant(lines[i]); ok && indent == 0 {
			if isItem(trimmed) {
				// The sequence starts at column 0
				return 0, true
			}
			start = i + 1
			break
		}
	}

	indent := 0
	found, sequence := false, true
	for _, line := range lines[start:] {
		trimmed, current, ok := significant(line)
		if !ok {
			continue
		}
		if current == 0 && !isItem(trimmed) {
			// The next top-level key ends the block
			break
		}
		switch {
		case !found || current < indent:
			indent, found, sequence = current, true, isItem(trimmed)
		case current == indent:
			sequence = sequence && isItem(trimmed)
		}
	}
	return indent, found && sequence
}
