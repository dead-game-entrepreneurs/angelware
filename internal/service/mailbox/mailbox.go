// Package mailbox is lobby service 6: stored notifications, their pushes and
// each title's message codec.
package mailbox

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// Mailbox, lobby service 6 (senders LBYM 0x69d68..0x6a198, lobby tasks 0x2c..0x2f).
// The game polls about once a second, hands each message to its lobby callback
// and then acknowledges it, so stored messages survive until the recipient's game
// has really seen them, including across logins.
//
//	1 fetch(u8, u32 offset, u32 count, bool, bool)  -> u32 count, messages
//	4 ack(u8, u64 message id)
//	5 fetch variant (as 1)
//	6 mark(u8, u64 message id, bool)
//
// A message (decoder 0x6a8e8, classes 0x76f08/0x6ca70/0x6bb60/0x6b7b8/0x6b4a0):
//
//	u32 type; u64 timestamp; u64 message id; u32 0; bool 0
//	u64 from user; string from name
//	type 1:     u16 n, [blob n]               (friend request; blob only when n > 0)
//	types 5-7:  blob id[8], u16 n, [blob n]   (invite and answers: session id first)
//	types 8-12: blob                          (friend message text, online/offline, block)
//
// The u16 is the length of the blob after it, which the game reads only when it
// is non-zero (0x6bb60, 0x6b7b8); writing an empty blob anyway would desync the
// next message in a fetch.
//
// A push (gateway message 2) carries one message in the same encoding; the game
// dedupes by message id.
const (
	taskFetch  = 1
	taskAck    = 4
	taskFetch2 = 5
	taskMark   = 6
	maxFetch   = 50

	FriendRequest  = 1
	FriendAccepted = 2
	FriendRejected = 3
	FriendCanceled = 4
	Invite         = 5
	InviteAccepted = 6
	InviteRejected = 7
	FriendMessage  = 8
	FriendOnline   = 9
	FriendOffline  = 10
)

// sharedTypes are the friend notifications any title may deliver, because
// friends are shared. Invites name a session of the title that sent them.
var sharedTypes = []uint32{FriendRequest, FriendAccepted, FriendRejected, FriendCanceled, FriendMessage}

// Shared reports whether a message type is delivered in every title.
func Shared(typ uint32) bool { return slices.Contains(sharedTypes, typ) }

// Codec encodes one message for a title's SDK; nil omits a type it lacks.
type Codec func(storage.Message) []bitbuf.Field

type Options struct {
	// Codec selects the title's notification layout for push and fetch.
	// Nil uses DefaultFields.
	Codec Codec
	// Poll disables unsolicited pushes for SDKs that fetch their inbox.
	Poll bool
}

// Service is one title's mailbox.
type Service struct {
	rt     *service.Runtime
	codec  Codec
	poll   bool
	shared []uint32 // shared types this title's codec can encode
}

// New installs the mailbox on rt; register Handle for lobby service 6 unless
// the title brings its own fetch handler.
func New(rt *service.Runtime, o Options) *Service {
	s := &Service{rt: rt, codec: o.Codec, poll: o.Poll}
	if s.codec == nil {
		s.codec = DefaultFields
	}
	for _, typ := range sharedTypes {
		if len(s.codec(storage.Message{Type: typ})) > 0 {
			s.shared = append(s.shared, typ)
		}
	}
	rt.Push = s.push
	return s
}

// DefaultFields encodes notifications for the original supported SDK.
func DefaultFields(m storage.Message) []bitbuf.Field {
	f := []bitbuf.Field{
		bitbuf.Int(bitbuf.U32, uint64(m.Type)),
		bitbuf.Int(bitbuf.U64, uint64(m.Created.Unix())),
		bitbuf.Int(bitbuf.U64, m.ID),
		bitbuf.Int(bitbuf.U32, 0),
		bitbuf.Int(bitbuf.Bool, 0),
		bitbuf.Int(bitbuf.U64, m.From),
		bitbuf.Bytes(bitbuf.String, []byte(truncate(m.FromName, 63))),
	}
	switch {
	case m.Type == FriendRequest:
		f = appendSized(f, m.Data)
	case m.Type >= Invite && m.Type <= InviteRejected:
		f = append(f, bitbuf.Bytes(bitbuf.Blob, orEmpty(truncateBytes(m.Data, 8))))
		f = appendSized(f, m.Data2)
	case m.Type >= FriendMessage:
		f = append(f, bitbuf.Bytes(bitbuf.Blob, orEmpty(m.Data)))
	}
	return f
}

// appendSized writes u16 len and, only when len > 0, the blob.
func appendSized(f []bitbuf.Field, b []byte) []bitbuf.Field {
	if len(b) > 0xffff {
		b = b[:0xffff]
	}
	f = append(f, bitbuf.Int(bitbuf.U16, uint64(len(b))))
	if len(b) > 0 {
		f = append(f, bitbuf.Bytes(bitbuf.Blob, b))
	}
	return f
}

func truncateBytes(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// Fields encodes m with this title's codec.
func (s *Service) Fields(m storage.Message) []bitbuf.Field { return s.codec(m) }

func orEmpty(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Fetch returns up to limit of c's stored messages this title can show, and
// clears friend-request notifications whose request was already resolved.
func (s *Service) Fetch(ctx context.Context, c *service.Conn, offset, limit int) ([]storage.Message, error) {
	st, me := c.Store(), c.UserID()
	msgs, err := st.Inbox(ctx, me, s.shared, offset, limit)
	if err != nil {
		return nil, err
	}
	// Older servers left proposal notifications behind after acceptance.
	// Resolve those on fetch too, so they cannot repopulate the game's UI.
	var requests map[uint64]bool
	out := msgs[:0]
	for _, m := range msgs {
		if m.Type == FriendRequest {
			if requests == nil {
				pending, err := st.FriendRequestsTo(ctx, me)
				if err != nil {
					return nil, err
				}
				requests = make(map[uint64]bool, len(pending))
				for _, request := range pending {
					requests[request.UserID] = true
				}
			}
			if !requests[m.From] {
				// By id: a fresh request between the pair may have a new notification.
				if err := st.Ack(ctx, me, m.ID); err != nil {
					c.Log().Error("clear resolved proposal notification", "err", err)
				}
				continue
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// Handle answers lobby service 6.
func (s *Service) Handle(ctx context.Context, c *service.Conn, t service.Task) []byte {
	fields, err := t.Args.Fields()
	if err != nil || len(fields) < 1 {
		c.Log().Warn("mailbox task did not parse", "task", t.ID, "err", err)
		return service.Reply(t, nil)
	}
	args := fields[1:]
	switch t.ID {
	case taskFetch, taskFetch2:
		offset, limit := 0, 20
		if len(args) >= 2 {
			offset, limit = int(args[0].Int), int(args[1].Int)
		}
		limit = min(max(limit, 0), maxFetch)
		msgs, err := s.Fetch(ctx, c, offset, limit)
		if err != nil {
			c.Log().Error("load mailbox", "err", err)
			return service.ErrorReply(t, 1)
		}
		var out []bitbuf.Field
		var delivered uint32
		for _, m := range msgs {
			fields := s.codec(m)
			if len(fields) == 0 {
				continue
			}
			out = append(out, fields...)
			delivered++
		}
		if delivered > 0 {
			c.Log().Info("mailbox delivered", "messages", delivered)
		}
		return service.ListReply(t, delivered, out)
	case taskAck:
		if len(args) >= 1 {
			if err := c.Store().Ack(ctx, c.UserID(), args[0].Int); err != nil {
				c.Log().Error("ack message", "err", err)
			}
		}
		return service.Reply(t, nil)
	case taskMark:
		return service.Reply(t, nil)
	}
	c.Log().Info("mailbox task not implemented", "task", t.ID)
	return service.Reply(t, nil)
}

// push sends one message to a connection of this title right away.
func (s *Service) push(c *service.Conn, m storage.Message) {
	if s.poll {
		return
	}
	fields := s.codec(m)
	if len(fields) == 0 {
		return
	}
	payload := bitbuf.NewWriter(true).Fields(fields).Bytes()
	if !c.TrySend(service.MsgPush, payload) {
		c.Log().Warn("push dropped", "reason", "client queue full", "type", m.Type)
	}
}

// Notify stores a message for its recipient and pushes it to them where they
// are online: a shared friend notification in any title, others only here.
func (s *Service) Notify(ctx context.Context, m storage.Message) {
	if len(s.codec(m)) == 0 {
		return
	}
	m.Shared = Shared(m.Type)
	id, err := s.rt.Store.Enqueue(ctx, m)
	if err != nil {
		s.rt.Log.Error("queue message", "err", err, "type", m.Type, "to_id", fmt.Sprintf("%016x", m.To))
		return
	}
	m.ID = id
	m.Created = time.Now()
	var recipients []*service.Conn
	if s.rt.Presence != nil {
		if m.Shared {
			recipients = s.rt.Presence.Conns(m.To)
		} else {
			recipients = s.rt.Presence.In(s.rt, m.To)
		}
	}
	for _, c := range recipients {
		c.Push(m)
	}
	s.rt.Log.Info("message queued", "type", m.Type, "from_id", fmt.Sprintf("%016x", m.From),
		"to_id", fmt.Sprintf("%016x", m.To), "online", len(recipients) > 0)
}

// Clear resolves pending notifications of one type from one sender.
func (s *Service) Clear(ctx context.Context, to, from uint64, typ uint32) error {
	return s.rt.Store.ClearMessages(ctx, to, from, typ)
}

// EphemeralID gives push-only messages an id that cannot collide with stored
// ones (which count up from 1); acknowledging it is a no-op.
func EphemeralID() uint64 {
	var b [8]byte
	rand.Read(b[:])
	return binary.LittleEndian.Uint64(b[:]) | 1<<63
}
