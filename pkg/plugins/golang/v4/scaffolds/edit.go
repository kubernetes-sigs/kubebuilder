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
	"bytes"
	"errors"
	"fmt"
	log "log/slog"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/afero"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/util"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins"
	kustomizecommonv2 "sigs.k8s.io/kubebuilder/v4/pkg/plugins/common/kustomize/v2/scaffolds"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugins/golang/v4/scaffolds/internal/templates/hack"
)

var _ plugins.Scaffolder = &editScaffolder{}

type editScaffolder struct {
	config      config.Config
	multigroup  bool
	namespaced  bool
	force       bool
	license     string
	owner       string
	licenseFile string

	// fs is the filesystem that will be used by the scaffolder
	fs machinery.Filesystem
}

// NewEditScaffolder returns a new Scaffolder for configuration edit operations
func NewEditScaffolder(cfg config.Config, multigroup bool, namespaced bool, force bool,
	license, owner, licenseFile string,
) plugins.Scaffolder {
	return &editScaffolder{
		config:      cfg,
		multigroup:  multigroup,
		namespaced:  namespaced,
		force:       force,
		license:     license,
		owner:       owner,
		licenseFile: licenseFile,
	}
}

// InjectFS implements cmdutil.Scaffolder
func (s *editScaffolder) InjectFS(fs machinery.Filesystem) {
	s.fs = fs
}

// Scaffold implements cmdutil.Scaffolder
func (s *editScaffolder) Scaffold() error {
	// A Dockerfile is optional; warn and carry on instead of failing the edit.
	if _, err := s.fs.FS.Stat("Dockerfile"); os.IsNotExist(err) {
		log.Warn("Unable to find the Dockerfile. make docker-build won't work until you add one.")
	}

	// Update boilerplate if license flags are provided.
	// This allows users to change the license header after project initialization.
	if s.license != "" || s.licenseFile != "" {
		if updateErr := s.updateBoilerplate(); updateErr != nil {
			return fmt.Errorf("failed to update boilerplate: %w", updateErr)
		}
	}

	// Track if we're toggling namespaced mode
	wasNamespaced := s.config.IsNamespaced()

	// Update config flags
	if s.multigroup {
		_ = s.config.SetMultiGroup()
	} else {
		_ = s.config.ClearMultiGroup()
	}

	if s.namespaced {
		_ = s.config.SetNamespaced()
	} else {
		_ = s.config.ClearNamespaced()
	}

	// Scaffold appropriate RBAC and manager config based on namespaced flag
	if s.namespaced && !wasNamespaced {
		// Switching to namespaced layout: scaffold Role/RoleBinding and WATCH_NAMESPACE
		if rbacErr := s.scaffoldNamespacedRBAC(s.force); rbacErr != nil {
			return fmt.Errorf("failed to scaffold namespaced RBAC: %w", rbacErr)
		}

		if !s.force {
			fmt.Println()
			fmt.Println("Run with --force to update config/manager/manager.yaml with WATCH_NAMESPACE")
		}

		// Check if project has webhooks and warn about scope mismatch
		if s.hasWebhooks() {
			log.Warn("your project has webhooks which are cluster-scoped.\n" +
				"You will need to manually configure namespaceSelector or objectSelector")
		}

		// Print next steps
		fmt.Println()
		fmt.Println("Next steps:")
		fmt.Println("1. Update cmd/main.go to configure namespace-scoped cache")
		fmt.Println("2. Add namespace= to RBAC markers in existing controllers:")
		fmt.Printf("   // +kubebuilder:rbac:groups=mygroup,resources=myresources,verbs=get;list,"+
			"namespace=%s-system\n", s.config.GetProjectName())
		fmt.Println("3. Run: make manifests")

		if s.hasWebhooks() {
			fmt.Println("4. Configure namespaceSelector or objectSelector for webhooks")
		}

		fmt.Println()
		fmt.Println("See: https://book.kubebuilder.io/migration/namespace-scoped.html")
	} else if !s.namespaced && wasNamespaced {
		// Switching to cluster-scoped layout: scaffold ClusterRole/ClusterRoleBinding
		if rbacErr := s.scaffoldClusterRBAC(s.force); rbacErr != nil {
			return fmt.Errorf("failed to scaffold cluster-scoped RBAC: %w", rbacErr)
		}

		if !s.force {
			fmt.Println()
			fmt.Println("Run with --force to update config/manager/manager.yaml (remove WATCH_NAMESPACE)")
		}

		// Print next steps
		fmt.Println()
		fmt.Println("Next steps:")
		fmt.Println("1. Update cmd/main.go:")
		fmt.Println("   - Remove getWatchNamespace() and setupCacheNamespaces() functions")
		fmt.Println("   - Remove watchNamespace retrieval and cache configuration")
		fmt.Println("2. Remove namespace= from RBAC markers in existing controllers")
		fmt.Println("3. Run: make manifests")
		fmt.Println()
		fmt.Println("See: https://book.kubebuilder.io/migration/namespace-scoped.html")
	}

	return nil
}

func (s *editScaffolder) scaffoldNamespacedRBAC(force bool) error {
	// Use the kustomize/v2 scaffolder to scaffold namespace-scoped RBAC and manager config
	rbacScaffolder := kustomizecommonv2.NewEditScaffolder(s.config, true, force)
	rbacScaffolder.InjectFS(s.fs)
	if err := rbacScaffolder.Scaffold(); err != nil {
		return fmt.Errorf("failed to scaffold RBAC: %w", err)
	}
	return nil
}

func (s *editScaffolder) scaffoldClusterRBAC(force bool) error {
	// Use the kustomize/v2 scaffolder to scaffold cluster-scoped RBAC and manager config
	rbacScaffolder := kustomizecommonv2.NewEditScaffolder(s.config, false, force)
	rbacScaffolder.InjectFS(s.fs)
	if err := rbacScaffolder.Scaffold(); err != nil {
		return fmt.Errorf("failed to scaffold RBAC: %w", err)
	}
	return nil
}

// hasWebhooks checks if any resources in the project have webhooks configured
func (s *editScaffolder) hasWebhooks() bool {
	resources, err := s.config.GetResources()
	if err != nil {
		return false
	}
	for _, res := range resources {
		if res.Webhooks != nil && !res.Webhooks.IsEmpty() {
			return true
		}
	}
	return false
}

func (s *editScaffolder) updateBoilerplate() error {
	// Remove boilerplate file if --license none
	if s.license == "none" {
		boilerplatePath := hack.DefaultBoilerplatePath
		if err := s.fs.FS.Remove(boilerplatePath); err != nil {
			if !os.IsNotExist(err) {
				return fmt.Errorf("failed to remove boilerplate file: %w", err)
			}
		}
		log.Info("Removed license header file (--license none)", "path", boilerplatePath)
		s.updateMakefileHeaderFile("")
		return nil
	}

	scaffold := machinery.NewScaffold(s.fs,
		machinery.WithConfig(s.config),
	)

	bpFile := &hack.Boilerplate{
		License: s.license,
		Owner:   s.owner,
	}

	// Overwrite existing boilerplate
	bpFile.IfExistsAction = machinery.OverwriteFile

	// Use custom license file content if provided
	if s.licenseFile != "" {
		content, err := afero.ReadFile(afero.NewOsFs(), s.licenseFile)
		if err != nil {
			return fmt.Errorf("failed to read license file %q: %w", s.licenseFile, err)
		}
		bpFile.CustomBoilerplateContent = string(content)
		bpFile.HasCustomBoilerplate = true
		log.Info("Updating boilerplate with custom license file", "file", s.licenseFile)
	} else if s.license != "" {
		log.Info("Updating boilerplate with license", "license", s.license)
	}

	bpFile.Path = hack.DefaultBoilerplatePath
	if err := scaffold.Execute(bpFile); err != nil {
		return fmt.Errorf("failed to update boilerplate: %w", err)
	}

	if s.licenseFile != "" {
		log.Info("Copied custom license file to boilerplate",
			"file", s.licenseFile, "boilerplate", hack.DefaultBoilerplatePath)
	}

	log.Info("License header updated successfully", "path", hack.DefaultBoilerplatePath)
	s.updateMakefileHeaderFile(hack.DefaultBoilerplatePath)
	return s.fillYearForOldMakefile()
}

var (
	makefileYearVariable = regexp.MustCompile(`(?m)^ *(?:(?:export|override)[ \t]+)*YEAR[ \t]*[:?+]*=`)
	makefileObjectArgs   = regexp.MustCompile(`(?m)^[ \t]*(?:[^#\s].*)?\bobject:(\S*headerFile=\S+)`)
)

// fillYearForOldMakefile writes the current year into the boilerplate. Makefiles from before
// v4.14 have no YEAR, so the year would be blank in the generated files.
func (s *editScaffolder) fillYearForOldMakefile() error {
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("unable to read the Makefile to check the license year", "error", err)
		}
		return nil
	}
	args := makefileObjectArgs.FindSubmatch(makefile)
	if args == nil {
		return nil
	}
	hasYear := bytes.Contains(args[1], []byte("year="))
	if bytes.Contains(args[1], []byte("year=$(YEAR)")) {
		hasYear = makefileYearVariable.Match(makefile)
	}
	if hasYear {
		return nil
	}
	boilerplate, err := afero.ReadFile(s.fs.FS, hack.DefaultBoilerplatePath)
	if err != nil {
		return fmt.Errorf("failed to read boilerplate: %w", err)
	}
	filled := machinery.SubstituteYear(string(boilerplate))
	if err := afero.WriteFile(s.fs.FS, hack.DefaultBoilerplatePath, []byte(filled), 0o644); err != nil {
		return fmt.Errorf("failed to write boilerplate: %w", err)
	}
	return nil
}

// updateMakefileHeaderFile makes the controller-gen commands in the Makefile use
// the boilerplate file only when it exists. An empty boilerplatePath removes headerFile.
// On failure, logs a warning and does not stop scaffolding.
func (s *editScaffolder) updateMakefileHeaderFile(boilerplatePath string) {
	const makefilePath = "Makefile"
	updated, err := setMakefileHeaderFile(makefilePath, boilerplatePath)
	if err != nil {
		log.Warn("unable to update the controller-gen headerFile in the Makefile. "+
			"The 'object' and 'applyconfiguration' generators should set headerFile only when "+
			hack.DefaultBoilerplatePath+" exists", "error", err)
		return
	}
	if updated {
		log.Info("Updated the controller-gen headerFile in the Makefile", "path", makefilePath)
	}
}

// makefileControllerGenPrefix matches a recipe line up to a generator argument of its
// controller-gen command: the commands before it, the make prefixes (@, -, +), the
// environment assignments, the controller-gen binary and the arguments before the generator.
// Arguments never cross a shell separator or a comment, so other commands on the line are not
// matched. Lines ending with a backslash continue the command.
const makefileControllerGenPrefix = `(?m)(^\t[ \t]*(?:[^#\n]*?(?:&&|\|\|?|;)[ \t]*)?[@+-]*(?:[^\s=#]+=\S*[ \t]+)*` +
	`["']?(?:\$\(CONTROLLER_GEN\)|\$\{CONTROLLER_GEN\}|\S*controller-gen)["']?` +
	`(?:` + makefileArgSeparator + `[^\s&|;#]+)*?` + makefileArgSeparator + `)`

// makefileArgSeparator matches the blanks between two arguments, including a line continuation.
const makefileArgSeparator = `(?:[ \t]|\\\r?\n)+`

// makefileArgEnd matches what ends a generator argument: a blank, the end of the line or a
// shell separator (;, &&, || or |) written right after it, which the replacement keeps.
const makefileArgEnd = `([ \t;&|]|$)`

// makefileHeaderFileGenerators are the controller-gen generators that read the boilerplate file.
var makefileHeaderFileGenerators = []string{"object", makefileApplyConfigurationMarker}

// generatorWithHeaderFile returns the generator argument with headerFile set to
// boilerplatePath, as in the scaffolded Makefile.
func generatorWithHeaderFile(generator, boilerplatePath string) string {
	arg := fmt.Sprintf("%s:headerFile=%q", generator, boilerplatePath)
	if generator == "object" {
		arg += ",year=$(YEAR)"
	}
	return arg
}

// makefileHeaderFileRewrite returns the regular expression and its replacement that set the
// headerFile of a controller-gen generator to boilerplatePath. A bare generator gets the
// headerFile. With an empty boilerplatePath, a generator that reads the default boilerplate
// file loses its headerFile and the year, which is only used with the header.
func makefileHeaderFileRewrite(generator, boilerplatePath string) (pattern, replacement string) {
	if boilerplatePath == "" {
		return makefileControllerGenPrefix + regexp.QuoteMeta(generator) + `:headerFile=["']?` +
				regexp.QuoteMeta(hack.DefaultBoilerplatePath) + `["']?(?:,year=[^\s,;&|]+)?` + makefileArgEnd,
			"${1}" + generator + "${2}"
	}
	// $ is escaped because the replacement expands ${1} and ${2}.
	withHeaderFile := strings.ReplaceAll(generatorWithHeaderFile(generator, boilerplatePath), "$", "$$")
	return makefileControllerGenPrefix + regexp.QuoteMeta(generator) + makefileArgEnd,
		"${1}" + withHeaderFile + "${2}"
}

// setMakefileHeaderFile sets the headerFile of the object and applyconfiguration generators
// of the controller-gen commands in the Makefile to boilerplatePath, as in the scaffolded
// Makefile. An empty boilerplatePath removes the headerFile that points to the default
// boilerplate file, while a custom headerFile is kept. A missing Makefile is not an error.
// Returns true when the Makefile was changed.
func setMakefileHeaderFile(makefilePath, boilerplatePath string) (bool, error) {
	updated := false
	for _, generator := range makefileHeaderFileGenerators {
		pattern, replacement := makefileHeaderFileRewrite(generator, boilerplatePath)
		content, err := os.ReadFile(makefilePath)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("failed to read %q: %w", makefilePath, err)
		}
		// Each match starts at the beginning of a recipe line and its prefix can span the
		// commands before the generator, so one pass changes a single controller-gen command
		// per line. Replace again until nothing matches to change every command on the line.
		// Every pass changes one generator argument that the pattern no longer matches, so the
		// loop ends. ReplaceRegexInFile fails when nothing matches, so the check comes first.
		re := regexp.MustCompile(pattern)
		for re.Match(content) {
			if err = util.ReplaceRegexInFile(makefilePath, pattern, replacement); err != nil {
				return updated, fmt.Errorf("failed to set the %s headerFile in %q: %w", generator, makefilePath, err)
			}
			updated = true
			if content, err = os.ReadFile(makefilePath); err != nil {
				return updated, fmt.Errorf("failed to read %q: %w", makefilePath, err)
			}
		}
	}
	return updated, nil
}
