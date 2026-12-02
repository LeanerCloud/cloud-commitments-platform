package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

func requireAutoCapRefused(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	ce, ok := IsClientError(err)
	require.True(t, ok, "must be a client error: %v", err)
	assert.Equal(t, 400, ce.code)
	assert.Equal(t, autoPurchaseRequiresCapCode, ce.details["code"])
}

func TestAutoPurchaseRequiresCap_UpdateAndPatch(t *testing.T) {
	t.Parallel()
	admin := apgCaller{perms: apgAdminOnly}
	granted := apgCaller{perms: apgAdminPlus}
	stored := func(enabled, auto bool, capUSD *float64) func() *config.PurchasePlan {
		return func() *config.PurchasePlan {
			p := apgStoredPlan(auto, capUSD)
			p.Enabled = enabled
			return p
		}
	}
	tests := []struct {
		name    string
		method  string
		body    string
		stored  func() *config.PurchasePlan
		caller  apgCaller
		refused bool
		want403 bool
	}{
		{"PATCH auto on, no cap", "patch", `{"auto_purchase":true}`, stored(true, false, nil), granted, true, false},
		{"PATCH auto on, no cap, caller lacks execute:purchases: 400 not 403", "patch", `{"auto_purchase":true}`, stored(true, false, nil), admin, true, false},
		{"PATCH auto on, with cap, caller lacks execute:purchases: 403 stays", "patch", `{"auto_purchase":true}`, stored(true, false, apgCap(100)), admin, false, true},
		{"PUT clears the cap while auto is on", "put", `{"name":"p","enabled":true,"auto_purchase":true,"max_step_commitment":null}`, stored(true, true, apgCap(100)), granted, true, false},
		{"PUT auto on, no cap anywhere", "put", `{"name":"p","enabled":true,"auto_purchase":true}`, stored(true, false, nil), admin, true, false},
		{"PATCH re-enables a disabled legacy auto plan", "patch", `{"enabled":true}`, stored(false, true, nil), granted, true, false},
		{"PUT re-enables a disabled legacy auto plan", "put", `{"name":"p","enabled":true,"auto_purchase":true}`, stored(false, true, nil), granted, true, false},
		{"PATCH disables a legacy live plan", "patch", `{"enabled":false}`, stored(true, true, nil), admin, false, false},
		{"PATCH disarms a legacy live plan", "patch", `{"auto_purchase":false}`, stored(true, true, nil), admin, false, false},
		{"PATCH renames a legacy live plan", "patch", `{"name":"x"}`, stored(true, true, nil), admin, false, false},
		{"PATCH notify days on a legacy live plan", "patch", `{"notification_days_before":5}`, stored(true, true, nil), admin, false, false},
		{"PUT renames a legacy live plan", "put", `{"name":"x","enabled":true,"auto_purchase":true}`, stored(true, true, nil), admin, false, false},
		{"PUT edits the ramp of a legacy live plan", "put", `{"name":"p","enabled":true,"auto_purchase":true,"ramp_schedule":"weekly-25pct"}`, stored(true, true, nil), admin, false, false},
		{"PUT disarms a legacy live plan", "put", `{"name":"p","enabled":true,"auto_purchase":false}`, stored(true, true, nil), admin, false, false},
		{"PUT disables a legacy live plan", "put", `{"name":"p","enabled":false,"auto_purchase":true}`, stored(true, true, nil), admin, false, false},
		{"PUT disabled plan with auto on, no cap, stays disabled", "put", `{"name":"p","enabled":false,"auto_purchase":true}`, stored(false, true, nil), admin, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := new(MockConfigStore)
			store.On("GetPurchasePlan", mock.Anything, apgPlanID).Return(tc.stored(), nil)
			store.On("UpdatePurchasePlan", mock.Anything, mock.Anything).Return(nil).Maybe()
			h, req := tc.caller.handlerAndReq(store, tc.body)
			var err error
			if tc.method == "patch" {
				_, err = h.patchPlan(context.Background(), req, apgPlanID)
			} else {
				_, err = h.updatePlan(context.Background(), req, apgPlanID)
			}
			if tc.refused {
				requireAutoCapRefused(t, err)
				assert.False(t, apgCalled(store, "UpdatePurchasePlan"))
				return
			}
			if tc.want403 {
				apgRefused(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAutoPurchaseRequiresCap_Create(t *testing.T) {
	t.Parallel()
	acct := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	body := func(enabled, auto string) string {
		return `{"name":"n","enabled":` + enabled + `,"auto_purchase":` + auto + `,"provider":"aws","service":"rds","target_accounts":["` + acct + `"]}`
	}
	for _, tc := range []struct {
		name, body string
		caller     apgCaller
		refused    bool
	}{
		{"auto on, no cap", body("true", "true"), apgCaller{perms: apgAdminPlus}, true},
		{"auto on, no cap, no execute:purchases: 400 not 403", body("true", "true"), apgCaller{perms: apgAdminOnly}, true},
		{"manual plan without cap", body("true", "false"), apgCaller{perms: apgAdminOnly}, false},
		{"disabled auto plan without cap", body("false", "true"), apgCaller{perms: apgAdminOnly}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := new(MockConfigStore)
			store.On("CreatePurchasePlanWithAccounts", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
			h, req := tc.caller.handlerAndReq(store, tc.body)
			_, err := h.createPlan(context.Background(), req)
			if tc.refused {
				requireAutoCapRefused(t, err)
				assert.False(t, apgCalled(store, "CreatePurchasePlanWithAccounts"))
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAutoPurchaseRequiresCap_DisabledPlanMayDropCapButNotReenable(t *testing.T) {
	t.Parallel()
	admin := apgCaller{perms: apgAdminOnly}
	disabled := func() *config.PurchasePlan {
		p := apgStoredPlan(true, apgCap(100))
		p.Enabled = false
		return p
	}
	store := new(MockConfigStore)
	store.On("GetPurchasePlan", mock.Anything, apgPlanID).Return(disabled(), nil)
	store.On("UpdatePurchasePlan", mock.Anything, mock.Anything).Return(nil)
	h, req := admin.handlerAndReq(store, `{"name":"p","enabled":false,"auto_purchase":true,"max_step_commitment":null}`)
	_, err := h.updatePlan(context.Background(), req, apgPlanID)
	require.NoError(t, err)

	legacy := func() *config.PurchasePlan {
		p := disabled()
		p.MaxStepCommitment = nil
		return p
	}
	for method, body := range map[string]string{
		"patch": `{"enabled":true}`,
		"put":   `{"name":"p","enabled":true,"auto_purchase":true}`,
	} {
		t.Run("re-enable by "+method, func(t *testing.T) {
			store := new(MockConfigStore)
			store.On("GetPurchasePlan", mock.Anything, apgPlanID).Return(legacy(), nil)
			h, req := admin.handlerAndReq(store, body)
			if method == "patch" {
				_, err = h.patchPlan(context.Background(), req, apgPlanID)
			} else {
				_, err = h.updatePlan(context.Background(), req, apgPlanID)
			}
			requireAutoCapRefused(t, err)
		})
	}
}
