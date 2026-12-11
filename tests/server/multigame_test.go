package server_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

var (
	u8  = titletest.U8
	u64 = titletest.U64
)

func TestSharedAccountWorksAcrossGamesWithoutSharingRooms(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "same-name", "shared-password")))
	require.EqualValues(t, 700, code, "signup failed")
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(outrun2006.TitleID, "same-name", "other-password")))
	require.EqualValues(t, 707, code, "duplicate shared account status %d, want 707", code)
	wwe := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "same-name", "shared-password")
	outrun := titletest.LoginGatewayFor(t, s, outrun2006.TitleID, "same-name", "shared-password")
	// OutRun's service 8 bootstrap has no WWE profile side effects.
	outrun.Task(8, 1, 1, bitbuf.Int(bitbuf.U8, 0))
	// Session data from the PS2 serializer: shared base plus game flag, two names,
	// and thirteen menu fields. The same user's WWE connection cannot retrieve it.
	info := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)), bitbuf.Int(bitbuf.I32, 6), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Bytes(bitbuf.String, []byte("same-name")), bitbuf.Bytes(bitbuf.String, []byte("race"))}
	for range 13 {
		info = append(info, bitbuf.Int(bitbuf.I32, 0))
	}
	args := append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, info...)
	r := outrun.Task(5, 2, 1, args...)
	count, _ := r.U32()
	id, _ := r.Field()
	key, _ := r.Field()
	require.EqualValues(t, 1, count, "OutRun room was not created")
	require.Len(t, id.Bytes, 8, "OutRun room was not created")
	require.Len(t, key.Bytes, 16, "OutRun room was not created")
	r = wwe.Task(5, 3, 4, bitbuf.Int(bitbuf.U8, 0), id)
	count, _ = r.U32()
	require.Zero(t, count, "WWE retrieved an OutRun room")
	r = wwe.Task(5, 4, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1))
	count, _ = r.U32()
	require.Zero(t, count, "WWE search returned an OutRun room")
	// A distinct guest can find and fetch that room inside OutRun.
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(outrun2006.TitleID, "guest", "guest-password")))
	require.EqualValues(t, 700, code, "guest signup")
	guest := titletest.LoginGatewayFor(t, s, outrun2006.TitleID, "guest", "guest-password")
	query := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 25)}
	for range 13 {
		query = append(query, bitbuf.Int(bitbuf.I32, 0x7fffffff))
	}
	r = guest.Task(5, 5, 5, query...)
	count, _ = r.U32()
	require.EqualValues(t, 1, count, "guest did not find OutRun room")
	found, _ := r.Fields()
	require.Len(t, found, 23, "OutRun session reply layout changed")
	require.Equal(t, id.Bytes, found[1].Bytes, "OutRun session reply layout changed")
	// OutRun's six unsigned stats columns and 64-bit ghost ID survive storage and readback.
	row := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 42), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 9000)}
	for i := range 6 {
		row = append(row, bitbuf.Int(bitbuf.U32, uint64(i+10)))
	}
	row = append(row, bitbuf.Int(bitbuf.I64, 0xfedcba9876543210))
	outrun.Task(4, 6, 1, row...)
	r = outrun.Task(4, 7, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 42), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 10))
	count, _ = r.U32()
	total, _ := r.U32()
	fields, _ := r.Fields()
	require.EqualValues(t, 1, count, "OutRun stats reply: %v", fields)
	require.EqualValues(t, 1, total, "OutRun stats reply: %v", fields)
	require.Len(t, fields, 11, "OutRun stats reply: %v", fields)
	require.EqualValues(t, bitbuf.U64, fields[1].Type, "OutRun stats reply: %v", fields)
	require.EqualValues(t, bitbuf.I64, fields[10].Type, "OutRun stats reply: %v", fields)
	require.EqualValues(t, uint64(0xfedcba9876543210), fields[10].Int, "OutRun stats reply: %v", fields)
	statsTotal, _ := db.ForGame(svr2007.Key).StatsTotal(context.Background(), 42)
	require.Zero(t, statsTotal, "stats crossed games")
	// Bootstrap query must not masquerade as WWE CreateProfile.
	_, code = outrun.TaskStatus(8, 8, 1, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Bytes(bitbuf.Blob, make([]byte, 48)))
	require.NotZero(t, code, "OutRun accepted WWE's profile shape")
}

func TestUnknownAuthTitleRejected(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	client, server := net.Pipe()
	defer client.Close()
	go s.ServeConn(context.Background(), server)
	client.SetDeadline(time.Now().Add(time.Second))
	_, err := client.Write(titletest.LoginFor(999999, "unknown"))
	require.NoError(t, err)
	_, err = frame.Read(bufio.NewReader(client))
	require.Equal(t, io.EOF, err, "unknown title: %v", err)
}

// WSOP hashes lowercased names; the other titles hash the name as typed. Both
// ids sign in to the one account, which keeps the id of the title that made it.
func TestMixedCaseAccountSignsInWhereTitlesHashNamesDifferently(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "MixedCase", "pw")))
	require.EqualValues(t, 700, code, "signup failed")
	_, code = titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("MixedCase", "other")))
	require.EqualValues(t, 707, code, "WSOP signup for an existing name: status %d, want 707", code)
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "mixedcase", "other")))
	require.EqualValues(t, 707, code, "signup differing only in case: status %d, want 707", code)
	_, code = titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("OtherCase", "pw2")))
	require.EqualValues(t, 700, code, "WSOP signup failed")
	watcher := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "OtherCase", "pw2")
	watcher.Fetch(0)
	poker := titletest.OpenMMP3(t, s, "MixedCase", "pw")
	poker.Task(8, 1, bitbuf.Int(bitbuf.U8, 0))
	otherID := auth.FoldedNameID([]byte("OtherCase"))
	poker.Task(9, 1, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.U64, dwcrypto.UserID([]byte("OtherCase"))))
	m := watcher.Push()
	require.EqualValues(t, 1, m[0].Int, "request from a WSOP login carries the account's own id: %v", m)
	require.Equal(t, dwcrypto.UserID([]byte("MixedCase")), m[5].Int, "request from a WSOP login carries the account's own id: %v", m)
	require.Equal(t, "MixedCase", string(m[6].Bytes), "request from a WSOP login carries the account's own id: %v", m)
	r := watcher.Task(9, 2, 19, u8(0))
	n, _ := r.U32()
	require.EqualValues(t, 1, n, "request addressed by the other title's id did not reach the account")
	requests, _ := s.Lobby.Applications[svr2007.Key].(*service.Runtime).Store.FriendRequestsTo(context.Background(), otherID)
	require.Len(t, requests, 1, "request is not stored under the account's own id")
}

func TestFriendsAndPresenceAreSharedAcrossTitles(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	for _, name := range []string{"alpha", "beta"} {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, name, "pw")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	alphaID, betaID := dwcrypto.UserID([]byte("alpha")), dwcrypto.UserID([]byte("beta"))
	alpha := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "alpha", "pw")
	beta := titletest.OpenMMP3(t, s, "beta", "pw")
	ctx := bitbuf.Int(bitbuf.U8, 0)
	beta.Task(8, 1, ctx)

	alpha.Task(9, 1, 1, u8(0), u64(betaID))
	m := beta.Push()
	require.EqualValues(t, 1, m[0].Int, "WWE friend request did not reach the WSOP player: %v", m)
	require.Equal(t, alphaID, m[5].Int, "WWE friend request did not reach the WSOP player: %v", m)
	beta.Task(9, 2, ctx, bitbuf.Int(bitbuf.U64, alphaID))
	m = alpha.Push()
	require.EqualValues(t, 2, m[0].Int, "WSOP acceptance did not reach the WWE player: %v", m)
	require.Equal(t, betaID, m[5].Int, "WSOP acceptance did not reach the WWE player: %v", m)
	r := alpha.Task(9, 2, 5, u8(0))
	n, _ := r.U32()
	friends, _ := r.Fields()
	require.EqualValues(t, 1, n, "friend online in another title is listed offline: %v", friends)
	require.Equal(t, betaID, friends[0].Int, "friend online in another title is listed offline: %v", friends)
	require.EqualValues(t, 1, friends[2].Int, "friend online in another title is listed offline: %v", friends)
	beta.Conn.Close()
	m = alpha.Push()
	require.EqualValues(t, 10, m[0].Int, "leaving the other title was not announced: %v", m)
	require.Equal(t, betaID, m[5].Int, "leaving the other title was not announced: %v", m)
	r = alpha.Task(9, 3, 5, u8(0))
	r.U32()
	friends, _ = r.Fields()
	require.Zero(t, friends[2].Int, "friend still listed online")
}

// Stacked's mailbox fails a poll holding a message it cannot decode, so shared
// notifications it lacks (friend messages) must wait for a title that has them.
func TestSharedNotificationsReachOnlyTitlesThatDecodeThem(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	for _, name := range []string{"sender", "reader"} {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, name, "pw")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	readerID := dwcrypto.UserID([]byte("reader"))
	sender := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "sender", "pw")
	sender.Task(9, 1, 1, u8(0), u64(readerID))
	sender.Task(9, 2, 12, u8(0), u64(readerID), bitbuf.Int(bitbuf.U32, 4), bitbuf.Bytes(bitbuf.Blob, []byte("gg")), bitbuf.Int(bitbuf.U32, 0))

	stackedReader := titletest.LoginGatewayFor(t, s, stacked.TitleID, "reader", "pw")
	stackedReader.SignedStatus = true
	f, err := stackedReader.Task(6, 1, 1, u8(0), bitbuf.Int(bitbuf.Bool, 0)).Fields()
	require.NoError(t, err, "Stacked poll should show only the friend request: %v", f)
	require.Len(t, f, 8, "Stacked poll should show only the friend request: %v %v", f, err)
	require.EqualValues(t, 1, f[0].Int, "Stacked poll should show only the friend request: %v %v", f, err)
	require.EqualValues(t, 1, f[1].Int, "Stacked poll should show only the friend request: %v %v", f, err)
	stackedReader.Conn.Close()
	msgs := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "reader", "pw").Fetch(1)
	require.Len(t, msgs, 2, "WWE fetch: %v", msgs)
	require.EqualValues(t, 1, msgs[0][0].Int, "WWE fetch: %v", msgs)
	require.EqualValues(t, 8, msgs[1][0].Int, "WWE fetch: %v", msgs)
}

// A WWE client asks for its own row by the id it derives from the typed name;
// for an account made in WSOP that is a login id, not the account's own id.
func TestStatsAnswerALoginIDWithTheAccountsRows(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("PokerFace", "pw")))
	require.EqualValues(t, 700, code, "WSOP signup failed")
	wwe := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "PokerFace", "pw")
	board := bitbuf.Int(bitbuf.I32, 3)
	wwe.Task(4, 1, 1, u8(0), u8(0), board, u64(0), bitbuf.Int(bitbuf.I64, 9), bitbuf.Int(bitbuf.I32, 7))
	r := wwe.Task(4, 2, 3, u8(0), board, u64(dwcrypto.UserID([]byte("PokerFace"))))
	n, _ := r.U32()
	require.EqualValues(t, 1, n, "row read by the WWE login id")
	wwe.Task(4, 3, 2, u8(0), board, u64(dwcrypto.UserID([]byte("PokerFace"))))
	r = wwe.Task(4, 4, 3, u8(0), board, u64(auth.FoldedNameID([]byte("PokerFace"))))
	n, _ = r.U32()
	require.Zero(t, n, "delete by the login id removed the account's row")
}

// The lobby ticket crosses the network in the clear. Replaying a player's
// hello without their session key must not make anyone online or receive mail.
func TestReplayedTicketWithoutTheKeyGetsNoPresenceOrPushes(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	for _, name := range []string{"player", "friend"} {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, name, "pw")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	playerID := dwcrypto.UserID([]byte("player"))
	player := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "player", "pw")
	friend := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "friend", "pw")
	replay := titletest.Dial(t, s)
	_, err := replay.Conn.Write(player.Hello)
	require.NoError(t, err)

	friend.Task(9, 1, 1, u8(0), u64(playerID))
	select {
	case f := <-replay.Pushes:
		require.Failf(t, "push reached a connection that never proved the key", "%x", f.Payload)
	case f := <-player.Pushes:
		require.Failf(t, "push reached the player before their first task", "%x", f.Payload)
	case <-time.After(100 * time.Millisecond):
	}
	msgs := player.Fetch(1)
	require.Len(t, msgs, 1, "the request waits in the mailbox")
	friend.Task(9, 2, 12, u8(0), u64(playerID), bitbuf.Int(bitbuf.U32, 4), bitbuf.Bytes(bitbuf.Blob, []byte("gg")), bitbuf.Int(bitbuf.U32, 0))
	require.EqualValues(t, 8, player.Push()[0].Int, "a player who proved the key gets pushes")
	select {
	case f := <-replay.Pushes:
		require.Failf(t, "push reached the replayed ticket", "%x", f.Payload)
	case <-time.After(100 * time.Millisecond):
	}
}
