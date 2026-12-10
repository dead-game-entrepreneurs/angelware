package wsop2008_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

// pokerRoomFields follows the retail session serializer, including its 13
// custom integers and trailing compatibility flag.
func pokerRoomFields() []bitbuf.Field {
	info := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)), bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0)}
	for range 13 {
		info = append(info, bitbuf.Int(bitbuf.I32, 0))
	}
	return append(info, bitbuf.Bytes(bitbuf.String, []byte("Poker table")), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 1))
}

func TestMMP3SharedListenerAccountsAndRoomLifecycle(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	// A mixed-case WSOP signup hashes the lowercase identity but keeps its display.
	_, code := titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("PokerUser", "shared-pass")))
	require.EqualValues(t, 700, code, "signup %d", code)
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "pokeruser", "different-pass")))
	require.EqualValues(t, 707, code, "shared duplicate %d", code)
	host := titletest.OpenMMP3(t, s, "POKERUSER", "shared-pass")
	wwe := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "pokeruser", "shared-pass")
	host.Task(8, 1, bitbuf.Int(bitbuf.U8, 0))
	// A quiet in-game lobby sends zero-length keepalives. Echo them and keep
	// the authenticated connection (and its later task transactions) alive.
	for range 2 {
		f := host.Exchange([]byte{0, 0, 0, 0})
		require.True(t, f.KeepAlive, "keepalive was not echoed")
	}

	info := pokerRoomFields()
	r := host.Task(5, 1, append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, info...)...)
	f := host.Exchange([]byte{0, 0, 0, 0})
	require.True(t, f.KeepAlive, "host disconnected during keepalive")

	count, _ := r.U32()
	id, _ := r.Field()
	key, _ := r.Field()
	require.EqualValues(t, 1, count, "room creation failed")
	require.Len(t, id.Bytes, 8, "room creation failed")
	require.Len(t, key.Bytes, 16, "room creation failed")
	_, code = titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("guest", "guest-pass")))
	require.EqualValues(t, 700, code, "guest signup")
	guest := titletest.OpenMMP3(t, s, "guest", "guest-pass")
	// Use the nine-field unfiltered query observed from the retail laptop.
	query := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 20)}
	for range 6 {
		query = append(query, bitbuf.Int(bitbuf.I32, 0x7fffffff))
	}
	query = append(query, bitbuf.Int(bitbuf.I32, 1))
	r = guest.Task(5, 5, query...)
	count, _ = r.U32()
	found, _ := r.Fields()
	require.EqualValues(t, 1, count, "WSOP search did not find room")
	require.Len(t, found, 23, "WSOP search did not find room")
	require.Equal(t, id.Bytes, found[1].Bytes, "WSOP search did not find room")
	r = wwe.Task(5, 1, 4, bitbuf.Int(bitbuf.U8, 0), id)
	count, _ = r.U32()
	require.Zero(t, count, "WSOP room crossed game boundary")
	_, err := db.ForGame(wsop2008.Key).Profile(context.Background(), auth.FoldedNameID([]byte("PokerUser")), "public")
	require.Error(t, err, "bootstrap created profile")
	host.Task(5, 3, bitbuf.Int(bitbuf.U8, 0), id)
	r = guest.Task(5, 4, bitbuf.Int(bitbuf.U8, 0), id)
	count, _ = r.U32()
	require.Zero(t, count, "room survived deletion")
}

func TestMMP3FriendsNotificationsMailboxAndIsolation(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	for _, name := range []string{"poker-a", "poker-b"} {
		_, code := titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup(name, "test-password")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	a, b := titletest.OpenMMP3(t, s, "poker-a", "test-password"), titletest.OpenMMP3(t, s, "poker-b", "test-password")
	aid, bid := auth.FoldedNameID([]byte("poker-a")), auth.FoldedNameID([]byte("poker-b"))
	contextField := bitbuf.Int(bitbuf.U8, 0)
	a.Task(8, 1, contextField)
	b.Task(8, 1, contextField)
	a.Task(9, 1, contextField, bitbuf.Int(bitbuf.U64, bid))
	push := b.Push()
	// Verified WSOP type-1 decoder: U32 type, U64 time/id, U32 flags,
	// bool, U64 sender, name, U16 length, optional blob.
	require.Len(t, push, 8, "friend request push: %v", push)
	require.EqualValues(t, bitbuf.U32, push[0].Type, "friend request push: %v", push)
	require.EqualValues(t, 1, push[0].Int, "friend request push: %v", push)
	require.Equal(t, aid, push[5].Int, "friend request push: %v", push)
	require.Equal(t, "poker-a", string(push[6].Bytes), "friend request push: %v", push)
	require.EqualValues(t, bitbuf.U16, push[7].Type, "friend request push: %v", push)
	require.Zero(t, push[7].Int, "friend request push: %v", push)
	id := push[2]
	requests, err := db.ForGame(svr2007.Key).FriendRequestsTo(context.Background(), bid)
	require.NoError(t, err, "friend request is not visible in every game")
	require.Len(t, requests, 1, "friend request is not visible in every game")
	require.Equal(t, aid, requests[0].UserID, "friend request is not visible in every game")
	r := b.Task(9, 19, contextField)
	count, _ := r.U32()
	fields, _ := r.Fields()
	require.EqualValues(t, 1, count, "missing pending friend request")
	require.Len(t, fields, 2, "missing pending friend request")
	require.Equal(t, aid, fields[0].Int, "missing pending friend request")
	r = b.Task(6, 1, contextField, bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 100), bitbuf.Int(bitbuf.Bool, 0), bitbuf.Int(bitbuf.Bool, 1))
	count, _ = r.U32()
	fields, _ = r.Fields()
	require.EqualValues(t, 1, count, "mailbox did not retain friend notification")
	require.Len(t, fields, 8, "mailbox did not retain friend notification")
	require.Equal(t, id.Int, fields[2].Int, "mailbox did not retain friend notification")
	// Retail WSOP accepts without acknowledging the original mailbox message.
	b.Task(9, 2, contextField, bitbuf.Int(bitbuf.U64, aid))
	accepted := a.Push()
	require.Len(t, accepted, 7, "friend acceptance notification invalid")
	require.EqualValues(t, 2, accepted[0].Int, "friend acceptance notification invalid")
	require.Equal(t, bid, accepted[5].Int, "friend acceptance notification invalid")
	// Repair already-stored notifications left by an older server as well.
	_, err = db.ForGame(wsop2008.Key).Enqueue(context.Background(), storage.Message{From: aid, To: bid, Type: 1})
	require.NoError(t, err)
	r = b.Task(6, 1, contextField, bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 100), bitbuf.Int(bitbuf.Bool, 0), bitbuf.Int(bitbuf.Bool, 1))
	count, _ = r.U32()
	require.Zero(t, count, "accepted friend request reappeared in mailbox")
	r = b.Task(9, 19, contextField)
	count, _ = r.U32()
	require.Zero(t, count, "accepted friend request remained pending")
	for _, item := range []struct {
		client *titletest.MMP3Client
		other  uint64
	}{{a, bid}, {b, aid}} {
		r = item.client.Task(9, 5, contextField)
		count, _ = r.U32()
		fields, _ = r.Fields()
		const invalid = "friend list or online presence invalid"
		require.EqualValues(t, 1, count, invalid)
		require.Len(t, fields, 3, invalid)
		require.Equal(t, item.other, fields[0].Int, invalid)
		require.EqualValues(t, bitbuf.Bool, fields[2].Type, invalid)
		require.EqualValues(t, 1, fields[2].Int, invalid)
	}
	// WSOP's type-5 decoder (0x348610) reads the sender, an eight-byte session blob
	// and a U16 data length; task 9 accepts, then matchmaking task 4 resolves it.
	r = a.Task(5, 1, append([]bitbuf.Field{contextField}, pokerRoomFields()...)...)
	count, _ = r.U32()
	roomID, _ := r.Field()
	require.EqualValues(t, 1, count, "inviter room creation failed")
	require.Len(t, roomID.Bytes, 8, "inviter room creation failed")
	a.Task(9, 8, contextField, bitbuf.Int(bitbuf.U64, bid), roomID)
	invitation := b.Push()
	require.Len(t, invitation, 9, "game invitation notification: %v", invitation)
	require.EqualValues(t, 5, invitation[0].Int, "game invitation notification: %v", invitation)
	require.Equal(t, aid, invitation[5].Int, "game invitation notification: %v", invitation)
	require.EqualValues(t, bitbuf.Blob, invitation[7].Type, "game invitation notification: %v", invitation)
	require.Equal(t, roomID.Bytes, invitation[7].Bytes, "game invitation notification: %v", invitation)
	require.EqualValues(t, bitbuf.U16, invitation[8].Type, "game invitation notification: %v", invitation)
	require.Zero(t, invitation[8].Int, "game invitation notification: %v", invitation)
	// Clicking Invite again must not create another pending notification.
	a.Task(9, 8, contextField, bitbuf.Int(bitbuf.U64, bid), roomID)
	inbox, err := db.ForGame(wsop2008.Key).Inbox(context.Background(), bid, nil, 0, 100)
	require.NoError(t, err, "repeated invitation was not deduplicated")
	require.Len(t, inbox, 1, "repeated invitation was not deduplicated")
	require.Equal(t, invitation[2].Int, inbox[0].ID, "repeated invitation was not deduplicated")
	b.Task(9, 9, contextField, bitbuf.Int(bitbuf.U64, aid))
	answer := a.Push()
	require.Len(t, answer, 7, "invitation acceptance notification: %v", answer)
	require.EqualValues(t, 6, answer[0].Int, "invitation acceptance notification: %v", answer)
	require.Equal(t, bid, answer[5].Int, "invitation acceptance notification: %v", answer)
	inbox, err = db.ForGame(wsop2008.Key).Inbox(context.Background(), bid, nil, 0, 100)
	require.NoError(t, err, "accepted invitation remained in mailbox")
	require.Empty(t, inbox, "accepted invitation remained in mailbox")
	// Repeated acceptance or invitation to the same accepted table is a no-op.
	b.Task(9, 9, contextField, bitbuf.Int(bitbuf.U64, aid))
	a.Task(9, 8, contextField, bitbuf.Int(bitbuf.U64, bid), roomID)
	b.Task(8, 1, contextField)
	require.Empty(t, a.Pushes, "repeated invitation/answer emitted another push")
	require.Empty(t, b.Pushes, "repeated invitation/answer emitted another push")
	r = a.Task(6, 1, contextField, bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 100), bitbuf.Int(bitbuf.Bool, 0), bitbuf.Int(bitbuf.Bool, 1))
	count, _ = r.U32()
	fields, _ = r.Fields()
	const misaligned = "friend/invitation answers misaligned in mailbox"
	require.EqualValues(t, 2, count, misaligned)
	require.Len(t, fields, 14, misaligned)
	require.EqualValues(t, 2, fields[0].Int, misaligned)
	require.EqualValues(t, bitbuf.U32, fields[7].Type, misaligned)
	require.EqualValues(t, 6, fields[7].Int, misaligned)
	r = b.Task(5, 4, contextField, invitation[7])
	count, _ = r.U32()
	fields, _ = r.Fields()
	require.EqualValues(t, 1, count, "invitation did not resolve the hosted room")
	require.Len(t, fields, 23, "invitation did not resolve the hosted room")
	require.Equal(t, roomID.Bytes, fields[1].Bytes, "invitation did not resolve the hosted room")
	// A different table may be invited immediately; rejecting it also clears
	// the mailbox without requiring a separate message acknowledgement.
	r = a.Task(5, 1, append([]bitbuf.Field{contextField}, pokerRoomFields()...)...)
	_, _ = r.U32()
	nextRoom, _ := r.Field()
	a.Task(9, 8, contextField, bitbuf.Int(bitbuf.U64, bid), nextRoom)
	nextInvite := b.Push()
	require.Equal(t, nextRoom.Bytes, nextInvite[7].Bytes, "new table invitation was incorrectly suppressed")
	b.Task(9, 10, contextField, bitbuf.Int(bitbuf.U64, aid))
	rejected := a.Push()
	require.Len(t, rejected, 7, "invitation rejection notification invalid")
	require.EqualValues(t, 7, rejected[0].Int, "invitation rejection notification invalid")
	inbox, err = db.ForGame(wsop2008.Key).Inbox(context.Background(), bid, nil, 0, 100)
	require.NoError(t, err, "rejected invitation remained pending")
	require.Empty(t, inbox, "rejected invitation remained pending")
	b.Conn.Close()
	offline := a.Push()
	require.Len(t, offline, 7, "missing offline presence")
	require.EqualValues(t, 10, offline[0].Int, "missing offline presence")
	require.Equal(t, bid, offline[5].Int, "missing offline presence")
}

func TestMMP3PokerRankingsAndGameIsolation(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	for _, name := range []string{"rank-a", "rank-b"} {
		_, code := titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup(name, "test-password")))
		require.EqualValues(t, 700, code, "signup failed")
	}
	a, b := titletest.OpenMMP3(t, s, "rank-a", "test-password"), titletest.OpenMMP3(t, s, "rank-b", "test-password")
	aid, bid := auth.FoldedNameID([]byte("rank-a")), auth.FoldedNameID([]byte("rank-b"))
	zero := bitbuf.Int(bitbuf.U8, 0)
	for _, item := range []struct {
		client *titletest.MMP3Client
		score  uint64
	}{{a, 125}, {b, 250}} {
		item.client.Task(4, 1, zero, zero, bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.I64, item.score))
	}
	// The client's list reader consumes count, total, then exactly four fields/row.
	r := a.Task(4, 5, zero, bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 25))
	count, _ := r.U32()
	total, _ := r.U32()
	f, _ := r.Fields()
	require.EqualValues(t, 2, count, "ranking order/format: %v", f)
	require.EqualValues(t, 2, total, "ranking order/format: %v", f)
	require.Len(t, f, 8, "ranking order/format: %v", f)
	require.Equal(t, bid, f[0].Int, "ranking order/format: %v", f)
	require.EqualValues(t, bitbuf.I64, f[1].Type, "ranking order/format: %v", f)
	require.EqualValues(t, 250, f[1].Int, "ranking order/format: %v", f)
	require.EqualValues(t, 1, f[2].Int, "ranking order/format: %v", f)
	require.Equal(t, "rank-b", string(f[3].Bytes), "ranking order/format: %v", f)
	require.Equal(t, aid, f[4].Int, "ranking order/format: %v", f)
	require.EqualValues(t, 2, f[6].Int, "ranking order/format: %v", f)
	r = a.Task(4, 3, zero, bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.U64, aid))
	count, _ = r.U32()
	total, _ = r.U32()
	f, _ = r.Fields()
	require.EqualValues(t, 1, count, "individual ranking incorrect")
	require.EqualValues(t, 2, total, "individual ranking incorrect")
	require.Len(t, f, 4, "individual ranking incorrect")
	require.Equal(t, aid, f[0].Int, "individual ranking incorrect")
	require.EqualValues(t, 2, f[2].Int, "individual ranking incorrect")
	statsTotal, err := db.ForGame(svr2007.Key).StatsTotal(context.Background(), 8)
	require.NoError(t, err, "poker ranking crossed game boundary")
	require.Zero(t, statsTotal, "poker ranking crossed game boundary")
	// A zero-valued end-of-game submission is a real row, not a missing result.
	a.Task(4, 1, zero, zero, bitbuf.Int(bitbuf.I32, 11), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.I64, 0))
	r = a.Task(4, 5, zero, bitbuf.Int(bitbuf.I32, 11), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 25))
	count, _ = r.U32()
	r.U32()
	f, _ = r.Fields()
	require.EqualValues(t, 1, count, "zero score was not stored")
	require.Len(t, f, 4, "zero score was not stored")
	require.Zero(t, f[1].Int, "zero score was not stored")
}
