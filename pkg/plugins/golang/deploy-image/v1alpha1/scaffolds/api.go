/*
Copyright 2022 The Kubernetes Authors.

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

package scaffolds

import (
	"errors"
	"fmt"
	log "log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/afero"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins"
	kustomizev2scaffolds "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1/scaffolds/internal/templates/api"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1/scaffolds/internal/templates/config/samples"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1/scaffolds/internal/templates/controllers"
	golangv4scaffolds "sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4/scaffolds"
)

var _ plugins.Scaffolder = &apiScaffolder{}

// apiScaffolder contains configuration for generating scaffolding for Go type
// representing the API and controller that implements the behavior for the API.
type apiScaffolder struct {
	config    config.Config
	resource  resource.Resource
	image     string
	command   string
	port      string
	runAsUser string

	// fs is the filesystem that will be used by the scaffolder
	fs machinery.Filesystem
}

// NewDeployImageScaffolder returns a new Scaffolder for declarative
func NewDeployImageScaffolder(cfg config.Config, res resource.Resource, image,
	command, port, runAsUser string,
) plugins.Scaffolder {
	return &apiScaffolder{
		config:    cfg,
		resource:  res,
		image:     image,
		command:   command,
		port:      port,
		runAsUser: runAsUser,
	}
}

// InjectFS implements cmdutil.Scaffolder
func (s *apiScaffolder) InjectFS(fs machinery.Filesystem) {
	s.fs = fs
}

// Scaffold implements cmdutil.Scaffolder
func (s *apiScaffolder) Scaffold() error {
	log.Info("Writing scaffold for you to edit...")

	if err := s.scaffoldCreateAPI(); err != nil {
		return err
	}

	// Define the boilerplate file path
	boilerplatePath := filepath.Join("hack", "boilerplate.go.txt")

	// Load the boilerplate
	boilerplate, err := afero.ReadFile(s.fs.FS, boilerplatePath)
	if err != nil {
		if errors.Is(err, afero.ErrFileNotFound) {
			log.Warn("unable to find boilerplate file. "+
				"This file is used to generate the license header in the project.\n"+
				"Note that controller-gen will also use this. Ensure that you "+
				"add the license file or configure your project accordingly",
				"file_path", boilerplatePath, "error", err)
			boilerplate = []byte("")
		} else {
			return fmt.Errorf("error scaffolding API/controller: failed to load boilerplate: %w", err)
		}
	}

	// Initialize the machinery.Scaffold that will write the files to disk
	scaffold := machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
		machinery.WithBoilerplate(string(boilerplate)),
		machinery.WithResource(&s.resource),
	)

	if err := scaffold.Execute(
		&api.Types{Port: s.port, SkipApplyConfig: s.hasSSAInPackage()},
	); err != nil {
		return fmt.Errorf("error updating APIs: %w", err)
	}

	if err := scaffold.Execute(
		&samples.CRDSample{Port: s.port},
	); err != nil {
		return fmt.Errorf("error updating config/samples: %w", err)
	}

	controller := controllers.Controller{
		ControllerRuntimeVersion: golangv4scaffolds.ControllerRuntimeVersion,
		Port:                     s.port,
		ControllerName:           s.controllerName(),
	}

	if err := scaffold.Execute(
		&controllers.Conditions{},
	); err != nil {
		return fmt.Errorf("error scaffolding controller status reasons: %w", err)
	}

	test := &controllers.ControllerTest{Controller: controller}
	if err := scaffold.Execute(&controller); err != nil {
		return fmt.Errorf("error scaffolding controller: %w", err)
	}

	if err := s.updateControllerCode(controller); err != nil {
		return fmt.Errorf("error updating controller: %w", err)
	}

	if err := scaffold.Execute(test); err != nil {
		return fmt.Errorf("error creating controller/**_controller_test.go: %w", err)
	}

	if err := s.registerOtherTestAPIs(filepath.Join(filepath.Dir(controller.Path), "suite_test.go")); err != nil {
		return fmt.Errorf("error registering APIs in the controller test suite: %w", err)
	}

	return s.addEnvVarIntoManager(controller.ImageEnv())
}

// registerOtherTestAPIs adds the other controllers' APIs to the fresh suite written by go/v4 with force.
func (s *apiScaffolder) registerOtherTestAPIs(path string) error {
	resources, err := s.config.GetResources()
	if err != nil {
		return fmt.Errorf("get project resources: %w", err)
	}
	for _, res := range resources {
		if res.Core || !res.HasController() || res.Path == "" || res.Path == s.resource.Path {
			continue
		}
		if s.config.IsMultiGroup() && res.Group != s.resource.Group {
			continue
		}
		alias := res.ImportAlias()
		if err := util.InsertCodeIfNotExist(path, machinery.NewMarkerFor(path, "imports").String(),
			fmt.Sprintf("\n\t%s %q", alias, res.Path)); err != nil {
			return fmt.Errorf("import %s: %w", res.Path, err)
		}
		if err := util.InsertCodeIfNotExist(path, machinery.NewMarkerFor(path, "scheme").String(),
			fmt.Sprintf("\n\terr = %s.AddToScheme(scheme.Scheme)\n\tExpect(err).NotTo(HaveOccurred())\n", alias)); err != nil {
			return fmt.Errorf("register %s: %w", res.Path, err)
		}
	}
	return nil
}

// controllerName returns the name of the controller to scaffold: the last one the resource records,
// which is the one that --controller-name asked for, or the default one.
func (s *apiScaffolder) controllerName() string {
	names := s.resource.Controllers.GetControllerNames()
	if len(names) == 0 {
		return resource.DefaultControllerName(s.resource.Kind)
	}

	return names[len(names)-1]
}

// hasSSAInPackage checks if another kind in the same group/version has SSA enabled.
func (s *apiScaffolder) hasSSAInPackage() bool {
	resources, err := s.config.GetResources()
	if err != nil {
		return false
	}

	for _, res := range resources {
		if res.GVK == s.resource.GVK {
			continue
		}
		if res.Group == s.resource.Group && res.Version == s.resource.Version &&
			res.API != nil && res.API.SSA {
			return true
		}
	}
	return false
}

// addEnvVarIntoManager keeps the existing value when controllers share an image variable.
func (s *apiScaffolder) addEnvVarIntoManager(name string) error {
	managerPath := filepath.Join("config", "manager", "manager.yaml")
	content, err := os.ReadFile(managerPath)
	if err != nil {
		return fmt.Errorf("read manager manifest: %w", err)
	}
	manager := string(content)
	entry := fmt.Sprintf(envVarTemplate, name, s.image)
	if strings.Contains(manager, "- name: "+name+"\n") {
		if !strings.Contains(manager, entry) {
			log.Warn("keeping the existing image. Use --controller-name to configure a separate image", "variable", name)
		}
		return nil
	}
	if !strings.Contains(manager, "env:") {
		if err = util.InsertCode(managerPath, `name: manager`, "\n        env:"); err != nil {
			return fmt.Errorf("add manager environment: %w", err)
		}
	}

	if err := util.InsertCode(managerPath, "env:", entry); err != nil {
		return fmt.Errorf("add image variable %s to the manager: %w", name, err)
	}
	return nil
}

// scaffoldCreateAPI will reuse the code from the kustomize and base golang
// plugins to do the default scaffolds which an API is created
func (s *apiScaffolder) scaffoldCreateAPI() error {
	if err := s.scaffoldCreateAPIFromGolang(); err != nil {
		return fmt.Errorf("error scaffolding golang files for the new API: %w", err)
	}

	if err := s.scaffoldCreateAPIFromKustomize(); err != nil {
		return fmt.Errorf("error scaffolding kustomize manifests for the new API: %w", err)
	}
	return nil
}

// updateControllerCode will update the code generate on the template to add the Container information
func (s *apiScaffolder) updateControllerCode(controller controllers.Controller) error {
	containerName := controller.ConstantPrefix() + "ContainerName"

	if err := util.ReplaceInFile(
		controller.Path,
		"//TODO: scaffold container",
		fmt.Sprintf(containerTemplate, containerName),
	); err != nil {
		return fmt.Errorf("error scaffolding container in the controller path %q: %w",
			controller.Path, err)
	}

	// Scaffold the command if informed
	if len(s.command) > 0 {
		// TODO: improve it to be an spec in the sample and api instead so that
		// users can change the values
		var res string
		for value := range strings.SplitSeq(s.command, ",") {
			res += fmt.Sprintf(" \"%s\",", strings.TrimSpace(value))
		}
		// remove the latest ,
		res = res[:len(res)-1]
		// remove the first space to not fail in the go fmt ./...
		res = strings.TrimLeft(res, " ")

		if err := util.InsertCode(controller.Path, `SecurityContext: &corev1.SecurityContext{
							RunAsNonRoot:             new(true),
							AllowPrivilegeEscalation: new(false),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{
									"ALL",
								},
							},
						},`, fmt.Sprintf(commandTemplate, res)); err != nil {
			return fmt.Errorf("error scaffolding command in the controller path %q: %w",
				controller.Path, err)
		}
	}

	// Scaffold the port if informed
	if len(s.port) > 0 {
		if err := util.InsertCode(
			controller.Path,
			`SecurityContext: &corev1.SecurityContext{
							RunAsNonRoot:             new(true),
							AllowPrivilegeEscalation: new(false),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{
									"ALL",
								},
							},
						},`,
			fmt.Sprintf(portTemplate, s.resource.Kind, containerName),
		); err != nil {
			return fmt.Errorf("error scaffolding container port in the controller path %q: %w",
				controller.Path,
				err)
		}
	}

	if len(s.runAsUser) > 0 {
		if err := util.InsertCode(
			controller.Path,
			`RunAsNonRoot:             new(true),`,
			fmt.Sprintf(runAsUserTemplate, s.runAsUser),
		); err != nil {
			return fmt.Errorf("error scaffolding user-id in the controller path %q: %w",
				controller.Path, err)
		}
	}

	return nil
}

func (s *apiScaffolder) scaffoldCreateAPIFromKustomize() error {
	kustomizeScaffolder := kustomizev2scaffolds.NewAPIScaffolder(
		s.config,
		s.resource,
		true,
	)

	kustomizeScaffolder.InjectFS(s.fs)

	if err := kustomizeScaffolder.Scaffold(); err != nil {
		return fmt.Errorf("error scaffolding kustomize files for the APIs: %w", err)
	}

	return nil
}

func (s *apiScaffolder) scaffoldCreateAPIFromGolang() error {
	golangV4Scaffolder := golangv4scaffolds.NewAPIScaffolder(s.config,
		s.resource, true)
	golangV4Scaffolder.InjectFS(s.fs)
	if err := golangV4Scaffolder.Scaffold(); err != nil {
		return fmt.Errorf("error scaffolding golang files for the APIs: %v", err)
	}

	return nil
}

const containerTemplate = `Containers: []corev1.Container{{
						Image:           image,
						Name:            %s,
						ImagePullPolicy: corev1.PullIfNotPresent,
						// The API server sets these fields when they are empty. Set them, so that a reconcile with
						// nothing to change does not update the Deployment.
						TerminationMessagePath:   corev1.TerminationMessagePathDefault,
						TerminationMessagePolicy: corev1.TerminationMessageReadFile,
						// Ensure restrictive context for the container
						// More info: https://kubernetes.io/docs/concepts/security/pod-security-standards/#restricted
						SecurityContext: &corev1.SecurityContext{
							RunAsNonRoot:             new(true),
							AllowPrivilegeEscalation: new(false),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{
									"ALL",
								},
							},
						},
					}}`

const runAsUserTemplate = `
							RunAsUser:                new(int64(%s)),`

const commandTemplate = `
						Command: []string{%s},`

const portTemplate = `
						Ports: []corev1.ContainerPort{{
							ContainerPort: cr%s.Spec.ContainerPort,
							Name:          %s,
							Protocol:      corev1.ProtocolTCP,
						}},`

// envVarTemplate writes the image as a quoted string, so that YAML does not read an image such as
// [fd00::1]:5000/busybox:v1 as a list.
const envVarTemplate = `
        - name: %s
          value: %q`
