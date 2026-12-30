//go:build integration

/*
Copyright 2025 The Kubernetes Authors.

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

package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/h2non/gock"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
)

// Mock response for binary executables.
func mockBinResponse(script, mockBin string) error {
	err := os.WriteFile(mockBin, []byte(script), 0o755)
	Expect(err).NotTo(HaveOccurred())
	if err != nil {
		return fmt.Errorf("error Mocking bin response: %w", err)
	}
	return nil
}

// Mock response from an URL.
func mockURLResponse(body, url string, times, reply int) {
	parts := strings.Split(url, "/")
	host := strings.Join(parts[0:3], "/")
	path := "/" + strings.Join(parts[3:], "/")
	gock.New(host).Get(path).Times(times).Reply(reply).Body(strings.NewReader(body))
}

var _ = Describe("Prepare for internal update", func() {
	var (
		tmpDir   string
		mockGit  string
		mockMake string
		mocksh   string
		logFile  string
		oldPath  string
		err      error
		opts     Update
	)

	BeforeEach(func() {
		opts = Update{
			FromVersion: "v4.5.0",
			ToVersion:   "v4.6.0",
			FromBranch:  defaultBranch,
		}

		// Create temporary directory to house fake bin executables.
		tmpDir, err = os.MkdirTemp("", "temp-bin")
		Expect(err).NotTo(HaveOccurred())

		// Common file to log command runs from the fake bin.
		logFile = filepath.Join(tmpDir, "bin.log")

		// Create fake bin executables.
		mockGit = filepath.Join(tmpDir, "git")
		mockMake = filepath.Join(tmpDir, "make")
		mocksh = filepath.Join(tmpDir, "sh")
		script := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 0`
		Expect(mockBinResponse(script, mockGit)).To(Succeed())
		Expect(mockBinResponse(script, mockMake)).To(Succeed())
		Expect(mockBinResponse(script, mocksh)).To(Succeed())

		// Prepend temp bin directory to PATH env.
		oldPath = os.Getenv("PATH")
		Expect(os.Setenv("PATH", tmpDir+":"+oldPath)).To(Succeed())

		// Mock GitHub release download.
		mockURLResponse(script,
			"https://github.com/kubernetes-sigs/kubebuilder/releases/download", 2, 200)
	})

	AfterEach(func() {
		_ = os.RemoveAll(tmpDir)
		_ = os.Setenv("PATH", oldPath)
		defer gock.Off()
	})

	// Helper that formats the expectations properly.
	verifyLogs := func(newBranch, oldBranch, fromVersion string) {
		logs, readErr := os.ReadFile(logFile)
		Expect(readErr).NotTo(HaveOccurred())
		s := string(logs)

		Expect(s).To(ContainSubstring(
			fmt.Sprintf("checkout -b %s %s", newBranch, oldBranch),
		))
		Expect(s).To(ContainSubstring(fmt.Sprintf("checkout %s", newBranch)))
		Expect(s).To(ContainSubstring(
			"-c find . -mindepth 1 -maxdepth 1 ! -name '.git' ! -name 'PROJECT' -exec rm -rf {}",
		))
		Expect(s).To(ContainSubstring("alpha generate"))
		Expect(s).To(ContainSubstring("add --all"))
		Expect(s).To(ContainSubstring(
			fmt.Sprintf("initial scaffold from release version: %s", fromVersion),
		))
	}

	verifyBoilerplateRestored := func() {
		logs, readErr := os.ReadFile(logFile)
		Expect(readErr).NotTo(HaveOccurred())
		s := string(logs)

		restore := strings.Index(s, fmt.Sprintf("checkout %s -- hack/boilerplate.go.txt", opts.FromBranch))
		Expect(restore).To(BeNumerically(">", strings.Index(s, "-c find")))
		Expect(restore).To(BeNumerically("<", strings.Index(s, "alpha generate")))
	}

	Context("Update", func() {
		It("succeeds using a default three-way Git merge", func() {
			err = opts.Update()
			Expect(err).ToNot(HaveOccurred())
			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			Expect(string(logs)).To(ContainSubstring(
				fmt.Sprintf("checkout %s", opts.FromBranch),
			))
		})

		It("fails when git command fails", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockGit)).To(Succeed())

			err = opts.Update()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to checkout base branch %s", opts.FromBranch),
			))

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			Expect(string(logs)).To(ContainSubstring(
				fmt.Sprintf("checkout %s", opts.FromBranch),
			))
		})

		It("fails when kubebuilder binary cannot be downloaded", func() {
			gock.Off()
			gock.New("https://github.com").
				Get("/kubernetes-sigs/kubebuilder/releases/download").
				Times(2).Reply(401).Body(strings.NewReader(""))

			err = opts.Update()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to prepare ancestor branch"))

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			Expect(string(logs)).To(ContainSubstring(
				fmt.Sprintf("checkout %s", opts.FromBranch),
			))
		})

		It("pushes the output branch when Push is enabled", func() {
			opts.Push = true
			err = opts.Update()
			Expect(err).ToNot(HaveOccurred())

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			s := string(logs)

			out := opts.getOutputBranchName()
			Expect(s).To(ContainSubstring(
				fmt.Sprintf("push -u origin %s", out),
			))
		})

		It("returns error when checkout fails before push", func() {
			opts.Push = true
			out := opts.getOutputBranchName()
			failOnPushCheckout := fmt.Sprintf(`#!/bin/bash
echo "$@" >> "%s"
if [[ "$1" == "checkout" && "$2" == "%s" ]]; then exit 1; fi
exit 0`, logFile, out)
			Expect(mockBinResponse(failOnPushCheckout, mockGit)).To(Succeed())

			err = opts.Update()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to checkout %s", out),
			))
		})
	})

	Context("RegenerateProjectWithVersion", func() {
		It("succeeds downloading binary and running `alpha generate`", func() {
			err = opts.regenerateProjectWithVersion(opts.FromVersion)
			Expect(err).ToNot(HaveOccurred())
		})

		It("cleans up temp directory after success", func() {
			tmpBase := GinkgoT().TempDir()
			GinkgoT().Setenv("TMPDIR", tmpBase)

			err = opts.regenerateProjectWithVersion(opts.FromVersion)
			Expect(err).ToNot(HaveOccurred())

			entries, err := filepath.Glob(filepath.Join(tmpBase, "kubebuilder*"))
			Expect(err).ToNot(HaveOccurred())
			Expect(entries).To(BeEmpty(), "temp directory should be removed after success")
		})

		It("cleans up temp directory after failure", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			gock.Off()
			gock.New("https://github.com").
				Get("/kubernetes-sigs/kubebuilder/releases/download").
				Times(2).Reply(200).Body(strings.NewReader(fail))

			tmpBase := GinkgoT().TempDir()
			GinkgoT().Setenv("TMPDIR", tmpBase)

			err = opts.regenerateProjectWithVersion(opts.FromVersion)
			Expect(err).To(HaveOccurred())

			entries, err := filepath.Glob(filepath.Join(tmpBase, "kubebuilder*"))
			Expect(err).ToNot(HaveOccurred())
			Expect(entries).To(BeEmpty(), "temp directory should be removed after failure")
		})

		It("fails downloading binary", func() {
			gock.Off()
			gock.New("https://github.com").
				Get("/kubernetes-sigs/kubebuilder/releases/download").
				Times(2).Reply(401).Body(strings.NewReader(""))

			err = opts.regenerateProjectWithVersion(opts.FromVersion)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to download release %s binary", opts.FromVersion),
			))
		})

		It("fails running alpha generate", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			gock.Off()
			gock.New("https://github.com").
				Get("/kubernetes-sigs/kubebuilder/releases/download").
				Times(2).Reply(200).Body(strings.NewReader(fail))

			err = opts.regenerateProjectWithVersion(opts.FromVersion)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to run alpha generate for version %s", opts.FromVersion),
			))
		})
	})

	Context("PrepareAncestorBranch", func() {
		It("succeeds", func() {
			err = opts.prepareAncestorBranch()
			Expect(err).ToNot(HaveOccurred())
			verifyLogs(opts.AncestorBranch, opts.FromBranch, opts.FromVersion)
		})

		It("restores the license header from the from branch before regenerating", func() {
			err = opts.prepareAncestorBranch()
			Expect(err).ToNot(HaveOccurred())
			verifyBoilerplateRestored()
		})

		It("does not restore a license header the from branch does not have", func() {
			noBoilerplate := `#!/bin/bash
echo "$@" >> "` + logFile + `"
if [ "$1" = "cat-file" ]; then exit 1; fi
exit 0`
			Expect(mockBinResponse(noBoilerplate, mockGit)).To(Succeed())

			err = opts.prepareAncestorBranch()
			Expect(err).ToNot(HaveOccurred())
			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).NotTo(HaveOccurred())
			Expect(string(logs)).NotTo(ContainSubstring("-- hack/boilerplate.go.txt"))
		})

		It("fails creating branch", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockGit)).To(Succeed())

			err = opts.prepareAncestorBranch()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to create %s from %s",
					opts.AncestorBranch, opts.FromBranch),
			))
		})
	})

	Context("PrepareUpgradeBranch", func() {
		It("succeeds", func() {
			err = opts.prepareUpgradeBranch()
			Expect(err).ToNot(HaveOccurred())
			verifyLogs(opts.UpgradeBranch, opts.AncestorBranch, opts.ToVersion)
		})

		It("restores the license header from the from branch before regenerating", func() {
			err = opts.prepareUpgradeBranch()
			Expect(err).ToNot(HaveOccurred())
			verifyBoilerplateRestored()
		})

		It("fails creating branch", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockGit)).To(Succeed())

			err = opts.prepareUpgradeBranch()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to checkout %s branch off %s",
					opts.UpgradeBranch, opts.AncestorBranch),
			))
		})
	})

	Context("BinaryWithVersion", func() {
		It("succeeds to download the specified released version", func() {
			_, err = helpers.DownloadReleaseVersionWith(opts.FromVersion)
			Expect(err).ToNot(HaveOccurred())
		})

		It("fails to download the specified released version", func() {
			gock.Off()
			gock.New("https://github.com").
				Get("/kubernetes-sigs/kubebuilder/releases/download").
				Times(2).Reply(401).Body(strings.NewReader(""))

			_, err = helpers.DownloadReleaseVersionWith(opts.FromVersion)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(Equal("failed to download the binary: HTTP 401"))
		})
	})

	Context("CleanupBranch", func() {
		It("succeeds executing cleanup command", func() {
			err = cleanupBranch()
			Expect(err).ToNot(HaveOccurred())
		})

		It("fails executing cleanup command", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mocksh)).To(Succeed())

			err = cleanupBranch()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to clean up files"))
		})
	})

	// v4.16 drops Helm v1 when rebuilding the ancestor. Restoring the entry
	// lets v4.17 migrate the chart without running the old Helm plugin again.
	Context("Helm v1 migration", func() {
		BeforeEach(func() {
			GinkgoT().Chdir(GinkgoT().TempDir())
			opts.FromVersion, opts.ToVersion = "v4.16.0", "v4.17.0"
			Expect(os.WriteFile("PROJECT", []byte(helmV1Project), 0o600)).To(Succeed())
		})

		// A failed make target on the clean scaffold should still be a warning.
		It("keeps make failures nonfatal and runs only alpha generate with each CLI", func() {
			Expect(mockBinResponse("#!/bin/sh\nexit 1\n", mockMake)).To(Succeed())
			Expect(opts.prepareAncestorBranch()).To(Succeed())
			Expect(opts.prepareUpgradeBranch()).To(Succeed())
			logs, err := os.ReadFile(logFile)
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Count(string(logs), "alpha generate")).To(Equal(2))
			Expect(logs).NotTo(ContainSubstring("checkout HEAD -- PROJECT"))
			Expect(logs).NotTo(ContainSubstring("edit --plugins=helm/v1-alpha"))
		})

		// We must identify the v1 entry before the old CLI can discard it.
		It("reports an unreadable PROJECT before generation", func() {
			Expect(os.Remove("PROJECT")).To(Succeed())
			Expect(opts.prepareAncestorBranch()).To(MatchError(ContainSubstring("failed to load PROJECT")))
			Expect(os.ReadFile(logFile)).NotTo(ContainSubstring("alpha generate"))
		})

		DescribeTable("restores Helm v1 for the plugin field spellings accepted by the PROJECT loader",
			func(source, generated, expected string) {
				const version = "version: \"3\"\n"
				Expect(os.WriteFile("PROJECT", []byte(version+source), 0o600)).To(Succeed())
				original, err := opts.helmV1Ancestor(opts.FromVersion)
				Expect(err).NotTo(HaveOccurred())
				Expect(original).NotTo(BeNil())
				Expect(os.WriteFile("PROJECT", []byte(version+generated), 0o600)).To(Succeed())
				Expect(opts.completeHelmV1Ancestor("", original)).To(Succeed())
				Expect(os.ReadFile("PROJECT")).To(MatchYAML(version + expected))
			},
			Entry("a bare key and an empty plugins field",
				"plugins:\n  helm.kubebuilder.io/v1-alpha:\n", "plugins:\n",
				"plugins:\n  helm.kubebuilder.io/v1-alpha: {}\n"),
			Entry("a capitalized source field and no regenerated plugins",
				"Plugins:\n  helm.kubebuilder.io/v1-alpha: {}\n", "",
				"Plugins:\n  helm.kubebuilder.io/v1-alpha: {}\n"),
			Entry("mixed case with existing settings in the regenerated project",
				"pLuGiNs:\n  helm.kubebuilder.io/v1-alpha: {custom: true}\n",
				"Plugins:\n  example.org/v1: {enabled: true}\n",
				"pLuGiNs:\n  helm.kubebuilder.io/v1-alpha: {custom: true}\n  example.org/v1: {enabled: true}\n"),
		)

		It("reports a missing regenerated PROJECT", func() {
			original, err := opts.helmV1Ancestor(opts.FromVersion)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.Remove("PROJECT")).To(Succeed())
			Expect(opts.completeHelmV1Ancestor("", original)).To(MatchError(ContainSubstring("failed to load the regenerated PROJECT")))
		})
	})

	Context("RunMakeTargets", func() {
		It("logs warning when make fails", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockMake)).To(Succeed())

			// Should not panic even if make fails; just logs a warning.
			runMakeTargets(false)
		})
	})

	Context("RunAlphaGenerate", func() {
		It("succeeds", func() {
			mockKB := filepath.Join(tmpDir, "kubebuilder")
			script := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 0`
			Expect(mockBinResponse(script, mockKB)).To(Succeed())

			err = runAlphaGenerate(tmpDir, opts.FromVersion)
			Expect(err).ToNot(HaveOccurred())

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).NotTo(HaveOccurred())
			Expect(string(logs)).To(ContainSubstring("alpha generate"))
		})

		It("fails", func() {
			mockKB := filepath.Join(tmpDir, "kubebuilder")
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockKB)).To(Succeed())

			err = runAlphaGenerate(tmpDir, opts.FromVersion)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to run alpha generate"))
		})
	})

	Context("PrepareOriginalBranch", func() {
		It("succeeds", func() {
			err = opts.prepareOriginalBranch()
			Expect(err).ToNot(HaveOccurred())

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			s := string(logs)

			Expect(s).To(ContainSubstring(
				fmt.Sprintf("checkout -b %s", opts.OriginalBranch),
			))
			Expect(s).To(ContainSubstring(
				fmt.Sprintf("checkout %s -- .", opts.FromBranch),
			))
			Expect(s).To(ContainSubstring("add --all"))
			Expect(s).To(ContainSubstring(
				fmt.Sprintf("original code from %s to keep changes", opts.FromBranch),
			))
		})

		It("fails", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockGit)).To(Succeed())

			err = opts.prepareOriginalBranch()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to checkout branch %s", opts.OriginalBranch),
			))
		})
	})

	Context("MergeOriginalToUpgrade", func() {
		BeforeEach(func() {
			// deterministic names for merge test
			opts.UpgradeBranch = "tmp-upgrade-X"
			opts.MergeBranch = "tmp-merge-X"
			opts.OriginalBranch = "tmp-original-X"
		})

		It("succeeds and commits with normal message", func() {
			_, err = opts.mergeOriginalToUpgrade()
			Expect(err).ToNot(HaveOccurred())

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			s := string(logs)

			Expect(s).To(ContainSubstring(
				fmt.Sprintf("checkout -b %s %s", opts.MergeBranch, opts.UpgradeBranch),
			))
			Expect(s).To(ContainSubstring(fmt.Sprintf("checkout %s", opts.MergeBranch)))
			Expect(s).To(ContainSubstring(
				fmt.Sprintf("merge --no-edit --no-commit %s", opts.OriginalBranch),
			))
			Expect(s).To(ContainSubstring("add --all"))
			Expect(s).To(ContainSubstring(helpers.MergeCommitMessage(opts.FromVersion, opts.ToVersion)))
		})

		It("fails when branch creation fails", func() {
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, mockGit)).To(Succeed())

			_, err = opts.mergeOriginalToUpgrade()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(
				fmt.Sprintf("failed to create merge branch %s from %s",
					opts.MergeBranch, opts.UpgradeBranch),
			))
		})

		It("stops on conflicts when Force=false", func() {
			failOnMerge := `#!/bin/bash
echo "$@" >> "` + logFile + `"
if [[ "$1" == "merge" ]]; then exit 1; fi
exit 0`
			Expect(mockBinResponse(failOnMerge, mockGit)).To(Succeed())

			opts.Force = false
			_, err = opts.mergeOriginalToUpgrade()
			Expect(err).To(HaveOccurred())

			s, _ := os.ReadFile(logFile)
			Expect(string(s)).NotTo(ContainSubstring("commit --no-verify -m"))
		})

		It("commits with conflict message when Force=true", func() {
			failOnMerge := `#!/bin/bash
echo "$@" >> "` + logFile + `"
if [[ "$1" == "merge" ]]; then exit 1; fi
exit 0`
			Expect(mockBinResponse(failOnMerge, mockGit)).To(Succeed())

			opts.Force = true
			_, err = opts.mergeOriginalToUpgrade()
			Expect(err).ToNot(HaveOccurred())

			s, _ := os.ReadFile(logFile)
			Expect(string(s)).To(ContainSubstring(
				helpers.ConflictCommitMessage(opts.FromVersion, opts.ToVersion),
			))
		})
	})

	Context("SquashToOutputBranch", func() {
		BeforeEach(func() {
			opts.FromBranch = defaultBranch
			opts.FromVersion = "v4.5.0"
			opts.ToVersion = "v4.6.0"
			if opts.MergeBranch == "" {
				opts.MergeBranch = "tmp-merge-test"
			}
		})

		It("creates/resets output branch and commits one squashed snapshot", func() {
			opts.OutputBranch = "" // default naming
			opts.RestorePath = []string{".github/workflows"}
			opts.ShowCommits = false

			err = opts.squashToOutputBranch(false) // no conflicts
			Expect(err).ToNot(HaveOccurred())

			logs, readErr := os.ReadFile(logFile)
			Expect(readErr).ToNot(HaveOccurred())
			s := string(logs)

			Expect(s).To(ContainSubstring(fmt.Sprintf("checkout %s", opts.FromBranch)))

			expOut := fmt.Sprintf(
				"checkout -B %s %s",
				fmt.Sprintf("kubebuilder-update-from-%s-to-%s",
					opts.FromVersion, opts.ToVersion),
				opts.FromBranch,
			)
			Expect(s).To(ContainSubstring(expOut))

			Expect(s).To(ContainSubstring(fmt.Sprintf("checkout %s -- .", opts.MergeBranch)))
			Expect(s).To(ContainSubstring("add --all"))
			Expect(s).To(ContainSubstring(helpers.MergeCommitMessage(opts.FromVersion, opts.ToVersion)))
			Expect(s).To(ContainSubstring("commit --no-verify -m"))
		})

		It("respects a custom output branch name", func() {
			opts.OutputBranch = "my-custom-branch"

			err = opts.squashToOutputBranch(false)
			Expect(err).ToNot(HaveOccurred())

			logs, _ := os.ReadFile(logFile)
			Expect(string(logs)).To(ContainSubstring(
				fmt.Sprintf("checkout -B %s %s", "my-custom-branch", opts.FromBranch),
			))
		})

		It("no changes -> commit exits 1 but helper returns nil", func() {
			fake := `#!/bin/bash
echo "$@" >> "` + logFile + `"
if [[ "$1" == "commit" ]]; then exit 1; fi
exit 0`
			Expect(mockBinResponse(fake, mockGit)).To(Succeed())

			opts.RestorePath = nil
			Expect(opts.squashToOutputBranch(false)).To(Succeed())

			s, _ := os.ReadFile(logFile)
			Expect(string(s)).To(ContainSubstring("commit --no-verify -m"))
		})

		It("trims restore-path and skips blanks", func() {
			opts.RestorePath = []string{" .github/workflows ", "", "docs"}
			Expect(opts.squashToOutputBranch(false)).To(Succeed())

			s, _ := os.ReadFile(logFile)
			Expect(string(s)).To(ContainSubstring("checkout main -- docs"))
			Expect(string(s)).To(ContainSubstring("checkout main -- .github/workflows"))
		})
	})

	Context("getOutputBranchName", func() {
		It("returns default name when OutputBranch is empty", func() {
			const fromVersion = "v4.5.0"
			const toVersion = "v4.6.0"
			opts.FromVersion = fromVersion
			opts.ToVersion = toVersion
			opts.OutputBranch = ""

			want := fmt.Sprintf("kubebuilder-update-from-%s-to-%s", fromVersion, toVersion)
			Expect(opts.getOutputBranchName()).To(Equal(want))
		})

		It("returns custom name when OutputBranch is set", func() {
			opts.OutputBranch = "my-custom"
			Expect(opts.getOutputBranchName()).To(Equal("my-custom"))
		})
	})

	Context("runAlphaGenerate PATH restoration", func() {
		It("does not mutate process PATH (same even on failure)", func() {
			tmp := filepath.Join(tmpDir, "kubebuilder")
			fail := `#!/bin/bash
echo "$@" >> "` + logFile + `"
exit 1`
			Expect(mockBinResponse(fail, tmp)).To(Succeed())

			orig := os.Getenv("PATH")
			err := runAlphaGenerate(tmpDir, "v4.5.0")
			Expect(err).To(HaveOccurred())
			Expect(os.Getenv("PATH")).To(Equal(orig))
		})
	})

	Context("getMergeMessage", func() {
		BeforeEach(func() {
			opts.FromVersion = "v4.5.0"
			opts.ToVersion = "v4.6.0"
			opts.CommitMessage = ""
			opts.CommitMessageConflict = ""
		})

		It("uses custom commit message when provided (no conflicts)", func() {
			opts.CommitMessage = "chore: custom update message"
			msg := opts.getMergeMessage(false)
			Expect(msg).To(Equal("chore: custom update message"))
		})

		It("uses custom conflict message when provided (with conflicts)", func() {
			opts.CommitMessageConflict = "chore: custom conflict message"
			msg := opts.getMergeMessage(true)
			Expect(msg).To(Equal("chore: custom conflict message"))
		})

		It("uses default message when no custom message (no conflicts)", func() {
			msg := opts.getMergeMessage(false)
			Expect(msg).To(Equal(helpers.MergeCommitMessage(opts.FromVersion, opts.ToVersion)))
		})

		It("uses default conflict message when no custom message (with conflicts)", func() {
			msg := opts.getMergeMessage(true)
			Expect(msg).To(Equal(helpers.ConflictCommitMessage(opts.FromVersion, opts.ToVersion)))
		})

		It("prefers conflict message over regular message when conflicts occur", func() {
			opts.CommitMessage = "chore: regular message"
			opts.CommitMessageConflict = "chore: conflict message"
			msg := opts.getMergeMessage(true)
			Expect(msg).To(Equal("chore: conflict message"))
		})

		It("falls back to default conflict message when only regular message is set", func() {
			opts.CommitMessage = "chore: regular message"
			msg := opts.getMergeMessage(true)
			Expect(msg).To(Equal(helpers.ConflictCommitMessage(opts.FromVersion, opts.ToVersion)))
		})
	})
})
