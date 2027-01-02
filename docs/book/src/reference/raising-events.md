# Creating events

It is often useful to publish *Event* objects from the controller Reconcile function as they allow users or any automated processes to see what is going on with a particular object and respond to them.

 Recent Events for an object can be viewed by running `$ kubectl describe <resource kind> <resource name>`. Also, they can be checked by running `$ kubectl get events`.

<aside class="warning" role="note">
<p class="note-title">Events should be raised in certain circumstances only</p>

Be aware that it is **not** recommended to emit Events for all operations. If authors raise too many events, it brings bad UX experiences for those consuming the solutions on the cluster, and they may find it difficult to filter an actionable event from the cluster. For more information, please take a look at the [Kubernetes APIs convention][Events].

</aside>

## Writing events

Anatomy of an Event:

```go
Eventf(regarding, related runtime.Object, eventtype, reason, action, message string, args ...interface{})
```

- `regarding` is the object this event is about.
- `related` is an optional secondary object related to this event (use `nil` if not applicable).
- `eventtype` is this event type, and is either *Normal* or *Warning*. ([More info][Event-Example])
- `reason` is the reason the controller generates this event. It should be short and unique with `UpperCamelCase` format. The value could appear in *switch* statements by automation. ([More info][Reason-Example])
- `action` is the action that was taken/failed regarding the object.
- `message` is a human-readable description with optional format arguments.



<aside class="note" role="note">
<p class="note-title">Example Usage</p>

Following is an example of a code implementation that raises an Event.

```go
	// The following implementation will raise an event
	r.Recorder.Eventf(cr, nil, corev1.EventTypeWarning, "Deleting", "DeleteCR",
		"Custom Resource %s is being deleted from the namespace %s",
		cr.Name, cr.Namespace)
```

</aside>

### How to be able to raise events

Use the manager to create an [EventRecorder][EventRecorder] for your controller.
Pass it to the reconciler when you register the controller, and grant the
controller permission to create and patch Events.

### Allowing usage of EventRecorder on the controller

Add an `events.EventRecorder` field to the reconciler in `internal/controller`.

```go
import (
    // ...
    "k8s.io/client-go/tools/events"
    // ...
)

// MyKindReconciler reconciles a MyKind object.
type MyKindReconciler struct {
    client.Client
    Scheme *runtime.Scheme
    // Use the recorder supplied by the manager to publish Events.
    Recorder events.EventRecorder
}
```

### Passing the EventRecorder to the controller

In `cmd/main.go`, call `mgr.GetEventRecorder("mykind-controller")` when you set
up the reconciler. The name identifies the controller that reports the Event.

```go
func main() {
    mgr := newManager()

    if err := (&controller.MyKindReconciler{
        Client: mgr.GetClient(),
        Scheme: mgr.GetScheme(),
        // Pass the recorder to the controller alongside the client and scheme.
        Recorder: mgr.GetEventRecorder("mykind-controller"),
    }).SetupWithManager(mgr); err != nil {
        setupLog.Error(err, "Failed to create controller", "controller", "mykind")
        os.Exit(1)
    }
    // +kubebuilder:scaffold:builder

    // ... Register health checks and start the manager.
}
```

### Granting the required permissions

You must also grant the RBAC rules permissions to allow your project to create Events. Therefore, ensure that you add the [RBAC][rbac-markers] into your controller:

```go
// ... Keep the existing RBAC markers.
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile updates the resource and records events.
func (r *MyKindReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    // ... Fetch the resource and record events as shown above.
    return ctrl.Result{}, nil
}
```

And then, run `$ make manifests` to update the rules under `config/rbac/role.yaml`.

[Events]: https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#events
[EventRecorder]: https://pkg.go.dev/k8s.io/client-go/tools/events#EventRecorder
[Event-Example]: https://github.com/kubernetes/api/blob/6c11c9e4685cc62e4ddc8d4aaa824c46150c9148/core/v1/types.go#L6019-L6024
[Reason-Example]: https://github.com/kubernetes/api/blob/6c11c9e4685cc62e4ddc8d4aaa824c46150c9148/core/v1/types.go#L6048
[Message-Example]: https://github.com/kubernetes/api/blob/6c11c9e4685cc62e4ddc8d4aaa824c46150c9148/core/v1/types.go#L6053
[rbac-markers]: ./markers/rbac.md
