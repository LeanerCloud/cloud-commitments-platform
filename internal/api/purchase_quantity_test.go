package api

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func setupQuantityTestHandler(t *testing.T, mockStore *MockConfigStore, mockPurchase *MockPurchaseManager, session *Session, perms []auth.Permission, stored ...config.RecommendationRecord) *Handler {
	t.Helper()
	mockAuth := new(MockAuthService)
	t.Cleanup(func() {
		mockAuth.AssertExpectations(t)
		mockStore.AssertExpectations(t)
		mockPurchase.AssertExpectations(t)
	})
	mockAuth.On("ValidateSession", mock.Anything, "qty-token").Return(session, nil)
	if len(perms) == 0 {
		mockAuth.grantAdminPurchaser()
	} else {
		mockAuth.grantPermissions(perms)
	}
	if len(stored) > 0 {
		expectStoredRecs(mockStore, stored...)
	}
	mockStore.On("GetGlobalConfig", mock.Anything).Return(&config.GlobalConfig{}, nil).Maybe()
	mockStore.On("GetPendingExecutions", mock.Anything).Return([]config.PurchaseExecution{}, nil).Maybe()
	mockStore.On("SavePurchaseExecution", mock.Anything, mock.Anything).Return(nil).Maybe()
	mockPurchase.On("DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, "", nil).Maybe()
	return &Handler{config: mockStore, auth: mockAuth, purchase: mockPurchase}
}

func qtyReq(body string) *events.LambdaFunctionURLRequest {
	return &events.LambdaFunctionURLRequest{
		Headers: map[string]string{"Authorization": "Bearer qty-token"},
		Body:    body,
	}
}

func storedEC2Rec(count int) config.RecommendationRecord {
	return config.RecommendationRecord{
		ID:       "aws|123456789012|ec2|us-east-1|m5.large||1|all-upfront",
		Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large",
		Count: count, Term: 1, Payment: "all-upfront", UpfrontCost: float64(count * 1000), Savings: float64(count * 200), CommitmentCurrency: "USD",
	}
}

func TestHandler_executePurchase_QuantityAboveRecommendedRefused(t *testing.T) {
	ctx := context.Background()
	session := &Session{UserID: "11111111-1111-1111-1111-111111111111", Email: "buyer@example.com"}
	mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
	handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(5))

	var logBuf bytes.Buffer
	prevOut := logging.SetOutput(&logBuf)
	t.Cleanup(func() { logging.SetOutput(prevOut) })

	_, err := handler.executePurchase(ctx, qtyReq(`{"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":8,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true}],"execute_mode":"direct"}`))
	require.Error(t, err)

	ce, ok := IsClientError(err)
	require.True(t, ok, "expected clientError, got: %v", err)
	assert.Equal(t, 422, ce.code)

	status, body := handler.handleRequestError(err)
	assert.Equal(t, 422, status)
	raw, marshalErr := json.Marshal(body)
	require.NoError(t, marshalErr)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))

	assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", decoded["code"])
	assert.Equal(t, common.QuantityOverridePhrase(8, 5), decoded["required_confirmation"])
	over, ok := decoded["over_recommended"].([]any)
	require.True(t, ok, "expected over_recommended slice in body: %v", decoded)
	require.Len(t, over, 1)
	item := over[0].(map[string]any)
	assert.Equal(t, float64(0), item["index"])
	assert.Equal(t, float64(5), item["recommended"])
	assert.Equal(t, float64(8), item["requested"])
	assert.NotEmpty(t, item["description"])

	logged := logBuf.String()
	assert.Contains(t, logged, "purchase_quantity_refused")
	assert.Contains(t, logged, session.UserID)
	assert.Contains(t, logged, "requested=8")
	assert.Contains(t, logged, "recommended=5")

	mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
	mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestHandler_executePurchase_ConfirmationDoesNotAuthorizeInP1(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	session := &Session{UserID: "11111111-1111-1111-1111-111111111112", Email: "buyer@example.com"}
	mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
	handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(5))

	_, err := handler.executePurchase(ctx, qtyReq(`{"quantity_override_confirmation":"buy 8 instead of 5","recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":8,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true}],"execute_mode":"direct"}`))
	require.Error(t, err)
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 422, ce.code)
	assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", ce.Details()["code"])
	assert.Equal(t, common.QuantityOverridePhrase(8, 5), ce.Details()["required_confirmation"])
	mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
	mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestHandler_executePurchase_DuplicateRowsAggregatedAndRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name string
		body string
	}{
		{
			name: "without recommended_count",
			body: `{"recommendations":[` +
				`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":true},` +
				`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":false}` +
				`],"execute_mode":"direct"}`,
		},
		{
			name: "with recommended_count matching per-row count still yields QUANTITY_ABOVE_RECOMMENDED",
			body: `{"recommendations":[` +
				`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":true},` +
				`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":false}` +
				`],"execute_mode":"direct"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session := &Session{UserID: "22222222-2222-2222-2222-222222222222", Email: "buyer@example.com"}
			mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
			handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(5))

			_, err := handler.executePurchase(ctx, qtyReq(tc.body))
			require.Error(t, err)
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 422, ce.code)
			assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", ce.Details()["code"])
			assert.Equal(t, common.QuantityOverridePhrase(10, 5), ce.Details()["required_confirmation"])
			mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
			mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestHandler_executePurchase_CaseFoldingAggregatedDistinctVariantsSeparate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("case-folding variants collide and refuse", func(t *testing.T) {
		t.Parallel()
		session := &Session{UserID: "33333333-3333-3333-3333-333333333333", Email: "buyer@example.com"}
		mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
		handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(4))

		body := `{"recommendations":[` +
			`{"provider":"AWS","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":3,"term":1,"payment":"ALL-UPFRONT","upfront_cost":3000,"savings":600,"selected":true},` +
			`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":3,"term":1,"payment":"all-upfront","upfront_cost":3000,"savings":600,"selected":true}]}`
		_, err := handler.executePurchase(ctx, qtyReq(body))
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 422, ce.code)
		assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", ce.Details()["code"])
		assert.Equal(t, common.QuantityOverridePhrase(6, 4), ce.Details()["required_confirmation"])
		mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
		mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("distinct term and payment variants are separate keys", func(t *testing.T) {
		t.Parallel()
		session := &Session{UserID: "33333333-3333-3333-3333-333333333334", Email: "buyer@example.com"}
		monthly := 200.0
		storedB := config.RecommendationRecord{
			ID:       "aws|123456789012|ec2|us-east-1|m5.large||3|no-upfront",
			Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large",
			Count: 4, Term: 3, Payment: "no-upfront", UpfrontCost: 0, MonthlyCost: &monthly, Savings: 1200, CommitmentCurrency: "USD",
		}
		mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
		handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(4), storedB)

		body := `{"recommendations":[` +
			`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":4,"term":1,"payment":"all-upfront","upfront_cost":4000,"savings":800,"selected":true},` +
			`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":4,"term":3,"payment":"no-upfront","upfront_cost":0,"monthly_cost":200,"savings":1200,"selected":true}],` +
			`"execute_mode":"direct"}`
		_, err := handler.executePurchase(ctx, qtyReq(body))
		require.NoError(t, err)
	})
}

func TestHandler_executePurchase_StaleRecommendedCountReturnsRecommendationChanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name string
		body string
	}{
		{
			name: "stale full-capacity client count",
			body: `{"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":true}]}`,
		},
		{
			name: "stale half-capacity client count",
			body: `{"capacity_percent":50,"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":10,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":true}]}`,
		},
		{
			name: "spoofing recommended_count with confirmation still refuses without authorizing",
			body: `{"quantity_override_confirmation":"buy 12 instead of 3","recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":12,"recommended_count":12,"term":1,"payment":"all-upfront","upfront_cost":12000,"savings":2400,"selected":true}],"execute_mode":"direct"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session := &Session{UserID: "44444444-4444-4444-4444-444444444444", Email: "buyer@example.com"}
			mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
			handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(3))

			_, err := handler.executePurchase(ctx, qtyReq(tc.body))
			require.Error(t, err)
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 422, ce.code)
			assert.Contains(t, ce.Error(), "recommendations changed, refresh and review")
			details := ce.Details()
			assert.Equal(t, "RECOMMENDATION_CHANGED", details["code"])
			_, hasConfirm := details["required_confirmation"]
			assert.False(t, hasConfirm, "RECOMMENDATION_CHANGED must not include required_confirmation")
			mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
			mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestHandler_executePurchase_QuantityGuardOrderingAndExemptions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("savings plan recommendations are unaffected", func(t *testing.T) {
		t.Parallel()
		session := &Session{UserID: "55555555-5555-5555-5555-555555555555", Email: "buyer@example.com"}
		spDetails, err := json.Marshal(common.SavingsPlanDetails{HourlyCommitment: 10.0, Currency: "USD"})
		require.NoError(t, err)
		stored := config.RecommendationRecord{
			ID:       "aws|123456789012|savings-plans-compute|us-east-1|compute||1|all-upfront",
			Provider: "aws", Service: "savings-plans-compute", Region: "us-east-1", ResourceType: "compute",
			Count: 1, Term: 1, Payment: "all-upfront", UpfrontCost: 87600, Savings: 12000, CommitmentCurrency: "USD", Details: spDetails,
		}
		mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
		handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, stored)

		_, err = handler.executePurchase(ctx, qtyReq(`{"capacity_percent":50,"recommendations":[{"provider":"aws","service":"savings-plans-compute","region":"us-east-1","resource_type":"compute","count":1,"term":1,"payment":"all-upfront","upfront_cost":43800,"savings":6000,"selected":true}],"execute_mode":"direct"}`))
		require.NoError(t, err)
	})

	t.Run("unmatched rec returns 409 before 422", func(t *testing.T) {
		t.Parallel()
		session := &Session{UserID: "55555555-5555-5555-5555-555555555556", Email: "buyer@example.com"}
		mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
		handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(5))

		body := `{"recommendations":[` +
			`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":8,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true},` +
			`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"c5.xlarge","count":1,"term":1,"payment":"all-upfront","upfront_cost":1000,"savings":200,"selected":true}]}`
		_, err := handler.executePurchase(ctx, qtyReq(body))
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 409, ce.code)
		mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
		mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("422 runs before T32 cap and RBAC cap with no side effects", func(t *testing.T) {
		t.Parallel()
		session := &Session{UserID: "55555555-5555-5555-5555-555555555557", Email: "buyer@example.com"}
		perms := []auth.Permission{
			{Action: auth.ActionExecute, Resource: auth.ResourcePurchases, Constraints: &auth.PermissionConstraints{MaxPurchaseAmount: 1000}},
			{Action: auth.ActionExecuteAny, Resource: auth.ResourcePurchases},
		}
		stored := config.RecommendationRecord{
			ID:       "aws|123456789012|ec2|us-east-1|m5.24xlarge||3|all-upfront",
			Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.24xlarge",
			Count: 5, Term: 3, Payment: "all-upfront", UpfrontCost: 6_000_000, Savings: 100_000, CommitmentCurrency: "USD",
		}
		mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
		handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, perms, stored)

		_, err := handler.executePurchase(ctx, qtyReq(`{"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.24xlarge","count":10,"term":3,"payment":"all-upfront","upfront_cost":12000000,"savings":200000,"selected":true}],"execute_mode":"direct"}`))
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 422, ce.code)
		assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", ce.Details()["code"])
		mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
		mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})
}

func TestPricingFunctionsNotCalledByLadderFirePaths(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()

	apiFiles, err := filepath.Glob("*.go")
	require.NoError(t, err)
	callers := map[string]map[string]bool{
		"priceRecommendationsFromStore":      {},
		"priceAndEnforcePurchaseConstraints": {},
		"priceFromStored":                    {},
	}
	for _, path := range apiFiles {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, parseErr)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var name string
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				if _, tracked := callers[name]; tracked {
					callers[name][fn.Name.Name] = true
				}
				return true
			})
		}
	}
	assert.Equal(t, map[string]bool{"priceAndEnforcePurchaseConstraints": true}, callers["priceRecommendationsFromStore"])
	assert.Equal(t, map[string]bool{"validateExecutePurchaseRequest": true}, callers["priceAndEnforcePurchaseConstraints"])
	assert.Equal(t, map[string]bool{"priceRecommendationsFromStore": true}, callers["priceFromStored"])

	ladderFiles, err := filepath.Glob(filepath.Join("..", "purchase", "ladder_fire*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, ladderFiles, "expected ladder_fire*.go files in internal/purchase")
	for _, path := range ladderFiles {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, parseErr)
		for _, imp := range file.Imports {
			assert.NotContains(t, imp.Path.Value, "internal/api", "ladder_fire must not import internal/api")
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				assert.NotEqual(t, "priceRecommendationsFromStore", id.Name, "unexpected reference in %s", path)
				assert.NotEqual(t, "priceFromStored", id.Name, "unexpected reference in %s", path)
			}
			return true
		})
	}
}
