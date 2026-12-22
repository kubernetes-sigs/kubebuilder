# Creating external plugins for Kubebuilder

## Overview

An external plugin is an executable that Kubebuilder runs when you select
it with `--plugins`. You can write it in any language. Kubebuilder sends
a JSON request via `stdin` and reads the response from `stdout`.

To try it first, [build and run the sample Go plugin](#example-cli-commands).
It adds Prometheus manifests to a Go project.

## Why use external plugins?

Third-party maintainers can develop, test and release a plugin alongside
their own tool. Users install only the plugins they need. If you're building
an integration, coordinate with the tool's maintainers.

## How to Write an External Plugin

Read one request from `stdin`, use `command` to select a handler and write
one response to `stdout`. The [sample plugin][go-sample] routes requests in
`cmd/cmd.go`. Its `scaffolds/edit.go` handler reads the project name from
`config`, validates the namespace and updates the files in `universe`.

### PluginRequest

A [`PluginRequest`][code-plugin-external] contains the following fields.

- `apiVersion`: Version of the PluginRequest schema.
- `args`: Command-line arguments passed to the plugin, excluding `--plugins` and its value.
  For `flags` and `metadata` requests, Kubebuilder sends a single argument identifying
  the subcommand instead, such as `["--init"]` for `init` or `["--api"]` for `create api`.
- `command`: The subcommand being executed (e.g., `init`, `create api`, `create webhook`, `edit`).
- `universe`: Map of relative file paths to contents. For scaffolding requests,
  Kubebuilder reads files throughout the current directory, including files
  from earlier plugins. Forwarding this map can expose secrets and files
  under `.git`. For `flags` and `metadata` requests, the map is empty (`{}`).
- `pluginChain` (optional): Keys of the plugins in use. The order can differ from the execution order.
- `config` (optional): Current [project configuration](../../reference/project-config.md), including metadata, resources and plugin settings. During `init`, this field may be absent or already populated by an earlier plugin. Check for it before reading it.

Kubebuilder v4.10 added `pluginChain` and `config`. The requests below show
`universe` as `{}` and omit some fields for brevity.

The `init` and `edit` examples use Kubebuilder’s Go sample. It does not
implement `create api`, so that example uses [CAPNICo](./examples.md#community-plugins).

**Example `PluginRequest` for `init` with `go/v4,sampleexternalplugin/v1`**

```json
{
  "apiVersion": "v1alpha1",
  "args": ["--domain", "my.domain", "--repo", "github.com/example/my-project"],
  "command": "init",
  "universe": {},
  "pluginChain": ["sampleexternalplugin/v1", "go.kubebuilder.io/v4"]
}
```

**Example `PluginRequest` for `create api` with `go/v4,capnico-layout/v1`**

```json
{
  "apiVersion": "v1alpha1",
  "args": ["--group", "crew", "--version", "v1", "--kind", "Captain", "--resource=true", "--controller=true", "--make=false"],
  "command": "create api",
  "universe": {},
  "pluginChain": ["capnico-layout/v1", "go.kubebuilder.io/v4"],
  "config": {
    "domain": "my.domain",
    "repo": "github.com/example/my-project",
    "projectName": "my-project",
    "version": "3",
    "layout": ["capnico-layout/v1", "go.kubebuilder.io/v4"]
  }
}
```

**Example `PluginRequest` for `edit` with `sampleexternalplugin/v1`**

```json
{
  "apiVersion": "v1alpha1",
  "args": ["--prometheus-namespace", "monitoring"],
  "command": "edit",
  "universe": {},
  "config": {
    "projectName": "my-project"
  }
}
```

### PluginResponse

Return a JSON [`PluginResponse`][code-plugin-external] with the files to
create or update in `universe`.

Return help text in `metadata` for a `metadata` request and flag definitions
in `flags` for a `flags` request. On failure, set `error` to `true` and include
the messages in `errorMsgs`.

**Example `PluginResponse` for `edit` (abbreviated)**

```json
{
  "apiVersion": "v1alpha1",
  "command": "edit",
  "universe": {
    "config/prometheus/prometheus.yaml": "# Prometheus Instance for my-project\n...",
    "config/prometheus/kustomization.yaml": "resources:\n  - prometheus.yaml\n\nnamespace: monitoring\n",
    "config/default/kustomization_prometheus_patch.yaml": "# Prometheus Setup Instructions\n..."
  }
}
```

<aside class="note" role="note">
<p class="note-title">Logging</p>

Reserve `stdout` for the JSON response. Extra output such as debug logs
prevents Kubebuilder from decoding it. Send logs to `stderr` or a file.

</aside>

## How to Use an External Plugin

### Prerequisites

- [Install Kubebuilder](../../quick-start.md#installation) on Linux or macOS.
  External plugins require a CLI version newer than v3.11.0. Use v4.10 or
  later for the sample below, which reads `config`.
- Install the executable under `<name>/<version>/<name>` in your [plugins directory](#configuring-plugin-path).
  The default paths are
  - Linux: `$HOME/.config/kubebuilder/plugins/${name}/${version}/${name}`
  - macOS: `~/Library/Application Support/kubebuilder/plugins/${name}/${version}/${name}`

**Example:** For a plugin `foo.acme.io` version `v2` on Linux, the path would be `$HOME/.config/kubebuilder/plugins/foo.acme.io/v2/foo.acme.io`.

### Available subcommands

External plugins can support the following Kubebuilder subcommands:
- `init`: Project initialization
- `create api`: Scaffold Kubernetes API definitions
- `create webhook`: Scaffold Kubernetes webhooks
- `edit`: Update project configuration

**Optional subcommands for enhanced user experience:**
- `metadata`: Provide plugin descriptions and examples with the `--help` flag.
- `flags`: Inform Kubebuilder of supported flags, enabling early error detection.

<aside class="note" role="note">
<p class="note-title">More about `flags` subcommand</p>

An empty list declares no additional flags. If the `flags` request fails, the plugin must validate the arguments it receives.
In that case Kubebuilder guesses the type of each flag from the arguments: `--name value` and `--name=value` are read as strings, and a `--name` followed by another flag or by nothing is read as a boolean. When another plugin in the chain (for example `go/v4`) declares a flag with the same name, the declared type is used. Implement the `flags` subcommand if your plugin needs a specific flag type.

</aside>

For example, suppose `foo.acme.io/v2` supports `create api` but omits `flags`.

```shell
kubebuilder create api --plugins go/v4,foo.acme.io/v2 \
  --group crew --version v1 --kind Captain \
  --resource --controller --make=false --image nginx --verbose
```

- `--make` is a boolean, as `go/v4` declares it.
- `--image` is guessed as a string and `--verbose` as a boolean.
- The plugin receives these flags in `args`.

```json
{
  "args": ["--group", "crew", "--version", "v1", "--kind", "Captain", "--resource", "--controller", "--make=false", "--image", "nginx", "--verbose"]
}
```

<aside class="note" role="note">
<p class="note-title">Use long flags and `--name=false`</p>

- Use long flags for plugin arguments. `-f` fails with `unknown shorthand flag`.
- Set a boolean with `=`, such as `--make=false`. The commands take no positional arguments,
  so `--make false` fails with `unknown command "false"`.

</aside>

### Configuring plugin path

Set `EXTERNAL_PLUGINS_PATH` to an existing directory to override the default
location. If the directory does not exist, Kubebuilder reports a plugin
discovery error and skips the default location.

When `EXTERNAL_PLUGINS_PATH` is unset or empty, Kubebuilder uses
`$XDG_CONFIG_HOME/kubebuilder/plugins` if `XDG_CONFIG_HOME` is nonempty.
Otherwise, it uses the default path for your OS listed above.

### Example CLI commands

You need Go and `make` for this example. From the root of a Kubebuilder checkout, build the
[sample Go plugin][go-sample] in a temporary plugins directory.
Keep the same shell open so Kubebuilder can find the executable.

```sh
workdir=$(mktemp -d)
export EXTERNAL_PLUGINS_PATH="$workdir/plugins"
plugin_dir="$EXTERNAL_PLUGINS_PATH/sampleexternalplugin/v1"
mkdir -p "$plugin_dir" "$workdir/my-project"
go build -C docs/book/src/simple-external-plugin-tutorial/testdata/sampleexternalplugin/v1 \
  -o "$plugin_dir/sampleexternalplugin" .
cd "$workdir/my-project"
```

Check the plugin flags, then run `go/v4` followed by the sample plugin.

```sh
# Display help information for the init subcommand
kubebuilder init --plugins sampleexternalplugin/v1 --help

# Display help information for the edit subcommand
kubebuilder edit --plugins sampleexternalplugin/v1 --help

# Scaffold a Go project and add Prometheus monitoring
kubebuilder init --plugins go/v4,sampleexternalplugin/v1 \
  --domain my.domain --repo github.com/example/my-project

# Change the Prometheus namespace in the generated project
kubebuilder edit --plugins sampleexternalplugin/v1 --prometheus-namespace monitoring
```

Check `config/prometheus/kustomization.yaml` for `namespace: monitoring`.
The plugin writes the manifests locally. It does not install Prometheus in a cluster.

The `init` command records both plugins in `PROJECT`. To create an API,
select `go/v4` explicitly.

```sh
kubebuilder create api --plugins go/v4 --group crew --version v1 --kind Captain \
  --resource --controller
```

Keep `EXTERNAL_PLUGINS_PATH` set while you use this project so Kubebuilder can
find `sampleexternalplugin/v1`. When you no longer need the project, run
`unset EXTERNAL_PLUGINS_PATH` to restore the default plugin search path.

## Further resources

- [Community plugins](./examples.md#community-plugins)

[go-sample]: https://github.com/kubernetes-sigs/kubebuilder/tree/master/docs/book/src/simple-external-plugin-tutorial/testdata/sampleexternalplugin/v1
[code-plugin-external]: https://github.com/kubernetes-sigs/kubebuilder/blob/book-v4/pkg/plugin/external/types.go
