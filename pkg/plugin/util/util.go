/*
Copyright 2019 The Kubernetes Authors.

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

package util

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"strings"

	"sigs.k8s.io/kubebuilder/v4/internal/yamledit"
)

const (
	// KubebuilderBinName define the name of the kubebuilder binary to be used in the tests
	KubebuilderBinName = "kubebuilder"
)

// RandomSuffix returns a 4-letter string.
func RandomSuffix() (string, error) {
	source := []rune("abcdefghijklmnopqrstuvwxyz")
	res := make([]rune, 4)
	for i := range res {
		bi := new(big.Int)
		r, err := rand.Int(rand.Reader, bi.SetInt64(int64(len(source))))
		if err != nil {
			return "", fmt.Errorf("failed to generate random number: %w", err)
		}
		res[i] = source[r.Int64()]
	}
	return string(res), nil
}

// GetNonEmptyLines converts given command output string into individual objects
// according to line breakers, and ignores the empty elements in it.
func GetNonEmptyLines(output string) []string {
	var res []string
	elements := strings.SplitSeq(output, "\n")
	for element := range elements {
		if element != "" {
			res = append(res, element)
		}
	}

	return res
}

// InsertCode searches target content in the file and insert `toInsert` after the target.
// In YAML files, code inserted in a list that a formatter indented is indented with it.
func InsertCode(filename, target, code string) error {
	//nolint:gosec // false positive
	contents, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	_, end, found := yamledit.Find(filename, string(contents), target)
	if !found {
		return fmt.Errorf("string %s not found in %s", target, string(contents))
	}
	code = yamledit.AlignWithList(filename, string(contents), end, code)

	return writeEdit(filename, string(contents), string(contents[:end])+code+string(contents[end:]))
}

// InsertCodeIfNotExist insert code if it does not already exist
func InsertCodeIfNotExist(filename, target, code string) error {
	//nolint:gosec // false positive
	contents, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	if hasCode(filename, string(contents), code) {
		return nil
	}

	return InsertCode(filename, target, code)
}

// AppendCodeIfNotExist checks if the code does not already exist in the file, and if not, appends it to the end.
// In YAML files, code appended to a list that a formatter indented is indented with it.
func AppendCodeIfNotExist(filename, code string) error {
	contents, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	if hasCode(filename, string(contents), code) {
		return nil // Code already exists, no need to append.
	}

	written := yamledit.AlignWithList(filename, string(contents), len(contents), code)
	return writeEdit(filename, string(contents), string(contents)+written)
}

// hasCode reports whether the content of the file has the code. In YAML files the code
// may be there with the indentation of the list that it is in.
func hasCode(filename, contents, code string) bool {
	_, _, found := yamledit.Find(filename, contents, code)
	return found
}

// writeEdit writes the edited content of the file. It returns an error, and leaves
// the file as it is, when the edit would turn a valid YAML file into an invalid one.
func writeEdit(filename, before, after string) error {
	if err := yamledit.Check(filename, before, after); err != nil {
		return fmt.Errorf("failed to edit file: %w", err)
	}
	//nolint:gosec // false positive
	if err := os.WriteFile(filename, []byte(after), 0o644); err != nil {
		return fmt.Errorf("failed to write file %q: %w", filename, err)
	}

	return nil
}

// AppendCodeAtTheEnd appends the given code at the end of the file.
func AppendCodeAtTheEnd(filename, code string) error {
	f, err := os.OpenFile(filename, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("failed to open file %q: %w", filename, err)
	}
	defer func() {
		if err = f.Close(); err != nil {
			return
		}
	}()

	if _, errWriteString := f.WriteString(code); errWriteString != nil {
		return fmt.Errorf("failed to write to file %q: %w", filename, errWriteString)
	}

	return nil
}

// UncommentCode searches for target in the file and remove the comment prefix
// of the target content. The target content may span multiple lines.
// In YAML files, code uncommented in a list that a formatter indented is indented with it.
func UncommentCode(filename, target, prefix string) error {
	//nolint:gosec // false positive
	content, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	strContent := string(content)

	start, end, found := yamledit.Find(filename, strContent, target)
	if !found {
		return fmt.Errorf("unable to find the code %q to be uncommented", target)
	}

	// Split on "\n" instead of scanning lines so that a newline at the end
	// of target is kept and the next line of the file is not joined to it.
	lines := strings.Split(target, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, prefix)
	}
	code := yamledit.AlignWithList(filename, strContent, start, strings.Join(lines, "\n"))

	return writeEdit(filename, strContent, strContent[:start]+code+strContent[end:])
}

// CommentCode searches for target in the file and adds the comment prefix
// to the target content. The target content may span multiple lines.
// In YAML files, the target is also found with the indentation that a formatter
// gave to it, and the prefix goes after that indentation.
func CommentCode(filename, target, prefix string) error {
	// Read the file content
	content, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", filename, err)
	}
	strContent := string(content)

	// Find the target code to be commented
	start, end, found := yamledit.Find(filename, strContent, target)
	if !found {
		return fmt.Errorf("failed to find the code %q to be commented", target)
	}

	// Add the comment prefix to each line of the code, after its indentation
	// when the file has more than target does. Line endings are kept: a
	// newline is only written where the code has one.
	lines := strings.Split(strContent[start:end], "\n")
	targetLines := strings.Split(target, "\n")
	for i, line := range lines {
		if i == len(lines)-1 && line == "" {
			break
		}
		indent := ""
		if i < len(targetLines) && len(line) > len(targetLines[i]) && strings.HasSuffix(line, targetLines[i]) {
			indent = line[:len(line)-len(targetLines[i])]
		}
		lines[i] = indent + prefix + strings.TrimPrefix(line, indent)
	}

	return writeEdit(filename, strContent, strContent[:start]+strings.Join(lines, "\n")+strContent[end:])
}

// EnsureExistAndReplace check if the content exists and then do the replacement
func EnsureExistAndReplace(input, match, replace string) (string, error) {
	if !strings.Contains(input, match) {
		return "", fmt.Errorf("can't find %q", match)
	}
	return strings.ReplaceAll(input, match, replace), nil
}

// ReplaceInFile replaces all instances of old with new in the file at path.
func ReplaceInFile(path, oldValue, newValue string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat file %q: %w", path, err)
	}
	//nolint:gosec // false positive
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", path, err)
	}
	if !strings.Contains(string(b), oldValue) {
		return errors.New("unable to find the content to be replaced")
	}
	s := strings.ReplaceAll(string(b), oldValue, newValue)
	if err = os.WriteFile(path, []byte(s), info.Mode()); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}
	return nil
}

// ReplaceRegexInFile finds all strings that match `match` and replaces them
// with `replace` in the file at path.
//
// This function is currently unused in the Kubebuilder codebase,
// but is used by other projects and may be used in Kubebuilder in the future.
func ReplaceRegexInFile(path, match, replace string) error {
	matcher, err := regexp.Compile(match)
	if err != nil {
		return fmt.Errorf("failed to compile regular expression %q: %w", match, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat file %q: %w", path, err)
	}
	//nolint:gosec // false positive
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", path, err)
	}
	s := matcher.ReplaceAllString(string(b), replace)
	if s == string(b) {
		return errors.New("unable to find the content to be replaced")
	}

	if err = os.WriteFile(path, []byte(s), info.Mode()); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// HasFileContentWith check if given `text` can be found in file
func HasFileContentWith(path, text string) (bool, error) {
	//nolint:gosec
	contents, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("failed to read file %q: %w", path, err)
	}

	return strings.Contains(string(contents), text), nil
}
