// Package pgtest opens the PostgreSQL store for tests that need a database.
package pgtest

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// URL is the test database, or skips the test when none is configured
// (scripts/test-postgres sets ANGELWARE_TEST_DATABASE_URL).
func URL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("ANGELWARE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ANGELWARE_TEST_DATABASE_URL not set")
	}
	return url
}

// Open migrates and opens the test database, closed when the test ends.
func Open(t *testing.T) *storage.PostgresDB {
	t.Helper()
	db, err := storage.OpenPostgres(context.Background(), URL(t))
	require.NoError(t, err)
	t.Cleanup(db.Close)
	return db
}
