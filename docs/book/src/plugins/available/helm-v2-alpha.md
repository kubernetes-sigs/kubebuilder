# Helm Plugin (`helm/v2-alpha`)

The `helm/v2-alpha` plugin generates a Helm chart from the kustomize output of your project, by
default the `dist/install.yaml` file that `make build-installer` writes. The chart keeps your
customizations, such as environment variables, labels, annotations, security contexts, and
patches. You can distribute your operator as a manifest bundle, a Helm chart, or both.

## When to use it

By default, Kubebuilder builds a bundle of manifests:

```bash
make build-installer IMG=<registry>/<project:tag>
```

Users install the bundle with:

```bash
kubectl apply -f https://raw.githubusercontent.com/<org>/<project>/<tag-or-branch>/dist/install.yaml
```

Use this plugin when you or your users prefer Helm to install and upgrade the operator.

## How to use it

### Generate the chart

Create a project and generate the chart:

```bash
kubebuilder init
kubebuilder edit --plugins=helm/v2-alpha
```

With the default `--manifests` value, the command runs `make build-installer` first, so the chart
uses the latest `dist/install.yaml`. On the first run, the command also adds Helm targets to your
`Makefile`.

### Regenerate the chart

Run the same command after you change your project. The plugin always regenerates the templates
that come from the kustomize output.

The plugin never overwrites `Chart.yaml`. It also keeps these files, which you may have edited:

- `values.yaml`
- `.helmignore`
- `templates/NOTES.txt`
- `templates/_helpers.tpl`
- `templates/prometheus/controller-manager-metrics-monitor.yaml`
- `templates/network-policy/allow-metrics-traffic.yaml`
- `templates/network-policy/allow-webhook-traffic.yaml`
- `.github/workflows/test-chart.yml`

To regenerate these files, use `--force`:

```bash
kubebuilder edit --plugins=helm/v2-alpha --force
```

### Use other paths

Read the manifests from another file, and write the chart to another directory:

```bash
kubebuilder edit --plugins=helm/v2-alpha \
  --manifests=manifests/install.yaml \
  --output-dir=helm-charts
```

<aside class="note" role="note">
<p class="note-title">Migrating from helm/v1-alpha</p>

Use [`kubebuilder alpha generate`][alpha-generate] to migrate from `helm/v1-alpha` to
`helm/v2-alpha`. For supported projects, [`kubebuilder alpha update`][alpha-update] does the
upgrade with a 3-way merge that keeps your custom code.

</aside>

## Chart structure

The chart layout mirrors your `config/` directory:

```text
<output-dir>/chart/
├── Chart.yaml
├── values.yaml
├── .helmignore
└── templates/
    ├── NOTES.txt
    ├── _helpers.tpl
    ├── rbac/
    │   ├── controller-manager.yaml
    │   ├── leader-election-role.yaml
    │   ├── manager-role.yaml
    │   ├── metrics-auth-role.yaml
    │   └── ...
    ├── crd/
    │   ├── busyboxes.example.com.testproject.org.yaml
    │   └── ...
    ├── cert-manager/
    │   ├── metrics-certs.yaml
    │   ├── selfsigned-issuer.yaml
    │   └── serving-cert.yaml
    ├── manager/
    │   └── manager.yaml
    ├── metrics/
    │   └── controller-manager-metrics-service.yaml
    ├── webhook/
    │   ├── validating-webhook-configuration.yaml
    │   └── webhook-service.yaml
    ├── prometheus/
    │   └── controller-manager-metrics-monitor.yaml
    ├── network-policy/
    │   ├── allow-metrics-traffic.yaml
    │   └── allow-webhook-traffic.yaml  # If the project has webhooks
    └── extras/                  # Other resources (if any)
        ├── my-service.yaml
        └── my-config.yaml
```

When the kustomize output has no `ServiceMonitor` or no `NetworkPolicy`, the plugin adds the default
templates under `prometheus/` and `network-policy/`.

<aside class="note" role="note">
<p class="note-title">What templates/extras/ holds</p>

Resources that do not fit a standard directory, such as a ConfigMap, an extra Service, or an extra
Deployment, go in `templates/extras/`.

The chart does not include custom resource instances, such as the ones in `config/samples/`.
The plugin skips them, even when they are in the kustomize output, and logs a warning.

</aside>

<aside class="note" role="note">
<p class="note-title">Why CRDs are in templates/</p>

Although [Helm best practices](https://helm.sh/docs/chart_best_practices/custom_resource_definitions/#method-1-let-helm-do-it-for-you) recommend placing CRDs under a top-level `crds/` directory, the Kubebuilder Helm plugin intentionally places them under `templates/crd`.

The rationale is tied to how Helm itself handles CRDs. By default, Helm will install CRDs once during the initial release, but it will **ignore CRD changes** on subsequent upgrades.

This can lead to surprising behavior where chart upgrades silently skip CRD updates, leaving clusters out of sync.

To avoid endorsing this behavior, the Kubebuilder plugin follows the approach of packaging CRDs inside `templates/`. In this mode, Helm treats CRDs like any other resource, ensuring they are applied and upgraded as expected. While this prevents mixing CRDs and CRs of the same type in a single chart (since Helm cannot wait between creation steps), it ensures predictable and explicit lifecycle management of CRDs.

In short:
- **Helm `crds/` directory**: one-time install only, no upgrades.
- **Kubebuilder `templates/crd`**: CRDs managed like other manifests, upgrades included.

This design choice prioritizes correctness and maintainability over Helm's default convention, while leaving room for future improvements (such as scaffolding separate charts for APIs and controllers).

</aside>

## Values

The generated `values.yaml` sets the values found in your manifests. Optional fields that your
manifests do not use, such as `imagePullSecrets`, `priorityClassName`, `topologySpreadConstraints`,
`nameOverride`, and custom labels, stay commented out. The templates render these fields only when
you set them.

Example:

```yaml
{{#include ../../getting-started/testdata/project/dist/chart/values.yaml}}
```

### Install the chart

Deploy with the Helm targets that the plugin adds to your `Makefile`. The targets are
`helm-deploy`, `helm-uninstall`, `helm-status`, `helm-history`, and `helm-rollback`:

```bash
make helm-deploy IMG=<registry>/<project:tag>
make helm-status
```

Or install with `helm`. The chart does not create the namespace, so use `--create-namespace`:

```bash
helm install my-release ./dist/chart --namespace my-project-system --create-namespace
```

### Turn off components

Each component has an `enabled` toggle. `manager.enabled` (default `true`) installs the manager
Deployment. A `values.yaml` without this key still installs the manager.

To install only the CRDs and RBAC, turn off the manager and the optional components:

```bash
helm install my-release ./dist/chart \
  --set manager.enabled=false \
  --set metrics.enabled=false \
  --set webhook.enabled=false \
  --set prometheus.enabled=false \
  --set certManager.enabled=false \
  --set networkPolicy.enabled=false
```

`webhook.enabled=false` skips the webhook Service, the webhook configurations, the webhook
NetworkPolicy, and the `webhook-server` container port. It also passes `--webhook-port=-1` to turn
the webhook server off. Similarly, `metrics.enabled=false` passes `--metrics-bind-address=0`.

Charts with CRD conversion webhooks fail to render with `webhook.enabled=false`, because the API
server needs the webhook Service to convert custom resources.

<aside class="note warning" role="note">
<p class="note-title">Requires controller-runtime v0.25.0 or later</p>

Older controller-runtime releases treat `--webhook-port=-1` as the default `9443`. The manager then
tries to start the webhook server without a certificate and fails. See
[Disabling the webhook server](../../reference/webhook-overview.md#disabling-the-webhook-server).

</aside>

### Extra volumes

The plugin moves the manager volumes and volume mounts from your kustomize output to
`manager.extraVolumes` and `manager.extraVolumeMounts` in `values.yaml`. Edit these lists to add
more volumes at install time.

The certificate volumes, `webhook-certs` and `metrics-certs`, are not in these lists. The chart
mounts them when `certManager.enabled` is `true` and the webhook or the secure metrics endpoint is on.

### Metrics

`metrics.port` (default: the port in your manifests, `8443` for a scaffolded project) sets the port
of the metrics endpoint. The chart uses it for the manager `--metrics-bind-address` argument, the
metrics Service `port` and `targetPort`, and the metrics NetworkPolicy. If your manager does not pass
`--metrics-bind-address`, the chart adds it.

```bash
helm install my-operator ./dist/chart --set metrics.port=8444
```

`metrics.secure` (default `true`, or `false` when your manager passes `--metrics-secure=false`) sets
whether the metrics endpoint is secure. With `false`, the chart passes `--metrics-secure=false` to
the manager:

- `true`: the endpoint and the ServiceMonitor use HTTPS, and the endpoint requires
  authentication. The chart creates the `metrics-auth-role` and `metrics-reader` ClusterRoles.
  With `certManager.enabled=true`, cert-manager issues the TLS certificate.
- `false`: the endpoint and the ServiceMonitor use HTTP, without authentication.

### Webhook port

`webhook.port` (default: the port in your manifests, `9443` for a scaffolded project) sets the
manager `--webhook-port` argument, the container port, the webhook Service `targetPort`, and the
webhook NetworkPolicy. The Service `port` stays the same (`443` by default).

```bash
helm install my-operator ./dist/chart --set webhook.port=9444
```

### Health probes

`manager.healthProbeBindAddress` sets the address of the health probe server, which serves the
liveness (`/healthz`) and readiness (`/readyz`) endpoints. The default is the address in your
manifests, `:8081` for a scaffolded project.

The chart passes the value as `--health-probe-bind-address`. The `health` container port and the
liveness and readiness probes use the port of that address. The probes follow the port, not the path,
so they also work when you rename the endpoints in `cmd/main.go`.

```bash
helm install my-operator ./dist/chart --set manager.healthProbeBindAddress=:8082
```

- Empty value: the chart passes no flag, and the manager uses the default in its `cmd/main.go`. Use
  an empty value if your `cmd/main.go` does not define `--health-probe-bind-address`; any other value
  makes the manager exit with `flag provided but not defined`.
- `0`: the chart passes `--health-probe-bind-address=0` to turn the server off, and renders no
  `health` port and no probes. Kubernetes then cannot restart a manager that stops responding, and
  sends traffic to the Pod before the manager is ready.
- Host: the kubelet sends probes to the Pod IP. Leave the host empty or use one that covers the Pod
  IP, such as `0.0.0.0`. The probes cannot reach a loopback host, such as `localhost` or `127.0.0.1`.

### Manager arguments

`manager.args` passes extra flags to the manager container. The chart renders each entry with Helm's
`tpl` function, so an entry can use values, release information, and template functions:

```yaml
manager:
  args:
  - --leader-election-namespace={{ .Release.Namespace }}
  - --leader-elect
```

The manager receives `--leader-election-namespace=<release-namespace>` and `--leader-elect`.

Do not add `--metrics-bind-address`, `--metrics-secure`, `--webhook-port`, or
`--health-probe-bind-address` to `manager.args`. Set `metrics.port`, `metrics.secure`,
`webhook.port`, or `manager.healthProbeBindAddress` instead. The chart sets these flags from those
values, so adding one can pass it twice, and the Service, NetworkPolicy, and probes can then target
the wrong port.

### NetworkPolicy

Set `networkPolicy.enabled: true` to install NetworkPolicy resources for the manager Pod:

```bash
helm install my-release ./dist/chart --set networkPolicy.enabled=true
```

If the kustomize output has `NetworkPolicy` resources, the plugin converts them and sets
`networkPolicy.enabled: true`. Edit those policies in `config/network-policy/`, because the plugin
regenerates them. Otherwise, the plugin adds a default metrics policy and, if the project has
webhooks, a default webhook policy.

The metrics policy renders only when `metrics.enabled` is also `true`. It allows ingress only from
Pods in namespaces with the label `metrics: enabled`. Label each namespace that scrapes metrics:

```bash
kubectl label namespace <namespace> metrics=enabled
```

The webhook policy renders only when `webhook.enabled` is also `true`. It allows ingress from all
sources to the webhook port, because the API server calls the webhooks through the webhook Service.
To limit which requests call an admission webhook, set `namespaceSelector` in the
`MutatingWebhookConfiguration` or `ValidatingWebhookConfiguration` instead.

### Custom labels and annotations

Set custom labels and annotations for each resource:

| Resource | Labels | Annotations |
|---|---|---|
| Deployment | `manager.labels` | `manager.annotations` |
| Pods | `manager.pod.labels` | `manager.pod.annotations` |
| ServiceAccount | `serviceAccount.labels` | `serviceAccount.annotations` |
| ServiceMonitor | `prometheus.labels` | `prometheus.annotations` |
| Every CRD in the chart | `crd.labels` | `crd.annotations` |

For example, to match a Prometheus Operator `serviceMonitorSelector`:

```yaml
prometheus:
  enabled: true
  labels:
    release: prometheus
```

To set an annotation and a label on every CRD:

```yaml
crd:
  annotations:
    example.com/owner: platform
  labels:
    example.com/team: platform
```

A key that the resource already sets in your manifests, such as `control-plane` on the manager Pods
or `controller-gen.kubebuilder.io/version` on a CRD, keeps its value. `crd.keep` controls the
`helm.sh/resource-policy` annotation, which `crd.annotations` cannot set.

### ServiceAccount

`serviceAccount.enabled` (default `true`) creates a ServiceAccount for the manager. To use an
existing ServiceAccount, set it to `false` and set `serviceAccount.name`:

```yaml
serviceAccount:
  enabled: false
  name: my-existing-sa
```

The Deployment and the RBAC bindings use this name. Binding subjects in another namespace keep
their own name.

| `serviceAccount.enabled` | `serviceAccount.name` | ServiceAccount created | Name used |
|---|---|---|---|
| `true` (default) | Ignored | Yes | `<fullname>-controller-manager` |
| `false` | Set | No | The name you set |
| `false` | `default` | No | The namespace default ServiceAccount |
| `false` | Not set | No | The chart fails to render |

The full name is usually `<release>-<chart>`, and follows `nameOverride` and `fullnameOverride`.
The generated name is truncated to 63 characters. A name that you set is used as is.

<aside class="note warning" role="note">
<p class="note-title">Why the chart requires a name</p>

A silent fallback to the namespace default ServiceAccount would bind the operator RBAC permissions
to a shared identity. Requiring `serviceAccount.name` makes that choice explicit.

</aside>

For example, to link the ServiceAccount to a Google Cloud service account:

```yaml
serviceAccount:
  annotations:
    iam.gke.io/gcp-service-account: my-operator@project.iam.gserviceaccount.com
```

### RBAC

#### `rbac.namespaced`

`rbac.namespaced` sets the scope of the manager RBAC permissions:

- `false` (default): ClusterRole and ClusterRoleBinding, for all namespaces.
- `true`: Role and RoleBinding, for the release namespace only.

This setting controls permissions only. To control which namespaces the manager watches, use
`WATCH_NAMESPACE` (see [Manager Scope](../../reference/manager-scope.md)). The `metrics-auth-role`
and `metrics-reader` stay ClusterRoles, because metrics authentication uses cluster-scoped APIs.
The `leader-election-role` stays a Role.

#### `rbac.roleNamespaces`

When the kustomize output has Roles and RoleBindings in namespaces other than the manager namespace,
the plugin adds them to `rbac.roleNamespaces`. For example, add namespaced RBAC markers to your
controller:

```go
// +kubebuilder:rbac:groups=apps,namespace=infrastructure,resources=deployments,verbs=get;list;watch
// +kubebuilder:rbac:groups="",namespace=users,resources=secrets,verbs=get;list;watch
```

Run `make manifests`, then generate the chart. Each key is a resource name without the project
prefix:

```yaml
rbac:
  namespaced: false

  ## Multi-namespace RBAC role mappings (advanced use)
  ## Maps role suffixes to target namespaces for multi-namespace deployments
  ##
  roleNamespaces:
    "manager-role-infrastructure": "infrastructure"
    "manager-role-users": "users"
    "manager-rolebinding-infrastructure": "infrastructure"
    "manager-rolebinding-users": "users"
```

To deploy to other namespaces, override the entries in a values file:

```yaml
# custom-values.yaml
rbac:
  roleNamespaces:
    "manager-role-infrastructure": "prod-infra"
    "manager-rolebinding-infrastructure": "prod-infra"
    "manager-role-users": "prod-users"
    "manager-rolebinding-users": "prod-users"
```

```bash
helm install my-operator ./dist/chart -f custom-values.yaml
```

Or with `--set`:

```bash
helm install my-operator ./dist/chart \
  --set rbac.roleNamespaces.manager-role-infrastructure=prod-infra \
  --set rbac.roleNamespaces.manager-rolebinding-infrastructure=prod-infra
```

#### `rbac.helpers.enabled`

Set `rbac.helpers.enabled: true` to create admin, editor, and viewer roles for your custom resources.

## Flags

| Flag | Description |
|---|---|
| `--manifests` | Path to the YAML file with the kustomize output (default: `dist/install.yaml`) |
| `--output-dir` | Directory for the chart (default: `dist`) |
| `--force` | Regenerate all files except `Chart.yaml` (see [Regenerate the chart](#regenerate-the-chart)) |

<aside class="note" role="note">
<p class="note-title">Examples</p>

See the example project in [testdata/project-v4-with-plugins](https://github.com/kubernetes-sigs/kubebuilder/tree/book-v4/testdata/project-v4-with-plugins).

</aside>

[alpha-generate]: ../../reference/commands/alpha_generate.md
[alpha-update]: ../../reference/commands/alpha_update.md
