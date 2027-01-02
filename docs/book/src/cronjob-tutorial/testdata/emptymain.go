/*
Copyright 2022 The Kubernetes authors.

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
// +kubebuilder:docs-gen:collapse=Apache License

/*

Our package starts out with some basic imports.  Particularly:

- The core [controller-runtime](https://pkg.go.dev/sigs.k8s.io/controller-runtime?tab=doc) library
- The default controller-runtime logging, [Zap](https://pkg.go.dev/go.uber.org/zap) (more on that a bit later)

*/

package main

import (
	"flag"
	"os"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	// +kubebuilder:scaffold:imports
)

/*
Every set of controllers needs a
[*Scheme*](https://book.kubebuilder.io/cronjob-tutorial/gvks.html#err-but-whats-that-scheme-thing),
which provides mappings between Kinds and their corresponding Go types.  We'll
talk a bit more about Kinds when we write our API definition, so just keep this
in mind for later.
*/
var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	// +kubebuilder:scaffold:scheme
}

/*
The scaffold separates manager configuration from startup.
`newManager()` parses the flags, sets up logging and creates the
[manager](https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/manager#Manager).
The manager shares a cache and a client across controllers.

This example shows a subset of the options. The [complete file](./main-revisited.md)
also configures TLS and metrics authentication.
*/

// newManager parses the command-line flags and configures the manager.
func newManager() ctrl.Manager {
	var metricsAddr string
	var enableLeaderElection bool
	var probeAddr string
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	mgrOptions := ctrl.Options{
		Scheme: scheme,
		Metrics: server.Options{
			BindAddress:   metricsAddr,
			SecureServing: true,
		},
		WebhookServer:          webhook.NewServer(webhook.Options{Port: 9443}),
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "80807133.tutorial.kubebuilder.io",
	}

	/*
		By default, the manager watches namespaced resources in all namespaces.
		To limit the cache for every controller that uses it, import
		`"sigs.k8s.io/controller-runtime/pkg/cache"` and insert one of the
		following examples before the call to `ctrl.NewManager`.

		For a single namespace, use its name as the key in `DefaultNamespaces`.

		```go
		namespace := "team-a"
		mgrOptions.Cache = cache.Options{
		    DefaultNamespaces: map[string]cache.Config{
		        namespace: {},
		    },
		}
		```

		For several namespaces, add each namespace to the map.

		```go
		namespaces := []string{"team-a", "team-b"}
		defaultNamespaces := make(map[string]cache.Config)
		for _, ns := range namespaces {
		    defaultNamespaces[ns] = cache.Config{}
		}
		mgrOptions.Cache = cache.Options{
		    DefaultNamespaces: defaultNamespaces,
		}
		```

		Cache settings do not change the permissions of the manager's service account.
		For namespaced resources, grant access with a `Role` and `RoleBinding` in
		each watched namespace. Cluster-scoped resources still need cluster-wide permissions.
		See [manager scope](../reference/manager-scope.md),
		[cache options](https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/cache#Options)
		and [RBAC authorization](https://kubernetes.io/docs/reference/access-authn-authz/rbac/).
	*/

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), mgrOptions)
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	return mgr
}

/*
`main()` registers health checks and starts the manager. The signal handler lets
the manager shut down gracefully when Kubernetes terminates the Pod.
Look for `+kubebuilder:scaffold:builder`. Kubebuilder adds the controller
and webhook registrations here as you create them.
*/
func main() {
	mgr := newManager()

	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}
