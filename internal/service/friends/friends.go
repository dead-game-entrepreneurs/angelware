// Package friends is lobby service 9: friendships, requests, blocks, game
// invitations and presence announcements, shared by every title.
package friends

import (
	"bytes"
	"context"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// Friends, lobby service 9 (senders LBYM 0x60a90..0x61920, lobby tasks 0x15..0x21):
//
//	1  ProposeFriend(u8, u64 user[, blob, u32])        -> message 1 to them
//	   (ignored between friends; repeats are not re-sent; if they already asked
//	   us, it accepts their request instead)
//	13 WithdrawProposalFriend(u8, u64 user)             -> message 4
//	2  AcceptProposeFriend(u8, u64 user)                -> message 2
//	3  RejectProposeFriend(u8, u64 user)                -> message 3
//	4  RemoveFriend(u8, u64 user)
//	19 LoadFriendProposeList(u8)  -> u64 user, string name
//	5  LoadFriendList(u8)         -> u64 user, string name, bool online
//	6  SetBlockUser(u8, u64 user, u8 level)
//	7  LoadBlockUserList(u8)      -> u64 user, string name, u8 level
//	12 SendFriendMessage(u8, u64 user, ..., blob text, ...)        -> message 8
//	8  InviteGameSession(u8, u64 user, blob session id[8])         -> message 5
//	9  AcceptInvitation(u8, u64 user) / 10 RejectInvitation        -> message 6 / 7
//
// Captured from the retail game: ProposeFriend carried only u8 + u64, and an invite
// u8 + u64 + the hosted session's 8-byte id (which the invitee then looks up with
// matchmaking task 4).
//
// Friendships, requests and blocks persist and are shared by every title, as
// accounts are; every notification goes through the mailbox so a player who is
// offline sees it at their next login. Invitations stay in the inviting title.
const (
	Propose      = 1
	Accept       = 2
	Reject       = 3
	Remove       = 4
	List         = 5
	Block        = 6
	Blocks       = 7
	Invite       = 8
	InviteAccept = 9
	InviteReject = 10
	Message      = 12
	Withdraw     = 13
	Requests     = 19
)

// invite remembers the session of a sent invite so the answer can carry it back
// to the inviter.
type invite struct {
	session  []byte
	answered bool
}

// firstBlob returns the first blob among a task's arguments.
func firstBlob(args []bitbuf.Field) []byte {
	for _, f := range args {
		if f.Type == bitbuf.Blob {
			return f.Bytes
		}
	}
	return nil
}

// Options adapts SDK operation numbers and list codecs while keeping the
// shared persistence, duplicate filtering and invitation lifecycle.
type Options struct {
	Decode          func(task uint8, fields []bitbuf.Field) (operation uint8, args []bitbuf.Field, err error)
	EncodeListReply func(service.Task, uint32, []bitbuf.Field) []byte
}

// Notifier stores and delivers notifications (the title's mailbox).
type Notifier interface {
	Notify(context.Context, storage.Message)
	Clear(ctx context.Context, to, from uint64, typ uint32) error
}

// Service is one title's friends service.
type Service struct {
	rt      *service.Runtime
	mail    Notifier
	o       Options
	lock    chan struct{} // guards invites; acquire gives up when its context ends
	invites map[[2]uint64]invite
}

// New adds friends to rt: register Handle for lobby service 9. It announces
// presence to online friends when a player comes online or goes offline.
func New(rt *service.Runtime, mail Notifier, o Options) *Service {
	s := &Service{rt: rt, mail: mail, o: o, invites: map[[2]uint64]invite{}, lock: make(chan struct{}, 1)}
	rt.OnOpen(func(ctx context.Context, c *service.Conn) {
		if c.FirstOnline() {
			s.announce(ctx, c, mailbox.FriendOnline)
		}
	})
	rt.OnClose(s.closed)
	return s
}

// closed withdraws the player's invitations from this title once their last
// connection to it ends, and announces them offline when they leave every title.
func (s *Service) closed(ctx context.Context, c *service.Conn) {
	ctx = context.WithoutCancel(ctx)
	s.withdrawInvitations(ctx, c.UserID(), 0)
	if c.LastOnline() {
		s.announce(ctx, c, mailbox.FriendOffline)
	}
}

// cleanupTimeout bounds the whole cleanup: waiting for the invitation lock and
// the store calls made while holding it.
var cleanupTimeout = storage.Timeout

// cleanupAttempts is how often cleanup retries a busy lock before giving up.
const cleanupAttempts = 12

// withdrawInvitations decides and clears under the invitation lock, so a
// replacement connection's new invitation (map entry or notification) is never
// withdrawn by an old close.
// A busy lock is retried later; the retry re-checks presence first.
func (s *Service) withdrawInvitations(ctx context.Context, me uint64, attempt int) {
	locked, cancel := context.WithTimeout(ctx, cleanupTimeout)
	defer cancel()
	if !s.acquire(locked) {
		if attempt+1 >= cleanupAttempts {
			s.rt.Log.Error("invitation withdrawal abandoned", "reason", "lock busy", "attempts", attempt+1)
			return
		}
		s.rt.Log.Warn("invitation withdrawal deferred", "reason", "lock busy", "attempt", attempt+1)
		time.AfterFunc(cleanupTimeout, func() { s.withdrawInvitations(ctx, me, attempt+1) })
		return
	}
	ctx = locked
	defer s.release()
	if s.rt.Presence != nil && len(s.rt.Presence.In(s.rt, me)) > 0 {
		return
	}
	failed := false
	for key := range s.invites {
		if key[0] != me {
			continue
		}
		delete(s.invites, key)
		if failed {
			continue // stale notifications stay; answering them finds no invitation
		}
		if err := s.mail.Clear(ctx, key[1], me, mailbox.Invite); err != nil {
			s.rt.Log.Error("clear disconnected host invitation", "err", err)
			failed = true
		}
	}
}

// announce pushes a presence change to the player's friends wherever they are
// online. Presence is not stored: a friend who is offline now has no use for it.
func (s *Service) announce(ctx context.Context, c *service.Conn, typ uint32) {
	if s.rt.Presence == nil {
		return
	}
	sess := c.Session()
	friends, err := s.rt.Store.Friends(ctx, sess.UserID)
	if err != nil {
		s.rt.Log.Error("load friends for presence", "err", err)
		return
	}
	for _, f := range friends {
		for _, fc := range s.rt.Presence.Conns(f.UserID) {
			fc.Push(storage.Message{ID: mailbox.EphemeralID(), To: f.UserID, Type: typ, From: sess.UserID,
				FromName: sess.Name, Created: time.Now()})
		}
	}
}

func (s *Service) online(user uint64) bool {
	return s.rt.Presence != nil && s.rt.Presence.Online(user)
}

// Handle answers lobby service 9.
func (s *Service) Handle(ctx context.Context, c *service.Conn, t service.Task) []byte {
	o := s.o
	fields, err := t.Args.Fields()
	if err != nil || len(fields) < 1 {
		c.Log().Warn("friends task did not parse", "task", t.ID, "err", err)
		if o.Decode != nil {
			return service.ErrorReply(t, 1)
		}
		return service.Reply(t, nil)
	}
	args := fields[1:]
	operation := t.ID
	if o.Decode != nil {
		operation, args, err = o.Decode(t.ID, fields)
		if err != nil {
			return service.ErrorReply(t, 1)
		}
	}
	listReply := service.ListReply
	if o.EncodeListReply != nil {
		listReply = o.EncodeListReply
	}
	st, me, sess := c.Store(), c.UserID(), c.Session()

	// Tasks that name another player carry their id first.
	var other uint64
	if len(args) > 0 && args[0].Type == bitbuf.U64 {
		if other, err = service.ResolveUser(ctx, st, args[0].Int); err != nil {
			c.Log().Error("resolve friend id", "err", err)
			return service.ErrorReply(t, 1)
		}
	}
	note := func(to uint64, typ uint32) storage.Message {
		return storage.Message{To: to, Type: typ, From: me, FromName: sess.Name}
	}
	fail := func(what string, err error) {
		if err != nil {
			c.Log().Error(what, "err", err)
		}
	}
	clear := func(from, to uint64, typ uint32) {
		fail("resolve pending notification", s.mail.Clear(ctx, to, from, typ))
	}

	switch operation {
	case Propose:
		if other == 0 || other == me {
			return service.Reply(t, nil)
		}
		if blocked, _ := st.IsBlocked(ctx, other, me); blocked {
			c.Log().Info("friend request dropped", "reason", "blocked by recipient")
			return service.Reply(t, nil)
		}
		if already, err := st.AreFriends(ctx, me, other); already || err != nil {
			fail("check friendship", err)
			c.Log().Info("friend request ignored", "reason", "already friends")
			if already {
				clear(me, other, mailbox.FriendRequest)
				clear(other, me, mailbox.FriendRequest)
			}
			return service.Reply(t, nil)
		}
		// They already asked us: treat our request as accepting theirs.
		if crossed, err := st.RemoveFriendRequest(ctx, other, me); crossed {
			clear(other, me, mailbox.FriendRequest)
			if !s.befriend(ctx, c, me, other) {
				return service.Reply(t, nil)
			}
			s.mail.Notify(ctx, note(other, mailbox.FriendAccepted))
			c.Log().Info("crossed friend requests accepted")
			return service.Reply(t, nil)
		} else {
			fail("check reverse request", err)
		}
		m := note(other, mailbox.FriendRequest)
		m.Data = firstBlob(args)
		created, err := st.AddFriendRequest(ctx, me, other, m.Data)
		fail("save friend request", err)
		if created {
			s.mail.Notify(ctx, m)
		} else {
			c.Log().Info("friend request ignored", "reason", "repeat")
		}
	case Withdraw:
		clear(me, other, mailbox.FriendRequest)
		if ok, err := st.RemoveFriendRequest(ctx, me, other); ok {
			s.mail.Notify(ctx, note(other, mailbox.FriendCanceled))
		} else {
			fail("withdraw friend request", err)
		}
	case Accept:
		clear(other, me, mailbox.FriendRequest)
		ok, err := st.RemoveFriendRequest(ctx, other, me)
		fail("accept friend request", err)
		if ok && s.befriend(ctx, c, me, other) {
			s.mail.Notify(ctx, note(other, mailbox.FriendAccepted))
		}
	case Reject:
		clear(other, me, mailbox.FriendRequest)
		if ok, err := st.RemoveFriendRequest(ctx, other, me); ok {
			s.mail.Notify(ctx, note(other, mailbox.FriendRejected))
		} else {
			fail("reject friend request", err)
		}
	case Remove:
		fail("remove friend", st.RemoveFriendship(ctx, me, other))
	case Requests:
		list, err := st.FriendRequestsTo(ctx, me)
		fail("load friend requests", err)
		var out []bitbuf.Field
		for _, f := range list {
			out = append(out, bitbuf.Int(bitbuf.U64, f.UserID), bitbuf.Bytes(bitbuf.String, []byte(f.Name)))
		}
		return listReply(t, uint32(len(list)), out)
	case List:
		list, err := st.Friends(ctx, me)
		fail("load friends", err)
		var out []bitbuf.Field
		for _, f := range list {
			var online uint64
			if s.online(f.UserID) {
				online = 1
			}
			out = append(out, bitbuf.Int(bitbuf.U64, f.UserID), bitbuf.Bytes(bitbuf.String, []byte(f.Name)),
				bitbuf.Int(bitbuf.Bool, online))
		}
		return listReply(t, uint32(len(list)), out)
	case Block:
		if len(args) >= 2 && other != 0 {
			fail("save block", st.SetBlock(ctx, me, other, uint8(args[1].Int)))
		}
	case Blocks:
		list, err := st.Blocks(ctx, me)
		fail("load blocks", err)
		var out []bitbuf.Field
		for _, f := range list {
			out = append(out, bitbuf.Int(bitbuf.U64, f.UserID), bitbuf.Bytes(bitbuf.String, []byte(f.Name)),
				bitbuf.Int(bitbuf.U8, uint64(f.Level)))
		}
		return listReply(t, uint32(len(list)), out)
	case Message:
		if blocked, _ := st.IsBlocked(ctx, other, me); blocked || other == 0 {
			return service.Reply(t, nil)
		}
		m := note(other, mailbox.FriendMessage)
		m.Data = firstBlob(args)
		s.mail.Notify(ctx, m)
	case Invite:
		if blocked, err := st.IsBlocked(ctx, other, me); blocked || err != nil || other == 0 || other == me {
			return service.Reply(t, nil)
		}
		inv := invite{session: firstBlob(args)}
		if len(inv.session) != 8 {
			return service.Reply(t, nil)
		}
		if created, err := s.setInvite(ctx, me, other, inv); err != nil {
			c.Log().Warn("invitation refused", "reason", "lock busy", "err", err)
			return service.ErrorReply(t, 1)
		} else if !created {
			return service.Reply(t, nil)
		}
		clear(me, other, mailbox.Invite)
		m := note(other, mailbox.Invite)
		m.Data = inv.session
		s.mail.Notify(ctx, m)
	case InviteAccept, InviteReject:
		// Record the answer before clearing the notification, so a busy lock
		// leaves the invitation to answer again.
		inv, pending, err := s.takeInvite(ctx, other, me)
		if err != nil {
			c.Log().Warn("invitation answer refused", "reason", "lock busy", "err", err)
			return service.ErrorReply(t, 1)
		}
		clear(other, me, mailbox.Invite)
		if !pending {
			return service.Reply(t, nil)
		}
		typ := uint32(mailbox.InviteAccepted)
		if operation == InviteReject {
			typ = mailbox.InviteRejected
		}
		m := note(other, typ)
		m.Data = inv.session
		s.mail.Notify(ctx, m)
	default:
		c.Log().Info("friends task not implemented", "task", t.ID, "fields", len(fields))
		if t.ID == 16 || t.ID == 17 {
			return listReply(t, 0, nil)
		}
	}
	return service.Reply(t, nil)
}

// befriend makes a and b friends unless either blocked the other; a request
// between blocked players is answered but makes no friendship.
func (s *Service) befriend(ctx context.Context, c *service.Conn, a, b uint64) bool {
	made, err := c.Store().BefriendUnlessBlocked(ctx, a, b)
	if err != nil {
		c.Log().Error("save friendship", "err", err)
		return false
	}
	if !made {
		c.Log().Info("friend request answered", "friendship", false, "reason", "blocked")
	}
	return made
}

func (s *Service) acquire(ctx context.Context) bool {
	select {
	case s.lock <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) release() { <-s.lock }

// setInvite reports false for a repeat of the pending invitation, and an error
// when the invitation lock stayed busy until ctx ended.
func (s *Service) setInvite(ctx context.Context, from, to uint64, inv invite) (bool, error) {
	if !s.acquire(ctx) {
		return false, ctx.Err()
	}
	defer s.release()
	if previous, ok := s.invites[[2]uint64{from, to}]; ok && bytes.Equal(previous.session, inv.session) {
		return false, nil
	}
	inv.session = bytes.Clone(inv.session)
	s.invites[[2]uint64{from, to}] = inv
	return true, nil
}

func (s *Service) takeInvite(ctx context.Context, from, to uint64) (invite, bool, error) {
	if !s.acquire(ctx) {
		return invite{}, false, ctx.Err()
	}
	defer s.release()
	key := [2]uint64{from, to}
	inv, ok := s.invites[key]
	if !ok || inv.answered {
		return invite{}, false, nil
	}
	inv.answered = true
	s.invites[key] = inv
	return inv, true, nil
}
