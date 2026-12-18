/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package teste2eutils

import (
	"fmt"
	"os"
	"strings"

	"github.com/integralist/go-findroot/find"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	k8syaml "sigs.k8s.io/yaml"
)

// GetGitRefFromModuleVersion returns a commit revision for pseudo-versions or a
// release tag for tagged versions, including the module's repository subdirectory.
func GetGitRefFromModuleVersion(modulePath, repoName, version string) (string, error) {
	if module.IsPseudoVersion(version) {
		revision, err := module.PseudoVersionRev(version)
		if err != nil {
			return "", fmt.Errorf("invalid pseudo-version %q: %w", version, err)
		}
		return revision, nil
	}

	// A /vN major-version suffix is not part of the repository directory.
	modulePrefix, _, ok := module.SplitPathVersion(modulePath)
	if !ok {
		return "", fmt.Errorf("invalid module path %q", modulePath)
	}
	_, subdir, ok := strings.Cut(modulePrefix+"/", "/"+repoName+"/")
	if !ok {
		return "", fmt.Errorf("module %q does not belong to repository %q", modulePath, repoName)
	}
	return subdir + strings.TrimSuffix(version, "+incompatible"), nil
}

// GetModuleFromGoMod gets the module path (considering 'replace') and pseudo version processing the project go.mod
// the modPath parameter is like 'github.com/openshift-kni/oran-o2ims/api/hardwaremanagement'
// the returned new module path is like 'github.com/rauherna/oran-o2ims/api/hardwaremanagement'
// the returned module pseudo version is like 'v0.0.0-20241119215836-4bf01fa3f48'
func GetModuleFromGoMod(modPath string) (modNewPath, modPseudoVersion string, e error) {
	// find the project dir (the go.mod absolute path)
	prjDir, err := find.Repo()
	if err != nil {
		return "", "", fmt.Errorf("failed to find project root, err:%w", err)
	}

	// read go.mod
	goModFile := prjDir.Path + "/go.mod"
	goModData, err := os.ReadFile(goModFile)
	if err != nil {
		return "", "", fmt.Errorf("failed to read go.mod:%s, err:%w",
			goModFile, err)
	}

	// parse go.mod
	mods, err := modfile.Parse("go.mod", goModData, nil)
	if err != nil {
		return "", "", fmt.Errorf("failed to parse go.mod:%s, err:%w",
			goModFile, err)
	}

	// check if the module is 'replaced' in go.mod
	for _, modr := range mods.Replace {
		pathOld := modr.Old.Path

		if pathOld == modPath {
			pathNew := modr.New.Path
			versionNew := modr.New.Version
			return pathNew, versionNew, nil
		}
	}

	// check if the module is 'required' in go.mod (fallback)
	for _, modr := range mods.Require {
		path := modr.Mod.Path

		if path == modPath {
			version := modr.Mod.Version
			return path, version, nil
		}
	}

	return "", "",
		fmt.Errorf("failed to find module:%s in go.mod:%s", modPath, goModFile)
}

// LoadYAML reads a YAML file and unmarshals it into a typed K8s resource.
func LoadYAML[T any](path string) (*T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read YAML file %s: %w", path, err)
	}
	obj := new(T)
	if err := k8syaml.Unmarshal(data, obj); err != nil {
		return nil, fmt.Errorf("failed to unmarshal %s: %w", path, err)
	}
	return obj, nil
}
