//go:build integration
// +build integration

package auth

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loginCounters(t *testing.T, store *PostgresStore, id string) (attempts int, locked bool) {
	t.Helper()
	require.NoError(t, store.db.QueryRow(context.Background(),
		`SELECT failed_login_attempts, COALESCE(locked_until > NOW(), false) FROM users WHERE id = $1`, id).Scan(&attempts, &locked))
	return attempts, locked
}

// Concurrent failures must each count (no lost update) and an elapsed lock
// must restart the count at one (review P2-5).
func TestIntegration_RecordFailedLogin_ConcurrentAndExpiry(t *testing.T) {
	store := NewPostgresStore(setupAuthTestDB(t))
	ctx := context.Background()
	user := &User{Email: "lockout@example.com", PasswordHash: "h", Active: true, GroupIDs: []string{DefaultPurchaserGroupID}}
	require.NoError(t, store.CreateUser(ctx, user))

	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, store.RecordFailedLogin(ctx, user.ID))
		}()
	}
	wg.Wait()
	attempts, locked := loginCounters(t, store, user.ID)
	assert.Equal(t, n, attempts)
	assert.True(t, locked)

	_, err := store.db.Exec(ctx, `UPDATE users SET locked_until = NOW() - interval '1 minute' WHERE id = $1`, user.ID)
	require.NoError(t, err)
	require.NoError(t, store.RecordFailedLogin(ctx, user.ID))
	attempts, locked = loginCounters(t, store, user.ID)
	assert.Equal(t, 1, attempts)
	assert.False(t, locked)
	assert.Nil(t, lockedUntil(t, store, user.ID), "an expired lock must be cleared by the restart")
}

func lockedUntil(t *testing.T, store *PostgresStore, id string) *time.Time {
	t.Helper()
	var until *time.Time
	require.NoError(t, store.db.QueryRow(context.Background(), `SELECT locked_until FROM users WHERE id = $1`, id).Scan(&until))
	return until
}

func TestIntegration_RecordFailedLogin_LockPolicy(t *testing.T) {
	store := NewPostgresStore(setupAuthTestDB(t))
	ctx := context.Background()
	newUser := func(email string) *User {
		u := &User{Email: email, PasswordHash: "h", Active: true, GroupIDs: []string{DefaultPurchaserGroupID}}
		require.NoError(t, store.CreateUser(ctx, u))
		return u
	}

	t.Run("failure before expiry increments", func(t *testing.T) {
		u := newUser("policy-increment@example.com")
		for i := 0; i < MaxFailedLoginAttempts-1; i++ {
			require.NoError(t, store.RecordFailedLogin(ctx, u.ID))
		}
		attempts, locked := loginCounters(t, store, u.ID)
		assert.Equal(t, MaxFailedLoginAttempts-1, attempts)
		assert.False(t, locked)
		assert.Nil(t, lockedUntil(t, store, u.ID))
	})

	t.Run("reaching the threshold locks for the lockout duration", func(t *testing.T) {
		u := newUser("policy-threshold@example.com")
		var before, after time.Time
		require.NoError(t, store.db.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&before))
		for i := 0; i < MaxFailedLoginAttempts; i++ {
			require.NoError(t, store.RecordFailedLogin(ctx, u.ID))
		}
		require.NoError(t, store.db.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&after))
		until := lockedUntil(t, store, u.ID)
		require.NotNil(t, until)
		assert.WithinRange(t, *until, before.Add(AccountLockoutDuration), after.Add(AccountLockoutDuration))
	})

	t.Run("an active lock is never shortened", func(t *testing.T) {
		u := newUser("policy-active@example.com")
		_, err := store.db.Exec(ctx, `UPDATE users SET failed_login_attempts = $2, locked_until = NOW() + interval '1 hour' WHERE id = $1`,
			u.ID, MaxFailedLoginAttempts)
		require.NoError(t, err)
		var want time.Time
		require.NoError(t, store.db.QueryRow(ctx, `SELECT locked_until FROM users WHERE id = $1`, u.ID).Scan(&want))
		require.NoError(t, store.RecordFailedLogin(ctx, u.ID))
		got := lockedUntil(t, store, u.ID)
		require.NotNil(t, got)
		assert.False(t, got.Before(want), "lock moved from %v to %v", want, *got)
		attempts, locked := loginCounters(t, store, u.ID)
		assert.Equal(t, MaxFailedLoginAttempts+1, attempts)
		assert.True(t, locked)
	})
}
