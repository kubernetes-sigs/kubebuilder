# Migrate from `helm/v1-alpha` to `helm/v2-alpha`

Open [`PROJECT`][project-config] and check `cliVersion`, `plugins` and `layout`.

```yaml
cliVersion: 4.16.0
plugins:
  helm.kubebuilder.io/v1-alpha: {}
```

If Helm v1 is your only Helm plugin, `kubebuilder edit --plugins=helm/v2-alpha`
stops before changing any files, even with `--force`. The two versions use
different values and templates. Choose a migration path before using `edit`.

- If `PROJECT` has no `cliVersion`, [migrate manually][manual] or
  [regenerate the project][regenerate] with [`alpha generate`][alpha-generate].
- If `cliVersion` is 4.5.0 or later and only `plugins` lists
  `helm.kubebuilder.io/v1-alpha`, [merge updates][merge] with [`alpha update`][alpha-update].
- If `cliVersion` predates 4.5.0 or `layout` lists Helm v1,
  [regenerate the project][regenerate].

Kubebuilder v4.10 and v4.11 could leave both versions under `plugins`. If your
chart already uses v2, [refresh the chart][refresh]. Kubebuilder warns you and
removes the stale v1 entry from `PROJECT` when the edit succeeds.
If several bundles recorded Helm v2 settings, run `edit` with the bundle
that owns the chart.

If `PROJECT` is missing or incomplete, migrate [manually][manual] or [with AI assistance][ai].

## Merge updates with `alpha update`

1. Commit your changes. Use a fresh clone in a path without spaces.
   The command deletes files that Git ignores.
2. Run the update locally with Kubebuilder v4.17.0 or later. If your changes are
   on a branch other than `main`, check it out and add `--from-branch <branch>`.

   ```sh
   $ kubebuilder alpha update
   ```

   To keep only your [AutoUpdate workflow][autoupdate] unchanged, add
   `--restore-path .github/workflows/auto_update.yml`. Restoring the whole
   directory also keeps the old chart workflow.
3. If the merge stops, resolve any conflicts. Kubebuilder v4.10 through v4.16
   skipped Helm v1 when regenerating projects, so even unedited charts can conflict.
   If `PROJECT` conflicts, keep the v2 entry, remove the v1 entry and retain
   settings for other plugins from your base branch.
   Compare `Chart.yaml` and the workflow with your base branch. Remove obsolete v1 templates such as
   `templates/rbac/role.yaml` and `templates/metrics/metrics-service.yaml`.

   If you want a fresh v2 chart and workflow, run this command **only while
   the merge is stopped**. It replaces the entire chart and workflow, including
   files that Git merged cleanly. Save any uncommitted edits first.

   ```sh
   $ git restore --source=HEAD --staged --worktree -- dist/chart .github/workflows/test-chart.yml
   ```

   Restore any `--restore-path` files from that branch as well.
   If `templates/rbac/manager-role.yaml` conflicts, resolve the Go code,
   `+kubebuilder:rbac` markers and `config/` first. The next step rebuilds
   the role from your markers. Choosing either side of the role conflict
   can drop rules or leave unmatched Helm template directives.
4. [Refresh the chart][refresh] from the merged code without `--force`, even
   after a clean merge. Then [port your chart customizations][customizations]
   from your base branch.

   Check `dist/chart/templates/crd/` for obsolete templates. For v4.5 through
   v4.9, Kubebuilder rebuilds the old chart after generating manifests so Git
   can remove unchanged v1 CRD templates. If a template differs, Kubebuilder
   warns you and keeps the original. Port your changes to the v2 template
   (`crd.enabled`), then remove the v1 file (`crd.enable`).
5. [Verify the migration][verify] and run `git status`.

   - If the merge completed cleanly, stage and commit any changes you made
     on the output branch after `alpha update`.
   - If the merge stopped, stage the resolved and regenerated files, then
     run `git merge --continue`. Rename the temporary branch before you push.

If the original CLI cannot recreate the project, [regenerate it][regenerate].
If generation fails because a CRD has no storage version, [migrate manually][manual].
`PROJECT` does not record manual `+kubebuilder:storageversion` markers. Restore
them in the new project before generating manifests.

## Regenerate the project with `alpha generate`

1. Use Kubebuilder v4.17.0 or later to generate the project in a new directory.

   ```sh
   $ kubebuilder alpha generate --output-dir ../my-project-v2
   ```

   If `plugins` lists `helm.kubebuilder.io/v1-alpha`, Kubebuilder generates a v2
   chart with default settings. If the entry appears only under `layout`, the
   next step creates the chart.
2. In the new project, restore your custom code, API fields, RBAC markers,
   other plugin settings and Makefile targets. [Refresh the chart][refresh],
   then [port your chart customizations][customizations] and [verify the migration][verify].

## Port your chart customizations

Compare the v2 chart with your original chart, even if Git merged the files
cleanly. Kubebuilder cannot infer how your custom values and templates fit
the new chart.

- Merge your custom keys into the v2 `values.yaml`. Keep the v2 defaults and
  update any override files that use renamed keys.
- Bring over the templates that use those keys. Update their `.Values`
  references and helper names. Reapply edits to generated templates after
  refreshing the chart.
- If you use `deploy-image`, keep a single `manager.env` map. Include the
  generated image variables and your custom variables. Git can keep both an
  old list and a new map without reporting a conflict.
- Render the chart with your usual overrides and check that your custom
  resources and settings appear in the output.

## Refresh the chart

Run this command from the migrated project root so the chart includes your
API fields, RBAC rules, and manager environment variables. If you use custom
paths, pass the same `--output-dir` and `--manifests` flags. Rebuild custom
manifests first.

Save any uncommitted template edits before running this command. It keeps
an existing `values.yaml` but rewrites templates generated from manifests.

```sh
$ kubebuilder edit --plugins=helm/v2-alpha
```

Compare `manager.env` with the Deployment and add missing defaults.
Compare the result with your original
chart and workflow. Reapply any missing changes to `Chart.yaml`, values,
templates, and workflow steps.

## Verify the migration

- Check that `PROJECT` lists `helm.kubebuilder.io/v2-alpha` or your bundle's
  v2 key. Remove any remaining Helm v1 entry and check your other plugin settings.
- Compare your Helm targets with the [sample Makefile][makefile].
  Add missing targets and merge duplicate recipes before running Make.
- If you use GitHub Actions, compare [`.github/workflows/test-chart.yml`][chart-workflow]
  with your workflow. Check that it runs `make helm`, makes Helm available on
  `PATH` and lints the correct chart directory.
- Update your [chart values][helm-v2] and overrides. For example, change
  `controllerManager.replicas` to `manager.replicas` and
  `controllerManager.container.image.repository` to `manager.image.repository`.

Run these checks from the project root. If you set `HELM` or `LOCALBIN`,
replace `./bin/helm` with the Helm executable shown by `make -n helm-deploy helm-status`.
Replace `dist/chart` with your chart directory if it differs.

```sh
$ make helm
$ make -n helm-deploy helm-status
$ ./bin/helm lint --strict dist/chart
$ ./bin/helm template my-release dist/chart
```

Check the rendered image and replica count with your usual overrides.

[ai]: ./ai-helpers.md
[alpha-generate]: ../reference/commands/alpha_generate.md
[alpha-update]: ../reference/commands/alpha_update.md
[autoupdate]: ../plugins/available/autoupdate-v1-alpha.md
[chart-workflow]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/testdata/project-v4-with-plugins/.github/workflows/test-chart.yml
[customizations]: #port-your-chart-customizations
[helm-v2]: ../plugins/available/helm-v2-alpha.md
[makefile]: https://github.com/kubernetes-sigs/kubebuilder/blob/master/testdata/project-v4-with-plugins/Makefile
[manual]: ./manual-process.md
[merge]: #merge-updates-with-alpha-update
[project-config]: ../reference/project-config.md
[refresh]: #refresh-the-chart
[regenerate]: #regenerate-the-project-with-alpha-generate
[verify]: #verify-the-migration
