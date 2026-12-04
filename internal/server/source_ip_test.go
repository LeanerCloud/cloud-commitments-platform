package server

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/api"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The source IP keys the per-IP rate limits on login, setup-admin and
// password reset. A port-bearing key would put every TCP connection in a
// fresh bucket, so those limits would never bind (issue #104).
func TestRequestSourceIP(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		want       string
	}{
		{name: "no XFF: IPv4 peer port is dropped", remoteAddr: "203.0.113.7:51234", want: "203.0.113.7"},
		{name: "no XFF: same client on another connection shares the key", remoteAddr: "203.0.113.7:40001", want: "203.0.113.7"},
		{name: "no XFF: IPv6 peer port and brackets are dropped", remoteAddr: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "no XFF: peer without a port is kept", remoteAddr: "203.0.113.7", want: "203.0.113.7"},
		{name: "XFF: rightmost entry wins", remoteAddr: "10.0.0.5:9000", xff: "198.51.100.1, 203.0.113.9", want: "203.0.113.9"},
		{name: "XFF: rightmost entry with a port is reduced to the address", remoteAddr: "10.0.0.5:9000", xff: "198.51.100.1, 203.0.113.9:6123", want: "203.0.113.9"},
		{name: "XFF: bare IPv6 rightmost entry is kept", remoteAddr: "10.0.0.5:9000", xff: "2001:db8::2", want: "2001:db8::2"},
		{name: "XFF: bracketed IPv6 rightmost entry with a port is reduced", remoteAddr: "10.0.0.5:9000", xff: "[2001:db8::2]:6123", want: "2001:db8::2"},
		{name: "XFF: unparseable rightmost entry falls back to the peer address", remoteAddr: "10.0.0.5:9000", xff: "198.51.100.1, not-an-ip", want: "10.0.0.5"},
		{name: "XFF: empty rightmost entry falls back to the peer address", remoteAddr: "10.0.0.5:9000", xff: "198.51.100.1, ", want: "10.0.0.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), "POST", "/api/auth/login", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			assert.Equal(t, tc.want, requestSourceIP(req, 1))
		})
	}
}

// httpToLambdaRequest must take its SourceIP from requestSourceIP. This reads
// the source rather than calling httpToLambdaRequest so it does not depend on
// that function's signature (other in-flight changes alter it).
func TestHTTPToLambdaRequest_UsesRequestSourceIP(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "http_lambda.go", nil, 0)
	require.NoError(t, err)
	var found, calls bool
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "httpToLambdaRequest" {
			return true
		}
		found = true
		ast.Inspect(fn.Body, func(m ast.Node) bool {
			if c, ok := m.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "requestSourceIP" {
					calls = true
				}
			}
			return true
		})
		return false
	})
	require.True(t, found, "httpToLambdaRequest not found in http_lambda.go")
	assert.True(t, calls, "httpToLambdaRequest must derive SourceIP via requestSourceIP")
}

type recordingRateLimiter struct {
	lastIP       string
	lastEndpoint string
}

func (r *recordingRateLimiter) Allow(context.Context, string, string) (bool, error) {
	return true, nil
}

func (r *recordingRateLimiter) AllowWithIP(_ context.Context, ip, endpoint string) (bool, error) {
	r.lastIP = ip
	r.lastEndpoint = endpoint
	return true, nil
}

func (r *recordingRateLimiter) AllowWithEmail(context.Context, string, string) (bool, error) {
	return true, nil
}

func (r *recordingRateLimiter) AllowWithUser(context.Context, string, string) (bool, error) {
	return true, nil
}

func TestHandleLambdaHTTPEvent_ResolvesSourceIPFromXFF(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		headerName string
		xff        string
		peerIP     string
		wantIP     string
		hops       int
	}{
		{
			name:       "hops 2 behind CloudFront and Function URL picks viewer over edge",
			hops:       2,
			peerIP:     "203.0.113.5",
			headerName: "x-forwarded-for",
			xff:        "198.51.100.42, 203.0.113.5",
			wantIP:     "198.51.100.42",
		},
		{
			name:       "hops 2 case-insensitive X-Forwarded-For picks viewer",
			hops:       2,
			peerIP:     "203.0.113.5",
			headerName: "X-Forwarded-For",
			xff:        "198.51.100.42, 203.0.113.5",
			wantIP:     "198.51.100.42",
		},
		{
			name:       "hops 2 ignores client-spoofed leftmost entry",
			hops:       2,
			peerIP:     "203.0.113.5",
			headerName: "x-forwarded-for",
			xff:        "192.0.2.99, 198.51.100.42, 203.0.113.5",
			wantIP:     "198.51.100.42",
		},
		{
			name:       "hops 1 picks rightmost entry",
			hops:       1,
			peerIP:     "203.0.113.5",
			headerName: "X-Forwarded-For",
			xff:        "192.0.2.99, 198.51.100.42",
			wantIP:     "198.51.100.42",
		},
		{
			name:       "hops 0 ignores X-Forwarded-For and keeps peer",
			hops:       0,
			peerIP:     "203.0.113.5",
			headerName: "x-forwarded-for",
			xff:        "198.51.100.42, 203.0.113.5",
			wantIP:     "203.0.113.5",
		},
		{
			name:   "hops 2 without X-Forwarded-For falls back to peer",
			hops:   2,
			peerIP: "203.0.113.5",
			wantIP: "203.0.113.5",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			limiter := &recordingRateLimiter{}
			app := &Application{
				API: api.NewHandler(api.HandlerConfig{
					AuthService: newAuthServiceAdapter(auth.NewService(auth.ServiceConfig{})),
					RateLimiter: limiter,
				}),
				appConfig: ApplicationConfig{TrustedProxyHops: tc.hops},
			}
			headers := map[string]string{"content-type": "application/json"}
			if tc.headerName != "" {
				headers[tc.headerName] = tc.xff
			}
			event := map[string]any{
				"rawPath": "/api/auth/login",
				"headers": headers,
				"body":    "{}",
				"requestContext": map[string]any{
					"http": map[string]any{
						"method":   "POST",
						"path":     "/api/auth/login",
						"sourceIp": tc.peerIP,
					},
				},
			}
			raw, err := json.Marshal(event)
			require.NoError(t, err)

			_, err = app.handleLambdaHTTPEvent(context.Background(), raw)
			require.NoError(t, err)
			assert.Equal(t, "login", limiter.lastEndpoint)
			assert.Equal(t, tc.wantIP, limiter.lastIP)
		})
	}
}
