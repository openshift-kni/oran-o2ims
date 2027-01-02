/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package api_test

import (
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Versions", func() {
	It("advertises the single version and the URI prefix exactly as given", func() {
		got := api.Versions("2.2.0", "/O2ims_test/v1/")
		Expect(got.ApiVersions).ToNot(BeNil())
		Expect(*got.ApiVersions).To(HaveLen(1))
		Expect(*(*got.ApiVersions)[0].Version).To(Equal("2.2.0"))
		Expect(*got.UriPrefix).To(Equal("/O2ims_test/v1/"))
	})

	It("does not add a trailing slash the caller left off", func() {
		got := api.Versions("1.0.0", "/O2ims_test/v1")
		Expect(*got.UriPrefix).To(Equal("/O2ims_test/v1"))
	})
})
