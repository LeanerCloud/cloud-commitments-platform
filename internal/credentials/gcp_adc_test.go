package credentials

import (
	"context"
	"errors"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestResolveGCPADCTokenSource(t *testing.T) {
	dummyTS := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "tok"})

	t.Run("missing project id fails closed", func(t *testing.T) {
		acct := &config.CloudAccount{ID: "acct1", GCPAuthMode: "application_default"}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, GCPResolveOptions{})
		assert.Nil(t, ts)
		assert.ErrorIs(t, err, ErrGCPMissingProjectID)
	})

	t.Run("host project match returns ADC token source", func(t *testing.T) {
		acct := &config.CloudAccount{ID: "acct1", GCPAuthMode: "application_default", GCPProjectID: "host-proj"}
		opts := GCPResolveOptions{
			FindADC: func(_ context.Context, scopes ...string) (*google.Credentials, error) {
				assert.Equal(t, []string{gcpCloudPlatformScope}, scopes)
				return &google.Credentials{ProjectID: "host-proj", TokenSource: dummyTS}, nil
			},
		}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, opts)
		require.NoError(t, err)
		assert.Equal(t, dummyTS, ts)
	})

	t.Run("host project mismatch fails closed without leaking host project id", func(t *testing.T) {
		acct := &config.CloudAccount{ID: "acct1", GCPAuthMode: "application_default", GCPProjectID: "target-proj"}
		opts := GCPResolveOptions{
			FindADC: func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return &google.Credentials{ProjectID: "secret-host-proj", TokenSource: dummyTS}, nil
			},
		}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, opts)
		assert.Nil(t, ts)
		assert.ErrorIs(t, err, ErrGCPNotHostProject)
		assert.NotContains(t, err.Error(), "secret-host-proj")
	})

	t.Run("ADC lookup error and empty project fail closed as unavailable", func(t *testing.T) {
		acct := &config.CloudAccount{ID: "acct1", GCPAuthMode: "application_default", GCPProjectID: "host-proj"}
		for name, fn := range map[string]func(context.Context, ...string) (*google.Credentials, error){
			"error": func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return nil, errors.New("metadata boom")
			},
			"empty project": func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return &google.Credentials{ProjectID: "", TokenSource: dummyTS}, nil
			},
			"nil token source": func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return &google.Credentials{ProjectID: "host-proj", TokenSource: nil}, nil
			},
		} {
			t.Run(name, func(t *testing.T) {
				ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, GCPResolveOptions{FindADC: fn})
				assert.Nil(t, ts)
				assert.ErrorIs(t, err, ErrGCPHostIdentityUnavailable)
				assert.ErrorIs(t, err, ErrGCPNotHostProject)
				assert.NotContains(t, err.Error(), "metadata boom")
			})
		}
	})

	t.Run("client email impersonates SA without requiring host project match", func(t *testing.T) {
		acct := &config.CloudAccount{
			ID:             "acct1",
			GCPAuthMode:    "application_default",
			GCPProjectID:   "cross-proj",
			GCPClientEmail: "cudly@cross-proj.iam.gserviceaccount.com",
		}
		findCalled := false
		var gotPrincipal string
		var gotScopes []string
		opts := GCPResolveOptions{
			FindADC: func(_ context.Context, _ ...string) (*google.Credentials, error) {
				findCalled = true
				return nil, errors.New("should not call FindADC when impersonating")
			},
			ImpersonateSA: func(_ context.Context, targetPrincipal string, scopes []string) (oauth2.TokenSource, error) {
				gotPrincipal = targetPrincipal
				gotScopes = scopes
				return dummyTS, nil
			},
		}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, opts)
		require.NoError(t, err)
		assert.Equal(t, dummyTS, ts)
		assert.False(t, findCalled)
		assert.Equal(t, "cudly@cross-proj.iam.gserviceaccount.com", gotPrincipal)
		assert.Equal(t, []string{gcpCloudPlatformScope}, gotScopes)
	})

	t.Run("impersonation error and nil source fail closed without leaking raw error", func(t *testing.T) {
		acct := &config.CloudAccount{
			ID:             "acct1",
			GCPAuthMode:    "application_default",
			GCPProjectID:   "cross-proj",
			GCPClientEmail: "cudly@cross-proj.iam.gserviceaccount.com",
		}
		for name, fn := range map[string]func(context.Context, string, []string) (oauth2.TokenSource, error){
			"error": func(_ context.Context, _ string, _ []string) (oauth2.TokenSource, error) {
				return nil, errors.New("/secret/adc.json permission denied")
			},
			"nil": func(_ context.Context, _ string, _ []string) (oauth2.TokenSource, error) {
				return nil, nil
			},
		} {
			t.Run(name, func(t *testing.T) {
				ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, GCPResolveOptions{ImpersonateSA: fn})
				assert.Nil(t, ts)
				assert.ErrorIs(t, err, ErrGCPImpersonationFailed)
				assert.NotContains(t, err.Error(), "/secret/adc.json")
			})
		}
	})

	t.Run("whitespace-only client email falls back to trimmed host project check", func(t *testing.T) {
		acct := &config.CloudAccount{
			ID:             "acct1",
			GCPAuthMode:    "application_default",
			GCPProjectID:   "  host-proj  ",
			GCPClientEmail: "   ",
		}
		opts := GCPResolveOptions{
			FindADC: func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return &google.Credentials{ProjectID: "host-proj", TokenSource: dummyTS}, nil
			},
			ImpersonateSA: func(_ context.Context, _ string, _ []string) (oauth2.TokenSource, error) {
				return nil, errors.New("must not impersonate whitespace email")
			},
		}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, opts)
		require.NoError(t, err)
		assert.Equal(t, dummyTS, ts)
	})

	t.Run("FindADC returning nil credentials fails closed as unavailable", func(t *testing.T) {
		acct := &config.CloudAccount{ID: "acct1", GCPAuthMode: "application_default", GCPProjectID: "host-proj"}
		opts := GCPResolveOptions{
			FindADC: func(_ context.Context, _ ...string) (*google.Credentials, error) {
				return nil, nil
			},
		}
		ts, err := ResolveGCPTokenSourceWithOpts(context.Background(), acct, nil, opts)
		assert.Nil(t, ts)
		assert.ErrorIs(t, err, ErrGCPHostIdentityUnavailable)
	})
}
