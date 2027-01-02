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

Run the same command after you change your project. The plugin creates missing files
and regenerates the resource templates from the Kustomize output.

The plugin never overwrites `Chart.yaml`. Unless you pass `--force`, it also keeps your edits
to the following files.

- `values.yaml`
- `.helmignore`
- `templates/NOTES.txt`
- `templates/_helpers.tpl`
- `templates/_labels.tpl`
- `templates/_manager-env.tpl`
- `templates/prometheus/controller-manager-metrics-monitor.yaml`
- `templates/network-policy/allow-metrics-traffic.yaml`
- `templates/network-policy/allow-webhook-traffic.yaml`
- `.github/workflows/test-chart.yml`

The plugin keeps the ServiceMonitor and NetworkPolicy files only when it adds them as defaults. When
your kustomize output has a ServiceMonitor or a NetworkPolicy, the plugin converts it and regenerates
its file on every run.

Each run updates the manager's `envFrom` entries from your manifests. For Secrets and
ConfigMaps that the chart creates, `env` and `envFrom` use the names for the Helm release.

To refresh a single file, move it outside the chart and run the command again
without `--force`. Reapply any edits you want to keep.

To regenerate all the files listed above, back up your edits and use `--force`.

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
    ├── _manager-env.tpl         # Manager environment
    ├── _labels.tpl              # Helpers for labels and annotations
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

The plugin adds default templates for the metrics Service, ServiceMonitor and NetworkPolicies
when the kustomize output omits them.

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

The plugin copies the affinity and topology spread constraints of the manager pods from `config/` to
`manager.affinity` and `manager.topologySpreadConstraints`. The chart renders these two values as
templates, so:

- A pod selector on `app.kubernetes.io/name` follows `nameOverride`, and the manager namespace in a
  term follows the release namespace. The plugin writes both as template text, such as
  `'{{ include "<chart>.name" . }}'`.
- You can use template text in your own values for these two options.
- A `namespaceSelector` and a node affinity keep the values of `config/`, because they select
  namespaces and nodes, which the chart does not create.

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

To install only the CRDs and RBAC, turn off the manager and the optional components. This does not
work when your CRDs use a conversion webhook (see below):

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
NetworkPolicy, and the container port named `webhook-server` or `webhook`. It also passes
`--webhook-port=-1` to [turn off the webhook server](#webhook-port). Similarly,
`metrics.enabled=false` passes `--metrics-bind-address=0`.

Charts with CRD conversion webhooks fail to render with `webhook.enabled=false`, because the API
server needs the webhook Service to convert custom resources.

### Extra volumes

The plugin moves the manager volumes and volume mounts from your kustomize output to
`manager.extraVolumes` and `manager.extraVolumeMounts` in `values.yaml`. Edit these lists to add
more volumes at install time.

The certificate volumes, `webhook-certs` and `metrics-certs`, are not in these lists. The chart
mounts them when `certManager.enabled` is `true` and the webhook or the secure metrics endpoint is on.

### Metrics

Use `metrics.enabled` to turn metrics on or off without regenerating the chart.
Metrics are off by default if the Kustomize output omits the metrics Service or the
manager's last `--metrics-bind-address` value is `0`.

To expose metrics and create a ServiceMonitor, install the Prometheus Operator CRDs in the
cluster and put these settings in `release.yaml`.

```yaml
metrics:
  enabled: true
prometheus:
  enabled: true
networkPolicy:
  enabled: true
```

```bash
helm upgrade --install my-release ./dist/chart -f release.yaml
```

Set `prometheus.enabled=false` to stop creating the ServiceMonitor while keeping the metrics
endpoint. Set `metrics.enabled=false` to turn off the endpoint, its Service, the ServiceMonitor
and the metrics NetworkPolicy together. If you enable the [metrics NetworkPolicy](#networkpolicy),
label the namespace that scrapes metrics.

If the plugin cannot select the manager pods by label, you can still install the chart with
metrics disabled. To enable metrics, update `config/` and regenerate the chart.

- If the manager pods have no labels, add a label that identifies them to the pod template.
- If the Deployment selector relies on an absent label, such as `tier DoesNotExist`, define
  a Service that selects the manager pods by another label. Do the same if selectors exclude
  both `app.kubernetes.io/name` and `app.kubernetes.io/instance`, leaving only
  `control-plane: controller-manager`. Name the Service `metrics-service` or use a name
  ending in `-metrics-service`.

`metrics.port` (default: the port in your manifests, `8443` for a scaffolded project) sets the port
of the metrics endpoint. The chart uses it for the manager `--metrics-bind-address` argument, the
metrics Service `port` and `targetPort`, and the metrics NetworkPolicy. If your manager does not pass
`--metrics-bind-address`, the chart adds it.

```bash
helm install my-operator ./dist/chart --set metrics.port=8444
```

`metrics.secure` defaults to the manager's last `--metrics-secure` value, or `true` if the flag
is absent. When you set `metrics.secure=false`, the chart passes `--metrics-secure=false` to
the manager.

- `true`: the endpoint and the ServiceMonitor use HTTPS, and the endpoint requires
  authentication. The chart creates the `metrics-auth-role` and `metrics-reader` ClusterRoles.
  With `certManager.enabled=true`, cert-manager issues the TLS certificate.
- `false`: the endpoint and the ServiceMonitor use HTTP, without authentication.

If you supply a custom ServiceMonitor in `config/`, changing `metrics.secure` updates an
endpoint's `port` or `scheme` only when that field is `http` or `https`. For ports named
`http` or `https`, the chart also sets `scheme` if you omit it. For other port names, set
`scheme` explicitly. Configure authentication and TLS before switching to HTTPS.
`metrics.secure` does not add credentials or a trusted CA to a custom ServiceMonitor.

### Webhook port

Use `webhook.enabled` to turn the webhook server on or off. Set `webhook.port` to change
the port it listens on. The chart uses the port from your manifests or defaults to `9443`.

To enable the webhook server on port `9444`, set both values when you install the chart.

```bash
helm install my-operator ./dist/chart --set webhook.enabled=true,webhook.port=9444
```

In this example, the webhook Service forwards traffic from its default port (`443`) to port
`9444` on the manager pod. The webhook [NetworkPolicy](#networkpolicy), if enabled, allows
traffic to port `9444`.

If the manager specifies a negative `--webhook-port`, Kubebuilder sets `webhook.enabled`
to `false` in the generated `values.yaml`. Changing the port alone does not enable the server.
If your CRDs use a conversion webhook, you must set `webhook.enabled` to `true`.

<aside class="note" role="note">
<p class="note-title">Webhook ports in controller-runtime</p>

Starting with [controller-runtime v0.25.0][webhook-port-release], any negative value for
`--webhook-port`, such as `-1`, [disables the webhook server](../../reference/webhook-overview.md#disabling-the-webhook-server).
Setting `--webhook-port=0` selects the default port (`9443`).

Earlier releases also use port `9443` for negative values. With `webhook.enabled=false`,
the manager can fail to start because the chart omits the webhook certificate.

</aside>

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
  sends traffic to the pod before the manager is ready.
- Host: the kubelet sends probes to the pod IP. Leave the host empty or use one that covers the pod
  IP, such as `0.0.0.0`. The probes cannot reach a loopback host, such as `localhost` or `127.0.0.1`.

### Manager container

When it generates the chart, the plugin applies the `manager` values, such as `manager.image` and
`manager.args`, to one container of the manager Deployment. It finds that container in this order:

1. The container named by the `kubectl.kubernetes.io/default-container` annotation on the pod
   template, where kubectl reads it, if the pod has that container. Kubebuilder scaffolds this
   annotation.
2. The container named `manager`.
3. The first container, which is also the one kubectl uses when no annotation names another.

The plugin does not read the annotation on the Deployment's own metadata, because kubectl does not
read it there. It logs a warning when only the Deployment has it.

When your manifests have more than one Deployment, only the manager Deployment gets the `manager`
values. The plugin finds it by the `control-plane: controller-manager` label, then by the
`default-container` annotation, a container named `manager`, or `controller-manager` in its name.

A value for that annotation in `manager.annotations` or `manager.pod.annotations` changes only the
rendered annotation. It does not change which container the plugin applies the values to.

### Manager environment variables

The plugin writes the manager's environment variables to `manager.env` in `values.yaml`.
Run `helm show values ./dist/chart` to see the defaults. If the manager has no variables,
the file shows a commented example.

Regenerating the chart keeps your existing `values.yaml`. To refresh the defaults from
`config/`, back up your changes before you [regenerate the chart](#regenerate-the-chart) with `--force`.

#### Add or override a variable

Set one variable by name. For example, if your chart sets `MEMCACHED_IMAGE`, change
the image on an existing release and keep the other release settings.

```bash
$ helm upgrade my-release ./dist/chart --namespace my-project-system \
  --reuse-values --set-string manager.env.MEMCACHED_IMAGE=memcached:1.6.27
```

You can make the same change in a separate file named `release.yaml`.

```yaml
manager:
  env:
    MEMCACHED_IMAGE: "memcached:1.6.27"
```

Apply the file and add `LOG_LEVEL` in the same command.

```bash
$ helm upgrade my-release ./dist/chart --namespace my-project-system \
  --reuse-values -f release.yaml --set manager.env.LOG_LEVEL=debug
```

Helm keeps the other variables, including any that use `valueFrom`.
Use `--set-string` to keep leading zeros or large numbers. Quote keys such as `"ON"` and
`"Y"` in YAML so Helm reads them as names.

#### Reference another variable

Kubernetes [expands references](https://kubernetes.io/docs/tasks/inject-data-application/define-interdependent-environment-variables/)
to earlier variables in the container's `env` list. The chart lists plain values and
`valueFrom` sources first, then orders the remaining variables by their dependencies.
When several variables are ready, the chart picks the first one alphabetically.

For example, the chart places `POD_NAME` before `OTEL_RESOURCE_ATTRIBUTES` so Kubernetes
can substitute the pod name.

```yaml
manager:
  env:
    POD_NAME:
      fieldRef:
        fieldPath: metadata.name
    OTEL_RESOURCE_ATTRIBUTES: "k8s.pod.name=$(POD_NAME)"
```

References can form a chain. If `HOST` is `$(BASE)` and `API_URL` is `https://$(HOST)`,
the chart lists `BASE`, `HOST`, then `API_URL`. Use `$$(NAME)` for a literal `$(NAME)`.

Avoid circular references. The chart lists variables in a cycle and those that depend
on it last, in name order. Kubernetes can leave unresolved references as literal text.

#### Use a Secret or ConfigMap

Put a [Kubernetes environment variable source](https://kubernetes.io/docs/reference/kubernetes-api/core/pod-v1/)
under the variable name. The chart adds `valueFrom`. For example, read `TOKEN` from the
`credentials` Secret in the release namespace.

```yaml
manager:
  env:
    TOKEN:
      secretKeyRef:
        name: credentials
        key: token
```

Helm [merges maps](https://helm.sh/docs/chart_template_guide/values_files/).
To read `WATCH_NAMESPACE` from a ConfigMap, clear the existing `fieldRef` in the same file.

```yaml
manager:
  env:
    WATCH_NAMESPACE:
      fieldRef: null
      configMapKeyRef:
        name: settings
        key: namespace
```

To set a namespace directly, use `--set manager.env.WATCH_NAMESPACE=team-a`.
Helm can warn about the change in type. Check that the manager has permission to watch that namespace.

#### How to unset a variable

Set the variable to `null`. For example, `--set manager.env.LOG_LEVEL=null` removes
`LOG_LEVEL` from the manager's `env` list. An empty string keeps the variable.
If a ConfigMap or Secret also supplies the name through `envFrom`, its value can become visible.

Use `--set manager.env=null` to clear the list only if the manager can run without those
variables. A manager generated with `--namespaced` requires `WATCH_NAMESPACE`.

If this chart is a dependency, some Helm versions ignore `null` in the parent chart's
`values.yaml`. Pass the override with `-f` or `--set` instead. For example, for a dependency
named `operator`, use `--set operator.manager.env.LOG_LEVEL=null`.

<aside class="warning" role="note">
<p class="note-title">Reusing values can keep a variable</p>

With `--reuse-values`, Helm can keep a previous setting even when you pass `null`.
With `--reset-then-reuse-values`, Helm can restore the chart default.

</aside>

To remove a variable on upgrade, put **all** settings you want to keep in `release.yaml`,
including the manager image. Preview the change, then upgrade with `--reset-values`.

```bash
$ helm template my-release ./dist/chart --namespace my-project-system \
  -f release.yaml --set manager.env.LOG_LEVEL=null
$ helm upgrade my-release ./dist/chart --namespace my-project-system \
  --reset-values -f release.yaml --set manager.env.LOG_LEVEL=null
```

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

In `config/`, use `--name=value` for custom flags that take a value. The plugin stops reading
flags at `--` or the first positional argument, just like the scaffolded manager.

Do not add `--metrics-bind-address`, `--metrics-secure`, `--webhook-port`, or
`--health-probe-bind-address` to `manager.args`. Set `metrics.port`, `metrics.secure`,
`webhook.port`, or `manager.healthProbeBindAddress` instead. The chart sets these flags from those
values, so adding one can pass it twice, and the Service, NetworkPolicy, and probes can then target
the wrong port.

### Sidecar ports

Manager port settings apply only to the selected [manager container](#manager-container).
Sidecars keep their own ports, probes, and bind-address arguments, even when they use
the same flag or port names as the manager.

### NetworkPolicy

Set `networkPolicy.enabled: true` to install NetworkPolicy resources for the manager pod:

```bash
helm install my-release ./dist/chart --set networkPolicy.enabled=true
```

If the kustomize output has `NetworkPolicy` resources, the plugin converts them and sets
`networkPolicy.enabled: true`. Edit those policies in `config/network-policy/`, because the plugin
regenerates them. Otherwise, the plugin adds a default metrics policy and, if the project has
webhooks, a default webhook policy.

The metrics policy renders only when `metrics.enabled` is also `true`. It allows ingress only from
pods in namespaces with the label `metrics: enabled`. Label each namespace that scrapes metrics:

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
| Manager pods | `manager.pod.labels` | `manager.pod.annotations` |
| The ServiceAccount the manager runs as | `serviceAccount.labels` | `serviceAccount.annotations` |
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

#### How the chart merges labels and annotations

The chart builds each labels map in three steps. A later step replaces the same key from an earlier
one:

1. The labels that Helm recommends: `app.kubernetes.io/managed-by`, `app.kubernetes.io/name`,
   `app.kubernetes.io/instance`, and `helm.sh/chart`.
2. The labels from your manifests in `config/`. The plugin does not keep the
   `app.kubernetes.io/managed-by: kustomize` and `app.kubernetes.io/name: <project>` labels that
   kustomize adds, so the Helm values of these labels stay.
3. The labels from the values.

Annotations use steps 2 and 3. A key set to `null` in the values changes nothing: the value from
`config/` or from the chart stays.

For example, when `config/` sets `example.com/team: platform` on the Deployment:

```yaml
manager:
  labels:
    example.com/team: payments  # Replaces platform
    example.com/tier: backend   # Adds a label
```

#### Keys the chart controls

| Key | Option | What happens when you set it |
|---|---|---|
| A label that a selector uses to find the manager pods, by default `app.kubernetes.io/name` and `control-plane` | `manager.pod.labels` | The render fails with an error that names the label. Remove the label from the values. |
| `helm.sh/resource-policy` | `crd.annotations` | The value replaces it. Without a value, the chart sets it only when `crd.keep` is `true`. |
| `cert-manager.io/inject-ca-from` | `crd.annotations` | The value replaces it. Without a value, the chart keeps the annotation from `config/`, which a CRD with a conversion webhook has, only when `certManager.enabled` is `true`. |
| `kubectl.kubernetes.io/default-container` | `manager.annotations`, `manager.pod.annotations` | The value replaces the annotation only. See [Manager container](#manager-container). |

The chart protects the selector labels because Kubernetes does not allow changing the selector of a
Deployment, and the other selectors would stop matching the pods:

- The selectors are the Deployment's own selector, and the selector of each resource in your
  manifests that matches the manager pods, such as a Service, a NetworkPolicy, or a
  PodDisruptionBudget.
- The chart does not read the peers of a NetworkPolicy (`ingress.from`, `egress.to`), pod affinity
  terms, or topology spread constraints. If you set another label that one of them uses in
  `manager.pod.labels`, update it there too.
- When one of these selectors, or the selector of another workload, excludes a Helm label with
  `DoesNotExist` or `NotIn`, the pods it selects do not get that label, so the selector still
  matches them.

#### Value formats

- Every label and annotation value must be a string, and renders as a quoted string.
- A value that is not a string fails the render. The error names the key and the value, and says how to fix it.
  This covers a number, a boolean, a map, and a list.
- A labels or annotations option, such as `manager.labels`, must be a map. Any other value fails the
  render. With `--set`, name the key: `--set manager.labels.team=deck`.
- A label or annotation in your manifests that Kubernetes does not accept stops the chart generation
  with an error that names the resource and the entry: a value that is not a string, such as a number
  without quotes in a file you pass with `--manifests`, or a key with `{{ }}` text.
- With `--set`, quote the argument and escape the dots in the key:
  `--set 'serviceAccount.annotations.eks\.amazonaws\.com/role-arn=VALUE'`. Without the escapes, Helm
  reads the key as a map, which fails the render.

<aside class="note" role="note">
<p class="note-title">Quote values that look like numbers or booleans</p>

Kubernetes accepts only strings as label and annotation values. The API server rejects
`example.com/version: 1.10` in a plain manifest, because `1.10` without quotes is a number.

A chart could turn the number into text, but the text would be wrong. YAML reads `1.10`, `007`, and
`no` without quotes as a number or a boolean. Helm reads the values before the chart renders, so the
chart receives `1.1`, `7`, and `false`. The text you typed is gone, and the chart cannot restore it.

So the chart fails the render instead of changing your text:

```text
the label or annotation "example.com/version" must be a string, but got 1.1. Quote the value, or
use --set-string. With --set, escape the dots in the key, such as example\.com/team
```

Quote the value in a values file:

```yaml
manager:
  labels:
    example.com/version: "1.10"
    example.com/build: "007"
    example.com/canary: "no"
```

On the command line, use `--set-string` instead of `--set`:

```bash
helm install my-operator ./dist/chart --set-string 'manager.labels.example\.com/build=7'
```

</aside>

#### StatefulSet volume claim templates

The `volumeClaimTemplates` of a StatefulSet stay as `config/` has them and do not get the Helm labels,
because Kubernetes does not allow changing a claim template.

#### Selectors and `nameOverride`

With `nameOverride`, the `app.kubernetes.io/name` value follows the chart name in every label and in
every selector of the objects that the chart creates, in both the `matchLabels` and the
`matchExpressions` form, whatever namespaces the selector reaches. This includes NetworkPolicy peers,
pod affinity terms, topology spread constraints, and the aggregation rule of a ClusterRole.

The name keeps the value of `config/` only where the chart cannot or must not change it:

| Where | Why |
|---|---|
| `namespaceSelector`, `nodeSelector`, and node affinity | They select namespaces and nodes, which the chart does not create. |
| The `selector` of a PersistentVolumeClaim or of a claim template | It selects volumes, which the chart does not create. |
| The labels of StatefulSet `volumeClaimTemplates` | Kubernetes does not allow changing them. |
| The selector of a workload whose pods have another name label | The selector must keep matching its pods. |

Keep `nameOverride` short. A label value has at most 63 characters, so the chart cuts the name to
fit, and keeps a suffix such as `-webhook` whole.

Set `nameOverride` before you install a release. If you change it later:

- If the resource names change, Helm creates the new resources and removes the old ones. This is
  the case without `fullnameOverride`, unless the release name contains both the old and the new
  name.
- If the resource names stay the same, as with `fullnameOverride`, only the Deployment selector
  changes. Kubernetes does not allow changing the selector of a Deployment, so the upgrade fails.
  Uninstall the release and install it again.

To see what a change does, compare the output of `helm template` before and after it.

If the selector of the manager Deployment excludes a name with `NotIn`, a `nameOverride` that gives
the manager pods that name fails the render with an error. Kubernetes rejects a Deployment whose
selector does not match its pods.

<aside class="warning" role="note">
<p class="note-title">Overriding the Helm labels</p>

Helm and other tools read the Helm labels, so change them only when you know which tools use them:

- Helm sets `app.kubernetes.io/managed-by: Helm` on each resource it installs, upgrades, or rolls
  back. A value for this label shows in `helm template`, but not on those resources in the cluster.
  It does reach the pods, which Helm does not label.
- Argo CD can track resources by the `app.kubernetes.io/instance` label.

</aside>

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

These options apply to the ServiceAccount the manager runs as: the one its pod spec names, or the
`controller-manager` ServiceAccount that Kubebuilder scaffolds. The chart names any other
ServiceAccount in your manifests like every other resource, with the release prefix, so the
bindings and workloads that use it still match. The `serviceAccount` values do not apply to it.

| `serviceAccount.enabled` | `serviceAccount.name` | ServiceAccount created | Name used |
|---|---|---|---|
| `true` (default) | Ignored | Yes | `<fullname>-controller-manager` |
| `false` | Set | No | The name you set |
| `false` | `default` | No | The namespace default ServiceAccount |
| `false` | Not set | No | The chart fails to render |

The full name is usually `<release>-<chart>`, and follows `nameOverride` and `fullnameOverride`.
The generated name is truncated to 63 characters. A name that you set is used as is.

<aside class="warning" role="note">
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
    "manager-role": "infrastructure"
    "manager-rolebinding": "infrastructure"
```

To deploy to another namespace, override the entries in a values file:

```yaml
# custom-values.yaml
rbac:
  roleNamespaces:
    "manager-role": "prod-infra"
    "manager-rolebinding": "prod-infra"
```

```bash
helm install my-operator ./dist/chart -f custom-values.yaml
```

Or with `--set`:

```bash
helm install my-operator ./dist/chart \
  --set rbac.roleNamespaces.manager-role=prod-infra \
  --set rbac.roleNamespaces.manager-rolebinding=prod-infra
```

<aside class="note" role="note">
<p class="note-title">One namespace for each Role name</p>

The key does not include the namespace. When your markers name more than one namespace,
controller-gen writes a Role with the same name in each, and only one of them gets a key. The others
keep the namespace from `config/`.

</aside>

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

See the example project in [testdata/project-v4-with-plugins](https://github.com/kubernetes-sigs/kubebuilder/tree/master/testdata/project-v4-with-plugins).

</aside>

[alpha-generate]: ../../reference/commands/alpha_generate.md
[alpha-update]: ../../reference/commands/alpha_update.md
[webhook-port-release]: https://github.com/kubernetes-sigs/controller-runtime/releases/tag/v0.25.0
