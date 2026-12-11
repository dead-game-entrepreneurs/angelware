// Command angelware starts the configured game runtimes.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/codbro"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

func main() {
	cfg, err := app.LoadConfig()
	if err != nil {
		slog.Error("configuration", "err", err)
		os.Exit(2)
	}
	definitions := []title.Definition{svr2007.Definition(), codbro.Definition(), outrun2006.Definition(), familyfeud.Definition(), wsop2008.Definition(), stacked.Definition()}
	// The container healthcheck: the image has no shell, so the binary checks itself.
	if len(os.Args) == 2 && os.Args[1] == "health" {
		if err := app.Health(cfg, definitions); err != nil {
			slog.Error("unhealthy", "err", err)
			os.Exit(1)
		}
		return
	}
	var level slog.Level
	if cfg.LogLevel != "" {
		if err = level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
			slog.Error("log level", "err", err)
			os.Exit(2)
		}
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = app.Run(ctx, cfg, definitions, log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}
