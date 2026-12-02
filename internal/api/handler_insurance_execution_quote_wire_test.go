package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

func TestExecutionQuote_ResponseShapeMatchesTheRecommendationRoute(t *testing.T) {
	shape := func(res any) map[string]any {
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		var out map[string]any
		require.NoError(t, json.Unmarshal(raw, &out))
		delete(out, "fetched_at")
		return out
	}
	r := newExecQuoteRig(t)
	r.found()
	fromExec, err := r.get(adminCtx(), execQuoteID, recRouteID)
	require.NoError(t, err)

	live := newExecQuoteRig(t)
	sched := new(MockScheduler)
	sized := live.exec.Recommendations[0]
	sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(&sized, ([]string)(nil), nil)
	live.h.scheduler = sched
	fromLive, err := NewRouter(live.h).Route(adminCtx(), "GET", recRoutePath(recRouteID), &events.LambdaFunctionURLRequest{})
	require.NoError(t, err)
	require.Equal(t, shape(fromLive), shape(fromExec))
}

func TestExecutionQuote_SendsOnlyVendorIdentityAndWritesNothing(t *testing.T) {
	r := newExecQuoteRig(t)
	r.found()
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	require.NoError(t, err)
	wire := strings.Join(r.tap.seen, "\n")
	for _, private := range []string{execQuoteID, recRouteID, "cloud-account-a", "Source-account-a", "stored-a"} {
		require.NotContains(t, wire, private)
	}
	require.Contains(t, wire, recItem)
	for _, call := range r.store.Calls {
		require.Equal(t, "GetExecutionByID", call.Method)
	}
}

func TestExecutionQuote_UnknownExecutionIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	r.store.On("GetExecutionByID", mock.Anything, execQuoteID).Return((*config.PurchaseExecution)(nil), config.ErrNotFound)
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	requireStatus(t, err, 404)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_MalformedPathIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	for _, path := range []string{"/api/insurance/executions/" + execQuoteID, "/api/insurance/executions/" + execQuoteID + "/other/" + recRouteID,
		execQuotePath(execQuoteID, recRouteID) + "/extra"} {
		_, err := NewRouter(r.h).Route(adminCtx(), "GET", path, &events.LambdaFunctionURLRequest{})
		require.ErrorIs(t, err, errNotFound, path)
	}
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_NilExecutionIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	r.store.On("GetExecutionByID", mock.Anything, execQuoteID).Return((*config.PurchaseExecution)(nil), nil)
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	requireStatus(t, err, 404)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_UnselectedRecommendationIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	r.exec.Recommendations[0].Selected = false
	r.found()
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	require.ErrorIs(t, err, errNotFound)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_RecommendationWithoutSourceAccountIs422(t *testing.T) {
	r := newExecQuoteRig(t)
	r.exec.Recommendations[0].SourceAccountID = nil
	r.found()
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	requireStatus(t, err, 422)
	r.requireNoVendorTraffic(t)
}
