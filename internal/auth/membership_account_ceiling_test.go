package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	acctScopeGroupA     = "44444444-4444-4444-8444-444444444444"
	acctScopeGroupB     = "55555555-5555-4555-8555-555555555555"
	acctScopeGroupEmpty = "66666666-6666-4666-8666-666666666666"
)

func stubMembershipActor(ctx context.Context, ms *MockStore, allowed []string) {
	ms.On("GetUserByID", ctx, ceilingActorID).
		Return(&User{ID: ceilingActorID, Active: true, GroupIDs: []string{ceilingActorGroupID}}, nil).Maybe()
	ms.On("GetGroup", ctx, ceilingActorGroupID).
		Return(&Group{ID: ceilingActorGroupID, Name: "Scoped Admin", Permissions: adminOnly, AllowedAccounts: allowed}, nil).Maybe()
}

func stubMembershipGroup(ctx context.Context, ms *MockStore, id, name string, perms []Permission, allowed []string) {
	ms.On("GetGroup", ctx, id).
		Return(&Group{ID: id, Name: name, Permissions: perms, AllowedAccounts: allowed}, nil).Maybe()
}

func TestMembershipAccountCeiling_CreateUser(t *testing.T) {
	cases := []struct {
		name         string
		actorID      string
		actorScope   []string
		targetGroups []string
		wantErr      bool
	}{
		{"scoped admin into Administrators", ceilingActorID, []string{"acct-A"}, []string{DefaultAdminGroupID}, true},
		{"scoped admin into empty-accounts group", ceilingActorID, []string{"acct-A"}, []string{acctScopeGroupEmpty}, true},
		{"scoped admin into other tenant group", ceilingActorID, []string{"acct-A"}, []string{acctScopeGroupB}, true},
		{"scoped admin into same-scope group", ceilingActorID, []string{"acct-A"}, []string{acctScopeGroupA}, false},
		{"unrestricted admin into Administrators", ceilingActorID, []string{"*"}, []string{DefaultAdminGroupID}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ms := new(MockStore)
			t.Cleanup(func() { ms.AssertExpectations(t) })
			svc := newCeilingService(t, ms)

			stubMembershipActor(ctx, ms, tc.actorScope)
			stubMembershipGroup(ctx, ms, DefaultAdminGroupID, "Administrators", adminOnly, []string{"*"})
			stubMembershipGroup(ctx, ms, acctScopeGroupA, "Team A", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-A"})
			stubMembershipGroup(ctx, ms, acctScopeGroupB, "Team B", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-B"})
			stubMembershipGroup(ctx, ms, acctScopeGroupEmpty, "Unrestricted View", []Permission{{Action: ActionView, Resource: ResourceAll}}, nil)
			ms.On("GetUserByEmail", ctx, "puppet@example.com").Return(nil, nil)
			if !tc.wantErr {
				ms.On("CreateUser", ctx, mock.AnythingOfType("*auth.User")).Return(nil)
			}

			_, err := svc.CreateUser(ctx, tc.actorID, CreateUserRequest{
				Email:    "puppet@example.com",
				Password: "Sup3rSecretP@ssw0rd!",
				GroupIDs: tc.targetGroups,
			})
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrPermissionCeiling)
				ms.AssertNotCalled(t, "CreateUser", mock.Anything, mock.Anything)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMembershipAccountCeiling_UpdateUserGroups(t *testing.T) {
	cases := []struct {
		name    string
		prior   []string
		next    []string
		wantErr bool
	}{
		{"add Administrators wildcard group", []string{acctScopeGroupA}, []string{acctScopeGroupA, DefaultAdminGroupID}, true},
		{"add other tenant group", []string{acctScopeGroupA}, []string{acctScopeGroupA, acctScopeGroupB}, true},
		{"remove restricting group widening to empty union", []string{acctScopeGroupEmpty, acctScopeGroupA}, []string{acctScopeGroupEmpty}, true},
		{"edit out-of-scope global admin", []string{DefaultAdminGroupID}, []string{acctScopeGroupA}, true},
		{"edit out-of-scope tenant B user", []string{acctScopeGroupB}, []string{acctScopeGroupA}, true},
		{"clear groups on out-of-scope user returns 403 before 400", []string{acctScopeGroupB}, []string{}, true},
		{"same-scope replacement", []string{acctScopeGroupA}, []string{ceilingActorGroupID}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ms := new(MockStore)
			t.Cleanup(func() { ms.AssertExpectations(t) })
			svc := newCeilingService(t, ms)

			stubMembershipActor(ctx, ms, []string{"acct-A"})
			stubMembershipGroup(ctx, ms, DefaultAdminGroupID, "Administrators", adminOnly, []string{"*"})
			stubMembershipGroup(ctx, ms, acctScopeGroupA, "Team A", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-A"})
			stubMembershipGroup(ctx, ms, acctScopeGroupB, "Team B", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-B"})
			stubMembershipGroup(ctx, ms, acctScopeGroupEmpty, "Unrestricted View", []Permission{{Action: ActionView, Resource: ResourceAll}}, nil)
			ms.On("GetUserByID", ctx, ceilingTargetID).
				Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: tc.prior}, nil)
			ms.On("CountGroupMembers", ctx, DefaultAdminGroupID).Return(2, nil).Maybe()
			if !tc.wantErr {
				ms.On("UpdateUserAdminFields", ctx, mock.AnythingOfType("*auth.User"), "", tc.prior, true).Return(nil)
			}

			_, err := svc.UpdateUser(ctx, ceilingActorID, ceilingTargetID, UpdateUserRequest{GroupIDs: tc.next})
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrPermissionCeiling)
				ms.AssertNotCalled(t, "UpdateUserAdminFields", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMembershipAccountCeiling_UpdateUserActive(t *testing.T) {
	activeTrue, activeFalse := true, false
	cases := []struct {
		name        string
		priorActive bool
		reqActive   *bool
		groups      []string
		wantErr     bool
	}{
		{"reactivate global admin", false, &activeTrue, []string{DefaultAdminGroupID}, true},
		{"deactivate tenant B user", true, &activeFalse, []string{acctScopeGroupB}, true},
		{"reactivate empty-group user", false, &activeTrue, nil, true},
		{"deactivate same-scope user", true, &activeFalse, []string{acctScopeGroupA}, false},
		{"reactivate same-scope user", false, &activeTrue, []string{acctScopeGroupA}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ms := new(MockStore)
			t.Cleanup(func() { ms.AssertExpectations(t) })
			svc := newCeilingService(t, ms)

			stubMembershipActor(ctx, ms, []string{"acct-A"})
			stubMembershipGroup(ctx, ms, DefaultAdminGroupID, "Administrators", adminOnly, []string{"*"})
			stubMembershipGroup(ctx, ms, acctScopeGroupA, "Team A", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-A"})
			stubMembershipGroup(ctx, ms, acctScopeGroupB, "Team B", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-B"})
			ms.On("GetUserByID", ctx, ceilingTargetID).
				Return(&User{ID: ceilingTargetID, Active: tc.priorActive, GroupIDs: tc.groups}, nil)
			if !tc.wantErr {
				ms.On("UpdateUserAdminFields", ctx, mock.AnythingOfType("*auth.User"), "", tc.groups, tc.priorActive).Return(nil)
				ms.On("DeleteUserSessions", ctx, ceilingTargetID).Return(nil).Maybe()
			}

			_, err := svc.UpdateUser(ctx, ceilingActorID, ceilingTargetID, UpdateUserRequest{Active: tc.reqActive})
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrPermissionCeiling)
				ms.AssertNotCalled(t, "UpdateUserAdminFields", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMembershipAccountCeiling_FailClosedAndAPIKey(t *testing.T) {
	ctx := context.Background()
	t.Run("target group store error fails closed without leaking error", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipActor(ctx, ms, []string{"acct-A"})
		ms.On("GetGroup", ctx, acctScopeGroupA).Return(nil, errors.New("db down"))
		err := svc.checkMembershipAccountGrant(ctx, ceilingActorID, []string{acctScopeGroupA})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPermissionCeiling)
		assert.NotContains(t, err.Error(), "db down")
	})

	t.Run("email-only edit on out-of-scope user is refused", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipActor(ctx, ms, []string{"acct-A"})
		stubMembershipGroup(ctx, ms, DefaultAdminGroupID, "Administrators", adminOnly, []string{"*"})
		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Email: "admin@example.com", Active: true, GroupIDs: []string{DefaultAdminGroupID}}, nil)
		newEmail := "attacker@example.com"
		_, err := svc.UpdateUser(ctx, ceilingActorID, ceilingTargetID, UpdateUserRequest{Email: &newEmail})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPermissionCeiling)
		ms.AssertNotCalled(t, "UpdateUserAdminFields", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("idempotent active false on out-of-scope invited user is refused", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipActor(ctx, ms, []string{"acct-A"})
		stubMembershipGroup(ctx, ms, acctScopeGroupB, "Team B", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-B"})
		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Active: false, GroupIDs: []string{acctScopeGroupB}}, nil)
		activeFalse := false
		_, err := svc.UpdateUser(ctx, ceilingActorID, ceilingTargetID, UpdateUserRequest{Active: &activeFalse})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPermissionCeiling)
		ms.AssertNotCalled(t, "UpdateUserAdminFields", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("clear groups on in-scope user returns ErrNoGroups", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipActor(ctx, ms, []string{"acct-A"})
		stubMembershipGroup(ctx, ms, acctScopeGroupA, "Team A", []Permission{{Action: ActionView, Resource: ResourceAll}}, []string{"acct-A"})
		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: []string{acctScopeGroupA}}, nil)
		_, err := svc.UpdateUser(ctx, ceilingActorID, ceilingTargetID, UpdateUserRequest{GroupIDs: []string{}})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrNoGroups)
	})

	t.Run("admin API key bypasses account restriction", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipGroup(ctx, ms, DefaultAdminGroupID, "Administrators", adminOnly, []string{"*"})
		ms.On("GetUserByEmail", ctx, "puppet@example.com").Return(nil, nil)
		ms.On("CreateUser", ctx, mock.AnythingOfType("*auth.User")).Return(nil)
		_, err := svc.CreateUser(ctx, AdminAPIKeyActorID, CreateUserRequest{
			Email:    "puppet@example.com",
			Password: "Sup3rSecretP@ssw0rd!",
			GroupIDs: []string{DefaultAdminGroupID},
		})
		require.NoError(t, err)
	})
}
