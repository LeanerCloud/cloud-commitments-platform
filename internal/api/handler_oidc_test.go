package api

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/oidc"
	"github.com/aws/aws-lambda-go/events"
)

func newOIDCRequest(path string) *events.LambdaFunctionURLRequest {
	req := &events.LambdaFunctionURLRequest{}
	req.RequestContext.HTTP.Path = path
	return req
}

func TestHandleOIDCIgnoresUnrelatedPaths(t *testing.T) {
	t.Parallel()
	h := &Handler{dashboardURL: "https://cudly.example.com"}
	for _, p := range []string{"/api/health", "/.well-known/acme-challenge", "/login", ""} {
		if _, handled := h.HandleOIDC(context.Background(), newOIDCRequest(p)); handled {
			t.Errorf("path %q should not be handled by HandleOIDC", p)
		}
	}
}

func TestHandleOIDCReturns404WhenSignerMissing(t *testing.T) {
	t.Parallel()
	h := &Handler{dashboardURL: "https://cudly.example.com"}
	for _, p := range []string{oidcDiscoveryPath, oidcJWKSPath} {
		resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(p))
		if !handled {
			t.Fatalf("path %q should be handled", p)
		}
		if resp.StatusCode != 404 {
			t.Errorf("path %q: status=%d want 404", p, resp.StatusCode)
		}
	}
}

func TestHandleOIDCDiscovery(t *testing.T) {
	t.Parallel()
	signer, err := oidc.NewLocalSigner()
	if err != nil {
		t.Fatalf("local signer: %v", err)
	}
	h := &Handler{
		dashboardURL: "https://cudly.example.com",
		signer:       signer,
	}
	resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(oidcDiscoveryPath))
	if !handled || resp.StatusCode != 200 {
		t.Fatalf("discovery: handled=%v status=%d", handled, resp.StatusCode)
	}
	var doc oidc.Discovery
	if err := json.Unmarshal([]byte(resp.Body), &doc); err != nil {
		t.Fatalf("unmarshal discovery: %v", err)
	}
	// The issuer is always base URL + /oidc so Azure AD appending
	// /.well-known/openid-configuration lands on oidcDiscoveryPath.
	if doc.Issuer != "https://cudly.example.com"+OIDCBasePath {
		t.Errorf("issuer=%s", doc.Issuer)
	}
	if doc.JWKSURI != "https://cudly.example.com"+oidcJWKSPath {
		t.Errorf("jwks_uri=%s", doc.JWKSURI)
	}
	if resp.Headers["Content-Type"] != "application/json" {
		t.Errorf("content-type=%s", resp.Headers["Content-Type"])
	}
}

func TestHandleOIDCJWKS(t *testing.T) {
	t.Parallel()
	signer, err := oidc.NewLocalSigner()
	if err != nil {
		t.Fatalf("local signer: %v", err)
	}
	h := &Handler{
		dashboardURL: "https://cudly.example.com",
		signer:       signer,
	}
	resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(oidcJWKSPath))
	if !handled || resp.StatusCode != 200 {
		t.Fatalf("jwks: handled=%v status=%d", handled, resp.StatusCode)
	}
	var jwks oidc.JWKS
	if err := json.Unmarshal([]byte(resp.Body), &jwks); err != nil {
		t.Fatalf("unmarshal jwks: %v", err)
	}
	if len(jwks.Keys) != 1 {
		t.Fatalf("keys=%d want 1", len(jwks.Keys))
	}
	k := jwks.Keys[0]
	// ES256: EC key with P-256 curve. Positively assert the algorithm
	// change -- regression to RSA/RS256 must not pass.
	if k.Kty != "EC" || k.Alg != "ES256" || k.Crv != "P-256" || k.Kid == "" || k.X == "" || k.Y == "" {
		t.Errorf("jwk malformed (want EC/ES256/P-256): %+v", k)
	}
}

func TestHandleOIDCPopulatesIssuerCache(t *testing.T) {
	t.Parallel()
	signer, err := oidc.NewLocalSigner()
	if err != nil {
		t.Fatalf("local signer: %v", err)
	}
	h := &Handler{
		dashboardURL: "https://cudly.example.com",
		signer:       signer,
	}
	// Reset by setting a marker first, since the package-level cache is
	// process-wide and other tests may have populated it.
	oidc.SetIssuerURL("https://overridden.example.com")
	_, _ = h.HandleOIDC(context.Background(), newOIDCRequest(oidcDiscoveryPath))
	if got, want := oidc.IssuerURL(), "https://cudly.example.com"+OIDCBasePath; got != want {
		t.Errorf("HandleOIDC should have overwritten the issuer cache, got %s want %s", got, want)
	}
}

func TestResolveIssuerURLPrefersConfiguredIssuer(t *testing.T) {
	t.Parallel()
	h := &Handler{
		issuerURL:    "https://from-env.example.com/",
		dashboardURL: "https://dashboard.example.com",
	}
	req := &events.LambdaFunctionURLRequest{}
	req.RequestContext.DomainName = "lambda.aws"
	got := h.resolveIssuerURL(req)
	if want := "https://from-env.example.com" + OIDCBasePath; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestResolveIssuerURLFallsBackToDashboard(t *testing.T) {
	t.Parallel()
	h := &Handler{dashboardURL: "https://dashboard.example.com/"}
	req := &events.LambdaFunctionURLRequest{}
	req.RequestContext.DomainName = "lambda.aws"
	if got, want := h.resolveIssuerURL(req), "https://dashboard.example.com"+OIDCBasePath; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestResolveIssuerURLFallsBackToRequestDomain(t *testing.T) {
	t.Parallel()
	h := &Handler{}
	req := &events.LambdaFunctionURLRequest{}
	req.RequestContext.DomainName = "lambda.aws"
	if got, want := h.resolveIssuerURL(req), "https://lambda.aws"+OIDCBasePath; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

type failingOIDCSigner struct {
	err error
}

func (s *failingOIDCSigner) Sign(context.Context, []byte) ([]byte, error) {
	return nil, s.err
}

func (s *failingOIDCSigner) PublicKey(context.Context) (crypto.PublicKey, error) {
	return nil, s.err
}

func (s *failingOIDCSigner) KeyID(context.Context) (string, error) {
	return "", s.err
}

func TestHandleOIDCJWKS_RedactsSignerErrorAndDisablesCaching(t *testing.T) {
	t.Parallel()
	signerErr := errors.New("AccessDeniedException: arn:aws:sts::123456789012:assumed-role/cudly-prod-lambda/fn cannot call kms:GetPublicKey on key/signing-prod-key")
	h := &Handler{
		dashboardURL: "https://cudly.example.com",
		signer:       &failingOIDCSigner{err: signerErr},
	}

	resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(oidcJWKSPath))
	if !handled {
		t.Fatal("expected JWKS path to be handled")
	}
	if resp.StatusCode != 500 {
		t.Fatalf("status=%d want 500", resp.StatusCode)
	}
	if got := resp.Headers["Cache-Control"]; got != "no-store" {
		t.Errorf("Cache-Control=%q want %q", got, "no-store")
	}

	var body map[string]string
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if body["error"] != "jwks unavailable" {
		t.Errorf("error=%q want %q", body["error"], "jwks unavailable")
	}
	for _, sensitive := range []string{"arn:aws", "assumed-role", "kms:GetPublicKey", "signing-prod-key"} {
		if strings.Contains(resp.Body, sensitive) {
			t.Errorf("response body leaked sensitive token %q: %s", sensitive, resp.Body)
		}
	}
}

func TestHandleOIDC_CacheControlByStatus(t *testing.T) {
	t.Parallel()
	signer, err := oidc.NewLocalSigner()
	if err != nil {
		t.Fatalf("local signer: %v", err)
	}

	t.Run("200 discovery and jwks are publicly cacheable", func(t *testing.T) {
		t.Parallel()
		h := &Handler{dashboardURL: "https://cudly.example.com", signer: signer}
		for _, path := range []string{oidcDiscoveryPath, oidcJWKSPath} {
			resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(path))
			if !handled || resp.StatusCode != 200 {
				t.Fatalf("path %s: handled=%v status=%d", path, handled, resp.StatusCode)
			}
			if got := resp.Headers["Cache-Control"]; got != "public, max-age=300" {
				t.Errorf("path %s: Cache-Control=%q want %q", path, got, "public, max-age=300")
			}
		}
	})

	t.Run("404 when signer is missing is not cacheable", func(t *testing.T) {
		t.Parallel()
		h := &Handler{dashboardURL: "https://cudly.example.com"}
		for _, path := range []string{oidcDiscoveryPath, oidcJWKSPath} {
			resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(path))
			if !handled || resp.StatusCode != 404 {
				t.Fatalf("path %s: handled=%v status=%d", path, handled, resp.StatusCode)
			}
			if got := resp.Headers["Cache-Control"]; got != "no-store" {
				t.Errorf("path %s: Cache-Control=%q want %q", path, got, "no-store")
			}
		}
	})

	t.Run("500 when issuer URL is unavailable is not cacheable", func(t *testing.T) {
		t.Parallel()
		h := &Handler{signer: signer}
		for _, path := range []string{oidcDiscoveryPath, oidcJWKSPath} {
			resp, handled := h.HandleOIDC(context.Background(), newOIDCRequest(path))
			if !handled || resp.StatusCode != 500 {
				t.Fatalf("path %s: handled=%v status=%d", path, handled, resp.StatusCode)
			}
			if got := resp.Headers["Cache-Control"]; got != "no-store" {
				t.Errorf("path %s: Cache-Control=%q want %q", path, got, "no-store")
			}
		}
	})

	t.Run("500 on marshal failure is not cacheable", func(t *testing.T) {
		t.Parallel()
		h := &Handler{}
		resp := h.oidcResponse(200, make(chan int))
		if resp.StatusCode != 500 {
			t.Fatalf("status=%d want 500", resp.StatusCode)
		}
		if got := resp.Headers["Cache-Control"]; got != "no-store" {
			t.Errorf("Cache-Control=%q want %q", got, "no-store")
		}
	})
}
