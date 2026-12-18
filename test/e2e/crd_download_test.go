/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package controllersE2Etest

import (
	"io"
	"net/http"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	testutils "github.com/openshift-kni/oran-o2ims/test/utils"
)

func TestGetGitRefFromModuleVersion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		modulePath string
		version    string
		expected   string
	}{
		{
			name:       "pseudo-version",
			modulePath: "github.com/metal3-io/baremetal-operator/apis",
			version:    "v0.0.0-20241119215836-4bf01fa3f48a",
			expected:   "4bf01fa3f48a",
		},
		{
			name:       "pseudo-version based on a prerelease",
			modulePath: "github.com/metal3-io/baremetal-operator/apis",
			version:    "v0.14.0-rc.0.0.20261105180712-76ec85ff6a62",
			expected:   "76ec85ff6a62",
		},
		{
			name:       "tagged API module prerelease",
			modulePath: "github.com/metal3-io/baremetal-operator/apis",
			version:    "v0.15.0-rc.0",
			expected:   "apis/v0.15.0-rc.0",
		},
		{
			name:       "tagged repository release",
			modulePath: "github.com/metal3-io/baremetal-operator",
			version:    "v0.15.0",
			expected:   "v0.15.0",
		},
		{
			name:       "tagged prerelease with multiple hyphens",
			modulePath: "github.com/metal3-io/baremetal-operator",
			version:    "v0.15.0-beta-test.1",
			expected:   "v0.15.0-beta-test.1",
		},
		{
			name:       "module major version suffix",
			modulePath: "github.com/metal3-io/baremetal-operator/v2",
			version:    "v2.0.0",
			expected:   "v2.0.0",
		},
		{
			name:       "API module major version suffix",
			modulePath: "github.com/metal3-io/baremetal-operator/apis/v2",
			version:    "v2.0.0",
			expected:   "apis/v2.0.0",
		},
		{
			name:       "incompatible version metadata",
			modulePath: "github.com/metal3-io/baremetal-operator",
			version:    "v2.0.0+incompatible",
			expected:   "v2.0.0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			ref, err := testutils.GetGitRefFromModuleVersion(tc.modulePath, "baremetal-operator", tc.version)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(ref).To(Equal(tc.expected))
		})
	}
}

type crdDownloadTransport func(*http.Request) (*http.Response, error)

func (f crdDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestGetExternalCrdFilesErrors(t *testing.T) {
	for _, tc := range []struct {
		name           string
		commitStatus   int
		downloadStatus int
		expected       string
	}{
		{
			name:           "commit resolution failure",
			commitStatus:   http.StatusUnprocessableEntity,
			downloadStatus: http.StatusOK,
			expected:       "unexpected HTTP status 422",
		},
		{
			name:           "CRD download failure",
			commitStatus:   http.StatusOK,
			downloadStatus: http.StatusNotFound,
			expected:       "unexpected HTTP status 404",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			originalClient := http.DefaultClient
			originalCrdData := testutils.ExternalCrdData
			t.Cleanup(func() {
				http.DefaultClient = originalClient
				testutils.ExternalCrdData = originalCrdData
			})
			// Exercise the downloader against the current BMO module without network access.
			for _, crd := range originalCrdData {
				if crd["repoName"] == "baremetal-operator" {
					testutils.ExternalCrdData = []map[string]string{crd}
					break
				}
			}
			g.Expect(testutils.ExternalCrdData).To(HaveLen(1))
			http.DefaultClient = &http.Client{Transport: crdDownloadTransport(func(req *http.Request) (*http.Response, error) {
				status := tc.downloadStatus
				body := "CRD not found"
				if req.URL.Host == "api.github.com" {
					status = tc.commitStatus
					body = `{"sha":"1975f88755c9781e9267a171aad46b88d31e4d74"}`
				}
				return &http.Response{
					StatusCode: status,
					Body:       io.NopCloser(strings.NewReader(body)),
					Header:     make(http.Header),
				}, nil
			})}

			err := testutils.GetExternalCrdFiles(t.TempDir())
			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring(tc.expected))
			g.Expect(err.Error()).To(ContainSubstring("metal3.io_baremetalhosts.yaml"))
		})
	}
}
