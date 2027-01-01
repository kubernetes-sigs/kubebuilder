# License header

## What is it?

Kubebuilder creates a file at `hack/boilerplate.go.txt` that contains your license header. This header is automatically added to all generated Go files.

The boilerplate file is used by:
- Kubebuilder when creating new files (`create api`, `create webhook`, etc.)
- `controller-gen` when generating code (DeepCopy methods, etc.)
- `make generate` and `make manifests` commands

By default, Kubebuilder uses the Apache 2.0 license and [omits the year][copyright-year].
The default notice is `Copyright.` Use `--owner "Example Co"` to generate `Copyright Example Co.` instead.

<aside class="warning" role="note">
<p class="note-title">Boilerplate is a Template</p>

`hack/boilerplate.go.txt` is a **template** used when generating or regenerating files. Changing this file does **not** automatically update existing files.

**To apply changes to existing files:**
- Run `make generate && make manifests` to update generated code
- Run `kubebuilder alpha generate` to regenerate the entire project
- Or create new files - they'll use the updated template

</aside>

## How to customize

### Option 1: Use built-in licenses

Use the `--license` flag during initialization or to update an existing project:

```bash
# During initialization
kubebuilder init --domain example.com --license apache2 --owner "Your Name"

# After initialization (update existing project)
kubebuilder edit --license apache2 --owner "Your Company"
```

Available license values:
- `apache2` - Apache 2.0 License (default)
- `copyright` - Copyright notice only (no license text)
- `none` - No license header

### Option 2: Use a custom license file

Provide your own license header from a file. Kubebuilder reads the content from your file and copies it to `hack/boilerplate.go.txt`:

```bash
# During initialization
kubebuilder init --domain example.com --license-file ./my-header.txt

# After initialization
kubebuilder edit --license-file ./my-header.txt
```

**How it works:**
1. Kubebuilder reads your custom license file (can be any path)
2. Copies the content to `hack/boilerplate.go.txt`

<aside class="note" role="note">
<p class="note-title">License File Override</p>

During initialization, `--license-file` takes precedence over `--license`.
When editing a project, use `--license none` to remove the header and
`--license-file` in a separate command to restore it.

</aside>

Use this when you need:
- A license not available in the built-in templates
- A specific company license format
- Custom copyright notices

### Option 3: Edit the file directly

After initialization, you can edit `hack/boilerplate.go.txt` directly:

```bash
vim hack/boilerplate.go.txt
```

## Custom license file format

Your custom license file must include Go comment delimiters (`/*` and `*/`).

**Example** (`my-license-header.txt`):

```go
/*
Copyright Your Company Name.

Licensed under the MIT License.
See LICENSE file in the project root for full license text.
*/
```

## Applying license changes to existing files

After updating `hack/boilerplate.go.txt`, choose how to apply the changes:

**Regenerate Generated Code (Recommended):**
```bash
make generate  # Update DeepCopy methods
make manifests # Update CRDs, RBAC, webhooks
```
This updates generated code but keeps your hand-written files unchanged.

**Regenerate Entire Project:**
```bash
kubebuilder alpha generate
```
<aside class="warning" role="note">
<p class="note-title">Commit First</p>

This overwrites all scaffolded files. Commit your changes before running.

</aside>

**New Files Only:**
New files will automatically use the updated template:
```bash
kubebuilder create api --group myapp --version v1 --kind MyNewKind
```

**Manual Updates:**
For hand-written files, manually update headers using `hack/boilerplate.go.txt` as a reference.

## How it is used

`hack/boilerplate.go.txt` is used when generating or regenerating files:

- `kubebuilder create api` and `create webhook` - new files
- `make generate` - DeepCopy methods, etc.
- `make manifests` - Go apply configurations for APIs that use Server-Side Apply
- `kubebuilder alpha generate` - entire project

`kubebuilder edit --license none` removes the header file and the `headerFile`
arguments from the scaffolded Makefile. Choosing a built-in license or using
`kubebuilder edit --license-file` restores them.

## Examples

### Example 1: Apache 2.0 License (Default)

Use the built-in Apache 2.0 license:

```bash
kubebuilder init --domain example.com --license apache2 --owner "Your Company"
```

This generates:

```go
/*
Copyright Your Company.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
```

### Example 2: Copyright Only

Use the built-in `copyright` license for just a copyright notice:

```bash
kubebuilder init --domain example.com --license copyright --owner "Your Company"
```

This generates:

```go
/*
Copyright Your Company.
*/
```

### Example 3: Custom License (MIT)

For licenses not built-in, create a custom file `mit-header.txt`:

```go
/*
Copyright Your Name.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
*/
```

Then initialize your project:

```bash
kubebuilder init --domain example.com --license-file ./mit-header.txt
```

**What happens:**
1. Kubebuilder reads the content from `./mit-header.txt`
2. Creates `hack/boilerplate.go.txt` with that content
3. `hack/boilerplate.go.txt` becomes the source of truth for all generated files

## FAQ

### Why does Kubebuilder omit the year?

Kubebuilder omits `YEAR` from the built-in headers so that regenerating
unchanged code in January does not change copyright notices or break CI checks.
[Kubernetes also removed the year from generated files][kubernetes-year].

The scaffolded Makefile still passes `YEAR` to the DeepCopy generator for
compatibility with existing projects. The value has no effect on the default
header. `kubebuilder alpha generate` reuses your project's `hack/boilerplate.go.txt`.
Commit this file before running `kubebuilder alpha update` so the updater
can read it from the source branch.

### How do I include a copyright year?

In `hack/boilerplate.go.txt` or the file you pass to `--license-file`, put
a space before `YEAR` so the DeepCopy generator recognizes it. Keep any
existing license text.

```go
/*
Copyright YEAR Your Company.
*/
```

Kubebuilder replaces `YEAR` with the current year when it creates files.
[`controller-gen` handles years differently across generators][controller-gen-year].
If the `generate` target passes `year=$(YEAR)` to `controller-gen`, run
`make generate` to use the default year or `make generate YEAR=2025` to
set the year for DeepCopy files only. The Server-Side Apply generator uses
the current year regardless of this setting.

### How do I stop annual changes in an existing project?

Remove `YEAR` from `hack/boilerplate.go.txt` or replace it with a fixed year.
For example, change `Copyright YEAR.` to `Copyright.` if no owner is specified.
Run `make generate` and `make manifests` to refresh generated files.
You can leave the Makefile unchanged.

## Related

- [Good Practices](./good-practices.md) - Best practices for project structure
- [Generating CRDs](./generating-crd.md) - How to generate CRDs
- [controller-gen CLI](./controller-gen.md) - Details on code generation

[copyright-year]: #why-does-kubebuilder-omit-the-year
[kubernetes-year]: https://github.com/kubernetes/kubernetes/pull/59172
[controller-gen-year]: https://github.com/kubernetes-sigs/controller-tools/issues/1371
