package stacked_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

func TestStackedFriendsMailboxAndInvitation(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	for _, name := range []string{"stacked-host", "stacked-guest"} {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(stacked.TitleID, name, "password")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	host := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stacked-host", "password")
	guest := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stacked-guest", "password")
	host.SignedStatus, guest.SignedStatus = true, true
	ctx := bitbuf.Int(bitbuf.U8, 0)
	poll := bitbuf.Int(bitbuf.Bool, 0)
	hostID := dwcrypto.UserID([]byte("stacked-host"))
	guestID := dwcrypto.UserID([]byte("stacked-guest"))
	st := db.ForGame(stacked.Key)
	host.Task(8, 1, 2, ctx, bitbuf.Int(bitbuf.U64, guestID))
	_, code := host.TaskStatus(8, 2, 2, ctx, bitbuf.Int(bitbuf.U64, 999))
	require.EqualValues(t, 101, code, "unknown proposal target did not return native user-not-found")
	for range 2 {
		host.Task(9, 3, 1, ctx, bitbuf.Int(bitbuf.U64, guestID))
	}
	f, err := guest.Task(6, 4, 1, ctx, poll).Fields()
	const older = "older friend request or duplicate filtering failed"
	require.NoError(t, err, older)
	require.Len(t, f, 8, older)
	require.EqualValues(t, bitbuf.I32, f[0].Type, older)
	require.EqualValues(t, 1, f[0].Int, older)
	require.EqualValues(t, bitbuf.I32, f[1].Type, older)
	require.EqualValues(t, 1, f[1].Int, older)
	require.Equal(t, hostID, f[6].Int, older)
	require.Equal(t, "stacked-host", string(f[7].Bytes), older)
	guest.Task(9, 5, 2, ctx, bitbuf.Int(bitbuf.U64, hostID), bitbuf.Int(bitbuf.U8, 1))
	// Acceptance removes the proposal even if its separate ack was lost.
	f, err = guest.Task(6, 6, 1, ctx, poll).Fields()
	require.NoError(t, err, "accepted proposal remained in the inbox")
	require.Len(t, f, 1, "accepted proposal remained in the inbox")
	require.Zero(t, f[0].Int, "accepted proposal remained in the inbox")
	f, err = guest.Task(9, 7, 4, ctx).Fields()
	const list = "older task 4 list or signed presence failed"
	require.NoError(t, err, list)
	require.Len(t, f, 4, list)
	require.EqualValues(t, bitbuf.I32, f[0].Type, list)
	require.EqualValues(t, 1, f[0].Int, list)
	require.Equal(t, hostID, f[1].Int, list)
	require.Equal(t, "stacked-host", string(f[2].Bytes), list)
	require.EqualValues(t, bitbuf.I32, f[3].Type, list)
	require.EqualValues(t, 1, f[3].Int, list)
	room := []byte("12345678")
	for range 2 {
		host.Task(9, 8, 7, ctx, bitbuf.Int(bitbuf.U64, guestID), bitbuf.Bytes(bitbuf.Blob, room))
	}
	f, err = guest.Task(6, 9, 1, ctx, poll).Fields()
	const invitation = "older invitation or duplicate filtering failed"
	require.NoError(t, err, invitation)
	require.Len(t, f, 9, invitation)
	require.EqualValues(t, 1, f[0].Int, invitation)
	require.EqualValues(t, 6, f[1].Int, invitation)
	require.EqualValues(t, bitbuf.Blob, f[8].Type, invitation)
	require.Equal(t, room, f[8].Bytes, invitation)
	guest.Task(9, 10, 8, ctx, bitbuf.Int(bitbuf.U64, hostID), bitbuf.Int(bitbuf.U8, 1))
	msgs, err := st.Inbox(context.Background(), guestID, []uint32{1, 2, 3, 4, 8}, 0, 10)
	require.NoError(t, err, "answered invitation remained queued")
	require.Empty(t, msgs, "answered invitation remained queued")
	// This SDK cannot decode session answers or presence notifications.
	msgs, err = st.Inbox(context.Background(), hostID, []uint32{1, 2, 3, 4, 8}, 0, 10)
	require.NoError(t, err, "unsupported session answer was queued")
	require.Len(t, msgs, 1, "unsupported session answer was queued")
	require.EqualValues(t, 2, msgs[0].Type, "unsupported session answer was queued")
	other, err := db.ForGame(svr2007.Key).Friends(context.Background(), guestID)
	require.NoError(t, err, "Stacked friendship is not shared with other games")
	require.Len(t, other, 1, "Stacked friendship is not shared with other games")
	require.Equal(t, hostID, other[0].UserID, "Stacked friendship is not shared with other games")
}

func TestStackedCreateUserLoginStartsWithUnknownAccountCheck(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	// The retail UI first tries login. 0x1f3c48 maps 704 to state 0x24,
	// which 0x1ffe68 uses to start signup; 701 only displays a generic error.
	r := titletest.Dial(t, s).RoundTrip(titletest.LoginFor(stacked.TitleID, "new-stacked"))
	_, code := titletest.Status(t, r)
	require.EqualValues(t, 0x0b, r.Type, "missing account did not select Stacked's create-user flow")
	require.EqualValues(t, 704, code, "missing account did not select Stacked's create-user flow")
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(stacked.TitleID, "new-stacked", "password")))
	require.EqualValues(t, 700, code, "signup failed after checking availability")
	c := titletest.LoginGatewayFor(t, s, stacked.TitleID, "new-stacked", "password")
	c.SignedStatus = true
	c.Task(33, 1, 6, bitbuf.Int(bitbuf.U64, dwcrypto.UserID([]byte("new-stacked"))))
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(stacked.TitleID, "new-stacked", "other-password")))
	require.EqualValues(t, 707, code, "duplicate signup did not return username-exists")
}

func TestStackedStartupMTTAndMailbox(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(stacked.TitleID, "mtt-stacked", "password")))
	require.EqualValues(t, 700, code, "signup failed")
	c := titletest.LoginGatewayFor(t, s, stacked.TitleID, "mtt-stacked", "password")
	c.SignedStatus = true
	uid := dwcrypto.UserID([]byte("mtt-stacked"))
	r := c.Task(33, 1, 6, bitbuf.Int(bitbuf.U64, uid))
	f, err := r.Fields()
	const subscriptions = "MTT initialization requires an unsigned empty subscription count"
	require.NoError(t, err, subscriptions)
	require.Len(t, f, 1, subscriptions)
	require.EqualValues(t, bitbuf.U32, f[0].Type, subscriptions)
	require.Zero(t, f[0].Int, subscriptions)
	for _, filter := range []uint64{0, 2} {
		// Retail default and filtered Stacked Masters catalogue requests.
		q := []bitbuf.Field{bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1300000000), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 100000000), bitbuf.Int(bitbuf.U32, filter), bitbuf.Int(bitbuf.U32, 1)}
		r = c.Task(33, 8, 3, q...)
		f, err = r.Fields()
		const catalogue = "MTT catalogue reply did not match the retail format"
		require.NoError(t, err, catalogue)
		require.Len(t, f, 1, catalogue)
		require.EqualValues(t, bitbuf.U32, f[0].Type, catalogue)
		require.Zero(t, f[0].Int, catalogue)
		_, code := c.TaskStatus(33, 9, 3, q[:5]...)
		require.NotZero(t, code, "truncated MTT filter query was accepted")
	}
	_, code = c.TaskStatus(33, 2, 6, bitbuf.Int(bitbuf.U64, uid+1))
	require.NotZero(t, code, "accepted another player's subscription lookup")
	_, code = c.TaskStatus(33, 3, 0)
	require.NotZero(t, code, "unimplemented tournament creation reported success")
	ctx := bitbuf.Int(bitbuf.U8, 0)
	poll := bitbuf.Int(bitbuf.Bool, 0)
	r = c.Task(6, 4, 1, ctx, poll)
	f, err = r.Fields()
	const mailbox = "mailbox initialization requires a signed empty count"
	require.NoError(t, err, mailbox)
	require.Len(t, f, 1, mailbox)
	require.EqualValues(t, bitbuf.I32, f[0].Type, mailbox)
	require.Zero(t, f[0].Int, mailbox)
	st := db.ForGame(stacked.Key)
	id, err := st.Enqueue(context.Background(), storage.Message{To: uid, From: uid, Type: 8})
	require.NoError(t, err)
	_, code = c.TaskStatus(6, 5, 1, ctx, poll)
	require.NotZero(t, code, "unmapped pending notification was hidden")
	msgs, err := st.Inbox(context.Background(), uid, []uint32{1, 2, 3, 4, 8}, 0, 10)
	require.NoError(t, err, "unmapped pending notification was consumed")
	require.Len(t, msgs, 1, "unmapped pending notification was consumed")
	require.Equal(t, id, msgs[0].ID, "unmapped pending notification was consumed")
	c.Task(6, 6, 4, ctx, bitbuf.Int(bitbuf.I64, id))
	r = c.Task(6, 7, 1, ctx, poll)
	f, err = r.Fields()
	require.NoError(t, err, "acknowledged message still present")
	require.Len(t, f, 1, "acknowledged message still present")
	require.Zero(t, f[0].Int, "acknowledged message still present")
}

func TestStackedMissingStatsInitializeAndSurviveReconnect(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(stacked.TitleID, "stats-stacked", "password")))
	require.EqualValues(t, 700, code, "signup failed")
	c := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stats-stacked", "password")
	c.SignedStatus = true
	ctx := bitbuf.Int(bitbuf.U8, 0)
	board := bitbuf.Int(bitbuf.I32, 20)
	// Retail login asks for boards 20 and 19 using task 3. No record triggers
	// the game's own initialization write rather than a fabricated server row.
	r := c.Task(4, 1, 3, ctx, board, bitbuf.Int(bitbuf.U64, dwcrypto.UserID([]byte("stats-stacked"))))
	f, err := r.Fields()
	const missing = "missing stats did not return an I32 zero count without a total"
	require.NoError(t, err, missing)
	require.Len(t, f, 1, missing)
	require.EqualValues(t, bitbuf.I32, f[0].Type, missing)
	require.Zero(t, f[0].Int, missing)
	c.Task(4, 2, 1, ctx, board, bitbuf.Int(bitbuf.I64, 42), bitbuf.Int(bitbuf.U64, 2000))
	c.Task(4, 3, 1, ctx, board, bitbuf.Int(bitbuf.I64, math.MaxInt64), bitbuf.Int(bitbuf.U64, 1500))
	c.Conn.Close()
	c = titletest.LoginGatewayFor(t, s, stacked.TitleID, "stats-stacked", "password")
	c.SignedStatus = true
	r = c.Task(4, 4, 3, ctx, board, bitbuf.Int(bitbuf.U64, dwcrypto.UserID([]byte("stats-stacked"))))
	f, err = r.Fields()
	require.NoError(t, err, "stored stats or unchanged rating failed: %v", f)
	require.Len(t, f, 4, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, bitbuf.I32, f[0].Type, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, 1, f[0].Int, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, bitbuf.U64, f[1].Type, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, bitbuf.I64, f[2].Type, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, 42, f[2].Int, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, bitbuf.I64, f[3].Type, "stored stats or unchanged rating failed: %v, %v", f, err)
	require.EqualValues(t, 1500, f[3].Int, "stored stats or unchanged rating failed: %v, %v", f, err)
	// Older SDK task 4 is a range read (newer SDKs use task 5).
	r = c.Task(4, 5, 4, ctx, board, bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 10))
	f, err = r.Fields()
	require.NoError(t, err, "older range task failed")
	require.Len(t, f, 4, "older range task failed")
	require.EqualValues(t, 1, f[0].Int, "older range task failed")
}

func TestStackedSharedLoginAndRoomIsolation(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "stacked-user", "shared-password")))
	require.EqualValues(t, 700, code, "signup failed")
	host := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stacked-user", "shared-password")
	host.SignedStatus = true
	host.Task(8, 1, 1, bitbuf.Int(bitbuf.U8, 0))
	f := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 33)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16))}
	for range 4 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	f[3].Int, f[5].Int = 7, 8
	for range 25 {
		f = append(f, bitbuf.Int(bitbuf.U32, 0))
	}
	for range 3 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	f = append(f, bitbuf.Bytes(bitbuf.String, []byte("test table")))
	r := host.Task(5, 2, 1, append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, f...)...)
	count, err := r.Field()
	id, _ := r.Field()
	key, _ := r.Field()
	require.NoError(t, err, "Stacked room creation failed")
	require.EqualValues(t, bitbuf.I32, count.Type, "Stacked room creation failed")
	require.EqualValues(t, 1, count.Int, "Stacked room creation failed")
	require.Len(t, id.Bytes, 8, "Stacked room creation failed")
	require.Len(t, key.Bytes, 16, "Stacked room creation failed")
	// Exercise a second gateway connection using the shared account.
	viewer := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stacked-user", "shared-password")
	viewer.SignedStatus = true
	r = viewer.Task(5, 3, 4, bitbuf.Int(bitbuf.U8, 0), id)
	count, _ = r.Field()
	info, err := r.Fields()
	const roundTrip = "Stacked room did not survive its wire round trip"
	require.NoError(t, err, roundTrip)
	require.EqualValues(t, bitbuf.I32, count.Type, roundTrip)
	require.EqualValues(t, 1, count.Int, roundTrip)
	require.Len(t, info, 36, roundTrip)
	require.Len(t, info[0].Bytes, 33, roundTrip)
	require.EqualValues(t, bitbuf.String, info[35].Type, roundTrip)
	for _, scalar := range info[3:35] {
		require.EqualValues(t, bitbuf.I32, scalar.Type, "retail room parser requires signed markers in server replies")
	}
	r = viewer.Task(5, 5, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 7), bitbuf.Int(bitbuf.I32, 35), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 0))
	count, err = r.Field()
	require.NoError(t, err, "retail Quick Game query did not find the hosted table")
	require.EqualValues(t, bitbuf.I32, count.Type, "retail Quick Game query did not find the hosted table")
	require.EqualValues(t, 1, count.Int, "retail Quick Game query did not find the hosted table")
	wwe := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "stacked-user", "shared-password")
	r = wwe.Task(5, 4, 4, bitbuf.Int(bitbuf.U8, 0), id)
	n, _ := r.U32()
	require.Zero(t, n, "Stacked room leaked into WWE")
}
