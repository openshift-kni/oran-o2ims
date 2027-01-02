/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package db

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("MigrateFromEnv", func() {
	It("fails without touching the database when the password variable is unset", func() {
		const envName = "O2IMS_TEST_MIGRATE_PASSWORD_UNSET"
		Expect(os.Unsetenv(envName)).To(Succeed())

		err := MigrateFromEnv(envName, "user", "database", nil)
		Expect(err).To(MatchError("missing " + envName + " environment variable"))
	})
})
