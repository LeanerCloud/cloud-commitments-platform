package auth

import (
	"context"
	"fmt"
)

func (s *PostgresStore) RecordFailedLogin(ctx context.Context, userID string) error {
	// An elapsed lockout window starts a fresh count: otherwise the stale
	// counter stays at the threshold and one failure per window re-locks the
	// account forever.
	result, err := s.db.Exec(ctx, `
		UPDATE users SET
			failed_login_attempts = CASE WHEN locked_until IS NOT NULL AND locked_until <= NOW()
				THEN 1 ELSE failed_login_attempts + 1 END,
			locked_until = CASE
				WHEN (CASE WHEN locked_until IS NOT NULL AND locked_until <= NOW()
					THEN 1 ELSE failed_login_attempts + 1 END) >= $2
					THEN GREATEST(COALESCE(locked_until, NOW()), NOW() + make_interval(secs => $3))
				WHEN locked_until IS NOT NULL AND locked_until <= NOW() THEN NULL
				ELSE locked_until END,
			updated_at = NOW()
		WHERE id = $1
	`, userID, MaxFailedLoginAttempts, AccountLockoutDuration.Seconds())
	if err != nil {
		return fmt.Errorf("failed to record failed login: %w", err)
	}
	if result.RowsAffected() == 0 {
		return fmt.Errorf("user not found: %s", userID)
	}
	return nil
}

func (s *PostgresStore) RecordSuccessfulLogin(ctx context.Context, userID string) error {
	result, err := s.db.Exec(ctx, `
		UPDATE users SET last_login_at = NOW(), failed_login_attempts = 0,
			locked_until = NULL, updated_at = NOW()
		WHERE id = $1
	`, userID)
	if err != nil {
		return fmt.Errorf("failed to record successful login: %w", err)
	}
	if result.RowsAffected() == 0 {
		return fmt.Errorf("user not found: %s", userID)
	}
	return nil
}
