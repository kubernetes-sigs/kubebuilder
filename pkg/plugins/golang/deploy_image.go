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

package golang

import (
	"path"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/stage"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
)

// DeployImagePluginName is the name of the deploy-image plugin.
const DeployImagePluginName = "deploy-image." + DefaultNameQualifier

// DeployImagePluginVersion is the version of the deploy-image plugin.
var DeployImagePluginVersion = plugin.Version{Number: 1, Stage: stage.Alpha}

// DeployImagePluginKey returns the key of the deploy-image plugin.
func DeployImagePluginKey() string {
	return path.Join(DeployImagePluginName, DeployImagePluginVersion.String())
}

// deployImageResources is the part of the deploy-image plugin configuration that lists
// the resources the plugin scaffolded.
type deployImageResources struct {
	Resources []resource.GVK `json:"resources,omitempty"`
}

// HasDeployImageResource reports whether the deploy-image plugin configuration of the
// project lists the resource, domain included, that is, whether deploy-image scaffolded its
// API and controller. A resource of another domain, such as an external API that shares the
// group, version and kind, is a different resource.
// It lives here so that other Go plugins can check it without importing deploy-image.
func HasDeployImageResource(projectConfig config.Config, gvk resource.GVK) bool {
	keys := []string{
		plugin.GetKeyForConfig(projectConfig.GetPluginChain(), DeployImagePluginKey()),
		DeployImagePluginKey(),
	}
	for _, key := range keys {
		pluginConfig := deployImageResources{}
		if err := projectConfig.DecodePluginConfig(key, &pluginConfig); err != nil {
			continue
		}
		for _, scaffolded := range pluginConfig.Resources {
			if scaffolded.IsEqualTo(gvk) {
				return true
			}
		}
	}

	return false
}
