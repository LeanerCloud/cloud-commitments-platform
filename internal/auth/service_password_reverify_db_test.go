//go:build integration

package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stolen session guessing the current password on the profile route locks the
// account after MaxFailedLoginAttempts wrong guesses; the lock is per user, so
// it holds whatever IP the guesses come from, and the correct password is then
// refused too.
func TestIntegration_ProfileWrongPasswordsLockAccount(t *testing.T) {
	t.Parallel()
	f := newCredentialRaceFixture(t, NewPostgresStore(setupAuthTestDB(t)), "reverify-lockout@example.com")
	ctx := t.Context()

	for i := 0; i < MaxFailedLoginAttempts; i++ {
		err := f.svc.UpdateUserProfile(ctx, f.user.ID, "", "WrongPassword123!", "")
		require.ErrorIs(t, err, ErrCurrentPasswordIncorrect, "guess %d", i+1)
	}
	require.NotNil(t, f.stored().LockedUntil)

	err := f.svc.UpdateUserProfile(ctx, f.user.ID, "", credentialRacePassword, "")
	assert.ErrorIs(t, err, ErrPasswordReverifyLocked)
	_, _, err = f.svc.CreateAPIKey(ctx, f.user.ID, "k", credentialRacePassword, nil, nil)
	assert.ErrorIs(t, err, ErrPasswordReverifyLocked)
	err = f.svc.ChangePasswordAPI(ctx, f.user.ID, credentialRacePassword, credentialRaceNew)
	assert.ErrorIs(t, err, ErrPasswordReverifyLocked)
}

// A correct password on the profile route must not zero the count that wrong
// MFA codes build up: 4 wrong codes, a no-op profile save, then more wrong
// codes still lock the account at the configured total.
func TestIntegration_CorrectPasswordDoesNotResetMFAGuessCount(t *testing.T) {
	t.Parallel()
	f := newCredentialRaceFixture(t, NewPostgresStore(setupAuthTestDB(t)), "reverify-mfa-reset@example.com")
	ctx := t.Context()
	f.enrollMFA()
	secret := f.stored().MFASecret

	for i := 0; i < MaxFailedLoginAttempts-1; i++ {
		err := f.svc.MFADisable(ctx, f.user.ID, credentialRacePassword, wrongMFACode(t, secret))
		require.ErrorIs(t, err, ErrMFAInvalidCode)
	}
	require.NoError(t, f.svc.UpdateUserProfile(ctx, f.user.ID, "", credentialRacePassword, ""))
	assert.Equal(t, MaxFailedLoginAttempts-1, f.stored().FailedLoginAttempts)

	err := f.svc.MFADisable(ctx, f.user.ID, credentialRacePassword, wrongMFACode(t, secret))
	require.ErrorIs(t, err, ErrMFAInvalidCode)
	require.NotNil(t, f.stored().LockedUntil, "the fifth wrong code must lock")
}
