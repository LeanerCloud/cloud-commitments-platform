//go:build integration

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// account_name is VARCHAR(255): a name one rune over the old 256-rune cap
// must be accepted by the real column, not fail the INSERT with a 500.
func TestRegistration_SubmitAccountNameAtColumnWidth_Postgres(t *testing.T) {
	ctx := context.Background()
	f := newCreateConcurrencyFixture(ctx, t)

	for i, n := range []int{255, 256, 300} {
		body, err := json.Marshal(map[string]string{
			"provider": "aws", "external_id": "12345678901" + string(rune('0'+i)),
			"account_name": strings.Repeat("é", n), "contact_email": "owner@example.com",
		})
		require.NoError(t, err)

		_, err = f.handler.submitRegistration(ctx, &events.LambdaFunctionURLRequest{Body: string(body)})
		require.NoError(t, err, "%d-rune account_name", n)

		var stored int
		require.NoError(t, f.pool.QueryRow(ctx,
			`SELECT char_length(account_name) FROM account_registrations WHERE external_id = $1`,
			"12345678901"+string(rune('0'+i))).Scan(&stored))
		assert.Equal(t, 255, stored)
	}
}
