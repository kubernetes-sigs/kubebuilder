/*
Copyright 2025 The Kubernetes Authors.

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
	"bytes"
	"errors"
	"io"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/internal/flagmetadata"
	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/external"
)

var _ = Describe("cmd_helpers", func() {
	const (
		flagKey1      = "key1"
		flagKey2      = "key2"
		flagKey3      = "key3"
		flagValueTrue = "true"
		flagForce     = "--force"
		fallbackUsage = "could not validate this flag"
	)
	Context("error types", func() {
		It("noResolvedPluginError should return correct message", func() {
			err := noResolvedPluginError{}
			Expect(err.Error()).To(ContainSubstring("no resolved plugin"))
			Expect(err.Error()).To(ContainSubstring("verify the project version and plugins"))
		})

		It("noAvailablePluginError should return correct message with subcommand", func() {
			err := noAvailablePluginError{subcommand: kubebuilderSubcommandInit}
			Expect(err.Error()).To(ContainSubstring(kubebuilderSubcommandInit))
			Expect(err.Error()).To(ContainSubstring("do not provide any"))
		})
	})

	Context("cmdErr", func() {
		It("should update command with error information", func() {
			cmd := &cobra.Command{
				Long: "Original description",
				RunE: func(*cobra.Command, []string) error {
					return nil
				},
			}
			testError := errors.New("test error")

			cmdErr(cmd, testError)

			Expect(cmd.Long).To(ContainSubstring("Original description"))
			Expect(cmd.Long).To(ContainSubstring("test error"))
			Expect(cmd.RunE).NotTo(BeNil())

			err := cmd.RunE(cmd, []string{})
			Expect(err).To(Equal(testError))
		})

		It("should return the error when a flag cannot be parsed", func() {
			cmd := &cobra.Command{
				Use:  apiSubcommand,
				RunE: func(*cobra.Command, []string) error { return nil },
			}
			cmd.Flags().String("make", "", "make as a string")
			testError := errors.New("test error")

			cmdErr(cmd, testError)
			cmd.SetArgs([]string{"--make"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			Expect(cmd.Execute()).To(Equal(testError))
		})
	})

	Context("errCmdFunc", func() {
		It("should return a function that returns the provided error", func() {
			testError := errors.New("test error")
			runE := errCmdFunc(testError)

			err := runE(nil, nil)
			Expect(err).To(Equal(testError))
		})
	})

	Context("moveKeyToFront", func() {
		It("should handle empty chain", func() {
			result := moveKeyToFront([]string{}, flagKey1)
			Expect(result).To(Equal([]string{flagKey1}))
		})

		It("should not change chain when key is already at front", func() {
			chain := []string{flagKey1, flagKey2, flagKey3}
			result := moveKeyToFront(chain, flagKey1)
			Expect(result).To(Equal(chain))
		})

		It("should move key to front when it exists in chain", func() {
			chain := []string{flagKey1, flagKey2, flagKey3}
			result := moveKeyToFront(chain, flagKey2)
			Expect(result).To(Equal([]string{flagKey2, flagKey1, flagKey3}))
		})

		It("should move key to front from end of chain", func() {
			chain := []string{flagKey1, flagKey2, flagKey3}
			result := moveKeyToFront(chain, flagKey3)
			Expect(result).To(Equal([]string{flagKey3, flagKey1, flagKey2}))
		})

		It("should add key to front when not in chain", func() {
			chain := []string{flagKey1, flagKey2}
			result := moveKeyToFront(chain, flagKey3)
			Expect(result).To(Equal([]string{flagKey3, flagKey1, flagKey2}))
		})

		It("should remove duplicate when moving key to front", func() {
			chain := []string{flagKey1, flagKey2, flagKey2}
			result := moveKeyToFront(chain, flagKey2)
			Expect(result).To(Equal([]string{flagKey2, flagKey1}))
		})
	})

	Context("shouldShowPluginPrefix", func() {
		It("should return true if --plugins flag is used", func() {
			c := &CLI{resolvedPlugins: []plugin.Plugin{mockPlugin{}}}
			Expect(c.shouldShowPluginPrefix([]string{
				kubebuilderCommandName, kubebuilderSubcommandInit, "--plugins",
			})).To(BeTrue())
			Expect(c.shouldShowPluginPrefix([]string{
				kubebuilderCommandName, kubebuilderSubcommandInit, "--plugins=go/v4",
			})).To(BeTrue())
		})

		It("should return true if an external plugin is present", func() {
			c := &CLI{resolvedPlugins: []plugin.Plugin{mockPlugin{}, external.Plugin{}}}
			Expect(c.shouldShowPluginPrefix([]string{kubebuilderCommandName, kubebuilderSubcommandInit})).To(BeTrue())
		})

		It("should return false if neither --plugins flag nor external plugin is used", func() {
			c := &CLI{resolvedPlugins: []plugin.Plugin{mockPlugin{}}}
			Expect(c.shouldShowPluginPrefix([]string{
				kubebuilderCommandName, kubebuilderSubcommandInit, domainFlagArg, "my-test.example.com",
			})).To(BeFalse())
		})
	})

	Context("equalStringSlices", func() {
		It("should return true for equal slices", func() {
			a := []string{"a", "b", "c"}
			b := []string{"a", "b", "c"}
			Expect(equalStringSlices(a, b)).To(BeTrue())
		})

		It("should return true for empty slices", func() {
			Expect(equalStringSlices([]string{}, []string{})).To(BeTrue())
		})

		It("should return false for different lengths", func() {
			a := []string{"a", "b"}
			b := []string{"a", "b", "c"}
			Expect(equalStringSlices(a, b)).To(BeFalse())
		})

		It("should return false for different content", func() {
			a := []string{"a", "b", "c"}
			b := []string{"a", "x", "c"}
			Expect(equalStringSlices(a, b)).To(BeFalse())
		})

		It("should return false for different order", func() {
			a := []string{"a", "b", "c"}
			b := []string{"c", "b", "a"}
			Expect(equalStringSlices(a, b)).To(BeFalse())
		})

		It("should handle nil slices", func() {
			var a, b []string
			Expect(equalStringSlices(a, b)).To(BeTrue())
		})
	})

	Context("collectSubcommands", func() {
		var (
			testPlugin       *mockPluginWithSubcommand
			testSubcommand   *mockTestSubcommand
			testBundle       *mockPluginBundle
			testNestedPlugin *mockPluginWithSubcommand
		)

		BeforeEach(func() {
			testSubcommand = &mockTestSubcommand{}
			testPlugin = newMockPluginWithSubcommand(
				"test.plugin", []config.Version{{Number: 1}}, testSubcommand)
			testNestedPlugin = newMockPluginWithSubcommand(
				"nested.plugin", []config.Version{{Number: 1}}, &mockTestSubcommand{})
			testBundle = newMockPluginBundle(
				"test.bundle", []config.Version{{Number: 1}}, []plugin.Plugin{testNestedPlugin})
		})

		It("should return nil when filter returns false", func() {
			filter := func(plugin.Plugin) bool { return false }
			extract := func(plugin.Plugin) plugin.Subcommand { return testSubcommand }

			result := collectSubcommands(testPlugin, "config.key", filter, extract)
			Expect(result).To(BeNil())
		})

		It("should collect subcommand from single plugin", func() {
			filter := func(plugin.Plugin) bool { return true }
			extract := func(p plugin.Plugin) plugin.Subcommand {
				if mp, ok := p.(*mockPluginWithSubcommand); ok {
					return mp.subcommand
				}
				return nil
			}

			result := collectSubcommands(testPlugin, "config.key", filter, extract)
			Expect(result).To(HaveLen(1))
			Expect(result[0].key).To(Equal("test.plugin/v1"))
			Expect(result[0].configKey).To(Equal("config.key"))
			Expect(result[0].subcommand).To(Equal(testSubcommand))
		})

		It("should collect subcommands from bundle", func() {
			filter := func(plugin.Plugin) bool { return true }
			extract := func(p plugin.Plugin) plugin.Subcommand {
				if mp, ok := p.(*mockPluginWithSubcommand); ok {
					return mp.subcommand
				}
				return nil
			}

			result := collectSubcommands(testBundle, "bundle.key", filter, extract)
			Expect(result).To(HaveLen(1))
			Expect(result[0].key).To(Equal("nested.plugin/v1"))
			Expect(result[0].configKey).To(Equal("bundle.key"))
		})
	})

	Context("filterSubcommands", func() {
		var (
			cli            *CLI
			testPlugin1    *mockPluginWithSubcommand
			testPlugin2    *mockPluginWithSubcommand
			testSubcommand *mockTestSubcommand
		)

		BeforeEach(func() {
			testSubcommand = &mockTestSubcommand{}
			testPlugin1 = newMockPluginWithSubcommand("plugin1", []config.Version{{Number: 1}}, testSubcommand)
			testPlugin2 = newMockPluginWithSubcommand("plugin2", []config.Version{{Number: 1}}, testSubcommand)

			cli = &CLI{
				resolvedPlugins: []plugin.Plugin{testPlugin1, testPlugin2},
			}
		})

		It("should filter and extract subcommands from all plugins", func() {
			filter := func(p plugin.Plugin) bool {
				return p.Name() == "plugin1"
			}
			extract := func(p plugin.Plugin) plugin.Subcommand {
				if mp, ok := p.(*mockPluginWithSubcommand); ok {
					return mp.subcommand
				}
				return nil
			}

			result := cli.filterSubcommands(filter, extract)
			Expect(result).To(HaveLen(1))
			Expect(result[0].key).To(Equal("plugin1/v1"))
		})

		It("should return all subcommands when filter allows all", func() {
			filter := func(plugin.Plugin) bool { return true }
			extract := func(p plugin.Plugin) plugin.Subcommand {
				if mp, ok := p.(*mockPluginWithSubcommand); ok {
					return mp.subcommand
				}
				return nil
			}

			result := cli.filterSubcommands(filter, extract)
			Expect(result).To(HaveLen(2))
		})

		It("should return empty when filter rejects all", func() {
			filter := func(plugin.Plugin) bool { return false }
			extract := func(plugin.Plugin) plugin.Subcommand { return testSubcommand }

			result := cli.filterSubcommands(filter, extract)
			Expect(result).To(BeEmpty())
		})
	})

	Context("duplicate flag handling (mergeFlagSetInto, syncDuplicateFlags)", func() {
		It("should not panic when merging two FlagSets that define the same flag name (same type)", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			src := pflag.NewFlagSet("src", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var destBool bool
			var srcBool bool
			dest.BoolVar(&destBool, "force", false, "overwrite files (plugin A)")
			src.BoolVar(&srcBool, "force", false, "regenerate all files (plugin B)")

			err := mergeFlagSetInto(dest, src, duplicateFlags, "pluginB/v1", firstPluginByFlag, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(dest.Lookup("force")).NotTo(BeNil())
			Expect(duplicateFlags["force"]).To(HaveLen(1))
		})

		It("should aggregate help text as For plugin (key): desc AND for plugin (key): desc", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			src := pflag.NewFlagSet("src", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var a, b bool
			dest.BoolVar(&a, "force", false, "overwrite files (plugin A)")
			src.BoolVar(&b, "force", false, "regenerate all files (plugin B)")

			err := mergeFlagSetInto(dest, src, duplicateFlags, "pluginB/v1", firstPluginByFlag, true)
			Expect(err).NotTo(HaveOccurred())

			flag := dest.Lookup("force")
			Expect(flag).NotTo(BeNil())
			Expect(flag.Usage).To(ContainSubstring("overwrite files (plugin A)"))
			Expect(flag.Usage).To(ContainSubstring("AND for plugin (pluginB/v1):"))
			Expect(flag.Usage).To(ContainSubstring("regenerate all files (plugin B)"))
		})

		It("should prefix first plugin with For plugin (key): when both flags merged via mergeFlagSetInto", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			pluginA := pflag.NewFlagSet("a", pflag.ExitOnError)
			pluginB := pflag.NewFlagSet("b", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var a, b bool
			pluginA.BoolVar(&a, "force", false, "overwrite files (plugin A)")
			pluginB.BoolVar(&b, "force", false, "regenerate all files (plugin B)")

			Expect(mergeFlagSetInto(dest, pluginA, duplicateFlags, "pluginA/v1", firstPluginByFlag, true)).NotTo(HaveOccurred())
			Expect(mergeFlagSetInto(dest, pluginB, duplicateFlags, "pluginB/v1", firstPluginByFlag, true)).NotTo(HaveOccurred())

			flag := dest.Lookup("force")
			Expect(flag).NotTo(BeNil())
			Expect(flag.Usage).To(Equal(
				"For plugin (pluginA/v1): overwrite files (plugin A) AND for plugin (pluginB/v1): regenerate all files (plugin B)"))
		})

		It("should show full plugin keys in aggregated usage", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			goPlugin := pflag.NewFlagSet("go", pflag.ExitOnError)
			helmPlugin := pflag.NewFlagSet("helm", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var a, b bool
			goPlugin.BoolVar(&a, "force", false, "overwrite scaffolded files to apply changes (manual edits may be lost)")
			helmPlugin.BoolVar(&b, "force", false, "if true, regenerates all the files")

			Expect(mergeFlagSetInto(dest, goPlugin, duplicateFlags, "base.go.kubebuilder.io/v4", firstPluginByFlag, true)).
				NotTo(HaveOccurred())
			Expect(mergeFlagSetInto(dest, helmPlugin, duplicateFlags, "helm.kubebuilder.io/v2-alpha", firstPluginByFlag, true)).
				NotTo(HaveOccurred())

			flag := dest.Lookup("force")
			Expect(flag).NotTo(BeNil())
			expectedUsage := "For plugin (base.go.kubebuilder.io/v4): overwrite scaffolded files to apply changes " +
				"(manual edits may be lost) AND for plugin (helm.kubebuilder.io/v2-alpha): if true, regenerates all the files"
			Expect(flag.Usage).To(Equal(expectedUsage))
		})

		It("should not show For plugin prefix when showPluginPrefix is false for a single flag", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			goPlugin := pflag.NewFlagSet("go", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var a bool
			goPlugin.BoolVar(&a, "force", false, "overwrite scaffolded files to apply changes")

			Expect(mergeFlagSetInto(dest, goPlugin, duplicateFlags, "base.go.kubebuilder.io/v4", firstPluginByFlag, false)).
				NotTo(HaveOccurred())

			flag := dest.Lookup("force")
			Expect(flag).NotTo(BeNil())
			Expect(flag.Usage).To(Equal("overwrite scaffolded files to apply changes"))
		})

		It("should rewrite with For plugin prefixes when flags collide and showPluginPrefix is false", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			goPlugin := pflag.NewFlagSet("go", pflag.ExitOnError)
			helmPlugin := pflag.NewFlagSet("helm", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)

			var a, b bool
			goPlugin.BoolVar(&a, "force", false, "overwrite scaffolded files to apply changes (manual edits may be lost)")
			helmPlugin.BoolVar(&b, "force", false, "if true, regenerates all the files")

			Expect(mergeFlagSetInto(dest, goPlugin, duplicateFlags, "base.go.kubebuilder.io/v4", firstPluginByFlag, false)).
				NotTo(HaveOccurred())

			Expect(mergeFlagSetInto(dest, helmPlugin, duplicateFlags,
				"helm.kubebuilder.io/v2-alpha", firstPluginByFlag, false)).NotTo(HaveOccurred())

			flag := dest.Lookup("force")
			Expect(flag).NotTo(BeNil())
			expectedUsage := "For plugin (base.go.kubebuilder.io/v4): overwrite scaffolded files to apply changes " +
				"(manual edits may be lost) AND for plugin (helm.kubebuilder.io/v2-alpha): if true, regenerates all the files"
			Expect(flag.Usage).To(Equal(expectedUsage))
		})

		It("should return error when same flag name is bound with different value types", func() {
			dest := pflag.NewFlagSet("dest", pflag.ExitOnError)
			src := pflag.NewFlagSet("src", pflag.ExitOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)
			firstPluginByFlag["flag"] = "pluginA/v1" // dest already has this flag from a previous plugin

			var a bool
			var b string
			dest.BoolVar(&a, "flag", false, "bool usage (plugin A)")
			src.StringVar(&b, "flag", "", "string usage (plugin B)")

			err := mergeFlagSetInto(dest, src, duplicateFlags, "pluginB/v1", firstPluginByFlag, true)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("same flag name"))
			Expect(err.Error()).To(ContainSubstring("different value types"))
			Expect(err.Error()).To(ContainSubstring("flag"))
			Expect(err.Error()).To(ContainSubstring("bool"))
			Expect(err.Error()).To(ContainSubstring("string"))
			Expect(err.Error()).To(ContainSubstring("pluginA/v1"))
			Expect(err.Error()).To(ContainSubstring("pluginB/v1"))
		})

		const (
			firstPluginKey  = "first/v1"
			secondPluginKey = "second/v1"
		)

		It("should still name the plugin in the usage of a flag merged after a type conflict", func() {
			dest := pflag.NewFlagSet("dest", pflag.ContinueOnError)
			src := pflag.NewFlagSet("src", pflag.ContinueOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := map[string]string{"flag": "pluginA/v1"}

			var a bool
			var b, z string
			dest.BoolVar(&a, "flag", false, "bool usage (plugin A)")
			src.StringVar(&b, "flag", "", "string usage (plugin B)")
			src.StringVar(&z, "zeta", "", "zeta usage (plugin B)")

			err := mergeFlagSetInto(dest, src, duplicateFlags, "pluginB/v1", firstPluginByFlag, true)
			Expect(err).To(MatchError(ContainSubstring(`"flag"`)))

			zeta := dest.Lookup("zeta")
			Expect(zeta).NotTo(BeNil())
			Expect(zeta.Usage).To(Equal("For plugin (pluginB/v1): zeta usage (plugin B)"))
		})

		It("should report the first flag bound with different value types when there are more", func() {
			dest := pflag.NewFlagSet("dest", pflag.ContinueOnError)
			src := pflag.NewFlagSet("src", pflag.ContinueOnError)
			firstPluginByFlag := map[string]string{"alpha": firstPluginKey, "beta": firstPluginKey}
			dest.Bool("alpha", false, "alpha as a bool")
			dest.Bool("beta", false, "beta as a bool")
			src.String("alpha", "", "alpha as a string")
			src.String("beta", "", "beta as a string")

			err := mergeFlagSetInto(dest, src, make(map[string][]*pflag.Flag), secondPluginKey, firstPluginByFlag, true)
			Expect(err).To(MatchError(ContainSubstring(`"alpha"`)))
			Expect(err.Error()).NotTo(ContainSubstring(`"beta"`))
		})

		It("should take any value for a flag bound with different value types", func() {
			dest := pflag.NewFlagSet("dest", pflag.ContinueOnError)
			src := pflag.NewFlagSet("src", pflag.ContinueOnError)
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := map[string]string{"flag": firstPluginKey}

			var a bool
			var b string
			dest.BoolVar(&a, "flag", false, "bool usage (first)")
			src.StringVar(&b, "flag", "", "string usage (second)")

			Expect(mergeFlagSetInto(dest, src, duplicateFlags, secondPluginKey, firstPluginByFlag, true)).
				To(MatchError(ContainSubstring("different value types")))

			Expect(dest.Parse([]string{"--flag=custom"})).To(Succeed())
			Expect(dest.Lookup("flag").Value.Type()).To(Equal("bool"))
		})

		// conflictCommand returns a command whose flag make is declared by first and then by second
		// with another value type, as the CLI builds it.
		conflictCommand := func(first, second *pflag.FlagSet) *cobra.Command {
			cmd := &cobra.Command{Use: apiSubcommand, RunE: errCmdFunc(nil)}
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)
			Expect(mergeFlagSetInto(cmd.Flags(), first, duplicateFlags, firstPluginKey, firstPluginByFlag, true)).To(Succeed())
			err := mergeFlagSetInto(cmd.Flags(), second, duplicateFlags, secondPluginKey, firstPluginByFlag, true)
			Expect(err).To(MatchError(ContainSubstring("different value types")))
			cmdErr(cmd, err)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			return cmd
		}

		// makeFlags returns the 2 flag sets that declare make as a string, with the shorthand m when
		// shorthand is true, and as a bool, the string one first when stringFirst is true.
		makeFlags := func(stringFirst, shorthand bool) (*pflag.FlagSet, *pflag.FlagSet) {
			asString := pflag.NewFlagSet("string", pflag.ContinueOnError)
			if shorthand {
				asString.StringP("make", "m", "", "make as a string")
			} else {
				asString.String("make", "", "make as a string")
			}
			asBool := pflag.NewFlagSet("bool", pflag.ContinueOnError)
			asBool.Bool("make", true, "make as a bool")
			if stringFirst {
				return asString, asBool
			}
			return asBool, asString
		}

		DescribeTable("should show the help when a flag is bound with different value types",
			func(stringFirst, shorthand bool, args ...string) {
				cmd := conflictCommand(makeFlags(stringFirst, shorthand))
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetArgs(args)
				Expect(cmd.Execute()).To(Succeed())
				Expect(out.String()).To(And(ContainSubstring("Usage:"), ContainSubstring("--make")))
			},
			Entry("bool first, with no value", false, false, "--make", "--help"),
			Entry("string first, with no value", true, false, "--make", "--help"),
			Entry("string first, with the help shorthand", true, false, "--make", "-h"),
			Entry("string first, after the help flag", true, false, "--help", "--make"),
			Entry("string first, with the help flag set to true", true, false, "--make", "--help=true"),
			Entry("string first, with the help shorthand set to true", true, false, "--make", "-h=true"),
			Entry("bool first, with the help flag set to true", false, false, "--make", "--help=true"),
			Entry("with a shorthand, with the value attached", true, true, "-mcustom", "--help"),
			Entry("with a shorthand, with the value after an equals sign", true, true, "-m=custom", "--help"),
			Entry("with a shorthand, with the long name and a value", true, true, "--make=custom", "--help"),
			Entry("with a shorthand, with no value", true, true, "--make", "--help"),
			Entry("with a shorthand, with no value after the shorthand", true, true, "-m", "--help"),
			Entry("with a shorthand, with no value and the help shorthand", true, true, "--make", "-h"),
			Entry("with a shorthand, with only shorthands", true, true, "-m", "-h"),
			Entry("with a shorthand, after the help flag", true, true, "--help", "--make"),
			Entry("with a shorthand, with the shorthand after the help flag", true, true, "--help", "-m"),
		)

		DescribeTable("should still fail with the conflict when a flag is bound with different value types",
			func(stringFirst, shorthand bool, args ...string) {
				cmd := conflictCommand(makeFlags(stringFirst, shorthand))
				cmd.SetArgs(args)
				Expect(cmd.Execute()).To(MatchError(ContainSubstring("different value types")))
			},
			Entry("bool first, with a value only the string takes", false, false, "--make=custom"),
			Entry("string first, with no value", true, false, "--make"),
			Entry("with a shorthand, with the value attached", true, true, "-mcustom"),
			Entry("with a shorthand, with no value", true, true, "-m"),
			Entry("bool first, with the help flag as the value", false, false, "--make=--help"),
			Entry("bool first, with the help shorthand as the value", false, false, "--make=-h"),
			Entry("string first, with the help flag set to false", true, false, "--make", "--help=false"),
		)

		It("should keep another error than a type conflict when a flag fails to parse after --help", func() {
			cmd := &cobra.Command{Use: apiSubcommand, RunE: errCmdFunc(nil)}
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmdErr(cmd, errors.New("no plugin"))
			cmd.SetArgs([]string{"--help", "--unknown"})
			Expect(cmd.Execute()).To(MatchError("no plugin"))
		})

		It("should keep the [=true|false] hint of a boolean flag bound with different value types", func() {
			cmd := conflictCommand(makeFlags(false, false))
			Expect(cmd.Flags().FlagUsages()).To(ContainSubstring("--make[=true|false]"))
		})

		It("should not add a default for no value to a string flag bound with different value types", func() {
			cmd := conflictCommand(makeFlags(true, false))
			Expect(cmd.Flags().FlagUsages()).To(ContainSubstring("--make string "))
			Expect(cmd.Flags().FlagUsages()).NotTo(ContainSubstring("[="))
		})

		It("should show the help when the help flag is bound with different value types", func() {
			cmd := &cobra.Command{Use: apiSubcommand, RunE: errCmdFunc(nil)}
			asBool := pflag.NewFlagSet("bool", pflag.ContinueOnError)
			asBool.Bool("help", false, "help as a bool")
			asString := pflag.NewFlagSet("string", pflag.ContinueOnError)
			asString.String("help", "", "help as a string")
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)
			Expect(mergeFlagSetInto(cmd.Flags(), asBool, duplicateFlags, firstPluginKey, firstPluginByFlag, true)).
				To(Succeed())
			err := mergeFlagSetInto(cmd.Flags(), asString, duplicateFlags, secondPluginKey, firstPluginByFlag, true)
			Expect(err).To(MatchError(ContainSubstring("different value types")))
			cmdErr(cmd, err)
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"--help"})
			Expect(cmd.Execute()).To(Succeed())
			Expect(out.String()).To(ContainSubstring("Usage:"))
		})

		It("should keep the default of a string flag bound with different value types", func() {
			cmd := &cobra.Command{Use: apiSubcommand}
			asString := pflag.NewFlagSet("string", pflag.ContinueOnError)
			asString.String("make", "false", "make as a string")
			asBool := pflag.NewFlagSet("bool", pflag.ContinueOnError)
			asBool.Bool("make", true, "make as a bool")
			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)
			Expect(mergeFlagSetInto(cmd.Flags(), asString, duplicateFlags, firstPluginKey, firstPluginByFlag, true)).
				To(Succeed())
			Expect(mergeFlagSetInto(cmd.Flags(), asBool, duplicateFlags, secondPluginKey, firstPluginByFlag, true)).
				To(MatchError(ContainSubstring("different value types")))
			Expect(cmd.Flags().FlagUsages()).To(ContainSubstring(`make as a string (default "false")`))
		})

		It("should sync parsed value to duplicate Values after syncDuplicateFlags", func() {
			flags := pflag.NewFlagSet("cmd", pflag.ExitOnError)
			var mainVal, dupVal bool
			flags.BoolVar(&mainVal, "force", false, "usage")
			tmpFS := pflag.NewFlagSet("", pflag.ExitOnError)
			tmpFS.BoolVar(&dupVal, "force", false, "")
			duplicateFlags := map[string][]*pflag.Flag{
				"force": {tmpFS.Lookup("force")},
			}

			Expect(flags.Parse([]string{flagForce, flagValueTrue})).NotTo(HaveOccurred())
			Expect(mainVal).To(BeTrue())
			Expect(dupVal).To(BeFalse())

			syncDuplicateFlags(flags, duplicateFlags)
			Expect(dupVal).To(BeTrue())
		})

		It("should give all plugins in the chain the same value for a shared flag (e.g. --force)", func() {
			cmdFlags := pflag.NewFlagSet("edit", pflag.ExitOnError)
			pluginA := pflag.NewFlagSet("pluginA", pflag.ExitOnError)
			pluginB := pflag.NewFlagSet("pluginB", pflag.ExitOnError)
			var forceA, forceB bool
			pluginA.BoolVar(&forceA, "force", false, "plugin A force")
			pluginB.BoolVar(&forceB, "force", false, "plugin B force")

			duplicateFlags := make(map[string][]*pflag.Flag)
			firstPluginByFlag := make(map[string]string)
			Expect(mergeFlagSetInto(cmdFlags, pluginA, duplicateFlags,
				"pluginA/v1", firstPluginByFlag, true)).NotTo(HaveOccurred())
			Expect(mergeFlagSetInto(cmdFlags, pluginB, duplicateFlags,
				"pluginB/v1", firstPluginByFlag, true)).NotTo(HaveOccurred())

			Expect(cmdFlags.Parse([]string{flagForce, flagValueTrue})).NotTo(HaveOccurred())
			syncDuplicateFlags(cmdFlags, duplicateFlags)
			Expect(forceA).To(BeTrue(), "plugin A must receive the value passed by the user")
			Expect(forceB).To(BeTrue(), "plugin B must receive the same value as the command")
		})

		It("should sync string flag value to duplicate Values", func() {
			flags := pflag.NewFlagSet("cmd", pflag.ExitOnError)
			var mainVal, dupVal string
			flags.StringVar(&mainVal, "name", "", "name usage")
			tmpFS := pflag.NewFlagSet("", pflag.ExitOnError)
			tmpFS.StringVar(&dupVal, "name", "", "")
			duplicateFlags := map[string][]*pflag.Flag{
				"name": {tmpFS.Lookup("name")},
			}

			Expect(flags.Parse([]string{"--name", "foo"})).NotTo(HaveOccurred())
			syncDuplicateFlags(flags, duplicateFlags)
			Expect(dupVal).To(Equal("foo"))
		})

		It("applies merge and sync for any subcommand (init, api, webhook, edit), not only edit", func() {
			cmd := &cobra.Command{Use: "api"}
			pluginA := &mockSubcommandWithForceFlag{}
			pluginB := &mockSubcommandWithForceFlag{}
			tuples := []keySubcommandTuple{
				{key: "pluginA.kubebuilder.io/v1", subcommand: pluginA},
				{key: "pluginB.kubebuilder.io/v1", subcommand: pluginB},
			}
			meta := plugin.CLIMetadata{}

			result, err := initializationHooks(cmd, tuples, meta, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.duplicateFlags["force"]).To(HaveLen(1), "second plugin's Value recorded as duplicate")

			Expect(cmd.ParseFlags([]string{flagForce, flagValueTrue})).NotTo(HaveOccurred())
			syncDuplicateFlags(cmd.Flags(), result.duplicateFlags)
			Expect(pluginA.Force).To(BeTrue(), "first plugin (flag on command) receives value")
			Expect(pluginB.Force).To(BeTrue(), "second plugin (duplicate) receives same value after sync")
		})
	})

	// An external plugin that does not answer the flags request binds the flags the user passed
	// with a guessed type, as fallback flags. A plugin that declares the same flag must win.
	Context("initializationHooks with a flag that one plugin declares and an external plugin guesses", func() {
		const (
			declaredKey   = "go.kubebuilder.io/v4"
			externalKey   = "external.example.com/v1"
			declaredUsage = "if true, run make generate after generating files"
		)

		var (
			makeValue bool
			// go/v4 keeps a pointer to the flags it declares and checks Changed on them.
			makeFlag *pflag.Flag
		)

		bindDeclared := func(fs *pflag.FlagSet) {
			fs.BoolVarP(&makeValue, "make", "m", true, declaredUsage)
			makeFlag = fs.Lookup("make")
		}
		bindFallbackBool := func(fs *pflag.FlagSet) { fs.Bool("make", false, fallbackUsage) }
		bindFallbackString := func(fs *pflag.FlagSet) { fs.String("make", "", fallbackUsage) }

		// runHooks runs the initialization hooks for a chain of both plugins, in the given order.
		runHooks := func(
			externalFirst bool, bindFallback func(*pflag.FlagSet),
		) (*cobra.Command, *initHooksResult) {
			GinkgoHelper()

			tuples := []keySubcommandTuple{
				{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: bindDeclared}},
				{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					bindFallback(fs)
					Expect(fs.SetAnnotation("make", flagmetadata.ExternalPluginFallback,
						[]string{flagValueTrue})).To(Succeed())
				}}},
			}
			if externalFirst {
				slices.Reverse(tuples)
			}

			cmd := &cobra.Command{Use: apiSubcommand}
			result, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
			Expect(err).NotTo(HaveOccurred())

			return cmd, result
		}

		DescribeTable("should keep the flag as the plugin declared it",
			func(externalFirst bool, bindFallback func(*pflag.FlagSet)) {
				cmd, _ := runHooks(externalFirst, bindFallback)

				flag := cmd.Flags().Lookup("make")
				Expect(flag.Value.Type()).To(Equal("bool"))
				Expect(flag.DefValue).To(Equal(flagValueTrue))
				Expect(flag.Usage).To(Equal("For plugin (" + declaredKey + "): " + declaredUsage))
				Expect(flag.Shorthand).To(Equal("m"))
			},
			Entry("declared first, guessed as a bool", false, bindFallbackBool),
			Entry("guessed as a bool first", true, bindFallbackBool),
			Entry("declared first, guessed as a string", false, bindFallbackString),
			Entry("guessed as a string first", true, bindFallbackString),
		)

		DescribeTable("should give the plugin that declared the flag what the user passed",
			func(externalFirst bool, bindFallback func(*pflag.FlagSet), arg string) {
				cmd, result := runHooks(externalFirst, bindFallback)

				Expect(cmd.ParseFlags([]string{arg})).To(Succeed())
				syncDuplicateFlags(cmd.Flags(), result.duplicateFlags)
				Expect(makeValue).To(BeFalse())
				Expect(makeFlag.Changed).To(BeTrue())
			},
			Entry("declared first, guessed as a bool, long name", false, bindFallbackBool, "--make=false"),
			Entry("declared first, guessed as a bool, shorthand", false, bindFallbackBool, "-m=false"),
			Entry("guessed as a bool first, long name", true, bindFallbackBool, "--make=false"),
			Entry("guessed as a bool first, shorthand", true, bindFallbackBool, "-m=false"),
			Entry("declared first, guessed as a string, long name", false, bindFallbackString, "--make=false"),
			Entry("declared first, guessed as a string, shorthand", false, bindFallbackString, "-m=false"),
			Entry("guessed as a string first, long name", true, bindFallbackString, "--make=false"),
			Entry("guessed as a string first, shorthand", true, bindFallbackString, "-m=false"),
		)

		It("should keep the usage of an external plugin for a flag no other plugin declares", func() {
			tuples := []keySubcommandTuple{
				{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: bindDeclared}},
				{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.String("image", "", fallbackUsage)
					Expect(fs.SetAnnotation("image", flagmetadata.ExternalPluginFallback,
						[]string{flagValueTrue})).To(Succeed())
				}}},
			}

			cmd := &cobra.Command{Use: apiSubcommand}
			_, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(cmd.Flags().Lookup("image").Usage).To(Equal("For plugin (" + externalKey + "): " + fallbackUsage))
		})

		It("should name both external plugins for a flag that both of them guess", func() {
			const otherExternalKey = "other.example.com/v1"
			bindGuessed := func(fs *pflag.FlagSet) {
				fs.String("image", "", fallbackUsage)
				Expect(fs.SetAnnotation("image", flagmetadata.ExternalPluginFallback,
					[]string{flagValueTrue})).To(Succeed())
			}
			tuples := []keySubcommandTuple{
				{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: bindGuessed}},
				{key: otherExternalKey, subcommand: &mockSubcommandWithFlags{bind: bindGuessed}},
			}

			cmd := &cobra.Command{Use: apiSubcommand}
			_, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(cmd.Flags().Lookup("image").Usage).To(Equal("For plugin (" + externalKey + "): " + fallbackUsage +
				" AND for plugin (" + otherExternalKey + "): " + fallbackUsage))
		})

		It("should tell every plugin that declares the flag that the user passed it", func() {
			var otherMakeFlag *pflag.Flag
			tuples := []keySubcommandTuple{
				{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: bindDeclared}},
				{key: "other.example.com/v1", subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.Bool("make", true, declaredUsage)
					otherMakeFlag = fs.Lookup("make")
				}}},
			}

			cmd := &cobra.Command{Use: apiSubcommand}
			result, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
			Expect(err).NotTo(HaveOccurred())

			Expect(cmd.ParseFlags([]string{"--make=false"})).To(Succeed())
			syncDuplicateFlags(cmd.Flags(), result.duplicateFlags)
			Expect(otherMakeFlag.Value.String()).To(Equal("false"))
			Expect(otherMakeFlag.Changed).To(BeTrue())
		})

		It("should still refuse two plugins that declare the flag with different types", func() {
			tuples := []keySubcommandTuple{
				{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.String("make", "", fallbackUsage)
					Expect(fs.SetAnnotation("make", flagmetadata.ExternalPluginFallback,
						[]string{flagValueTrue})).To(Succeed())
				}}},
				{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: bindDeclared}},
				{key: "string.example.com/v1", subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.String("make", "", "make as a string")
				}}},
			}

			_, err := initializationHooks(&cobra.Command{Use: apiSubcommand}, tuples, plugin.CLIMetadata{}, true)
			Expect(err).To(MatchError(ContainSubstring("different value types")))
		})

		It("should still bind the flags of an external plugin when two declared types conflict", func() {
			tuples := []keySubcommandTuple{
				{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.String("image", "", fallbackUsage)
					Expect(fs.SetAnnotation("image", flagmetadata.ExternalPluginFallback,
						[]string{flagValueTrue})).To(Succeed())
				}}},
				{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: bindDeclared}},
				{key: "string.example.com/v1", subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
					fs.String("make", "", "make as a string")
				}}},
			}

			cmd := &cobra.Command{Use: apiSubcommand}
			_, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
			Expect(err).To(MatchError(ContainSubstring("different value types")))
			Expect(cmd.ParseFlags([]string{"--image", "nginx"})).To(Succeed())
		})

		// go/v4 declares --spoke of create webhook as a string slice; the external plugin binds a
		// flag passed more than once a single time, with a guessed type.
		DescribeTable("should give a declared string slice every value of a repeated flag",
			func(externalFirst bool) {
				var spokes []string
				tuples := []keySubcommandTuple{
					{key: declaredKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
						fs.StringSliceVar(&spokes, "spoke", nil, "spoke versions of the conversion webhook")
					}}},
					{key: externalKey, subcommand: &mockSubcommandWithFlags{bind: func(fs *pflag.FlagSet) {
						fs.String("spoke", "", fallbackUsage)
						Expect(fs.SetAnnotation("spoke", flagmetadata.ExternalPluginFallback,
							[]string{flagValueTrue})).To(Succeed())
					}}},
				}
				if externalFirst {
					slices.Reverse(tuples)
				}

				cmd := &cobra.Command{Use: webhookSubcommand}
				result, err := initializationHooks(cmd, tuples, plugin.CLIMetadata{}, true)
				Expect(err).NotTo(HaveOccurred())
				Expect(cmd.Flags().Lookup("spoke").Value.Type()).To(Equal("stringSlice"))

				Expect(cmd.ParseFlags([]string{"--spoke", "v1", "--spoke", "v2"})).To(Succeed())
				syncDuplicateFlags(cmd.Flags(), result.duplicateFlags)
				Expect(spokes).To(Equal([]string{"v1", "v2"}))
			},
			Entry("declared first", false),
			Entry("guessed first", true),
		)
	})
})

type mockTestSubcommand struct{}

func (m *mockTestSubcommand) Scaffold(machinery.Filesystem) error {
	return nil
}

// mockSubcommandWithFlags implements Subcommand and HasFlags, and binds the flags a test gives it.
type mockSubcommandWithFlags struct {
	bind func(*pflag.FlagSet)
}

func (m *mockSubcommandWithFlags) Scaffold(machinery.Filesystem) error {
	return nil
}

func (m *mockSubcommandWithFlags) BindFlags(flags *pflag.FlagSet) {
	m.bind(flags)
}

// mockSubcommandWithForceFlag implements Subcommand and HasFlags for tests with a shared flag.
type mockSubcommandWithForceFlag struct {
	Force bool
}

func (m *mockSubcommandWithForceFlag) Scaffold(machinery.Filesystem) error {
	return nil
}

func (m *mockSubcommandWithForceFlag) BindFlags(flags *pflag.FlagSet) {
	flags.BoolVar(&m.Force, "force", false, "force usage")
}

type mockPluginWithSubcommand struct {
	name                     string
	supportedProjectVersions []config.Version
	subcommand               plugin.Subcommand
}

func newMockPluginWithSubcommand(
	name string,
	versions []config.Version,
	subcommand plugin.Subcommand,
) *mockPluginWithSubcommand {
	return &mockPluginWithSubcommand{
		name:                     name,
		supportedProjectVersions: versions,
		subcommand:               subcommand,
	}
}

func (m *mockPluginWithSubcommand) Name() string {
	return m.name
}

func (m *mockPluginWithSubcommand) Version() plugin.Version {
	return plugin.Version{Number: 1}
}

func (m *mockPluginWithSubcommand) SupportedProjectVersions() []config.Version {
	return m.supportedProjectVersions
}

type mockPluginBundle struct {
	name                     string
	supportedProjectVersions []config.Version
	plugins                  []plugin.Plugin
}

func newMockPluginBundle(name string, versions []config.Version, plugins []plugin.Plugin) *mockPluginBundle {
	return &mockPluginBundle{
		name:                     name,
		supportedProjectVersions: versions,
		plugins:                  plugins,
	}
}

func (m *mockPluginBundle) Name() string {
	return m.name
}

func (m *mockPluginBundle) Version() plugin.Version {
	return plugin.Version{Number: 1}
}

func (m *mockPluginBundle) SupportedProjectVersions() []config.Version {
	return m.supportedProjectVersions
}

func (m *mockPluginBundle) Plugins() []plugin.Plugin {
	return m.plugins
}
