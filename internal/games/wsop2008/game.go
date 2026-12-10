// Package wsop2008 implements the US PS2 SLUS-216.86 online protocol.
package wsop2008

import (
	"context"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stats"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

const Key = "wsop2008"
const TitleID uint32 = 4963

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, Name: "World Series of Poker 2008: Battle for the Bracelets", Platform: "PS2", TitleIDs: []uint32{TitleID}, TCPPort: 3074, STUNPort: 3074, AltPort: 3075, Mode: stun.Adaptive, DiscoveryVersion: 2}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	if err := game.DecodeSettings(env.Settings, &struct{}{}); err != nil {
		return title.Runtime{}, err
	}
	mm := matchmaking.New(env.Log)
	mm.Validate = ValidateSession
	mm.Search = Search
	// Stats document: common slot counts only; the game integers are not decoded, and the room name never leaves.
	mm.Describe = matchmaking.SlotCounts
	lobby := title.Assemble(env, title.Lobby{
		Matchmaking: mm,
		Profiles:    BootstrapQuery,
		Stats:       stats.Handler(StatsOptions()),
		Mailbox:     &mailbox.Options{Codec: MessageFields},
		Friends:     &friends.Options{},
	})
	// 0x33ecf0 lowercases ASCII names before Tiger-192; the display name is kept.
	a := title.Auth(env, TitleID, frame.MMP3)
	a.NameID = auth.FoldedNameID
	return title.Runtime{Auth: a, Lobby: lobby}, nil
}

// 0x315240 submits the default profile query (0x349dc8) with no object fields
// and a null result pointer. This bootstrap does not create a persistent profile.
func BootstrapQuery(_ context.Context, _ *service.Conn, t service.Task) []byte {
	f, err := t.Args.Fields()
	if err != nil || t.ID != 1 || len(f) != 1 || f[0].Type != bitbuf.U8 || f[0].Int != 0 {
		return service.ErrorReply(t, 1)
	}
	return service.Reply(t, nil)
}
