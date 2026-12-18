package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func postResetStatusReq(ip, body string) *events.LambdaFunctionURLRequest {
	req := &events.LambdaFunctionURLRequest{
		RawPath: "/api/auth/reset-password/status",
		Headers: map[string]string{"content-type": "application/json"},
		Body:    body,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{
				Method:   "POST",
				Path:     "/api/auth/reset-password/status",
				SourceIP: ip,
			},
		},
	}
	return req
}

func TestHandler_resetPasswordStatus_POST_States(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name  string
		token string
		state string
		flow  string
	}{
		{name: "valid reset", token: "good-token", state: "valid", flow: "reset"},
		{name: "valid invite", token: "invite-token", state: "valid", flow: "invite"},
		{name: "expired", token: "old-token", state: "expired", flow: "reset"},
		{name: "used or invalid", token: "stale-token", state: "used", flow: "reset"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockAuth := new(MockAuthService)
			t.Cleanup(func() { mockAuth.AssertExpectations(t) })
			mockAuth.On("ResetTokenStatus", ctx, tc.token).Return(tc.state, tc.flow, nil).Once()

			h := &Handler{auth: mockAuth, rateLimiter: NewInMemoryRateLimiter()}
			req := postResetStatusReq("198.51.100.1", `{"token":"`+tc.token+`"}`)
			result, err := h.resetPasswordStatus(ctx, req)
			require.NoError(t, err)

			resp := result.(map[string]string)
			assert.Equal(t, tc.state, resp["state"])
			assert.Equal(t, tc.flow, resp["flow"])
		})
	}
}

func TestHandler_resetPasswordStatus_POST_Errors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name     string
		body     string
		query    map[string]string
		wantMsg  string
		wantCode int
	}{
		{name: "empty body", body: "", wantCode: 400, wantMsg: "token is required"},
		{name: "missing token field", body: `{}`, wantCode: 400, wantMsg: "token is required"},
		{name: "empty token", body: `{"token":""}`, wantCode: 400, wantMsg: "token is required"},
		{name: "query fallback ignored on POST", body: `{}`, query: map[string]string{"token": "qs-tok"}, wantCode: 400, wantMsg: "token is required"},
		{name: "malformed JSON", body: `{not-json`, wantCode: 400, wantMsg: "invalid request body"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockAuth := new(MockAuthService)
			t.Cleanup(func() { mockAuth.AssertExpectations(t) })
			h := &Handler{auth: mockAuth, rateLimiter: NewInMemoryRateLimiter()}
			req := postResetStatusReq("198.51.100.2", tc.body)
			req.QueryStringParameters = tc.query

			_, err := h.resetPasswordStatus(ctx, req)
			requireClientCode(t, err, tc.wantCode)
			assert.Contains(t, err.Error(), tc.wantMsg)
		})
	}
}

func TestHandler_resetPasswordStatus_POST_RateLimited(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	limit := getDefaultRateLimits()["reset_password"].MaxAttempts
	require.Greater(t, limit, 0)

	mockAuth := new(MockAuthService)
	t.Cleanup(func() { mockAuth.AssertExpectations(t) })
	mockAuth.On("ResetTokenStatus", ctx, "tok").Return("used", "reset", nil).Times(limit)

	h := &Handler{auth: mockAuth, rateLimiter: NewInMemoryRateLimiter()}
	for i := 0; i < limit; i++ {
		_, err := h.resetPasswordStatus(ctx, postResetStatusReq("198.51.100.10", `{"token":"tok"}`))
		require.NoError(t, err, "attempt %d should succeed", i+1)
	}

	// Next attempt (same IP, same "reset_password" bucket) must be throttled.
	_, err := h.resetPasswordStatus(ctx, postResetStatusReq("198.51.100.10", `{"token":"tok"}`))
	requireClientCode(t, err, 429)
}

func TestHandler_resetPasswordStatus_POST_RateLimiterErrorFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mockRL := new(MockRateLimiter)
	t.Cleanup(func() { mockRL.AssertExpectations(t) })
	mockRL.On("AllowWithIP", ctx, "198.51.100.11", "reset_password").Return(false, errors.New("limiter down")).Once()

	mockAuth := new(MockAuthService)
	t.Cleanup(func() { mockAuth.AssertExpectations(t) })

	h := &Handler{auth: mockAuth, rateLimiter: mockRL}
	_, err := h.resetPasswordStatus(ctx, postResetStatusReq("198.51.100.11", `{"token":"tok"}`))
	requireClientCode(t, err, 503)
}

func TestRouter_resetPasswordStatus_POST_And_GET_Fallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("POST JSON body routed without CSRF", func(t *testing.T) {
		t.Parallel()
		mockAuth := new(MockAuthService)
		t.Cleanup(func() { mockAuth.AssertExpectations(t) })
		mockAuth.On("ResetTokenStatus", ctx, "post-tok").Return("valid", "reset", nil).Once()

		h := &Handler{auth: mockAuth, rateLimiter: NewInMemoryRateLimiter()}
		resp, err := h.HandleRequest(ctx, postResetStatusReq("198.51.100.20", `{"token":"post-tok"}`))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var payload map[string]string
		require.NoError(t, json.Unmarshal([]byte(resp.Body), &payload))
		assert.Equal(t, map[string]string{"state": "valid", "flow": "reset"}, payload)
	})

	t.Run("POST rejects non-JSON Content-Type with 415", func(t *testing.T) {
		t.Parallel()
		h := &Handler{auth: new(MockAuthService), rateLimiter: NewInMemoryRateLimiter()}
		req := postResetStatusReq("198.51.100.21", `{"token":"post-tok"}`)
		req.Headers["content-type"] = "text/plain"

		resp, err := h.HandleRequest(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnsupportedMediaType, resp.StatusCode)
	})

	t.Run("GET query fallback still works", func(t *testing.T) {
		t.Parallel()
		mockAuth := new(MockAuthService)
		t.Cleanup(func() { mockAuth.AssertExpectations(t) })
		mockAuth.On("ResetTokenStatus", ctx, "get-tok").Return("valid", "invite", nil).Once()

		h := &Handler{auth: mockAuth, rateLimiter: NewInMemoryRateLimiter()}
		req := &events.LambdaFunctionURLRequest{
			RawPath:               "/api/auth/reset-password/status",
			QueryStringParameters: map[string]string{"token": "get-tok"},
			RequestContext: events.LambdaFunctionURLRequestContext{
				HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{
					Method:   "GET",
					Path:     "/api/auth/reset-password/status",
					SourceIP: "198.51.100.22",
				},
			},
		}
		resp, err := h.HandleRequest(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var payload map[string]string
		require.NoError(t, json.Unmarshal([]byte(resp.Body), &payload))
		assert.Equal(t, map[string]string{"state": "valid", "flow": "invite"}, payload)
	})
}
