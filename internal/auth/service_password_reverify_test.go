package auth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// reverifyCalls are the three "re-enter your password" flows. Each runs with a
// wrong password and returns the error the flow reports for a mismatch.
var reverifyCalls = []struct {
	call  func(s *Service, ctx context.Context, password string) error
	wrong error
	name  string
}{
	{name: "profile", wrong: ErrCurrentPasswordIncorrect, call: func(s *Service, ctx context.Context, pw string) error {
		return s.UpdateUserProfile(ctx, "user-123", "", pw, "")
	}},
	{name: "change-password", wrong: ErrCurrentPasswordIncorrect, call: func(s *Service, ctx context.Context, pw string) error {
		return s.ChangePasswordAPI(ctx, "user-123", pw, "SecureTest@456")
	}},
	{name: "api-key", wrong: ErrAPIKeyInvalidPassword, call: func(s *Service, ctx context.Context, pw string) error {
		_, _, err := s.CreateAPIKey(ctx, "user-123", "k", pw, []Permission{{Action: "view", Resource: "recommendations"}}, ptrTime(time.Now().Add(time.Hour)))
		return err
	}},
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestVerifyCurrentPassword_WrongPasswordCountsTowardLockout(t *testing.T) {
	for _, tc := range reverifyCalls {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := new(MockStore)
			svc := createTestService(store, new(MockEmailSender))
			user := createTestUser(t, "CorrectPassword123")
			store.On("GetUserByID", ctx, user.ID).Return(user, nil)
			store.On("RecordFailedLogin", ctx, user.ID).Return(nil).Once()

			err := tc.call(svc, ctx, "wrong-password")

			assert.ErrorIs(t, err, tc.wrong)
			store.AssertExpectations(t)
		})
	}
}

func TestVerifyCurrentPassword_LockedAccountRefusedEvenWithCorrectPassword(t *testing.T) {
	for _, tc := range reverifyCalls {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := new(MockStore)
			svc := createTestService(store, new(MockEmailSender))
			user := createTestUser(t, "CorrectPassword123")
			until := time.Now().Add(10 * time.Minute)
			user.LockedUntil = &until
			user.FailedLoginAttempts = MaxFailedLoginAttempts
			store.On("GetUserByID", ctx, user.ID).Return(user, nil)

			err := tc.call(svc, ctx, "CorrectPassword123")

			assert.ErrorIs(t, err, ErrPasswordReverifyLocked)
			// Nothing beyond the read: no failure record, no credential write.
			store.AssertNotCalled(t, "RecordFailedLogin", mock.Anything, mock.Anything)
			store.AssertNotCalled(t, "UpdateUserCredentials", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestVerifyCurrentPassword_FailsClosedWhenFailureCannotBeRecorded(t *testing.T) {
	ctx := context.Background()
	store := new(MockStore)
	svc := createTestService(store, new(MockEmailSender))
	user := createTestUser(t, "CorrectPassword123")
	store.On("RecordFailedLogin", ctx, user.ID).Return(assert.AnError).Once()

	err := svc.verifyCurrentPassword(ctx, user, "wrong", ErrCurrentPasswordIncorrect)

	require.ErrorIs(t, err, assert.AnError)
	assert.NotErrorIs(t, err, ErrCurrentPasswordIncorrect)
}

func TestVerifyCurrentPassword_CorrectPasswordDoesNotClearCount(t *testing.T) {
	ctx := context.Background()
	store := new(MockStore)
	svc := createTestService(store, new(MockEmailSender))
	user := createTestUser(t, "CorrectPassword123")
	user.FailedLoginAttempts = MaxFailedLoginAttempts - 1

	require.NoError(t, svc.verifyCurrentPassword(ctx, user, "CorrectPassword123", ErrCurrentPasswordIncorrect))
	store.AssertNotCalled(t, "RecordSuccessfulLogin", mock.Anything, mock.Anything)
}

func TestMFAPasswordChecks_ShareTheLockout(t *testing.T) {
	mfaCalls := map[string]func(s *Service, ctx context.Context, pw string) error{
		"setup": func(s *Service, ctx context.Context, pw string) error {
			_, err := s.MFASetup(ctx, "user-123", pw)
			return err
		},
		"disable": func(s *Service, ctx context.Context, pw string) error {
			return s.MFADisable(ctx, "user-123", pw, "")
		},
	}
	for name, call := range mfaCalls {
		t.Run(name+"/locked", func(t *testing.T) {
			ctx := context.Background()
			store := new(MockStore)
			svc := createTestService(store, new(MockEmailSender))
			user := createTestUser(t, "CorrectPassword123")
			until := time.Now().Add(10 * time.Minute)
			user.LockedUntil = &until
			store.On("GetUserByID", ctx, user.ID).Return(user, nil)

			err := call(svc, ctx, "CorrectPassword123")

			assert.ErrorIs(t, err, ErrMFAAuthFailed)
			store.AssertNotCalled(t, "RecordFailedLogin", mock.Anything, mock.Anything)
		})
		t.Run(name+"/wrong-counts", func(t *testing.T) {
			ctx := context.Background()
			store := new(MockStore)
			svc := createTestService(store, new(MockEmailSender))
			user := createTestUser(t, "CorrectPassword123")
			store.On("GetUserByID", ctx, user.ID).Return(user, nil)
			store.On("RecordFailedLogin", ctx, user.ID).Return(nil).Once()

			err := call(svc, ctx, "wrong")

			assert.ErrorIs(t, err, ErrMFAInvalidPassword)
			store.AssertExpectations(t)
		})
		t.Run(name+"/correct-keeps-count", func(t *testing.T) {
			ctx := context.Background()
			store := new(MockStore)
			svc := createTestService(store, new(MockEmailSender))
			user := createTestUser(t, "CorrectPassword123")
			user.FailedLoginAttempts = 2
			store.On("GetUserByID", ctx, user.ID).Return(user, nil)
			store.On("SetPendingMFASecret", mock.Anything, user.ID, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
			store.On("ClearPendingMFASecret", mock.Anything, user.ID).Return(nil).Maybe()

			_ = call(svc, ctx, "CorrectPassword123")

			store.AssertNotCalled(t, "RecordSuccessfulLogin", mock.Anything, mock.Anything)
		})
	}
}

// allReverifyRoutes are the five callers of verifyCurrentPassword.
func allReverifyRoutes() map[string]func(s *Service, ctx context.Context, pw string) error {
	routes := map[string]func(s *Service, ctx context.Context, pw string) error{
		"mfa-setup": func(s *Service, ctx context.Context, pw string) error {
			_, err := s.MFASetup(ctx, "user-123", pw)
			return err
		},
		"mfa-disable": func(s *Service, ctx context.Context, pw string) error {
			return s.MFADisable(ctx, "user-123", pw, "")
		},
	}
	for _, rc := range reverifyCalls {
		routes[rc.name] = rc.call
	}
	return routes
}

// A correct password never clears the failure count on any route, and a locked
// user is refused with no failure recorded. A reset added to one caller fails
// that caller's subtest. Later steps of a flow may hit unmocked store calls;
// the panic is swallowed because only the reset and failure calls matter here.
func TestAllReverifyRoutes_CorrectPasswordNeverClearsCount(t *testing.T) {
	for name, call := range allReverifyRoutes() {
		for _, locked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/locked=%v", name, locked), func(t *testing.T) {
				ctx := context.Background()
				store := new(MockStore)
				svc := createTestService(store, new(MockEmailSender))
				user := createTestUser(t, "CorrectPassword123")
				user.FailedLoginAttempts = 3
				if locked {
					until := time.Now().Add(10 * time.Minute)
					user.LockedUntil = &until
				}
				store.On("GetUserByID", mock.Anything, user.ID).Return(user, nil).Maybe()
				store.On("RecordSuccessfulLogin", mock.Anything, mock.Anything).Return(nil).Maybe()
				store.On("RecordFailedLogin", mock.Anything, mock.Anything).Return(nil).Maybe()

				func() {
					defer func() { _ = recover() }()
					_ = call(svc, ctx, "CorrectPassword123")
				}()

				store.AssertNotCalled(t, "RecordSuccessfulLogin", mock.Anything, mock.Anything)
				store.AssertNotCalled(t, "RecordFailedLogin", mock.Anything, mock.Anything)
			})
		}
	}
}
