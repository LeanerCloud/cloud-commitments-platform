package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAccountScope_Intersect(t *testing.T) {
	t.Parallel()

	t.Run("unrestricted with unrestricted stays unrestricted", func(t *testing.T) {
		got := UnrestrictedScope().Intersect(UnrestrictedScope())
		assert.True(t, got.AllowsAll())
	})

	t.Run("unrestricted with restricted narrows to restricted", func(t *testing.T) {
		got := UnrestrictedScope().Intersect(ScopeForAccounts([]string{"acct-a"}))
		assert.False(t, got.AllowsAll())
		assert.True(t, got.Allows("acct-a", ""))
		assert.False(t, got.Allows("acct-b", ""))
	})

	t.Run("restricted with unrestricted keeps restricted", func(t *testing.T) {
		got := ScopeForAccounts([]string{"acct-a", "acct-b"}).Intersect(UnrestrictedScope())
		assert.False(t, got.AllowsAll())
		assert.True(t, got.Allows("acct-a", ""))
		assert.True(t, got.Allows("acct-b", ""))
		assert.False(t, got.Allows("acct-c", ""))
	})

	t.Run("overlapping restricted scopes keep intersection", func(t *testing.T) {
		got := ScopeForAccounts([]string{"acct-a", "acct-b", "acct-b"}).Intersect(ScopeForAccounts([]string{"acct-b", "acct-c"}))
		assert.False(t, got.AllowsAll())
		assert.Equal(t, []string{"acct-b"}, got.Accounts)
		assert.True(t, got.Allows("acct-b", ""))
		assert.False(t, got.Allows("acct-a", ""))
		assert.False(t, got.Allows("acct-c", ""))
	})

	t.Run("disjoint restricted scopes deny all and never become unrestricted", func(t *testing.T) {
		got := ScopeForAccounts([]string{"acct-a"}).Intersect(ScopeForAccounts([]string{"acct-b"}))
		assert.False(t, got.AllowsAll())
		assert.Empty(t, got.Accounts)
		assert.False(t, got.Allows("acct-a", ""))
		assert.False(t, got.Allows("acct-b", ""))
	})

	t.Run("empty zero scope intersected with unrestricted stays denied", func(t *testing.T) {
		assert.False(t, AccountScope{}.Intersect(UnrestrictedScope()).AllowsAll())
		assert.False(t, UnrestrictedScope().Intersect(AccountScope{}).AllowsAll())
	})
}

func TestAccountScopeForPermissions(t *testing.T) {
	t.Parallel()

	t.Run("empty permissions deny all", func(t *testing.T) {
		got := AccountScopeForPermissions(nil, []string{ActionView}, ResourcePlans)
		assert.False(t, got.AllowsAll())
		assert.False(t, got.Allows("acct-a", ""))
	})

	t.Run("narrows to matching action and resource without cross-resource widening", func(t *testing.T) {
		perms := []APIPermission{
			{Action: ActionView, Resource: ResourcePlans, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-a"}}},
			{Action: ActionView, Resource: ResourcePurchases, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-b"}}},
			{Action: ActionView, Resource: ResourceConfig},
		}

		planScope := AccountScopeForPermissions(perms, []string{ActionView}, ResourcePlans)
		assert.False(t, planScope.AllowsAll())
		assert.True(t, planScope.Allows("acct-a", ""))
		assert.False(t, planScope.Allows("acct-b", ""))

		purchaseScope := AccountScopeForPermissions(perms, []string{ActionView}, ResourcePurchases)
		assert.False(t, purchaseScope.AllowsAll())
		assert.False(t, purchaseScope.Allows("acct-a", ""))
		assert.True(t, purchaseScope.Allows("acct-b", ""))

		deleteScope := AccountScopeForPermissions(perms, []string{ActionDelete}, ResourcePlans)
		assert.False(t, deleteScope.AllowsAll())
		assert.False(t, deleteScope.Allows("acct-a", ""))
	})

	t.Run("unconstrained admin wildcard does not widen carved-out money verb", func(t *testing.T) {
		perms := []APIPermission{
			{Action: ActionAdmin, Resource: ResourceAll},
			{Action: ActionExecute, Resource: ResourcePurchases, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-a"}}},
		}

		execScope := AccountScopeForPermissions(perms, []string{ActionExecute}, ResourcePurchases)
		assert.False(t, execScope.AllowsAll())
		assert.True(t, execScope.Allows("acct-a", ""))
		assert.False(t, execScope.Allows("acct-b", ""))
	})

	t.Run("constrained admin wildcard applies its account limit on non-carved-out routes", func(t *testing.T) {
		perms := []APIPermission{
			{Action: ActionAdmin, Resource: ResourceAll, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-a"}}},
		}
		got := AccountScopeForPermissions(perms, []string{ActionView}, ResourcePlans)
		assert.False(t, got.AllowsAll())
		assert.True(t, got.Allows("acct-a", ""))
		assert.False(t, got.Allows("acct-b", ""))
	})

	t.Run("literal star and blank account constraint stay restricted", func(t *testing.T) {
		starPerm := []APIPermission{{Action: ActionView, Resource: ResourcePlans, Constraints: &APIPermissionConstraint{Accounts: []string{"*"}}}}
		starScope := AccountScopeForPermissions(starPerm, []string{ActionView}, ResourcePlans)
		assert.False(t, starScope.AllowsAll())
		assert.False(t, starScope.Allows("acct-a", ""))

		blankPerm := []APIPermission{{Action: ActionView, Resource: ResourcePlans, Constraints: &APIPermissionConstraint{Accounts: []string{""}}}}
		blankScope := AccountScopeForPermissions(blankPerm, []string{ActionView}, ResourcePlans)
		assert.False(t, blankScope.AllowsAll())
		assert.False(t, blankScope.Allows("acct-a", ""))
	})

	t.Run("matching unconstrained permission imposes no key account limit", func(t *testing.T) {
		perms := []APIPermission{
			{Action: ActionView, Resource: ResourcePlans, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-a"}}},
			{Action: ActionView, Resource: ResourcePlans},
		}
		got := AccountScopeForPermissions(perms, []string{ActionView}, ResourcePlans)
		assert.True(t, got.AllowsAll())
	})

	t.Run("empty action or resource fails closed even with unconstrained sibling", func(t *testing.T) {
		perms := []APIPermission{
			{Action: ActionView, Resource: ResourcePlans, Constraints: &APIPermissionConstraint{Accounts: []string{"acct-a"}}},
			{Action: ActionView, Resource: ResourceConfig},
			{Action: ActionAdmin, Resource: ResourceAll},
		}
		for _, tc := range []struct {
			name     string
			resource string
			actions  []string
		}{
			{"nil actions", ResourcePlans, nil},
			{"empty actions slice", ResourcePlans, []string{}},
			{"blank action entry", ResourcePlans, []string{""}},
			{"empty resource", "", []string{ActionView}},
			{"both empty", "", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := AccountScopeForPermissions(perms, tc.actions, tc.resource)
				assert.False(t, got.AllowsAll())
				assert.False(t, got.Allows("acct-a", ""))
			})
		}
	})
}
