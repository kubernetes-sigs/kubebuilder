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

// Uncomment removes the comment prefix from content[start:end], as found by
// Index, and lines the result up with the YAML around it. It returns the code
// that replaces content[from:end]. from is the start of the line when only
// indentation precedes start, so that indentation is adjusted too.
func Uncomment(content string, start, end int, prefix string) (from int, code string) {
	if column := columnOf(content, start); column > 0 {
		start -= column
	}
	// Split on "\n" instead of scanning lines so that a newline at the end
	// of the text is kept and the next line of the content is not joined to it
	lines := strings.Split(content[start:end], "\n")
	return start, uncommentLines(content, start, lines, prefix)
}

// CommentedAlike reports whether the lines of content[start:end], as found by
// Index for text, start with the prefix where the lines of text do. Index
// allows a different indentation after the "#", so a line of the content can
// lack the text after the "#" of a prefix such as "# ".
func CommentedAlike(content string, start, end int, text, prefix string) bool {
	prefix = strings.TrimLeft(prefix, " ")
	hasPrefix := func(line string) bool {
		return strings.HasPrefix(strings.TrimLeft(line, " "), prefix)
	}
	lines := strings.Split(content[start:end], "\n")
	textLines := strings.Split(text, "\n")
	if len(lines) != len(textLines) {
		return false
	}
	for i, line := range lines {
		if hasPrefix(line) != hasPrefix(textLines[i]) {
			return false
		}
	}
	return true
}

// CommentColumn returns where to start commenting content[start:end], as found
// by Index, and the column of the prefix on the lines after the first. Text
// that is a whole sequence item is commented from its dash, so that no empty
// item is left behind.
func CommentColumn(content string, start, end int) (from, column int) {
	dash, whole, ok := itemOf(content, start, end)
	switch {
	case !ok:
		return start, max(columnOf(content, start), 0)
	case whole:
		return lineStart(content, start) + dash, dash
	default:
		return start, start - lineStart(content, start)
	}
}

// uncommentedLine is a line of the text being uncommented
type uncommentedLine struct {
	// original is the line as it is in the content
	original string
	// commented is set when the line starts with the prefix. Other lines are
	// written back as they are.
	commented bool
	// indent is the indentation that is kept before the uncommented line
	indent string
	// body is the line without the prefix and the indentation before it
	body string
}

// String returns the line as it is written back: a commented line without its
// prefix, and a line that was not commented, which has no prefix, as it was
func (l uncommentedLine) String() string {
	if !l.commented {
		return l.original
	}
	return l.indent + l.body
}

// uncommentLines removes the prefix from the lines at the offset of content,
// and lines them up with the YAML around them:
//   - commented lines indented deeper than the first one move back to its column
//   - list items take the indentation of the list they are in
//   - lines that were not commented are left as they are
func uncommentLines(content string, offset int, lines []string, prefix string) string {
	uncommented := make([]uncommentedLine, len(lines))
	for i, line := range lines {
		uncommented[i] = removePrefix(line, prefix)
	}

	// Move the lines back to the column of the first commented line. Lines before
	// it that were not commented, such as a key that the text holds for context,
	// do not set the column.
	first := slices.IndexFunc(uncommented, func(line uncommentedLine) bool { return line.commented })
	if first == -1 {
		return strings.Join(lines, "\n")
	}
	column := len(uncommented[first].indent)
	if first == 0 {
		column = columnOf(content, offset)
		if column >= 0 {
			column += len(uncommented[first].indent)
		}
	}
	for i, line := range uncommented {
		if line.commented && column >= 0 && len(line.indent) > column {
			uncommented[i].indent = strings.Repeat(" ", column)
		}
	}

	if commentIndentCounted(content, offset, uncommented) {
		for i := range uncommented {
			uncommented[i].indent = ""
		}
	}

	return alignUncommented(content, offset, uncommented, first)
}

// removePrefix removes the prefix from the line, after its indentation or, when
// the prefix includes the indentation such as "    # ", at its start
func removePrefix(line, prefix string) uncommentedLine {
	trimmed := strings.TrimLeft(line, " ")
	indent := line[:len(line)-len(trimmed)]
	var body string
	switch {
	case strings.HasPrefix(trimmed, prefix):
		body = strings.TrimPrefix(trimmed, prefix)
	case strings.HasPrefix(line, prefix):
		indent, body = "", strings.TrimPrefix(line, prefix)
	default:
		return uncommentedLine{original: line}
	}
	if strings.TrimSuffix(body, "\r") == "" {
		// A line holding only the prefix becomes empty, without trailing spaces
		indent = ""
	}
	return uncommentedLine{original: line, commented: true, indent: indent, body: body}
}

// alignUncommented lines the uncommented lines at the offset of content up with
// the list they are in. first is the index of the first commented line. Lines
// that were not commented are never moved: they are blanked out while the
// others are aligned, and put back afterwards.
func alignUncommented(content string, offset int, lines []uncommentedLine, first int) string {
	at := offset
	for _, line := range lines[:first] {
		at += len(line.original) + 1
	}
	code := make([]string, len(lines)-first)
	for i, line := range lines[first:] {
		if line.commented {
			code[i] = line.String()
		}
	}
	// Uncommented items can be one column too deep, or indented deeper by a formatter
	aligned := strings.Split(alignAt(content, at, strings.Join(code, "\n")), "\n")

	result := make([]string, len(lines))
	for i, line := range lines {
		result[i] = line.original
		if line.commented {
			result[i] = aligned[i-first]
		}
	}
	return strings.Join(result, "\n")
}

// commentIndentCounted reports whether the uncommented lines count their
// indentation twice: once after the prefix, as in "#      - name: x", and once
// before it, added by a formatter.
func commentIndentCounted(content string, offset int, lines []uncommentedLine) bool {
	if columnOf(content, offset) != 0 {
		return false
	}
	for _, line := range lines {
		body := strings.TrimLeft(line.body, " ")
		if !line.commented || strings.TrimSpace(body) == "" {
			continue
		}
		withoutIndent := len(line.body) - len(body)
		withIndent := len(line.indent) + withoutIndent
		if withoutIndent == 0 || line.indent == "" {
			// The line holds no indentation of its own, or there is none before the prefix
			return false
		}
		contentLines := strings.Split(content, "\n")
		first := strings.Count(content[:offset], "\n")
		last := first + len(lines) - 1
		if lines[len(lines)-1].String() == "" {
			// The text ends with a newline: the empty piece after it is not a line
			// of the block, and the line after the block is its next neighbour
			last--
		}
		item := isItem(body)
		return !leavesBlock(contentLines, first, len(line.indent), withoutIndent) &&
			!linesUp(contentLines, first, last, withIndent, item) &&
			linesUp(contentLines, first, last, withoutIndent, item)
	}
	return false
}

// leavesBlock reports whether moving a comment at the indent to the column
// would take it out of the block that the line before it opens, such as
// "args:" for "    args:\n    #  - --x" moved to column 2
func leavesBlock(lines []string, first, indent, column int) bool {
	for i := min(first, len(lines)) - 1; i >= 0; i-- {
		trimmed, current, ok := significant(lines[i])
		if !ok {
			continue
		}
		return opensBlock(trimmed) && current <= indent && column < current
	}
	return false
}

// linesUp reports whether an item, or a key when item is false, at the column
// would line up with the lines around lines first to last.
func linesUp(lines []string, first, last, column int, item bool) bool {
	matches := func(line string) (done, ok bool) {
		trimmed, current, significant := significant(line)
		if !significant || current > column {
			return false, false
		}
		return true, current == column && isItem(trimmed) == item
	}
	for i := min(first, len(lines)) - 1; i >= 0; i-- {
		if done, ok := matches(lines[i]); done {
			if ok {
				return true
			}
			break
		}
	}
	for i := max(last+1, 0); i < len(lines); i++ {
		if done, ok := matches(lines[i]); done {
			return ok
		}
	}
	return false
}

// itemOf reports whether content[start:end] starts right after the dash of a
// sequence item, such as "name: foo" in "  - name: foo". It returns the column
// of that dash, and whether the text is the whole item: only blank lines and
// comments follow it before the next line at the dash's column or left of it.
func itemOf(content string, start, end int) (dash int, whole, ok bool) {
	prefix := content[lineStart(content, start):start]
	dash = strings.LastIndex(prefix, "-")
	if dash == -1 || !isIndentation(prefix) {
		// The text does not start right after a dash
		return 0, false, false
	}

	rest := content[end:]
	if end > 0 && content[end-1] != '\n' {
		// The text ends inside its last line: the rest of that line must be blank
		line, after, _ := strings.Cut(rest, "\n")
		if strings.TrimSpace(line) != "" {
			return dash, false, true
		}
		rest = after
	}
	for line := range strings.SplitSeq(rest, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if strings.TrimSpace(trimmed) == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		return dash, len(line)-len(trimmed) <= dash, true
	}
	return dash, true, true
}

// lineStart returns the offset of the start of the line holding the offset
func lineStart(content string, offset int) int {
	return strings.LastIndex(content[:offset], "\n") + 1
}

// columnOf returns the column of the offset in the content when only spaces
// precede it on its line, or -1 otherwise
func columnOf(content string, offset int) int {
	start := lineStart(content, offset)
	if strings.TrimLeft(content[start:offset], " ") != "" {
		return -1
	}
	return offset - start
}
