/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/client-go/rest"
)

var _ = Describe("KubernetesAuthorizerConfig", func() {
	DescribeTable("preserves SubjectAccessReview decisions for conditions-aware callers",
		func(allowed, denied bool, expected authorizer.Decision) {
			const reason = "test RBAC decision"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer GinkgoRecover()
				Expect(r.Method).To(Equal(http.MethodPost))
				Expect(r.URL.Path).To(Equal("/apis/authorization.k8s.io/v1/subjectaccessreviews"))

				var review authorizationv1.SubjectAccessReview
				Expect(json.NewDecoder(r.Body).Decode(&review)).To(Succeed())
				Expect(review.Spec.User).To(Equal("test-user"))
				Expect(review.Spec.NonResourceAttributes).To(Equal(&authorizationv1.NonResourceAttributes{
					Path: "/O2ims_infrastructureInventory/v1/resources",
					Verb: "get",
				}))
				review.Status = authorizationv1.SubjectAccessReviewStatus{
					Allowed: allowed,
					Denied:  denied,
					Reason:  reason,
				}
				w.Header().Set("Content-Type", "application/json")
				Expect(json.NewEncoder(w).Encode(review)).To(Succeed())
			}))
			DeferCleanup(server.Close)

			config := KubernetesAuthorizerConfig{RESTConfig: &rest.Config{Host: server.URL}}
			delegate, err := config.New()
			Expect(err).ToNot(HaveOccurred())

			decision := delegate.ConditionsAwareAuthorize(context.Background(), authorizer.AttributesRecord{
				User: &user.DefaultInfo{Name: "test-user"},
				Path: "/O2ims_infrastructureInventory/v1/resources",
				Verb: "get",
			})
			Expect(decision).To(Equal(authorizer.ConditionsAwareDecisionFromParts(expected, reason, nil)))

			// The delegated Kubernetes authorizer does not support evaluating
			// conditions and must fail closed even for an allowed decision.
			result, _, err := delegate.EvaluateConditions(context.Background(), decision, nil)
			Expect(err).To(MatchError(authorizer.ErrorConditionEvaluationNotSupported))
			Expect(result).To(Equal(authorizer.DecisionDeny))
		},
		Entry("allow", true, false, authorizer.DecisionAllow),
		Entry("deny", false, true, authorizer.DecisionDeny),
		Entry("no opinion", false, false, authorizer.DecisionNoOpinion),
	)
})
