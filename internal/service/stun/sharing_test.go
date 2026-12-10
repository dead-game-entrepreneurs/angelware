package stun

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func sharedServer(t *testing.T, mode Mode) *Server {
	t.Helper()
	cfg := Config{PublicIP: server, Port: 3074, AltPort: 3075, Mode: mode, RelayLo: 20000, RelayHi: 20199, RelayMaxClients: 2, DirectWindow: time.Second}
	s := &Server{Config: cfg, Log: discard, DiscoveryVersion: 2}
	require.NoError(t, s.AddDiscovery(1, discard))
	s.router = NewRouter(cfg, discard, func(id int) (netip.AddrPort, error) { return netip.AddrPortFrom(server, uint16(20000+id)), nil }, func(int) {})
	s.initDiscovery()
	return s
}
func TestSharedDiscoveryKeepsNATPoliciesAndRelayCapacitySeparate(t *testing.T) {
	s := sharedServer(t, Adaptive)
	// More OutRun clients than the WWE relay capacity must not allocate any WWE
	// endpoint, or change its adaptive NAT behavior.
	for i := 1; i <= 10; i++ {
		client := netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), 3074)
		out := s.routeDiscovery(unhex("1ea50100"), client, primary, t0)
		require.Len(t, out, 1, "v1 discovery failed")
		require.Len(t, out[0].Payload, 12, "v1 discovery failed")
		require.Equal(t, client, unpackAddr(out[0].Payload[4:10]), "v1 discovery failed")
		out = s.routeDiscovery(unhex("1400010002000000"), client, primary, at(0.1))
		require.Len(t, out, 1, "v1 inherited owner's adaptive NAT policy")
		require.True(t, out[0].From.Alt, "v1 inherited owner's adaptive NAT policy")
		s.routeDiscovery(keepalivePacket, client, primary, at(0.2))
		_, exists := s.router.peers[client]
		require.False(t, exists, "v1 traversal leaked to the owner")
	}
	require.Empty(t, s.router.relay.clients, "v1 consumed WWE relay capacity")
	wwe := netip.MustParseAddrPort("203.0.113.20:40000")
	out := s.routeDiscovery(unhex("1e0200"), wwe, primary, at(0.3))
	require.Len(t, out, 1, "v2 discovery failed")
	require.Len(t, out[0].Payload, 9, "v2 discovery failed")
	require.Len(t, s.router.relay.clients, 1, "v2 lost adaptive registration")
	out = s.routeDiscovery(unhex("14020002"), wwe, primary, at(0.4))
	require.Len(t, out, 1, "WWE adaptive NAT policy changed")
	require.False(t, out[0].From.Alt, "WWE adaptive NAT policy changed")
}
func TestSharedTraversalCannotCrossGamePeerNamespaces(t *testing.T) {
	s := sharedServer(t, Direct)
	a := netip.MustParseAddrPort("198.51.100.1:3074")
	b := netip.MustParseAddrPort("198.51.100.2:3074")
	s.routeDiscovery(unhex("1e0200"), a, primary, t0)
	s.routeDiscovery(unhex("1e000100"), b, primary, t0)
	for _, pair := range [][2]netip.AddrPort{{a, b}, {b, a}} {
		packet := traversalPacket(introRequest, 7, pair[0], pair[1], [10]byte{})
		require.Empty(t, s.routeDiscovery(packet, pair[0], primary, at(1)), "cross-game introduction forwarded")
	}
	// Switching games on a reused NAT endpoint changes discovery ownership.
	s.routeDiscovery(unhex("1e000100"), a, primary, at(2))
	_, ok := s.router.peers[a]
	require.False(t, ok, "old discovery ownership retained")
	out := s.routeDiscovery(traversalPacket(introRequest, 8, a, b, [10]byte{}), a, primary, at(3))
	require.Len(t, out, 1, "same-game traversal failed after switching")
	require.Equal(t, b, out[0].To, "same-game traversal failed after switching")
}

func TestMixedDiscoveryVersionsKeepSDKTraversalAndAdaptiveFallback(t *testing.T) {
	// Two Stacked-like v1 SDK clients behind strict NAT, plus v2 SDK and v1
	// native-discovery clients sharing the public IP. UDP cannot identify titles.
	n := newNetwork(t, Adaptive, []string{"EDM", "EDM", "EDM", "EIM"}, true)
	s := &Server{Config: n.router.cfg, Log: discard, DiscoveryVersion: 2, router: n.router}
	require.NoError(t, s.AddDiscovery(1, discard))
	require.NoError(t, s.AddTransport(1))
	s.initDiscovery()
	require.Empty(t, s.discovery, "v1 SDK packets would be captured by the native-only router")
	for i, version := range []uint16{1, 1, 2, 1} {
		control := n.clients[i].control
		out := s.routeDiscovery(header(ipRequest, version), control, primary, t0)
		offset := 3
		if version == 1 {
			offset = 4
		}
		require.Len(t, out, 1, "mixed discovery lost its version or advertised a virtual native endpoint")
		require.Equal(t, ipReplyPacket(version, control), out[0].Payload, "mixed discovery lost its version or advertised a virtual native endpoint")
		require.Equal(t, control, unpackAddr(out[0].Payload[offset:offset+6]), "mixed discovery lost its version or advertised a virtual native endpoint")
		nat := append(header(natRequest, version), changePort)
		if version == 1 {
			nat = append(nat, 0, 0, 0)
		}
		out = s.routeDiscovery(nat, control, primary, at(0.01))
		require.Len(t, out, 1, "mixed discovery did not use the common NAT policy")
		require.Equal(t, "coordinated-nat", out[0].Reason, "mixed discovery did not use the common NAT policy")
	}
	src, dst := n.clients[0].control, n.clients[1].control
	packet := traversalPacket(introRequest, 123, src, dst, [10]byte([]byte("0123456789")))
	n.outgoing(0, dst)
	n.waiting[[2]int{0, 1}] = append([]byte{introReply}, packet[1:]...)
	n.pump(s.routeDiscovery(packet, src, primary, at(0.1)), at(0.2), true)
	_, ok := n.resolved[[2]int{0, 1}]
	require.False(t, ok, "strict NAT unexpectedly connected directly")
	n.pump(s.routeDiscovery(packet, src, primary, at(1.3)), at(1.4), true)
	require.Equal(t, n.clients[1].virtual, n.resolved[[2]int{0, 1}], "v1 discovery did not reach the SDK adaptive relay")
	for _, pair := range [][2]int{{0, 1}, {1, 0}} {
		n.pump(n.send(pair[0], pair[1], payload, at(1.5)), at(1.6), true)
		got := n.last(pair[1])
		require.Equal(t, n.clients[pair[0]].virtual, got.from, "shared transport altered or misrouted opaque gameplay")
		require.Equal(t, payload, got.data, "shared transport altered or misrouted opaque gameplay")
	}
	require.Empty(t, n.received[2], "gameplay leaked to unrelated discovery clients")
	require.Empty(t, n.received[3], "gameplay leaked to unrelated discovery clients")
}
