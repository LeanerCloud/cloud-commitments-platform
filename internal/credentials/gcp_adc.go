package credentials

import (
	"context"
	"errors"
	"strings"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/impersonate"
)

// ErrGCPMissingProjectID is returned when an application_default GCP account
// does not specify gcp_project_id.
var ErrGCPMissingProjectID = errors.New("credentials: gcp_project_id is required for application_default mode")

// ErrGCPNotHostProject means an application_default GCP account has no
// gcp_client_email and could not be confirmed as the host ADC project. Its text
// is tenant-visible and never carries the host project ID or raw ADC errors.
var ErrGCPNotHostProject = errors.New("credentials: gcp_client_email is empty and gcp_project_id is not confirmed as the CUDly host project; set gcp_client_email or use workload_identity_federation")

// ErrGCPImpersonationFailed means impersonating gcp_client_email from host
// ADC failed. Raw SDK/ADC errors are logged server-side and never returned.
var ErrGCPImpersonationFailed = errors.New("credentials: failed to impersonate GCP service account; check IAM binding and host credentials")

// ErrGCPHostIdentityUnavailable means the host ADC project identity check
// could not run (ADC missing, error, or empty project ID). It matches
// ErrGCPNotHostProject via errors.Is so callers fail closed uniformly.
var ErrGCPHostIdentityUnavailable error = gcpHostIdentityUnavailableError{}

type gcpHostIdentityUnavailableError struct{}

func (gcpHostIdentityUnavailableError) Error() string {
	return "credentials: the CUDly host GCP project could not be verified because of a platform-side error; no change to this account's configuration is needed, retry later"
}

func (gcpHostIdentityUnavailableError) Is(target error) bool {
	return target == ErrGCPNotHostProject
}

// resolveGCPADCTokenSource resolves a pinned token source for
// gcp_auth_mode=application_default accounts.
//
// When gcp_client_email is set, it impersonates that service account on top of
// ADC (allowing cross-project accounts without matching the host project).
// When gcp_client_email is empty, it verifies the ambient ADC project matches
// account.GCPProjectID before returning the ADC token source.
//
// Caller ctx is passed directly (never wrapped with a deferred cancel) because
// google.FindDefaultCredentials and impersonate.CredentialsTokenSource may bind
// ctx into the returned oauth2.TokenSource for future refreshes.
func resolveGCPADCTokenSource(ctx context.Context, account *config.CloudAccount, opts GCPResolveOptions) (oauth2.TokenSource, error) {
	projectID := strings.TrimSpace(account.GCPProjectID)
	if projectID == "" {
		return nil, ErrGCPMissingProjectID
	}

	if saEmail := strings.TrimSpace(account.GCPClientEmail); saEmail != "" {
		return resolveGCPImpersonatedTS(ctx, account.ID, saEmail, opts)
	}

	findADC := opts.FindADC
	if findADC == nil {
		findADC = google.FindDefaultCredentials
	}
	creds, err := findADC(ctx, gcpCloudPlatformScope)
	if err != nil {
		logging.Warnf("gcp host identity check for account %s: find default credentials: %v", account.ID, err)
		return nil, ErrGCPHostIdentityUnavailable
	}
	if creds == nil || creds.TokenSource == nil {
		logging.Warnf("gcp host identity check for account %s: ADC returned no token source", account.ID)
		return nil, ErrGCPHostIdentityUnavailable
	}
	hostProject := strings.TrimSpace(creds.ProjectID)
	if hostProject == "" {
		logging.Warnf("gcp host identity check for account %s: ADC returned no host project ID", account.ID)
		return nil, ErrGCPHostIdentityUnavailable
	}
	if hostProject != projectID {
		logging.Warnf("gcp host identity check for account %s: gcp_project_id %q does not match host project %q", account.ID, projectID, hostProject)
		return nil, ErrGCPNotHostProject
	}
	return creds.TokenSource, nil
}

func resolveGCPImpersonatedTS(ctx context.Context, accountID, saEmail string, opts GCPResolveOptions) (oauth2.TokenSource, error) {
	scopes := []string{gcpCloudPlatformScope}
	var (
		ts  oauth2.TokenSource
		err error
	)
	if opts.ImpersonateSA != nil {
		ts, err = opts.ImpersonateSA(ctx, saEmail, scopes)
	} else {
		ts, err = impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
			TargetPrincipal: saEmail,
			Scopes:          scopes,
		})
	}
	if err != nil {
		logging.Warnf("gcp impersonation for account %s: %v", accountID, err)
		return nil, ErrGCPImpersonationFailed
	}
	if ts == nil {
		logging.Warnf("gcp impersonation for account %s returned nil token source", accountID)
		return nil, ErrGCPImpersonationFailed
	}
	return ts, nil
}
