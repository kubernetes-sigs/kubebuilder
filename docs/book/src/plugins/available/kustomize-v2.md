# Kustomize v2

**(Default Scaffold)**

The default `go/v4` bundle uses the Kustomize plugin to generate manifests
under `config/` and `base.go.kubebuilder.io/v4` to generate Go files.

<aside class="note" role="note">
<p class="note-title">Examples</p>

You can check the kustomize content by looking at the `config/` directory provided in the sample `project-v4-*`
under the [testdata][testdata] directory of the Kubebuilder project.
The cert-manager example in `config/default/kustomization.yaml` uses
[replacements][kustomize-replacements] to copy values between resources.

</aside>

## How to use it

To use Kustomize with your own language plugin, create a [plugin bundle][bundle].
Pass the Kustomize plugin first to `plugin.WithPlugins` so it generates the
manifests under `config/`. Then add your language plugin to generate the
files specific to your language.

The following example shows how `go/v4` combines Kustomize with the base
Go plugin. For another language, replace `golangv4.Plugin{}` with your plugin
and set the bundle name and version.

```go
import (
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	kustomizecommonv2 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang"
	golangv4 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4"
)

func goBundle() (plugin.Bundle, error) {
	return plugin.NewBundleWithOptions(
		plugin.WithName(golang.DefaultNameQualifier),
		plugin.WithVersion(plugin.Version{Number: 4}),
		plugin.WithPlugins(kustomizecommonv2.Plugin{}, golangv4.Plugin{}),
	)
}
```

You can also run Kustomize on its own in an empty directory.

```console
$ kubebuilder init --plugins=kustomize/v2 --project-name=guestbook-operator
$ ls -1
PROJECT
config
```

To combine Kustomize with the Go base plugin, run the following command
in a separate empty directory.

```sh
kubebuilder init --plugins=kustomize/v2,base.go.kubebuilder.io/v4 \
  --project-name=guestbook-operator --domain example.org --repo example.org/guestbook-operator
```

## Subcommands

The kustomize plugin implements the following subcommands:

* init (`$ kubebuilder init [OPTIONS]`)
* create api (`$ kubebuilder create api [OPTIONS]`)
* create webhook (`$ kubebuilder create webhook [OPTIONS]`)

<aside class="note" role="note">
<p class="note-title">Create API and Webhook</p>

The implementation for the `create api` subcommand scaffolds the kustomize
manifests specific to each API. See more [here][kustomize-create-api].
The same applies to `create webhook`.

</aside>

## Affected files

The plugin creates or updates the following files.

* `config/*`

<aside class="note" role="note">
<p class="note-title">How Operator SDK uses Kustomize</p>

[Operator SDK][sdk] uses Kubebuilder as a library to scaffold Ansible and Helm
operators. Both plugins use Kustomize to generate the same `config/` layout.
This lets helper plugins update manifests across projects without maintaining
separate logic for each language.

</aside>

## Further resources

* Check the kustomize [plugin implementation](https://github.com/kubernetes-sigs/kubebuilder/tree/master/pkg/plugins/common/kustomize)
* Check the [kustomize documentation][kustomize-docs]
* Check the [kustomize repository][kustomize-github]

[sdk]: https://github.com/operator-framework/operator-sdk/blob/master/internal/cmd/operator-sdk/cli/cli.go
[kustomize-docs]: https://kustomize.io/
[kustomize-github]: https://github.com/kubernetes-sigs/kustomize
[kustomize-replacements]: https://kubectl.docs.kubernetes.io/references/kustomize/kustomization/replacements/
[testdata]: https://github.com/kubernetes-sigs/kubebuilder/tree/master/testdata/
[bundle]: ../extending/extending_cli_features_and_plugins.md#bundle-plugin
[kustomize-create-api]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/pkg/plugins/common/kustomize/v2/scaffolds/api.go
