package storage

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Message is a stored mailbox notification (lobby service 6), kept until the
// recipient's game acknowledges it, so offline players get it at their next login.
type Message struct {
	ID       uint64
	To       uint64
	Type     uint32 // 1 friend request ... 8 friend message; see service/mailbox
	From     uint64
	FromName string
	Small    uint16 // the u16 some message types carry
	Data     []byte // first blob
	Data2    []byte // second blob (invites)
	Created  time.Time
	// Shared messages are delivered in any title; others only in the title
	// that stored them.
	Shared bool
}

// Contact is one entry of a friend, request or block list.
type Contact struct {
	UserID uint64
	Name   string
	Level  uint8 // block level (blocks only)
}

// Social is the persistent part of friends, blocks and the mailbox. Friends,
// requests and blocks are shared by every title.
type Social interface {
	Enqueue(ctx context.Context, m Message) (uint64, error)
	// Inbox lists this title's messages and the shared ones of the given types.
	Inbox(ctx context.Context, user uint64, shared []uint32, offset, limit int) ([]Message, error)
	// Ack and ClearMessages reach this title's messages and the shared ones.
	Ack(ctx context.Context, user, messageID uint64) error
	// ClearMessages resolves pending notifications of one type from one sender.
	ClearMessages(ctx context.Context, to, from uint64, typ uint32) error

	// AddFriendRequest reports whether the request is new (a repeat is not stored twice).
	AddFriendRequest(ctx context.Context, from, to uint64, data []byte) (bool, error)
	// RemoveFriendRequest reports whether a request existed.
	RemoveFriendRequest(ctx context.Context, from, to uint64) (bool, error)
	FriendRequestsTo(ctx context.Context, to uint64) ([]Contact, error)
	AddFriendship(ctx context.Context, a, b uint64) error
	// BefriendUnlessBlocked adds a friendship only if neither player blocked
	// the other, atomically with SetBlock; it reports whether it did.
	BefriendUnlessBlocked(ctx context.Context, a, b uint64) (bool, error)
	AreFriends(ctx context.Context, a, b uint64) (bool, error)
	RemoveFriendship(ctx context.Context, a, b uint64) error
	Friends(ctx context.Context, user uint64) ([]Contact, error)
	SetBlock(ctx context.Context, user, target uint64, level uint8) error
	Blocks(ctx context.Context, user uint64) ([]Contact, error)
	IsBlocked(ctx context.Context, user, target uint64) (bool, error)
}

// --- in-memory -------------------------------------------------------------

// visible reports whether this title's inbox shows msg.
func (m *Memory) visible(msg memMessage, shared []uint32) bool {
	if msg.Shared {
		return slices.Contains(shared, msg.Type)
	}
	return msg.game == m.game
}

func (m *Memory) Enqueue(_ context.Context, msg Message) (uint64, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextMail++
	msg.ID, msg.Created = s.nextMail, time.Now()
	stored := memMessage{Message: msg}
	if !msg.Shared {
		stored.game = m.game
	}
	s.mail[msg.ID] = stored
	return msg.ID, nil
}

func (m *Memory) Inbox(_ context.Context, user uint64, shared []uint32, offset, limit int) ([]Message, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Message
	for _, msg := range s.mail {
		if msg.To == user && m.visible(msg, shared) {
			out = append(out, msg.Message)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *Memory) Ack(_ context.Context, user, id uint64) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg, ok := s.mail[id]; ok && msg.To == user && (msg.Shared || msg.game == m.game) {
		delete(s.mail, id)
	}
	return nil
}

func (m *Memory) ClearMessages(_ context.Context, to, from uint64, typ uint32) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, msg := range s.mail {
		if msg.To == to && msg.From == from && msg.Type == typ && (msg.Shared || msg.game == m.game) {
			delete(s.mail, id)
		}
	}
	return nil
}

func (m *Memory) AddFriendRequest(_ context.Context, from, to uint64, data []byte) (bool, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.requests[[2]uint64{from, to}]; ok {
		return false, nil
	}
	s.requests[[2]uint64{from, to}] = data
	return true, nil
}

func (m *Memory) RemoveFriendRequest(_ context.Context, from, to uint64) (bool, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.requests[[2]uint64{from, to}]
	delete(s.requests, [2]uint64{from, to})
	return ok, nil
}

func (m *Memory) FriendRequestsTo(_ context.Context, to uint64) ([]Contact, error) {
	s := m.shared
	s.mu.Lock()
	var ids []uint64
	for k := range s.requests {
		if k[1] == to {
			ids = append(ids, k[0])
		}
	}
	s.mu.Unlock()
	return m.contacts(ids, nil), nil
}

func (m *Memory) AddFriendship(_ context.Context, a, b uint64) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	s.friends[[2]uint64{a, b}], s.friends[[2]uint64{b, a}] = true, true
	return nil
}

func (m *Memory) BefriendUnlessBlocked(_ context.Context, a, b uint64) (bool, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blocks[[2]uint64{a, b}]; ok {
		return false, nil
	}
	if _, ok := s.blocks[[2]uint64{b, a}]; ok {
		return false, nil
	}
	s.friends[[2]uint64{a, b}], s.friends[[2]uint64{b, a}] = true, true
	return true, nil
}

func (m *Memory) AreFriends(_ context.Context, a, b uint64) (bool, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.friends[[2]uint64{a, b}], nil
}

func (m *Memory) RemoveFriendship(_ context.Context, a, b uint64) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.friends, [2]uint64{a, b})
	delete(s.friends, [2]uint64{b, a})
	return nil
}

func (m *Memory) Friends(_ context.Context, user uint64) ([]Contact, error) {
	s := m.shared
	s.mu.Lock()
	var ids []uint64
	for k := range s.friends {
		if k[0] == user {
			ids = append(ids, k[1])
		}
	}
	s.mu.Unlock()
	return m.contacts(ids, nil), nil
}

func (m *Memory) SetBlock(_ context.Context, user, target uint64, level uint8) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blocks[[2]uint64{user, target}] = level
	return nil
}

func (m *Memory) Blocks(_ context.Context, user uint64) ([]Contact, error) {
	s := m.shared
	s.mu.Lock()
	var ids []uint64
	levels := map[uint64]uint8{}
	for k, lv := range s.blocks {
		if k[0] == user {
			ids = append(ids, k[1])
			levels[k[1]] = lv
		}
	}
	s.mu.Unlock()
	return m.contacts(ids, levels), nil
}

func (m *Memory) IsBlocked(_ context.Context, user, target uint64) (bool, error) {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.blocks[[2]uint64{user, target}]
	return ok, nil
}

func (m *Memory) contacts(ids []uint64, levels map[uint64]uint8) []Contact {
	sortIDs(ids)
	names := m.shared.names(ids)
	out := make([]Contact, 0, len(ids))
	for _, id := range ids {
		out = append(out, Contact{UserID: id, Name: names[id], Level: levels[id]})
	}
	return out
}

// --- PostgreSQL --------------------------------------------------------------

func (p *Postgres) Enqueue(ctx context.Context, m Message) (uint64, error) {
	var game *string
	if !m.Shared {
		game = &p.game
	}
	var id int64
	err := p.pool.QueryRow(ctx, `
		INSERT INTO mailbox (game_id, to_id, type, from_id, from_name, small, data, data2)
		VALUES ($8, $1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		int64(m.To), int64(m.Type), int64(m.From), m.FromName, int32(m.Small), m.Data, m.Data2, game).Scan(&id)
	return uint64(id), err
}

func (p *Postgres) Inbox(ctx context.Context, user uint64, shared []uint32, offset, limit int) ([]Message, error) {
	types := make([]int64, len(shared))
	for i, t := range shared {
		types[i] = int64(t)
	}
	rows, err := p.pool.Query(ctx, `
		SELECT id, type, from_id, from_name, small, data, data2, created_at, game_id IS NULL
		FROM mailbox WHERE to_id = $1 AND (game_id = $4 OR (game_id IS NULL AND type = ANY($5)))
		ORDER BY id OFFSET $2 LIMIT $3`, int64(user), offset, limit, p.game, types)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var id, typ, from int64
		var small int32
		if err := rows.Scan(&id, &typ, &from, &m.FromName, &small, &m.Data, &m.Data2, &m.Created, &m.Shared); err != nil {
			return nil, err
		}
		m.ID, m.To, m.Type, m.From, m.Small = uint64(id), user, uint32(typ), uint64(from), uint16(small)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (p *Postgres) Ack(ctx context.Context, user, id uint64) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM mailbox WHERE (game_id = $3 OR game_id IS NULL) AND id = $1 AND to_id = $2`, int64(id), int64(user), p.game)
	return err
}

func (p *Postgres) ClearMessages(ctx context.Context, to, from uint64, typ uint32) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM mailbox WHERE (game_id = $4 OR game_id IS NULL) AND to_id = $1 AND from_id = $2 AND type = $3`,
		int64(to), int64(from), int64(typ), p.game)
	return err
}

func (p *Postgres) AddFriendRequest(ctx context.Context, from, to uint64, data []byte) (bool, error) {
	tag, err := p.pool.Exec(ctx, `
		INSERT INTO friend_requests (from_id, to_id, data) VALUES ($1, $2, $3)
		ON CONFLICT (from_id, to_id) DO NOTHING`,
		int64(from), int64(to), data)
	return tag.RowsAffected() > 0, err
}

func (p *Postgres) RemoveFriendRequest(ctx context.Context, from, to uint64) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM friend_requests WHERE from_id = $1 AND to_id = $2`, int64(from), int64(to))
	return tag.RowsAffected() > 0, err
}

func (p *Postgres) FriendRequestsTo(ctx context.Context, to uint64) ([]Contact, error) {
	return p.contacts(ctx, `
		SELECT r.from_id, coalesce(a.name, ''), 0 FROM friend_requests r
		LEFT JOIN accounts a ON a.user_id = r.from_id WHERE r.to_id = $1 ORDER BY r.created_at`, to)
}

func (p *Postgres) AddFriendship(ctx context.Context, a, b uint64) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO friends (user_id, friend_id) VALUES ($1, $2), ($2, $1) ON CONFLICT DO NOTHING`,
		int64(a), int64(b))
	return err
}

// pairLock serializes BefriendUnlessBlocked with SetBlock for one pair of
// players, whichever order they are named in.
func pairLock(ctx context.Context, tx pgx.Tx, a, b uint64) error {
	if a > b {
		a, b = b, a
	}
	h := fnv.New64a()
	binary.Write(h, binary.LittleEndian, [2]uint64{a, b})
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(h.Sum64()))
	return err
}

func (p *Postgres) BefriendUnlessBlocked(ctx context.Context, a, b uint64) (bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := pairLock(ctx, tx, a, b); err != nil {
		return false, err
	}
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blocks WHERE (user_id, blocked_id) IN (($1, $2), ($2, $1)))`,
		int64(a), int64(b)).Scan(&blocked); err != nil || blocked {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO friends (user_id, friend_id) VALUES ($1, $2), ($2, $1) ON CONFLICT DO NOTHING`,
		int64(a), int64(b)); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (p *Postgres) AreFriends(ctx context.Context, a, b uint64) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM friends WHERE user_id = $1 AND friend_id = $2)`,
		int64(a), int64(b)).Scan(&ok)
	return ok, err
}

func (p *Postgres) RemoveFriendship(ctx context.Context, a, b uint64) error {
	_, err := p.pool.Exec(ctx, `
		DELETE FROM friends WHERE (user_id = $1 AND friend_id = $2) OR (user_id = $2 AND friend_id = $1)`,
		int64(a), int64(b))
	return err
}

func (p *Postgres) Friends(ctx context.Context, user uint64) ([]Contact, error) {
	return p.contacts(ctx, `
		SELECT f.friend_id, coalesce(a.name, ''), 0 FROM friends f
		LEFT JOIN accounts a ON a.user_id = f.friend_id WHERE f.user_id = $1 ORDER BY a.name`, user)
}

func (p *Postgres) SetBlock(ctx context.Context, user, target uint64, level uint8) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := pairLock(ctx, tx, user, target); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO blocks (user_id, blocked_id, level) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, blocked_id) DO UPDATE SET level = $3`, int64(user), int64(target), int16(level)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) Blocks(ctx context.Context, user uint64) ([]Contact, error) {
	return p.contacts(ctx, `
		SELECT b.blocked_id, coalesce(a.name, ''), b.level FROM blocks b
		LEFT JOIN accounts a ON a.user_id = b.blocked_id WHERE b.user_id = $1 ORDER BY a.name`, user)
}

func (p *Postgres) IsBlocked(ctx context.Context, user, target uint64) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blocks WHERE user_id = $1 AND blocked_id = $2)`,
		int64(user), int64(target)).Scan(&ok)
	return ok, err
}

func (p *Postgres) contacts(ctx context.Context, query string, user uint64) ([]Contact, error) {
	rows, err := p.pool.Query(ctx, query, int64(user))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	for rows.Next() {
		var id int64
		var level int16
		var c Contact
		if err := rows.Scan(&id, &c.Name, &level); err != nil {
			return nil, err
		}
		c.UserID, c.Level = uint64(id), uint8(level)
		out = append(out, c)
	}
	return out, rows.Err()
}
