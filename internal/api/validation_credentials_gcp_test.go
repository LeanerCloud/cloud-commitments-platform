package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func baseServiceAccountPayload() map[string]interface{} {
	return map[string]interface{}{
		"type":         "service_account",
		"project_id":   "example-project",
		"private_key":  "example-key",
		"client_email": "sa@example-project.iam.gserviceaccount.com",
	}
}

func baseWIFPayload() map[string]interface{} {
	return map[string]interface{}{
		"type":               "external_account",
		"audience":           "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/pr",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          "https://sts.googleapis.com/v1/token",
		"credential_source":  map[string]interface{}{"file": "/tmp/tok"},
	}
}

func TestValidateCredentialPayload_GCPEndpointsAndUniverseDomain(t *testing.T) {
	t.Parallel()

	t.Run("service_account_valid", func(t *testing.T) {
		p := baseServiceAccountPayload()
		p["token_uri"] = "https://oauth2.googleapis.com/token"
		p["universe_domain"] = "googleapis.com"
		require.NoError(t, validateCredentialPayload("gcp_service_account", p))
	})

	t.Run("service_account_bad_token_uri", func(t *testing.T) {
		p := baseServiceAccountPayload()
		p["token_uri"] = "https://evil.example.net/token"
		err := validateCredentialPayload("gcp_service_account", p)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 400, ce.code)
		assert.NotContains(t, err.Error(), "evil.example.net")
	})

	t.Run("service_account_blank_or_nonstring_fields", func(t *testing.T) {
		for _, tc := range []struct {
			val interface{}
			key string
		}{
			{val: "", key: "token_uri"},
			{val: 123, key: "token_uri"},
			{val: "   ", key: "universe_domain"},
			{val: "googleapis.com ", key: "universe_domain"},
			{val: true, key: "universe_domain"},
		} {
			p := baseServiceAccountPayload()
			p[tc.key] = tc.val
			err := validateCredentialPayload("gcp_service_account", p)
			require.Error(t, err, "%s=%v", tc.key, tc.val)
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 400, ce.code)
		}
	})

	t.Run("wif_universe_domain", func(t *testing.T) {
		p := baseWIFPayload()
		p["universe_domain"] = "googleapis.com"
		require.NoError(t, validateCredentialPayload("gcp_workload_identity_config", p))

		p["universe_domain"] = "evil.example.net"
		err := validateCredentialPayload("gcp_workload_identity_config", p)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 400, ce.code)
		assert.NotContains(t, err.Error(), "evil.example.net")
	})
}
