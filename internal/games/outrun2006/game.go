// Package outrun2006 implements the US PS2 build SLUS-212.74.
package outrun2006

import (
	"fmt"
	"net/netip"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006/peer"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stats"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

const Key = "outrun2006"
const TitleID uint32 = 182

// Board direction is configurable until the retail server's board catalogue is
// recovered. NativeRelay opts into the matching experimental PCSX2 PNACH transport.
type Settings struct {
	NativeRelay     bool    `json:"native_relay"`
	AscendingBoards []int32 `json:"ascending_boards"`
}

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, Name: "OutRun 2006: Coast 2 Coast", Platform: "PS2", TitleIDs: []uint32{TitleID}, TCPPort: 3074, STUNPort: 3074, AltPort: 3075, Mode: stun.Direct, DiscoveryVersion: 1, DiscoveryOnly: true}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	var settings Settings
	if err := game.DecodeSettings(env.Settings, &settings); err != nil {
		return title.Runtime{}, err
	}
	if env.Connectivity != nil && env.Connectivity.Mode != stun.Direct {
		return title.Runtime{}, fmt.Errorf("OutRun currently supports direct connectivity only")
	}
	mm := matchmaking.New(env.Log)
	mm.Search = Search
	// Stats document: common slot counts only; the thirteen criteria integers are not decoded, and the room name never leaves.
	mm.Describe = matchmaking.SlotCounts
	mm.Validate = ValidateSession
	mm.MaxResults = 50
	rt := title.Assemble(env, title.Lobby{
		Matchmaking: mm,
		Profiles:    BootstrapQuery,
		Stats:       stats.Handler(StatsOptions(settings.AscendingBoards)),
		Mailbox:     &mailbox.Options{},
		Friends:     &friends.Options{},
		Files:       true,
	})
	var lobby service.Application = rt
	var extra []title.PacketService
	if settings.NativeRelay {
		if !env.Bind.Is4() {
			return title.Runtime{}, fmt.Errorf("native relay requires IPv4 bind")
		}
		relay := peer.New(netip.AddrPortFrom(env.Bind, 3658), env.Log.With("svc", "native-relay"))
		mm.Disclosed = func(room [8]byte, host, viewer any) {
			relay.Offer(room, peer.Token(host.(*service.Conn).Session().Token), peer.Token(viewer.(*service.Conn).Session().Token))
		}
		mm.Removed = func(room [8]byte) { relay.DropRoom(room) }
		lobby = relayLobby{Application: rt, relay: relay}
		extra = append(extra, relay)
	}
	return title.Runtime{Services: extra, Auth: title.Auth(env, TitleID, frame.Legacy), Lobby: lobby, Activity: rt}, nil
}
