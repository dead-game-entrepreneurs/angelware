package app_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

// The container healthcheck passes only once the enabled TCP listener accepts.
func TestHealthChecksTheTCPListener(t *testing.T) {
	cfg := app.Config{Games: []app.GameConfig{{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1",
		TCPPort: availablePort(t), STUN: app.Connectivity{Port: availablePort(t), AltPort: availablePort(t)}}}}
	definitions := []title.Definition{svr2007.Definition()}
	require.Error(t, app.Health(cfg, definitions), "nothing listens yet")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx, cfg, definitions, slog.New(slog.DiscardHandler)) }()
	t.Cleanup(func() { cancel(); <-done })
	require.Eventually(t, func() bool { return app.Health(cfg, definitions) == nil }, 2*time.Second, 20*time.Millisecond)
}
