// Package codbro composes DemonWare connectivity only; its lobby is external.
package codbro

import (
	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: "codbro", Name: "Call of Duty 2: Big Red One", Platform: "PS2", STUNPort: 2273, AltPort: 2274, Mode: stun.Relay, DiscoveryVersion: 1}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	if err := game.DecodeSettings(env.Settings, &struct{}{}); err != nil {
		return title.Runtime{}, err
	}
	return title.Runtime{}, nil
}
