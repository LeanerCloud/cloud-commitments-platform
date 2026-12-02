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
		{ID: "b", Provider: "aws", Service: "rds", Region: "us-east-1", ResourceType: "db.m5.large", Term: 3, Payment: "partial-upfront", Savings: 100, UpfrontCost: 3600},
		{ID: "c", Provider: "aws", Service: "savings-plans-compute", Term: 1, Payment: "all-upfront", Savings: 100, UpfrontCost: 1200},
		{ID: "d", Provider: "azure", Service: "compute", Region: "westeurope", ResourceType: "D2s_v3", Term: 1, Payment: "upfront", Savings: 100, UpfrontCost: 1200},
		{ID: "e", Provider: "gcp", Service: "computeengine", Region: "us-central1", ResourceType: "n2-standard-2", Term: 1, Payment: "monthly", Savings: 100},
		{ID: "f", Provider: "aws", Service: "ec2", Region: "eu-west-1", ResourceType: "t3.micro", Term: 1, Payment: "no-upfront", Savings: 100},
	}
	var want float64
	rules := make([]RecommendationOverrideRule, 0, len(recs))
	for i := range recs {
		want += recs[i].AmortizedUpfrontMonthly()
		rules = append(rules, RecommendationOverrideRule{Key: AccountConfigKey("", recs[i].Provider, recs[i].Service)})
	}
	require.NoError(t, store.UpsertRecommendations(ctx, time.Now(), recs, nil))

	page, err := store.PageStoredRecommendations(ctx, RecommendationPageQuery{Rules: rules, Limit: 10})
	require.NoError(t, err)
	require.Empty(t, page.Fallback)
	assert.Equal(t, 6, page.TotalCount)
	assert.InDelta(t, 300, want, 1e-9)
	assert.InDelta(t, want, page.TotalAmortizedUpfront, 1e-9)
}
