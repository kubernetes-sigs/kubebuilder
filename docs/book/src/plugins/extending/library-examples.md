# Projects that use Kubebuilder as a library

These projects use Kubebuilder's Go packages to build a CLI or a plugin
that runs inside one.

| Project | Usage |
|---------|-------|
| [Ansible Operator Plugins](https://github.com/operator-framework/ansible-operator-plugins) | Adds [Ansible role and playbook scaffolding][ansible] to `operator-sdk`. |
| [Helm plugin for Operator SDK](https://github.com/operator-framework/operator-sdk/tree/master/internal/plugins/helm/v1) | [Scaffolds a chart][helm] and maps a custom resource to it in `watches.yaml`. |
| [Operator Builder](https://github.com/nukleros/operator-builder) | [Custom CLI][operator-builder] that generates operators from Kubernetes manifests. |
| [Operator SDK](https://github.com/operator-framework/operator-sdk) | [Custom CLI][sdk] that bundles Kustomize with Go, Ansible or Helm plugins. |

<aside class="note" role="note">
<p class="note-title">Note</p>

These projects are listed only to show how to use Kubebuilder as a library.
The Kubebuilder project does not officially support them. For help, contact
the maintainers of the tool or plugin you use.
</aside>

See [how to build a CLI](./extending_cli_features_and_plugins.md#cli-system)
or [examples of external plugins](./examples.md) that run with `kubebuilder`.

[ansible]: https://github.com/operator-framework/ansible-operator-plugins/tree/main/pkg/plugins/ansible/v1/scaffolds
[helm]: https://github.com/operator-framework/operator-sdk/tree/master/internal/plugins/helm/v1/scaffolds
[operator-builder]: https://github.com/nukleros/operator-builder/blob/main/pkg/cli/init.go
[sdk]: https://github.com/operator-framework/operator-sdk/blob/master/internal/cmd/operator-sdk/cli/cli.go
