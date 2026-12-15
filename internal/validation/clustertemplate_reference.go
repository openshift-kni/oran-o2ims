/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package validation

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/types"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"
)

const clusterTemplateReferenceFormat = "spec.templateName must use the required namespace~name format"

// ParseClusterTemplateReference resolves the namespace and versioned resource name
// encoded in a ProvisioningRequest's templateName and templateVersion fields.
func ParseClusterTemplateReference(templateName, templateVersion string) (types.NamespacedName, error) {
	reference, err := parseNamespacedClusterTemplateName(templateName,
		clusterTemplateReferenceFormat+" (for example, sno-ran-du-v4-20-15~sno-ran-du)")
	if err != nil {
		return types.NamespacedName{}, err
	}
	if templateVersion == "" {
		return types.NamespacedName{}, fmt.Errorf("spec.templateVersion must not be empty")
	}
	resourceName := reference.Name + "." + templateVersion
	if errs := k8svalidation.IsDNS1123Subdomain(resourceName); len(errs) > 0 {
		return types.NamespacedName{}, fmt.Errorf("invalid ClusterTemplate resource name %q from spec.templateName and spec.templateVersion: %s",
			types.NamespacedName{Namespace: reference.Namespace, Name: resourceName}, strings.Join(errs, "; "))
	}
	reference.Name = resourceName
	return reference, nil
}

// ParseClusterTemplateID resolves an artifacts API identifier in the required
// namespace~name.version format. The component after ~ is metadata.name.
func ParseClusterTemplateID(templateID string) (types.NamespacedName, error) {
	const requiredFormat = "managedInfrastructureTemplateId must use the required namespace~name.version format"
	reference, err := parseNamespacedClusterTemplateName(templateID, requiredFormat)
	if err != nil {
		return types.NamespacedName{}, err
	}
	if !strings.Contains(reference.Name, ".") {
		return types.NamespacedName{}, fmt.Errorf("%s", requiredFormat)
	}
	return reference, nil
}

func parseNamespacedClusterTemplateName(value, requiredFormat string) (types.NamespacedName, error) {
	namespace, name, found := strings.Cut(value, "~")
	if !found || namespace == "" || name == "" || strings.Contains(name, "~") {
		return types.NamespacedName{}, fmt.Errorf("%s", requiredFormat)
	}
	if errs := k8svalidation.IsDNS1123Label(namespace); len(errs) > 0 {
		return types.NamespacedName{}, fmt.Errorf("%s: invalid namespace %q: %s", requiredFormat, namespace, strings.Join(errs, "; "))
	}
	if errs := k8svalidation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return types.NamespacedName{}, fmt.Errorf("%s: invalid template name %q: %s", requiredFormat, name, strings.Join(errs, "; "))
	}
	return types.NamespacedName{Namespace: namespace, Name: name}, nil
}
