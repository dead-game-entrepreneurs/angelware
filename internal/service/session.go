package service

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"github.com/princebyyourlogic/angelware/internal/protocol/frame"
)

const (
	TicketSize = 0x80 // the client forwards these 1024 bits verbatim
	KeySize    = 24   // 3DES session key for lobby traffic
	ttl        = 15 * time.Minute
)

var ticketMagic = [4]byte{'A', 'N', 'G', 'L'}

type Session struct {
	Token    [16]byte
	Game     string
	TitleID  uint32
	Protocol frame.Protocol
	UserID   uint64
	Name     string
	Key      []byte
	Guest    bool // temporary identity, never a password account
	expires  time.Time
}

// Sessions issues the lobby tickets handed out at login and redeemed when
// the client opens the lobby service gateway.
type Sessions struct {
	mu       sync.Mutex
	sessions map[[16]byte]Session
	// revocations counts RevokeUser calls; revoked records each user's last.
	revocations uint64
	revoked     map[uint64]uint64
}

func NewSessions() *Sessions { return &Sessions{sessions: map[[16]byte]Session{}} }

// Issue creates a session and returns its opaque lobby ticket.
func (r *Sessions) Issue(game string, title uint32, userID uint64, name string, protocol frame.Protocol) (Session, []byte) {
	return r.issue(game, title, userID, name, false, protocol)
}

// IssueGuest creates a fresh identity for an anonymous title login. Neither the
// request seed nor the client's IP is a persistent account identifier.
func (r *Sessions) IssueGuest(game string, title uint32, protocol frame.Protocol) (Session, []byte) {
	var id [8]byte
	for binary.LittleEndian.Uint64(id[:]) == 0 {
		rand.Read(id[:])
	}
	user := binary.LittleEndian.Uint64(id[:])
	return r.issue(game, title, user, fmt.Sprintf("Guest%08x", uint32(user)), true, protocol)
}

// Mark is taken before reading an account; IssueSince then refuses a ticket
// if that user was revoked (the account deleted) after the mark.
func (r *Sessions) Mark() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.revocations
}

// IssueSince issues a session unless userID was revoked after mark.
func (r *Sessions) IssueSince(mark uint64, game string, title uint32, userID uint64, name string, protocol frame.Protocol) (Session, []byte, bool) {
	s, ticket := r.issueChecked(game, title, userID, name, false, protocol, mark)
	return s, ticket, ticket != nil
}

func (r *Sessions) issue(game string, title uint32, userID uint64, name string, guest bool, protocol frame.Protocol) (Session, []byte) {
	return r.issueChecked(game, title, userID, name, guest, protocol, ^uint64(0))
}

// issueChecked stores the session unless userID was revoked after mark; the
// check and the store share the lock, so a revocation cannot fall between.
func (r *Sessions) issueChecked(game string, title uint32, userID uint64, name string, guest bool, protocol frame.Protocol, mark uint64) (Session, []byte) {
	var token [16]byte
	rand.Read(token[:])
	s := Session{Token: token, Game: game, Protocol: protocol, TitleID: title, UserID: userID, Name: name, Key: make([]byte, KeySize), Guest: guest, expires: time.Now().Add(ttl)}
	rand.Read(s.Key)

	ticket := make([]byte, TicketSize)
	copy(ticket, ticketMagic[:])
	copy(ticket[4:], token[:])
	binary.LittleEndian.PutUint64(ticket[20:], userID)

	r.mu.Lock()
	defer r.mu.Unlock()
	if mark != ^uint64(0) && r.revoked[userID] > mark {
		return Session{}, nil
	}
	now := time.Now()
	for k, v := range r.sessions {
		if now.After(v.expires) {
			delete(r.sessions, k)
		}
	}
	r.sessions[token] = s
	return s, ticket
}

// Redeem looks up the session for a ticket. Tickets stay valid until they expire so
// a client can reconnect to the gateway after a dropped connection.
func (r *Sessions) Redeem(ticket []byte) (Session, bool) {
	if len(ticket) < 20 || [4]byte(ticket[:4]) != ticketMagic {
		return Session{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[[16]byte(ticket[4:20])]
	if !ok || time.Now().After(s.expires) {
		return Session{}, false
	}
	return s, true
}

// RevokeUser forgets every ticket issued to a user, so none can open a new
// gateway connection, and stops logins already under way from getting one.
// It returns how many tickets there were.
func (r *Sessions) RevokeUser(userID uint64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.revoked == nil {
		r.revoked = map[uint64]uint64{}
	}
	r.revocations++
	r.revoked[userID] = r.revocations
	n := 0
	for k, v := range r.sessions {
		if v.UserID == userID {
			delete(r.sessions, k)
			n++
		}
	}
	return n
}
