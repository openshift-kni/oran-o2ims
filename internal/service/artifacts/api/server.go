/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/internal/logging"
	"github.com/openshift-kni/oran-o2ims/internal/provisioning"
	typederrors "github.com/openshift-kni/oran-o2ims/internal/typed-errors"
	"github.com/openshift-kni/oran-o2ims/internal/validation"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/openshift-kni/oran-o2ims/internal/service/artifacts/api/generated"
	commonapi "github.com/openshift-kni/oran-o2ims/internal/service/common/api"
	common "github.com/openshift-kni/oran-o2ims/internal/service/common/api/generated"
	svcutils "github.com/openshift-kni/oran-o2ims/internal/service/common/utils"
)

type ArtifactsServerConfig struct {
	svcutils.CommonServerConfig
}
type ArtifactsServer struct {
	HubClient client.Client
}

// ArtifactsServer implements StrictServerInterface. This ensures that we've conformed to the `StrictServerInterface` with a compile-time check
var _ api.StrictServerInterface = (*ArtifactsServer)(nil)

// baseURL is the prefix for all of our supported API endpoints
var baseURL = constants.O2IMSArtifactsBaseURL
var currentVersion = "1.0.0"

// GetAllVersions receives the API request to this endpoint, executes the request, and responds appropriately.
func (a *ArtifactsServer) GetAllVersions(ctx context.Context, request api.GetAllVersionsRequestObject) (api.GetAllVersionsResponseObject, error) {
	// We currently only support a single version
	versions := []common.APIVersion{
		{
			Version: &currentVersion,
		},
	}

	return api.GetAllVersions200JSONResponse(common.APIVersions{
		ApiVersions: &versions,
		UriPrefix:   &baseURL,
	}), nil
}

// GetMinorVersions receives the API request to this endpoint, executes the request, and responds appropriately.
func (a *ArtifactsServer) GetMinorVersions(ctx context.Context, request api.GetMinorVersionsRequestObject) (api.GetMinorVersionsResponseObject, error) {
	// We currently only support a single version
	versions := []common.APIVersion{
		{
			Version: &currentVersion,
		},
	}

	return api.GetMinorVersions200JSONResponse(common.APIVersions{
		ApiVersions: &versions,
		UriPrefix:   &baseURL,
	}), nil
}

// Get managed infrastructure templates
// (GET /O2ims_infrastructureArtifacts/v1/managedInfrastructureTemplates)
func (r *ArtifactsServer) GetManagedInfrastructureTemplates(
	ctx context.Context,
	request api.GetManagedInfrastructureTemplatesRequestObject) (api.GetManagedInfrastructureTemplatesResponseObject, error) {
	options := commonapi.NewFieldOptions(request.Params.AllFields, request.Params.Fields, request.Params.ExcludeFields)
	if err := options.Validate(api.ManagedInfrastructureTemplate{}); err != nil {
		return api.GetManagedInfrastructureTemplates400ApplicationProblemPlusJSONResponse{
			Detail: err.Error(),
			Status: http.StatusBadRequest,
		}, nil
	}

	// Get all the ClusterTemplates from the hub cluster.
	var allClusterTemplates provisioningv1alpha1.ClusterTemplateList
	err := r.HubClient.List(ctx, &allClusterTemplates)
	if err != nil {
		return nil, fmt.Errorf("could not get list of ManagedInfrastructureTemplate across the cluster: %w", err)
	}

	// Range through the ClusterTemplates and convert them to the ManagedInfrastructureTemplate model.
	objects := make([]api.ManagedInfrastructureTemplate, 0, len(allClusterTemplates.Items))
	for _, clusterTemplate := range allClusterTemplates.Items {
		// Convert the current ClusterTemplate to ManagedInfrastructureTemplate.
		managedInfrastructureTemplate, err := clusterTemplateToManagedInfrastructureTemplate(clusterTemplate, options)
		if err != nil {
			return nil, err
		}
		objects = append(objects, managedInfrastructureTemplate)
	}

	return api.GetManagedInfrastructureTemplates200JSONResponse(objects), nil
}

// Get managed infrastructure templates
// (GET /O2ims_infrastructureArtifacts/v1/managedInfrastructureTemplates/{managedInfrastructureTemplateId})
func (r *ArtifactsServer) GetManagedInfrastructureTemplate(
	ctx context.Context, request api.GetManagedInfrastructureTemplateRequestObject) (api.GetManagedInfrastructureTemplateResponseObject, error) {
	ctx = logging.AppendCtx(ctx, slog.String("managedInfrastructureTemplateId", request.ManagedInfrastructureTemplateId))

	clusterTemplate, err := getClusterTemplateById(ctx, r.HubClient, request.ManagedInfrastructureTemplateId)
	if k8serrors.IsNotFound(err) {
		return api.GetManagedInfrastructureTemplate404ApplicationProblemPlusJSONResponse(
			common.ProblemDetails{
				AdditionalAttributes: &map[string]string{
					"managedInfrastructureTemplateId": request.ManagedInfrastructureTemplateId,
				},
				Detail: err.Error(),
				Status: http.StatusNotFound,
			}), nil
	}
	if typederrors.IsInputError(err) {
		return api.GetManagedInfrastructureTemplate400ApplicationProblemPlusJSONResponse(common.ProblemDetails{
			Detail: err.Error(), Status: http.StatusBadRequest,
		}), nil
	}
	if err != nil {
		return nil, err
	}

	// Convert the ClusterTemplate to the ManagedInfrastructureTemplate format.
	object, err := clusterTemplateToManagedInfrastructureTemplate(*clusterTemplate, commonapi.NewDefaultFieldOptions())
	if err != nil {
		return nil, err
	}
	return api.GetManagedInfrastructureTemplate200JSONResponse(object), nil
}

// Get managed infrastructure template defaults
// (GET /O2ims_infrastructureArtifacts/v1/managedInfrastructureTemplates/{managedInfrastructureTemplateId}/defaults)
func (r *ArtifactsServer) GetManagedInfrastructureTemplateDefaults(
	ctx context.Context,
	request api.GetManagedInfrastructureTemplateDefaultsRequestObject) (api.GetManagedInfrastructureTemplateDefaultsResponseObject, error) {
	ctx = logging.AppendCtx(ctx, slog.String("managedInfrastructureTemplateId", request.ManagedInfrastructureTemplateId))

	oranct, err := getClusterTemplateById(ctx, r.HubClient, request.ManagedInfrastructureTemplateId)
	if k8serrors.IsNotFound(err) {
		return api.GetManagedInfrastructureTemplateDefaults404ApplicationProblemPlusJSONResponse(
			common.ProblemDetails{
				AdditionalAttributes: &map[string]string{
					"managedInfrastructureTemplateId": request.ManagedInfrastructureTemplateId,
				},
				Detail: err.Error(),
				Status: http.StatusNotFound,
			}), nil
	}
	if typederrors.IsInputError(err) {
		return api.GetManagedInfrastructureTemplateDefaults400ApplicationProblemPlusJSONResponse(common.ProblemDetails{
			Detail: err.Error(), Status: http.StatusBadRequest,
		}), nil
	}
	if err != nil {
		return nil, err
	}

	// Get the response for the ClusterInstance default values.
	clusterInstanceResults, err := ctlrutils.GetDefaultsFromConfigMap(
		ctx, r.HubClient,
		oranct.Spec.TemplateDefaults.ClusterInstanceDefaults,
		oranct.Namespace,
		ctlrutils.ClusterInstanceTemplateDefaultsConfigmapKey,
		oranct.Spec.TemplateParameterSchema.Raw,
		constants.TemplateParamClusterInstance,
	)
	if err != nil {
		return nil, fmt.Errorf("could not get the clusterInstance default values: %w", err)
	}

	// Get the response for the Policy default values.
	policyTemplateResults, err := ctlrutils.GetDefaultsFromConfigMap(
		ctx, r.HubClient,
		oranct.Spec.TemplateDefaults.PolicyTemplateDefaults,
		oranct.Namespace,
		ctlrutils.PolicyTemplateDefaultsConfigmapKey,
		oranct.Spec.TemplateParameterSchema.Raw,
		constants.TemplateParamPolicyConfig,
	)
	if err != nil {
		return nil, fmt.Errorf("could not get the policy configuration default values: %w", err)
	}

	// Build the final response object.
	object := api.ManagedInfrastructureTemplateDefaults{
		PolicyTemplateDefaults:  &policyTemplateResults,
		ClusterInstanceDefaults: &clusterInstanceResults,
	}
	// Convert the current ClusterTemplate to ManagedInfrastructureTemplate.
	return api.GetManagedInfrastructureTemplateDefaults200JSONResponse(object), nil
}

// getClusterTemplateById gets the exact ClusterTemplate identified by
// namespace~metadata.name.
func getClusterTemplateById(ctx context.Context, c client.Client, clusterTemplateId string) (
	*provisioningv1alpha1.ClusterTemplate, error) {
	reference, err := validation.ParseClusterTemplateID(clusterTemplateId)
	if err != nil {
		return nil, typederrors.NewInputError("%w", err)
	}
	clusterTemplate, err := provisioning.GetClusterTemplate(ctx, c, reference)
	if err != nil {
		return nil, fmt.Errorf("could not get ManagedInfrastructureTemplate: %w", err)
	}
	return clusterTemplate, nil
}

func clusterTemplateToManagedInfrastructureTemplate(clusterTemplate provisioningv1alpha1.ClusterTemplate, options *commonapi.FieldOptions) (
	api.ManagedInfrastructureTemplate, error) {

	// Validate and transform the string to UUID.
	if _, err := uuid.Parse(clusterTemplate.Spec.TemplateID); err != nil {
		return api.ManagedInfrastructureTemplate{}, fmt.Errorf("could not get uuid from ClusterTemplate %s: %w", client.ObjectKeyFromObject(&clusterTemplate), err)
	}
	uuid := uuid.MustParse(clusterTemplate.Spec.TemplateID)
	// Obtain the parameter schema in the desired map format.
	var parameterSchema map[string]interface{}
	if err := json.Unmarshal(clusterTemplate.Spec.TemplateParameterSchema.Raw, &parameterSchema); err != nil {
		return api.ManagedInfrastructureTemplate{}, fmt.Errorf("could not get parameterSchema from ClusterTemplate %s: %w", client.ObjectKeyFromObject(&clusterTemplate), err)
	}

	// ClusterTemplates have just one condition holding validation information.
	// Include it as an extension.
	var clusterTemplateExtensions = make(map[string]interface{})
	validatedCond := meta.FindStatusCondition(
		clusterTemplate.Status.Conditions,
		string(provisioningv1alpha1.CTconditionTypes.Validated))

	if validatedCond != nil {
		clusterTemplateExtensions["status"] = fmt.Sprintf(
			"%s has %s: %s", validatedCond.Type, validatedCond.Reason, validatedCond.Message)
	}

	// Convert the current ClusterTemplate to ManagedInfrastructureTemplate.
	result := api.ManagedInfrastructureTemplate{
		ArtifactResourceId: uuid,
		Name:               clusterTemplate.Namespace + "~" + clusterTemplate.Spec.Name,
		Version:            clusterTemplate.Spec.Version,
		Description:        clusterTemplate.Spec.Description,
		ParameterSchema:    parameterSchema,
	}

	if options.IsIncluded(commonapi.CharacteristicsAttribute) && len(clusterTemplate.Spec.Characteristics) > 0 {
		result.Characteristics = &clusterTemplate.Spec.Characteristics
	}

	if options.IsIncluded(commonapi.ExtensionsAttribute) {
		result.Extensions = &clusterTemplateExtensions
	}

	return result, nil
}
