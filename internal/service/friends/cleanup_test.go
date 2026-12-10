package friends

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/princebyyourlogic/angelware/internal/service"
	"github.com/princebyyourlogic/angelware/internal/storage"
)

// stallingMail's Clear waits for release, or its context when release is nil.
type stallingMail struct {
	clears  atomic.Int32
	release chan struct{}
}

func (*stallingMail) Notify(context.Context, storage.Message) {}
func (m *stallingMail) Clear(ctx context.Context, _, _ uint64, _ uint32) error {
	m.clears.Add(1)
	select {
	case <-m.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// liveStore fails friend lookups made with an expired context.
type liveStore struct{ *storage.Memory }

func (s liveStore) Friends(ctx context.Context, user uint64) ([]storage.Contact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Memory.Friends(ctx, user)
}

type quietClient struct{ sess service.Session }

func (c quietClient) Session() service.Session { return c.sess }
func (quietClient) RemoteAddr() net.Addr       { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 3074} }
func (quietClient) Log() *slog.Logger          { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func (quietClient) Send(uint8, []byte) error   { return nil }
func (quietClient) TrySend(uint8, []byte) bool { return true }
func (quietClient) Close() error               { return nil }

// A stalled store gives up the invitation lock at the timeout, stops clearing,
// and the offline announcement still runs with a live context.
func TestStalledInvitationCleanupTimesOutAndStillAnnounces(t *testing.T) {
	saved := cleanupTimeout
	cleanupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { cleanupTimeout = saved })
	ctx := context.Background()
	st := liveStore{storage.NewMemory()}
	require.NoError(t, st.AddFriendship(ctx, 1, 2))
	var pushed atomic.Int32
	rt := &service.Runtime{Key: "test", Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Presence: service.NewPresence(),
		Push: func(*service.Conn, storage.Message) { pushed.Add(1) }}
	m := &stallingMail{}
	s := New(rt, m, Options{})
	s.invites[[2]uint64{1, 2}] = invite{session: make([]byte, 8)}
	s.invites[[2]uint64{1, 3}] = invite{session: make([]byte, 8)}

	friend := rt.Open(ctx, quietClient{service.Session{UserID: 2, Name: "friend"}})
	defer friend.Close(ctx)
	host := rt.Open(ctx, quietClient{service.Session{UserID: 1, Name: "host"}})
	pushed.Store(0)
	done := make(chan struct{})
	go func() { host.Close(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "cleanup did not give up the lock")
	}
	assert.EqualValues(t, 1, m.clears.Load(), "clearing stops after the first timeout")
	assert.Empty(t, s.invites, "the host's invitations are withdrawn")
	assert.EqualValues(t, 1, pushed.Load(), "the friend still hears the host went offline")
	require.True(t, s.acquire(ctx), "the lock is free again")
	s.release()
}

// Another holder keeps the invitation lock: cleanup stops waiting at the
// timeout and retries, withdrawing the invitations once the lock is free.
func TestInvitationCleanupGivesUpABusyLock(t *testing.T) {
	saved := cleanupTimeout
	cleanupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { cleanupTimeout = saved })
	ctx := context.Background()
	rt := &service.Runtime{Key: "test", Store: storage.NewMemory(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Presence: service.NewPresence()}
	m := &stallingMail{}
	s := New(rt, m, Options{})
	s.invites[[2]uint64{1, 2}] = invite{session: make([]byte, 8)}
	m.release = make(chan struct{})
	close(m.release)
	require.True(t, s.acquire(ctx))
	done := make(chan struct{})
	go func() { s.withdrawInvitations(ctx, 1, 0); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "cleanup waited past its timeout for the lock")
	}
	assert.Zero(t, m.clears.Load())
	assert.Len(t, s.invites, 1, "nothing withdrawn while the lock is held")
	s.release()
	require.Eventually(t, func() bool {
		require.True(t, s.acquire(ctx))
		defer s.release()
		return len(s.invites) == 0
	}, 2*time.Second, 10*time.Millisecond, "the retry withdraws the invitations")
	assert.EqualValues(t, 1, m.clears.Load())
}
