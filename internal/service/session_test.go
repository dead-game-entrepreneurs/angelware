package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
)

// A login reads the account, then issues a ticket; a deletion deletes, then
// revokes. Both hold the user's lock, so neither runs inside the other.
func TestUserLockSerializesOneUser(t *testing.T) {
	r := NewSessions()
	unlock := r.LockUser(7)
	r.LockUser(8)() // another user is not held up
	got := make(chan struct{})
	go func() { r.LockUser(7)(); close(got) }()
	select {
	case <-got:
		require.FailNow(t, "a second holder got the lock")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	<-got
	r.mu.Lock()
	defer r.mu.Unlock()
	assert.Empty(t, r.users, "idle locks are forgotten")
}

type revokingApp struct {
	sessions *Sessions
	user     uint64
	opened   bool
}

func (a *revokingApp) Open(context.Context, Client) GatewayHandler {
	a.opened = true
	a.sessions.RevokeUser(a.user) // the account is deleted while the runtime opens
	return diagnosticHandler{}
}

func firstTask(t *testing.T, key []byte) frame.Frame {
	payload := bitbuf.NewWriter(true).U8(1).U8(0).U8(1).U8(0).Bytes()
	body := binary.LittleEndian.AppendUint32(nil, frame.Magic)
	body = append(append(body, uint8(6)), payload...)
	body = append(body, make([]byte, (8-len(body)%8)%8)...)
	ct, err := dwcrypto.Encrypt(key, dwcrypto.SeedIV(9), body)
	require.NoError(t, err)
	return frame.Frame{Encrypted: true, Seed: 9, Payload: ct}
}

// A deletion either revokes the ticket before the runtime opens or finds the
// connection registered; one landing in between must still close it.
func TestRevocationWhileOpeningClosesTheConnection(t *testing.T) {
	sessions := NewSessions()
	sess, ticket := sessions.Issue("test", 1, 7, "player", frame.Legacy)
	server, client := net.Pipe()
	defer client.Close()
	app := &revokingApp{sessions: sessions, user: 7}
	c := &link{gw: &Gateway{Sessions: sessions}, conn: server, app: app, sess: sess, ticket: bytes.Clone(ticket),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), out: make(chan outbound, outQueue), done: make(chan struct{})}
	err := c.handle(context.Background(), firstTask(t, sess.Key))
	require.ErrorContains(t, err, "revoked while opening")
	require.True(t, app.opened)
	_, err = client.Read(make([]byte, 1))
	require.Error(t, err, "the connection was closed")
}
