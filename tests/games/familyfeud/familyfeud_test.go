package familyfeud_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

func familyRoom() []bitbuf.Field {
	return []bitbuf.Field{
		bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)),
		bitbuf.Int(bitbuf.I32, 2), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0),
		bitbuf.Bytes(bitbuf.String, []byte("Test Family")), bitbuf.Int(bitbuf.I32, 5), bitbuf.Int(bitbuf.I32, 101),
	}
}

func TestFamilyFeudGuestLoginRoomsAndIsolation(t *testing.T) {
	s, db := titletest.MultiTCP(t)
	host, a := titletest.GuestGateway(t, s)
	guest, b := titletest.GuestGateway(t, s)
	const shared = "anonymous clients share identity or credentials"
	require.NotEqual(t, a.UserID, b.UserID, shared)
	require.NotEqual(t, a.Key, b.Key, shared)
	require.NotEqual(t, a.Token, b.Token, shared)
	for _, sess := range []service.Session{a, b} {
		_, err := db.ForGame(familyfeud.Key).Account(context.Background(), sess.UserID)
		require.ErrorIs(t, err, storage.ErrNotFound, "anonymous login persisted a password account")
	}
	query := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 2), bitbuf.Int(bitbuf.I32, 20), bitbuf.Int(bitbuf.I32, 1)}
	n, _ := guest.Task(5, 0, 5, query...).U32()
	require.Zero(t, n, "initial search was not empty")
	info := familyRoom()
	r := host.Task(5, 0, 1, append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, info...)...)
	n, _ = r.U32()
	id, _ := r.Field()
	key, _ := r.Field()
	require.EqualValues(t, 1, n, "create did not return room ID and key")
	require.Len(t, id.Bytes, 8, "create did not return room ID and key")
	require.Len(t, key.Bytes, 16, "create did not return room ID and key")
	r = guest.Task(5, 1, 5, query...)
	n, _ = r.U32()
	fields, err := r.Fields()
	const layout = "search did not return the Family Feud room layout"
	require.NoError(t, err, layout)
	require.EqualValues(t, 1, n, layout)
	require.Len(t, fields, 10, layout)
	require.Equal(t, id.Bytes, fields[1].Bytes, layout)
	require.Equal(t, key.Bytes, fields[2].Bytes, layout)
	require.Equal(t, "Test Family", string(fields[7].Bytes), layout)
	_, code := guest.TaskStatus(8, 0, 1)
	require.NotZero(t, code, "guest enabled an unregistered profile service")
	_, code = titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, "family-test", "secret")))
	require.EqualValues(t, 700, code, "WWE signup")
	for _, title := range []uint32{svr2007.TitleID, outrun2006.TitleID} {
		other := titletest.LoginGatewayFor(t, s, title, "family-test", "secret")
		n, _ := other.Task(5, 0, 4, bitbuf.Int(bitbuf.U8, 0), id).U32()
		require.Zero(t, n, "another title retrieved Family Feud's room/key")
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(frame.Plain(0x10, bitbuf.NewWriter(false).U32(42).U32(title).Bytes())))
		require.NotEqualValues(t, 700, code, "anonymous login bypassed a password title")
	}
	info[1], info[2], info[4] = id, key, bitbuf.Int(bitbuf.I32, 2)
	host.Task(5, 0, 2, append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, info...)...)
	n, _ = guest.Task(5, 0, 5, query...).U32()
	require.Zero(t, n, "full room appeared in public-open search")
	// A guest cannot delete another connection's room.
	guest.Task(5, 0, 3, bitbuf.Int(bitbuf.U8, 0), id)
	n, _ = guest.Task(5, 0, 4, bitbuf.Int(bitbuf.U8, 0), id).U32()
	require.EqualValues(t, 1, n, "guest deleted the host's room")
	host.Task(5, 0, 3, bitbuf.Int(bitbuf.U8, 0), id)
	n, _ = guest.Task(5, 0, 4, bitbuf.Int(bitbuf.U8, 0), id).U32()
	require.Zero(t, n, "deleted room remained visible")
}

func TestMalformedGuestAuthCannotIssueTickets(t *testing.T) {
	s, _ := titletest.MultiTCP(t)
	for _, payload := range [][]byte{
		bitbuf.NewWriter(false).U32(42).Bytes(),
		bitbuf.NewWriter(true).U32(42).U32(familyfeud.TitleID).Bytes(),
		bitbuf.NewWriter(false).U32(42).U32(familyfeud.TitleID).U8(1).Bytes(),
	} {
		a, b := net.Pipe()
		go s.ServeConn(context.Background(), b)
		a.SetDeadline(time.Now().Add(time.Second))
		_, err := a.Write(frame.Plain(0x10, payload))
		require.NoError(t, err)
		_, err = frame.Read(bufio.NewReader(a))
		require.Equal(t, io.EOF, err, "malformed guest request returned a ticket: %v", err)
		a.Close()
	}
}
