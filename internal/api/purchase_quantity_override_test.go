package api

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestHandler_executePurchase_QuantityOverrideAuthorizesAndAudits(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		phrase string
	}{
		{"exact phrase", "buy 8 instead of 5"},
		{"trimmed surrounding whitespace", "  buy 8 instead of 5 \t\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := &Session{UserID: "66666666-6666-6666-6666-666666666661", Email: "buyer@example.com"}
			mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
			mockAuth := new(MockAuthService)
			t.Cleanup(func() {
				mockAuth.AssertExpectations(t)
				mockStore.AssertExpectations(t)
				mockPurchase.AssertExpectations(t)
			})
			mockAuth.On("ValidateSession", mock.Anything, "qty-token").Return(session, nil)
			mockAuth.grantAdminPurchaser()
			expectStoredRecs(mockStore, storedEC2Rec(5))
			mockStore.On("GetGlobalConfig", mock.Anything).Return(&config.GlobalConfig{}, nil)
			mockStore.On("GetPendingExecutions", mock.Anything).Return([]config.PurchaseExecution{}, nil)
			var saved *config.PurchaseExecution
			mockStore.On("SavePurchaseExecution", mock.Anything, mock.AnythingOfType("*config.PurchaseExecution")).
				Run(func(args mock.Arguments) { saved = args.Get(1).(*config.PurchaseExecution) }).
				Return(nil)
			mockPurchase.On("DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, "", nil)

			var logBuf bytes.Buffer
			prevOut := logging.SetOutput(&logBuf)
			t.Cleanup(func() { logging.SetOutput(prevOut) })

			handler := &Handler{config: mockStore, auth: mockAuth, purchase: mockPurchase}
			body := `{"quantity_override_confirmation":` + strconv.Quote(tc.phrase) + `,"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":8,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true}],"execute_mode":"direct"}`
			_, err := handler.executePurchase(ctx, qtyReq(body))
			require.NoError(t, err)
			require.NotNil(t, saved)
			require.NotNil(t, saved.QuantityOverride)
			assert.Equal(t, "buyer@example.com", saved.QuantityOverride.OverriddenBy)
			assert.Equal(t, "buy 8 instead of 5", saved.QuantityOverride.Phrase)
			assert.False(t, saved.QuantityOverride.OverriddenAt.IsZero())
			require.Len(t, saved.QuantityOverride.Items, 1)
			assert.Equal(t, 5, saved.QuantityOverride.Items[0].Recommended)
			assert.Equal(t, 8, saved.QuantityOverride.Items[0].Requested)
			assert.NotEmpty(t, saved.QuantityOverride.Items[0].Key)
			assert.NotEmpty(t, saved.QuantityOverride.Items[0].Description)

			logged := logBuf.String()
			assert.Contains(t, logged, "purchase_quantity_override")
			assert.Contains(t, logged, session.UserID)
			assert.Contains(t, logged, "requested=8")
			assert.Contains(t, logged, "recommended=5")
		})
	}
}

func TestHandler_executePurchase_QuantityOverrideStillEnforcesT32Cap(t *testing.T) {
	ctx := context.Background()
	session := &Session{UserID: "66666666-6666-6666-6666-666666666662", Email: "buyer@example.com"}
	stored := config.RecommendationRecord{
		ID:       "aws|123456789012|ec2|us-east-1|m5.24xlarge||3|all-upfront",
		Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.24xlarge",
		Count: 5, Term: 3, Payment: "all-upfront", UpfrontCost: 6_000_000, Savings: 100_000, CommitmentCurrency: "USD",
	}
	mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
	handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, stored)

	var logBuf bytes.Buffer
	prevOut := logging.SetOutput(&logBuf)
	t.Cleanup(func() { logging.SetOutput(prevOut) })

	body := `{"quantity_override_confirmation":"buy 10 instead of 5","recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.24xlarge","count":10,"term":3,"payment":"all-upfront","upfront_cost":12000000,"savings":200000,"selected":true}],"execute_mode":"direct"}`
	_, err := handler.executePurchase(ctx, qtyReq(body))
	require.Error(t, err)
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 400, ce.code)
	assert.Contains(t, ce.Error(), "total commitment")
	assert.NotContains(t, logBuf.String(), "purchase_quantity_override")
	mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
	mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestHandler_executePurchase_QuantityOverrideRejectsInvalidPhrases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name       string
		phrase     string
		wantPhrase string
		reqCount   int
	}{
		{"wrong phrase", "buy 9 instead of 5", common.QuantityOverridePhrase(8, 5), 8},
		{"wrong case", "Buy 8 instead of 5", common.QuantityOverridePhrase(8, 5), 8},
		{"extra internal space", "buy  8 instead of 5", common.QuantityOverridePhrase(8, 5), 8},
		{"count changed between refusal and confirmation", "buy 8 instead of 5", common.QuantityOverridePhrase(9, 5), 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session := &Session{UserID: "66666666-6666-6666-6666-666666666663", Email: "buyer@example.com"}
			mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
			handler := setupQuantityTestHandler(t, mockStore, mockPurchase, session, nil, storedEC2Rec(5))

			body := `{"quantity_override_confirmation":` + strconv.Quote(tc.phrase) + `,"recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":` + strconv.Itoa(tc.reqCount) + `,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true}],"execute_mode":"direct"}`
			_, err := handler.executePurchase(ctx, qtyReq(body))
			require.Error(t, err)
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 422, ce.code)
			assert.Equal(t, "QUANTITY_ABOVE_RECOMMENDED", ce.Details()["code"])
			assert.Equal(t, tc.wantPhrase, ce.Details()["required_confirmation"])
			mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
			mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestHandler_executePurchase_DuplicateRowsAuthorizedBySummedPhrase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	session := &Session{UserID: "66666666-6666-6666-6666-666666666664", Email: "buyer@example.com"}
	mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
	mockAuth := new(MockAuthService)
	t.Cleanup(func() {
		mockAuth.AssertExpectations(t)
		mockStore.AssertExpectations(t)
		mockPurchase.AssertExpectations(t)
	})
	mockAuth.On("ValidateSession", mock.Anything, "qty-token").Return(session, nil)
	mockAuth.grantAdminPurchaser()
	expectStoredRecs(mockStore, storedEC2Rec(5))
	mockStore.On("GetGlobalConfig", mock.Anything).Return(&config.GlobalConfig{}, nil)
	mockStore.On("GetPendingExecutions", mock.Anything).Return([]config.PurchaseExecution{}, nil)
	var saved *config.PurchaseExecution
	mockStore.On("SavePurchaseExecution", mock.Anything, mock.AnythingOfType("*config.PurchaseExecution")).
		Run(func(args mock.Arguments) { saved = args.Get(1).(*config.PurchaseExecution) }).
		Return(nil)
	mockPurchase.On("DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, "", nil)

	handler := &Handler{config: mockStore, auth: mockAuth, purchase: mockPurchase}
	body := `{"quantity_override_confirmation":"buy 10 instead of 5","recommendations":[` +
		`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":true},` +
		`{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":5,"recommended_count":5,"term":1,"payment":"all-upfront","upfront_cost":5000,"savings":1000,"selected":false}],` +
		`"execute_mode":"direct"}`
	_, err := handler.executePurchase(ctx, qtyReq(body))
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.NotNil(t, saved.QuantityOverride)
	assert.Equal(t, "buy 10 instead of 5", saved.QuantityOverride.Phrase)
	require.Len(t, saved.QuantityOverride.Items, 1)
	assert.Equal(t, 5, saved.QuantityOverride.Items[0].Recommended)
	assert.Equal(t, 10, saved.QuantityOverride.Items[0].Requested)
}

func TestHandler_executePurchase_QuantityOverrideIdempotencyCollision(t *testing.T) {
	ctx := context.Background()
	session := &Session{UserID: "66666666-6666-6666-6666-666666666665", Email: "buyer@example.com"}
	creatorID := session.UserID
	existingRec := storedEC2Rec(5)
	existingRec.Count = 8
	existingRec.UpfrontCost = 8000
	existingRec.Savings = 1600
	existing := config.PurchaseExecution{
		ExecutionID:      "existing-override-exec-1",
		Status:           "pending",
		ScheduledDate:    time.Now(),
		Source:           common.PurchaseSourceWeb,
		CapacityPercent:  100,
		CreatedByUserID:  &creatorID,
		Recommendations:  []config.RecommendationRecord{existingRec},
		TotalUpfrontCost: 8000,
		EstimatedSavings: 1600,
	}

	mockStore, mockPurchase := new(MockConfigStore), new(MockPurchaseManager)
	mockAuth := new(MockAuthService)
	t.Cleanup(func() {
		mockAuth.AssertExpectations(t)
		mockStore.AssertExpectations(t)
		mockPurchase.AssertExpectations(t)
	})
	mockAuth.On("ValidateSession", mock.Anything, "qty-token").Return(session, nil)
	mockAuth.grantAdminPurchaser()
	expectStoredRecs(mockStore, storedEC2Rec(5))
	mockStore.On("GetGlobalConfig", mock.Anything).Return(&config.GlobalConfig{}, nil)
	mockStore.On("GetPendingExecutions", mock.Anything).Return([]config.PurchaseExecution{existing}, nil)

	var logBuf bytes.Buffer
	prevOut := logging.SetOutput(&logBuf)
	t.Cleanup(func() { logging.SetOutput(prevOut) })

	handler := &Handler{config: mockStore, auth: mockAuth, purchase: mockPurchase}
	body := `{"quantity_override_confirmation":"buy 8 instead of 5","recommendations":[{"provider":"aws","service":"ec2","region":"us-east-1","resource_type":"m5.large","count":8,"term":1,"payment":"all-upfront","upfront_cost":8000,"savings":1600,"selected":true}]}`
	res, err := handler.executePurchase(ctx, qtyReq(body))
	require.NoError(t, err)
	resp := res.(map[string]any)
	assert.Equal(t, "existing-override-exec-1", resp["execution_id"])
	assert.Equal(t, true, resp["duplicate"])
	assert.NotContains(t, logBuf.String(), "purchase_quantity_override")
	mockStore.AssertNotCalled(t, "SavePurchaseExecution", mock.Anything, mock.Anything)
	mockPurchase.AssertNotCalled(t, "DirectExecute", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}
