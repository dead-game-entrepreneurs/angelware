package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/princebyyourlogic/angelware/internal/protocol/bitbuf"
	"github.com/princebyyourlogic/angelware/internal/protocol/dwcrypto"
	"github.com/princebyyourlogic/angelware/internal/protocol/frame"
)

// A login reads the account, then issues a ticket. A deletion between the two
// must leave no ticket behind.
func TestRevocationDuringLoginIssuesNoTicket(t *testing.T) {
	r := NewSessions()
	mark := r.Mark()
	r.RevokeUser(7)
	_, ticket, ok := r.IssueSince(mark, "test", 1, 7, "gone", frame.Legacy)
	assert.False(t, ok)
	assert.Nil(t, ticket)
	_, _, ok = r.IssueSince(mark, "test", 1, 8, "other", frame.Legacy)
	assert.True(t, ok, "other players are unaffected")
	_, ticket, ok = r.IssueSince(r.Mark(), "test", 1, 7, "again", frame.Legacy)
	require.True(t, ok, "a login that starts after the deletion (a new account) gets a ticket")
	_, ok = r.Redeem(ticket)
	assert.True(t, ok)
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
