package svr2007_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

var (
	u8  = titletest.U8
	u64 = titletest.U64
)

func TestSuccessfulAuthObservesPublicSeed(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Open)
	observed := make(chan uint32, 1)
	s.Auth[svr2007.TitleID].ObserveLogin = func(_ net.Addr, seed uint32) { observed <- seed }
	c := titletest.Dial(t, s)
	w := bitbuf.NewWriter(false).U32(0x12345678).U32(svr2007.TitleID).Raw(make([]byte, 8))
	_, err := c.Conn.Write(frame.Plain(0x0a, w.Bytes()))
	require.NoError(t, err)
	select {
	case seed := <-observed:
		require.EqualValues(t, 0x12345678, seed, "observed seed %x", seed)
	case <-time.After(time.Second):
		require.FailNow(t, "successful login seed was not observed")
	}
}

func TestSignupAndVerifiedLogin(t *testing.T) {
	s, st := titletest.NewTCP(t, auth.Verify)
	reply := titletest.Dial(t, s).RoundTrip(titletest.Signup("aaaa", "secret"))
	_, code := titletest.Status(t, reply)
	require.EqualValues(t, 1, reply.Type, "signup reply type %d status %d", reply.Type, code)
	require.EqualValues(t, 700, code, "signup reply type %d status %d", reply.Type, code)
	acct, err := st.Account(context.Background(), dwcrypto.UserID([]byte("aaaa")))
	require.NoError(t, err, "stored account %+v", acct)
	require.Equal(t, "aaaa", acct.Name, "stored account %+v", acct)
	require.Equal(t, dwcrypto.Tiger([]byte("secret")), acct.PasswordTiger, "stored account %+v", acct)
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.Signup("aaaa", "other")))
	require.EqualValues(t, 707, code, "duplicate signup status %d, want 707", code)
	titletest.LoginGateway(t, s, "aaaa", "secret")

	reply = titletest.Dial(t, s).RoundTrip(titletest.Login("nobody"))
	require.EqualValues(t, 0x0B, reply.Type, "unknown login reply type %#x", reply.Type)
	_, code = titletest.Status(t, reply)
	require.EqualValues(t, 704, code, "unknown account status %d, want BD_AUTH_BAD_ACCOUNT (704)", code)
}

func TestOpenModeLogin(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Open)
	reply := titletest.Dial(t, s).RoundTrip(titletest.Login("anyone"))
	r, code := titletest.Status(t, reply)
	r.U32()
	block, _ := r.Raw(0x80)
	require.EqualValues(t, 0x11, reply.Type, "open login type %#x status %d block %x", reply.Type, code, block[:4])
	require.EqualValues(t, 700, code, "open login type %#x status %d block %x", reply.Type, code, block[:4])
	require.Equal(t, []byte{0xde, 0xad, 0xbd, 0xef}, block[:4], "open login type %#x status %d block %x", reply.Type, code, block[:4])
}

func sessionInfo() []bitbuf.Field {
	f := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)),
		bitbuf.Bytes(bitbuf.Blob, make([]byte, 16))}
	for _, v := range []uint64{2, 0, 0, 0, 1} {
		f = append(f, bitbuf.Int(bitbuf.I32, v))
	}
	return append(f, bitbuf.Bytes(bitbuf.String, []byte("bbbb")), bitbuf.Int(bitbuf.I64, 1))
}

func TestHostFindAndProfiles(t *testing.T) {
	s, st := titletest.NewTCP(t, auth.Verify)
	for _, n := range []string{"host", "guest"} {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
	}
	host := titletest.LoginGateway(t, s, "host", "hostpw")
	guest := titletest.LoginGateway(t, s, "guest", "guestpw")

	// Host creates a session: result is blob id[8] + blob key[16].
	r := host.Task(5, 1, 1, append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, sessionInfo()...)...)
	n, _ := r.U32()
	require.EqualValues(t, 1, n, "create count %d", n)
	id, _ := r.Field()

	// The guest's search returns the stored info with the assigned id.
	r = guest.Task(5, 2, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1))
	n, _ = r.U32()
	require.EqualValues(t, 1, n, "find count %d", n)
	info, _ := r.Fields()
	require.Equal(t, id.Bytes, info[1].Bytes, "found %v", info)
	require.Equal(t, "bbbb", string(info[8].Bytes), "found %v", info)

	// Private profile: default zeros, then what the game saves.
	guest.Task(8, 3, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0),
		bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0))
	r = guest.Task(8, 4, 3, bitbuf.Int(bitbuf.U8, 0))
	prof, _ := r.Fields()
	require.Len(t, prof, 5, "private profile %v", prof)
	require.Equal(t, dwcrypto.UserID([]byte("guest")), prof[0].Int, "private profile %v", prof)
	require.EqualValues(t, 1, prof[1].Int, "private profile %v", prof)

	// A stats write is stored.
	host.Task(4, 5, 1, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 3),
		bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.I64, 1), bitbuf.Int(bitbuf.I32, 7))
	row, ok := st.Stats(dwcrypto.UserID([]byte("host")), 3)
	require.True(t, ok, "stats row %+v %v", row, ok)
	require.EqualValues(t, 1, row.Rating, "stats row %+v %v", row, ok)
	require.EqualValues(t, 7, row.Values[0], "stats row %+v %v", row, ok)

	// The session goes away with the host's connection.
	host.Conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		r := guest.Task(5, 9, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1))
		if n, _ := r.U32(); n == 0 {
			break
		}
		require.False(t, time.Now().After(deadline), "session outlived its host connection")
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFriendsMailboxAndPresence(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Verify)
	for _, n := range []string{"host", "guest"} {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
	}
	hostID, guestID := dwcrypto.UserID([]byte("host")), dwcrypto.UserID([]byte("guest"))
	host := titletest.LoginGateway(t, s, "host", "hostpw")

	// The guest is offline: the requests wait in their mailbox. The retail game sends
	// the first without data; a second, with data, checks one fetch stays aligned.
	host.Task(9, 1, 1, u8(0), u64(guestID))
	titletest.Dial(t, s).RoundTrip(titletest.Signup("third", "thirdpw"))
	third := titletest.LoginGateway(t, s, "third", "thirdpw")
	third.Task(9, 1, 1, u8(0), u64(guestID), bitbuf.Bytes(bitbuf.Blob, []byte("hi")), bitbuf.Int(bitbuf.U32, 2))

	guest := titletest.LoginGateway(t, s, "guest", "guestpw")
	msgs := guest.Fetch(2)
	require.Len(t, msgs, 2, "mailbox %v", msgs)
	require.Len(t, msgs[0], 8, "mailbox %v", msgs)
	require.EqualValues(t, 1, msgs[0][0].Int, "mailbox %v", msgs)
	require.Equal(t, hostID, msgs[0][5].Int, "mailbox %v", msgs)
	require.Equal(t, "host", string(msgs[0][6].Bytes), "mailbox %v", msgs)
	require.Zero(t, msgs[0][7].Int, "mailbox %v", msgs)
	require.EqualValues(t, 2, msgs[1][7].Int, "mailbox %v", msgs)
	require.Equal(t, "hi", string(msgs[1][8].Bytes), "mailbox %v", msgs)
	r := guest.Task(9, 3, 19, u8(0)) // pending requests list
	n, _ := r.U32()
	require.EqualValues(t, 2, n, "requests %d", n)
	guest.Task(6, 4, 4, u8(0), u64(msgs[0][2].Int)) // acknowledge both
	guest.Task(6, 4, 4, u8(0), u64(msgs[1][2].Int))
	left := guest.Fetch(5)
	require.Empty(t, left, "message not removed after ack: %v", left)

	// Accepting reaches the host live; both now list each other as online friends.
	guest.Task(9, 6, 2, u8(0), u64(hostID))
	m := host.Push()
	require.EqualValues(t, 2, m[0].Int, "accept push %v", m)
	require.Equal(t, guestID, m[5].Int, "accept push %v", m)
	r = host.Task(9, 7, 5, u8(0))
	n, _ = r.U32()
	friends, _ := r.Fields()
	require.EqualValues(t, 1, n, "friend list %d %v", n, friends)
	require.Equal(t, guestID, friends[0].Int, "friend list %d %v", n, friends)
	require.Equal(t, "guest", string(friends[1].Bytes), "friend list %d %v", n, friends)
	require.EqualValues(t, 1, friends[2].Int, "friend list %d %v", n, friends)

	// Already friends: a request back is ignored, nothing reaches the host.
	guest.Task(9, 11, 1, u8(0), u64(hostID))
	select {
	case f := <-host.Pushes:
		require.FailNow(t, fmt.Sprintf("request between friends was delivered: %x", f.Payload))
	case <-time.After(100 * time.Millisecond):
	}

	// Friend message and an invite with its join information, answered.
	host.Task(9, 8, 12, u8(0), u64(guestID), bitbuf.Int(bitbuf.U32, 4),
		bitbuf.Bytes(bitbuf.Blob, []byte("gg")), bitbuf.Int(bitbuf.U32, 0))
	m = guest.Push()
	require.EqualValues(t, 8, m[0].Int, "message push %v", m)
	require.Equal(t, "gg", string(m[7].Bytes), "message push %v", m)
	// Invite as the retail game sends it: u8, u64 friend, blob session id.
	sid := []byte{0x1d, 0x18, 0x44, 0x06, 0xc5, 0x37, 0x43, 0xa7}
	host.Task(9, 9, 8, u8(0), u64(guestID), bitbuf.Bytes(bitbuf.Blob, sid))
	m = guest.Push()
	require.EqualValues(t, 5, m[0].Int, "invite push %v", m)
	require.Equal(t, sid, m[7].Bytes, "invite push %v", m)
	require.Zero(t, m[8].Int, "invite push %v", m)
	require.Len(t, m, 9, "invite push %v", m)
	guest.Task(9, 10, 9, u8(0), u64(hostID))
	m = host.Push()
	require.EqualValues(t, 6, m[0].Int, "invite accept push %v", m)
	require.Equal(t, sid, m[7].Bytes, "invite accept push %v", m)

	// Presence: the guest reconnecting is announced to the online host.
	guest.Conn.Close()
	m = host.Push()
	require.EqualValues(t, 10, m[0].Int, "offline push %v", m)
	// Presence starts with the first task, which proves the session key.
	titletest.LoginGateway(t, s, "guest", "guestpw").Fetch(9)
	m = host.Push()
	require.EqualValues(t, 9, m[0].Int, "online push %v", m)
	require.Equal(t, guestID, m[5].Int, "online push %v", m)
}

func TestRepeatedAndCrossedFriendRequests(t *testing.T) {
	s, st := titletest.NewTCP(t, auth.Verify)
	for _, n := range []string{"ann", "bob"} {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
	}
	annID, bobID := dwcrypto.UserID([]byte("ann")), dwcrypto.UserID([]byte("bob"))
	ann := titletest.LoginGateway(t, s, "ann", "annpw")
	ann.Fetch(0) // pushes start once a task proves the session key
	bob := titletest.LoginGateway(t, s, "bob", "bobpw")
	bob.Task(9, 1, 1, u8(0), u64(annID))
	ann.Push()                           // the request
	bob.Task(9, 2, 1, u8(0), u64(annID)) // repeat: not delivered twice
	select {
	case <-ann.Pushes:
		require.FailNow(t, "repeated request delivered again")
	case <-time.After(100 * time.Millisecond):
	}
	// Ann asks Bob back instead of accepting: that makes them friends.
	ann.Task(9, 3, 1, u8(0), u64(bobID))
	m := bob.Push()
	require.EqualValues(t, 2, m[0].Int, "crossed request should accept: %v", m)
	require.Equal(t, annID, m[5].Int, "crossed request should accept: %v", m)
	ok, _ := st.AreFriends(context.Background(), annID, bobID)
	require.True(t, ok, "not friends after crossed requests")
	reqs, _ := st.FriendRequestsTo(context.Background(), annID)
	require.Empty(t, reqs, "request left behind: %v", reqs)
}

// writeBoard1 sends a board-1 stats write (rating + 12 columns) like the game.
func writeBoard1(c *titletest.Client, slot uint8, rating int64, first int32) {
	args := []bitbuf.Field{u8(0), u8(0), bitbuf.Int(bitbuf.I32, 1), u64(0), bitbuf.Int(bitbuf.I64, uint64(rating))}
	for i := 0; i < 12; i++ {
		v := int32(0)
		if i == 0 {
			v = first
		}
		args = append(args, bitbuf.Int(bitbuf.I32, uint64(uint32(v))))
	}
	c.Task(4, slot, 1, args...)
}

type row struct {
	user   uint64
	rating int64
	rank   uint64
	name   string
	values []int32
}

// readRows parses a stats read reply after the envelope.
func readRows(t *testing.T, r *bitbuf.Reader, columns int) []row {
	t.Helper()
	n, _ := r.U32()
	total, err := r.U32()
	require.NoError(t, err, "total entries %d for %d rows", total, n)
	require.GreaterOrEqual(t, total, n, "total entries %d for %d rows", total, n)
	fs, err := r.Fields()
	require.NoError(t, err)
	var out []row
	for i := 0; i < int(n); i++ {
		rw := row{user: fs[0].Int, rating: int64(fs[1].Int), rank: fs[2].Int, name: string(fs[3].Bytes)}
		for _, f := range fs[4 : 4+columns] {
			rw.values = append(rw.values, int32(f.Int))
		}
		out = append(out, rw)
		fs = fs[4+columns:]
	}
	return out
}

func TestLeaderboards(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Verify)
	names := []string{"low", "mid", "top", "tie"}
	clients := map[string]*titletest.Client{}
	for _, n := range names {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
		clients[n] = titletest.LoginGateway(t, s, n, n+"pw")
	}
	writeBoard1(clients["low"], 1, 10, 1)
	writeBoard1(clients["mid"], 1, 20, 2)
	writeBoard1(clients["top"], 1, 30, 3)
	writeBoard1(clients["tie"], 1, 20, 4)
	board := bitbuf.Int(bitbuf.I32, 1)
	id := func(n string) uint64 { return dwcrypto.UserID([]byte(n)) }

	// Task 3: one player's row, with rank, name and the 12 columns.
	rows := readRows(t, clients["low"].Task(4, 2, 3, u8(0), board, u64(id("low"))), 12)
	require.Len(t, rows, 1, "own row %+v", rows)
	require.EqualValues(t, 4, rows[0].rank, "own row %+v", rows)
	require.Equal(t, "low", rows[0].name, "own row %+v", rows)
	require.EqualValues(t, 10, rows[0].rating, "own row %+v", rows)
	require.Len(t, rows[0].values, 12, "own row %+v", rows)
	require.EqualValues(t, 1, rows[0].values[0], "own row %+v", rows)
	// Task 5 from rank 1: ordered by rating; ranks are positions, so ties do not repeat.
	rows = readRows(t, clients["low"].Task(4, 3, 5, u8(0), board, u64(0), u64(1), bitbuf.Int(bitbuf.I64, 50)), 12)
	require.Len(t, rows, 4, "top list %+v", rows)
	require.Equal(t, "top", rows[0].name, "top list %+v", rows)
	require.EqualValues(t, 2, rows[1].rank, "top list %+v", rows)
	require.EqualValues(t, 3, rows[2].rank, "top list %+v", rows)
	require.EqualValues(t, 4, rows[3].rank, "top list %+v", rows)
	require.EqualValues(t, 20, rows[1].rating, "top list %+v", rows)
	require.EqualValues(t, 20, rows[2].rating, "top list %+v", rows)
	// Starting at position 3 (how the ranking screen pages).
	rows = readRows(t, clients["low"].Task(4, 7, 5, u8(0), board, u64(0), u64(3), bitbuf.Int(bitbuf.I64, 50)), 12)
	require.Len(t, rows, 2, "page from 3 %+v", rows)
	require.EqualValues(t, 3, rows[0].rank, "page from 3 %+v", rows)
	require.Equal(t, "low", rows[1].name, "page from 3 %+v", rows)
	// Task 5 around a player, limited window.
	rows = readRows(t, clients["low"].Task(4, 4, 5, u8(0), board, u64(id("low")), u64(0), bitbuf.Int(bitbuf.I64, 2)), 12)
	require.Len(t, rows, 2, "around %+v", rows)
	require.Equal(t, "low", rows[1].name, "around %+v", rows)
	// Task 4: several players; unknown ones are skipped.
	rows = readRows(t, clients["low"].Task(4, 5, 4, u8(0), board, bitbuf.Int(bitbuf.U32, 3), u64(id("top")),
		u64(id("low")), u64(12345)), 12)
	require.Len(t, rows, 2, "several %+v", rows)
	// Delete (task 2): only the caller's own row goes; another player's is refused.
	clients["low"].Task(4, 8, 2, u8(0), board, u64(id("top")))
	clients["low"].Task(4, 9, 2, u8(0), board, u64(0))
	rows = readRows(t, clients["low"].Task(4, 10, 5, u8(0), board, u64(0), u64(1), bitbuf.Int(bitbuf.I64, 50)), 12)
	require.Len(t, rows, 3, "after delete %+v", rows)
	require.Equal(t, "top", rows[0].name, "after delete %+v", rows)
	require.NotEqual(t, "low", rows[2].name, "after delete %+v", rows)
	// A board nobody wrote: no rows.
	rows = readRows(t, clients["low"].Task(4, 6, 3, u8(0), bitbuf.Int(bitbuf.I32, 10), u64(id("low"))), 32)
	require.Empty(t, rows, "empty board %+v", rows)
}

func TestStorage(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Verify)
	for _, n := range []string{"maker", "taker"} {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
	}
	maker := titletest.LoginGateway(t, s, "maker", "makerpw")
	taker := titletest.LoginGateway(t, s, "taker", "takerpw")
	makerID := dwcrypto.UserID([]byte("maker"))
	b := func(v uint64) bitbuf.Field { return bitbuf.Int(bitbuf.Bool, v) }
	str := func(v string) bitbuf.Field { return bitbuf.Bytes(bitbuf.String, []byte(v)) }
	blob := func(v []byte) bitbuf.Field { return bitbuf.Bytes(bitbuf.Blob, v) }

	// The visibility bit is "private": 0 = public, as the retail game uploads a trade.
	upload := func(name string, private uint64, data []byte) uint64 {
		r := maker.Task(10, 1, 1, u8(0), b(1), str(name), b(private), blob(data))
		id, err := r.Field()
		require.NoError(t, err, "upload result %v", id)
		require.EqualValues(t, bitbuf.U64, id.Type, "upload result %v", id)
		require.NotZero(t, id.Int, "upload result %v", id)
		return id.Int
	}
	pub := upload("Champion", 0, []byte("superstar data"))
	priv := upload("Secret", 1, []byte("hidden"))

	// Listing as the taker request did it: u8, u64 user, u32 offset, u16 count.
	list := func(c *titletest.Client, slot uint8) []bitbuf.Field {
		r := c.Task(10, slot, 7, u8(0), u64(makerID), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U16, 20))
		n, _ := r.U32()
		fs, _ := r.Fields()
		// u32 size + 7-field file info (0x6fdc8)
		require.Len(t, fs, int(n)*8, "list of %d with %d fields", n, len(fs))
		return fs
	}
	fs := list(taker, 2)
	require.Len(t, fs, 8, "taker sees %v", fs)
	require.EqualValues(t, len("superstar data"), fs[0].Int, "taker sees %v", fs)
	require.Equal(t, pub, fs[1].Int, "taker sees %v", fs)
	require.Equal(t, "Champion", string(fs[7].Bytes), "taker sees %v", fs)
	require.Equal(t, makerID, fs[6].Int, "taker sees %v", fs)
	require.EqualValues(t, 1, fs[4].Int, "taker sees %v", fs)
	require.Zero(t, fs[5].Int, "taker sees %v", fs)
	fs = list(maker, 3)
	require.Len(t, fs, 16, "owner sees %d fields", len(fs))

	// Download: public data comes back; private and unknown files fail.
	r := taker.Task(10, 4, 5, u8(0), u64(pub))
	fs, _ = r.Fields()
	require.Len(t, fs, 9, "download %v", fs)
	require.EqualValues(t, len("superstar data"), fs[0].Int, "download %v", fs)
	require.Equal(t, pub, fs[1].Int, "download %v", fs)
	require.Equal(t, "superstar data", string(fs[8].Bytes), "download %v", fs)
	for _, id := range []uint64{priv, 9999} {
		_, code := taker.TaskStatus(10, 5, 5, u8(0), u64(id))
		require.NotZero(t, code, "download of %d succeeded", id)
	}
	// Only the owner can remove or rename.
	taker.Task(10, 6, 4, u8(0), u64(pub))
	_, code := taker.TaskStatus(10, 7, 3, u8(0), u64(pub), str("Stolen"), b(0))
	require.NotZero(t, code, "rename by another player succeeded")
	maker.Task(10, 8, 3, u8(0), u64(priv), str("Now public"), b(0))
	fs = list(taker, 9)
	require.Len(t, fs, 16, "after owner made it public: %d fields", len(fs))
	maker.Task(10, 10, 4, u8(0), u64(pub))
	fs = list(taker, 11)
	require.Len(t, fs, 8, "after owner removed one: %v", fs)
	require.Equal(t, "Now public", string(fs[7].Bytes), "after owner removed one: %v", fs)
	// Publisher (title) content: none.
	r = taker.Task(10, 12, 8, u8(0), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U16, 20))
	n, _ := r.U32()
	require.Zero(t, n, "publisher list %d", n)
}

// changePassword and deleteAccount build auth requests 0x02 and 0x06 like the game.
func changePassword(name, oldPw, newPw string) []byte {
	block := append([]byte{0xde, 0xad, 0xbd, 0xef}, dwcrypto.Tiger([]byte(newPw))...)
	block = append(block, make([]byte, 0x20-len(block))...)
	enc, _ := dwcrypto.Encrypt(dwcrypto.Tiger([]byte(oldPw)), dwcrypto.SeedIV(3), block)
	id := binary.LittleEndian.AppendUint64(nil, dwcrypto.UserID([]byte(name)))
	return frame.Plain(0x02, bitbuf.NewWriter(false).U32(3).U32(svr2007.TitleID).Raw(id).Raw(enc).Bytes())
}

func deleteAccount(name, pw string) []byte {
	block := []byte{0xde, 0xad, 0xbd, 0xef, 0, 0, 0, 0}
	enc, _ := dwcrypto.Encrypt(dwcrypto.Tiger([]byte(pw)), dwcrypto.SeedIV(4), block)
	id := binary.LittleEndian.AppendUint64(nil, dwcrypto.UserID([]byte(name)))
	return frame.Plain(0x06, bitbuf.NewWriter(false).U32(4).U32(svr2007.TitleID).Raw(id).Raw(enc).Bytes())
}

func TestChangePasswordAndDeleteAccount(t *testing.T) {
	s, st := titletest.NewTCP(t, auth.Verify)
	titletest.Dial(t, s).RoundTrip(titletest.Signup("pat", "old"))
	f := titletest.Dial(t, s).RoundTrip(changePassword("pat", "wrong", "new"))
	require.EqualValues(t, 3, f.Type, "reply type %d", f.Type)
	_, code := titletest.Status(t, f)
	require.NotEqualValues(t, 700, code, "password changed without the old password")
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(changePassword("pat", "old", "new")))
	require.EqualValues(t, 700, code, "change password %d", code)
	open := titletest.LoginGateway(t, s, "pat", "new") // the new password decrypts the login ticket
	open.Fetch(1)
	idle := titletest.LoginGateway(t, s, "pat", "new") // ticket redeemed, no task yet

	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(deleteAccount("pat", "old")))
	require.NotEqualValues(t, 700, code, "deleted with the old password")
	f = titletest.Dial(t, s).RoundTrip(deleteAccount("pat", "new"))
	require.EqualValues(t, 7, f.Type, "delete reply type %d", f.Type)
	_, code = titletest.Status(t, f)
	require.EqualValues(t, 700, code, "delete %d", code)
	_, err := st.Account(context.Background(), dwcrypto.UserID([]byte("pat")))
	require.Error(t, err, "account still there")

	// The id can be registered again, so nothing issued to the deleted account
	// may act on the new one: open connections close and its tickets die.
	open.WaitClosed()
	_, err = idle.Conn.Write(idle.TaskFrame(6, 2, 1, u8(0), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 20)))
	require.NoError(t, err)
	idle.WaitClosed()
	titletest.Dial(t, s).RoundTrip(titletest.Signup("pat", "again"))
	replay := titletest.Dial(t, s)
	_, err = replay.Conn.Write(open.Hello)
	require.NoError(t, err)
	replay.WaitClosed()
}

func TestVerifyString(t *testing.T) {
	s, _ := titletest.NewTCP(t, auth.Verify)
	titletest.Dial(t, s).RoundTrip(titletest.Signup("vic", "pw"))
	c := titletest.LoginGateway(t, s, "vic", "pw")
	r := c.Task(12, 1, 1, u8(0), bitbuf.Bytes(bitbuf.String, []byte("My Belt")))
	f, err := r.Field()
	require.NoError(t, err, "verify string %v", f)
	require.EqualValues(t, bitbuf.Bool, f.Type, "verify string %v %v", f, err)
	require.EqualValues(t, 1, f.Int, "verify string %v %v", f, err)
}

// A block placed after a request still decides it: answering a request
// between blocked players makes no friendship.
func TestAcceptingARequestFromABlockerMakesNoFriendship(t *testing.T) {
	s, st := titletest.NewTCP(t, auth.Verify)
	for _, n := range []string{"cat", "dan"} {
		titletest.Dial(t, s).RoundTrip(titletest.Signup(n, n+"pw"))
	}
	catID, danID := dwcrypto.UserID([]byte("cat")), dwcrypto.UserID([]byte("dan"))
	cat := titletest.LoginGateway(t, s, "cat", "catpw")
	dan := titletest.LoginGateway(t, s, "dan", "danpw")
	cat.Task(9, 1, 1, u8(0), u64(danID))
	cat.Task(9, 2, 6, u8(0), u64(danID), u8(1))
	dan.Task(9, 1, 2, u8(0), u64(catID))
	friends, err := st.Friends(context.Background(), danID)
	require.NoError(t, err)
	require.Empty(t, friends, "accepting a blocker's request made a friendship")
	requests, err := st.FriendRequestsTo(context.Background(), danID)
	require.NoError(t, err)
	require.Empty(t, requests, "the answered request is gone")
}
