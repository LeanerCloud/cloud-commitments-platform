package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const reverifyUserID = "user-123"

type reverifyRoute struct {
	call func(h *Handler, ctx context.Context, req *events.LambdaFunctionURLRequest) (any, error)
	// expect wires the auth mock's reaction to a password check on this route.
	expect func(m *MockAuthService, result error)
	wrong  error
	name   string
	body   string
}

func reverifyRoutes() []reverifyRoute {
	pw := base64.StdEncoding.EncodeToString([]byte("guess"))
	return []reverifyRoute{
		{name: "profile", wrong: auth.ErrCurrentPasswordIncorrect, body: `{"email":"a@example.com","current_password":"` + pw + `"}`,
			call: func(h *Handler, ctx context.Context, r *events.LambdaFunctionURLRequest) (any, error) {
				return h.updateProfile(ctx, r)
			},
			expect: func(m *MockAuthService, result error) {
				m.On("UpdateUserProfile", mock.Anything, reverifyUserID, mock.Anything, "guess", "").Return(result).Maybe()
			}},
		{name: "change-password", wrong: auth.ErrCurrentPasswordIncorrect, body: `{"current_password":"` + pw + `","new_password":"` + pw + `"}`,
			call: func(h *Handler, ctx context.Context, r *events.LambdaFunctionURLRequest) (any, error) {
				return h.changePassword(ctx, r)
			},
			expect: func(m *MockAuthService, result error) {
				m.On("ChangePasswordAPI", mock.Anything, reverifyUserID, "guess", "guess").Return(result).Maybe()
			}},
		{name: "api-key", wrong: auth.ErrAPIKeyInvalidPassword, body: `{"name":"k","password":"` + pw + `"}`,
			call: func(h *Handler, ctx context.Context, r *events.LambdaFunctionURLRequest) (any, error) {
				return h.createAPIKey(ctx, r)
			},
			expect: func(m *MockAuthService, result error) {
				m.On("CreateAPIKeyAPI", mock.Anything, reverifyUserID, mock.Anything).Return(nil, result).Maybe()
			}},
	}
}

func reverifyRequest(body, ip string) *events.LambdaFunctionURLRequest {
	return &events.LambdaFunctionURLRequest{
		Headers: map[string]string{"Authorization": "Bearer test-token"},
		Body:    body,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{SourceIP: ip},
		},
	}
}

func newReverifyHandler(rl RateLimiterInterface) (*Handler, *MockAuthService) {
	m := new(MockAuthService)
	m.On("ValidateSession", mock.Anything, "test-token").Return(&Session{UserID: reverifyUserID, Email: "u@example.com"}, nil)
	m.grantAdmin()
	return &Handler{auth: m, rateLimiter: rl}, m
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var ce *clientError
	require.True(t, errors.As(err, &ce), "want a client error, got %v", err)
	return ce.code
}

// One budget per user across all three routes: guesses spread over routes and
// source IPs still run out, and the refusal precedes the password check.
func TestPasswordReverify_SharedPerUserBudgetAcrossRoutesAndIPs(t *testing.T) {
	h, m := newReverifyHandler(NewInMemoryRateLimiter())
	routes := reverifyRoutes()
	for _, r := range routes {
		r.expect(m, r.wrong)
	}
	max := getDefaultRateLimits()["password_reverify"].MaxAttempts
	ctx := context.Background()

	for i := 0; i < max; i++ {
		r := routes[i%len(routes)]
		_, err := r.call(h, ctx, reverifyRequest(r.body, fmt.Sprintf("198.51.100.%d", i+1)))
		require.Error(t, err)
		assert.NotEqual(t, 429, statusOf(t, err), "guess %d must reach the password check", i+1)
	}
	for _, r := range routes {
		_, err := r.call(h, ctx, reverifyRequest(r.body, "203.0.113.200"))
		require.Error(t, err)
		assert.Equal(t, 429, statusOf(t, err), r.name)
	}
}

func TestPasswordReverify_LimiterErrorFailsClosed(t *testing.T) {
	for _, r := range reverifyRoutes() {
		for _, stage := range []string{"ip", "user"} {
			t.Run(r.name+"/"+stage, func(t *testing.T) {
				rl := new(MockRateLimiter)
				rl.On("AllowWithUser", mock.Anything, reverifyUserID, "admin").Return(true, nil).Maybe()
				if stage == "ip" {
					rl.On("AllowWithIP", mock.Anything, mock.Anything, mock.Anything).Return(false, assert.AnError)
				} else {
					rl.On("AllowWithIP", mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
					rl.On("AllowWithUser", mock.Anything, reverifyUserID, "password_reverify").Return(false, assert.AnError)
				}
				h, m := newReverifyHandler(rl)
				r.expect(m, nil)

				_, err := r.call(h, context.Background(), reverifyRequest(r.body, "198.51.100.1"))

				require.Error(t, err)
				assert.Equal(t, 503, statusOf(t, err))
				for _, c := range m.Calls {
					assert.NotContains(t, []string{"UpdateUserProfile", "ChangePasswordAPI", "CreateAPIKeyAPI"}, c.Method)
				}
			})
		}
	}
}

func TestPasswordReverify_LockedAccountIs429AndWrongPasswordIs401(t *testing.T) {
	for _, r := range reverifyRoutes() {
		t.Run(r.name, func(t *testing.T) {
			h, m := newReverifyHandler(NewInMemoryRateLimiter())
			r.expect(m, auth.ErrPasswordReverifyLocked)
			_, err := r.call(h, context.Background(), reverifyRequest(r.body, "198.51.100.1"))
			require.Error(t, err)
			assert.Equal(t, 429, statusOf(t, err))

			h, m = newReverifyHandler(NewInMemoryRateLimiter())
			r.expect(m, r.wrong)
			_, err = r.call(h, context.Background(), reverifyRequest(r.body, "198.51.100.1"))
			require.Error(t, err)
			assert.Equal(t, 401, statusOf(t, err))
		})
	}
}
