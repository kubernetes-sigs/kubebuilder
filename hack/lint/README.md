# Kubebuilder lint rules

Run `make lint` to check the main Go module. It runs golangci-lint and the
project rules. CI runs the project rules through `make verify-lint`.

| Command | What it checks |
| --- | --- |
| `make lint-project-rules` | All project rules, with and without the `integration` build tag |
| `make lint-fix` | Applies golangci-lint fixes, then checks the project rules |
| `go test ./hack/lint/...` | The rules themselves, using example Go programs |

The project rules run through `go vet`. Running golangci-lint alone skips them.

## `testMustUseGinkgo`

Write Go tests as Ginkgo v2 specs with Gomega assertions. Standalone Go tests
run outside the suite, so Ginkgo cannot filter or randomize them along with
the other specs. Reuse the package's existing suite.

```go
// Reported
func TestPluginKey(t *testing.T) {
	if key := plugin.GetPluginKeyForConfig(nil, Plugin{}); key != pluginDeployImage {
		t.Errorf("unexpected key %q", key)
	}
}

// Allowed
var _ = Describe("GetPluginKeyForConfig", func() {
	It("uses the plugin key when the chain is empty", func() {
		Expect(plugin.GetPluginKeyForConfig(nil, Plugin{})).To(Equal(pluginDeployImage))
	})
})
```

Use `DescribeTable` and `Entry` for [table-driven cases](../../pkg/plugins/golang/deploy-image/v1alpha1/plugin_test.go).
In a new package, add a suite entry point in `suite_test.go`. Put setup and
cleanup in Ginkgo hooks. The rule allows `TestXxx(*testing.T)` in a `*_test.go`
file only when it contains these two calls in order.

```go
func TestPlugin(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Plugin Suite")
}
```

This rule applies to Kubebuilder's main Go module. Scaffolded controller and
webhook suites belong to separate modules. They derive their suite context
from `t.Context()` before `RunSpecs` and cancel it in `AfterSuite` before
stopping envtest.

## Tests that use the Kubebuilder binary

These four checks apply to `*_test.go` files. Use the [test context](../../test/e2e/utils/test_context.go)
so each test runs the same binary in its own project directory.

Run `make install` and check that `command -v kubebuilder` points to the binary
you just installed. In a Ginkgo spec, create the test context once and reuse it.

```go
kbc, err := utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
Expect(err).NotTo(HaveOccurred())
DeferCleanup(kbc.Destroy)
Expect(kbc.Prepare()).To(Succeed())
```

### Building Kubebuilder · `testBuildsKubebuilder`

A test that builds its own copy can run a different binary from the one you
installed. The rule checks the targets of `go build`, `go install`, `go run`,
and `gexec.Build`. You can still build a helper by specifying its package.

```go
// Reported in a test under pkg/sub.
exec.Command("go", "build", "-C", "../..", ".")

// Allowed. Build the generated project in the test directory.
Expect(kbc.Make("build")).To(Succeed())
```

The check resolves string constants and relative paths from the test package.
For a test in `pkg/sub`, `../..` points to the Kubebuilder checkout and
`..` points to `pkg`. The `-C` flag changes the starting directory.
For `go run`, the check inspects one package or the leading list of Go files
and ignores arguments passed to the program.

### Looking up the binary · `testFindsKubebuilder`

Use the binary name from the test context. A separate `exec.LookPath` lookup
bypasses the name configured for the test.

```go
// Reported
binary, err := exec.LookPath("kubebuilder")

// Allowed
binary := kbc.BinaryName
```

### Choosing the command name · `testRunsKubebuilderByName`

Pass `util.KubebuilderBinName` to `utils.NewTestContext`. The rule flags
hardcoded names and paths such as `./bin/kubebuilder` in commands.

```go
// Reported
cmd := exec.Command("kubebuilder", "alpha", "generate", "--output-dir", snapshotDir)

// Allowed
Expect(kbc.Regenerate("--output-dir", snapshotDir)).To(Succeed())
```

### Running the command · `testRunsKubebuilderDirectly`

Use a test context method such as `kbc.Init` or `kbc.Regenerate`. If you need
the command output or there is no dedicated method, use `kbc.RunKubebuilder`.
It runs the configured binary in the test project's directory and environment.

```go
// Reported
output, err := exec.Command(kbc.BinaryName, "alpha", "generate", "--help").CombinedOutput()

// Allowed
output, err := kbc.RunKubebuilder("alpha", "generate", "--help")
Expect(err).NotTo(HaveOccurred())
Expect(string(output)).To(ContainSubstring("kubebuilder alpha generate [flags]"))
```

The rule reports `exec.Command` and `exec.CommandContext` calls that create a
Kubebuilder command, even if you later pass it to `kbc.Run`.

## Add a project rule

1. For a test context check, extend [the existing analyzer](test_context.go).
   For an independent check, define a Go analyzer in its own file and register
   it with `unitchecker.Main` in [main.go](main.go).
2. Add reported and allowed cases to a test. See [the test context examples](test_context_test.go).
3. Document the diagnostic name, the reason for the check, and both examples here.
4. Run `go test ./hack/lint/...` and `make lint`.
