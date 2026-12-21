## To be extended

The `go/v4` bundle combines two plugins. You can reuse them in your own CLI
or extend the files they generate with an [external plugin][external-plugins].

| Plugin | Key | Description |
|--------|-----|-------------|
| [kustomize.common.kubebuilder.io/v2][kustomize-plugin] | `kustomize/v2` | Generates the [Kustomize][kustomize] manifests under `config/`. |
| `base.go.kubebuilder.io/v4` | `base/v4` | Generates the Go files for the project, including APIs and controllers. |

To support another language, [bundle Kustomize](./extending/extending_cli_features_and_plugins.md#bundle-plugin)
with your own language plugin in place of the base Go plugin. This lets you
reuse the same manifests across languages.

For example, [Operator SDK][sdk] bundles Kustomize with its Go, Ansible and
Helm plugins. Each bundle also includes a [manifests plugin][sdk-manifests]
that adds a `make bundle` target to generate and validate an operator bundle
for [Operator Lifecycle Manager (OLM)][olm].

[kustomize]: https://kustomize.io/
[sdk]: https://github.com/operator-framework/operator-sdk/blob/master/internal/cmd/operator-sdk/cli/cli.go
[sdk-manifests]: https://github.com/operator-framework/operator-sdk/blob/master/internal/plugins/manifests/v2/init.go
[olm]: https://olm.operatorframework.io/
[kustomize-plugin]: ./available/kustomize-v2.md
[external-plugins]: ./extending/external-plugins.md
