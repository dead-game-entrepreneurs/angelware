package outrun2006_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006/peer"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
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

// Exercise the composed game, rather than granting peer admission directly.
func TestMatchmakingDisclosesNativePeersAndHostCloseRevokes(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime, err := outrun2006.Build(title.Env{Info: outrun2006.Definition().Info, Bind: netip.MustParseAddr("127.0.0.1"), Log: log, Store: storage.NewMemoryDB().ForGame(outrun2006.Key), Sessions: service.NewSessions(), Settings: []byte(`{"native_relay":true}`)})
	require.NoError(t, err)
	relay := runtime.Services[0].(*peer.Relay)
	host := runtime.Lobby.Open(context.Background(), relayTestClient{value: service.Session{Token: [16]byte{1}, UserID: 1}})
	guest := runtime.Lobby.Open(context.Background(), relayTestClient{value: service.Session{Token: [16]byte{2}, UserID: 2}})
	defer guest.Close(context.Background())
	task := func(id uint8, fields []bitbuf.Field) service.Task {
		t.Helper()
		args, err := bitbuf.NewReader(bitbuf.NewWriter(true).U8(0).Fields(fields).Bytes())
		require.NoError(t, err)
		return service.Task{Service: 5, ID: id, Args: args}
	}
	// Initial authenticated tasks authorize transport but reveal no rooms.
	host.Handle(context.Background(), task(5, nil))
	guest.Handle(context.Background(), task(5, nil))
	he := netip.MustParseAddrPort("192.0.2.1:40001")
	ge := netip.MustParseAddrPort("192.0.2.1:40002")
	now := time.Now()
	_, ha := relay.Handle(he, peer.Frame(peer.Register, peer.Token{1}, netip.Addr{}, nil), now)
	_, ga := relay.Handle(ge, peer.Frame(peer.Register, peer.Token{2}, netip.Addr{}, nil), now)
	require.NotNil(t, ha, "composed lobby did not authorize registration")
	require.NotNil(t, ga, "composed lobby did not authorize registration")
	hostIP := netip.AddrFrom4([4]byte(ha[24:28]))
	packet := peer.Frame(peer.Data, peer.Token{2}, hostIP, []byte{0, 0, 0x12})
	host.Handle(context.Background(), task(1, room()))
	_, out := relay.Handle(ge, packet, now)
	require.Nil(t, out, "room creation alone admitted guest")
	query := []bitbuf.Field{bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 50)}
	for range 13 {
		query = append(query, bitbuf.Int(bitbuf.I32, 0x7fffffff))
	}
	guest.Handle(context.Background(), task(5, query))
	dst, out := relay.Handle(ge, packet, now)
	require.Equal(t, he, dst, "search disclosure did not admit native probe")
	require.NotNil(t, out, "search disclosure did not admit native probe")
	host.Close(context.Background())
	_, out = relay.Handle(ge, packet, now)
	require.Nil(t, out, "host disconnect did not revoke room")
}
