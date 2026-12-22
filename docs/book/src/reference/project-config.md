# Project Config

## Overview

Since v3.0, `kubebuilder init` creates a `PROJECT` file in the project root.
It records the plugin layout, project settings and scaffolded resources.
Later commands read this file to decide which plugins to run and which
resources to update.

## Example

In the following sample, `layout` selects `go/v4` by default. The
[Deploy Image plugin][deploy-image-plugin] records its inputs for Memcached
and Busybox under `plugins`. Look under `resources` to see which controllers
and webhooks the project includes.

```yaml
{{#include ../../../../testdata/project-v4-with-plugins/PROJECT}}
```

For an [external API][external-type], the resource entry also identifies the
Go package and module that provide the type. This excerpt from the
[Go sample project][project] shows a controller for cert-manager's `Certificate`.

```yaml
resources:
- controllers:
  - name: certificate
  domain: io
  external: true
  group: cert-manager
  kind: Certificate
  module: github.com/cert-manager/cert-manager@v1.21.3
  path: github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1
  version: v1
```

## Why store the plugins and data used?

Plugins use this information to check whether they can run together, whether
a project supports multiple API groups and which API a webhook targets.
Tools such as [`kubebuilder alpha generate`][generate] use the recorded inputs
to regenerate the scaffold when you upgrade a project.

<aside class="note" role="note">
<p class="note-title">Note</p>

[Operator SDK][operator-sdk] uses Kubebuilder as a library to scaffold
operators in different languages and adds commands to integrate projects
with [Operator Lifecycle Manager (OLM)][olm]. See [Extending Kubebuilder][plugins-doc]
to learn how to build your own tools.
</aside>

## Versioning

The `version` field identifies the `PROJECT` file format. For example, the
sample above uses format `"3"` with the `go/v4` plugin. See
[plugin and project versions][versioning] for how these versions differ.

## Layout definition

The following table describes the fields in the [version 3 example](#example).

| Field                               | Description                                                                                                                                                                                                                                                                     |
|-------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `version` | Version of the `PROJECT` file format. |
| `cliVersion` | Version of the CLI that initialized the project, when recorded. |
| `layout` | Default plugin keys recorded by `init`. Use `--plugins` to select a different plugin for a command. |
| `domain` | Project domain set with `init --domain`. |
| `plugins` | Plugin-specific settings, such as the container image used to [scaffold an API with Deploy Image][cli-example]. |
| `projectName`                       | The name of the project. This is used to scaffold the manager data. By default it is the name of the project directory, however, it can be provided by the user in the `init` sub-command via the `--project-name` flag.                                                   |
| `repo`                              | The project repository which is the Golang module, e.g `github.com/example/myproject-operator`.                                                                                                                                                                                 |
| `multigroup`                        | **(Optional)** When set to `true`, enables multi-group project layout. APIs are organized into group-specific directories (`api/<group>/<version>/`). Can be set during initialization via `kubebuilder init --multigroup` or enabled/disabled later via `kubebuilder edit --multigroup`. Default is `false` (omitted from PROJECT file). |
| `namespaced`                        | **(Optional)** When set to `true`, configures the project for namespace-scoped deployment. The operator will only watch and manage resources within its deployment namespace, using namespace-scoped RBAC (`Role`/`RoleBinding` instead of `ClusterRole`/`ClusterRoleBinding`). Can be enabled/disabled via `kubebuilder edit --namespaced`. Default is `false` (cluster-scoped, omitted from PROJECT file). |
| `resources`                         | An array of all resources that you scaffolded in the project.                                                                                                                                                                                                                 |
| `resources.api`                     | The API scaffolded in the project via the sub-command `create api`.                                                                                                                                                                                                             |
| `resources.api.crdVersion`          | The Kubernetes API version (`apiVersion`) used to do the scaffolding for the CRD resource.                                                                                                                                                                                      |
| `resources.api.namespaced` | `true` for a namespaced resource and `false` for a cluster-scoped resource. |
| `resources.api.ssa`                 | **(Optional, Alpha)** When set to `true`, the API was scaffolded with Server-Side Apply support via `create api --ssa`. The scaffold adds the `+genclient` marker and generates apply configurations for the type. Alpha feature: it may change in future releases. Default is `false` (omitted from the PROJECT file). |
| `resources.controllers` | Controllers scaffolded for this API. Each entry requires a `name`. If `--controller-name` is omitted, the name is the lowercase kind. See [controller naming][controller-names]. |
| `resources.controllers.name` | A DNS-1035 controller name. Names must generate distinct reconciler structs within the same controller package. |
| `resources.controller` | **(Deprecated)** Legacy controller flag. Kubebuilder still reads it for existing projects. Saving the PROJECT file converts `controller: true` to a named entry in `resources.controllers`. |
| `resources.domain`                  | The domain of the resource that you provided by the `--domain` flag when you initialized the project or via the flag `--external-api-domain` when you used it to scaffold controllers for an [External Type][external-type].                                                   |
| `resources.group` | API group supplied with `--group`. |
| `resources.version` | API version supplied with `--version`. |
| `resources.kind` | Resource kind supplied with `--kind`. |
| `resources.path` | Go import path for the API, typically `<repo>/api/<version>` or `<repo>/api/<group>/<version>` for a multi-group project. See the [core type mappings][core-types]. For an external API, use `--external-api-path`. |
| `resources.core`                    | It is `true` when  the group used is from Kubernetes API and the API resource is not defined on the project.                                                                                                                                                                    |
| `resources.external`                | It is `true` when you use the flag `--external-api-path` to generate the scaffold for an [External Type][external-type].                                                                                                                                                     |
| `resources.module`                  | **(Optional)** The Go module path for external API dependencies, optionally including a version (e.g., `github.com/cert-manager/cert-manager@v1.18.2` or just `github.com/cert-manager/cert-manager`). Only used when `external` is `true`. Provided via the `--external-api-module` flag to explicitly pin a specific version in `go.mod` or to specify the module when it cannot be automatically determined from `--external-api-path`. If not provided, `go mod tidy` will resolve the dependency automatically. |
| `resources.webhooks`                | Stores the webhooks data when you use the sub-command `create webhook`.                                                                                                                                                                                                          |
| `resources.webhooks.spoke`          | Store the API version that acts as the Spoke with the designated Hub version for conversion webhooks.                                                                                                                                                                       |
| `resources.webhooks.webhookVersion` | The Kubernetes API version (`apiVersion`) used to scaffold the webhook resource.                                                                                                                                                                                                |
| `resources.webhooks.conversion`     | It is `true` when the webhook was scaffold with the `--conversion` flag which means that is a conversion webhook.                                                                                                                                                               |
| `resources.webhooks.defaulting`     | It is `true` when the webhook was scaffold with the `--defaulting` flag which means that is a defaulting webhook.                                                                                                                                                               |
| `resources.webhooks.validation`     | It is `true` when the webhook was scaffold with the `--programmatic-validation` flag which means that is a validation webhook.                                                                                                                                                  |

[project]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/testdata/project-v4/PROJECT
[versioning]: ../plugins/plugins-versioning.md
[cli-example]: ../plugins/extending/extending_cli_features_and_plugins.md#inputs-should-be-tracked-in-the-project-file
[core-types]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/pkg/plugins/golang/options.go
[deploy-image-plugin]: ../plugins/available/deploy-image-plugin-v1-alpha.md
[olm]: https://olm.operatorframework.io/
[plugins-doc]: ../plugins/extending.md
[generate]: ./commands/alpha_generate.md
[operator-sdk]: https://sdk.operatorframework.io/
[external-type]: ./using_an_external_resource.md
[controller-names]: ./multiple-controllers.md
