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

package all

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/test/e2e/utils"
)

// The Operand image that the API is created with, the image that it is changed to, and their tags.
// test/e2e/setup.sh loads both images into the cluster.
const (
	deployImageOperandVersion    = "1.6.26-alpine3.19"
	deployImageOperandImage      = "memcached:" + deployImageOperandVersion
	deployImageNewOperandVersion = "1.6.27-alpine3.19"
	deployImageNewOperandImage   = "memcached:" + deployImageNewOperandVersion
)

// The container port that the API is created with, and the port that the custom resource is changed to
const (
	deployImageContainerPort    = "11211"
	deployImageNewContainerPort = "11212"
)

// Test specs for deploy-image plugin
var _ = Describe("kubebuilder", func() {
	Context("deploy image plugin", func() {
		var kbc *utils.TestContext

		BeforeEach(func() {
			var err error
			kbc, err = utils.NewTestContext(util.KubebuilderBinName, "GO111MODULE=on")
			Expect(err).NotTo(HaveOccurred())
			Expect(kbc.Prepare()).To(Succeed())
		})

		AfterEach(func() {
			By("deleting the custom resources while the controller runs, so it can remove their finalizer")
			_, _ = kbc.Kubectl.Delete(true, strings.ToLower(kbc.Kind), "--all", "--ignore-not-found", "--timeout=1m")

			By("clean up API objects created during the test")
			Expect(kbc.Make("undeploy")).To(Succeed())

			By("removing controller image and working dir")
			kbc.Destroy()
		})

		It("should generate a runnable project with deploy-image/v1-alpha options ", func() {
			generateDeployImageWithOptions(kbc)
			runDeployImageTests(kbc, deployImageContainerPort, strings.ToLower(kbc.Kind))
		})

		It("should generate a runnable project with deploy-image/v1-alpha without options ", func() {
			generateDeployImage(kbc)
			runDeployImageTests(kbc, "", strings.ToLower(kbc.Kind))
		})

		It("should generate a runnable multigroup project with deploy-image/v1-alpha", func() {
			generateDeployImage(kbc, "--multigroup")
			runDeployImageTests(kbc, "", kbc.Group+"-"+strings.ToLower(kbc.Kind))
		})
	})
})

// generateDeployImageWithOptions implements a go/v4 plugin project and scaffold an API using the image options
func generateDeployImageWithOptions(kbc *utils.TestContext) {
	initDeployImageProject(kbc)

	By("creating API definition with deploy-image/v1-alpha plugin with options")
	err := kbc.CreateAPI(
		"--group", kbc.Group,
		"--version", kbc.Version,
		"--kind", kbc.Kind,
		"--plugins", "deploy-image/v1-alpha",
		"--image", deployImageOperandImage,
		"--image-container-port", deployImageContainerPort,
		"--image-container-command", "memcached,--memory-limit=64,-o,modern,-v",
		"--run-as-user", "1001",
		"--make=false",
		"--manifests=false",
	)
	Expect(err).NotTo(HaveOccurred(), "Failed to create API definition with deploy-image/v1-alpha")
}

// generateDeployImage implements a go/v4 plugin project and scaffold an API using the deploy image plugin
// The initOptions are extra flags for kubebuilder init.
func generateDeployImage(kbc *utils.TestContext, initOptions ...string) {
	initDeployImageProject(kbc, initOptions...)

	By("creating API definition with deploy-image/v1-alpha plugin")
	err := kbc.CreateAPI(
		"--group", kbc.Group,
		"--version", kbc.Version,
		"--kind", kbc.Kind,
		"--plugins", "deploy-image/v1-alpha",
		"--image", deployImageOperandImage,
		"--run-as-user", "1001",
		"--make=false",
		"--manifests=false",
	)
	Expect(err).NotTo(HaveOccurred(), "Failed to create API definition")
}

func initDeployImageProject(kbc *utils.TestContext, initOptions ...string) {
	By("initializing a project")
	err := kbc.Init(append([]string{
		"--plugins", "go/v4",
		"--project-version", "3",
		"--domain", kbc.Domain,
	}, initOptions...)...)
	Expect(err).NotTo(HaveOccurred(), "Failed to initialize project")
}

// runDeployImageTests runs a set of e2e tests for a scaffolded deploy-image project. The port is the
// container port that the API is created with, empty when it has none.
func runDeployImageTests(kbc *utils.TestContext, port, expectedReporter string) {
	var controllerPodName string
	var err error

	SetDefaultEventuallyPollingInterval(time.Second)
	SetDefaultEventuallyTimeout(time.Minute)

	By("updating the go.mod")
	Expect(kbc.Tidy()).To(Succeed())

	By("run make manifests")
	Expect(kbc.Make("manifests")).To(Succeed())

	By("run make generate")
	Expect(kbc.Make("generate")).To(Succeed())

	By("run make all")
	Expect(kbc.Make("all")).To(Succeed())

	By("run make install")
	Expect(kbc.Make("install")).To(Succeed())

	By("building the controller image")
	Expect(kbc.Make("docker-build", "IMG="+kbc.ImageName)).To(Succeed())

	By("loading the controller docker image into the kind cluster")
	Expect(kbc.LoadImageToKindCluster()).To(Succeed())

	By("deploying the controller-manager")
	cmd := exec.Command("make", "deploy", "IMG="+kbc.ImageName)
	out, err := kbc.Run(cmd)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(out)).NotTo(ContainSubstring("Warning: would violate PodSecurity"))

	By("validating that the controller-manager pod is running as expected")
	verifyControllerUp := func(g Gomega) {
		By("getting pod name")
		var podOutput string
		podOutput, err = kbc.Kubectl.Get(
			true,
			"pods", "-l", "control-plane=controller-manager",
			"-o", "go-template={{ range .items }}{{ if not .metadata.deletionTimestamp }}{{ .metadata.name }}"+
				"{{ \"\\n\" }}{{ end }}{{ end }}")
		g.Expect(err).NotTo(HaveOccurred())
		podNames := util.GetNonEmptyLines(podOutput)
		g.Expect(podNames).To(HaveLen(1), "wrong number of controller-manager pods")
		controllerPodName = podNames[0]
		g.Expect(controllerPodName).To(ContainSubstring("controller-manager"))

		By("validating pod status")
		g.Expect(kbc.Kubectl.Get(true, "pods", controllerPodName, "-o", "jsonpath={.status.phase}")).
			To(Equal("Running"), "incorrect controller pod status")
	}
	// The output only helps to debug a failure. It is not asserted, because describe can fail with
	// NotFound on a ReplicaSet that the garbage collector deletes while it runs.
	defer func() {
		out, errDescribe := kbc.Kubectl.CommandInNamespace("describe", "all")
		_, _ = fmt.Fprintln(GinkgoWriter, out)
		if errDescribe != nil {
			_, _ = fmt.Fprintf(GinkgoWriter, "kubectl describe all failed: %v\n", errDescribe)
		}
	}()
	Eventually(verifyControllerUp).Should(Succeed())

	By("creating an instance of the CR")
	sampleFile := filepath.Join("config", "samples",
		fmt.Sprintf("%s_%s_%s.yaml", kbc.Group, kbc.Version, strings.ToLower(kbc.Kind)))

	sampleFilePath, err := filepath.Abs(filepath.Join(fmt.Sprintf("e2e-%s", kbc.TestSuffix), sampleFile))
	Expect(err).To(Not(HaveOccurred()))

	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Apply(true, "-f", sampleFilePath)).Error().NotTo(HaveOccurred())
	}).Should(Succeed())

	kind := strings.ToLower(kbc.Kind)
	name := kind + "-sample"

	// verifyPods checks that a custom resource has the given number of Pods, selected by its instance
	// label, and that each of them is Running with the given Operand image and version label
	verifyPods := func(g Gomega, instance string, count int, image, version string) {
		output, getErr := kbc.Kubectl.Get(true, "pods", "-l",
			fmt.Sprintf("app.kubernetes.io/name=e2e-%s,app.kubernetes.io/instance=%s", kbc.TestSuffix, instance),
			"-o", "jsonpath={range .items[*]}{.status.phase} {.spec.containers[0].image} "+
				`{.metadata.labels.app\.kubernetes\.io/version}{"\n"}{end}`)
		g.Expect(getErr).NotTo(HaveOccurred())
		pods := util.GetNonEmptyLines(output)
		g.Expect(pods).To(HaveLen(count), "wrong number of Pods of %s", instance)
		g.Expect(pods).To(HaveEach(fmt.Sprintf("Running %s %s", image, version)))
	}

	By("validating that the Pod of the custom resource is Running with the Operand image and its version label")
	Eventually(func(g Gomega) {
		verifyPods(g, name, 1, deployImageOperandImage, deployImageOperandVersion)
	}).Should(Succeed())

	// verifyCondition checks the status and reason of a condition of the custom resource, and that it
	// was set from the latest generation of the custom resource
	verifyCondition := func(g Gomega, conditionType, status, reason string) {
		condition := fmt.Sprintf(`{.status.conditions[?(@.type=="%s")]`, conditionType)
		output, getErr := kbc.Kubectl.Get(true, kind, name, "-o", "jsonpath={.metadata.generation} "+
			condition+".status} "+condition+".reason} "+condition+".observedGeneration}")
		g.Expect(getErr).NotTo(HaveOccurred())
		generation, _, _ := strings.Cut(output, " ")
		g.Expect(output).To(Equal(fmt.Sprintf("%s %s %s %s", generation, status, reason, generation)),
			"condition %s", conditionType)
	}

	// The Deployment controller of the cluster reports the rollout, and the controller copies it
	By("validating that the custom resource reports the status of the Deployment")
	verifyAvailable := func(g Gomega) {
		verifyCondition(g, "Available", "True", "DeploymentAvailable")
		verifyCondition(g, "Progressing", "True", "NewReplicaSetAvailable")
		verifyCondition(g, "Degraded", "False", "Reconciled")
	}
	Eventually(verifyAvailable).Should(Succeed())

	// Once the Deployment is available nothing is left to do. A controller that keeps updating the
	// Deployment or the status changes the generation of the Deployment or the resourceVersion of the
	// custom resource.
	By("validating that the controller settles and does not keep updating the Deployment or the status")
	getVersions := func(g Gomega) string {
		generation, getErr := kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.metadata.generation}")
		g.Expect(getErr).NotTo(HaveOccurred())
		resourceVersion, getErr := kbc.Kubectl.Get(true, kind, name, "-o", "jsonpath={.metadata.resourceVersion}")
		g.Expect(getErr).NotTo(HaveOccurred())
		return generation + " " + resourceVersion
	}
	var settled string
	Eventually(func(g Gomega) { settled = getVersions(g) }).Should(Succeed())
	Consistently(func(g Gomega) {
		verifyAvailable(g)
		g.Expect(getVersions(g)).To(Equal(settled))
	}, 15*time.Second).Should(Succeed())

	By("scaling the custom resource to 2")
	_, err = kbc.Kubectl.CommandInNamespace("patch", kind, name, "--type=merge", "-p", `{"spec":{"size":2}}`)
	Expect(err).NotTo(HaveOccurred())

	By("validating that the Deployment has 2 available replicas and the conditions report the new generation")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.status.availableReplicas}")).
			To(Equal("2"))
		verifyAvailable(g)
	}).Should(Succeed())

	if port != "" {
		By("validating that the Operand container has the port of the custom resource")
		Expect(kbc.Kubectl.Get(true, "deployment", name, "-o",
			"jsonpath={.spec.template.spec.containers[0].ports[*].containerPort}")).To(Equal(port))

		By("changing the container port of the custom resource")
		_, err = kbc.Kubectl.CommandInNamespace("patch", kind, name, "--type=merge", "-p",
			fmt.Sprintf(`{"spec":{"containerPort":%s}}`, deployImageNewContainerPort))
		Expect(err).NotTo(HaveOccurred())

		By("validating that the Deployment rolled out the new port")
		Eventually(func(g Gomega) {
			g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o",
				"jsonpath={.spec.template.spec.containers[0].ports[*].containerPort} "+
					"{.status.updatedReplicas} {.status.availableReplicas}")).
				To(Equal(deployImageNewContainerPort + " 2 2"))
			verifyAvailable(g)
		}, 3*time.Minute).Should(Succeed())
	}

	// The custom resource owns the Operand container, so a value changed on it by hand is set back. Only its
	// environment variables, such as one set with kubectl set env, are kept, also when the controller rolls
	// out a new Operand image.
	By("setting an environment variable on the Operand container, as a user can do")
	_, err = kbc.Kubectl.CommandInNamespace("set", "env", "deployment/"+name, "E2E_DEBUG=true")
	Expect(err).NotTo(HaveOccurred())

	By("setting a memory limit on the Operand container, as a user can do")
	_, err = kbc.Kubectl.CommandInNamespace("set", "resources", "deployment/"+name, "--limits=memory=256Mi")
	Expect(err).NotTo(HaveOccurred())

	By("validating that the controller removes the memory limit and keeps the environment variable")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o",
			`jsonpath={.spec.template.spec.containers[0].resources.limits.memory}|`+
				`{.spec.template.spec.containers[0].env[?(@.name=="E2E_DEBUG")].value}`)).
			To(Equal("|true"))
	}).Should(Succeed())

	// A new release of the Operator sets a new Operand image on the manager. The manager restarts, finds
	// the Deployment that it created before, and rolls out the new image.
	By("changing the Operand image of the controller-manager")
	_, err = kbc.Kubectl.CommandInNamespace("set", "env",
		fmt.Sprintf("deployment/e2e-%s-controller-manager", kbc.TestSuffix),
		fmt.Sprintf("%s_IMAGE=%s", strings.ToUpper(kbc.Kind), deployImageNewOperandImage))
	Expect(err).NotTo(HaveOccurred())

	By("validating that the controller-manager pod is running with the new Operand image")
	Eventually(verifyControllerUp).Should(Succeed())

	By("validating that the Deployment rolled out the new image, its version label and the environment variable")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.spec.template.spec.containers[0].image} "+
			`{.spec.template.metadata.labels.app\.kubernetes\.io/version} `+
			`{.spec.template.spec.containers[0].env[?(@.name=="E2E_DEBUG")].value} `+
			"{.status.updatedReplicas} {.status.availableReplicas}")).
			To(Equal(fmt.Sprintf("%s %s true 2 2", deployImageNewOperandImage, deployImageNewOperandVersion)))
	}, 3*time.Minute).Should(Succeed())

	By("validating that every Pod of the custom resource runs the new image and has its version label")
	Eventually(func(g Gomega) {
		verifyPods(g, name, 2, deployImageNewOperandImage, deployImageNewOperandVersion)
	}).Should(Succeed())

	By("validating that the custom resource reports the new rollout as available")
	Eventually(verifyAvailable).Should(Succeed())

	// The instance label keeps apart the Pods of two custom resources in the same namespace
	By("creating a second instance of the CR in the same namespace, with 1 replica")
	secondName := kind + "-second"
	sample, err := os.ReadFile(sampleFilePath)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(sample)).To(ContainSubstring("name: "+name), "the sample is expected to set the name")
	Expect(string(sample)).To(ContainSubstring("size: 1"), "the sample is expected to set 1 replica")
	secondSample := strings.Replace(string(sample), "name: "+name, "name: "+secondName, 1)
	_, err = kbc.Kubectl.WithInput(secondSample).Apply(true, "-f", "-")
	Expect(err).NotTo(HaveOccurred())

	By("validating that each custom resource has its own Pods")
	verifyOwnPods := func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.status.availableReplicas}")).
			To(Equal("2"))
		g.Expect(kbc.Kubectl.Get(true, "deployment", secondName, "-o", "jsonpath={.status.availableReplicas}")).
			To(Equal("1"))
		verifyPods(g, name, 2, deployImageNewOperandImage, deployImageNewOperandVersion)
		verifyPods(g, secondName, 1, deployImageNewOperandImage, deployImageNewOperandVersion)
	}
	Eventually(verifyOwnPods).Should(Succeed())
	Consistently(verifyOwnPods, 10*time.Second).Should(Succeed())

	// The controller sets only its own fields, so changes that others make to the Deployment are kept
	By("pausing the Deployment and adding a toleration, as a user can do")
	_, err = kbc.Kubectl.CommandInNamespace("rollout", "pause", "deployment/"+name)
	Expect(err).NotTo(HaveOccurred())
	_, err = kbc.Kubectl.CommandInNamespace("patch", "deployment", name, "--type=merge", "-p",
		`{"spec":{"template":{"spec":{"tolerations":[{"key":"example.com/dedicated","operator":"Exists"}]}}}}`)
	Expect(err).NotTo(HaveOccurred())

	By("scaling the custom resource to 3")
	_, err = kbc.Kubectl.CommandInNamespace("patch", kind, name, "--type=merge", "-p", `{"spec":{"size":3}}`)
	Expect(err).NotTo(HaveOccurred())

	By("validating that the Deployment is scaled and keeps the pause and the toleration")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.spec.replicas} {.spec.paused} "+
			"{.spec.template.spec.tolerations[*].key}")).To(Equal("3 true example.com/dedicated"))
	}).Should(Succeed())

	By("scaling the Deployment directly, as a user can do")
	_, err = kbc.Kubectl.CommandInNamespace("scale", "deployment", name, "--replicas=1")
	Expect(err).NotTo(HaveOccurred())

	By("validating that the controller reverts the replicas and keeps the pause and the toleration")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", name, "-o", "jsonpath={.spec.replicas} {.spec.paused} "+
			"{.spec.template.spec.tolerations[*].key}")).To(Equal("3 true example.com/dedicated"))
	}).Should(Succeed())

	By("deleting the custom resource")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Delete(true, "-f", sampleFilePath)).Error().NotTo(HaveOccurred())
	}).Should(Succeed())

	By("validating that the finalizer operations raised their Event")
	selector := "--field-selector=type=Normal,reason=Finalizing,involvedObject.name=" + name
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "events", selector,
			"-o", "jsonpath={.items[*].message}",
		)).To(ContainSubstring(fmt.Sprintf("Custom Resource %s is being deleted from the namespace", name)))
	}).Should(Succeed())

	By("validating that the Event is reported under the name of the controller")
	Eventually(func(g Gomega) {
		reporters, getErr := kbc.Kubectl.Get(true, "events", selector, "-o", "jsonpath={.items[*].reportingComponent}")
		g.Expect(getErr).NotTo(HaveOccurred())
		g.Expect(strings.Fields(reporters)).To(ContainElement(expectedReporter))
	}).Should(Succeed())

	// kubectl returns the error text as its output too, so the error is checked on its own
	By("validating that the custom resource is deleted, because the controller removed its finalizer")
	Eventually(func(g Gomega) {
		_, getErr := kbc.Kubectl.Get(true, kind, name)
		g.Expect(getErr).To(MatchError(ContainSubstring("NotFound")))
	}).Should(Succeed())

	By("validating that the garbage collector deleted the Deployment, because the custom resource owned it")
	Eventually(func(g Gomega) {
		_, getErr := kbc.Kubectl.Get(true, "deployment", name)
		g.Expect(getErr).To(MatchError(ContainSubstring("NotFound")))
	}).Should(Succeed())

	By("validating that the Pods of the deleted custom resource are gone and the second one keeps its Pod")
	Eventually(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "pods", "-l", "app.kubernetes.io/instance="+name,
			"-o", "jsonpath={.items[*].metadata.name}")).To(BeEmpty())
	}).Should(Succeed())
	Consistently(func(g Gomega) {
		g.Expect(kbc.Kubectl.Get(true, "deployment", secondName, "-o", "jsonpath={.status.availableReplicas}")).
			To(Equal("1"))
		verifyPods(g, secondName, 1, deployImageNewOperandImage, deployImageNewOperandVersion)
	}, 10*time.Second).Should(Succeed())
}
