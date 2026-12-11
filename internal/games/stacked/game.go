// Package stacked implements the US PS2 SLUS-212.59 online protocol.
package stacked

import (
	"context"
	"errors"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

const Key = "stacked"
const TitleID uint32 = 302

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, Name: "Stacked with Daniel Negreanu", Platform: "PS2", TitleIDs: []uint32{TitleID}, TCPPort: 3074, STUNPort: 3074, AltPort: 3075, Mode: stun.Adaptive, DiscoveryVersion: 1}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	if err := game.DecodeSettings(env.Settings, &struct{}{}); err != nil {
		return title.Runtime{}, err
	}
	mm := matchmaking.New(env.Log)
	mm.AddressSize = 33
	mm.MaxResults = 35
	mm.Validate = ValidateSession
	mm.Search = Search
	mm.Describe = Describe
	mm.EncodeReply = matchmakingReply
	lobby := title.Assemble(env, title.Lobby{
		Matchmaking:      mm,
		Profiles:         BootstrapQuery,
		Stats:            Stats(),
		Mailbox:          &mailbox.Options{Codec: MessageFields, Poll: true},
		MailboxHandler:   MailboxPoll,
		Friends:          &FriendsOptions,
		SignedTaskStatus: true,
		Extra:            map[uint8]service.Handler{33: MTT},
	})
	return title.Runtime{Auth: title.Auth(env, TitleID, frame.Legacy), Lobby: lobby}, nil
}

// 0x1f3e68 submits the empty query 0x277d80 with a null result pointer.
func BootstrapQuery(ctx context.Context, c *service.Conn, t service.Task) []byte {
	f, err := t.Args.Fields()
	if err != nil || len(f) < 1 || f[0].Type != bitbuf.U8 || f[0].Int != 0 {
		return service.ErrorReply(t, 1)
	}
	switch t.ID {
	case 1:
		if len(f) != 1 {
			return service.ErrorReply(t, 1)
		}
	case 2:
		// 0x1eabc8 checks account existence before sending a proposal. Its
		// 0x277fb0 result pointer is null, so success needs no profile payload.
		if len(f) != 2 || f[1].Type != bitbuf.U64 {
			return service.ErrorReply(t, 1)
		}
		if _, err := c.Store().Account(ctx, f[1].Int); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return service.ErrorReply(t, 101)
			}
			return service.ErrorReply(t, 1)
		}
	default:
		return service.ErrorReply(t, 1)
	}
	return service.Reply(t, nil)
}
