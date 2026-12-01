//go:build integration

package config

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistration_ListAccountRegistrations_Postgres(t *testing.T) {
	ctx := context.Background()
	store := setupRampStepStore(ctx, t)

	// Three rows, newest last inserted; one carries a pre-cap oversize
	// description and a credential blob.
	for i := 0; i < 3; i++ {
		reg := &AccountRegistration{
			ReferenceToken: fmt.Sprintf("tok-%d", i), Status: "pending", Provider: "aws",
			ExternalID: fmt.Sprintf("12345678901%d", i), AccountName: fmt.Sprintf("Acct %d", i),
			ContactEmail: "owner@example.com",
		}
		if i == 1 {
			reg.Description = strings.Repeat("d", 1<<20)
			reg.RegCredentialType = "aws_access_keys"
			reg.RegCredentialPayload = strings.Repeat("p", 4096)
		}
		require.NoError(t, store.CreateAccountRegistration(ctx, reg))
		_, err := store.db.Exec(ctx, `UPDATE account_registrations SET created_at = $2 WHERE id = $1`,
			reg.ID, time.Now().Add(time.Duration(i)*time.Minute))
		require.NoError(t, err)
		if i == 1 {
			_, err = store.db.Exec(ctx, `UPDATE account_registrations SET rejection_reason = $2 WHERE id = $1`,
				reg.ID, strings.Repeat("r", 1<<16))
			require.NoError(t, err)
		}
	}

	page1, err := store.ListAccountRegistrations(ctx, AccountRegistrationFilter{Limit: 2})
	require.NoError(t, err)
	require.Len(t, page1, 2)
	assert.Equal(t, "Acct 2", page1[0].AccountName, "newest first")
	assert.Equal(t, "Acct 1", page1[1].AccountName)
	assert.Len(t, page1[1].Description, MaxRegistrationDescriptionLen, "description is read as a prefix")
	assert.Len(t, page1[1].RejectionReason, MaxRegistrationDescriptionLen, "legacy long reason is read as a prefix")
	assert.True(t, page1[1].HasCredentials)
	assert.Empty(t, page1[1].RegCredentialPayload, "the credential blob is not read for the list")

	page2, err := store.ListAccountRegistrations(ctx, AccountRegistrationFilter{Limit: 2, Offset: 2})
	require.NoError(t, err)
	require.Len(t, page2, 1)
	assert.Equal(t, "Acct 0", page2[0].AccountName)

	past, err := store.ListAccountRegistrations(ctx, AccountRegistrationFilter{Limit: 2, Offset: 10})
	require.NoError(t, err)
	assert.Empty(t, past)

	full, err := store.GetAccountRegistration(ctx, page1[1].ID)
	require.NoError(t, err)
	assert.Len(t, full.Description, 1<<20, "the single-row read still returns the whole description")
	assert.NotEmpty(t, full.RegCredentialPayload)
}
