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

package appliers

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("TemplateServiceAccountNameInDeployment", func() {
	const helper = `{{ include "test-project.serviceAccountName" . }}`
	deployment := func(selectorLabel, podLabel, serviceAccountName string) string {
		return `apiVersion: apps/v1
kind: Deployment
spec:
  selector:
    matchLabels:
      control-plane: controller-manager
` + selectorLabel + `  template:
    metadata:
      labels:
        control-plane: controller-manager
` + podLabel + `    spec:
      {{- if .Values.manager.enabled }}
      serviceAccountName: ` + serviceAccountName + `
      containers:
      - name: manager
        serviceAccountName: controller-manager
`
	}

	// serviceAccount is the deprecated name of the serviceAccountName field. Kubernetes still accepts it.
	It("templates the deprecated pod serviceAccount field when it names the manager", func() {
		input := "spec:\n  template:\n    spec:\n      containers: []\n" +
			"      serviceAccount: test-project-controller-manager\n"

		Expect(TemplateServiceAccountNameInDeployment("test-project", "test-project", input)).To(Equal(
			"spec:\n  template:\n    spec:\n      containers: []\n" +
				"      serviceAccount: {{ include \"test-project.serviceAccountName\" . }}\n"))
	})

	DescribeTable("templates the pod serviceAccountName only when it names the manager",
		func(input, expected string) {
			Expect(TemplateServiceAccountNameInDeployment("test-project", "test-project", input)).To(Equal(expected))
		},
		Entry("the plain manager name",
			deployment("", "", "controller-manager"), deployment("", "", helper)),
		Entry("the prefixed manager name",
			deployment("", "", "test-project-controller-manager"), deployment("", "", helper)),
		Entry("the templated manager name",
			deployment("", "", ResourceNameTemplate("test-project", "controller-manager")), deployment("", "", helper)),
		Entry("a pod that runs as another ServiceAccount, which stays",
			deployment("", "", "custom-sa"), deployment("", "", "custom-sa")),
		Entry("a label and a selector with the same key",
			deployment("      serviceAccountName: controller-manager\n", "        serviceAccountName: controller-manager\n",
				"controller-manager"),
			deployment("      serviceAccountName: controller-manager\n", "        serviceAccountName: controller-manager\n",
				helper)),
		Entry("no pod serviceAccountName",
			"apiVersion: apps/v1\nkind: Deployment\nspec:\n  template:\n    spec:\n      containers: []\n",
			"apiVersion: apps/v1\nkind: Deployment\nspec:\n  template:\n    spec:\n      containers: []\n"),
	)
})

var _ = Describe("TemplateServiceAccountNameInBindings", func() {
	const managerSubject = `- kind: ServiceAccount
  name: controller-manager
  namespace: {{ .Release.Namespace }}`
	const userSubject = `- apiGroup: rbac.authorization.k8s.io
  kind: User
  name: alice`
	const groupSubject = `- apiGroup: rbac.authorization.k8s.io
  kind: Group
  name: operators`
	const otherSubject = `- kind: ServiceAccount
  name: observer
  namespace: external`
	const foreignManagerSubject = `- kind: ServiceAccount
  name: controller-manager
  namespace: other-team`
	const helper = `{{ include "test-project.serviceAccountName" . }}`
	const managerName = `{{ include "test-project.resourceName" (dict "suffix" "controller-manager" "context" $) }}`
	const templatedSubject = `- kind: ServiceAccount
  name: ` + helper + `
  namespace: {{ .Release.Namespace }}`
	const annotation = `metadata:
  annotations:
    example.com/subjects: |
      subjects:
      - kind: ServiceAccount
        name: controller-manager
`
	withSubjects := func(subjects string) string {
		return "apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nsubjects:\n" + subjects
	}

	DescribeTable("templates every subject that is the manager ServiceAccount and keeps the other subjects",
		func(input, expected string) {
			Expect(TemplateServiceAccountNameInBindings("test-project", "test-project", input)).To(Equal(expected))
		},
		Entry("the manager ServiceAccount as the first subject",
			withSubjects(managerSubject+"\n"+userSubject),
			withSubjects(templatedSubject+"\n"+userSubject)),
		Entry("the manager ServiceAccount after a User subject",
			withSubjects(userSubject+"\n"+managerSubject),
			withSubjects(userSubject+"\n"+templatedSubject)),
		Entry("the manager ServiceAccount between a Group and another ServiceAccount",
			withSubjects(groupSubject+"\n"+managerSubject+"\n"+otherSubject),
			withSubjects(groupSubject+"\n"+templatedSubject+"\n"+otherSubject)),
		Entry("the manager ServiceAccount after another ServiceAccount",
			withSubjects(otherSubject+"\n"+managerSubject),
			withSubjects(otherSubject+"\n"+templatedSubject)),
		Entry("the manager ServiceAccount listed twice",
			withSubjects(managerSubject+"\n"+userSubject+"\n"+managerSubject),
			withSubjects(templatedSubject+"\n"+userSubject+"\n"+templatedSubject)),
		Entry("the manager ServiceAccount with the project prefix in its name",
			withSubjects(userSubject+"\n"+
				strings.Replace(managerSubject, "controller-manager", "test-project-controller-manager", 1)),
			withSubjects(userSubject+"\n"+templatedSubject)),
		Entry("the manager ServiceAccount named by the resourceName helper of an earlier substitution",
			withSubjects(userSubject+"\n"+strings.Replace(managerSubject, "controller-manager", managerName, 1)),
			withSubjects(userSubject+"\n"+templatedSubject)),
		Entry("the manager ServiceAccount after a ServiceAccount of the same name in another namespace",
			withSubjects(foreignManagerSubject+"\n"+managerSubject),
			withSubjects(foreignManagerSubject+"\n"+templatedSubject)),
		Entry("a ServiceAccount of the same name in another namespace after the manager one, which stays",
			withSubjects(managerSubject+"\n"+foreignManagerSubject),
			withSubjects(templatedSubject+"\n"+foreignManagerSubject)),
		Entry("the prefixed manager name in another namespace, which stays",
			withSubjects(strings.Replace(foreignManagerSubject, "controller-manager", "test-project-controller-manager", 1)),
			withSubjects(strings.Replace(foreignManagerSubject, "controller-manager", "test-project-controller-manager", 1))),
		Entry("the resourceName helper as the name in another namespace, which stays",
			withSubjects(strings.Replace(foreignManagerSubject, "controller-manager", managerName, 1)),
			withSubjects(strings.Replace(foreignManagerSubject, "controller-manager", managerName, 1))),
		Entry("the manager name in another namespace, listed before kind, which stays",
			withSubjects("- namespace: other-team\n  name: controller-manager\n  kind: ServiceAccount"),
			withSubjects("- namespace: other-team\n  name: controller-manager\n  kind: ServiceAccount")),
		Entry("the manager ServiceAccount without a namespace",
			withSubjects("- kind: ServiceAccount\n  name: controller-manager"),
			withSubjects("- kind: ServiceAccount\n  name: "+helper)),
		Entry("the manager ServiceAccount with an empty namespace",
			withSubjects("- kind: ServiceAccount\n  name: controller-manager\n  namespace:"),
			withSubjects("- kind: ServiceAccount\n  name: "+helper+"\n  namespace:")),
		Entry("the manager ServiceAccount with the namespace written as an empty string",
			withSubjects("- kind: ServiceAccount\n  name: controller-manager\n  namespace: \"\""),
			withSubjects("- kind: ServiceAccount\n  name: "+helper+"\n  namespace: \"\"")),
		Entry("the manager ServiceAccount with the namespace written as null",
			withSubjects("- kind: ServiceAccount\n  name: controller-manager\n  namespace: null"),
			withSubjects("- kind: ServiceAccount\n  name: "+helper+"\n  namespace: null")),
		Entry("a subject that lists apiGroup before kind",
			withSubjects("- apiGroup: \"\"\n  kind: ServiceAccount\n  name: controller-manager\n"+
				"  namespace: {{ .Release.Namespace }}"),
			withSubjects("- apiGroup: \"\"\n  kind: ServiceAccount\n  name: "+helper+"\n  namespace: {{ .Release.Namespace }}")),
		Entry("a subject that lists name before kind",
			withSubjects("- name: controller-manager\n  namespace: {{ .Release.Namespace }}\n  kind: ServiceAccount"),
			withSubjects("- name: "+helper+"\n  namespace: {{ .Release.Namespace }}\n  kind: ServiceAccount")),
		Entry("a subject list indented under subjects",
			withSubjects("  - kind: ServiceAccount\n    namespace: {{ .Release.Namespace }}\n    name: controller-manager\n"),
			withSubjects("  - kind: ServiceAccount\n    namespace: {{ .Release.Namespace }}\n    name: "+helper+"\n")),
		Entry("a User and a Group named like the manager, which stay",
			withSubjects("- kind: User\n  name: controller-manager\n- kind: Group\n  name: test-project-controller-manager"),
			withSubjects("- kind: User\n  name: controller-manager\n- kind: Group\n  name: test-project-controller-manager")),
		Entry("ServiceAccounts whose names only start with the manager name, which stay",
			withSubjects(strings.ReplaceAll(managerSubject, "controller-manager", "controller-manager-extra")+
				"\n"+strings.ReplaceAll(managerSubject, "controller-manager", "test-project-controller-manager-extra")),
			withSubjects(strings.ReplaceAll(managerSubject, "controller-manager", "controller-manager-extra")+
				"\n"+strings.ReplaceAll(managerSubject, "controller-manager", "test-project-controller-manager-extra"))),
		Entry("a subject already templated with the serviceAccountName helper, which stays",
			withSubjects(templatedSubject), withSubjects(templatedSubject)),
		Entry("a binding without a subjects key",
			"kind: RoleBinding\nmetadata:\n  name: controller-manager\n",
			"kind: RoleBinding\nmetadata:\n  name: controller-manager\n"),
		Entry("a binding with an empty subjects key", withSubjects(""), withSubjects("")),
		Entry("a binding with subjects: [] written inline",
			"kind: RoleBinding\nsubjects: []\n", "kind: RoleBinding\nsubjects: []\n"),
		Entry("a ServiceAccount subject without a name, which stays",
			withSubjects("- kind: ServiceAccount\n  namespace: system"),
			withSubjects("- kind: ServiceAccount\n  namespace: system")),
		Entry("a subject with the manager name but no kind, which stays",
			withSubjects("- name: controller-manager\n  namespace: system"),
			withSubjects("- name: controller-manager\n  namespace: system")),
		Entry("a manager subject also written under a key other than subjects, which stays there",
			withSubjects(managerSubject)+"\nother:\n"+managerSubject,
			withSubjects(templatedSubject)+"\nother:\n"+managerSubject),
		Entry("subjects in an annotation before the binding subjects",
			annotation+withSubjects(userSubject+"\n"+managerSubject),
			annotation+withSubjects(userSubject+"\n"+templatedSubject)),
		Entry("subjects only in an annotation", annotation, annotation),
	)
})
