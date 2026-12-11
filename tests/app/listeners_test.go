package app_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

func availablePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}
func TestListenersServeDifferentDiscoveryVersionsAndShutDown(t *testing.T) {
	tcpPort := availablePort(t)
	primary, alternate := availablePort(t), availablePort(t)
	for primary == alternate {
		alternate = availablePort(t)
	}
	built, err := buildForTest(app.Config{Games: []app.GameConfig{
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", TCPPort: tcpPort, STUN: app.Connectivity{Port: primary, AltPort: alternate}},
		{Game: outrun2006.Key, Bind: "127.0.0.2", PublicIP: "127.0.0.2", TCPPort: tcpPort, STUN: app.Connectivity{Port: primary, AltPort: alternate}},
	}})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- built.Run(ctx) }()
	defer cancel()
	// Keep one TCP client idle to verify shutdown also waits for live handlers.
	var idle net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		idle, err = net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(tcpPort)), 20*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, err)
	defer idle.Close()
	for _, tt := range []struct {
		ip      string
		request []byte
		reply   int
	}{{"127.0.0.1", []byte{0x1e, 2, 0}, 9}, {"127.0.0.2", []byte{0x1e, 0xa5, 1, 0}, 12}} {
		conn, err := net.Dial("udp4", net.JoinHostPort(tt.ip, strconv.Itoa(primary)))
		require.NoError(t, err)
		defer conn.Close()
		var n int
		packet := make([]byte, 64)
		for time.Now().Before(deadline) {
			conn.SetDeadline(time.Now().Add(50 * time.Millisecond))
			_, err = conn.Write(tt.request)
			if err == nil {
				n, err = conn.Read(packet)
			}
			if err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		require.NoError(t, err, "discovery %s", tt.ip)
		require.Equal(t, tt.reply, n, "discovery %s: %x", tt.ip, packet[:n])
		require.EqualValues(t, 0x1f, packet[0], "discovery %s: %x", tt.ip, packet[:n])
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled, "shutdown")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "listeners did not stop")
	}
}
func TestTCPOnlyDefinition(t *testing.T) {
	d := svr2007.Definition()
	d.Info.STUNPort = 0
	d.Info.AltPort = 0
	built, err := app.Build(app.Config{Games: []app.GameConfig{{Game: d.Info.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"}}}, []title.Definition{d}, storage.NewMemoryDB(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	require.Len(t, built.TCP, 1, "TCP-only capabilities ignored")
	require.Empty(t, built.UDP, "TCP-only capabilities ignored")
}

func TestSharedDiscoveryUsesSameUDPListenersWithDifferentPolicies(t *testing.T) {
	tcpPort := availablePort(t)
	primary, alternate := availablePort(t), availablePort(t)
	for primary == alternate {
		alternate = availablePort(t)
	}
	built, err := buildForTest(app.Config{Games: []app.GameConfig{
		{Game: familyfeud.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", TCPPort: tcpPort, STUN: app.Connectivity{ShareTransportWith: svr2007.Key}},
		{Game: outrun2006.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", TCPPort: tcpPort, STUN: app.Connectivity{ShareWith: svr2007.Key}},
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", TCPPort: tcpPort, STUN: app.Connectivity{Port: primary, AltPort: alternate, Mode: stun.Adaptive}},
	}})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- built.Run(ctx) }()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer conn.Close()
	target := net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: primary}
	for _, tt := range []struct {
		request      []byte
		size, source int
	}{
		{[]byte{0x1e, 0xa5, 1, 0}, 12, primary},
		{[]byte{0x14, 0, 1, 0, 2, 0, 0, 0}, 18, alternate},
		{[]byte{0x1e, 2, 0}, 9, primary},
		{[]byte{0x14, 2, 0, 2}, 15, primary},
	} {
		deadline := time.Now().Add(2 * time.Second)
		var n int
		var source *net.UDPAddr
		buf := make([]byte, 64)
		for time.Now().Before(deadline) {
			conn.SetDeadline(time.Now().Add(50 * time.Millisecond))
			_, err = conn.WriteToUDP(tt.request, &target)
			if err == nil {
				n, source, err = conn.ReadFromUDP(buf)
			}
			if err == nil {
				break
			}
		}
		require.NoError(t, err, "shared discovery request %x", tt.request)
		require.Equal(t, tt.size, n, "shared discovery request %x: source=%v", tt.request, source)
		require.Equal(t, tt.source, source.Port, "shared discovery request %x: size=%d", tt.request, n)
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "shared listeners did not stop")
	}
}
