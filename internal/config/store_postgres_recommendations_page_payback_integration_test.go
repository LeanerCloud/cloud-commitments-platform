//go:build integration
// +build integration

package config

import (
	"context"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/database/postgres/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The SQL aggregate must total AmortizedUpfrontMonthly as the Go summary does.
func TestPostgresStoreDB_PageStoredRecommendations_TotalAmortizedUpfront(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := &PostgresStore{db: testhelpers.RequireMigratedDatabase(ctx, t, getTestMigrationsPath()).DB}

	recs := []RecommendationRecord{
		{ID: "a", Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: 1200},
		{ID: "b", Provider: "aws", Service: "rds", Region: "us-east-1", ResourceType: "db.m5.large", Term: 3, Payment: "partial-upfront", Savings: 100, UpfrontCost: 3600, BreakEvenMonths: new(24.0)},
		{ID: "c", Provider: "aws", Service: "savings-plans-compute", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: 1200},
		{ID: "d", Provider: "azure", Service: "compute", Region: "westeurope", ResourceType: "D2s_v3", Term: 1, Payment: "upfront", Savings: 100, UpfrontCost: 1200},
		{ID: "e", Provider: "gcp", Service: "computeengine", Region: "us-central1", ResourceType: "n2-standard-2", Term: 1, Payment: "monthly", Savings: 100},
		{ID: "f", Provider: "aws", Service: "ec2", Region: "eu-west-1", ResourceType: "t3.micro", Term: 1, Payment: "no-upfront", Savings: 100},
		{ID: "g", Provider: "aws", Service: "ec2", Region: "ap-south-1", ResourceType: "t3.small", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: -12},
	}
	rules := pagePaybackRules(recs)
	require.NoError(t, store.UpsertRecommendations(ctx, time.Now(), recs, nil))

	stored, err := store.ListStoredRecommendations(ctx, RecommendationFilter{})
	require.NoError(t, err)
	var want float64
	var wantUnverified bool
	for i := range stored {
		want += stored[i].AmortizedUpfrontMonthly()
		wantUnverified = wantUnverified || stored[i].HasUnverifiedPayback()
	}

	page, err := store.PageStoredRecommendations(ctx, RecommendationPageQuery{Rules: rules, Limit: 10})
	require.NoError(t, err)
	require.Empty(t, page.Fallback)
	assert.Equal(t, 7, page.TotalCount)
	assert.InDelta(t, 250, want, 1e-9)
	assert.InDelta(t, want, page.TotalAmortizedUpfront, 1e-9)
	assert.Equal(t, wantUnverified, page.HasUnverifiedPayback)
}

// A fractional term is not one the Go decoder reads as an int, so the SQL page
// must hand the request to the Go scan instead of totalling it.
func TestPostgresStoreDB_PageStoredRecommendations_FractionalTermFallsBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := &PostgresStore{db: testhelpers.RequireMigratedDatabase(ctx, t, getTestMigrationsPath()).DB}

	recs := []RecommendationRecord{
		{ID: "a", Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: 1200},
	}
	require.NoError(t, store.UpsertRecommendations(ctx, time.Now(), recs, nil))
	_, err := store.db.Exec(ctx, `UPDATE recommendations SET payload = jsonb_set(payload, '{term}', '1.5')`)
	require.NoError(t, err)

	page, err := store.PageStoredRecommendations(ctx, RecommendationPageQuery{Rules: pagePaybackRules(recs), Limit: 10})
	require.NoError(t, err)
	assert.NotEmpty(t, page.Fallback)
}

func TestPostgresStoreDB_PageStoredRecommendations_ExtremeBreakEvenAndSavingsFallBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := &PostgresStore{db: testhelpers.RequireMigratedDatabase(ctx, t, getTestMigrationsPath()).DB}

	for name, patch := range map[string]string{
		"overflow break_even_months":  `jsonb_set(payload, '{break_even_months}', '1e400')`,
		"underflow break_even_months": `jsonb_set(payload, '{break_even_months}', '1e-400')`,
		"overflow savings":            `jsonb_set(payload, '{savings}', '1e400')`,
	} {
		t.Run(name, func(t *testing.T) {
			recs := []RecommendationRecord{
				{ID: "a-" + name, Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(6.0)},
			}
			require.NoError(t, store.UpsertRecommendations(ctx, time.Now(), recs, nil))
			_, err := store.db.Exec(ctx, `UPDATE recommendations SET payload = `+patch)
			require.NoError(t, err)

			page, err := store.PageStoredRecommendations(ctx, RecommendationPageQuery{Rules: pagePaybackRules(recs), Limit: 10})
			require.NoError(t, err)
			assert.NotEmpty(t, page.Fallback)
		})
	}
}

func pagePaybackRules(recs []RecommendationRecord) []RecommendationOverrideRule {
	rules := make([]RecommendationOverrideRule, 0, len(recs))
	for i := range recs {
		rules = append(rules, RecommendationOverrideRule{Key: AccountConfigKey("", recs[i].Provider, recs[i].Service)})
	}
	return rules
}
