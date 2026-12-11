package svr2007

import (
	"fmt"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	svrpeer "github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007/peer"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stats"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

const Key = "svr2007"
const TitleID uint32 = 4669

type Settings struct {
	RelayRewrite bool `json:"relay_rewrite"`
	Observer     bool `json:"observer"`
}

func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, Name: "WWE SmackDown vs. Raw 2007", Platform: "PS2", TitleIDs: []uint32{TitleID}, TCPPort: 3074, STUNPort: 3074, AltPort: 3075, Mode: stun.Direct, DiscoveryVersion: 2}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	var settings Settings
	if err := game.DecodeSettings(env.Settings, &settings); err != nil {
		return title.Runtime{}, err
	}
	if settings.Observer && (!settings.RelayRewrite || env.Connectivity == nil || env.Connectivity.Config.Mode != stun.Adaptive) {
		return title.Runtime{}, fmt.Errorf("WWE observer requires adaptive mode and relay_rewrite")
	}
	mm := matchmaking.New(env.Log)
	mm.Search = Search
	mm.Describe = Describe
	mm.InspectConnectivity = InspectConnectivity
	mm.Completed = func(before, after int) bool { return before < 2 && after == 2 }
	lobby := title.Assemble(env, title.Lobby{
		Matchmaking:    mm,
		Profiles:       Profiles,
		Stats:          stats.Handler(StatsOptions()),
		Mailbox:        &mailbox.Options{},
		Friends:        &friends.Options{},
		Files:          true,
		TitleUtilities: true,
	})
	a := title.Auth(env, TitleID, frame.Legacy)
	if settings.RelayRewrite && env.Connectivity != nil && env.Connectivity.Config.Mode != stun.Direct {
		peers := svrpeer.New(env.Log, mm.RoomKey)
		a.ObserveLogin = peers.ObserveLogin
		if err := env.Connectivity.RegisterPeerRewriter(Key, peers.Rewrite); err != nil {
			return title.Runtime{}, err
		}
	}
	if settings.Observer {
		mm.ObserveConnectivity = func(e matchmaking.ConnectivityEvent) {
			if e.Created {
				env.Connectivity.BeginObservation(e.Room, e.Host, e.Started)
			} else {
				env.Connectivity.ObserveConnectivity(e.Room, e.Host, e.GuestIP, e.Started, e.At, e.UniqueGuest)
			}
		}
	}
	return title.Runtime{Auth: a, Lobby: lobby}, nil
}
