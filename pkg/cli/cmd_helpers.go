/*
Copyright 2020 The Kubernetes Authors.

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

package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/internal/flagmetadata"
	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/config/store"
	yamlstore "sigs.k8s.io/kubebuilder/v4/pkg/config/store/yaml"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/external"
)

// noResolvedPluginError is returned by subcommands that require a plugin when none was resolved.
type noResolvedPluginError struct{}

// Error implements error interface.
func (e noResolvedPluginError) Error() string {
	return "no resolved plugin, please verify the project version and plugins specified in flags or configuration file"
}

// noAvailablePluginError is returned by subcommands that require a plugin when none of their specific type was found.
type noAvailablePluginError struct {
	subcommand string
}

// Error implements error interface.
func (e noAvailablePluginError) Error() string {
	return fmt.Sprintf("resolved plugins do not provide any %s subcommand", e.subcommand)
}

// cmdErr updates a cobra command to output error information when executed
// or used with the help flag. A flag error, such as a flag with no value, returns
// the same error, so it does not hide the error that stops the command.
func cmdErr(cmd *cobra.Command, err error) {
	cmd.Long = fmt.Sprintf("%s\nNote: %v", cmd.Long, err)
	cmd.RunE = errCmdFunc(err)
	cmd.SetFlagErrorFunc(func(c *cobra.Command, _ error) error {
		// A flag with a type conflict can miss its value, as in --help --make. The command cannot
		// run anyway, so show the help the user asked for.
		if help, _ := c.Flags().GetBool("help"); help && hasConflictValue(c.Flags()) {
			return pflag.ErrHelp
		}
		return err
	})
}

// errCmdFunc returns a cobra RunE function that returns the provided error
func errCmdFunc(err error) func(*cobra.Command, []string) error {
	return func(*cobra.Command, []string) error {
		return err
	}
}

// keySubcommandTuple pairs a plugin key with its subcommand.
// key is the plugin's own key, configKey is the bundle key (if wrapped in a bundle).
type keySubcommandTuple struct {
	key        string
	configKey  string
	subcommand plugin.Subcommand

	// skip marks subcommands that should be skipped after a plugin.ExitError.
	skip bool
}

type pluginChainSetter interface {
	SetPluginChain([]string)
}

// filterSubcommands returns plugin keys and subcommands from resolved plugins.
func (c *CLI) filterSubcommands(
	filter func(plugin.Plugin) bool,
	extract func(plugin.Plugin) plugin.Subcommand,
) []keySubcommandTuple {
	tuples := make([]keySubcommandTuple, 0, len(c.resolvedPlugins))
	for _, p := range c.resolvedPlugins {
		tuples = append(tuples, collectSubcommands(p, plugin.KeyFor(p), filter, extract)...)
	}
	return tuples
}

func collectSubcommands(
	p plugin.Plugin,
	configKey string,
	filter func(plugin.Plugin) bool,
	extract func(plugin.Plugin) plugin.Subcommand,
) []keySubcommandTuple {
	if bundle, isBundle := p.(plugin.Bundle); isBundle {
		collected := make([]keySubcommandTuple, 0, len(bundle.Plugins()))
		for _, nested := range bundle.Plugins() {
			collected = append(collected, collectSubcommands(nested, configKey, filter, extract)...)
		}
		return collected
	}

	if !filter(p) {
		return nil
	}

	return []keySubcommandTuple{{
		key:        plugin.KeyFor(p),
		configKey:  configKey,
		subcommand: extract(p),
	}}
}

// applySubcommandHooks runs the initialization hooks and wires pre-run, run, and post-run for the command.
// Used by init, create api, create webhook, and edit. When several plugins define the same flag,
// one flag is shown and its value is synced to all plugins after parse.
func (c *CLI) applySubcommandHooks(
	cmd *cobra.Command,
	subcommands []keySubcommandTuple,
	errorMessage string,
	createConfig bool,
) {
	commandPluginChain := make([]string, len(subcommands))
	for i, tuple := range subcommands {
		commandPluginChain[i] = tuple.key
	}
	for _, tuple := range subcommands {
		if setter, ok := tuple.subcommand.(pluginChainSetter); ok {
			setter.SetPluginChain(commandPluginChain)
		}
	}

	// In case we create a new project configuration we need to compute the plugin chain.
	pluginChain := make([]string, 0, len(c.resolvedPlugins))
	if createConfig {
		// We extract the plugin keys again instead of using the ones obtained when filtering subcommands
		// as these plugins are unbundled but we want to keep bundle names in the plugin chain.
		for _, p := range c.resolvedPlugins {
			pluginChain = append(pluginChain, plugin.KeyFor(p))
		}
	}

	showPluginPrefix := c.shouldShowPluginPrefix(c.args)
	result, err := initializationHooks(cmd, subcommands, c.metadata(), showPluginPrefix)
	if err != nil {
		cmdErr(cmd, err)
		return
	}

	factory := executionHooksFactory{
		fs:             c.fs,
		store:          yamlstore.New(c.fs),
		subcommands:    subcommands,
		errorMessage:   errorMessage,
		projectVersion: c.projectVersion,
		pluginChain:    pluginChain,
		cliVersion:     c.cliVersion,
		duplicateFlags: result.duplicateFlags,
	}
	cmd.PreRunE = factory.preRunEFunc(result.options, createConfig)
	cmd.RunE = factory.runEFunc()
	cmd.PostRunE = factory.postRunEFunc()
}

// appendPluginTable appends a filtered plugin table to the command's Long description.
// For subcommands, it excludes the default scaffold and its component plugins.
func (c *CLI) appendPluginTable(cmd *cobra.Command, filter func(plugin.Plugin) bool, title string) {
	pluginTable := c.getPluginTableFilteredForSubcommand(filter)
	cmd.Long = fmt.Sprintf("%s\n%s:\n\n%s\n", cmd.Long, title, pluginTable)
}

// shouldShowPluginPrefix returns true if the plugin prefix should be shown in help output.
// The prefix is shown if the user explicitly requested it via the --plugins flag, or if
// any of the resolved plugins is an external plugin.
func (c *CLI) shouldShowPluginPrefix(args []string) bool {
	if slices.ContainsFunc(args, isPluginsFlag) {
		return true
	}
	return slices.ContainsFunc(c.resolvedPlugins, func(p plugin.Plugin) bool {
		_, isExternal := p.(external.Plugin)
		return isExternal
	})
}

// initHooksResult holds the result of initializationHooks: the resource options and
// the duplicate flags to sync after parse.
type initHooksResult struct {
	options        *resourceOptions
	duplicateFlags map[string][]*pflag.Flag
}

// mergeFlagSetInto merges flags from src into dest using AddFlagSet. If a flag name already exists,
// the flag is not added again; it is stored in duplicateFlags for later sync and the existing
// Usage is extended. Returns an error for the first flag name used with a different value type;
// the flags after it are still merged, and the conflicting flag then takes any value, so that
// --help still shows the help.
// A fallback flag of an external plugin is dropped when another plugin declared the flag
// in dest. A flag declared after a fallback flag gets no such precedence, so callers merge
// the fallback flag sets last.
func mergeFlagSetInto(
	dest *pflag.FlagSet,
	src *pflag.FlagSet,
	duplicateFlags map[string][]*pflag.Flag,
	pluginKey string,
	firstPluginByFlag map[string]string,
	showPluginPrefix bool,
) error {
	destNames := make(map[string]struct{})
	dest.VisitAll(func(f *pflag.Flag) {
		destNames[f.Name] = struct{}{}
	})
	dest.AddFlagSet(src)

	var err error
	src.VisitAll(func(flag *pflag.Flag) {
		existing := dest.Lookup(flag.Name)
		if _, wasInDest := destNames[flag.Name]; !wasInDest {
			firstPluginByFlag[flag.Name] = pluginKey
			if showPluginPrefix {
				existing.Usage = "For plugin (" + pluginKey + "): " + strings.TrimSpace(flag.Usage)
			} else {
				existing.Usage = strings.TrimSpace(flag.Usage)
			}
			return
		}
		// An external plugin without a flags command binds the flags it is given with a
		// guessed type, only so that they can be parsed. A flag another plugin declares
		// under the same name wins: the command keeps its type, default, usage and shorthand.
		if isFallbackFlag(flag) && !isFallbackFlag(existing) {
			return
		}
		if existing.Value.Type() != flag.Value.Type() {
			// Keep the first conflict, and go on, so that the flags after it still get
			// the plugin in their usage.
			if err == nil {
				firstKey := firstPluginByFlag[flag.Name]
				err = fmt.Errorf(
					"plugins %q and %q use the same flag name %q but expect different value types: one %s, other %s",
					firstKey, pluginKey, flag.Name, existing.Value.Type(), flag.Value.Type(),
				)
			}
			// The command fails with the conflict whatever the value is. Take any value, so that
			// a value only the other type takes, as in --make=custom, does not stop --help.
			if _, ok := existing.Value.(conflictValue); !ok {
				keepStringDefault(existing)
				existing.Value = conflictValue{Value: existing.Value, flags: dest, flag: existing}
			}
			return
		}
		duplicateFlags[flag.Name] = append(duplicateFlags[flag.Name], flag)

		if !showPluginPrefix && len(duplicateFlags[flag.Name]) == 1 {
			// This is the first time we realize the flag is duplicated. We must rewrite the
			// first plugin's usage to include its prefix for disambiguation.
			firstKey := firstPluginByFlag[flag.Name]
			if firstKey != "" {
				existing.Usage = "For plugin (" + firstKey + "): " + existing.Usage
			}
		}

		existing.Usage += " AND for plugin (" + pluginKey + "): " + strings.TrimSpace(flag.Usage)
	})
	return err
}

// conflictValue is the value of a flag that 2 plugins declare with different value types.
// It keeps the type and the default of the first declaration and takes any value.
type conflictValue struct {
	pflag.Value
	flags *pflag.FlagSet
	// flag is the flag that holds this value.
	flag *pflag.Flag
}

// Set implements pflag.Value and takes any value. A flag that needs a value reads the next arg,
// so in --make --help the value is --help: it then asks for the help, as the user meant. pflag
// gives the same value for --make=--help, so that one asks for the help too.
func (c conflictValue) Set(value string) error {
	help := c.flags.Lookup("help")
	if help == c.flag {
		// The flag is the help flag itself, so it keeps what it is given, as --help gives true.
		if err := c.Value.Set(value); err != nil {
			return fmt.Errorf("failed to set the help flag: %w", err)
		}
		return nil
	}
	// A flag that takes no value, as a boolean, never reads the next arg: its value was given
	// after an equals sign, as in --make=--help, so it is not a help request.
	if help == nil || c.flag.NoOptDefVal != "" {
		return nil
	}
	name, asked, hasValue := strings.Cut(value, "=")
	if name != "--"+help.Name && (help.Shorthand == "" || name != "-"+help.Shorthand) {
		return nil
	}
	if !hasValue {
		asked = help.NoOptDefVal
	}
	if err := help.Value.Set(asked); err != nil {
		return fmt.Errorf("failed to ask for the help: %w", err)
	}
	return nil
}

// IsBoolFlag keeps the [=true|false] hint of a boolean flag in the help.
func (c conflictValue) IsBoolFlag() bool {
	b, ok := c.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// keepStringDefault adds the default of a string flag to its usage when pflag would no longer
// show it: pflag hides a default such as "false" or "0" of a value that is not a string value.
func keepStringDefault(flag *pflag.Flag) {
	if flag.Value.Type() != "string" {
		return
	}
	switch flag.DefValue {
	case "false", "0", "<nil>":
		flag.Usage += fmt.Sprintf(" (default %q)", flag.DefValue)
	}
}

// hasConflictValue reports whether the set holds a flag that 2 plugins declare with different
// value types.
func hasConflictValue(fs *pflag.FlagSet) bool {
	found := false
	fs.VisitAll(func(flag *pflag.Flag) {
		if _, ok := flag.Value.(conflictValue); ok {
			found = true
		}
	})
	return found
}

// isFallbackFlag reports whether the flag was bound by an external plugin
// without knowing its type.
func isFallbackFlag(flag *pflag.Flag) bool {
	_, ok := flag.Annotations[flagmetadata.ExternalPluginFallback]
	return ok
}

// hasFallbackFlags reports whether the set holds a flag that an external plugin
// bound without knowing its type.
func hasFallbackFlags(flags *pflag.FlagSet) bool {
	found := false
	flags.VisitAll(func(flag *pflag.Flag) {
		found = found || isFallbackFlag(flag)
	})
	return found
}

// syncDuplicateFlags copies the parsed value and the Changed state of each flag to all
// duplicate flags from merge, so every plugin sees what the user passed.
// Call after the command has parsed flags (e.g. at the start of PreRunE).
func syncDuplicateFlags(flags *pflag.FlagSet, duplicateFlags map[string][]*pflag.Flag) {
	for name, duplicates := range duplicateFlags {
		parsed := flags.Lookup(name)
		if parsed == nil {
			continue
		}
		srcVal := parsed.Value.String()
		for _, duplicate := range duplicates {
			_ = duplicate.Value.Set(srcVal)
			duplicate.Changed = parsed.Changed
		}
	}
}

// initializationHooks runs update-metadata and bind-flags hooks. When multiple plugins bind the same
// flag, one flag is used and its value is synced to all after parse; usage text is aggregated.
// Returns an error if the same flag name is used with different value types (e.g. bool vs string).
func initializationHooks(
	cmd *cobra.Command,
	subcommands []keySubcommandTuple,
	meta plugin.CLIMetadata,
	showPluginPrefix bool,
) (*initHooksResult, error) {
	// Update metadata hook.
	subcmdMeta := plugin.SubcommandMetadata{
		Description: cmd.Long,
		Examples:    cmd.Example,
	}
	for _, tuple := range subcommands {
		if subcommand, updatesMetadata := tuple.subcommand.(plugin.UpdatesMetadata); updatesMetadata {
			subcommand.UpdateMetadata(meta, &subcmdMeta)
		}
	}
	cmd.Long = subcmdMeta.Description
	cmd.Example = subcmdMeta.Examples

	// Before binding specific plugin flags, bind common ones.
	requiresResource := false
	for _, tuple := range subcommands {
		if _, requiresResource = tuple.subcommand.(plugin.RequiresResource); requiresResource {
			break
		}
	}
	var options *resourceOptions
	if requiresResource {
		options = bindResourceFlags(cmd.Flags())
		if err := cmd.MarkFlagRequired("version"); err != nil {
			return nil, fmt.Errorf("failed to mark 'version' flag as required: %w", err)
		}
		if err := cmd.MarkFlagRequired("kind"); err != nil {
			return nil, fmt.Errorf("failed to mark 'kind' flag as required: %w", err)
		}
	}

	// Bind flags hook: each plugin binds to a temporary FlagSet, then we merge into the command so
	// duplicate names do not panic; values are synced after parse and help text is aggregated.
	duplicateFlags := make(map[string][]*pflag.Flag)
	firstPluginByFlag := make(map[string]string)

	type pluginFlagSet struct {
		key   string
		flags *pflag.FlagSet
	}
	// The fallback flag sets of external plugins are merged last, so a flag another plugin
	// declares is added to the command as it is, shorthand included: pflag cannot change a
	// flag once it is in the set.
	var declaredFlagSets, fallbackFlagSets []pluginFlagSet

	for _, tuple := range subcommands {
		if subcommand, hasFlags := tuple.subcommand.(plugin.HasFlags); hasFlags {
			tmpSet := pflag.NewFlagSet(cmd.Name(), pflag.ExitOnError)
			subcommand.BindFlags(tmpSet)
			flagSet := pluginFlagSet{key: tuple.key, flags: tmpSet}
			if hasFallbackFlags(tmpSet) {
				fallbackFlagSets = append(fallbackFlagSets, flagSet)
			} else if tmpSet.HasFlags() {
				declaredFlagSets = append(declaredFlagSets, flagSet)
			}
		}
	}

	// After a type conflict, the other flag sets are still merged, so the command can parse every
	// flag on the command line and report the conflict rather than an unknown flag.
	var mergeErr error
	for _, pfs := range slices.Concat(declaredFlagSets, fallbackFlagSets) {
		err := mergeFlagSetInto(cmd.Flags(), pfs.flags, duplicateFlags, pfs.key, firstPluginByFlag, showPluginPrefix)
		if err != nil && mergeErr == nil {
			mergeErr = err
		}
	}
	if mergeErr != nil {
		return nil, mergeErr
	}

	return &initHooksResult{options: options, duplicateFlags: duplicateFlags}, nil
}

type executionHooksFactory struct {
	// fs is the filesystem abstraction to scaffold files to.
	fs machinery.Filesystem
	// store is the backend used to load/save the project configuration.
	store store.Store
	// subcommands are the tuples representing the set of subcommands provided by the resolved plugins.
	subcommands []keySubcommandTuple
	// errorMessage is prepended to returned errors.
	errorMessage string
	// projectVersion is the project version that will be used to create new project configurations.
	// It is only used for initialization.
	projectVersion config.Version
	// pluginChain is the plugin chain configured for this project.
	pluginChain []string
	// cliVersion is the version of the CLI.
	cliVersion string
	// duplicateFlags maps flag names to the flags to sync from the parsed flag in PreRunE.
	duplicateFlags map[string][]*pflag.Flag
}

func (factory *executionHooksFactory) forEach(cb func(subcommand plugin.Subcommand) error, errorMessage string) error {
	for i, tuple := range factory.subcommands {
		if tuple.skip {
			continue
		}

		err := factory.withPluginChain(tuple, func() error {
			return cb(tuple.subcommand)
		})

		var exitError plugin.ExitError
		switch {
		case err == nil:
			// No error do nothing
		case errors.As(err, &exitError):
			// Exit errors imply that no further hooks of this subcommand should be called, so we flag it to be skipped
			factory.subcommands[i].skip = true
			fmt.Printf("skipping remaining hooks of %q: %s\n", tuple.key, exitError.Reason)
		default:
			// Any other error, wrap it
			return fmt.Errorf("%s: %s %q: %w", factory.errorMessage, errorMessage, tuple.key, err)
		}
	}

	return nil
}

func (factory *executionHooksFactory) withPluginChain(tuple keySubcommandTuple, cb func() error) (err error) {
	if tuple.configKey == "" {
		return cb()
	}

	cfg := factory.store.Config()
	if cfg == nil {
		return cb()
	}

	// Temporarily move configKey to the front so GetPluginKeyForConfig finds it first.
	// This ensures each bundled plugin saves config under the right key.
	original := append([]string(nil), cfg.GetPluginChain()...)
	newChain := moveKeyToFront(original, tuple.configKey)
	changed := !equalStringSlices(original, newChain)
	if changed {
		if setErr := cfg.SetPluginChain(newChain); setErr != nil {
			return fmt.Errorf("failed to set plugin chain for %q: %w", tuple.configKey, setErr)
		}
		defer func() {
			if resetErr := cfg.SetPluginChain(original); resetErr != nil && err == nil {
				err = fmt.Errorf("failed to reset plugin chain: %w", resetErr)
			}
		}()
	}

	return cb()
}

func moveKeyToFront(chain []string, key string) []string {
	if len(chain) == 0 {
		return []string{key}
	}

	if chain[0] == key {
		return chain
	}

	newChain := make([]string, 0, len(chain)+1)
	newChain = append(newChain, key)
	for _, existing := range chain {
		if existing == key {
			continue
		}
		newChain = append(newChain, existing)
	}
	return newChain
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// preRunEFunc returns a cobra RunE function that loads the configuration, creates the resource,
// refuses positional arguments, and executes inject config, inject resource, and pre-scaffold hooks.
func (factory *executionHooksFactory) preRunEFunc(
	options *resourceOptions,
	createConfig bool,
) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if len(factory.duplicateFlags) > 0 {
			syncDuplicateFlags(cmd.Flags(), factory.duplicateFlags)
		}
		if createConfig {
			// Check if a project configuration is already present.
			if err := factory.store.Load(); err == nil || !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: already initialized", factory.errorMessage)
			}

			// Initialize the project configuration.
			if err := factory.store.New(factory.projectVersion); err != nil {
				return fmt.Errorf("%s: error initializing project configuration: %w", factory.errorMessage, err)
			}
		} else {
			// Load the project configuration.
			if err := factory.store.Load(); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: failed to find configuration file, project must be initialized",
					factory.errorMessage)
			} else if err != nil {
				return fmt.Errorf("%s: failed to load configuration file: %w", factory.errorMessage, err)
			}

			// The command saves the configuration after scaffolding, and a save migrates every resource.
			// Refuse a configuration that cannot be saved before any plugin writes a file.
			if _, err := factory.store.Config().MarshalYAML(); err != nil {
				return fmt.Errorf("%s: the configuration file cannot be saved: %w", factory.errorMessage, err)
			}
		}

		cfg := factory.store.Config()

		// Set the CLI version if creating a new project configuration.
		if createConfig {
			_ = cfg.SetCliVersion(factory.cliVersion)
		}

		// Set the pluginChain field.
		if len(factory.pluginChain) != 0 {
			_ = cfg.SetPluginChain(factory.pluginChain)
		}

		// Create the resource if non-nil options provided
		var res *resource.Resource
		if options != nil {
			// TODO: offer a --domain flag so a fresh resource can set it directly.
			options.Domain = cfg.GetDomain()
			options.Domain = options.resolveDomain(cfg)
			if err := options.validate(); err != nil {
				return fmt.Errorf("%s: failed to create resource: %w", factory.errorMessage, err)
			}
			res = options.newResource()
		}

		// The command takes flags only. A positional argument is refused here and not through the
		// Args of the command, which cobra checks first, so a missing project is still reported first.
		// It runs after the resource flags are validated: a flag that took the next flag as its
		// value leaves that value behind as an argument, and the resource error names the cause.
		if err := cobra.NoArgs(cmd, args); err != nil {
			return fmt.Errorf("%s: %w: the command takes no positional arguments, "+
				"pass the value of a boolean flag as --name=value", factory.errorMessage, err)
		}

		// Inject config hook.
		if err := factory.forEach(func(subcommand plugin.Subcommand) error {
			if subcommand, requiresConfig := subcommand.(plugin.RequiresConfig); requiresConfig {
				return subcommand.InjectConfig(cfg)
			}
			return nil
		}, "unable to inject the configuration to"); err != nil {
			return err
		}

		if res != nil {
			// Inject resource hook.
			if err := factory.forEach(func(subcommand plugin.Subcommand) error {
				if subcommand, requiresResource := subcommand.(plugin.RequiresResource); requiresResource {
					return subcommand.InjectResource(res)
				}
				return nil
			}, "unable to inject the resource to"); err != nil {
				return err
			}

			if err := res.Validate(); err != nil {
				return fmt.Errorf("%s: created invalid resource: %w", factory.errorMessage, err)
			}
		}

		// Pre-scaffold hook.
		//nolint:revive
		if err := factory.forEach(func(subcommand plugin.Subcommand) error {
			if subcommand, hasPreScaffold := subcommand.(plugin.HasPreScaffold); hasPreScaffold {
				return subcommand.PreScaffold(factory.fs)
			}
			return nil
		}, "unable to run pre-scaffold tasks of"); err != nil {
			return err
		}

		return nil
	}
}

// runEFunc returns a cobra RunE function that executes the scaffold hook.
func (factory *executionHooksFactory) runEFunc() func(*cobra.Command, []string) error {
	return func(*cobra.Command, []string) error {
		// Scaffold hook.
		//nolint:revive
		if err := factory.forEach(func(subcommand plugin.Subcommand) error {
			return subcommand.Scaffold(factory.fs)
		}, "unable to scaffold with"); err != nil {
			return err
		}

		return nil
	}
}

// postRunEFunc returns a cobra RunE function that saves the configuration
// and executes the post-scaffold hook.
func (factory *executionHooksFactory) postRunEFunc() func(*cobra.Command, []string) error {
	return func(*cobra.Command, []string) error {
		if err := factory.store.Save(); err != nil {
			return fmt.Errorf("%s: failed to save configuration file: %w", factory.errorMessage, err)
		}

		// Post-scaffold hook.
		//nolint:revive
		if err := factory.forEach(func(subcommand plugin.Subcommand) error {
			if subcommand, hasPostScaffold := subcommand.(plugin.HasPostScaffold); hasPostScaffold {
				return subcommand.PostScaffold()
			}
			return nil
		}, "unable to run post-scaffold tasks of"); err != nil {
			return err
		}

		return nil
	}
}
