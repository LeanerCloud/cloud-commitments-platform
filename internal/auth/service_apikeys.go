package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// apiKeyUsageWindow is the length of the request_count_window bucket
	// maintained by PostgresStore.RecordAPIKeyUsage. It is the single source
	// of truth for the window length: the store passes it into the SQL as an
	// interval and the API read path uses it to decide whether a stored
	// window has expired (effectiveWindowUsage), so the write and read sides
	// cannot drift apart.
	apiKeyUsageWindow = 24 * time.Hour

	// apiKeyUsageFlushTimeout bounds a single usage-counter write. The write
	// happens off the auth hot path, so a slow database delays the counter,
	// never the caller's request.
	apiKeyUsageFlushTimeout = 5 * time.Second

	// MaxAPIKeyLifetime caps how far in the future ExpiresAt may be set on
	// creation. A key that never expires (nil ExpiresAt) survived
	// indefinitely, including past a password rotation intended to lock out
	// an attacker holding it (issue #102); one year bounds the blast radius
	// of a leaked key to a re-issuance cycle without forcing short-lived
	// CI/CD credentials to be re-minted more often than that.
	MaxAPIKeyLifetime = 365 * 24 * time.Hour
)

// CreateAPIKey creates a new user API key with scoped permissions. The
// caller's current password must be supplied and is re-verified against the
// stored hash before minting a key: a stolen session token alone must not be
// enough to create a durable, potentially wildcard-scoped credential, the
// same defense-in-depth MFASetup/MFADisable already apply (issue #102).
// Returns the full API key (shown only once), key info, and error.
func (s *Service) CreateAPIKey(ctx context.Context, userID, name, password string, permissions []Permission, expiresAt *time.Time) (string, *UserAPIKey, error) {
	user, err := s.loadActiveUser(ctx, userID)
	if err != nil {
		return "", nil, err
	}

	if err := s.validateCreateAPIKeyRequest(ctx, user, password, name, permissions, expiresAt); err != nil {
		return "", nil, err
	}

	// Generate a secure random key (32 bytes = 256 bits)
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return "", nil, fmt.Errorf("failed to generate random key: %w", err)
	}

	// Base64 encode to create the API key
	apiKey := base64.RawURLEncoding.EncodeToString(keyBytes)

	// Compute SHA-256 hash of the key for storage
	hash := sha256.Sum256([]byte(apiKey))
	keyHash := base64.RawURLEncoding.EncodeToString(hash[:])

	// Extract key prefix (first 8 chars) for display. The key is always 43 chars
	// (32 random bytes base64url-encoded), so [:8] is safe today. The guard makes
	// the function robust to future changes in key-generation length (03-L2).
	keyPrefix := apiKey
	if len(apiKey) > 8 {
		keyPrefix = apiKey[:8]
	}

	// Validate permissions - ensure they don't exceed user's permissions
	if err := s.validateAPIKeyPermissions(ctx, user, permissions); err != nil {
		return "", nil, fmt.Errorf("invalid permissions: %w", err)
	}

	// Create UserAPIKey record
	now := time.Now()
	keyID := uuid.New().String()

	userAPIKey := &UserAPIKey{
		ID:          keyID,
		UserID:      userID,
		Name:        name,
		KeyPrefix:   keyPrefix,
		KeyHash:     keyHash,
		Permissions: permissions,
		ExpiresAt:   expiresAt,
		CreatedAt:   now,
		LastUsedAt:  nil,
		IsActive:    true,
		// The version of the row whose password was just verified, so a
		// rotation that commits before this insert still invalidates the key.
		PasswordVersion: user.PasswordVersion,
	}

	// Store the API key
	if err := s.store.CreateAPIKey(ctx, userAPIKey); err != nil {
		return "", nil, fmt.Errorf("failed to create API key: %w", err)
	}

	logging.Infof("Created API key %s for user %s", keyPrefix, userID)

	return apiKey, userAPIKey, nil
}

// validateCreateAPIKeyRequest checks the caller-supplied fields of a
// CreateAPIKey call: password re-verification, key name, the required
// permissions scope, and the mandatory, capped expiry (issues #61, #102).
// Extracted out of CreateAPIKey to keep its cyclomatic complexity under the
// repo's gocyclo gate.
func (s *Service) validateCreateAPIKeyRequest(ctx context.Context, user *User, password, name string, permissions []Permission, expiresAt *time.Time) error {
	if err := s.verifyCurrentPassword(ctx, user, password, ErrAPIKeyInvalidPassword); err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("API key name is required")
	}
	// Reject unscoped keys outright: an unscoped key used to inherit the
	// owner's full permission set (computeEffectivePermissionsFromAuthCtx),
	// which made "leave scope blank" the most permissive option in the UI.
	// Requiring at least one explicit permission forces scoping to be a
	// deliberate choice (issue #61).
	if len(permissions) == 0 {
		return ErrEmptyAPIKeyPermissions
	}
	for i, p := range permissions {
		if err := validateMaxPurchaseAmount(i, p); err != nil {
			return err
		}
	}
	// ExpiresAt is mandatory and capped: a nil value used to mean "never
	// expires", which let a single leaked key outlive any credential rotation.
	if expiresAt == nil {
		return fmt.Errorf("%w", ErrAPIKeyExpiresAtRequired)
	}
	now := time.Now()
	if !expiresAt.After(now) {
		return fmt.Errorf("%w", ErrAPIKeyExpiresAtInPast)
	}
	if expiresAt.After(now.Add(MaxAPIKeyLifetime)) {
		return fmt.Errorf("%w", ErrAPIKeyExpiresAtTooFar)
	}
	return nil
}

// validateAPIKeyPermissions ensures the key's permissions don't exceed the
// user's permissions. Administrators-group members hold {admin, *}, so the
// per-permission HasPermission check below already passes for every requested
// permission; no role-based short-circuit is needed.
//
// Only action and resource are checked here. A key permission's Constraints
// are not compared with the owner's at creation; they are enforced at check
// time, where HasAPIKeyPermissionForConstraintsAPI requires every request to
// pass both the key's constraints and the owner's. That holds for an
// {admin, *} key permission too: permissionsAllow applies its Constraints on
// every check, not only under StrictScope (issue #956).
func (s *Service) validateAPIKeyPermissions(ctx context.Context, user *User, permissions []Permission) error {
	// Get user's auth context to check their permissions
	authCtx, err := s.GetAuthContext(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("failed to get user permissions: %w", err)
	}

	// Validate each requested permission
	for _, perm := range permissions {
		if !authCtx.HasPermission(perm.Action, perm.Resource) {
			return fmt.Errorf("user does not have permission for action=%s resource=%s", perm.Action, perm.Resource)
		}
	}

	return nil
}

// ListUserAPIKeys retrieves all API keys for a user.
//
// A key minted before the owner's last password change is returned with
// IsActive=false even when its row is still active: ValidateUserAPIKey
// already rejects it, and the row only stays active when the best-effort
// revocation scan after the password change failed (issue #534).
func (s *Service) ListUserAPIKeys(ctx context.Context, userID string) ([]*UserAPIKey, error) {
	user, err := s.loadUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	keys, err := s.store.ListAPIKeysByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}

	return markPasswordRotatedKeysInactive(keys, user.PasswordVersion), nil
}

// markPasswordRotatedKeysInactive returns keys with every key minted under a
// password version older than passwordVersion replaced by an inactive copy,
// leaving the store's structs untouched.
//
// It compares with < rather than the != that ValidateUserAPIKey uses because
// the user row is read before the keys: a key minted after a rotation that
// lands between the two reads carries a newer version than this snapshot and
// is valid. password_version only ever increases (migration 000103's trigger),
// so a key older than the snapshot is stale whatever happens after the read.
func markPasswordRotatedKeysInactive(keys []*UserAPIKey, passwordVersion int64) []*UserAPIKey {
	out := make([]*UserAPIKey, len(keys))
	for i, key := range keys {
		out[i] = key
		if key.PasswordVersion < passwordVersion {
			stale := *key
			stale.IsActive = false
			out[i] = &stale
		}
	}
	return out
}

// GetAPIKeyByHash retrieves an API key by its hash (for authentication).
func (s *Service) GetAPIKeyByHash(ctx context.Context, keyHash string) (*UserAPIKey, error) {
	key, err := s.store.GetAPIKeyByHash(ctx, keyHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // treat not-found as nil key; callers check for nil
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}

	return key, nil
}

// authorizeAPIKeyAccess looks up the key and the caller, then returns the key
// together with a permission error if the caller is neither the key owner nor
// an admin. The action string ("revoke" / "delete") is used only in the error
// message so callers get a context-specific message. Pulled out of
// RevokeAPIKey and DeleteAPIKey to deduplicate the identical ownership check
// and keep both functions under the cyclomatic limit.
func (s *Service) authorizeAPIKeyAccess(ctx context.Context, userID, keyID, action string) (*UserAPIKey, error) {
	key, err := s.store.GetAPIKeyByID(ctx, keyID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAPIKeyNotFound
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}
	if key == nil {
		return nil, ErrAPIKeyNotFound
	}

	if _, err := s.loadUser(ctx, userID); err != nil {
		return nil, err
	}

	if key.UserID != userID {
		isAdmin, err := s.UserHasAdminCapability(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("failed to check admin capability: %w", err)
		}
		if !isAdmin {
			return nil, fmt.Errorf("%w: cannot %s another user's API key", ErrAPIKeyNotOwned, action)
		}
	}

	return key, nil
}

// RevokeAPIKey deactivates an API key (soft delete).
func (s *Service) RevokeAPIKey(ctx context.Context, userID, keyID string) error {
	key, err := s.authorizeAPIKeyAccess(ctx, userID, keyID, "revoke")
	if err != nil {
		return err
	}

	// Revoke the key
	key.IsActive = false
	if err := s.store.UpdateAPIKey(ctx, key); err != nil {
		return fmt.Errorf("failed to revoke API key: %w", err)
	}

	logging.Infof("Revoked API key %s for user %s", key.KeyPrefix, key.UserID)

	return nil
}

// DeleteAPIKey permanently deletes an API key.
func (s *Service) DeleteAPIKey(ctx context.Context, userID, keyID string) error {
	key, err := s.authorizeAPIKeyAccess(ctx, userID, keyID, "delete")
	if err != nil {
		return err
	}

	// Delete the key
	if err := s.store.DeleteAPIKey(ctx, keyID); err != nil {
		return fmt.Errorf("failed to delete API key: %w", err)
	}

	logging.Infof("Deleted API key %s for user %s", key.KeyPrefix, key.UserID)

	return nil
}

// RevokeAllUserAPIKeys deactivates every still-active API key owned by a
// user. Called by ChangePassword and ConfirmPasswordReset alongside
// DeleteUserSessions: a password rotation meant to lock out an attacker
// otherwise left any API key they had minted fully valid, since keys are
// presented via X-API-Key and never touch the session store (issue #102).
//
// Best-effort like the sibling DeleteUserSessions call: a transient store
// failure here is logged by the caller and does not block the password
// change itself, since the new password has already taken effect.
func (s *Service) RevokeAllUserAPIKeys(ctx context.Context, userID string) error {
	keys, err := s.store.ListAPIKeysByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to list API keys for user %s: %w", userID, err)
	}
	for _, key := range keys {
		if !key.IsActive {
			continue
		}
		key.IsActive = false
		if err := s.store.UpdateAPIKey(ctx, key); err != nil {
			return fmt.Errorf("failed to revoke API key %s for user %s: %w", key.ID, userID, err)
		}
	}
	return nil
}

// validateAPIKeyStatus checks that the key is active and not expired.
func validateAPIKeyStatus(key *UserAPIKey) error {
	if !key.IsActive {
		return fmt.Errorf("API key is revoked")
	}
	if key.ExpiresAt != nil && time.Now().After(*key.ExpiresAt) {
		return fmt.Errorf("API key has expired")
	}
	return nil
}

// ValidateUserAPIKey validates an API key and returns the key info and associated user.
//
// Validation is deliberately side-effect free: it books no usage. A single
// HTTP request validates the same credential several times (authentication
// resolves the principal, then every permission check re-validates, and the
// multi-verb gates re-validate once per verb), so booking here would count
// validations rather than requests and inflate every usage number by a
// per-endpoint factor. Usage is booked exactly once per request by the API
// layer -- see Handler.validateSecurityContext, which calls RecordUsageAsync
// on the one code path guaranteed to run once per request.
func (s *Service) ValidateUserAPIKey(ctx context.Context, apiKey string) (*UserAPIKey, *User, error) {
	hash := sha256.Sum256([]byte(apiKey))
	keyHash := base64.RawURLEncoding.EncodeToString(hash[:])

	key, err := s.GetAPIKeyByHash(ctx, keyHash)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to validate API key: %w", err)
	}
	if key == nil {
		return nil, nil, fmt.Errorf("invalid API key")
	}

	// Store-integrity check, not a timing defense (issue #313). The store
	// selected this row by `WHERE key_hash = $1` on keyHash, so the two are
	// equal unless it returned a row for a different key; refuse it if it ever
	// does. The equality timing of that lookup is harmless: the value compared
	// is the SHA-256 of a 256-bit random key, which an attacker can neither
	// guess nor steer byte by byte.
	if subtle.ConstantTimeCompare([]byte(key.KeyHash), []byte(keyHash)) != 1 {
		return nil, nil, fmt.Errorf("invalid API key")
	}

	err = validateAPIKeyStatus(key)
	if err != nil {
		return nil, nil, err
	}

	user, err := s.loadActiveUser(ctx, key.UserID)
	if err != nil {
		return nil, nil, err
	}
	if key.PasswordVersion != user.PasswordVersion {
		return nil, nil, ErrAPIKeyPasswordRotated
	}

	return key, user, nil
}

// computeEffectivePermissionsFromAuthCtx returns the subset of key permissions
// that the owner's authCtx also grants at the action/resource level, keeping
// the key's own constraint limits. If the key has no specific permissions it
// authorizes nothing: an unscoped key authenticates the owner but grants no
// permissions (deny-by-default, issue #61), rather than inheriting the
// owner's full permission set. That inheritance was a privilege-escalation
// trap -- a long-lived unscoped key silently became admin-capable the moment
// its owner joined the Administrators group. The result carries the key's
// constraints, not the owner's; callers that need both sources must check
// ownerAuthCtx.Permissions independently.
func computeEffectivePermissionsFromAuthCtx(key *UserAPIKey, authCtx *AuthContext) []Permission {
	if len(key.Permissions) == 0 {
		return []Permission{}
	}
	effectivePerms := make([]Permission, 0, len(key.Permissions))
	for _, keyPerm := range key.Permissions {
		if authCtx.HasPermission(keyPerm.Action, keyPerm.Resource) {
			effectivePerms = append(effectivePerms, keyPerm)
		}
	}
	return effectivePerms
}

// ComputeEffectivePermissions computes the intersection of API key permissions and user permissions.
// This ensures an API key cannot grant more permissions than the user has.
//
// An unscoped key (no key-specific permissions) grants nothing, regardless of
// the owner's group; see computeEffectivePermissionsFromAuthCtx. A scoped
// admin key's permissions all pass the HasPermission intersection below, so
// the group-derived path still lets a deliberately-admin-scoped key act with
// the owner's {admin, *} authority.
func (s *Service) ComputeEffectivePermissions(ctx context.Context, apiKey *UserAPIKey, user *User) ([]Permission, error) {
	authCtx, err := s.GetAuthContext(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user auth context: %w", err)
	}
	return computeEffectivePermissionsFromAuthCtx(apiKey, authCtx), nil
}
