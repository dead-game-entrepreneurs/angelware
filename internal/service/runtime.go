// Package service is the lobby framework shared by every title: the gateway
// connection and its task envelope, login sessions, one Runtime per enabled
// title, and the presence directory every title shares. Shared lobby services
// live in the subpackages; titles compose them (see internal/title).
package service

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// Lobby service numbers: a task's gateway message type.
const (
	Stats          = 4
	Matchmaking    = 5
	Mailbox        = 6
	Profiles       = 8
	Friends        = 9
	Storage        = 10
	TitleUtilities = 12
)

// MsgPush is the gateway message that carries one unsolicited mailbox message.
const MsgPush = msgPush

// Handler answers one task of one lobby service.
type Handler func(context.Context, *Conn, Task) []byte

// Hook runs when a title's gateway connection opens or closes.
type Hook func(context.Context, *Conn)

// Runtime is one enabled title's lobby services. Register services and hooks
// only while the title is being assembled.
type Runtime struct {
	Key   string
	Store storage.Store
	Log   *slog.Logger
	// Presence is shared by every title, so friends see each other in any game.
	Presence         *Presence
	SignedTaskStatus bool
	// Push delivers one notification to a connection of this title right away.
	// The mailbox service installs it; without one, pushes are dropped.
	Push func(*Conn, storage.Message)
	// ListRooms snapshots the title's open rooms; matchmaking installs it.
	ListRooms func() []Room
	handlers  map[uint8]Handler
	opened    []Hook
	closed    []Hook
}

// Register adds the handler for one lobby service.
func (r *Runtime) Register(id uint8, h Handler) {
	if r.handlers == nil {
		r.handlers = map[uint8]Handler{}
	}
	if h == nil {
		panic("service: nil handler")
	}
	if _, ok := r.handlers[id]; ok {
		panic("service: duplicate handler")
	}
	r.handlers[id] = h
}

// Services lists the registered lobby service numbers in order (as ints, so
// JSON logs show numbers rather than base64 bytes).
func (r *Runtime) Services() []int {
	ids := make([]int, 0, len(r.handlers))
	for id := range r.handlers {
		ids = append(ids, int(id))
	}
	slices.Sort(ids)
	return ids
}

// Handles reports whether a lobby service is registered.
func (r *Runtime) Handles(id uint8) bool { return r.handlers[id] != nil }

// OnOpen and OnClose add hooks, run in registration order.
func (r *Runtime) OnOpen(h Hook)  { r.opened = append(r.opened, h) }
func (r *Runtime) OnClose(h Hook) { r.closed = append(r.closed, h) }

// Room is one open room as the public stats document reports it: counts and
// game settings only, never names, ids derived from names, or addresses.
type Room struct {
	ID         string
	Players    int
	MaxPlayers int // 0 when the title doesn't say
	// GameType and Map are what players see in game, a raw value such as
	// "arena 3" when the meaning is not established, or "" when unknown.
	GameType, Map string
	// Attributes are other settings: snake_case keys; string, number or bool values.
	Attributes map[string]any
	// StartedAt is when the match started, zero while the room is forming.
	StartedAt time.Time
}

// Online counts the distinct players with a gateway connection to this title.
func (r *Runtime) Online() int {
	if r.Presence == nil {
		return 0
	}
	return r.Presence.count(r)
}

// Rooms snapshots the title's open rooms, or nil without matchmaking.
func (r *Runtime) Rooms() []Room {
	if r.ListRooms == nil {
		return nil
	}
	return r.ListRooms()
}

// Conn is one player's gateway connection to one title.
type Conn struct {
	rt          *Runtime
	client      Client
	log         *slog.Logger
	sess        Session
	first, last bool
}

// Open implements Application.
func (r *Runtime) Open(ctx context.Context, client Client) GatewayHandler {
	c := &Conn{rt: r, client: client, log: client.Log(), sess: client.Session()}
	if r.Presence != nil {
		c.first = r.Presence.add(c)
	}
	for _, h := range r.opened {
		h(ctx, c)
	}
	return c
}

// Handle implements GatewayHandler.
func (c *Conn) Handle(ctx context.Context, t Task) []byte {
	t.SignedStatus = c.rt.SignedTaskStatus
	if h := c.rt.handlers[t.Service]; h != nil {
		return h(ctx, c, t)
	}
	c.log.Warn("unsupported lobby service", "service", t.Service, "task", t.ID)
	return ErrorReply(t, 1)
}

// Close implements GatewayHandler.
func (c *Conn) Close(ctx context.Context) {
	if c.rt.Presence != nil {
		c.last = c.rt.Presence.remove(c)
	}
	for _, h := range c.rt.closed {
		h(ctx, c)
	}
}

func (c *Conn) Runtime() *Runtime    { return c.rt }
func (c *Conn) Store() storage.Store { return c.rt.Store }
func (c *Conn) Session() Session     { return c.sess }
func (c *Conn) UserID() uint64       { return c.sess.UserID }
func (c *Conn) Log() *slog.Logger    { return c.log }
func (c *Conn) RemoteAddr() net.Addr { return c.client.RemoteAddr() }
func (c *Conn) TrySend(msgType uint8, payload []byte) bool {
	return c.client.TrySend(msgType, payload)
}

// FirstOnline reports whether this connection brought its player online in
// any title; LastOnline, in close hooks, whether its end took them offline.
func (c *Conn) FirstOnline() bool { return c.first }
func (c *Conn) LastOnline() bool  { return c.last }

// Push delivers m to this connection now if its title can, without blocking.
func (c *Conn) Push(m storage.Message) {
	if c.rt.Push != nil {
		c.rt.Push(c, m)
	}
}

// ResolveUser maps a user id a client sent to its account's own id: one account
// can have several ids when titles hash names differently. Unknown ids pass.
func ResolveUser(ctx context.Context, st storage.Accounts, id uint64) (uint64, error) {
	if id == 0 {
		return 0, nil
	}
	a, err := st.Account(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return id, nil
	}
	if err != nil {
		return 0, err
	}
	return a.UserID, nil
}

// Fields is a convenience for title codecs; the envelope stays in Task.
func Fields(t Task) ([]bitbuf.Field, error) { return t.Args.Fields() }

// Presence tracks every player's open gateway connections across titles.
type Presence struct {
	mu    sync.Mutex
	conns map[uint64][]*Conn
}

func NewPresence() *Presence { return &Presence{conns: map[uint64][]*Conn{}} }

func (p *Presence) add(c *Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	user := c.sess.UserID
	p.conns[user] = append(p.conns[user], c)
	return len(p.conns[user]) == 1
}

func (p *Presence) remove(c *Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	user := c.sess.UserID
	list := p.conns[user]
	for i, other := range list {
		if other == c {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(p.conns, user)
		return true
	}
	p.conns[user] = list
	return false
}

func (p *Presence) count(rt *Runtime) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, conns := range p.conns {
		for _, c := range conns {
			if c.rt == rt {
				n++
				break
			}
		}
	}
	return n
}

// Online reports whether a player has a gateway connection to any title.
func (p *Presence) Online(user uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns[user]) > 0
}

// Conns returns a player's connections, oldest first.
func (p *Presence) Conns(user uint64) []*Conn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*Conn(nil), p.conns[user]...)
}

// Disconnect closes every gateway connection a player has, in any title, and
// returns how many there were. Their close hooks run as each one ends.
func (p *Presence) Disconnect(user uint64) int {
	conns := p.Conns(user)
	for _, c := range conns {
		c.client.Close()
	}
	return len(conns)
}

// In returns a player's connections to one title, oldest first.
func (p *Presence) In(rt *Runtime, user uint64) []*Conn {
	var out []*Conn
	for _, c := range p.Conns(user) {
		if c.rt == rt {
			out = append(out, c)
		}
	}
	return out
}
