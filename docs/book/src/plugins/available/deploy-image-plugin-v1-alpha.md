# Deploy Image Plugin (deploy-image/v1-alpha)

The `deploy-image` plugin allows users to create [controllers][controller-runtime] and custom resources that deploy and manage container images on the cluster, following Kubernetes best practices. It simplifies the complexities of deploying images while allowing users to customize their projects as needed.

By using this plugin, you will get:

- A controller implementation to deploy and manage an Operand (image) on the cluster.
- Tests to verify the reconciliation logic, using [ENVTEST][envtest].
- Custom resource samples updated with the necessary specifications.
- Environment variable support for managing the Operand (image) within the manager.

<aside class="note" role="note">
<p class="note-title">Examples</p>

See the `project-v4-with-plugins` directory under the [testdata][testdata]
directory in the Kubebuilder project to check an example
of scaffolding created using this plugin.

The following command scaffolded the `Memcached` API and its controller:

```shell
kubebuilder create api \
  --group example.com \
  --version v1alpha1 \
  --kind Memcached \
  --image=memcached:1.6.26-alpine3.19 \
  --image-container-command="memcached,--memory-limit=64,-o,modern,-v" \
  --image-container-port="11211" \
  --run-as-user="1001" \
  --plugins="deploy-image/v1-alpha"
```

The following command created the `Busybox` API:

```shell
kubebuilder create api \
  --group example.com \
  --version v1alpha1 \
  --kind Busybox \
  --image=busybox:1.36.1 \
  --plugins="deploy-image/v1-alpha"
```
</aside>


## When to use it?

- This plugin is ideal for users who are just getting started with Kubernetes operators.
- It helps users deploy and manage an image (Operand) using the [Operator pattern][operator-pattern].
- If you are looking for a quick and efficient way to set up a custom controller and manage a container image, this plugin is a great choice.

## How to use it?

1. **Initialize your project**:
   After creating a new project with `kubebuilder init`, you can use this
   plugin to create APIs. Ensure that you have completed the
   [quick start][quick-start] guide before proceeding.

2. **Create APIs**:
   With this plugin, you can [create APIs][create-apis] to specify the image (Operand) you want to deploy on the cluster. You can also optionally specify the command, port, and security context using various flags:

   Example command:
   ```sh
   kubebuilder create api --group example.com --version v1alpha1 --kind Memcached --image=memcached:1.6.15-alpine --image-container-command="memcached,--memory-limit=64,modern,-v" --image-container-port="11211" --run-as-user="1001" --plugins="deploy-image/v1-alpha"
   ```

<aside class="warning" role="note">
<p class="note-title">Note on make run:</p>

When running the project locally with `make run`, the Operand image
provided is stored as an environment variable in the
`config/manager/manager.yaml` file.

Ensure you export the environment variable before running the project locally, such as:

```shell
export MEMCACHED_IMAGE="memcached:1.4.36-alpine"
```

</aside>

## Controller names

By default, Deploy Image uses the lowercase kind as the controller name.
Use `--controller-name` with `kubebuilder create api` to choose a different name.
In multigroup projects, Deploy Image prefixes the controller name with the group.

For example, the `Memcached` kind uses the following names.

| Project | `--controller-name` | Controller name | Image environment variable |
|---|---|---|---|
| Single group | Omitted | `memcached` | `MEMCACHED_IMAGE` |
| Single group | `memcached-backup` | `memcached-backup` | `MEMCACHED_BACKUP_IMAGE` |
| Multigroup (`crew`) | Omitted | `crew-memcached` | `MEMCACHED_IMAGE` |
| Multigroup (`crew`) | `memcached-backup` | `crew-memcached-backup` | `CREW_MEMCACHED_BACKUP_IMAGE` |

If two controllers share an image variable, both use its existing value in
`config/manager/manager.yaml`. Use `--controller-name` to configure their images separately.

The event recorder uses the controller name and shortens it to 63 characters if needed.

## Subcommands

The `deploy-image` plugin includes the following subcommand:

- `create api`: Use this command to scaffold the API and controller code to manage the container image.

## Affected files

When using the `create api` command with this plugin, the following
files are affected, in addition to the existing Kubebuilder scaffolding:

- `internal/controller/*_controller_test.go`: Scaffolds tests for the controller.
- `internal/controller/suite_test.go`: Scaffolds or updates the test suite.
- `api/<version>/*_types.go`: Scaffolds the API specs.
- `config/samples/*_.yaml`: Scaffolds default values for the custom resource.
- `cmd/main.go`: Updates the file to add the controller setup.
- `config/manager/manager.yaml`: Updates to include environment variables for storing the image.

## Further resources

- Check out this [video][video] to see how it works.

[video]: https://youtu.be/UwPuRjjnMjY
[operator-pattern]: https://kubernetes.io/docs/concepts/extend-kubernetes/operator/
[controller-runtime]: https://github.com/kubernetes-sigs/controller-runtime
[testdata]: https://github.com/kubernetes-sigs/kubebuilder/tree/master/testdata/project-v4-with-plugins
[envtest]: ./../../reference/envtest.md
[quick-start]: ./../../quick-start.md
[create-apis]: ../../cronjob-tutorial/new-api.md