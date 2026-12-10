package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/pgtest"
)

// Every Database must give the same answers; each suite runs on both.
func databases(t *testing.T) map[string]func(*testing.T) storage.Database {
	return map[string]func(*testing.T) storage.Database{
		"memory":   func(*testing.T) storage.Database { return storage.NewMemoryDB() },
		"postgres": func(t *testing.T) storage.Database { return pgtest.Open(t) },
	}
}

func each(t *testing.T, run func(*testing.T, storage.Database)) {
	for name, open := range databases(t) {
		t.Run(name, func(t *testing.T) { run(t, open(t)) })
	}
}

// fresh removes earlier runs' rows for the given account ids.
func fresh(t *testing.T, s storage.Store, ids ...uint64) {
	for _, id := range ids {
		require.NoError(t, s.DeleteAccount(context.Background(), id))
	}
}

func TestAccountsAndSocialAreSharedGameplayIsScoped(t *testing.T) {
	each(t, func(t *testing.T, db storage.Database) {
		ctx := context.Background()
		a, b := db.ForGame("shared-a"), db.ForGame("shared-b")
		fresh(t, a, 7, 8)
		require.NoError(t, a.CreateAccount(ctx, storage.Account{UserID: 7, Name: "same-name", PasswordTiger: []byte{42}}))
		require.NoError(t, a.CreateAccount(ctx, storage.Account{UserID: 8, Name: "friend", PasswordTiger: []byte{}}))
		require.ErrorIs(t, b.CreateAccount(ctx, storage.Account{UserID: 7, Name: "same-name", PasswordTiger: []byte{99}}), storage.ErrExists)

		for i, s := range []storage.Store{a, b} {
			require.NoError(t, s.SetProfile(ctx, 7, "private", storage.Profile{Version: 1, Payload: []byte{byte(i)}}))
			require.NoError(t, s.WriteStats(ctx, 7, storage.StatsRow{Board: 1, Rating: int64(10 + i)}))
			require.NoError(t, s.WriteStats(ctx, 8, storage.StatsRow{Board: 1, Rating: 5}))
		}
		require.NoError(t, a.AddFriendship(ctx, 7, 8))
		created, err := a.AddFriendRequest(ctx, 8, 7, nil)
		require.NoError(t, err)
		require.True(t, created)
		created, err = b.AddFriendRequest(ctx, 8, 7, nil)
		require.NoError(t, err)
		assert.False(t, created, "a request made in one title is pending in every title")
		require.NoError(t, b.SetBlock(ctx, 7, 8, 2))

		for i, s := range []storage.Store{a, b} {
			account, err := s.Account(ctx, 7)
			require.NoError(t, err)
			assert.Equal(t, []byte{42}, account.PasswordTiger)
			profile, err := s.Profile(ctx, 7, "private")
			require.NoError(t, err)
			assert.Equal(t, []byte{byte(i)}, profile.Payload, "profiles stay in their title")
			friends, err := s.Friends(ctx, 7)
			require.NoError(t, err)
			require.Len(t, friends, 1)
			assert.Equal(t, "friend", friends[0].Name)
			requests, err := s.FriendRequestsTo(ctx, 7)
			require.NoError(t, err)
			require.Len(t, requests, 1)
			blocks, err := s.Blocks(ctx, 7)
			require.NoError(t, err)
			require.Len(t, blocks, 1)
			assert.EqualValues(t, 2, blocks[0].Level)
			rows, err := s.StatsFor(ctx, 1, []uint64{7}, false)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			assert.EqualValues(t, 10+i, rows[0].Rating, "stats stay in their title")
		}

		fid, err := a.CreateFile(ctx, storage.File{Owner: 7, Name: "ghost", Visible: true, Data: []byte{1}})
		require.NoError(t, err)
		_, err = b.File(ctx, fid)
		require.ErrorIs(t, err, storage.ErrNotFound, "files stay in their title")

		require.NoError(t, b.RemoveFriendship(ctx, 7, 8))
		friends, err := a.Friends(ctx, 7)
		require.NoError(t, err)
		assert.Empty(t, friends, "removing a friend in one title removes them everywhere")

		require.NoError(t, a.DeleteProfile(ctx, 7))
		_, err = b.Profile(ctx, 7, "private")
		require.NoError(t, err, "profile deletion stays in its title")
		require.NoError(t, a.SetPassword(ctx, 7, []byte{99}))
		got, err := b.Account(ctx, 7)
		require.NoError(t, err)
		assert.Equal(t, []byte{99}, got.PasswordTiger)

		// Authenticated account deletion removes the global identity.
		require.NoError(t, a.DeleteAccount(ctx, 7))
		for _, s := range []storage.Store{a, b} {
			_, err := s.Account(ctx, 7)
			require.ErrorIs(t, err, storage.ErrNotFound)
			_, err = s.Profile(ctx, 7, "private")
			require.ErrorIs(t, err, storage.ErrNotFound)
		}
		fresh(t, a, 8)
	})
}

func TestLoginIDsSignInToOneAccount(t *testing.T) {
	each(t, func(t *testing.T, db storage.Database) {
		ctx := context.Background()
		s := db.ForGame("logins")
		fresh(t, s, 21, 23)
		require.NoError(t, s.CreateAccount(ctx, storage.Account{UserID: 21, Name: "Mixed", PasswordTiger: []byte{1}, Logins: []uint64{22}}))
		for _, id := range []uint64{21, 22} {
			a, err := s.Account(ctx, id)
			require.NoError(t, err)
			assert.EqualValues(t, 21, a.UserID, "login %d", id)
			assert.Equal(t, "Mixed", a.Name)
		}
		// A new account may not take an id that already signs in elsewhere.
		require.ErrorIs(t, s.CreateAccount(ctx, storage.Account{UserID: 22, Name: "mixed", PasswordTiger: []byte{2}}), storage.ErrExists)
		require.ErrorIs(t, s.CreateAccount(ctx, storage.Account{UserID: 23, Name: "other", PasswordTiger: []byte{2}, Logins: []uint64{21}}), storage.ErrExists)
		_, err := s.Account(ctx, 23)
		require.ErrorIs(t, err, storage.ErrNotFound, "a refused signup leaves nothing behind")
		require.NoError(t, s.DeleteAccount(ctx, 21))
		_, err = s.Account(ctx, 22)
		require.ErrorIs(t, err, storage.ErrNotFound, "deleting an account frees its login ids")
	})
}

func TestMailboxScopes(t *testing.T) {
	each(t, func(t *testing.T, db storage.Database) {
		ctx := context.Background()
		a, b := db.ForGame("mail-a"), db.ForGame("mail-b")
		fresh(t, a, 71, 72, 73)
		for _, s := range []storage.Store{a, b} {
			for _, m := range []storage.Message{
				{To: 71, From: 72, Type: 5},
				{To: 72, From: 71, Type: 5},
			} {
				_, err := s.Enqueue(ctx, m)
				require.NoError(t, err)
			}
		}
		for _, m := range []storage.Message{
			{To: 71, From: 72, Type: 1, Shared: true},
			{To: 71, From: 72, Type: 1, Shared: true},
			{To: 71, From: 73, Type: 1, Shared: true},
			{To: 71, From: 73, Type: 8, Shared: true},
		} {
			_, err := a.Enqueue(ctx, m)
			require.NoError(t, err)
		}
		types := func(msgs []storage.Message) (out []uint32) {
			for _, m := range msgs {
				out = append(out, m.Type)
			}
			return out
		}
		inbox, err := b.Inbox(ctx, 71, []uint32{1, 8}, 0, 100)
		require.NoError(t, err)
		assert.Equal(t, []uint32{5, 1, 1, 1, 8}, types(inbox), "the other title sees its invite and every shared notification")
		inbox, err = b.Inbox(ctx, 71, []uint32{1}, 0, 100)
		require.NoError(t, err)
		assert.Equal(t, []uint32{5, 1, 1, 1}, types(inbox), "only shared types the title can show")

		require.NoError(t, b.ClearMessages(ctx, 71, 72, 1))
		require.NoError(t, b.ClearMessages(ctx, 71, 72, 1)) // idempotent
		require.NoError(t, b.ClearMessages(ctx, 71, 72, 5))
		inbox, err = a.Inbox(ctx, 71, []uint32{1, 8}, 0, 100)
		require.NoError(t, err)
		require.Equal(t, []uint32{5, 1, 8}, types(inbox), "clearing reaches shared notifications, not other titles' invites")
		assert.EqualValues(t, 73, inbox[1].From)
		assert.True(t, inbox[1].Shared)
		assert.False(t, inbox[0].Shared)

		require.NoError(t, b.Ack(ctx, 71, inbox[0].ID))
		require.NoError(t, b.Ack(ctx, 71, inbox[2].ID))
		inbox, err = a.Inbox(ctx, 71, []uint32{1, 8}, 0, 100)
		require.NoError(t, err)
		assert.Equal(t, []uint32{5, 1}, types(inbox), "acks reach shared messages only")
		inbox, err = a.Inbox(ctx, 72, nil, 0, 100)
		require.NoError(t, err)
		assert.Len(t, inbox, 1, "recipients stay apart")
	})
}

func TestBefriendUnlessBlocked(t *testing.T) {
	each(t, func(t *testing.T, db storage.Database) {
		ctx := context.Background()
		s := db.ForGame("befriend")
		fresh(t, s, 31, 32, 33)
		require.NoError(t, s.SetBlock(ctx, 32, 31, 1))
		for _, pair := range [][2]uint64{{31, 32}, {32, 31}} {
			made, err := s.BefriendUnlessBlocked(ctx, pair[0], pair[1])
			require.NoError(t, err)
			assert.False(t, made, "a block either way prevents the friendship (%v)", pair)
		}
		made, err := s.BefriendUnlessBlocked(ctx, 31, 33)
		require.NoError(t, err)
		require.True(t, made)
		friends, err := s.Friends(ctx, 33)
		require.NoError(t, err)
		require.Len(t, friends, 1)
		ok, err := s.AreFriends(ctx, 31, 32)
		require.NoError(t, err)
		assert.False(t, ok)
	})
}
