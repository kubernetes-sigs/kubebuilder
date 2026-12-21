# Extending CLI features and plugins

Use Kubebuilder's Go packages to build a CLI with your own commands and
plugins. Start with the [complete CLI example](#cli-system) to scaffold
a project, an API and a webhook. Then use the snippets below to customize
your CLI. See also [projects that use Kubebuilder as a library](./library-examples.md).

## Creating custom plugins

To create a custom plugin, you need to implement
the [Kubebuilder Plugin interface][plugin-interface].

The `Name`, `Version` and `SupportedProjectVersions` methods identify your
plugin and the versions of the `PROJECT` file it supports.

### Example of a Custom Plugin

To add a language, [bundle](#bundle-plugin) your language plugin with
Kustomize. This example assumes you've implemented `mylanguagev1.Plugin`.
Use the imports shown in the [CLI example](#cli-system) and import your
own plugin as `mylanguagev1`.

```go
mylanguagev1Bundle, err := plugin.NewBundleWithOptions(
    plugin.WithName("mylanguage.example.com"),
    plugin.WithVersion(plugin.Version{Number: 1}),
    plugin.WithPlugins(kustomizecommonv2.Plugin{}, mylanguagev1.Plugin{}),
)
```

Kustomize generates the shared configuration under `config/`.
Your `mylanguagev1` plugin generates the language-specific files.

### Plugin subcommands

Implement the interfaces for the commands your plugin supports, such as
[`plugin.Init`][plugin-init]. Each method returns a [subcommand][plugin-sub-command]
that implements `Scaffold`. For `create api` and `create webhook`, the subcommand
also implements `InjectResource`.

A subcommand can implement [`plugin.UpdatesMetadata`][plugin-update-meta]
to customize the [Cobra][cobra] help text in [`SubcommandMetadata`][plugin-subc-metadata].

A plugin can support one or more commands.

- `init`: Initializes the project structure.
- `create api`: Scaffolds a new API and controller.
- `create webhook`: Scaffolds a new webhook.
- `edit`: Updates an existing project.

After checking `err`, add `mylanguagev1Bundle` to `cli.WithPlugins` in
`GetPluginsCLI`. Rebuild your CLI and select the bundle in an empty directory.

```sh
example-cli init --plugins=mylanguage.example.com/v1 --project-name=guestbook-operator
```

### Plugin keys

Plugins are identified by a key of the form `<name>/<version>`.
There are two ways to specify a plugin to run:

- Set `--plugins=<plugin key>` when running a command, for example `kubebuilder init --plugins=go/v4`.
- Use the `layout` list in the scaffolded [PROJECT configuration file][project-file-config].
  The CLI records the plugin keys during `init` and uses them by default on later commands.

Kubebuilder's default plugin key is `go.kubebuilder.io/v4`.

For a full implementation example, check out Kubebuilder's [base Go plugin][kb-go-plugin].

### Plugin naming

Plugin names must be DNS-1123 subdomains and should be fully qualified,
for example `go.kubebuilder.io`.
Using a domain you control avoids conflicts between plugins such as
`go.kubebuilder.io` and `go.example.com`.

### Plugin versioning

A plugin's `Version()` method returns a [`plugin.Version`][plugin-version-type]
with a nonnegative integer and a stability stage. Increment the version number
for incompatible changes. For a stable release, use a positive number and
omit the stage. Kubebuilder accepts `v0` but always treats it as unstable.

- `alpha`: should be used for plugins that are frequently changed and may break between uses.
- `beta`: should be used for plugins that may change in minor, backward-compatible ways.

### Boilerplates

Kubebuilder's built-in plugins use templates to generate files.
You can define your own templates with [Kubebuilder’s machinery library][machinery].
This library allows you to:

- Define file I/O behaviors.
- Add [markers][markers-scaffold] to the scaffolded files.
- Specify templates for your scaffolds.

#### Example: Boilerplate

The `go/v4` plugin generates `go.mod` from the following template.
`SetTemplateDefaults` sets the output path, template body and overwrite policy.
`RepositoryMixin` supplies the module path for `{{ .Repo }}`.

This template lives in Kubebuilder's `internal` package. To follow this
pattern in your own plugin, define a template in your package and embed
the mixins from `pkg/machinery` that your template needs.

```go
{{#include ./../../../../../pkg/plugins/golang/v4/scaffolds/internal/templates/gomod.go}}
```

By default, the [Go project scaffolder][go-init] writes the
[license header](../../reference/license-header.md) to `hack/boilerplate.go.txt`
in a separate step. It reads the file back and passes the header to
`machinery.WithBoilerplate` so Go files such as `cmd/main.go` can use it
during the same `init` command.

The `go.mod` template uses the module path from `machinery.WithConfig` and
the controller-runtime version supplied by the plugin. The following excerpt shows
the default license setup. `// ...` marks omitted code and templates.

```go
// Scaffold implements plugins.Scaffolder.
func (s *initScaffolder) Scaffold() error {
	log.Info("Writing scaffold for you to edit...")

	// Write the boilerplate before rendering templates that need it.
	scaffold := machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
	)
	bpFile := &hack.Boilerplate{License: s.license, Owner: s.owner}
	if err := scaffold.Execute(bpFile); err != nil {
		return err
	}

	// Make the header available to the remaining templates.
	boilerplate, err := afero.ReadFile(s.fs.FS, bpFile.Path)
	if err != nil {
		return err
	}
	scaffold = machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
		machinery.WithBoilerplate(string(boilerplate)),
	)

	// ...

	return scaffold.Execute(
		// ...
		&templates.GoMod{
			ControllerRuntimeVersion: ControllerRuntimeVersion,
		},
		// ...
	)
}
```

#### Example: Overwriting a File in a Plugin

To replace a file such as the `Makefile`, set the following option in
your template's `SetTemplateDefaults` method.

```go
f.IfExistsAction = machinery.OverwriteFile
```

This replaces the entire file, including any edits the user made to it.

## Customizing existing scaffolds

Use the [plugin utilities][plugin-utils] to modify generated files.

- **Insert content**: Add content at a specific location within a file.
- **Replace content**: Search for and replace specific sections of a file.
- **Append content**: Add content to the end of a file without removing or altering the existing content.

### Example

Import `sigs.k8s.io/kubebuilder/v4/pkg/plugin/util` as `pluginutil` to use `InsertCode`.

```go
if err := pluginutil.InsertCode(filename, target, code); err != nil {
	return err
}
```

`InsertCode` inserts `code` after the first occurrence of `target` and returns
an error if `target` is missing.

For more details, refer to the [Kubebuilder plugin utilities][kb-utils].

## Bundle plugin

Plugins can be bundled to compose more complex scaffolds.
All plugins in a [bundle][bundle-plugin-doc] must support at least one common
project version. Pass them to `plugin.WithPlugins` in the order they should run.

```go
myPluginBundle, err := plugin.NewBundleWithOptions(
    plugin.WithName("myplugin.example.com"),
    plugin.WithVersion(plugin.Version{Number: 1}),
    plugin.WithPlugins(pluginA.Plugin{}, pluginB.Plugin{}, pluginC.Plugin{}),
)
```

If all three plugins implement `init`, they run in this order.

1. `pluginA`
2. `pluginB`
3. `pluginC`

After checking `err`, register `myPluginBundle` with `cli.WithPlugins` and run the bundle.

```sh
example-cli init --plugins=myplugin.example.com/v1
```

## CLI system

The following program builds `example-cli` with Kubebuilder's [CLI package][cli].
It registers `go/v4` as the default for version 3 of the `PROJECT` file format
and makes the Deploy Image plugin available for `create api`.

Save the program as `main.go` in an empty directory. You need Go and `make`
to run the example. The plugins are compiled into `example-cli`.

```go
package main

import (
	"log"

	"github.com/spf13/cobra"

	"sigs.k8s.io/kubebuilder/v4/pkg/cli"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	kustomizecommonv2 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang"
	deployimagev1alpha1 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1"
	golangv4 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4"
)

var (
	commands = []*cobra.Command{
		// Add your commands here, for example myExampleCommand.NewCmd().
	}
	alphaCommands = []*cobra.Command{
		// Add your experimental commands here.
	}
)

// GetPluginsCLI configures the CLI and its plugins.
func GetPluginsCLI() *cli.CLI {
	// Combine Kustomize and Go under the go/v4 key.
	gov4Bundle, err := plugin.NewBundleWithOptions(plugin.WithName(golang.DefaultNameQualifier),
		plugin.WithVersion(plugin.Version{Number: 4}),
		plugin.WithPlugins(kustomizecommonv2.Plugin{}, golangv4.Plugin{}),
	)
	if err != nil {
		log.Fatal(err)
	}

	c, err := cli.New(
		// Add the name of your CLI binary
		cli.WithCommandName("example-cli"),

		// Show the version with "example-cli version" and record it in PROJECT.
		cli.WithVersion(versionString()),
		cli.WithCliVersion(versionString()),

		// Register the Go bundle and the optional Deploy Image plugin.
		cli.WithPlugins(
			gov4Bundle,
			&deployimagev1alpha1.Plugin{},
		),

		// Use go/v4 when the user runs example-cli init without --plugins.
		cli.WithDefaultPlugins(cfgv3.Version, gov4Bundle),

		// Default to PROJECT version 3 unless --project-version is set.
		cli.WithDefaultProjectVersion(cfgv3.Version),

		// Add your own commands to the CLI
		cli.WithExtraCommands(commands...),

		// Add your own alpha commands to the CLI
		cli.WithExtraAlphaCommands(alphaCommands...),

		// Enable shell completion
		cli.WithCompletion(),
	)
	if err != nil {
		log.Fatal(err)
	}

	return c
}

// versionString returns the CLI version
func versionString() string {
	return "v0.1.0"
}

func main() {
	if err := GetPluginsCLI().Run(); err != nil {
		log.Fatal(err)
	}
}
```

Build the CLI in the directory containing `main.go`. Run `init` in a separate
directory so the new project gets its own Go module.

```sh
go mod init example.com/example-cli
go get sigs.k8s.io/kubebuilder/v4@latest
go mod tidy
go build -o example-cli .
./example-cli version
mkdir demo
cd demo
../example-cli init --domain testproject.org --repo example.com/demo
```

The `version` command prints `v0.1.0`. In the `demo` directory, open `PROJECT`
to see this value in `cliVersion` and `go.kubebuilder.io/v4` in `layout`.

Use that layout to scaffold an API, a controller and a defaulting webhook.
Both commands use `--make=false` to skip automatic code generation.
Run `make generate` once after both commands to add the `DeepCopy` methods
the API types need to compile.

```sh
../example-cli create api --group example.com --version v1alpha1 --kind Guestbook \
  --resource --controller --make=false
../example-cli create webhook --group example.com --version v1alpha1 --kind Guestbook \
  --defaulting --make=false
make generate
```

Look for the generated files in `api/v1alpha1/guestbook_types.go`,
`internal/controller/guestbook_controller.go` and
`internal/webhook/v1alpha1/guestbook_webhook.go`.

### Inputs should be tracked in the PROJECT file

The CLI manages the [PROJECT file][project-file-config]. Record the settings
your plugin needs to reproduce its scaffold. Other tools can then check
compatibility and reuse those settings. For example,
[`kubebuilder alpha generate`][upgrade-assistant] uses the recorded inputs
to regenerate projects with supported plugins.

#### Example

In the same `demo` directory, select the [Deploy Image][deploy-image] plugin
with `--plugins` to generate a second API and its controller.

```sh
../example-cli create api --group example.com --version v1alpha1 --kind Memcached \
  --image=memcached:1.6.26-alpine3.19 \
  --image-container-command="memcached,--memory-limit=64,-o,modern,-v" \
  --image-container-port="11211" --run-as-user="1001" \
  --plugins="deploy-image/v1-alpha"
```

Compare `layout` and `plugins` in `PROJECT`. The default layout stays
`go.kubebuilder.io/v4`. Only Memcached has Deploy Image settings.

```yaml
plugins:
  deploy-image.go.kubebuilder.io/v1-alpha:
    resources:
    - domain: testproject.org
      group: example.com
      kind: Memcached
      options:
        containerCommand: memcached,--memory-limit=64,-o,modern,-v
        containerPort: "11211"
        image: memcached:1.6.26-alpine3.19
        runAsUser: "1001"
      version: v1alpha1
```

[go-init]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/pkg/plugins/golang/v4/scaffolds/init.go
[plugin-interface]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#Plugin
[plugin-init]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#Init
[machinery]: https://github.com/kubernetes-sigs/kubebuilder/tree/master/pkg/machinery
[plugin-subc-metadata]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#SubcommandMetadata
[plugin-version-type]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#Version
[bundle-plugin-doc]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#Bundle
[plugin-sub-command]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#Subcommand
[plugin-update-meta]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin#UpdatesMetadata
[plugin-utils]: https://pkg.go.dev/sigs.k8s.io/kubebuilder/v4/pkg/plugin/util
[markers-scaffold]: ./../../reference/markers/scaffold.md
[kb-utils]: https://github.com/kubernetes-sigs/kubebuilder/blob/book-v4/pkg/plugin/util/util.go
[project-file-config]: ./../../reference/project-config.md
[cli]: https://github.com/kubernetes-sigs/kubebuilder/tree/book-v4/pkg/cli
[kb-go-plugin]: https://github.com/kubernetes-sigs/kubebuilder/tree/book-v4/pkg/plugins/golang/v4
[cobra]: https://github.com/spf13/cobra
[deploy-image]: ./../available/deploy-image-plugin-v1-alpha.md
[upgrade-assistant]: ../../reference/commands/alpha_generate.md
