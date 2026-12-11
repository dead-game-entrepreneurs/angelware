// Package familyfeud implements the US PS2 SLUS-214.46 lobby protocol.
package familyfeud

import (
	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

const Key = "familyfeud"
const TitleID uint32 = 521

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, Name: "Family Feud", Platform: "PS2", TitleIDs: []uint32{TitleID}, TCPPort: 3074, STUNPort: 3074, AltPort: 3075, Mode: stun.Adaptive, DiscoveryVersion: 2}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	if err := game.DecodeSettings(env.Settings, &struct{}{}); err != nil {
		return title.Runtime{}, err
	}
	mm := matchmaking.New(env.Log)
	mm.Validate = ValidateSession
	mm.Search = Search
	// Stats document: common slot counts only; the two game integers (5 and 101 at create) are not decoded, and the room name never leaves.
	mm.Describe = matchmaking.SlotCounts
	lobby := title.Assemble(env, title.Lobby{Matchmaking: mm})
	a := title.Auth(env, TitleID, frame.Legacy)
	a.AllowGuest = true
	return title.Runtime{Auth: a, Lobby: lobby}, nil
}
