package peer_test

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
)

func TestRelayAdmissionAndNativePackets(t *testing.T) {
	r := peer.New(netip.MustParseAddrPort("127.0.0.1:3658"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Now()
	a, b := peer.Token{1}, peer.Token{2}
	// Same public IP, different native mappings: no IP-only identity assumptions.
	ea := netip.MustParseAddrPort("192.0.2.1:40000")
	eb := netip.MustParseAddrPort("192.0.2.1:40001")
	reg := func(token peer.Token, ep netip.AddrPort) netip.Addr {
		t.Helper()
		dst, ack := r.Handle(ep, peer.Frame(peer.Register, token, netip.Addr{}, nil), now)
		require.Equal(t, ep, dst, "registration failed")
		require.Len(t, ack, peer.HeaderSize, "registration failed")
		return netip.AddrFrom4([4]byte(ack[24:28]))
	}
	_, out := r.Handle(ea, peer.Frame(peer.Register, a, netip.Addr{}, nil), now)
	require.Nil(t, out, "unauthenticated registration")
	r.Authorize(a, ea.Addr(), "a")
	r.Authorize(b, eb.Addr(), "b")
	va, vb := reg(a, ea), reg(b, eb)
	require.NotEqual(t, va, vb, "shared virtual identity")
	payload := []byte{0x12, 0x34, 0x17, 0, 0xff}
	frame := peer.Frame(peer.Data, a, vb, payload)
	_, out = r.Handle(ea, frame, now)
	require.Nil(t, out, "undisclosed peer admitted")
	r.Offer("room", a, b)
	dst, out := r.Handle(ea, frame, now)
	require.Equal(t, eb, dst, "opaque native packet not delivered")
	require.Equal(t, peer.Frame(peer.Deliver, b, va, payload), out, "opaque native packet not delivered")
	_, out = r.Handle(netip.MustParseAddrPort("192.0.2.2:40000"), frame, now)
	require.Nil(t, out, "wrong public IP admitted")
	changed := netip.MustParseAddrPort("192.0.2.1:40002")
	_, out = r.Handle(changed, frame, now)
	require.Nil(t, out, "data changed mapping")
	require.Equal(t, va, reg(a, changed), "re-registration changed virtual address")
	_, out = r.Handle(ea, frame, now)
	require.Nil(t, out, "old endpoint still admitted")
	dst, out = r.Handle(changed, frame, now)
	require.Equal(t, eb, dst, "rebinding failed")
	require.NotNil(t, out, "rebinding failed")
	_, out = r.Handle(changed, frame, now.Add(31*time.Second))
	require.Nil(t, out, "stale mapping admitted")
	r.DropRoom("room")
	_, out = r.Handle(changed, frame, now)
	require.Nil(t, out, "removed room still admitted")
	r.Offer("room", a, b)
	r.Revoke(b, "b")
	_, out = r.Handle(changed, frame, now)
	require.Nil(t, out, "logged out peer admitted")
	for _, invalid := range [][]byte{nil, []byte("AOR1"), peer.Frame(peer.Data, a, vb, make([]byte, peer.MaxPayload+1)), append(frame, 0)} {
		_, out = r.Handle(changed, invalid, now)
		require.Nil(t, out, "invalid packet admitted")
	}
}
func TestRoomMeshAndConnectionOwnership(t *testing.T) {
	r := peer.New(netip.MustParseAddrPort("127.0.0.1:3658"), nil)
	now := time.Now()
	tokens := []peer.Token{{1}, {2}, {3}}
	eps := []netip.AddrPort{}
	ips := []netip.Addr{}
	for i, token := range tokens {
		ep := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(40000+i))
		eps = append(eps, ep)
		r.Authorize(token, ep.Addr(), i)
		_, ack := r.Handle(ep, peer.Frame(peer.Register, token, netip.Addr{}, nil), now)
		ips = append(ips, netip.AddrFrom4([4]byte(ack[24:28])))
	}
	r.Offer("room", tokens[0], tokens[1])
	r.Offer("room", tokens[0], tokens[2])
	dst, _ := r.Handle(eps[1], peer.Frame(peer.Data, tokens[1], ips[2], []byte{0, 0, 0x17}), now)
	require.Equal(t, eps[2], dst, "guests cannot exchange room mesh packets")
	r.Authorize(tokens[1], eps[1].Addr(), "reconnect")
	r.Revoke(tokens[1], 1)
	dst, _ = r.Handle(eps[1], peer.Frame(peer.Data, tokens[1], ips[2], []byte{0, 0, 0x17}), now)
	require.Equal(t, eps[2], dst, "closing old gateway revoked replacement")
}
func TestUDPLifecycle(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := peer.New(netip.MustParseAddrPort("127.0.0.1:0"), log)
	// Exercise an actual socket without taking a fixed test port.
	probe, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(r.Bind))
	require.NoError(t, err)
	r.Bind = probe.LocalAddr().(*net.UDPAddr).AddrPort()
	probe.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	c, err := net.ListenUDP("udp4", nil)
	require.NoError(t, err)
	defer c.Close()
	token := peer.Token{4}
	r.Authorize(token, netip.MustParseAddr("127.0.0.1"), "test")
	buf := make([]byte, 100)
	received := false
	for i := 0; i < 20; i++ {
		c.WriteToUDPAddrPort(peer.Frame(peer.Register, token, netip.Addr{}, nil), r.Bind)
		c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		n, _, err := c.ReadFromUDPAddrPort(buf)
		if err == nil && n == peer.HeaderSize {
			received = true
			break
		}
	}
	require.True(t, received, "no ACK over real UDP")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		require.FailNow(t, "relay did not stop")
	}
}
