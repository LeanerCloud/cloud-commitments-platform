package migrations

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bootstrap logs must not carry the admin address in clear (review P2-7).
func TestEnsureAdminUser_LogsRedactEmail(t *testing.T) {
	const email = "root.admin@example.com"
	pool, err := pgxpool.New(context.Background(), "host=127.0.0.1 port=1 dbname=db user=u connect_timeout=1")
	require.NoError(t, err)
	defer pool.Close()

	for _, password := range []string{"", "Sup3r-secret-pw!"} {
		buf := captureLogOutput(t)
		_ = ensureAdminUser(context.Background(), pool, email, password)
		assert.Contains(t, buf.String(), "Ensuring admin user exists")
		assert.NotContains(t, buf.String(), email)
	}
}

// The empty-group_ids warning needs a populated database to fire, so guard it
// at the source: no log call in migrate_admin.go may take a raw email argument.
func TestMigrateAdmin_NoRawEmailInLogCalls(t *testing.T) {
	src, err := os.ReadFile("migrate_admin.go")
	require.NoError(t, err)
	raw := regexp.MustCompile(`,\s*(email|adminEmail)\s*\)`)
	for i, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, "logging.") && raw.MatchString(line) {
			t.Errorf("migrate_admin.go:%d logs a raw email: %s", i+1, strings.TrimSpace(line))
		}
	}
}
