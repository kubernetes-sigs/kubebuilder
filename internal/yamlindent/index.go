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
	"cmp"
	"strings"
)

// Index returns the start and end of the first occurrence of text in content,
// or -1, -1 when there is none. Lines may be indented differently than in text,
// as long as they keep the same structure:
//   - text at column 0 matches top-level content, or the items of a top-level
//     sequence indented (like by a formatter)
//   - nested lines stay nested, and lines at the same level stay at the same level
//   - a sequence written at the same column as its key ("key:\n- item") may be
//     indented under it ("key:\n  - item")
//   - comments may be indented in any way
//   - commented YAML may be indented differently after its "#" too, as long as
//     it keeps the same structure, so that a block commented in another layout
//     ("# - source:\n#     kind: Service") is found ("#- source:\n#    kind: Service")
//   - text made of a single line must appear as is, at any indentation, since it
//     has no other lines to compare the structure with. The same goes for a
//     single indented line between newlines ("\n  key: value\n"), as nothing
//     anchors it to its column.
func Index(content, text string) (start, end int) {
	if idx := strings.Index(content, text); idx != -1 {
		return idx, idx + len(text)
	}
	textLines := strings.Split(text, "\n")
	if len(textLines) == 1 || singleIndentedLine(textLines) {
		return -1, -1
	}

	// The lines are compared without the carriage return of CRLF line endings,
	// in the text and in the content, while the offsets count it
	for i, line := range textLines {
		textLines[i] = strings.TrimSuffix(line, "\r")
	}
	lines := strings.Split(content, "\n")
	widths := make([]int, len(lines))
	for i, line := range lines {
		widths[i] = len(line) + 1
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	offset := 0
	for i := 0; i+len(textLines) <= len(lines); i++ {
		if start, end, ok := matchLines(lines, widths, i, textLines); ok {
			return offset + start, offset + end
		}
		offset += widths[i]
	}
	return -1, -1
}

// singleIndentedLine reports whether the lines hold at most one line that is
// not blank, and that line is indented
func singleIndentedLine(lines []string) bool {
	var content []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			content = append(content, line)
		}
	}
	return len(content) == 0 || (len(content) == 1 && strings.HasPrefix(content[0], " "))
}

// matchLines matches the text lines against the lines of the content starting
// at the given one, and returns the start and end of the match relative to the
// start of that line. widths holds the length of each line in the content,
// including its line ending.
func matchLines(lines []string, widths []int, first int, textLines []string) (start, end int, ok bool) {
	var structure, commented []indented
	afterDash := false

	offset := 0
	for i, textLine := range textLines {
		line := lines[first+i]
		body := strings.TrimLeft(textLine, " ")
		textIndent := len(textLine) - len(body)
		contentIndent := len(line) - len(strings.TrimLeft(line, " "))
		last := i == len(textLines)-1

		if comment, ok := matchComment(line[contentIndent:], body, last); ok {
			if i == 0 {
				start = contentIndent
			}
			if last {
				end = offset + contentIndent + comment.length
			}
			if comment.body != "" {
				commented = append(commented, indented{first + i, comment.textIndent, comment.contentIndent, comment.body})
			}
			offset += widths[first+i]
			continue
		}

		switch {
		case i == 0:
			// The text may start in the middle of the line
			if !strings.HasSuffix(line, body) {
				return 0, 0, false
			}
			start = len(line) - len(body)
			if body == "" {
				// The text starts with a newline, at the end of the line
				offset += widths[first+i]
				continue
			}
			if !isIndentation(line[:start]) {
				// The text would start inside a comment or another value
				return 0, 0, false
			}
			if strings.TrimLeft(line[:start], " ") != "" && !strings.HasPrefix(body, "#") {
				// The text starts after the dash of an item, so the column where
				// its first line begins is the one the next lines are nested in
				afterDash = true
				contentIndent = start
			}
		case body == "" && last:
			// The text ends with a newline, before the indentation of the next line
			end = offset
		case body == "":
			// A blank line only matches an empty one, as when matching exactly
			if line != "" {
				return 0, 0, false
			}
		case last:
			if !strings.HasPrefix(line[contentIndent:], body) {
				return 0, 0, false
			}
			end = offset + contentIndent + len(body)
		default:
			if line[contentIndent:] != body {
				return 0, 0, false
			}
		}
		if body != "" && !strings.HasPrefix(body, "#") {
			structure = append(structure, indented{first + i, textIndent, contentIndent, body})
		}
		offset += widths[first+i]
	}

	// Text at column 0 only matches indented content when it is an item of a
	// top-level sequence that a formatter indented. Text that starts after the
	// dash of an item is nested in that item instead, wherever the dash is.
	if !afterDash && len(structure) > 0 && matchedNested(lines, structure[0]) {
		return 0, 0, false
	}
	return start, end, sameStructure(structure) && sameStructure(commented)
}

// commentMatch is a commented line of the content that matched a commented
// line of the text, with the indentation each has after the "#"
type commentMatch struct {
	textIndent, contentIndent int
	// body is the commented text without the "#" and the indentation after it
	body string
	// length counts the matched part of the line, from its "#"
	length int
}

// matchComment reports whether the line of the content, without its
// indentation, is a comment with the same text as the line of the text, which
// may be indented differently after the "#". The last line of the text may end
// before the end of the line.
func matchComment(line, text string, last bool) (commentMatch, bool) {
	if !strings.HasPrefix(line, "#") || !strings.HasPrefix(text, "#") {
		return commentMatch{}, false
	}
	textBody := strings.TrimLeft(text[1:], " ")
	contentBody := strings.TrimLeft(line[1:], " ")
	if contentBody != textBody && (!last || !strings.HasPrefix(contentBody, textBody)) {
		return commentMatch{}, false
	}
	contentIndent := len(line) - 1 - len(contentBody)
	return commentMatch{
		textIndent:    len(text) - 1 - len(textBody),
		contentIndent: contentIndent,
		body:          textBody,
		length:        1 + contentIndent + len(textBody),
	}, true
}

// matchedNested reports whether head is at column 0 in the text but matched a
// nested line in the content. A line matching an item of a top-level sequence
// that a formatter indented ("- a.yaml" matching "  - a.yaml") is not nested.
func matchedNested(lines []string, head indented) bool {
	if head.textIndent != 0 || head.contentIndent == 0 {
		return false
	}
	column, ok := itemColumn(lines, head.line)
	return !isItem(head.body) || !ok || column != head.contentIndent
}

// isIndentation reports whether the text before a position on its line is
// only indentation, including the dashes of sequence items such as "  - ", so
// that what follows it starts a value
func isIndentation(prefix string) bool {
	prefix = strings.TrimLeft(prefix, " ")
	for prefix != "" {
		if !strings.HasPrefix(prefix, "- ") {
			return false
		}
		prefix = strings.TrimLeft(prefix[2:], " ")
	}
	return true
}

// indented is a line of the text that is not a comment, with its indentation
// in the text and the indentation of the line it matched in the content
type indented struct {
	line                      int
	textIndent, contentIndent int
	body                      string
}

// level is a level of nesting that a line of the text opened, with its
// indentation in the text and in the content
type level struct {
	textIndent, contentIndent int
	// sequence is set for a sequence that a formatter indented, under its key or
	// at the top level, whose items are deeper in the content than in the text
	sequence bool
	// textKey and contentKey are the columns of the key after the dash when the
	// line that opened the level is a sequence item, such as "- source:", or -1
	textKey, contentKey int
}

// newLevel returns the level that the line opens
func newLevel(entry indented, sequence bool) level {
	textKey, contentKey := -1, -1
	if isItem(entry.body) {
		afterDash := len(entry.body) - len(strings.TrimLeft(entry.body[1:], " "))
		textKey, contentKey = entry.textIndent+afterDash, entry.contentIndent+afterDash
	}
	return level{
		textIndent:    entry.textIndent,
		contentIndent: entry.contentIndent,
		sequence:      sequence,
		textKey:       textKey,
		contentKey:    contentKey,
	}
}

// nestedAlike reports whether a line nested in the level is nested the same way
// in the text and in the content. Under a sequence item such as "- source:", a
// line at the column of the key is a key of the item, and a deeper one is nested
// under the key.
func (l level) nestedAlike(entry indented) bool {
	return l.textKey < 0 || cmp.Compare(entry.textIndent, l.textKey) == cmp.Compare(entry.contentIndent, l.contentKey)
}

// closedBy reports whether the line ends the level: it is less indented in the
// text, or it follows a sequence indented under its key without being an item,
// such as the next key
func (l level) closedBy(entry indented) bool {
	return entry.textIndent < l.textIndent ||
		(entry.textIndent == l.textIndent && l.sequence && !isItem(entry.body))
}

// sameStructure reports whether the lines are nested in the content as they
// are in the text
func sameStructure(structure []indented) bool {
	// levels holds the levels that enclose the current line, from the outermost
	var levels []level
	for i, entry := range structure {
		var closed level
		for len(levels) > 0 && levels[len(levels)-1].closedBy(entry) {
			closed, levels = levels[len(levels)-1], levels[:len(levels)-1]
		}
		if len(levels) == 0 && i > 0 && entry.contentIndent >= closed.contentIndent {
			// The line closed the outermost level in the text, so it must be left
			// of that level in the content too, rather than nested in it
			return false
		}
		if len(levels) == 0 {
			// An item at column 0 that matched an indented top-level sequence opens
			// that sequence, so that the next top-level key closes it
			indentedSequence := entry.textIndent == 0 && entry.contentIndent > 0 && isItem(entry.body)
			levels = append(levels, newLevel(entry, indentedSequence))
			continue
		}

		// The line is either nested in the innermost level or at the same level
		innermost := levels[len(levels)-1]
		nested := entry.textIndent > innermost.textIndent
		switch {
		case nested && entry.contentIndent > innermost.contentIndent && innermost.nestedAlike(entry):
			// Nested in the text and in the content
			levels = append(levels, newLevel(entry, false))
		case !nested && entry.contentIndent == innermost.contentIndent:
			// At the same level in the text and in the content
		case !nested && i > 0 && indentedUnderKey(structure[i-1], entry, innermost):
			levels = append(levels, newLevel(entry, true))
		default:
			return false
		}
	}
	return true
}

// indentedUnderKey reports whether the line is the first item of a sequence
// that a formatter indented under its key: the key and the item are at the
// same level in the text ("key:\n- item"), but the item is deeper in the
// content ("key:\n  - item")
func indentedUnderKey(previous, entry indented, innermost level) bool {
	return isItem(entry.body) && opensBlock(previous.body) &&
		previous.textIndent == entry.textIndent &&
		!innermost.sequence && entry.contentIndent > innermost.contentIndent
}
