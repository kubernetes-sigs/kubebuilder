//go:build integration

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

package update

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/h2non/gock"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
)

var _ = Describe("alpha update release cache", func() {
	const version = "v4.13.1"
	const binary = "test release"
	var cacheDir, url, checksums, sum string

	BeforeEach(func() {
		cacheDir = GinkgoT().TempDir()
		url = helpers.BuildReleaseURL(version)
		name := path.Base(url)
		checksums = strings.TrimSuffix(url, name) + "checksums.txt"
		sum = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(binary)), name)
		original := http.DefaultClient.Transport
		DeferCleanup(func() { http.DefaultClient.Transport = original })
		DeferCleanup(gock.OffAll)
		http.DefaultClient.Transport = releaseCache{
			dir: cacheDir, latest: version, upstream: gock.NewTransport(),
		}
	})

	It("reuses one download across fixture setup, validation and regeneration", func() {
		mockURLResponse(sum, checksums, 1, http.StatusOK)
		mockURLResponse(binary, url, 1, http.StatusOK)

		dir, err := helpers.DownloadReleaseVersionWith(version)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.RemoveAll(dir)).To(Succeed())
		Expect(gock.IsDone()).To(BeTrue())

		Expect(fetchLatestRelease()).To(Equal(version))
		Expect(validateReleaseAvailability(version)).To(Succeed())
		dir, err = helpers.DownloadReleaseVersionWith(version)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(os.RemoveAll, dir)
		Expect(os.ReadFile(filepath.Join(dir, "kubebuilder"))).To(Equal([]byte(binary)))
		Expect(gock.HasUnmatchedRequest()).To(BeFalse())
	})

	It("refreshes truncated checksums without downloading the cached binary again", func() {
		dir := filepath.Join(cacheDir, version)
		Expect(os.Mkdir(dir, 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(dir, path.Base(url)), []byte(binary), 0o600)).To(Succeed())
		file := filepath.Join(dir, "checksums.txt")
		Expect(os.WriteFile(file, []byte("partial"), 0o600)).To(Succeed())
		reader, err := os.Open(file)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(reader.Close)
		mockURLResponse(sum, checksums, 1, http.StatusOK)

		Expect(validateReleaseAvailability(version)).To(Succeed())
		// A reader that opened the old file must not see an in-place rewrite.
		Expect(io.ReadAll(reader)).To(Equal([]byte("partial")))
		Expect(os.ReadFile(file)).To(Equal([]byte(sum)))
		Expect(validateReleaseAvailability(version)).To(Succeed())
		Expect(gock.IsDone()).To(BeTrue())
		Expect(gock.HasUnmatchedRequest()).To(BeFalse())
	})

	It("rejects a corrupt download and retries the binary on the next request", func() {
		mockURLResponse(sum, checksums, 1, http.StatusOK)
		mockURLResponse("corrupt", url, 1, http.StatusOK)
		Expect(validateReleaseAvailability(version)).To(MatchError(ContainSubstring("checksum mismatch")))
		mockURLResponse(binary, url, 1, http.StatusOK)
		Expect(validateReleaseAvailability(version)).To(Succeed())
		Expect(gock.IsDone()).To(BeTrue())
	})

	It("does not cache an error response", func() {
		mockURLResponse(sum, checksums, 1, http.StatusOK)
		mockURLResponse("unavailable", url, 1, http.StatusServiceUnavailable)
		Expect(validateReleaseAvailability(version)).To(MatchError(ContainSubstring("503")))
		mockURLResponse(binary, url, 1, http.StatusOK)
		Expect(validateReleaseAvailability(version)).To(Succeed())
		Expect(gock.IsDone()).To(BeTrue())
	})
})
