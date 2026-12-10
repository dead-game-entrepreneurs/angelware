package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegacyMigrationPreservesWWE(t *testing.T) {
	url := os.Getenv("ANGELWARE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ANGELWARE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	defer root.Close()
	schema := fmt.Sprintf("legacy_test_%d", time.Now().UnixNano())
	_, err = root.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	sql, err := migrations.ReadFile("migrations/0001_legacy.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(sql))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO accounts (user_id,name,password_tiger) VALUES (42,'legacy',decode('abcd','hex'));
 INSERT INTO profiles (user_id,public_a,public_b,public_data,private) VALUES (42,3,-2,decode('aaff','hex'),ARRAY[1,0,2,3]);
 INSERT INTO stats (user_id,board,flag,rating,vals) VALUES (42,1,0,100,ARRAY[5,6]);
 INSERT INTO friends (user_id,friend_id) VALUES (42,43);
 INSERT INTO storage_files (owner,name,flag,visible,data) VALUES (42,'legacy',true,true,decode('aaff','hex'))`)
	require.NoError(t, err)
	require.NoError(t, migrate(ctx, pool))
	require.NoError(t, migrate(ctx, pool))
	db := &PostgresDB{pool: pool}
	wwe := db.ForGame("svr2007")
	other := db.ForGame("outrun2006")
	account, err := wwe.Account(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, "legacy", account.Name, "account was not preserved")
	require.Equal(t, []byte{0xab, 0xcd}, account.PasswordTiger, "account was not preserved")
	record, err := wwe.Profile(ctx, 42, "public")
	require.NoError(t, err)
	var public struct {
		A, B int32
		Data []byte
	}
	require.NoError(t, json.Unmarshal(record.Payload, &public))
	require.Equal(t, 1, record.Version, "public profile: %+v", public)
	require.EqualValues(t, 3, public.A, "public profile: %+v", public)
	require.EqualValues(t, -2, public.B, "public profile: %+v", public)
	require.Equal(t, []byte{0xaa, 0xff}, public.Data, "public profile: %+v", public)
	record, err = wwe.Profile(ctx, 42, "private")
	require.NoError(t, err)
	var private []int32
	require.NoError(t, json.Unmarshal(record.Payload, &private))
	require.Len(t, private, 4, "private profile changed")
	require.EqualValues(t, 2, private[2], "private profile changed")
	rows, err := wwe.StatsFrom(ctx, 1, 1, 10, false)
	require.NoError(t, err)
	require.Len(t, rows, 1, "stats changed")
	require.EqualValues(t, 100, rows[0].Rating, "stats changed")
	require.Len(t, rows[0].Values, 2, "stats changed")
	friends, err := wwe.Friends(ctx, 42)
	require.NoError(t, err)
	require.Len(t, friends, 1, "friends changed")
	require.EqualValues(t, 43, friends[0].UserID, "friends changed")
	files, err := wwe.FilesByOwner(ctx, 42, true, 0, 10)
	require.NoError(t, err)
	require.Len(t, files, 1, "files changed")
	require.True(t, files[0].Flag, "files changed")
	account, err = other.Account(ctx, 42)
	require.NoError(t, err, "legacy identity unavailable to OutRun")
	require.Equal(t, "legacy", account.Name, "legacy identity unavailable to OutRun")
	_, err = other.Profile(ctx, 42, "private")
	require.Equal(t, ErrNotFound, err, "legacy profile leaked to OutRun")
	total, err := other.StatsTotal(ctx, 1)
	require.NoError(t, err, "legacy stats leaked to OutRun")
	require.Zero(t, total, "legacy stats leaked to OutRun")
}

func TestAccountUnificationRefusesConflictingPasswords(t *testing.T) {
	url := os.Getenv("ANGELWARE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ANGELWARE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	defer root.Close()
	schema := fmt.Sprintf("conflict_test_%d", time.Now().UnixNano())
	_, err = root.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	for _, name := range []string{"0001_legacy.sql", "0002_game_scopes.sql"} {
		sql, err := migrations.ReadFile("migrations/" + name)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `CREATE TABLE angelware_migrations (version integer PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now());
 INSERT INTO angelware_migrations (version) VALUES (1),(2);
 INSERT INTO accounts (game_id,user_id,name,password_tiger) VALUES ('svr2007',42,'same',decode('aa','hex')),('outrun2006',42,'same',decode('bb','hex'))`)
	require.NoError(t, err)
	require.Error(t, migrate(ctx, pool), "conflicting passwords were silently merged")
	var count, version int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM accounts`).Scan(&count))
	require.NoError(t, pool.QueryRow(ctx, `SELECT max(version) FROM angelware_migrations`).Scan(&version))
	require.Equal(t, 2, count, "failed migration was not rolled back")
	require.Equal(t, 2, version, "failed migration was not rolled back")
}

// legacySchema is a disposable schema migrated to version, closed and dropped
// when the test ends.
func legacySchema(t *testing.T, version int) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("ANGELWARE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ANGELWARE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	t.Cleanup(root.Close)
	schema := fmt.Sprintf("schema_test_%d", time.Now().UnixNano())
	_, err = root.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	entries, err := migrations.ReadDir("migrations")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `CREATE TABLE angelware_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`)
	require.NoError(t, err)
	for _, entry := range entries[:version] {
		sql, err := migrations.ReadFile("migrations/" + entry.Name())
		require.NoError(t, err)
		_, err = pool.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	for v := 1; v <= version; v++ {
		_, err = pool.Exec(ctx, `INSERT INTO angelware_migrations (version) VALUES ($1)`, v)
		require.NoError(t, err)
	}
	return pool
}

func rows(t *testing.T, pool *pgxpool.Pool, query string) [][]int64 {
	t.Helper()
	r, err := pool.Query(context.Background(), query)
	require.NoError(t, err)
	defer r.Close()
	var out [][]int64
	for r.Next() {
		values, err := r.Values()
		require.NoError(t, err)
		row := make([]int64, len(values))
		for i, v := range values {
			switch v := v.(type) {
			case int64:
				row[i] = v
			case int32:
				row[i] = int64(v)
			case int16:
				row[i] = int64(v)
			case bool:
				if v {
					row[i] = 1
				}
			}
		}
		out = append(out, row)
	}
	require.NoError(t, r.Err())
	return out
}

// Synthetic players 1-6 with per-title social data as 0003 left it.
func TestSharedSocialMigrationUnionsTitles(t *testing.T) {
	pool := legacySchema(t, 3)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
 INSERT INTO accounts (user_id, name, password_tiger) VALUES
  (1,'one','\x01'), (2,'two','\x02'), (3,'three','\x03'), (4,'four','\x04'), (5,'five','\x05'), (6,'six','\x06'),
  (7,'seven','\x07'), (8,'eight','\x08');
 INSERT INTO friends (game_id, user_id, friend_id, created_at) VALUES
  ('svr2007',1,2,'2026-01-02'), ('svr2007',2,1,'2026-01-02'),
  ('stacked',1,2,'2026-01-01'), ('stacked',2,1,'2026-01-01'),
  ('wsop2008',1,3,'2026-01-03'), ('wsop2008',3,1,'2026-01-03'),
  ('outrun2006',4,5,'2026-01-03');
 INSERT INTO blocks (game_id, user_id, blocked_id, level) VALUES
  ('svr2007',1,6,1), ('stacked',1,6,3), ('wsop2008',4,6,2), ('wsop2008',7,8,1);
 INSERT INTO friend_requests (game_id, from_id, to_id, data, created_at) VALUES
  ('svr2007',5,1,'\x0a','2026-01-02'), ('stacked',5,1,'\x0b','2026-01-01'),
  ('svr2007',4,6,NULL,'2026-01-01'),
  ('svr2007',5,6,NULL,'2026-01-01'), ('wsop2008',6,5,NULL,'2026-01-02'),
  ('stacked',2,3,NULL,'2026-01-01'), ('svr2007',3,2,NULL,'2026-01-01'),
  ('stacked',1,3,NULL,'2026-01-01'),
  ('svr2007',6,1,NULL,'2026-01-01'),
  ('svr2007',7,8,NULL,'2026-01-01'), ('stacked',8,7,NULL,'2026-01-01');
 INSERT INTO mailbox (game_id, to_id, type, from_id, from_name) VALUES
  ('svr2007',2,1,3,'three'), ('stacked',6,1,5,'five'),
  ('wsop2008',2,2,1,'one'), ('wsop2008',2,6,1,'one'), ('svr2007',2,5,1,'one'),
  ('stacked',1,8,2,'two'), ('svr2007',1,1,5,'five'), ('stacked',1,1,5,'five');`)
	require.NoError(t, err)
	require.NoError(t, migrate(ctx, pool))
	require.NoError(t, migrate(ctx, pool), "migrations are idempotent")

	assert.Equal(t, [][]int64{{1, 2}, {1, 3}, {2, 1}, {2, 3}, {3, 1}, {3, 2}, {4, 5}, {5, 4}, {5, 6}, {6, 5}},
		rows(t, pool, `SELECT user_id, friend_id FROM friends ORDER BY 1, 2`),
		"friendships union across titles in both directions; crossed requests (2-3, 5-6) become friendships, but not across a block (7-8)")
	assert.Equal(t, [][]int64{{1, 6, 3}, {4, 6, 2}, {7, 8, 1}}, rows(t, pool, `SELECT user_id, blocked_id, level FROM blocks ORDER BY 1, 2`),
		"a block applies everywhere at its strongest level")
	assert.Equal(t, [][]int64{{4, 6}, {5, 1}, {7, 8}}, rows(t, pool, `SELECT from_id, to_id FROM friend_requests ORDER BY 1, 2`),
		"requests between friends or to a blocker are dropped; duplicates collapse")
	var data []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT data FROM friend_requests WHERE from_id = 5 AND to_id = 1`).Scan(&data))
	assert.Equal(t, []byte{0x0b}, data, "the earliest duplicate request is kept")
	assert.Equal(t, [][]int64{{1, 2, 2, 1}, {0, 2, 6, 1}, {0, 2, 5, 1}, {1, 1, 8, 2}, {1, 1, 1, 5}},
		rows(t, pool, `SELECT game_id IS NULL, to_id, type, from_id FROM mailbox ORDER BY id`),
		"friend notifications become shared, one per pending request; invites keep their title")
	assert.Equal(t, [][]int64{{1, 1, 0}, {2, 2, 0}, {3, 3, 0}, {4, 4, 0}, {5, 5, 0}, {6, 6, 0}, {7, 7, 0}, {8, 8, 0}},
		rows(t, pool, `SELECT l.login_id, l.user_id, a.logins_version FROM account_logins l JOIN accounts a USING (user_id) ORDER BY 1`),
		"every account signs in with its own id; aliases wait for the startup backfill")
}

// Two names can derive the same alias. An account's own id is never given
// away, and among aliases the oldest account wins; nobody is renamed or merged.
func TestLoginBackfillCollisionPolicy(t *testing.T) {
	pool := legacySchema(t, 4)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
 INSERT INTO accounts (user_id, name, password_tiger, created_at) VALUES
  (100,'Bob','\x01','2026-01-02'), (101,'BOB','\x02','2026-01-01'), (102,'bob','\x03','2026-01-03'),
  (200,'Al','\x04','2026-01-02'), (201,'AL','\x05','2026-01-01');
 INSERT INTO account_logins (login_id, user_id) SELECT user_id, user_id FROM accounts;`)
	require.NoError(t, err)
	ids := map[string][]uint64{"Bob": {100, 102}, "BOB": {101, 102}, "bob": {102}, "Al": {200, 202}, "AL": {201, 202}, "new": {300, 301}}
	db := &PostgresDB{pool: pool}
	added, err := db.BackfillLogins(ctx, func(name string) []uint64 { return ids[name] })
	require.NoError(t, err)
	assert.Equal(t, 1, added)
	assert.Equal(t, [][]int64{{100, 100}, {101, 101}, {102, 102}, {200, 200}, {201, 201}, {202, 201}},
		rows(t, pool, `SELECT login_id, user_id FROM account_logins ORDER BY 1`))

	require.NoError(t, db.ForGame("svr2007").CreateAccount(ctx, Account{UserID: 300, Name: "new", PasswordTiger: []byte{6}}))
	added, err = db.BackfillLogins(ctx, func(name string) []uint64 { return ids[name] })
	require.NoError(t, err)
	assert.Zero(t, added, "the backfill runs once per account; new accounts bring their own ids")
	a, err := db.ForGame("wsop2008").Account(ctx, 202)
	require.NoError(t, err)
	assert.Equal(t, "AL", a.Name)
}
