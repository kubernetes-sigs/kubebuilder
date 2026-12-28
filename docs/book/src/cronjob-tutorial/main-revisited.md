# You said something about main?

But first, remember how the guide said to [come back to `main.go`
again](/cronjob-tutorial/empty-main.md)? Take a look and see what has
changed, and what to add.

`newManager()` creates the manager. In `main()`, Kubebuilder registers the CronJob
controller and webhook with that manager before it starts.

{{#literatego ./testdata/project/cmd/main.go}}

*Now* implement the controller.
