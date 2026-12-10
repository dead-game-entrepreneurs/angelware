package stun

import (
	"encoding/hex"
	"io"
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	t0      = time.Unix(1_000_000, 0)
	discard = slog.New(slog.NewTextHandler(io.Discard, nil))
	server  = netip.MustParseAddr("192.0.2.10")
)

func at(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }

func unhex(s string) []byte { b, _ := hex.DecodeString(s); return b }

func directRouter(port, alt int) *Router {
	cfg := Config{PublicIP: server, Port: port, AltPort: alt, Mode: Direct}
	return NewRouter(cfg, discard, nil, nil)
}

// --- SvR 2007: packed v2 discovery on 3074/3075 ------------------------------

func TestDiscoveryV2(t *testing.T) {
	r := directRouter(3074, 3075)
	client := netip.MustParseAddrPort("192.0.2.7:31001")
	var out []Outbound
	for _, p := range []string{"1e0200" /* captured from the retail game */, "14020000", "14020003", "14020002"} {
		out = append(out, r.Route(unhex(p), client, primary, t0)...)
	}
	require.Len(t, out, 3, "got %d replies, want change-IP withheld", len(out))
	assert.Equal(t, "1f0200c000020719"+"79", hex.EncodeToString(out[0].Payload), "ip reply")
	assert.False(t, out[1].From.Alt, "nat test 1 reply %+v", out[1])
	assert.Equal(t, "c000020a020c", hex.EncodeToString(out[1].Payload[9:]), "nat test 1 reply %+v", out[1])
	assert.True(t, out[2].From.Alt, "nat test 3 must come from the second port")
}

// Join request shaped like the retail game's: type 0x0a, version 2, HMAC[10], id,
// initiator 198.51.100.110:3074, target 198.51.100.141:41721.
var intro = unhex("0a0200" + "39b1ed66f5423717b15e" + "b5e50a28" + "c633646e020c" + "c633648df9a2")

var keepalivePacket = append(unhex("0e0200"), make([]byte, 26)...)

func TestIntroductionForwarded(t *testing.T) {
	r := directRouter(3074, 3075)
	host, guest := netip.MustParseAddrPort("198.51.100.141:41721"), netip.MustParseAddrPort("198.51.100.110:3074")
	r.Route(keepalivePacket, host, primary, t0)
	out := r.Route(intro, guest, primary, at(1))
	require.Len(t, out, 1, "got %+v", out)
	require.Equal(t, host, out[0].To, "got %+v", out)
	require.Equal(t, byte(0x0b), out[0].Payload[0], "got %+v", out)
	require.Equal(t, intro[1:], out[0].Payload[1:], "got %+v", out)
	require.Nil(t, r.Route(intro, guest, primary, at(122)), "forwarded to a target not seen for two minutes")
}

func TestIntroductionRefused(t *testing.T) {
	r := directRouter(3074, 3075)
	var out []Outbound
	out = append(out, r.Route(intro, netip.MustParseAddrPort("198.51.100.110:3074"), primary, t0)...) // host never seen
	r.Route(keepalivePacket, netip.MustParseAddrPort("198.51.100.141:41721"), primary, t0)
	out = append(out, r.Route(intro, netip.MustParseAddrPort("198.51.100.99:3074"), primary, t0)...) // spoofed initiator
	require.Empty(t, out, "forwarded %+v", out)
}

// --- CoD BRO: padded v1 discovery on 2273/2274 (codstun's vectors) -----------

func TestWireVectorsV1(t *testing.T) {
	client := netip.MustParseAddrPort("198.51.100.7:31001")
	assert.Equal(t, "1f000100c633640719790000", hex.EncodeToString(ipReplyPacket(1, client)), "ip reply")
	alt := netip.MustParseAddrPort("192.0.2.11:2273")
	assert.Equal(t, "15000100c633640719790000c000020be108", hex.EncodeToString(natReplyPacket(1, client, alt)), "nat reply")
}

func TestDirectV1SingleAddress(t *testing.T) {
	r := directRouter(2273, 2274)
	client := netip.MustParseAddrPort("198.51.100.7:31001")
	// The game leaves the pad byte uninitialised.
	ip := r.Route(unhex("1eff0100"), client, primary, t0)
	require.Len(t, ip, 1, "ip reply %+v", ip)
	require.Len(t, ip[0].Payload, 12, "ip reply %+v", ip)
	for _, flags := range []string{"01", "03"} {
		assert.Nil(t, r.Route(unhex("14000100"+flags+"000000"), client, primary, t0), "flags %s answered from one address", flags)
	}
	out := r.Route(unhex("1400010002000000"), client, primary, t0)
	require.Len(t, out, 1, "change port %+v", out)
	require.True(t, out[0].From.Alt, "change port %+v", out)
}

func TestMalformed(t *testing.T) {
	for _, p := range []string{"", "1e", "1e00010000", "1e000200", "1400010004000000", "0a0200", "ffffffff"} {
		_, err := parse(unhex(p))
		assert.Error(t, err, "%q parsed", p)
	}
}
