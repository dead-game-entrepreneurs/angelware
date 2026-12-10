package storage

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Runs against a real database when ANGELWARE_TEST_DATABASE_URL is set, e.g.
// postgres://angelware:test@localhost:55499/angelware?sslmode=disable
func TestPostgres(t *testing.T) {
	url := os.Getenv("ANGELWARE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ANGELWARE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := OpenPostgres(ctx, url)
	require.NoError(t, err)
	defer db.Close()
	p := db.ForGame("svr2007").(*Postgres)
	// Schema is idempotent: opening twice must work.
	p2, err := OpenPostgres(ctx, url)
	require.NoError(t, err)
	p2.Close()

	var id uint64 = 0xfd48752c82ac6ca9 // high bit set: stored as negative bigint
	p.pool.Exec(ctx, `DELETE FROM accounts WHERE user_id = $1`, int64(id))
	p.DeleteProfile(ctx, id)

	acct := Account{UserID: id, Name: "pgtest", PasswordTiger: make([]byte, 24)}
	require.NoError(t, p.CreateAccount(ctx, acct))
	require.ErrorIs(t, p.CreateAccount(ctx, acct), ErrExists, "duplicate account")
	got, err := p.Account(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "pgtest", got.Name)
	_, err = p.Account(ctx, 1)
	require.ErrorIs(t, err, ErrNotFound, "missing account")

	_, err = p.Profile(ctx, id, "private")
	require.ErrorIs(t, err, ErrNotFound, "missing profile")
	for _, kind := range []string{"public", "private"} {
		r := Profile{Version: 1, Payload: []byte(kind)}
		require.NoError(t, p.SetProfile(ctx, id, kind, r))
		got, err := p.Profile(ctx, id, kind)
		require.NoError(t, err)
		require.Equal(t, 1, got.Version, "profile: %+v", got)
		require.Equal(t, kind, string(got.Payload), "profile: %+v", got)
	}
	for i := 0; i < 2; i++ {
		require.NoError(t, p.WriteStats(ctx, id, StatsRow{Board: 1, Rating: int64(i), Values: []int32{1, 2}}))
	}
	// Rating-only boards (2-9 etc.) write no extra values.
	require.NoError(t, p.WriteStats(ctx, id, StatsRow{Board: 3, Rating: 1}), "rating-only board")

	// Social: requests, friendship, blocks and the mailbox survive in the database.
	var other uint64 = 0x0123456789abcdef
	p.pool.Exec(ctx, `DELETE FROM friend_requests WHERE from_id = $1 OR to_id = $1`, int64(id))
	p.pool.Exec(ctx, `DELETE FROM friends WHERE user_id = $1 OR friend_id = $1`, int64(id))
	p.pool.Exec(ctx, `DELETE FROM blocks WHERE user_id = $1`, int64(other))
	p.pool.Exec(ctx, `DELETE FROM mailbox WHERE to_id = $1`, int64(other))
	created, err := p.AddFriendRequest(ctx, id, other, []byte("hi"))
	require.NoError(t, err, "first request")
	require.True(t, created, "first request")
	created, err = p.AddFriendRequest(ctx, id, other, nil)
	require.NoError(t, err, "repeated request")
	require.False(t, created, "repeated request stored again")
	reqs, err := p.FriendRequestsTo(ctx, other)
	require.NoError(t, err)
	require.Len(t, reqs, 1, "requests %+v", reqs)
	require.Equal(t, "pgtest", reqs[0].Name, "requests %+v", reqs)
	ok, err := p.RemoveFriendRequest(ctx, id, other)
	require.NoError(t, err, "remove request")
	require.True(t, ok, "remove request")
	require.NoError(t, p.AddFriendship(ctx, id, other))
	fr, err := p.Friends(ctx, other)
	require.NoError(t, err)
	require.Len(t, fr, 1, "friends %+v", fr)
	require.Equal(t, id, fr[0].UserID, "friends %+v", fr)
	ok, err = p.AreFriends(ctx, other, id)
	require.NoError(t, err, "AreFriends")
	require.True(t, ok, "AreFriends")
	p.RemoveFriendship(ctx, other, id)
	fr, _ = p.Friends(ctx, id)
	require.Empty(t, fr, "friendship not removed")
	p.SetBlock(ctx, other, id, 2)
	b, err := p.Blocks(ctx, other)
	require.NoError(t, err)
	require.Len(t, b, 1, "blocks %+v", b)
	require.EqualValues(t, 2, b[0].Level, "blocks %+v", b)
	blocked, _ := p.IsBlocked(ctx, other, id)
	require.True(t, blocked, "block not found")
	mid, err := p.Enqueue(ctx, Message{To: other, Type: 5, From: id, FromName: "pgtest", Small: 7,
		Data: []byte{1}, Data2: []byte{2}})
	require.NoError(t, err)
	inbox, err := p.Inbox(ctx, other, nil, 0, 20)
	require.NoError(t, err)
	require.Len(t, inbox, 1, "inbox %+v", inbox)
	require.Equal(t, mid, inbox[0].ID, "inbox %+v", inbox)
	require.EqualValues(t, 7, inbox[0].Small, "inbox %+v", inbox)
	require.EqualValues(t, 2, inbox[0].Data2[0], "inbox %+v", inbox)
	p.Ack(ctx, id, mid) // wrong recipient: kept
	inbox, _ = p.Inbox(ctx, other, nil, 0, 20)
	require.Len(t, inbox, 1, "ack by another user removed the message")
	p.Ack(ctx, other, mid)
	inbox, _ = p.Inbox(ctx, other, nil, 0, 20)
	require.Empty(t, inbox, "ack did not remove the message")

	// Leaderboard ranking on a board of its own.
	const lb = 9001
	p.pool.Exec(ctx, `DELETE FROM stats WHERE board = $1`, lb)
	for i, rating := range []int64{10, 30, 20, 30} {
		p.WriteStats(ctx, uint64(1000+i), StatsRow{Board: lb, Rating: rating, Values: []int32{int32(i)}})
	}
	top, err := p.StatsFrom(ctx, lb, 1, 10, false)
	require.NoError(t, err)
	require.Len(t, top, 4, "StatsFrom %+v", top)
	require.EqualValues(t, 30, top[0].Rating, "StatsFrom %+v", top)
	require.EqualValues(t, 30, top[1].Rating, "StatsFrom %+v", top)
	require.EqualValues(t, 2, top[1].Rank, "StatsFrom %+v", top)
	require.EqualValues(t, 3, top[2].Rank, "StatsFrom %+v", top)
	require.EqualValues(t, 4, top[3].Rank, "StatsFrom %+v", top)
	rows, err := p.StatsFor(ctx, lb, []uint64{1000, 77}, false)
	require.NoError(t, err)
	require.Len(t, rows, 1, "StatsFor %+v", rows)
	require.EqualValues(t, 4, rows[0].Rank, "StatsFor %+v", rows)
	rows, err = p.StatsAround(ctx, lb, 1000, 2, false)
	require.NoError(t, err)
	require.Len(t, rows, 2, "StatsAround %+v", rows)
	require.EqualValues(t, 1000, rows[1].UserID, "StatsAround %+v", rows)
	rows, err = p.StatsAround(ctx, lb, 77, 2, false)
	require.NoError(t, err)
	require.Empty(t, rows, "StatsAround missing")
	require.NoError(t, p.DeleteStats(ctx, 1000, lb))
	total, _ := p.StatsTotal(ctx, lb)
	require.EqualValues(t, 3, total, "after delete")
	p.pool.Exec(ctx, `DELETE FROM stats WHERE board = $1`, lb)

	// Storage files.
	fid, err := p.CreateFile(ctx, File{Owner: id, Name: "pg", Flag: true, Visible: false, Data: []byte{1, 2, 3}})
	require.NoError(t, err)
	fs, err := p.FilesByOwner(ctx, id, false, 0, 10)
	require.NoError(t, err)
	require.Empty(t, fs, "private file listed to others")
	n := "renamed"
	ok, err = p.UpdateFile(ctx, id, fid, nil, &n, true)
	require.NoError(t, err, "rename")
	require.True(t, ok, "rename")
	ok, _ = p.UpdateFile(ctx, 77, fid, []byte{9}, nil, false)
	require.False(t, ok, "update by another owner")
	ok, err = p.UpdateFile(ctx, id, fid, []byte{4, 5}, nil, false)
	require.NoError(t, err, "update data")
	require.True(t, ok, "update data")
	f, err := p.File(ctx, fid)
	require.NoError(t, err)
	require.Equal(t, "renamed", f.Name, "file %+v", f)
	require.True(t, f.Visible, "file %+v", f)
	require.True(t, f.Flag, "file %+v", f)
	require.Len(t, f.Data, 2, "file %+v", f)
	fs, _ = p.FilesByOwner(ctx, id, false, 0, 10)
	require.Len(t, fs, 1, "public listing %+v", fs)
	require.Nil(t, fs[0].Data, "public listing %+v", fs)
	require.EqualValues(t, 2, fs[0].Size, "public listing %+v", fs)
	p.DeleteFile(ctx, id, fid)
	_, err = p.File(ctx, fid)
	require.ErrorIs(t, err, ErrNotFound, "deleted file")

	// Password change, then deleting the account removes what it owns.
	require.NoError(t, p.SetPassword(ctx, id, []byte("newhash-newhash-newhash!")))
	a, _ := p.Account(ctx, id)
	require.Equal(t, "newhash-newhash-newhash!", string(a.PasswordTiger), "password not changed")
	p.WriteStats(ctx, id, StatsRow{Board: 1, Values: []int32{}})
	p.AddFriendship(ctx, id, other)
	p.CreateFile(ctx, File{Owner: id, Name: "x", Data: []byte{1}})
	require.NoError(t, p.DeleteAccount(ctx, id))
	_, err = p.Account(ctx, id)
	require.ErrorIs(t, err, ErrNotFound, "account after delete")
	var left int
	p.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM stats WHERE user_id = $1) +
		(SELECT count(*) FROM friends WHERE user_id = $1 OR friend_id = $1) +
		(SELECT count(*) FROM storage_files WHERE owner = $1)`, int64(id)).Scan(&left)
	require.Zero(t, left, "rows left after delete")
}
