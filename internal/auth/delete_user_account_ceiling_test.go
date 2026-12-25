package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestMembershipAccountCeiling_DeleteUser(t *testing.T) {
	cases := []struct {
		name         string
		actorScope   []string
		targetGroups []string
		wantErr      bool
		wantLastAdm  bool
	}{
		{"scoped admin deleting Administrators user", []string{"acct-A"}, []string{DefaultAdminGroupID}, true, false},
		{"scoped admin deleting tenant B user", []string{"acct-A"}, []string{acctScopeGroupB}, true, false},
		{"scoped admin deleting multi-tenant A+B user", []string{"acct-A"}, []string{acctScopeGroupA, acctScopeGroupB}, true, false},
		{"scoped admin deleting empty-group user", []string{"acct-A"}, nil, true, false},
		{"scoped admin deleting unrestricted nil-accounts group user", []string{"acct-A"}, []string{acctScopeGroupEmpty}, true, false},
		{"scoped admin deleting dangling-group user", []string{"acct-A"}, []string{"99999999-9999-4999-8999-999999999999"}, true, false},
		{"scoped admin deleting empty-unrestricted plus dangling user", []string{"acct-A"}, []string{acctScopeGroupEmpty, "99999999-9999-4999-8999-999999999999"}, true, false},
		{"scoped admin deleting same-scope user", []string{"acct-A"}, []string{acctScopeGroupA}, false, false},
		{"unrestricted admin deleting tenant B user", []string{"*"}, []string{acctScopeGroupB}, false, false},
		{"unrestricted admin deleting sole admin gets ErrLastAdmin", []string{"*"}, []string{DefaultAdminGroupID}, true, true},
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
			ms.On("GetGroup", ctx, "99999999-9999-4999-8999-999999999999").Return(nil, nil).Maybe()
			ms.On("GetUserByID", ctx, ceilingTargetID).
				Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: tc.targetGroups}, nil)
			if tc.wantLastAdm {
				ms.On("CountGroupMembers", ctx, DefaultAdminGroupID).Return(1, nil)
			}
			if !tc.wantErr {
				ms.On("DeleteUserSessions", ctx, ceilingTargetID).Return(nil)
				ms.On("DeleteUser", ctx, ceilingTargetID).Return(nil)
			}

			err := svc.DeleteUser(ctx, ceilingActorID, ceilingTargetID)
			if tc.wantLastAdm {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrLastAdmin)
				ms.AssertNotCalled(t, "DeleteUserSessions", mock.Anything, mock.Anything)
				ms.AssertNotCalled(t, "DeleteUser", mock.Anything, mock.Anything)
				return
			}
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrPermissionCeiling)
				assert.NotErrorIs(t, err, ErrLastAdmin)
				ms.AssertNotCalled(t, "CountGroupMembers", mock.Anything, mock.Anything)
				ms.AssertNotCalled(t, "DeleteUserSessions", mock.Anything, mock.Anything)
				ms.AssertNotCalled(t, "DeleteUser", mock.Anything, mock.Anything)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestMembershipAccountCeiling_DeleteUser_FailClosed(t *testing.T) {
	ctx := context.Background()

	t.Run("target group store error fails closed without leaking error", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		stubMembershipActor(ctx, ms, []string{"acct-A"})
		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: []string{acctScopeGroupA}}, nil)
		ms.On("GetGroup", ctx, acctScopeGroupA).Return(nil, errors.New("db down"))

		err := svc.DeleteUser(ctx, ceilingActorID, ceilingTargetID)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPermissionCeiling)
		assert.NotContains(t, err.Error(), "db down")
		ms.AssertNotCalled(t, "DeleteUserSessions", mock.Anything, mock.Anything)
		ms.AssertNotCalled(t, "DeleteUser", mock.Anything, mock.Anything)
	})

	t.Run("actor scope resolution failure fails closed", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: []string{acctScopeGroupA}}, nil)
		ms.On("GetUserByID", ctx, ceilingActorID).Return(nil, errors.New("actor lookup failed"))

		err := svc.DeleteUser(ctx, ceilingActorID, ceilingTargetID)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPermissionCeiling)
		assert.NotContains(t, err.Error(), "actor lookup failed")
		ms.AssertNotCalled(t, "DeleteUserSessions", mock.Anything, mock.Anything)
		ms.AssertNotCalled(t, "DeleteUser", mock.Anything, mock.Anything)
	})

	t.Run("admin API key actor can delete tenant B user", func(t *testing.T) {
		ms := new(MockStore)
		t.Cleanup(func() { ms.AssertExpectations(t) })
		svc := newCeilingService(t, ms)

		ms.On("GetUserByID", ctx, ceilingTargetID).
			Return(&User{ID: ceilingTargetID, Active: true, GroupIDs: []string{acctScopeGroupB}}, nil)
		ms.On("DeleteUserSessions", ctx, ceilingTargetID).Return(nil)
		ms.On("DeleteUser", ctx, ceilingTargetID).Return(nil)

		require.NoError(t, svc.DeleteUser(ctx, AdminAPIKeyActorID, ceilingTargetID))
	})
}
