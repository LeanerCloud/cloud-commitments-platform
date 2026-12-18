package api

import (
	"context"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/mock"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

const nilExecutionID = "88888888-8888-4888-8888-888888888888"

func TestLoadViewableExecution_NilExecutionIs404ForUnrestrictedAndScopedCallers(t *testing.T) {
	for name, tc := range map[string]struct {
		ctx   context.Context
		setup func(*MockAuthService)
	}{
		"unrestricted": {ctx: adminCtx()},
		"scoped": {ctx: sessionPrincipalCtx(), setup: func(m *MockAuthService) {
			m.On("HasPermissionAPI", mock.Anything, "u1", "view", "purchases").Return(true, nil)
			m.On("GetAllowedAccountsAPI", mock.Anything, "u1").Return([]string{"acct-1"}, nil)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := new(MockConfigStore)
			store.On("GetExecutionByID", mock.Anything, nilExecutionID).Return((*config.PurchaseExecution)(nil), nil)
			h := &Handler{config: store}
			if tc.setup != nil {
				m := new(MockAuthService)
				tc.setup(m)
				h.auth = m
			}
			req := &events.LambdaFunctionURLRequest{}
			_, err := h.loadViewableExecution(tc.ctx, req, nilExecutionID)
			requireStatus(t, err, 404)
			_, err = h.getPurchaseDetails(tc.ctx, req, nilExecutionID)
			requireStatus(t, err, 404)
		})
	}
}

func TestLoadViewableExecution_OutOfScopeBodyMatchesMissing(t *testing.T) {
	store := new(MockConfigStore)
	store.On("GetExecutionByID", mock.Anything, nilExecutionID).Return(&config.PurchaseExecution{ExecutionID: nilExecutionID}, nil)
	m := new(MockAuthService)
	m.On("HasPermissionAPI", mock.Anything, "u1", "view", "purchases").Return(true, nil)
	m.On("GetAllowedAccountsAPI", mock.Anything, "u1").Return([]string{"acct-1"}, nil)
	h := &Handler{config: store, auth: m}

	_, err := h.loadViewableExecution(sessionPrincipalCtx(), &events.LambdaFunctionURLRequest{}, nilExecutionID)
	requireStatus(t, err, 404)
	ce, _ := IsClientError(err)
	if ce.message != "execution not found" {
		t.Fatalf("out-of-scope body %q differs from the missing-execution body", ce.message)
	}
}
