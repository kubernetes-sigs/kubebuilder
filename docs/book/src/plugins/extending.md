# Extending Kubebuilder

Kubebuilder provides an extensible architecture to scaffold
projects using plugins. These plugins allow you to customize the CLI
behavior or integrate new features.

## Overview

Kubebuilder’s CLI can be extended through custom plugins, allowing you to:

- Build new scaffolds.
- Enhance existing ones.
- Add new commands and functionality to Kubebuilder’s scaffolding.

This flexibility enables you to create custom project
setups tailored to specific needs.

<aside class="note" role="note">
<p class="note-title">Why use the Kubebuilder style?</p>

Kubebuilder and SDK are both broadly adopted projects which leverage the [controller-runtime][controller-runtime] project. They both allow users to build solutions using the [Operator Pattern][operator-pattern] and follow common standards.

Adopting these standards can bring significant benefits, such as joining forces on maintaining the common standards as the features provided by Kubebuilder and take advantage of the contributions made by the community. This allows you to focus on the specific needs and requirements for your plugin and use-case.

And then, you will also be able to use custom plugins and options currently or in the future which might be provided by these projects, as well as any other that decides to pursue the same standards.

</aside>

## Options to Extend

1. **Build your own CLI with Kubebuilder as a library.** Import Kubebuilder's
   Go packages to choose the commands and plugins your CLI provides.
   For example, [Operator SDK][sdk] combines the [Kustomize plugin][kustomize-plugin]
   with its Ansible and Helm plugins. [Build a CLI that scaffolds a Go project][extending-cli]
   or explore [projects that use Kubebuilder as a library](./extending/library-examples.md).

2. **Run an external plugin with `kubebuilder`.** Write an executable in any
   language and select it with `--plugins` to customize the files Kubebuilder
   generates. [Try the Go plugin that adds Prometheus monitoring][external-plugins]
   or explore [community plugins](./extending/examples.md).

Learn how to [write end-to-end tests for your plugin](./extending/testing-plugins.md)
to run its commands, check the generated files and verify that the controller
runs in a Kubernetes cluster.

[extending-cli]: ./extending/extending_cli_features_and_plugins.md#cli-system
[external-plugins]: ./extending/external-plugins.md#example-cli-commands
[sdk]: https://github.com/operator-framework/operator-sdk
[kustomize-plugin]: ./available/kustomize-v2.md
[controller-runtime]: https://github.com/kubernetes-sigs/controller-runtime
[operator-pattern]: https://kubernetes.io/docs/concepts/extend-kubernetes/operator/