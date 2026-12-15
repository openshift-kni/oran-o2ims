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
	"net/http/httptest"
	"net/url"
	"testing"

	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/internal/provisioning"
	api "github.com/openshift-kni/oran-o2ims/internal/service/artifacts/api/generated"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/validation"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const (
	artifactTemplateName    = "sno-ran-du"
	artifactTemplateVersion = "v4-20-15-1"
	artifactResourceName    = artifactTemplateName + "." + artifactTemplateVersion
)

var artifactTemplatesPath = constants.O2IMSArtifactsBaseURL + "/managedInfrastructureTemplates"

type artifactReferenceFixture struct {
	t         *testing.T
	handler   http.Handler
	client    client.Client
	gets      []client.ObjectKey
	allowList bool
	getError  error
}

func newArtifactReferenceFixture(t *testing.T) *artifactReferenceFixture {
	t.Helper()
	g := NewWithT(t)
	fixture := &artifactReferenceFixture{t: t}
	scheme := runtime.NewScheme()
	g.Expect(corev1.AddToScheme(scheme)).To(Succeed())
	g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())

	var objects []client.Object
	for namespace, id := range map[string]string{
		"tenant-a": "fa242779-dfef-414e-b2b1-3b75d6f6b65d",
		"tenant-b": "ba242779-dfef-414e-b2b1-3b75d6f6b65d",
	} {
		objects = append(objects,
			&provisioningv1alpha1.ClusterTemplate{
				ObjectMeta: metav1.ObjectMeta{Name: artifactResourceName, Namespace: namespace},
				Spec: provisioningv1alpha1.ClusterTemplateSpec{
					Name: artifactTemplateName, Version: artifactTemplateVersion,
					Description: "Template for " + namespace, Release: "4.20.15", TemplateID: id,
					TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
						ClusterInstanceDefaults: "cluster-defaults", PolicyTemplateDefaults: "policy-defaults",
					},
					TemplateParameterSchema: runtime.RawExtension{Raw: []byte(`{"type":"object","properties":{
						"clusterInstanceParameters":{"type":"object","properties":{"baseDomain":{"type":"string"}}},
						"policyTemplateParameters":{"type":"object","properties":{"site":{"type":"string"}}}
					}}`)},
				},
				Status: provisioningv1alpha1.ClusterTemplateStatus{Conditions: []metav1.Condition{{
					Type: string(provisioningv1alpha1.CTconditionTypes.Validated), Status: metav1.ConditionTrue,
				}}},
			},
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "cluster-defaults", Namespace: namespace},
				Data:       map[string]string{ctlrutils.ClusterInstanceTemplateDefaultsConfigmapKey: "baseDomain: " + namespace + ".example.com\n"},
			},
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "policy-defaults", Namespace: namespace},
				Data:       map[string]string{ctlrutils.PolicyTemplateDefaultsConfigmapKey: "site: " + namespace + "\n"},
			},
		)
	}
	fixture.client = fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			fixture.gets = append(fixture.gets, key)
			if _, ok := obj.(*provisioningv1alpha1.ClusterTemplate); ok && fixture.getError != nil {
				return fixture.getError
			}
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*provisioningv1alpha1.ClusterTemplateList); ok && !fixture.allowList {
				t.Error("template and defaults reads must not list ClusterTemplates")
				return fmt.Errorf("unexpected ClusterTemplate list")
			}
			return c.List(ctx, list, opts...)
		},
	}).Build()

	swagger, err := api.GetSwagger()
	g.Expect(err).ToNot(HaveOccurred())
	filterAdapter, err := middleware.NewFilterAdapterFromSwagger(slog.Default(), swagger)
	g.Expect(err).ToNot(HaveOccurred())
	strict := api.NewStrictHandlerWithOptions(&ArtifactsServer{HubClient: fixture.client}, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: middleware.GetOranReqErrFunc(), ResponseErrorHandlerFunc: middleware.GetOranRespErrFunc(),
	})
	fixture.handler = api.HandlerWithOptions(strict, api.StdHTTPServerOptions{
		BaseRouter: http.NewServeMux(),
		Middlewares: []api.MiddlewareFunc{
			middleware.OpenAPIValidation(swagger), middleware.ResponseFilter(filterAdapter),
		},
		ErrorHandlerFunc: middleware.GetOranReqErrFunc(),
	})
	return fixture
}

func (f *artifactReferenceFixture) get(path string) *httptest.ResponseRecorder {
	f.t.Helper()
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestArtifactDiscoveryReferences(t *testing.T) {
	g := NewWithT(t)
	fixture := newArtifactReferenceFixture(t)
	fixture.allowList = true
	recorder := fixture.get(artifactTemplatesPath)
	fixture.allowList = false
	g.Expect(recorder.Code).To(Equal(http.StatusOK), recorder.Body.String())
	var templates []api.ManagedInfrastructureTemplate
	g.Expect(json.Unmarshal(recorder.Body.Bytes(), &templates)).To(Succeed())
	g.Expect(templates).To(HaveLen(2))

	for _, template := range templates {
		t.Run(template.Name, func(t *testing.T) {
			g := NewWithT(t)
			reference, err := validation.ParseClusterTemplateReference(template.Name, template.Version)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(reference.Name).To(Equal(artifactResourceName))
			path := artifactTemplatesPath + "/" + template.Name + "." + template.Version

			fixture.gets = nil
			recorder := fixture.get(path)
			g.Expect(recorder.Code).To(Equal(http.StatusOK), recorder.Body.String())
			var details api.ManagedInfrastructureTemplate
			g.Expect(json.Unmarshal(recorder.Body.Bytes(), &details)).To(Succeed())
			g.Expect(details.Name).To(Equal(template.Name))
			g.Expect(details.ArtifactResourceId).To(Equal(template.ArtifactResourceId))
			g.Expect(details.Description).To(Equal("Template for " + reference.Namespace))
			g.Expect(fixture.gets).To(Equal([]client.ObjectKey{reference}))

			fixture.gets = nil
			recorder = fixture.get(path + "/defaults")
			g.Expect(recorder.Code).To(Equal(http.StatusOK), recorder.Body.String())
			var defaults api.ManagedInfrastructureTemplateDefaults
			g.Expect(json.Unmarshal(recorder.Body.Bytes(), &defaults)).To(Succeed())
			g.Expect(defaults.ClusterInstanceDefaults).ToNot(BeNil())
			g.Expect(*defaults.ClusterInstanceDefaults).To(HaveKeyWithValue("editable", HaveKeyWithValue("baseDomain", reference.Namespace+".example.com")))
			g.Expect(defaults.PolicyTemplateDefaults).ToNot(BeNil())
			g.Expect(*defaults.PolicyTemplateDefaults).To(HaveKeyWithValue("editable", HaveKeyWithValue("site", reference.Namespace)))
			g.Expect(fixture.gets).To(Equal([]client.ObjectKey{
				reference,
				{Namespace: reference.Namespace, Name: "cluster-defaults"},
				{Namespace: reference.Namespace, Name: "policy-defaults"},
			}))

			request := &provisioningv1alpha1.ProvisioningRequest{Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName: template.Name, TemplateVersion: template.Version,
			}}
			selected, err := provisioning.GetClusterTemplateRef(context.Background(), fixture.client, request)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(client.ObjectKeyFromObject(selected)).To(Equal(reference))
		})
	}
}

func TestArtifactDiscoveryFiltersQualifiedName(t *testing.T) {
	g := NewWithT(t)
	fixture := newArtifactReferenceFixture(t)
	fixture.allowList = true
	recorder := fixture.get(artifactTemplatesPath + "?filter=" + url.QueryEscape("(eq,name,tenant-b~"+artifactTemplateName+")"))
	g.Expect(recorder.Code).To(Equal(http.StatusOK), recorder.Body.String())
	var templates []api.ManagedInfrastructureTemplate
	g.Expect(json.Unmarshal(recorder.Body.Bytes(), &templates)).To(Succeed())
	g.Expect(templates).To(HaveLen(1))
	g.Expect(templates[0].Name).To(Equal("tenant-b~" + artifactTemplateName))
}

func TestArtifactReadRejectsInvalidID(t *testing.T) {
	for _, id := range []string{
		artifactResourceName, "~" + artifactResourceName, "tenant-a~", "tenant-a~" + artifactTemplateName,
		"tenant-a~other~" + artifactResourceName, "invalid.namespace~" + artifactResourceName, "tenant-a~sno_ran_du.v1",
	} {
		for _, suffix := range []string{"", "/defaults"} {
			t.Run(id+suffix, func(t *testing.T) {
				g := NewWithT(t)
				fixture := newArtifactReferenceFixture(t)
				recorder := fixture.get(artifactTemplatesPath + "/" + id + suffix)
				g.Expect(recorder.Code).To(Equal(http.StatusBadRequest), recorder.Body.String())
				g.Expect(recorder.Body.String()).To(ContainSubstring("namespace~name.version"))
				g.Expect(fixture.gets).To(BeEmpty())
			})
		}
	}
}

func TestArtifactReadDoesNotFallBackToOtherNamespacesOrVersions(t *testing.T) {
	for _, id := range []string{"missing~" + artifactResourceName, "tenant-a~sno-ran-du.v2"} {
		for _, suffix := range []string{"", "/defaults"} {
			t.Run(id+suffix, func(t *testing.T) {
				g := NewWithT(t)
				fixture := newArtifactReferenceFixture(t)
				recorder := fixture.get(artifactTemplatesPath + "/" + id + suffix)
				g.Expect(recorder.Code).To(Equal(http.StatusNotFound), recorder.Body.String())
				reference, err := validation.ParseClusterTemplateID(id)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(recorder.Body.String()).To(ContainSubstring(reference.String()))
				g.Expect(fixture.gets).To(HaveLen(1))
			})
		}
	}
}

func TestArtifactReadReportsLookupFailures(t *testing.T) {
	for _, suffix := range []string{"", "/defaults"} {
		t.Run(suffix, func(t *testing.T) {
			g := NewWithT(t)
			fixture := newArtifactReferenceFixture(t)
			fixture.getError = fmt.Errorf("test lookup failure")
			recorder := fixture.get(artifactTemplatesPath + "/tenant-a~" + artifactResourceName + suffix)
			g.Expect(recorder.Code).To(Equal(http.StatusInternalServerError), recorder.Body.String())
			g.Expect(fixture.gets).To(Equal([]client.ObjectKey{{Namespace: "tenant-a", Name: artifactResourceName}}))
		})
	}
}

func TestArtifactLookupPreservesAPIErrors(t *testing.T) {
	g := NewWithT(t)
	fixture := newArtifactReferenceFixture(t)
	fixture.getError = apierrors.NewForbidden(schema.GroupResource{Resource: "clustertemplates"}, artifactResourceName, fmt.Errorf("access denied"))
	_, err := getClusterTemplateById(context.Background(), fixture.client, "tenant-a~"+artifactResourceName)
	g.Expect(apierrors.IsForbidden(err)).To(BeTrue())
	g.Expect(err.Error()).To(ContainSubstring("tenant-a/" + artifactResourceName))
}
