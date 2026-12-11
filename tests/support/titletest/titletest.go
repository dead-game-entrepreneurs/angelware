// Package titletest plays the console's side of the shared auth/gateway port
// against titles assembled the way internal/server serves them.
package titletest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/server"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

// SignupKey is the fixed key the SDK encrypts account creation blocks with.
var SignupKey = append(bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, 4), make([]byte, 8)...)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// NewTCP serves SvR 2007 alone over one memory store.
func NewTCP(t testing.TB, mode auth.Mode) (*server.TCP, *storage.Memory) {
	t.Helper()
	log := discard()
	st, sessions := storage.NewMemory(), service.NewSessions()
	r, err := svr2007.Definition().Build(title.Env{Info: svr2007.Definition().Info, Store: st, Sessions: sessions, Presence: service.NewPresence(), AuthMode: mode, Log: log})
	require.NoError(t, err)
	return &server.TCP{
		Auth:  map[uint32]*auth.Service{svr2007.TitleID: r.Auth},
		Lobby: &service.Gateway{Sessions: sessions, Applications: map[string]service.Application{svr2007.Key: r.Lobby}}, Log: log,
	}, st
}

// MultiTCP serves every TCP title on one port with shared sessions, presence
// and database, each title on its own game-scoped store.
func MultiTCP(t testing.TB) (*server.TCP, *storage.MemoryDB) {
	t.Helper()
	return MultiTCPWithLog(t, discard())
}

// MultiTCPWithLog is MultiTCP logging to log.
func MultiTCPWithLog(t testing.TB, log *slog.Logger) (*server.TCP, *storage.MemoryDB) {
	t.Helper()
	sessions := service.NewSessions()
	db := storage.NewMemoryDB()
	presence := service.NewPresence()
	tcp := &server.TCP{Auth: map[uint32]*auth.Service{}, Lobby: &service.Gateway{Sessions: sessions, Applications: map[string]service.Application{}}, Log: log}
	for _, d := range []title.Definition{svr2007.Definition(), outrun2006.Definition(), familyfeud.Definition(), wsop2008.Definition(), stacked.Definition()} {
		r, err := d.Build(title.Env{Info: d.Info, Store: db.ForGame(d.Info.Key), Sessions: sessions, Presence: presence, AuthMode: auth.Verify, Log: log})
		require.NoError(t, err)
		tcp.Auth[d.Info.TitleIDs[0]] = r.Auth
		tcp.Lobby.Applications[d.Info.Key] = r.Lobby
	}
	return tcp, db
}

// Client plays the console's side of one legacy-framed connection. A reader
// goroutine sorts incoming frames into replies and pushes (gateway message 2).
type Client struct {
	Conn         net.Conn
	Pushes       chan frame.Frame
	SignedStatus bool // the title's SDK sends I32 task status codes
	// Hello is the gateway hello the client sent: the ticket travels in it
	// in the clear, as a network observer would see it.
	Hello []byte

	t       testing.TB
	replies chan frame.Frame
	key     []byte
	seed    uint32
}

// Dial connects a client to s over an in-memory pipe.
func Dial(t testing.TB, s *server.TCP) *Client {
	a, b := net.Pipe()
	go s.ServeConn(context.Background(), b)
	t.Cleanup(func() { a.Close() })
	c := &Client{t: t, Conn: a, replies: make(chan frame.Frame, 16), Pushes: make(chan frame.Frame, 16)}
	go func() {
		r := bufio.NewReader(a)
		for {
			f, err := frame.Read(r)
			if err != nil {
				close(c.replies)
				return
			}
			if !f.Encrypted && f.Type == 2 {
				c.Pushes <- f
			} else {
				c.replies <- f
			}
		}
	}()
	return c
}

// RoundTrip writes out and waits for the next reply.
func (c *Client) RoundTrip(out []byte) frame.Frame {
	c.t.Helper()
	_, err := c.Conn.Write(out)
	require.NoError(c.t, err)
	select {
	case f, ok := <-c.replies:
		require.True(c.t, ok, "connection closed")
		return f
	case <-time.After(2 * time.Second):
		require.FailNow(c.t, "no reply")
	}
	return frame.Frame{}
}

// Push waits for the next pushed mailbox message and returns its fields.
func (c *Client) Push() []bitbuf.Field {
	c.t.Helper()
	select {
	case f := <-c.Pushes:
		r, _ := bitbuf.NewReader(f.Payload)
		fs, err := r.Fields()
		require.NoError(c.t, err)
		return fs
	case <-time.After(2 * time.Second):
		require.FailNow(c.t, "no push")
	}
	return nil
}

// Task sends an encrypted lobby task and returns the reply's typed reader after
// the echoed task id.
func (c *Client) Task(service, slot, id uint8, args ...bitbuf.Field) *bitbuf.Reader {
	c.t.Helper()
	r, code := c.TaskStatus(service, slot, id, args...)
	require.Zero(c.t, code, "reply error %d", code)
	echoed, _ := r.U8()
	require.Equal(c.t, id, echoed, "reply echoes task %d, want %d", echoed, id)
	return r
}

// TaskStatus sends a task and returns the reply after its error code.
func (c *Client) TaskStatus(service, slot, id uint8, args ...bitbuf.Field) (*bitbuf.Reader, uint32) {
	c.t.Helper()
	f := c.RoundTrip(c.TaskFrame(service, slot, id, args...))
	r, _ := bitbuf.NewReader(f.Payload)
	gotSlot, _ := r.U8()
	r.U8()
	require.EqualValues(c.t, 1, f.Type, "reply type %d slot %d", f.Type, gotSlot)
	require.Equal(c.t, slot, gotSlot, "reply type %d slot %d", f.Type, gotSlot)
	status, err := r.Field()
	want := uint8(bitbuf.U32)
	if c.SignedStatus {
		want = bitbuf.I32
	}
	require.NoError(c.t, err, "invalid status type")
	require.Equal(c.t, want, status.Type, "invalid status type: got %d want %d", status.Type, want)
	return r, uint32(status.Int)
}

// TaskFrame encrypts a lobby task under the session key without sending it.
func (c *Client) TaskFrame(service, slot, id uint8, args ...bitbuf.Field) []byte {
	payload := bitbuf.NewWriter(true).U8(slot).U8(0).U8(id).Fields(args).Raw(make([]byte, 4)).Bytes()
	body := binary.LittleEndian.AppendUint32(nil, frame.Magic)
	body = append(append(body, service), payload...)
	body = append(body, make([]byte, (8-len(body)%8)%8)...)
	ct, _ := dwcrypto.Encrypt(c.key, dwcrypto.SeedIV(c.seed), body)
	out := binary.LittleEndian.AppendUint16(nil, uint16(len(ct)+5))
	out = binary.LittleEndian.AppendUint32(append(out, 1), c.seed)
	c.seed++
	return append(out, ct...)
}

// Fetch reads the mailbox (service 6 task 1) and returns each message's fields.
func (c *Client) Fetch(slot uint8) [][]bitbuf.Field {
	c.t.Helper()
	r := c.Task(6, slot, 1, U8(0), bitbuf.Int(bitbuf.U32, 0), bitbuf.Int(bitbuf.U32, 20),
		bitbuf.Int(bitbuf.Bool, 1), bitbuf.Int(bitbuf.Bool, 1))
	n, _ := r.U32()
	all, err := r.Fields()
	require.NoError(c.t, err)
	var msgs [][]bitbuf.Field
	for i := 0; i < int(n); i++ {
		// header (5) + sender (2), then per type; a u16 length of 0 has no blob after it.
		size := 7
		switch t := all[0].Int; {
		case t == 1:
			size = 8
			if all[7].Int > 0 {
				size = 9
			}
		case t >= 5 && t <= 7:
			size = 9
			if all[8].Int > 0 {
				size = 10
			}
		case t >= 8:
			size = 8
		}
		msgs = append(msgs, all[:size])
		all = all[size:]
	}
	return msgs
}

// U8 and U64 are typed task arguments.
func U8(v uint64) bitbuf.Field  { return bitbuf.Int(bitbuf.U8, v) }
func U64(v uint64) bitbuf.Field { return bitbuf.Int(bitbuf.U64, v) }

// Signup builds a SvR 2007 account creation request (auth message 0).
func Signup(name, password string) []byte { return SignupFor(svr2007.TitleID, name, password) }

// SignupFor builds an account creation request for title.
func SignupFor(title uint32, name, password string) []byte {
	block := append([]byte{0xde, 0xad, 0xbd, 0xef}, make([]byte, 64)...)
	copy(block[4:], name)
	block = append(block, dwcrypto.Tiger([]byte(password))...)
	block = append(block, make([]byte, 0x60-len(block))...)
	enc, _ := dwcrypto.Encrypt(SignupKey, dwcrypto.SeedIV(77), block)
	w := bitbuf.NewWriter(false).U32(77).U32(title).Raw(make([]byte, 8)).Raw(enc)
	return frame.Plain(0x00, w.Bytes())
}

// Login builds a SvR 2007 login request (auth message 0x0A).
func Login(name string) []byte { return LoginFor(svr2007.TitleID, name) }

// LoginFor builds a login request for title.
func LoginFor(title uint32, name string) []byte {
	id := binary.LittleEndian.AppendUint64(nil, dwcrypto.UserID([]byte(name)))
	return frame.Plain(0x0A, bitbuf.NewWriter(false).U32(5).U32(title).Raw(id).Bytes())
}

// Status reads an auth reply's status code and returns the rest of the payload.
func Status(t testing.TB, f frame.Frame) (*bitbuf.Reader, uint32) {
	r, _ := bitbuf.NewReader(f.Payload)
	code, err := r.U32()
	require.NoError(t, err)
	return r, code
}

// LoginGateway logs in to SvR 2007 like the console and returns a gateway client.
func LoginGateway(t testing.TB, s *server.TCP, name, password string) *Client {
	return LoginGatewayFor(t, s, svr2007.TitleID, name, password)
}

// LoginGatewayFor logs in to title like the console and returns a gateway client.
func LoginGatewayFor(t testing.TB, s *server.TCP, title uint32, name, password string) *Client {
	reply := Dial(t, s).RoundTrip(LoginFor(title, name))
	r, code := Status(t, reply)
	require.EqualValues(t, 0x0B, reply.Type, "login reply type %#x status %d", reply.Type, code)
	require.EqualValues(t, 700, code, "login reply type %#x status %d", reply.Type, code)
	seed, _ := r.U32()
	enc, _ := r.Raw(0x80)
	ticket, _ := r.Raw(0x80)
	// The console decrypts with its own Tiger(password) and checks the magic.
	block, err := dwcrypto.Decrypt(dwcrypto.Tiger([]byte(password)), dwcrypto.SeedIV(seed), enc)
	require.NoError(t, err, "ticket block did not decrypt")
	require.Equal(t, []byte{0xde, 0xad, 0xbd, 0xef}, block[:4], "ticket block did not decrypt: %x", block[:8])
	require.Equal(t, title, binary.LittleEndian.Uint32(block[9:13]), "ticket carries wrong game title")
	g := Dial(t, s)
	g.key = block[97:121]
	hello := bitbuf.NewWriter(false).U32(binary.LittleEndian.Uint32(block[5:])).U32(seed).Raw(ticket)
	g.Hello = frame.Plain(service.MsgHello, hello.Bytes())
	_, err = g.Conn.Write(g.Hello)
	require.NoError(t, err)
	return g
}

// WaitClosed fails the test unless the server closes the connection soon.
func (c *Client) WaitClosed() {
	c.t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-c.replies:
			if !ok {
				return
			}
		case <-deadline:
			require.Fail(c.t, "server kept the connection open")
		}
	}
}

// GuestGateway signs in to Family Feud anonymously and returns the gateway
// client with the session its ticket redeems to.
func GuestGateway(t testing.TB, s *server.TCP) (*Client, service.Session) {
	t.Helper()
	// Reusing a seed must still yield different temporary identities and keys.
	reply := Dial(t, s).RoundTrip(frame.Plain(0x10, bitbuf.NewWriter(false).U32(42).U32(familyfeud.TitleID).Bytes()))
	r, code := Status(t, reply)
	require.EqualValues(t, 0x11, reply.Type, "guest reply type=%x status=%d", reply.Type, code)
	require.EqualValues(t, 700, code, "guest reply type=%x status=%d", reply.Type, code)
	seed, err := r.U32()
	require.NoError(t, err, "invalid guest reply seed")
	require.Zero(t, seed, "invalid guest reply seed")
	block, err := r.Raw(128)
	require.NoError(t, err, "invalid guest auth ticket")
	require.Equal(t, []byte{0xde, 0xad, 0xbd, 0xef}, block[:4], "invalid guest auth ticket")
	require.Equal(t, familyfeud.TitleID, binary.LittleEndian.Uint32(block[9:13]), "invalid guest auth ticket")
	ticket, err := r.Raw(128)
	require.NoError(t, err)
	sess, ok := s.Lobby.Sessions.Redeem(ticket)
	const unbound = "guest ticket did not bind identity, game and session key"
	require.True(t, ok, unbound)
	require.True(t, sess.Guest, unbound)
	require.Equal(t, familyfeud.Key, sess.Game, unbound)
	require.NotZero(t, sess.UserID, unbound)
	require.Equal(t, sess.UserID, binary.LittleEndian.Uint64(block[17:25]), unbound)
	require.Equal(t, sess.Key, block[97:121], unbound)
	g := Dial(t, s)
	g.key = block[97:121]
	hello := bitbuf.NewWriter(false).U32(binary.LittleEndian.Uint32(block[5:9])).U32(seed).Raw(ticket)
	_, err = g.Conn.Write(frame.Plain(service.MsgHello, hello.Bytes()))
	require.NoError(t, err)
	return g, sess
}
