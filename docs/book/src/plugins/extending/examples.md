# Examples of external plugins

These projects [chain an external plugin](./external-plugins.md#example-cli-commands)
with a built-in plugin to customize the files Kubebuilder generates.

## Community plugins

| Project | Usage |
|---------|-------|
| [CAPNICo](https://github.com/dsx-ai-factory/cluster-api-provider-nico) | Runs [`capnico-layout/v1`][capnico] after `go/v4` to move controllers and tests to `controllers/` and update imports. |
| [Ocular](https://github.com/crashappsec/ocular) | Runs a [Helm plugin][ocular] after `helm/v2-alpha` to customize chart metadata and templates. |

<aside class="note" role="note">
<p class="note-title">Note</p>

These plugins are community-maintained and are not officially
supported by the Kubebuilder project. Please refer to each plugin's
repository for documentation, support, and compatibility information.
</aside>

To build your own CLI with Kubebuilder's Go packages, see
[projects that use Kubebuilder as a library](./library-examples.md).

[capnico]: https://github.com/dsx-ai-factory/cluster-api-provider-nico/tree/main/hack/kubebuilder/plugins/capnico-layout/v1
[ocular]: https://github.com/crashappsec/ocular/tree/main/hack/kubebuilder-helm-patch
