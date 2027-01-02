# Implementing conversion

Create the conversion webhook with `v1` as the hub and `v2` as the spoke.

```bash
kubebuilder create webhook --group batch --version v1 --kind CronJob --conversion --spoke v2
```

Kubebuilder creates a `cronjob_conversion.go` file next to `cronjob_types.go` in each version.
It also adds `// +kubebuilder:storageversion` to the v1 CronJob type.
Keep a single storage version for this resource.

<aside class="note" role="note">
<p class="note-title">Conversion Webhooks and Custom Paths</p>

Unlike defaulting and validation webhooks, conversion webhooks do not support custom paths
via command-line flags. Conversion webhooks use CRD conversion configuration
(`.spec.conversion.webhook.clientConfig.service.path` in the CRD) rather than webhook
marker annotations. The path for conversion webhooks is managed differently and cannot
be customized through kubebuilder flags.
</aside>

## Hub

The `Hub()` method identifies v1 as the hub.

{{#literatego ./testdata/project/api/v1/cronjob_conversion.go}}

## Spoke

Both methods use `spoke` for the v2 receiver.
`ConvertTo` reads the structured schedule from the spoke and writes a cron expression to the v1 hub.
`ConvertFrom` parses the expression from the hub and writes the schedule to the spoke.

{{#literatego ./testdata/project/api/v2/cronjob_conversion.go}}

Now that the conversions are in place, all that is needed is to
wire up main to serve the webhook!
