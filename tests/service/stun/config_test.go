package stun_test

import (
	"io"
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
)

var (
	discard = slog.New(slog.NewTextHandler(io.Discard, nil))
	server  = netip.MustParseAddr("192.0.2.10")
)

func TestConfigValidation(t *testing.T) {
	ok := stun.Config{PublicIP: server, Port: 2273, AltPort: 2274, Mode: stun.Adaptive, RelayLo: 20000, RelayHi: 20199,
		RelayMaxClients: 64, DirectWindow: time.Second}
	require.NoError(t, ok.Validate())
	for name, edit := range map[string]func(*stun.Config){
		"same ports":     func(c *stun.Config) { c.AltPort = c.Port },
		"no relay range": func(c *stun.Config) { c.RelayLo, c.RelayHi = 0, 0 },
		"range overlaps": func(c *stun.Config) { c.RelayLo = 2270 },
		"window low":     func(c *stun.Config) { c.DirectWindow = 0 },
		"window high":    func(c *stun.Config) { c.DirectWindow = 2100 * time.Millisecond },
		"capacity":       func(c *stun.Config) { c.RelayMaxClients = 1 },
		"bad mode":       func(c *stun.Config) { c.Mode = "fast" },
		"ipv6":           func(c *stun.Config) { c.PublicIP = netip.MustParseAddr("2001:db8::1") },
	} {
		c := ok
		edit(&c)
		assert.Error(t, c.Validate(), "%s: accepted", name)
	}
}

func TestSharedDiscoveryRejectsUnsupportedAndDuplicateVersions(t *testing.T) {
	s := &stun.Server{DiscoveryVersion: 2}
	for _, version := range []uint16{0, 3} {
		require.Error(t, s.AddDiscovery(version, discard), "accepted version %d", version)
	}
	require.NoError(t, s.AddDiscovery(1, discard))
	require.Error(t, s.AddDiscovery(1, discard), "accepted duplicate version")
	require.Error(t, (&stun.Server{}).AddDiscovery(1, discard), "accepted unknown owner version")
}

func TestNativeAndSDKDiscoveryOverlapRejectsVirtualPolicy(t *testing.T) {
	for _, nativeFirst := range []bool{false, true} {
		s := &stun.Server{Config: stun.Config{Mode: stun.Relay}, DiscoveryVersion: 2}
		var first, second error
		if nativeFirst {
			first = s.AddDiscovery(1, discard)
			second = s.AddTransport(1)
		} else {
			first = s.AddTransport(1)
			second = s.AddDiscovery(1, discard)
		}
		require.NoError(t, first, "ambiguous virtual-address discovery accepted")
		require.Error(t, second, "ambiguous virtual-address discovery accepted")
	}
	require.Error(t, (&stun.Server{Config: stun.Config{Mode: stun.Relay}, DiscoveryVersion: 1}).AddDiscovery(1, discard), "native discovery inherited its SDK owner's virtual addresses")
}
