// Package title composes a title from the shared services: its Definition
// registers it with the process, and Assemble builds its lobby runtime.
package title

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/files"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/titleutil"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// Definition registers one title. The executable lists every title it ships.
type Definition struct {
	Info  game.Info
	Build func(Env) (Runtime, error)
}

// Env is what the process hands a title while building it.
type Env struct {
	Info     game.Info
	Bind     netip.Addr
	PublicIP netip.Addr
	// Store is scoped to the title; accounts and friends in it are shared.
	Store    storage.Store
	Sessions *service.Sessions
	Presence *service.Presence
	AuthMode auth.Mode
	Log      *slog.Logger
	// Connectivity is the title's STUN server, or nil for a title without one.
	Connectivity *stun.Server
	Settings     json.RawMessage
}

// PacketService is an optional title-specific UDP transport.
type PacketService interface {
	UDPAddress() netip.AddrPort
	Run(context.Context) error
}

// Runtime is a built title: its auth service, lobby and extra transports.
type Runtime struct {
	Services []PacketService
	Auth     *auth.Service
	Lobby    service.Application
	// Activity feeds the public stats document. It defaults to Lobby when that
	// is a *service.Runtime; a title with neither reports nobody online.
	Activity Activity
}

// Activity reports a title's online players and open rooms; *service.Runtime
// implements it, with rooms from its matchmaking Describe hook.
type Activity interface {
	Online() int
	Rooms() []service.Room
}

// Lobby lists the shared lobby services a title composes and its hooks into
// them. A service left nil is absent: its tasks get an error reply.
type Lobby struct {
	Matchmaking *matchmaking.Service
	// Profiles answers lobby service 8, which is title-specific.
	Profiles service.Handler
	// Stats is usually the shared handler built from the title's options.
	Stats   service.Handler
	Mailbox *mailbox.Options
	// MailboxHandler replaces the shared fetch handler for SDKs whose
	// mailbox service differs; the shared mailbox still stores and pushes.
	MailboxHandler func(*mailbox.Service) service.Handler
	// Friends needs Mailbox.
	Friends          *friends.Options
	Files            bool
	TitleUtilities   bool
	SignedTaskStatus bool
	// Extra registers title-only lobby services by number.
	Extra map[uint8]service.Handler
}

// Assemble builds a title's lobby runtime in a fixed order: matchmaking,
// profiles, stats, mailbox, friends, files, title utilities, extras. Close
// hooks run in the same order (matchmaking drops rooms before presence ends).
func Assemble(env Env, l Lobby) *service.Runtime {
	rt := &service.Runtime{Key: env.Info.Key, Store: env.Store, Log: env.Log, Presence: env.Presence, SignedTaskStatus: l.SignedTaskStatus}
	if l.Matchmaking != nil {
		l.Matchmaking.Install(rt)
	}
	if l.Profiles != nil {
		rt.Register(service.Profiles, l.Profiles)
	}
	if l.Stats != nil {
		rt.Register(service.Stats, l.Stats)
	}
	var mail *mailbox.Service
	if l.Mailbox != nil {
		mail = mailbox.New(rt, *l.Mailbox)
		if l.MailboxHandler != nil {
			rt.Register(service.Mailbox, l.MailboxHandler(mail))
		} else {
			rt.Register(service.Mailbox, mail.Handle)
		}
	}
	if l.Friends != nil {
		if mail == nil {
			panic("title: friends need a mailbox")
		}
		rt.Register(service.Friends, friends.New(rt, mail, *l.Friends).Handle)
	}
	if l.Files {
		rt.Register(service.Storage, files.Handler())
	}
	if l.TitleUtilities {
		rt.Register(service.TitleUtilities, titleutil.Handler())
	}
	for id, h := range l.Extra {
		rt.Register(id, h)
	}
	return rt
}

// Auth is the title's auth service with the process-wide settings filled in.
func Auth(env Env, titleID uint32, protocol frame.Protocol) *auth.Service {
	return &auth.Service{Game: env.Info.Key, TitleID: titleID, Protocol: protocol, Store: env.Store, Sessions: env.Sessions, Presence: env.Presence, Mode: env.AuthMode, Log: env.Log}
}
