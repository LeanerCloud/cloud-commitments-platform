package auth

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"golang.org/x/crypto/bcrypt"
)

// bcryptCost is the work factor for bcrypt password hashing.
// OWASP recommends at least 10, we use 12 for stronger protection against brute-force attacks.
// This adds about 4x more computational cost compared to DefaultCost (10).
const bcryptCost = 12

// dummyPasswordHash is a pre-computed bcrypt hash of a random constant string.
// It is used by Login to run a timing-equalizing bcrypt.CompareHashAndPassword
// when the requested email does not exist, so an attacker cannot distinguish a
// missing account from a wrong-password attempt via response time (issue #416).
// The plain-text "dummy" value is intentionally unguessable and never stored.
//
// Generated once at compile time with cost bcryptCost (12).
//
//nolint:gosec // G101: this is a public sentinel hash for constant-time compare, not a real credential
const dummyPasswordHash = "$2a$12$iAMeexq41AwZ2Dj9oAvGfeVHQxK5ffLPPTNxwPB8bsf7olA730dxO" // #nosec G101 -- public sentinel hash for constant-time compare; not a real credential

// Password validation constants following NIST guidelines.
const (
	minPasswordLength     = 12  // Minimum password length
	maxPasswordLength     = 128 // Maximum password length to prevent bcrypt DoS
	passwordHistorySize   = 5   // Number of previous passwords to remember
	repeatedCharThreshold = 3   // Number of identical consecutive characters to reject

	// PasswordResetRateLimit is the minimum interval between password reset requests
	// for the same email address. A second request within this window is silently
	// dropped (the existing token remains valid) to prevent a griefing vector where
	// an attacker repeatedly requests resets to perpetually invalidate the victim's
	// legitimate link.
	PasswordResetRateLimit = 1 * time.Minute

	// resetClockSkewMargin is the allowance for instances whose clocks differ when
	// telling an invite token from a reset token by remaining lifetime.
	resetClockSkewMargin = 5 * time.Minute
)

// commonPasswords is a list of commonly used weak passwords to reject
// Based on NIST guidelines and common password lists.
var commonPasswords = []string{
	"password", "123456", "qwerty", "admin", "welcome", "letmein",
	"monkey", "dragon", "master", "login", "abc123", "starwars",
	"trustno1", "password1", "password123", "admin123", "root",
	"qwerty123", "welcome1", "password!", "admin@123", "test1234",
	"user123", "letmein1", "changeme", "default", "superman",
	"iloveyou", "princess", "football", "baseball", "sunshine",
}

// hashPassword hashes a password using bcrypt.
// Bcrypt handles salting internally, so no external salt is needed.
func (s *Service) hashPassword(password string) (string, error) {
	cost := bcryptCost
	if s.bcryptCostOverride > 0 {
		cost = s.bcryptCostOverride
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return "", err
	}

	return string(hash), nil
}

// dummyHashForCompare returns the hash Login compares against when the
// account cannot log in. Production always uses dummyPasswordHash, at the
// same cost as real hashes. When a test lowers the cost with
// bcryptCostOverride, the dummy hash uses that cost too, so the compare still
// takes as long as a real one in that test instead of a full cost-12 compare.
func (s *Service) dummyHashForCompare() string {
	if s.bcryptCostOverride <= 0 {
		return dummyPasswordHash
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("timing-equalizer"), s.bcryptCostOverride)
	if err != nil {
		return dummyPasswordHash
	}
	return string(hash)
}

// verifyPassword verifies a password against a bcrypt hash.
func (s *Service) verifyPassword(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

// containsRepeatedChars checks if password contains n or more identical consecutive characters.
// For example, "aaa", "111", "###" would be caught with n=3.
// Note: this checks for repeated (identical) chars, not sequential runs (abc, 123) --
// the name "Sequential" in the original was misleading; renamed for accuracy (03-L3).
func containsRepeatedChars(password string, n int) bool {
	if len(password) < n || n < 2 {
		return false
	}

	count := 1
	lastChar := rune(0)

	for _, char := range password {
		if char == lastChar {
			count++
			if count >= n {
				return true
			}
		} else {
			count = 1
			lastChar = char
		}
	}

	return false
}

// checkPasswordHistory verifies that the new password hasn't been used recently.
// Checks the current password hash and the prior-password history separately so
// the caller can render a more useful message for the dominant case (user
// re-typing their existing password on the reset form): see issue #459.
func (s *Service) checkPasswordHistory(newPassword, currentHash string, passwordHistory []string) error {
	// Check against current password first; distinct message so the user
	// can tell "I typed my current one" from "this matches an old one".
	if currentHash != "" && s.verifyPassword(newPassword, currentHash) {
		return fmt.Errorf("%w: this is your current password, choose a different one", ErrPasswordPolicy)
	}

	// Check against all stored password hashes in history
	for _, oldHash := range passwordHistory {
		if s.verifyPassword(newPassword, oldHash) {
			return fmt.Errorf("%w: password has been used recently, please choose a different password", ErrPasswordPolicy)
		}
	}
	return nil
}

// addToPasswordHistory adds a new password hash to the history and maintains the limit.
func addToPasswordHistory(currentHash string, existingHistory []string) []string {
	// Create new history array with current password at the beginning
	newHistory := []string{currentHash}

	// Add existing passwords up to the limit (keeping most recent)
	for i := 0; i < len(existingHistory) && len(newHistory) < passwordHistorySize; i++ {
		newHistory = append(newHistory, existingHistory[i])
	}

	return newHistory
}

// validatePassword validates password requirements following NIST guidelines.
func (s *Service) validatePassword(password string) error {
	if err := s.validatePasswordRules(password); err != nil {
		return fmt.Errorf("%w: %w", ErrPasswordPolicy, err)
	}
	return nil
}

func (s *Service) validatePasswordRules(password string) error {
	// Check minimum length
	if len(password) < minPasswordLength {
		return fmt.Errorf("password must be at least %d characters", minPasswordLength)
	}

	// Check maximum length to prevent bcrypt DoS attacks
	// bcrypt has a 72-byte limit, but we enforce a lower limit for practical reasons
	if len(password) > maxPasswordLength {
		return fmt.Errorf("password must not exceed %d characters", maxPasswordLength)
	}

	// Check for complexity requirements
	if err := s.validatePasswordComplexity(password); err != nil {
		return err
	}

	// Check for sequential identical characters
	if containsRepeatedChars(password, repeatedCharThreshold) {
		return fmt.Errorf("password must not contain %d or more identical consecutive characters", repeatedCharThreshold)
	}

	// Check against common passwords
	if err := s.checkCommonPasswords(password); err != nil {
		return err
	}

	return nil
}

// validatePasswordComplexity checks that password meets complexity requirements.
func (s *Service) validatePasswordComplexity(password string) error {
	hasUpper, hasLower, hasNumber, hasSpecial := checkCharacterTypes(password)
	return validateCharacterRequirements(hasUpper, hasLower, hasNumber, hasSpecial)
}

func checkCharacterTypes(password string) (hasUpper, hasLower, hasNumber, hasSpecial bool) {
	for _, c := range password {
		switch {
		case unicode.IsUpper(c):
			hasUpper = true
		case unicode.IsLower(c):
			hasLower = true
		case unicode.IsNumber(c):
			hasNumber = true
		case unicode.IsPunct(c) || unicode.IsSymbol(c):
			hasSpecial = true
		}
	}
	return
}

func validateCharacterRequirements(hasUpper, hasLower, hasNumber, hasSpecial bool) error {
	if !hasUpper || !hasLower || !hasNumber || !hasSpecial {
		return fmt.Errorf("password must contain at least one uppercase letter, one lowercase letter, one number, and one special character")
	}
	return nil
}

// checkCommonPasswords verifies password is not in common password list.
func (s *Service) checkCommonPasswords(password string) error {
	lowerPass := strings.ToLower(password)
	for _, common := range commonPasswords {
		if lowerPass == common {
			return fmt.Errorf("password is too common, please choose a stronger password")
		}
	}
	return nil
}

// invalidateUserCredentialsBestEffort revokes every credential surface a
// password rotation must close: sessions and API keys. A leaked API key
// authenticates via X-API-Key and never touches the session store, so it
// would otherwise survive a password change or reset meant to lock an
// attacker out (issue #102).
//
// Both cleanups are best-effort: failures are logged, not returned, because
// the new password has already taken effect by the time this runs. They are
// not what enforces the rotation: the password write bumps
// users.password_version, and ValidateSession and ValidateUserAPIKey reject
// any credential issued under an older version (issues #398, #402). Shared
// by ChangePassword, ConfirmPasswordReset and UpdateUserProfile so the two
// checks live in one place instead of three.
func (s *Service) invalidateUserCredentialsBestEffort(ctx context.Context, userID, opName string) {
	if err := s.store.DeleteUserSessions(ctx, userID); err != nil {
		logging.Warnf("Failed to delete sessions for user %s during %s: %v", userID, opName, err)
	}
	if err := s.RevokeAllUserAPIKeys(ctx, userID); err != nil {
		logging.Warnf("Failed to revoke API keys for user %s during %s: %v", userID, opName, err)
	}
}

// verifyCurrentPassword is the single "re-enter your password" check for
// profile update, password change, API key creation and MFA setup and
// disable. It shares the login lockout: a locked account is refused before any
// hash compare and a wrong password counts toward the lock. A correct password
// does not clear the count (only a real login does), or a no-op profile save
// would reset the budget that wrong MFA codes draw on. If the failure cannot
// be recorded the check fails closed, so a store outage does not turn it into
// an unlimited guessing oracle. wrong is the error returned for a mismatch, so
// each caller keeps its own mapping. The MFA callers refuse a locked user
// first (rejectLockedMFAUser), so the lock branch is unreachable for them.
func (s *Service) verifyCurrentPassword(ctx context.Context, user *User, password string, wrong error) error {
	if accountLocked(user) {
		logging.Warnf("Password re-verification refused for locked account (locked for %v more)", time.Until(*user.LockedUntil).Round(time.Minute))
		return ErrPasswordReverifyLocked
	}
	if s.verifyPassword(password, user.PasswordHash) {
		return nil
	}
	if err := s.store.RecordFailedLogin(ctx, user.ID); err != nil {
		return fmt.Errorf("failed to record incorrect password attempt: %w", err)
	}
	return wrong
}

// ChangePassword allows a user to change their password.
func (s *Service) ChangePassword(ctx context.Context, userID string, req ChangePasswordRequest) error {
	user, err := s.loadUser(ctx, userID)
	if err != nil {
		return err
	}

	// Verify current password
	err = s.verifyCurrentPassword(ctx, user, req.CurrentPassword, ErrCurrentPasswordIncorrect)
	if err != nil {
		return err
	}

	// Validate new password against requirements
	err = s.validatePassword(req.NewPassword)
	if err != nil {
		return err
	}

	// Check password history to prevent reuse (includes current password)
	err = s.checkPasswordHistory(req.NewPassword, user.PasswordHash, user.PasswordHistory)
	if err != nil {
		return err
	}

	// Hash the new password
	passwordHash, err := s.hashPassword(req.NewPassword)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	readPasswordHash := user.PasswordHash
	// Update password history (add current password to history)
	user.PasswordHistory = addToPasswordHistory(user.PasswordHash, user.PasswordHistory)

	// Set new password
	user.PasswordHash = passwordHash

	if err := s.store.UpdateUserCredentials(ctx, user, user.Email, readPasswordHash); err != nil {
		return err
	}

	// Invalidate sessions and API keys only after the new password is
	// persisted (non-critical, best-effort -- issue #102). Invalidating
	// first would mean a failed UpdateUserCredentials leaves the caller with revoked
	// credentials for a password that never actually changed (CodeRabbit
	// finding on #392).
	s.invalidateUserCredentialsBestEffort(ctx, userID, "password change")

	s.notifyPasswordChange(ctx, userID, req.NewPassword)
	return nil
}
