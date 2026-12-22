# Plugins Versioning

| Name | Example                                 | Description |
|----------|-----------------------------------------|--------|
| Kubebuilder version | `v2.2.0`, `v2.3.0`, `v2.3.1`,  `v4.2.0` | Tagged versions of the Kubebuilder project, representing changes to the source code in this repository. See the [releases][kb-releases] page for binary releases. |
| Project version | `"1"`, `"2"`, `"3"`                     | Defines the format of the [PROJECT file](../reference/project-config.md). Read it from the `version` field. |
| Plugin version | `v2`, `v3`, `v4`                        | Identifies the plugin and the scaffold it generates. For example, the key `go.kubebuilder.io/v4` selects version `v4` of the Go plugin. |

### Incrementing versions

For more information on how Kubebuilder release versions work, see the [semver][semver] documentation.

Project versions should only be increased if a breaking change is introduced in the PROJECT file scheme itself. Changes to the Go scaffolding or the Kubebuilder CLI *do not* affect project version.

Similarly, the introduction of a new plugin version might only lead to a new minor version release of Kubebuilder, since no breaking change is being made to the CLI itself. It'd only be a breaking change to Kubebuilder if we remove support for an older plugin version. See the [versioning section][cli-plugins-versioning]
for more details on plugin versioning.

## Introducing changes to plugins

For a stable plugin, increment the plugin version when a change would break
projects scaffolded with the current version. Create a new package for
`v(X+1)-alpha`, starting from the existing `vX` implementation, and update
the version and import paths. Keep `vX` compatible with existing projects.

You must also add a migration guide to the [migrations][migrations]
section of the Kubebuilder book in your PR. It should detail the steps required
for users to upgrade their projects from `vX` to `v(X+1)-alpha`.

<aside class="note" role="note">

<p class="note-title">Example</p>

Kubebuilder scaffolds projects with plugin `go.kubebuilder.io/v4` by default.

Suppose `create api` needs a new marker in `cmd/main.go` to register a controller.
Adding the marker to `init` helps new projects, but existing `go/v4` projects
still lack the marker. If `create api` would fail without it, introduce the
change in `go/v5-alpha` and explain how to migrate existing projects.

</aside>


[semver]: https://semver.org/
[migrations]: ../migrations.md
[kb-releases]:https://github.com/kubernetes-sigs/kubebuilder/releases
[cli-plugins-versioning]: ./extending/extending_cli_features_and_plugins.md#plugin-versioning