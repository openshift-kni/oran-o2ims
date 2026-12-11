/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package validation

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"
)

func TestParseClusterTemplateReference(t *testing.T) {
	for _, tc := range []struct {
		name, templateName, version string
		want                        types.NamespacedName
		wantError                   string
	}{
		{
			name: "explicit namespace and version", templateName: "sno-ran-du-v4-20-15~sno-ran-du", version: "v4-20-15-1",
			want: types.NamespacedName{Namespace: "sno-ran-du-v4-20-15", Name: "sno-ran-du.v4-20-15-1"},
		},
		{
			name: "dotted base name and version", templateName: "templates~sno.ran.du", version: "v1.0.0",
			want: types.NamespacedName{Namespace: "templates", Name: "sno.ran.du.v1.0.0"},
		},
		{name: "empty reference", version: "v1", wantError: "namespace~name"},
		{name: "missing separator", templateName: "sno-ran-du", version: "v1", wantError: "namespace~name"},
		{name: "empty namespace", templateName: "~sno-ran-du", version: "v1", wantError: "namespace~name"},
		{name: "empty name", templateName: "templates~", version: "v1", wantError: "namespace~name"},
		{name: "multiple separators", templateName: "templates~sno~du", version: "v1", wantError: "namespace~name"},
		{name: "namespace contains whitespace", templateName: "templates ~sno", version: "v1", wantError: "namespace~name"},
		{name: "namespace contains uppercase", templateName: "Templates~sno", version: "v1", wantError: "namespace~name"},
		{name: "namespace contains a dot", templateName: "template.ns~sno", version: "v1", wantError: "namespace~name"},
		{name: "namespace contains a slash", templateName: "templates/other~sno", version: "v1", wantError: "namespace~name"},
		{name: "namespace too long", templateName: strings.Repeat("a", 64) + "~sno", version: "v1", wantError: "namespace~name"},
		{name: "base name contains uppercase", templateName: "templates~SNO", version: "v1", wantError: "namespace~name"},
		{name: "base name contains whitespace", templateName: "templates~sno du", version: "v1", wantError: "namespace~name"},
		{name: "base name contains a slash", templateName: "templates~sno/du", version: "v1", wantError: "namespace~name"},
		{name: "empty version", templateName: "templates~sno", wantError: "spec.templateVersion"},
		{name: "invalid version", templateName: "templates~sno", version: "v1/other", wantError: "spec.templateVersion"},
		{name: "versioned resource name too long", templateName: "templates~" + strings.Repeat("a", 251), version: "v1", wantError: "spec.templateVersion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseClusterTemplateReference(tc.templateName, tc.version)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("error = %v, want a message containing %q", err, tc.wantError)
				}
				if got != (types.NamespacedName{}) {
					t.Fatalf("invalid reference returned key %v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("reference = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseClusterTemplateID(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		want     types.NamespacedName
	}{
		{name: "sample template", id: "sno-ran-du-v4-20-15~sno-ran-du.v4-20-15-1",
			want: types.NamespacedName{Namespace: "sno-ran-du-v4-20-15", Name: "sno-ran-du.v4-20-15-1"}},
		{name: "dotted base name and version", id: "templates~sno.ran.du.v1.0.0",
			want: types.NamespacedName{Namespace: "templates", Name: "sno.ran.du.v1.0.0"}},
		{name: "maximum resource name length", id: "templates~" + strings.Repeat("a", 251) + ".v",
			want: types.NamespacedName{Namespace: "templates", Name: strings.Repeat("a", 251) + ".v"}},
		{name: "empty ID"},
		{name: "missing namespace", id: "sno-ran-du.v1"},
		{name: "empty namespace", id: "~sno-ran-du.v1"},
		{name: "empty resource name", id: "templates~"},
		{name: "missing version separator", id: "templates~sno-ran-du"},
		{name: "empty base name", id: "templates~.v1"},
		{name: "empty version", id: "templates~sno-ran-du."},
		{name: "multiple separators", id: "templates~other~sno-ran-du.v1"},
		{name: "invalid namespace", id: "invalid.namespace~sno-ran-du.v1"},
		{name: "invalid resource name", id: "templates~sno_ran_du.v1"},
		{name: "resource name too long", id: "templates~" + strings.Repeat("a", 252) + ".v"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseClusterTemplateID(tc.id)
			if tc.want == (types.NamespacedName{}) {
				if err == nil || !strings.Contains(err.Error(), "managedInfrastructureTemplateId must use the required namespace~name.version format") {
					t.Fatalf("expected required format error, got %v", err)
				}
				if got != (types.NamespacedName{}) {
					t.Fatalf("invalid ID returned key %v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("reference = %v, want %v", got, tc.want)
			}
		})
	}
}
