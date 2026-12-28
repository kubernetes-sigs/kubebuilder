/*
Copyright 2021 The Kubernetes Authors.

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

package external

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/afero"
	"github.com/spf13/pflag"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/internal/flagmetadata"
	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	yamlstore "sigs.k8s.io/kubebuilder/v4/pkg/config/store/yaml"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"
)

const (
	flagTypeBool   = "bool"
	flagTypeString = "string"
	flagTypeFloat  = "float"

	flagNameGroup   = "group"
	flagNameVersion = "version"
	flagNameKind    = "kind"
	flagNameHelp    = "help"

	// flagTerminator ends the flags of a command line: the args after it are positional.
	flagTerminator = "--"

	// helpShorthand is the short form of the help flag.
	helpShorthand = "-h"
)

var outputGetter ExecOutputGetter = &execOutputGetter{}

const defaultMetadataTemplate = `
%s is an external plugin for scaffolding files to help with your Operator development.

For more information on how to use this external plugin, it is recommended to 
consult the external plugin's documentation.
`

// ExecOutputGetter is an interface that implements the exec output method.
type ExecOutputGetter interface {
	GetExecOutput(req []byte, path string) ([]byte, error)
}

type execOutputGetter struct{}

func (e *execOutputGetter) GetExecOutput(request []byte, path string) ([]byte, error) {
	cmd := exec.Command(path) //nolint:gosec
	cmd.Stdin = bytes.NewBuffer(request)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("error getting output for cmd %q: %w", cmd, err)
	}

	return out, nil
}

var currentDirGetter OsWdGetter = &osWdGetter{}

// OsWdGetter is an interface that implements the get current directory method.
type OsWdGetter interface {
	GetCurrentDir() (string, error)
}

type osWdGetter struct{}

func (o *osWdGetter) GetCurrentDir() (string, error) {
	currentDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("error getting current directory: %w", err)
	}

	return currentDir, nil
}

func makePluginRequest(req external.PluginRequest, path string) (*external.PluginResponse, error) {
	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("error marshalling plugin request: %w", err)
	}

	out, err := outputGetter.GetExecOutput(reqBytes, path)
	if err != nil {
		return nil, fmt.Errorf("error executing plugin request: %w", err)
	}

	res := external.PluginResponse{}
	if err = json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("error unmarshalling plugin response: %w", err)
	}

	// Error if the plugin failed.
	if res.Error {
		return nil, fmt.Errorf("%s", strings.Join(res.ErrorMsgs, "\n"))
	}

	return &res, nil
}

// getUniverseMap is a helper function that is used to read the current directory to build
// the universe map.
// It will return a map[string]string where the keys are relative paths to files in the directory
// and values are the contents, or an error if an issue occurred while reading one of the files.
func getUniverseMap(fs machinery.Filesystem) (map[string]string, error) {
	universe := map[string]string{}

	err := afero.Walk(fs.FS, ".", func(path string, info iofs.FileInfo, err error) error {
		if err != nil {
			return fmt.Errorf("error walking path %q: %w", path, err)
		}

		if info.IsDir() {
			return nil
		}

		file, err := fs.FS.Open(path)
		if err != nil {
			return fmt.Errorf("error opening file %q: %w", path, err)
		}

		defer func() {
			if err = file.Close(); err != nil {
				return
			}
		}()

		content, err := io.ReadAll(file)
		if err != nil {
			return fmt.Errorf("error reading file %q: %w", path, err)
		}

		universe[path] = string(content)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("error walking the directory: %w", err)
	}

	return universe, nil
}

// projectFileHeader returns the comment lines at the top of a PROJECT file, which the store
// writes before the configuration.
func projectFileHeader(project string) string {
	var header strings.Builder
	for line := range strings.Lines(project) {
		if !strings.HasPrefix(line, "#") {
			break
		}
		header.WriteString(line)
	}
	return header.String()
}

func handlePluginResponse(fs machinery.Filesystem, req external.PluginRequest, path string, cfg config.Config) error {
	var err error

	req.Universe, err = getUniverseMap(fs)
	if err != nil {
		return fmt.Errorf("error getting universe map: %w", err)
	}

	// Marshal config to include in the request if config is provided
	if cfg != nil {
		var configData []byte
		configData, err = cfg.MarshalYAML()
		if err != nil {
			return fmt.Errorf("error marshaling config: %w", err)
		}

		var configMap map[string]any
		if err = yaml.Unmarshal(configData, &configMap); err != nil {
			return fmt.Errorf("error unmarshaling config to map: %w", err)
		}

		req.Config = configMap
		// Send the PROJECT file as it will be saved, so it matches the config.
		if project, ok := req.Universe[yamlstore.DefaultPath]; ok {
			req.Universe[yamlstore.DefaultPath] = projectFileHeader(project) + string(configData)
		}
	}

	res, err := makePluginRequest(req, path)
	if err != nil {
		return fmt.Errorf("error making request to external plugin: %w", err)
	}

	currentDir, err := currentDirGetter.GetCurrentDir()
	if err != nil {
		return fmt.Errorf("error getting current directory: %w", err)
	}

	for filename, data := range res.Universe {
		file := filepath.Join(currentDir, filename)
		dir := filepath.Dir(file)

		// create the directory if it does not exist
		if err = fs.FS.MkdirAll(dir, machinery.DefaultDirectoryPermission); err != nil {
			return fmt.Errorf("error creating the directory: %w", err)
		}

		f, createErr := fs.FS.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, machinery.DefaultFilePermission)
		if createErr != nil {
			return fmt.Errorf("error creating file %q: %w", file, createErr)
		}

		if _, err = f.Write([]byte(data)); err != nil {
			_ = f.Close()
			return fmt.Errorf("error writing file %q: %w", file, err)
		}
		if err = f.Close(); err != nil {
			return fmt.Errorf("error closing file %q: %w", file, err)
		}
	}

	return nil
}

// getExternalPluginFlags is a helper function that is used to get a list of flags from an external plugin.
// It will return []Flag if successful or an error if there is an issue attempting to get the list of flags.
func getExternalPluginFlags(req external.PluginRequest, path string) ([]external.Flag, error) {
	req.Universe = map[string]string{}

	res, err := makePluginRequest(req, path)
	if err != nil {
		return nil, fmt.Errorf("error making request to external plugin: %w", err)
	}

	return res.Flags, nil
}

// isBooleanFlag is a helper function to determine if an argument flag is a boolean flag:
// it is the last argument, or the next argument is another flag. The help shorthand is
// the only short flag the commands have, so any other argument is read as a value.
func isBooleanFlag(argIndex int, args []string) bool {
	if argIndex+1 >= len(args) {
		return true
	}
	next := args[argIndex+1]
	return strings.HasPrefix(next, "--") || next == helpShorthand
}

// bindAllFlags will bind all flags passed into the subcommand by a user.
// Flags rejected by argFilters are skipped. They are checked by name instead
// of being removed from args first, because removing "--group" would leave
// its value behind and make the flag before it look like a string flag.
// Binding stops at a bare "--": what follows it are positional arguments.
func bindAllFlags(fs *pflag.FlagSet, args []string, argFilters []argFilterFunc) {
	defaultFlagDescription := "Kubebuilder could not validate this flag with the external plugin. " +
		"Consult the external plugin documentation for more information."

	// Bind all flags passed in
	for i := range args {
		if args[i] == flagTerminator {
			break
		}
		if !strings.HasPrefix(args[i], "--") {
			continue
		}

		// A flag passed as --name=value carries its value in the same arg.
		flag, _, hasValue := strings.Cut(strings.Replace(args[i], "--", "", 1), "=")
		if fs.Lookup(flag) != nil || len(filterArgs([]string{flag}, argFilters)) == 0 {
			continue
		}

		// Check if the flag is a boolean flag
		if !hasValue && isBooleanFlag(i, args) {
			_ = fs.Bool(flag, false, defaultFlagDescription)
		} else {
			_ = fs.String(flag, "", defaultFlagDescription)
		}
		_ = fs.SetAnnotation(flag, flagmetadata.ExternalPluginFallback, []string{"true"})
	}
}

// bindSpecificFlags binds flags that are specified by an external plugin as allowed.
func bindSpecificFlags(fs *pflag.FlagSet, flags []external.Flag) {
	// Only bind flags returned by the external plugin
	for _, flag := range flags {
		// pflag panics when a flag is defined twice, so when a plugin lists a flag more than once, the first entry wins.
		if fs.Lookup(flag.Name) != nil {
			continue
		}
		switch flag.Type {
		case flagTypeBool:
			defaultValue, _ := strconv.ParseBool(flag.Default)
			_ = fs.Bool(flag.Name, defaultValue, flag.Usage)
		case "int":
			defaultValue, _ := strconv.Atoi(flag.Default)
			_ = fs.Int(flag.Name, defaultValue, flag.Usage)
		case flagTypeFloat:
			defaultValue, _ := strconv.ParseFloat(flag.Default, 64)
			_ = fs.Float64(flag.Name, defaultValue, flag.Usage)
		default:
			_ = fs.String(flag.Name, flag.Default, flag.Usage)
		}
	}
}

func filterFlags(flags []external.Flag, externalFlagFilters []externalFlagFilterFunc) []external.Flag {
	var filteredFlags []external.Flag
	for _, flag := range flags {
		ok := true
		for _, filter := range externalFlagFilters {
			if !filter(flag) {
				ok = false
				break
			}
		}
		if ok {
			filteredFlags = append(filteredFlags, flag)
		}
	}
	return filteredFlags
}

func filterArgs(args []string, argFilters []argFilterFunc) []string {
	var filteredArgs []string
	for _, arg := range args {
		ok := true
		for _, filter := range argFilters {
			if !filter(arg) {
				ok = false
				break
			}
		}
		if ok {
			filteredArgs = append(filteredArgs, arg)
		}
	}
	return filteredArgs
}

type (
	externalFlagFilterFunc func(flag external.Flag) bool
	argFilterFunc          func(arg string) bool
)

var (
	// see gvkArgFilter
	gvkFlagFilter = func(flag external.Flag) bool {
		return gvkArgFilter(flag.Name)
	}
	// gvkFlagFilter filters out any flag named "group", "version", "kind" as
	// they are already bound by kubebuilder
	gvkArgFilter = func(arg string) bool {
		arg = strings.Replace(arg, "--", "", 1)
		return !slices.Contains([]string{
			flagNameGroup, flagNameVersion, flagNameKind,
		}, arg)
	}

	// see helpArgFilter
	helpFlagFilter = func(flag external.Flag) bool {
		return helpArgFilter(flag.Name)
	}
	// helpArgFilter filters out any flag named "help" as its already bound
	helpArgFilter = func(arg string) bool {
		arg = strings.Replace(arg, "--", "", 1)
		return arg != flagNameHelp
	}
)

func bindExternalPluginFlags(fs *pflag.FlagSet, subcommand string, path string, args []string) {
	req := external.PluginRequest{
		APIVersion: defaultAPIVersion,
		Command:    "flags",
		Args:       []string{"--" + subcommand},
	}

	// Get a list of flags for the init subcommand of the external plugin
	// If it returns an error, parse all flags passed by the user and let
	// the external plugin return an unknown flag error.
	flags, err := getExternalPluginFlags(req, path)

	// Filter Flags based on a set of filters that we do not want.
	// can be used to filter out non-overridable flags or other
	// criteria by creating your own filterFlagFunc
	if err != nil {
		bindAllFlags(fs, args, []argFilterFunc{
			gvkArgFilter,
			helpArgFilter,
		})
	} else {
		bindSpecificFlags(fs, filterFlags(flags, []externalFlagFilterFunc{
			gvkFlagFilter,
			helpFlagFilter,
		}))
	}
}

// setExternalPluginMetadata is a helper function that sets the subcommand
// metadata that is used when the help text is shown for a subcommand.
// It will attempt to get the Metadata from the external plugin. If the
// external plugin returns no Metadata or an error, a default will be used.
func setExternalPluginMetadata(subcommand, path string, subcmdMeta *plugin.SubcommandMetadata) {
	fileName := filepath.Base(path)
	subcmdMeta.Description = fmt.Sprintf(defaultMetadataTemplate, fileName[:len(fileName)-len(filepath.Ext(fileName))])

	res, _ := getExternalPluginMetadata(subcommand, path)

	if res != nil {
		if res.Description != "" {
			subcmdMeta.Description = res.Description
		}

		if res.Examples != "" {
			subcmdMeta.Examples = res.Examples
		}
	}
}

// fetchExternalPluginMetadata performs the actual request to the
// external plugin to get the metadata. It returns the metadata
// or an error if an error occurs during the fetch process.
func getExternalPluginMetadata(subcommand, path string) (*plugin.SubcommandMetadata, error) {
	req := external.PluginRequest{
		APIVersion: defaultAPIVersion,
		Command:    "metadata",
		Args:       []string{"--" + subcommand},
		Universe:   map[string]string{},
	}

	res, err := makePluginRequest(req, path)
	if err != nil {
		return nil, fmt.Errorf("error making request to external plugin: %w", err)
	}

	return &res.Metadata, nil
}
