// Package storage holds persistent data. Accounts, their login ids, friends,
// friend requests, blocks and friend notifications are shared by every title;
// profiles, stats, files and invitations belong to one title.
package storage

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"
)

var (
	ErrNotFound = errors.New("storage: not found")
	ErrExists   = errors.New("storage: already exists")
)

// Account is a DemonWare account. UserID is the id the title that created it
// derives from the name (Tiger(name)[:8], or of the lowercased name in newer
// SDKs). PasswordTiger is the Tiger hash the client sends at signup and uses as
// its login key. It is password-equivalent for this protocol, so treat the
// column as a secret.
type Account struct {
	UserID        uint64
	Name          string
	PasswordTiger []byte
	// Logins are the other ids titles derive from the same name; each signs
	// in to this account. CreateAccount adds UserID itself.
	Logins []uint64
}

// LoginRule lists every id a title may derive from an account name.
type LoginRule func(name string) []uint64

// Profile is a versioned game-owned record. The game codec interprets Payload.
type Profile struct {
	Version int
	Payload []byte
}

// StatsRow is one leaderboard write (lobby service 4, task 1).
type StatsRow struct {
	Board  int32
	Flag   uint8
	Rating int64
	Values []int32
	Extra  []byte
}

// Accounts addresses the credential directory shared by every game.
type Accounts interface {
	// CreateAccount fails with ErrExists when the name or any login id is taken.
	CreateAccount(ctx context.Context, a Account) error
	// Account finds the account a login id signs in to; its UserID is the
	// account's own id, which may differ from the login id.
	Account(ctx context.Context, loginID uint64) (Account, error)
	TouchLogin(ctx context.Context, userID uint64) error
	SetPassword(ctx context.Context, userID uint64, passwordTiger []byte) error
	// DeleteAccount removes the shared identity and its data across every game.
	DeleteAccount(ctx context.Context, userID uint64) error
}

// Store combines shared identity with permanently scoped gameplay data.
type Store interface {
	Accounts
	Profile(ctx context.Context, userID uint64, kind string) (Profile, error)
	SetProfile(ctx context.Context, userID uint64, kind string, record Profile) error
	DeleteProfile(ctx context.Context, userID uint64) error
	WriteStats(ctx context.Context, userID uint64, row StatsRow) error
	DeleteStats(ctx context.Context, userID uint64, board int32) error
	Social
	Leaderboards
	Files
}

// Memory is an in-process Store for tests and quick local runs. Titles of one
// MemoryDB share its accounts and social data.
type Memory struct {
	game     string
	shared   *memShared
	database *MemoryDB
	mu       sync.Mutex
	profiles map[profileKey]Profile
	stats    map[[2]int64]StatsRow
	f        memFiles
}

// memShared is the cross-title part of a MemoryDB.
type memShared struct {
	mu       sync.Mutex
	accounts map[uint64]Account
	logins   map[uint64]uint64 // login id -> user id
	created  map[uint64]int    // creation order, for the login backfill
	nextMail uint64
	mail     map[uint64]memMessage
	requests map[[2]uint64][]byte // (from, to) -> data
	friends  map[[2]uint64]bool   // both directions
	blocks   map[[2]uint64]uint8
}

type memMessage struct {
	Message
	game string // empty when Shared
}

func newMemShared() *memShared {
	return &memShared{accounts: map[uint64]Account{}, logins: map[uint64]uint64{}, created: map[uint64]int{}, mail: map[uint64]memMessage{},
		requests: map[[2]uint64][]byte{}, friends: map[[2]uint64]bool{}, blocks: map[[2]uint64]uint8{}}
}

// NewMemory is a single-title store.
func NewMemory() *Memory { return newMemory("memory", newMemShared()) }

func newMemory(game string, shared *memShared) *Memory {
	return &Memory{game: game, shared: shared, profiles: map[profileKey]Profile{}, stats: map[[2]int64]StatsRow{}}
}

func (m *Memory) CreateAccount(_ context.Context, a Account) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := append([]uint64{a.UserID}, a.Logins...)
	for _, existing := range s.accounts {
		if existing.UserID == a.UserID || existing.Name == a.Name {
			return ErrExists
		}
	}
	for _, id := range ids {
		if _, taken := s.logins[id]; taken {
			return ErrExists
		}
	}
	a.PasswordTiger = append([]byte{}, a.PasswordTiger...)
	a.Logins = nil
	s.accounts[a.UserID] = a
	s.created[a.UserID] = len(s.created)
	for _, id := range ids {
		s.logins[id] = a.UserID
	}
	return nil
}

func (m *Memory) Account(_ context.Context, id uint64) (Account, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[s.logins[id]]
	if !ok {
		return Account{UserID: id}, ErrNotFound
	}
	a.PasswordTiger = append([]byte{}, a.PasswordTiger...)
	return a, nil
}

func (m *Memory) TouchLogin(context.Context, uint64) error { return nil }

func (m *Memory) SetPassword(_ context.Context, id uint64, pw []byte) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return ErrNotFound
	}
	a.PasswordTiger = append([]byte{}, pw...)
	s.accounts[id] = a
	return nil
}

// backfillLogins adds rule's ids to accounts oldest first; ids already taken
// stay with their holder.
func (s *memShared) backfillLogins(rule LoginRule) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := make([]uint64, 0, len(s.accounts))
	for id := range s.accounts {
		users = append(users, id)
	}
	slices.SortFunc(users, func(a, b uint64) int { return s.created[a] - s.created[b] })
	added := 0
	for _, user := range users {
		for _, id := range rule(s.accounts[user].Name) {
			if _, taken := s.logins[id]; !taken {
				s.logins[id] = user
				added++
			}
		}
	}
	return added
}

func (m *Memory) DeleteAccount(_ context.Context, id uint64) error {
	if m.database != nil {
		return m.database.deleteAccount(id)
	}
	m.shared.deleteAccount(id)
	m.deleteGameData(id)
	return nil
}

func (s *memShared) deleteAccount(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accounts, id)
	delete(s.created, id)
	for login, user := range s.logins {
		if user == id {
			delete(s.logins, login)
		}
	}
	for k, msg := range s.mail {
		if msg.To == id || msg.From == id {
			delete(s.mail, k)
		}
	}
	for k := range s.requests {
		if k[0] == id || k[1] == id {
			delete(s.requests, k)
		}
	}
	for k := range s.friends {
		if k[0] == id || k[1] == id {
			delete(s.friends, k)
		}
	}
	for k := range s.blocks {
		if k[0] == id || k[1] == id {
			delete(s.blocks, k)
		}
	}
}

func (m *Memory) deleteGameData(id uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.profiles {
		if k.user == id {
			delete(m.profiles, k)
		}
	}
	for k := range m.stats {
		if uint64(k[0]) == id {
			delete(m.stats, k)
		}
	}
	for k, f := range m.f.files {
		if f.Owner == id {
			delete(m.f.files, k)
		}
	}
}

type profileKey struct {
	user uint64
	kind string
}

func (m *Memory) Profile(_ context.Context, id uint64, kind string) (Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.profiles[profileKey{id, kind}]
	if !ok {
		return p, ErrNotFound
	}
	p.Payload = append([]byte(nil), p.Payload...)
	return p, nil
}
func (m *Memory) SetProfile(_ context.Context, id uint64, kind string, p Profile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.Payload = append([]byte(nil), p.Payload...)
	m.profiles[profileKey{id, kind}] = p
	return nil
}
func (m *Memory) DeleteProfile(_ context.Context, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.profiles {
		if k.user == id {
			delete(m.profiles, k)
		}
	}
	return nil
}

func (m *Memory) WriteStats(_ context.Context, id uint64, row StatsRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats[[2]int64{int64(id), int64(row.Board)}] = row
	return nil
}

func (m *Memory) DeleteStats(_ context.Context, id uint64, board int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.stats, [2]int64{int64(id), int64(board)})
	return nil
}

// Stats returns a stored row (tests).
func (m *Memory) Stats(id uint64, board int32) (StatsRow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.stats[[2]int64{int64(id), int64(board)}]
	return r, ok
}

// names returns account names for ids, sorted by id.
func (s *memShared) names(ids []uint64) map[uint64]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[uint64]string, len(ids))
	for _, id := range ids {
		out[id] = s.accounts[id].Name
	}
	return out
}

func sortIDs(ids []uint64) { sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] }) }

func (m *Memory) Close() {}

// Timeout bounds every store call made while handling a client request.
const Timeout = 5 * time.Second
