package api

import (
	"context"
	"errors"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type erroringLimiter struct{ RateLimiterInterface }

func (erroringLimiter) AllowWithUser(context.Context, string, string) (bool, error) {
	return false, errors.New("limiter down")
}

func (f *previewFixture) callAs(token, body string) error {
	_, err := f.h.previewPlan(context.Background(), &events.LambdaFunctionURLRequest{Headers: map[string]string{"Authorization": "Bearer " + token}, Body: body})
	return err
}

func TestPlanPreviewRateLimit_KeyIsKnownAndSixtyPerMinute(t *testing.T) {
	assert.NotPanics(t, func() { assertRateLimitKeysKnown(planPreviewRateLimitKey) })
	assert.Equal(t, NewRateLimitConfig(60, 60), getDefaultRateLimits()[planPreviewRateLimitKey])
}

func TestPreviewPlan_RateLimitedPerUser(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	f.h.auth.(*MockAuthService).On("ValidateSession", mock.Anything, "tok2").Return(&Session{UserID: "u-2"}, nil)
	f.h.rateLimiter = NewInMemoryRateLimiter()
	body := previewBody(80, "weekly-25pct", "")
	for i := 0; i < 60; i++ {
		require.NoError(t, f.callAs("tok", body), "request %d", i+1)
	}
	err := f.callAs("tok", body)
	requireStatus(t, err, 429)
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, "60", ce.headers["Retry-After"])
	require.NoError(t, f.callAs("tok2", body), "another user keeps its own budget")
}

func TestPreviewPlan_RateLimiterErrorFailsOpen(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	f.h.rateLimiter = erroringLimiter{}
	require.NoError(t, f.callAs("tok", previewBody(80, "weekly-25pct", "")))
}

func TestPreviewPlan_ForbiddenCallerDoesNotSpendTheBudget(t *testing.T) {
	f := newPreviewFixture(t, []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourcePlans}}, nil, e2eRDS(100))
	f.h.rateLimiter = NewInMemoryRateLimiter()
	for i := 0; i < 61; i++ {
		requireStatus(t, f.callAs("tok", previewBody(80, "weekly-25pct", "")), 403)
	}
}
