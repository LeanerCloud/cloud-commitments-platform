package auth

import (
	"context"
	"fmt"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
)

// checkMembershipAccountGrant requires the union of allowed_accounts across
// groupIDs to fit inside actorUserID's own account scope (fail closed).
func (s *Service) checkMembershipAccountGrant(ctx context.Context, actorUserID string, groupIDs []string) error {
	actorAccounts, err := s.grantCeilingAccounts(ctx, actorUserID)
	if err != nil {
		return err
	}
	if IsUnrestrictedAccess(actorAccounts) {
		return nil
	}
	return s.requireGroupsWithinScope(ctx, actorAccounts, groupIDs, "cannot grant %s because your own account scope does not include it")
}

// guardTargetAccountScope runs checkMembershipAccountCeiling for non-self
// UpdateUser calls across group, active-state, and email edits.
func (s *Service) guardTargetAccountScope(ctx context.Context, actorUserID, targetUserID string, prior, reqGroups []string) error {
	if actorUserID == "" || actorUserID == targetUserID {
		return nil
	}
	next := prior
	if len(reqGroups) > 0 {
		next = reqGroups
	}
	return s.checkMembershipAccountCeiling(ctx, actorUserID, prior, next)
}

// guardDeleteAccountScope requires targetGroups to fit inside actorUserID's
// own account scope for non-self DeleteUser calls (fail closed).
func (s *Service) guardDeleteAccountScope(ctx context.Context, actorUserID, targetUserID string, targetGroups []string) error {
	if actorUserID == "" || actorUserID == targetUserID {
		return nil
	}
	actorAccounts, err := s.grantCeilingAccounts(ctx, actorUserID)
	if err != nil {
		return err
	}
	if IsUnrestrictedAccess(actorAccounts) {
		return nil
	}
	return s.requireGroupsWithinScope(ctx, actorAccounts, targetGroups, "cannot delete a user with %s beyond your own account scope")
}

// checkMembershipAccountCeiling bounds non-self membership, active-state, and
// email edits: both the target's prior scope and resulting scope must fit
// inside actorUserID's own account scope, blocking widening by addition or
// removal and edits to out-of-scope users.
func (s *Service) checkMembershipAccountCeiling(ctx context.Context, actorUserID string, prior, next []string) error {
	actorAccounts, err := s.grantCeilingAccounts(ctx, actorUserID)
	if err != nil {
		return err
	}
	if IsUnrestrictedAccess(actorAccounts) {
		return nil
	}
	if len(prior) > 0 {
		if err := s.requireGroupsWithinScope(ctx, actorAccounts, prior, "cannot modify a user with %s beyond your own account scope"); err != nil {
			return err
		}
	}
	return s.requireGroupsWithinScope(ctx, actorAccounts, next, "cannot grant %s because your own account scope does not include it")
}

func (s *Service) requireGroupsWithinScope(ctx context.Context, actorAccounts, groupIDs []string, msgFmt string) error {
	targetAccounts, err := s.accountsForGroups(ctx, groupIDs)
	if err != nil {
		// Keep store/database errors out of the HTTP 403 response body.
		logging.Errorf("group ceiling: resolving target account scope: %v", err)
		return fmt.Errorf("%w: could not resolve the target user's account scope", ErrPermissionCeiling)
	}
	if gap := accountScopeGap(actorAccounts, targetAccounts); gap != "" {
		return fmt.Errorf("%w: "+msgFmt, ErrPermissionCeiling, gap)
	}
	return nil
}
