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

package scaffolds

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"sigs.k8s.io/yaml"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1/scaffolds/internal/templates/api"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/deploy-image/v1alpha1/scaffolds/internal/templates/controllers"
)

// memcachedResource returns the resource that the template tests scaffold.
func memcachedResource() resource.Resource {
	return resource.Resource{
		GVK: resource.GVK{
			Group:   "example.com",
			Domain:  "test.io",
			Version: "v1alpha1",
			Kind:    "Memcached",
		},
		Plural: "memcacheds",
		API:    &resource.API{CRDVersion: "v1", Namespaced: true},
	}
}

var _ = Describe("Types template", func() {
	scaffoldTypes := func(skipApplyConfig bool) string {
		res := memcachedResource()
		cfg := cfgv3.New()
		Expect(cfg.SetRepository("sigs.k8s.io/kubebuilder/test")).To(Succeed())

		fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
		scaffold := machinery.NewScaffold(fs,
			machinery.WithConfig(cfg),
			machinery.WithBoilerplate("/* boilerplate */"),
			machinery.WithResource(&res),
		)
		Expect(scaffold.Execute(&api.Types{Port: "11211", SkipApplyConfig: skipApplyConfig})).To(Succeed())

		typesPath := filepath.Join("api", res.Version, strings.ToLower(res.Kind)+"_types.go")
		content, err := afero.ReadFile(fs.FS, typesPath)
		Expect(err).NotTo(HaveOccurred())
		return string(content)
	}

	It("should scaffold the opt-out marker when another kind in the package has SSA enabled", func() {
		Expect(scaffoldTypes(true)).To(ContainSubstring("// +kubebuilder:ac:generate=false"))
	})

	It("should scaffold no SSA markers when the project does not use SSA", func() {
		Expect(scaffoldTypes(false)).NotTo(ContainSubstring("+kubebuilder:ac:generate"))
	})
})

var _ = Describe("Controller template", func() {
	It("should let Ginkgo supply a fresh context when cleaning up resources", func() {
		res := memcachedResource()
		res.Path = "sigs.k8s.io/kubebuilder/test/api/v1alpha1"
		fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
		scaffold := machinery.NewScaffold(fs, machinery.WithConfig(cfgv3.New()), machinery.WithResource(&res))
		test := &controllers.ControllerTest{}
		Expect(scaffold.Execute(test)).To(Succeed())

		content, err := afero.ReadFile(fs.FS, test.GetPath())
		Expect(err).NotTo(HaveOccurred())
		Expect(string(content)).To(And(
			ContainSubstring("AfterAll(func(ctx SpecContext)"),
			ContainSubstring("DeferCleanup(deleteMemcachedAndDeployment, longName)"),
			Not(ContainSubstring("DeferCleanup(deleteMemcachedAndDeployment, ctx,")),
		))
	})

	// The controller reads the Memcached, updates its finalizer and writes its status, and Kubernetes
	// deletes the Deployment through its ownerRef. So no marker grants create or delete on Memcacheds,
	// delete on Deployments or any access to Pods. It writes with Update, so no marker grants patch on
	// Memcacheds or Deployments, and the status needs only update.
	DescribeTable("should scaffold RBAC markers that grant only the access the controller uses",
		func(namespaced bool, scope string) {
			res := memcachedResource()
			cfg := cfgv3.New()
			Expect(cfg.SetRepository("sigs.k8s.io/kubebuilder/test")).To(Succeed())
			Expect(cfg.SetProjectName("project")).To(Succeed())
			if namespaced {
				Expect(cfg.SetNamespaced()).To(Succeed())
			}

			fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
			scaffold := machinery.NewScaffold(fs,
				machinery.WithConfig(cfg),
				machinery.WithBoilerplate("/* boilerplate */"),
				machinery.WithResource(&res),
			)
			controller := &controllers.Controller{}
			Expect(scaffold.Execute(controller)).To(Succeed())

			content, err := afero.ReadFile(fs.FS, controller.Path)
			Expect(err).NotTo(HaveOccurred())
			var markers []string
			for line := range strings.Lines(string(content)) {
				if marker, ok := strings.CutPrefix(strings.TrimSpace(line), "// +kubebuilder:rbac:"); ok {
					markers = append(markers, marker)
				}
			}
			Expect(markers).To(ConsistOf(
				"groups=example.com.test.io,"+scope+"resources=memcacheds,verbs=get;list;watch;update",
				"groups=example.com.test.io,"+scope+"resources=memcacheds/status,verbs=update",
				"groups=example.com.test.io,"+scope+"resources=memcacheds/finalizers,verbs=update",
				"groups=events.k8s.io,"+scope+"resources=events,verbs=create;patch",
				"groups=apps,"+scope+"resources=deployments,verbs=get;list;watch;create;update",
			))
		},
		Entry("in a cluster-scoped project", false, ""),
		Entry("in a namespaced project", true, "namespace=project-system,"),
	)

	It("should keep test namespaces distinct when a controller name ends in a test context", func() {
		res := memcachedResource()
		test := &controllers.ControllerTest{}
		test.Resource = &res
		test.ControllerName = "worker"
		first := test.TestName("not-created")
		test.ControllerName = "worker-not-created"
		Expect(test.TestName("reconcile")).NotTo(Equal(first))
	})

	It("should shorten only recorder names that exceed the Event limit", func() {
		res := memcachedResource()
		res.Group = "crew"
		controller := &controllers.Controller{ControllerName: strings.Repeat("a", 58)}
		controller.Resource = &res
		controller.MultiGroup = true
		Expect(controller.RecorderName()).To(Equal("crew-" + controller.ControllerName))

		controller.ControllerName += "b"
		first := controller.RecorderName()
		Expect(first).To(HaveLen(63))
		Expect(first).To(HavePrefix("crew-"))
		Expect(controller.ControllerRuntimeName()).To(Equal("crew-" + controller.ControllerName))
		controller.ControllerName = strings.Repeat("a", 58) + "c"
		Expect(controller.RecorderName()).NotTo(Equal(first))
	})

	DescribeTable("should give the event recorder the name of the controller in SetupWithManager",
		func(multigroup bool, controllerName, controllerPath, runtimeName, reconcilerName string) {
			res := memcachedResource()
			cfg := cfgv3.New()
			Expect(cfg.SetRepository("sigs.k8s.io/kubebuilder/test")).To(Succeed())
			if multigroup {
				Expect(cfg.SetMultiGroup()).To(Succeed())
			}

			fs := machinery.Filesystem{FS: afero.NewMemMapFs()}
			scaffold := machinery.NewScaffold(fs,
				machinery.WithConfig(cfg),
				machinery.WithBoilerplate("/* boilerplate */"),
				machinery.WithResource(&res),
			)
			Expect(scaffold.Execute(&controllers.Controller{ControllerName: controllerName})).To(Succeed())

			content, err := afero.ReadFile(fs.FS, controllerPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(content)).To(And(
				ContainSubstring(fmt.Sprintf("type %s struct", reconcilerName)),
				ContainSubstring(fmt.Sprintf(`	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorder(%q)
	}`, runtimeName)),
				ContainSubstring(fmt.Sprintf("Named(%q)", runtimeName)),
			))
		},
		Entry("in a single group project", false, "",
			filepath.Join("internal", "controller", "memcached_controller.go"),
			"memcached", "MemcachedReconciler"),
		Entry("in a multigroup project, with the group first", true, "",
			filepath.Join("internal", "controller", "example.com", "memcached_controller.go"),
			"example.com-memcached", "MemcachedReconciler"),
		Entry("with a custom controller name", false, "memcached-backup",
			filepath.Join("internal", "controller", "memcached_backup_controller.go"),
			"memcached-backup", "MemcachedBackupReconciler"),
		Entry("with a custom controller name in a multigroup project", true, "memcached-backup",
			filepath.Join("internal", "controller", "example.com", "memcached_backup_controller.go"),
			"example.com-memcached-backup", "MemcachedBackupReconciler"),
	)
})

var _ = Describe("hasSSAInPackage", func() {
	newResource := func(kind string, ssa bool) resource.Resource {
		return resource.Resource{
			GVK: resource.GVK{
				Group:   "example.com",
				Domain:  "test.io",
				Version: "v1alpha1",
				Kind:    kind,
			},
			Plural: resource.RegularPlural(kind),
			API:    &resource.API{CRDVersion: "v1", Namespaced: true, SSA: ssa},
		}
	}

	newConfig := func(resources ...resource.Resource) config.Config {
		cfg := cfgv3.New()
		Expect(cfg.SetRepository("sigs.k8s.io/kubebuilder/test")).To(Succeed())
		for _, res := range resources {
			Expect(cfg.AddResource(res)).To(Succeed())
		}
		return cfg
	}

	It("should return true when another kind in the same group/version has SSA enabled", func() {
		navigator := newResource("Navigator", true)
		memcached := newResource("Memcached", false)
		s := &apiScaffolder{
			config:   newConfig(navigator, memcached),
			resource: memcached,
		}

		Expect(s.hasSSAInPackage()).To(BeTrue())
	})

	It("should return false when the project does not use SSA", func() {
		busybox := newResource("Busybox", false)
		memcached := newResource("Memcached", false)
		s := &apiScaffolder{
			config:   newConfig(busybox, memcached),
			resource: memcached,
		}

		Expect(s.hasSSAInPackage()).To(BeFalse())
	})
})

var _ = Describe("addEnvVarIntoManager", func() {
	const managerYAML = `spec:
  template:
    spec:
      containers:
      - image: controller:latest
        name: manager
`

	var managerFile string

	BeforeEach(func() {
		projectDir := GinkgoT().TempDir()
		managerDir := filepath.Join(projectDir, "config", "manager")
		managerFile = filepath.Join(managerDir, "manager.yaml")
		Expect(os.MkdirAll(managerDir, 0o755)).To(Succeed())
		Expect(os.WriteFile(managerFile, []byte(managerYAML), 0o644)).To(Succeed())

		previousDir, err := os.Getwd()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Chdir(projectDir)).To(Succeed())
		DeferCleanup(func() {
			Expect(os.Chdir(previousDir)).To(Succeed())
		})
	})

	It("should keep one image when controllers share a variable", func() {
		scaffolder := &apiScaffolder{resource: memcachedResource(), image: "busybox:1.36"}
		Expect(scaffolder.addEnvVarIntoManager()).To(Succeed())
		original, err := os.ReadFile(managerFile)
		Expect(err).NotTo(HaveOccurred())

		Expect(scaffolder.addEnvVarIntoManager()).To(Succeed())
		scaffolder.image = "busybox:1.37"
		Expect(scaffolder.addEnvVarIntoManager()).To(Succeed())
		Expect(os.ReadFile(managerFile)).To(Equal(original))
	})

	DescribeTable("should write the image as a string in config/manager/manager.yaml",
		func(image string) {
			scaffolder := &apiScaffolder{
				resource: resource.Resource{GVK: resource.GVK{Kind: "Busybox"}},
				image:    image,
			}
			Expect(scaffolder.addEnvVarIntoManager()).To(Succeed())

			content, err := os.ReadFile(managerFile)
			Expect(err).NotTo(HaveOccurred())

			var manager struct {
				Spec struct {
					Template struct {
						Spec struct {
							Containers []struct {
								Env []struct {
									Name  string `json:"name"`
									Value any    `json:"value"`
								} `json:"env"`
							} `json:"containers"`
						} `json:"spec"`
					} `json:"template"`
				} `json:"spec"`
			}
			Expect(yaml.Unmarshal(content, &manager)).To(Succeed())
			Expect(manager.Spec.Template.Spec.Containers).To(HaveLen(1))
			env := manager.Spec.Template.Spec.Containers[0].Env
			Expect(env).To(HaveLen(1))
			Expect(env[0].Name).To(Equal("BUSYBOX_IMAGE"))
			Expect(env[0].Value).To(Equal(image))
		},
		Entry("an image with a tag", "busybox:1.36.1"),
		Entry("an image with a registry port", "localhost:5000/busybox:v1"),
		Entry("an image with an IPv6 registry", "[fd00::1]:5000/busybox:v1"),
	)
})
