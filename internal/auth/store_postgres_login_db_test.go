//go:build integration
// +build integration

package auth

import (
	"context"
	"sync"
	"testing"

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
}
