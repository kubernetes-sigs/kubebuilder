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
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"sigs.k8s.io/kubebuilder/v4/internal/cli/alpha/internal/update/helpers"
)

// The fixtures and the CLI subprocess both fetch releases. Share the same cache
// only in make test-alpha-update. The normal Kubebuilder build excludes this file.
func init() {
	if dir := os.Getenv("KUBEBUILDER_TEST_RELEASES"); dir != "" {
		http.DefaultClient.Transport = releaseCache{
			dir: dir, latest: os.Getenv("KUBEBUILDER_TEST_LATEST"), upstream: http.DefaultTransport,
		}
	}
}

type releaseCache struct {
	dir      string
	latest   string
	upstream http.RoundTripper
}

func (c releaseCache) RoundTrip(req *http.Request) (*http.Response, error) {
	// CI already resolved the latest release for the Actions cache key.
	const latestURL = "https://api.github.com/repos/kubernetes-sigs/kubebuilder/releases/latest"
	if req.URL.String() == latestURL && semver.IsValid(c.latest) {
		return cachedResponse(fmt.Appendf(nil, `{"tag_name":%q}`, c.latest)), nil
	}
	version := path.Base(path.Dir(req.URL.Path))
	if (req.Method != http.MethodGet && req.Method != http.MethodHead) ||
		!semver.IsValid(version) || req.URL.String() != helpers.BuildReleaseURL(version) {
		resp, err := c.upstream.RoundTrip(req)
		if err != nil {
			return nil, fmt.Errorf("request %s: %w", req.URL, err)
		}
		return resp, nil
	}

	// Keep the updater's temporary copies and cleanup independent of the cache.
	dir := filepath.Join(c.dir, version)
	name := path.Base(req.URL.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create release cache: %w", err)
	}
	file := filepath.Join(dir, name)
	binary, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		binary, err = c.download(req, req.URL.String(), file)
	}
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", name, err)
	}
	valid, err := c.verifyChecksum(req, dir, name, binary)
	if err != nil {
		return nil, err
	}
	if !valid {
		if err := os.Remove(file); err != nil {
			return nil, fmt.Errorf("remove invalid cached binary: %w", err)
		}
		return nil, fmt.Errorf("checksum mismatch for Kubebuilder %s in %s", version, dir)
	}
	if req.Method == http.MethodHead {
		binary = nil
	}
	return cachedResponse(binary), nil
}

// A cached checksums.txt can be incomplete. Check the published checksum
// before discarding a binary that may still be valid.
func (c releaseCache) verifyChecksum(req *http.Request, dir, name string, binary []byte) (bool, error) {
	const filename = "checksums.txt"
	sum := fmt.Sprintf("%x", sha256.Sum256(binary))
	file := filepath.Join(dir, filename)
	checksums, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read %s: %w", file, err)
	}
	if matchesChecksum(checksums, name, sum) {
		return true, nil
	}
	checksums, err = c.download(req, strings.TrimSuffix(req.URL.String(), name)+filename, file)
	if err != nil {
		return false, err
	}
	return matchesChecksum(checksums, name, sum), nil
}

func matchesChecksum(checksums []byte, name, sum string) bool {
	for line := range strings.Lines(string(checksums)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name && fields[0] == sum {
			return true
		}
	}
	return false
}

func cachedResponse(data []byte) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}
}

func (c releaseCache) download(req *http.Request, url, file string) ([]byte, error) {
	client := &http.Client{Transport: c.upstream, Timeout: 2 * time.Minute}
	get, err := http.NewRequestWithContext(req.Context(), http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", url, err)
	}
	resp, err := client.Do(get)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", get.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", get.URL, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", get.URL, err)
	}
	// Publish only complete files to the cache shared with CLI subprocesses.
	tmp, err := os.CreateTemp(filepath.Dir(file), ".download-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary file for %s: %w", file, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return nil, fmt.Errorf("write temporary file for %s: %w", file, err)
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		return nil, fmt.Errorf("cache %s: %w", file, err)
	}
	return data, nil
}
