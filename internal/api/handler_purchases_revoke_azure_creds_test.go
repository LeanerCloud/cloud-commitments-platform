package api

import (
	"context"
	"errors"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type azureRevokeCredStore struct {
	err         error
	gotCredType string
	payload     []byte
}

func (s *azureRevokeCredStore) SaveCredential(context.Context, string, string, []byte) error {
	return nil
}
func (s *azureRevokeCredStore) LoadCredential(context.Context, string, string) ([]byte, error) {
	return s.payload, s.err
}
func (s *azureRevokeCredStore) LoadRaw(_ context.Context, _, credType string) ([]byte, error) {
	s.gotCredType = credType
	return s.payload, s.err
}
func (s *azureRevokeCredStore) EncryptPayload(b []byte) (string, error) { return string(b), nil }
func (s *azureRevokeCredStore) DecryptPayload(string) ([]byte, error)   { return s.payload, s.err }
func (s *azureRevokeCredStore) DeleteCredential(context.Context, string, string) error {
	return nil
}
func (s *azureRevokeCredStore) HasCredential(context.Context, string, string) (bool, error) {
	return len(s.payload) > 0, s.err
}

func TestResolveAzureRevokeCredential(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acctID := "acct-azure-1"

	t.Run("known CloudAccountID missing fails closed", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccount", ctx, acctID).Return((*config.CloudAccount)(nil), nil).Once()

		h := &Handler{config: store}
		cred, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID, AccountID: "sub-1"})
		assert.Nil(t, cred)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("known CloudAccountID lookup error fails closed", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		lookupErr := errors.New("db down")
		store.On("GetCloudAccount", ctx, acctID).Return((*config.CloudAccount)(nil), lookupErr).Once()

		h := &Handler{config: store}
		cred, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID})
		assert.Nil(t, cred)
		assert.ErrorIs(t, err, lookupErr)
	})

	t.Run("client_secret account with nil credStore fails closed", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccount", ctx, acctID).Return(&config.CloudAccount{
			ID:            acctID,
			Provider:      "azure",
			AzureAuthMode: "client_secret",
			AzureTenantID: "tenant-1",
			AzureClientID: "client-1",
		}, nil).Once()

		h := &Handler{config: store}
		cred, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID})
		assert.Nil(t, cred)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "credential store required")
	})

	t.Run("client_secret account resolves per-account ClientSecretCredential", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccount", ctx, acctID).Return(&config.CloudAccount{
			ID:            acctID,
			Provider:      "azure",
			AzureAuthMode: "client_secret",
			AzureTenantID: "11111111-1111-1111-1111-111111111111",
			AzureClientID: "22222222-2222-2222-2222-222222222222",
		}, nil).Once()

		credStore := &azureRevokeCredStore{payload: []byte(`{"client_secret":"super-secret"}`)}
		h := &Handler{
			config:    store,
			credStore: credStore,
		}
		cred, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID})
		require.NoError(t, err)
		_, ok := cred.(*azidentity.ClientSecretCredential)
		assert.True(t, ok, "must resolve per-account ClientSecretCredential, got %T", cred)
		assert.Equal(t, credentials.CredTypeAzureClientSecret, credStore.gotCredType)
	})

	t.Run("external id lookup resolves account and fails closed when missing or store nil", func(t *testing.T) {
		hNoStore := &Handler{}
		_, err := hNoStore.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{AccountID: "sub-1"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "config store required")

		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccountByExternalID", ctx, "azure", "sub-missing").Return((*config.CloudAccount)(nil), nil).Once()
		lookupErr := errors.New("ext lookup failed")
		store.On("GetCloudAccountByExternalID", ctx, "azure", "sub-err").Return((*config.CloudAccount)(nil), lookupErr).Once()

		h := &Handler{config: store}
		_, err = h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{AccountID: "sub-missing"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")

		_, err = h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{AccountID: "sub-err"})
		assert.ErrorIs(t, err, lookupErr)
	})

	t.Run("provider and external id mismatches fail closed", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccount", ctx, "acct-aws").Return(&config.CloudAccount{
			ID: "acct-aws", Provider: "aws", ExternalID: "123456789012",
		}, nil).Once()
		store.On("GetCloudAccount", ctx, "acct-wrong-sub").Return(&config.CloudAccount{
			ID: "acct-wrong-sub", Provider: "azure", ExternalID: "sub-other",
		}, nil).Once()

		awsID, wrongID := "acct-aws", "acct-wrong-sub"
		h := &Handler{config: store}
		_, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &awsID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not match azure")

		_, err = h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &wrongID, AccountID: "sub-1"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "external id does not match")
	})

	t.Run("factory with nil newCredential resolves per-account without panicking", func(t *testing.T) {
		store := new(MockConfigStore)
		t.Cleanup(func() { store.AssertExpectations(t) })
		store.On("GetCloudAccount", ctx, acctID).Return(&config.CloudAccount{
			ID:            acctID,
			Provider:      "azure",
			AzureAuthMode: "client_secret",
			AzureTenantID: "11111111-1111-1111-1111-111111111111",
			AzureClientID: "22222222-2222-2222-2222-222222222222",
		}, nil).Once()

		h := &Handler{
			config:             store,
			credStore:          &azureRevokeCredStore{payload: []byte(`{"client_secret":"super-secret"}`)},
			azureRevokeFactory: &azureRevokeClientFactory{},
		}
		cred, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID})
		require.NoError(t, err)
		_, ok := cred.(*azidentity.ClientSecretCredential)
		assert.True(t, ok)
	})

	t.Run("factory newCredential override takes precedence", func(t *testing.T) {
		called := false
		h := &Handler{
			azureRevokeFactory: &azureRevokeClientFactory{
				newCredential: func() (azcore.TokenCredential, error) {
					called = true
					return nil, nil
				},
			},
		}
		_, err := h.resolveAzureRevokeCredential(ctx, &config.PurchaseHistoryRecord{CloudAccountID: &acctID})
		require.NoError(t, err)
		assert.True(t, called)
	})
}
