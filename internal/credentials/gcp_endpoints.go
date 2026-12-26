package credentials

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// Hosts a GCP external_account (workload identity federation) config may name
// for its token exchange and service-account impersonation endpoints. These
// are the values gcloud writes into a generated credential config, and the
// same endpoints BuildGCPFederatedCredential uses.
const (
	gcpSTSHost            = "sts.googleapis.com"
	gcpIAMCredentialsHost = "iamcredentials.googleapis.com"
	gcpOAuth2Host         = "oauth2.googleapis.com"
	gcpAccountsHost       = "accounts.google.com"
	gcpUniverseDomain     = "googleapis.com"
)

const (
	gcpExternalAccountType = "external_account"
	gcpServiceAccountType  = "service_account"
)

// ValidateGCPUniverseDomain requires universe_domain, when provided, to be
// exactly "googleapis.com". The returned error never echoes the submitted value.
func ValidateGCPUniverseDomain(universeDomain string) error {
	if universeDomain != "" && universeDomain != gcpUniverseDomain {
		return fmt.Errorf("universe_domain must be %s", gcpUniverseDomain)
	}
	return nil
}

// ValidateGCPServiceAccountEndpoints checks optional endpoint overrides on a
// GCP service_account key JSON. token_uri, when set, must be an https URL on
// oauth2.googleapis.com or accounts.google.com with no user info or explicit
// port. universe_domain, when set, must be exactly googleapis.com. Errors
// never echo submitted values.
func ValidateGCPServiceAccountEndpoints(tokenURI, universeDomain string) error {
	if tokenURI != "" {
		u, err := url.Parse(tokenURI)
		if err != nil || u.Scheme != "https" || u.User != nil || (u.Host != gcpOAuth2Host && u.Host != gcpAccountsHost) {
			return fmt.Errorf("token_uri must be an https URL on %s or %s with no user info or port", gcpOAuth2Host, gcpAccountsHost)
		}
	}
	return ValidateGCPUniverseDomain(universeDomain)
}

// ValidateGCPWIFEndpoints checks the endpoint URLs of a GCP external_account
// credential config. token_url is required and must be an https URL whose
// host is exactly sts.googleapis.com. service_account_impersonation_url is
// optional; when set it must be an https URL whose host is exactly
// iamcredentials.googleapis.com. Neither URL may carry user info or an
// explicit port. The returned error names the field and the expected form
// only, never the submitted value.
func ValidateGCPWIFEndpoints(tokenURL, impersonationURL string) error {
	if tokenURL == "" {
		return fmt.Errorf("token_url is required")
	}
	if err := checkGCPEndpoint("token_url", tokenURL, gcpSTSHost); err != nil {
		return err
	}
	if impersonationURL == "" {
		return nil
	}
	return checkGCPEndpoint("service_account_impersonation_url", impersonationURL, gcpIAMCredentialsHost)
}

// checkGCPEndpoint requires raw to parse as an absolute https URL whose
// authority is exactly host: no user info, no port, no other host.
func checkGCPEndpoint(field, raw, host string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != host {
		return fmt.Errorf("%s must be an https URL on %s with no user info or port", field, host)
	}
	return nil
}

// storedGCPCredential holds the endpoint fields of a stored GCP credential JSON
// checked by checkStoredGCPEndpoints. The JSON tags match the ones
// golang.org/x/oauth2/google decodes with, so both resolve duplicate or
// case-variant keys identically.
type storedGCPCredential struct {
	Type                           string `json:"type"`
	TokenURL                       string `json:"token_url"`
	ServiceAccountImpersonationURL string `json:"service_account_impersonation_url"`
	TokenURI                       string `json:"token_uri"`
	UniverseDomain                 string `json:"universe_domain"`
}

// checkStoredGCPEndpoints checks a stored GCP credential JSON before a token
// source is built from it. Empty input passes so the caller can report the
// missing credential itself.
func checkStoredGCPEndpoints(accountID string, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var cfg storedGCPCredential
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("credentials: parse gcp credentials for account %s: %w", accountID, err)
	}
	switch cfg.Type {
	case gcpExternalAccountType:
		if err := ValidateGCPWIFEndpoints(cfg.TokenURL, cfg.ServiceAccountImpersonationURL); err != nil {
			return fmt.Errorf("credentials: stored gcp workload identity config for account %s is not usable: %w; save the config again", accountID, err)
		}
		if err := ValidateGCPUniverseDomain(cfg.UniverseDomain); err != nil {
			return fmt.Errorf("credentials: stored gcp workload identity config for account %s is not usable: %w; save the config again", accountID, err)
		}
	case gcpServiceAccountType:
		if err := ValidateGCPServiceAccountEndpoints(cfg.TokenURI, cfg.UniverseDomain); err != nil {
			return fmt.Errorf("credentials: stored gcp service account key for account %s is not usable: %w; save the key again", accountID, err)
		}
	}
	return nil
}
