package api

import (
	"context"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func quoteSessionCtx(userID string) context.Context {
	return contextWithPrincipal(context.Background(), &Principal{
		Kind: PrincipalSession, Session: &Session{UserID: userID}, UserID: userID,
	})
}

func (r *quoteRig) allowSessions(allowed bool) {
	m := new(MockAuthService)
	m.On("HasPermissionAPI", mock.Anything, mock.Anything, "view", "recommendations").Return(allowed, nil)
	m.On("GetAllowedAccountsAPI", mock.Anything, mock.Anything).Return([]string(nil), nil)
	m.On("HasPermissionForConstraintsAPI", mock.Anything, mock.Anything, "view", "recommendations", mock.Anything).Return(true, nil)
	r.h.auth = m
}

func (r *quoteRig) getAs(ctx context.Context) error {
	_, err := NewRouter(r.h).Route(ctx, "GET", recRoutePath(recRouteID), &events.LambdaFunctionURLRequest{})
	return err
}

func (r *quoteRig) keyReads() int { return r.h.insurance.(*recProvider).keys }

func TestInsuranceQuoteRateLimit_KeyIsKnownAndThirtyPerMinute(t *testing.T) {
	assert.NotPanics(t, func() { assertRateLimitKeysKnown(insuranceQuoteRateLimitKey) })
	assert.Equal(t, NewRateLimitConfig(30, 60), getDefaultRateLimits()[insuranceQuoteRateLimitKey])
}

func TestInsuranceQuoteRateLimit_ThirtyFirstIs429WithoutVendorOrKeyRead(t *testing.T) {
	r := newQuoteRig(t)
	r.stored()
	r.allowSessions(true)
	r.h.rateLimiter = NewInMemoryRateLimiter()
	for i := 0; i < 30; i++ {
		require.NoError(t, r.getAs(quoteSessionCtx("u1")), "request %d", i+1)
	}
	items, keys := r.vend.itemCalls, r.keyReads()
	err := r.getAs(quoteSessionCtx("u1"))
	requireStatus(t, err, 429)
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, "too many requests, please try again later", ce.message)
	assert.Equal(t, "60", ce.headers["Retry-After"])
	assert.Equal(t, items, r.vend.itemCalls, "no vendor call on a 429")
	assert.Equal(t, keys, r.keyReads(), "no key read on a 429")
	require.NoError(t, r.getAs(quoteSessionCtx("u2")), "another user keeps its own budget")
}

func TestInsuranceQuoteRateLimit_ForbiddenCallerSpendsNothing(t *testing.T) {
	r := newQuoteRig(t)
	r.stored()
	r.allowSessions(false)
	r.h.rateLimiter = NewInMemoryRateLimiter()
	for i := 0; i < 31; i++ {
		requireStatus(t, r.getAs(quoteSessionCtx("u1")), 403)
	}
	r.allowSessions(true)
	require.NoError(t, r.getAs(quoteSessionCtx("u1")))
}

func TestInsuranceQuoteRateLimit_LimiterErrorFailsOpen(t *testing.T) {
	r := newQuoteRig(t)
	r.stored()
	r.h.rateLimiter = erroringLimiter{}
	require.NoError(t, r.getAs(adminCtx()))
}

func TestInsuranceQuoteRateLimit_NilLimiterIsSkipped(t *testing.T) {
	r := newQuoteRig(t)
	r.stored()
	r.h.rateLimiter = nil
	for i := 0; i < 31; i++ {
		require.NoError(t, r.getAs(adminCtx()))
	}
}
