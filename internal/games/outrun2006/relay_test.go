package outrun2006

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006/peer"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

type relayTestClient struct{ value service.Session }

func (c relayTestClient) Session() service.Session { return c.value }

func (relayTestClient) RemoteAddr() net.Addr {
	return net.UDPAddrFromAddrPort(netip.MustParseAddrPort("192.0.2.1:1234"))
}
func (relayTestClient) Log() *slog.Logger          { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func (relayTestClient) Send(uint8, []byte) error   { return nil }
func (relayTestClient) TrySend(uint8, []byte) bool { return true }
func (relayTestClient) Close() error               { return nil }

type noopLobby struct{}

func (noopLobby) Open(context.Context, service.Client) service.GatewayHandler { return noopHandler{} }

type noopHandler struct{}

func (noopHandler) Handle(context.Context, service.Task) []byte { return nil }
func (noopHandler) Close(context.Context)                       {}
func TestNativeTokenRequiresEncryptedTaskAndRevokesOnClose(t *testing.T) {
	relay := peer.New(netip.MustParseAddrPort("127.0.0.1:3658"), nil)
	client := relayTestClient{value: service.Session{Token: [16]byte{1}}}
	h := (relayLobby{Application: noopLobby{}, relay: relay}).Open(context.Background(), client)
	ep := netip.MustParseAddrPort("192.0.2.1:3658")
	register := peer.Frame(peer.Register, peer.Token(client.value.Token), netip.Addr{}, nil)
	_, out := relay.Handle(ep, register, time.Now())
	require.Nil(t, out, "plain hello authorized native transport")
	h.Handle(context.Background(), service.Task{})
	_, out = relay.Handle(ep, register, time.Now())
	require.NotNil(t, out, "encrypted task did not authorize native transport")
	h.Close(context.Background())
	_, out = relay.Handle(ep, register, time.Now())
	require.Nil(t, out, "closed gateway left native transport authorized")
}
