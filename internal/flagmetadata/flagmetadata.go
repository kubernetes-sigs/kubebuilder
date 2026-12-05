/*
Copyright 2026 The Kubernetes Authors.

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

// Package flagmetadata holds flag annotations shared by the CLI and the
// external plugin support. They are not part of the external plugin protocol.
package flagmetadata

// ExternalPluginFallback marks a flag that an external plugin bound with a
// guessed type because it did not answer the flags request. When another
// plugin in the chain declares the same flag, the declared flag is kept.
const ExternalPluginFallback = "kubebuilder.io/external-plugin-fallback-flag"
