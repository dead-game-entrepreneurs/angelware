package friends_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

type client struct{ sess service.Session }

func (c client) Session() service.Session { return c.sess }
func (client) RemoteAddr() net.Addr       { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 3074} }
func (client) Log() *slog.Logger          { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func (client) Send(uint8, []byte) error   { return nil }
func (client) TrySend(uint8, []byte) bool { return true }
func (client) Close() error               { return nil }

// mail keeps pending invitations; once armed, its next Clear waits for release.
type mail struct {
	mu       sync.Mutex
	invites  map[[2]uint64][]byte // (to, from) -> session
	armed    bool
	clearing chan struct{}
	release  chan struct{}
}

func (m *mail) Notify(_ context.Context, msg storage.Message) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invites[[2]uint64{msg.To, msg.From}] = msg.Data
}

func (m *mail) Clear(_ context.Context, to, from uint64, typ uint32) error {
	m.mu.Lock()
	wait := m.armed
	m.armed = false
	m.mu.Unlock()
	if wait {
		close(m.clearing)
		<-m.release
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if typ == mailbox.Invite {
		delete(m.invites, [2]uint64{to, from})
	}
	return nil
}

func inviteTask(t *testing.T, to uint64, session byte) service.Task {
	args, err := bitbuf.NewReader(bitbuf.NewWriter(true).Fields([]bitbuf.Field{
		bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.U64, to), bitbuf.Bytes(bitbuf.Blob, []byte{session, 0, 0, 0, 0, 0, 0, 0}),
	}).Bytes())
	require.NoError(t, err)
	return service.Task{Service: service.Friends, ID: friends.Invite, Args: args}
}

// A player reconnects while their old connection is still withdrawing its
// invitations: the new invitation must survive the old connection's cleanup.
func TestClosingConnectionKeepsReplacementInvitation(t *testing.T) {
	ctx := context.Background()
	rt := &service.Runtime{Key: "test", Store: storage.NewMemory(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Presence: service.NewPresence()}
	m := &mail{invites: map[[2]uint64][]byte{}, clearing: make(chan struct{}), release: make(chan struct{})}
	f := friends.New(rt, m, friends.Options{})
	host := client{service.Session{UserID: 1, Name: "host"}}

	old := rt.Open(ctx, host).(*service.Conn)
	f.Handle(ctx, old, inviteTask(t, 2, 0xaa))
	m.mu.Lock()
	m.armed = true
	m.mu.Unlock()

	closed := make(chan struct{})
	go func() { old.Close(ctx); close(closed) }()
	<-m.clearing // the old close is withdrawing invitation 0xaa
	replacement := rt.Open(ctx, host).(*service.Conn)
	invited := make(chan struct{})
	go func() { f.Handle(ctx, replacement, inviteTask(t, 2, 0xbb)); close(invited) }()
	select {
	case <-invited:
	case <-time.After(100 * time.Millisecond): // waiting for the old close, as it should
	}
	close(m.release)
	<-closed
	<-invited

	m.mu.Lock()
	defer m.mu.Unlock()
	require.Equal(t, []byte{0xbb, 0, 0, 0, 0, 0, 0, 0}, m.invites[[2]uint64{2, 1}], "the replacement's invitation survives")
}
