/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package api

import (
	generated "github.com/openshift-kni/oran-o2ims/internal/service/common/api/generated"
)

// Versions builds the API version discovery response shared by every service.
// uriPrefix is advertised exactly as given, so callers control the trailing
// slash to match their OpenAPI examples.
func Versions(version, uriPrefix string) generated.APIVersions {
	versions := []generated.APIVersion{{Version: &version}}
	return generated.APIVersions{
		ApiVersions: &versions,
		UriPrefix:   &uriPrefix,
	}
}
