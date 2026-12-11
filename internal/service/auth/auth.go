// Package auth implements bdAuthService (TCP, one connection per request).
//
// Requests use even message types; replies use type+1 and start with u32 status
// (700 = OK). Every request begins with u32 seed, u32 title id.
//
//	0x00 CreateAccount: 64-bit id (0), 0x60-byte block {u32 0xDEADBDEF, name[64],
//	     Tiger(password)}, 3DES-CBC with the fixed key DEADBEEF x4 + 8 zero bytes.
//	0x02 change password: 64-bit id, 0x20-byte block {magic, Tiger(new password)}
//	     encrypted with Tiger(old password) (LBYM buildMsg 0x73608, lobby 0xc3e8).
//	0x06 delete account: 64-bit id, 8-byte block {magic} encrypted with
//	     Tiger(password) (0x73a88, lobby 0xc548).
//	0x0A AuthAccount: 64-bit id = Tiger(name)[:8], nothing encrypted.
//
// For 0x02 and 0x06 the block decrypting to the magic proves the password.
//
// Login replies carry a 0x80-byte ticket block (magic, ids, name, session key) and
// an opaque 0x80-byte lobby ticket. Reply 0x0B encrypts the block with the
// account's Tiger(password) (the client decrypts it with its own copy and checks the
// magic), so only the account holder can use it. Reply 0x11 sends the block in the
// clear; the client accepts it for any request (verified in PCSX2, 2026-11-11).
package auth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

const (
	statusOK = 700
	// BD_AUTH_BAD_REQUEST: malformed requests and unclassified failures.
	statusFailed = 701
	// BD_AUTH_BAD_ACCOUNT. Stacked's combined Create User / Login flow maps
	// 704 to its signup branch (SLUS-212.59 0x1f3c48 -> 0x1ffe68).
	statusBadAccount = 704
	// SLUS-212.74 0x12bc88 selects the username-exists UI for 0x2c3.
	statusUsernameExists = 707

	reqCreateAccount  = 0x00
	reqChangePassword = 0x02
	reqDeleteAccount  = 0x06
	reqAuthAccount    = 0x0A
	reqAuthGuest      = 0x10
	replyTicketKeyed  = 0x0B
	replyTicketPlain  = 0x11
)

var (
	ticketMagic = []byte{0xde, 0xad, 0xbd, 0xef}
	signupKey   = append(bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, 4), make([]byte, 8)...)
)

// Mode selects how logins are answered.
type Mode string

const (
	// Verify requires a registered account and answers with the keyed 0x0B reply.
	Verify Mode = "verify"
	// Open accepts any login with the plaintext 0x11 reply (no password check).
	Open Mode = "open"
)

type Service struct {
	Game     string
	TitleID  uint32
	Protocol frame.Protocol
	Store    storage.Store
	Sessions *service.Sessions
	// Presence lets account deletion close the player's open connections.
	Presence *service.Presence
	Mode     Mode
	Log      *slog.Logger
	// AllowGuest enables the SDK's anonymous login protocol for this title only.
	// Guest identities do not create or authenticate shared password accounts.
	AllowGuest bool
	// NameID matches the title SDK's account-name hashing rule at signup.
	// The default is Tiger(name); some newer SDKs hash lowercase names
	// (FoldedNameID). Either id signs in to the account in every title.
	NameID func([]byte) uint64
	// ObserveLogin records a successful login's public IV seed for the optional
	// SvR relay rewriter. It must not block on key recovery.
	ObserveLogin func(net.Addr, uint32)
}

// Serve answers requests on one auth connection, starting with first. log is
// the connection's logger; Serve returns why the connection ended.
func (s *Service) Serve(ctx context.Context, conn net.Conn, r *bufio.Reader, first frame.Frame, log *slog.Logger) string {
	log = log.With("game", s.Game)
	for f := first; ; {
		started := time.Now()
		if f.KeepAlive {
			if _, err := conn.Write(make([]byte, s.Protocol.HeaderSize())); err != nil {
				return "write failed"
			}
		} else if reply, err := s.handle(ctx, log, f); err != nil {
			log.Warn("auth request failed", "type", f.Type, "err", err,
				"elapsed_ms", float64(time.Since(started).Microseconds())/1000)
			return "auth request failed"
		} else {
			if s.ObserveLogin != nil && (f.Type == reqAuthAccount || f.Type == reqAuthGuest) && !f.Encrypted && len(reply.Payload) > 0 {
				response, rerr := bitbuf.NewReader(reply.Payload)
				request, qerr := bitbuf.NewReader(f.Payload)
				if rerr == nil && qerr == nil {
					code, e := response.U32()
					seed, e2 := request.U32()
					if e == nil && e2 == nil && code == statusOK {
						s.ObserveLogin(conn.RemoteAddr(), seed)
					}
				}
			}
			writeStarted := time.Now()
			n, err := conn.Write(s.Protocol.Plain(reply.Type, reply.Payload))
			log.Debug("auth response sent", "type", f.Type, "bytes", n,
				"elapsed_ms", float64(time.Since(started).Microseconds())/1000,
				"write_ms", float64(time.Since(writeStarted).Microseconds())/1000, "err", err)
			if err != nil {
				return "write failed"
			}
		}
		var err error
		if f, err = s.Protocol.Read(r); err != nil {
			return service.CloseReason(err)
		}
	}
}

func (s *Service) handle(ctx context.Context, log *slog.Logger, f frame.Frame) (frame.Frame, error) {
	if f.Protocol != s.Protocol {
		return frame.Frame{}, errors.New("auth wire protocol mismatch")
	}
	if f.Encrypted {
		return frame.Frame{}, errors.New("encrypted auth request")
	}
	r, err := bitbuf.NewReader(f.Payload)
	if err != nil {
		return frame.Frame{}, err
	}
	seed, _ := r.U32()
	title, err := r.U32()
	if err != nil {
		return frame.Frame{}, err
	}
	if title != s.TitleID {
		return frame.Frame{}, fmt.Errorf("unexpected title id %d", title)
	}
	ctx, cancel := context.WithTimeout(ctx, storage.Timeout)
	defer cancel()

	switch f.Type {
	case reqAuthGuest:
		if !s.AllowGuest {
			return status(replyTicketPlain, statusFailed), nil
		}
		if r.Typed || r.Remaining() > 7 {
			return frame.Frame{}, errors.New("invalid anonymous login payload")
		}
		sess, ticket := s.Sessions.IssueGuest(s.Game, s.TitleID, s.Protocol)
		log.Info("guest login", "user_id", fmt.Sprintf("%016x", sess.UserID))
		w := bitbuf.NewWriter(false).U32(statusOK).U32(0)
		return frame.Frame{Type: replyTicketPlain, Payload: w.Raw(ticketBlock(s.TitleID, sess.UserID, sess.Name, sess.Key)).Raw(ticket).Bytes()}, nil
	case reqCreateAccount:
		return s.createAccount(ctx, log, seed, r)
	case reqAuthAccount:
		raw, err := r.Raw(8)
		if err != nil {
			return frame.Frame{}, err
		}
		return s.login(ctx, log, binary.LittleEndian.Uint64(raw))
	case reqChangePassword, reqDeleteAccount:
		return s.accountChange(ctx, log, f.Type, seed, r)
	default:
		log.Info("auth request not implemented", "type", f.Type, "seed", seed)
		return status(f.Type+1, statusOK), nil
	}
}

func (s *Service) createAccount(ctx context.Context, log *slog.Logger, seed uint32, r *bitbuf.Reader) (frame.Frame, error) {
	reply := func(code uint32) (frame.Frame, error) { return status(reqCreateAccount+1, code), nil }
	r.Raw(8) // id, zero at signup
	enc, err := r.Raw(0x60)
	if err != nil {
		return frame.Frame{}, err
	}
	block, err := dwcrypto.Decrypt(signupKey, dwcrypto.SeedIV(seed), enc)
	if err != nil {
		return frame.Frame{}, err
	}
	if !bytes.Equal(block[:4], ticketMagic) {
		log.Warn("signup block did not decrypt")
		return reply(statusFailed)
	}
	name := block[4:68]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	if len(name) == 0 {
		return reply(statusFailed)
	}
	nameID := s.NameID
	if nameID == nil {
		nameID = dwcrypto.UserID
	}
	acct := storage.Account{UserID: nameID(name), Name: string(name),
		PasswordTiger: bytes.Clone(block[68:92])}
	for _, id := range LoginIDs(acct.Name) {
		if id != acct.UserID {
			acct.Logins = append(acct.Logins, id)
		}
	}
	switch err := s.Store.CreateAccount(ctx, acct); {
	case errors.Is(err, storage.ErrExists):
		log.Info("account refused", "reason", "name exists", "user", acct.Name, "status", statusUsernameExists)
		return reply(statusUsernameExists)
	case err != nil:
		return frame.Frame{}, err
	}
	log.Info("account created", "user", acct.Name, "user_id", fmt.Sprintf("%016x", acct.UserID))
	return reply(statusOK)
}

// accountChange handles change password and delete account: both prove the
// current password by encrypting a block with it.
func (s *Service) accountChange(ctx context.Context, log *slog.Logger, msgType uint8, seed uint32,
	r *bitbuf.Reader) (frame.Frame, error) {
	reply := func(code uint32) (frame.Frame, error) { return status(msgType+1, code), nil }
	raw, err := r.Raw(8)
	if err != nil {
		return frame.Frame{}, err
	}
	size := 0x20
	if msgType == reqDeleteAccount {
		size = 8
	}
	enc, err := r.Raw(size)
	if err != nil {
		return frame.Frame{}, err
	}
	loginID := binary.LittleEndian.Uint64(raw)
	acct, err := s.Store.Account(ctx, loginID)
	if err != nil {
		log.Info("account change refused", "reason", "unknown account", "type", msgType, "user_id", fmt.Sprintf("%016x", loginID))
		return reply(statusFailed)
	}
	userID := acct.UserID
	// Prove and change under the user lock, so the password checked is the one
	// of the account changed: no deletion or re-registration can fall between.
	// No login can issue a ticket between a deletion and its cleanup either.
	unlock := s.Sessions.LockUser(userID)
	defer unlock()
	if acct, err = s.Store.Account(ctx, loginID); err != nil || acct.UserID != userID {
		log.Info("account change refused", "reason", "account changed", "type", msgType, "user_id", fmt.Sprintf("%016x", loginID))
		return reply(statusFailed)
	}
	block, err := dwcrypto.Decrypt(acct.PasswordTiger, dwcrypto.SeedIV(seed), enc)
	if err != nil || !bytes.Equal(block[:4], ticketMagic) {
		log.Info("account change refused", "reason", "wrong password", "type", msgType, "user", acct.Name)
		return reply(statusFailed)
	}
	if msgType == reqChangePassword {
		if err := s.Store.SetPassword(ctx, userID, bytes.Clone(block[4:28])); err != nil {
			return frame.Frame{}, err
		}
		log.Info("password changed", "user", acct.Name)
		return reply(statusOK)
	}
	if err := s.Store.DeleteAccount(ctx, userID); err != nil {
		return frame.Frame{}, err
	}
	// The id can be registered again; nothing issued to the old account may
	// act on the new one's shared friends and mail.
	tickets, closed := s.Sessions.RevokeUser(userID), 0
	if s.Presence != nil {
		closed = s.Presence.Disconnect(userID)
	}
	log.Info("account deleted", "user", acct.Name, "user_id", fmt.Sprintf("%016x", userID),
		"tickets_revoked", tickets, "connections_closed", closed)
	return reply(statusOK)
}

func status(msgType uint8, code uint32) frame.Frame {
	return frame.Frame{Type: msgType, Payload: bitbuf.NewWriter(false).U32(code).Bytes()}
}

// login signs in with the id the client derived from the typed name. The
// ticket and session carry the account's own id, so a player is one user in
// every title even where titles hash names differently.
func (s *Service) login(ctx context.Context, log *slog.Logger, loginID uint64) (frame.Frame, error) {
	name, userID := "", loginID
	var key []byte
	acct, err := s.Store.Account(ctx, loginID)
	if err == nil {
		// Re-read under the user lock: a deletion finishes, cleanup included,
		// before this login can issue a ticket, or starts after it.
		locked := acct.UserID
		unlock := s.Sessions.LockUser(locked)
		defer unlock()
		acct, err = s.Store.Account(ctx, loginID)
		if err == nil && acct.UserID != locked {
			// The login id moved to another account meanwhile; that one is not locked.
			log.Info("login rejected", "reason", "login id moved", "user_id", fmt.Sprintf("%016x", loginID))
			return status(replyTicketKeyed, statusBadAccount), nil
		}
	}
	switch {
	case err == nil:
		name, key, userID = acct.Name, acct.PasswordTiger, acct.UserID
	case errors.Is(err, storage.ErrNotFound) && s.Mode == Open:
	case errors.Is(err, storage.ErrNotFound):
		log.Info("login rejected", "reason", "unknown account", "user_id", fmt.Sprintf("%016x", loginID))
		return status(replyTicketKeyed, statusBadAccount), nil
	default:
		return frame.Frame{}, err
	}

	sess, ticket := s.Sessions.Issue(s.Game, s.TitleID, userID, name, s.Protocol)
	block := ticketBlock(s.TitleID, userID, name, sess.Key)
	w := bitbuf.NewWriter(false).U32(statusOK)
	msgType := uint8(replyTicketPlain)
	if s.Mode == Verify {
		var seed [4]byte
		rand.Read(seed[:])
		enc, err := dwcrypto.Encrypt(key, dwcrypto.SeedIV(binary.LittleEndian.Uint32(seed[:])), block)
		if err != nil {
			return frame.Frame{}, err
		}
		w.U32(binary.LittleEndian.Uint32(seed[:]))
		block, msgType = enc, replyTicketKeyed
	} else {
		w.U32(0)
	}
	if name != "" {
		if err := s.Store.TouchLogin(ctx, userID); err != nil {
			log.Warn("record login time", "err", err)
		}
	}
	attrs := []any{"user", name, "user_id", fmt.Sprintf("%016x", userID), "mode", s.Mode}
	if userID != loginID {
		attrs = append(attrs, "login_id", fmt.Sprintf("%016x", loginID))
	}
	log.Info("login accepted", attrs...)
	return frame.Frame{Type: msgType, Payload: w.Raw(block).Raw(ticket).Bytes()}, nil
}

// ticketBlock builds the 0x80-byte block parsed at LBYM 0x75020, packed without
// padding: magic, u8, u32 (kept by the client and echoed to the gateway), u32
// title, u32, u64, u64, name[64], session key[24].
func ticketBlock(title uint32, userID uint64, name string, key []byte) []byte {
	b := make([]byte, 0, 0x80)
	b = append(b, ticketMagic...)
	b = append(b, 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(userID))
	b = binary.LittleEndian.AppendUint32(b, title)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint64(b, userID)
	b = binary.LittleEndian.AppendUint64(b, userID)
	var n [64]byte
	copy(n[:63], name)
	b = append(b, n[:]...)
	b = append(b, key...)
	return append(b, make([]byte, 0x80-len(b))...)
}

// FoldedNameID is the id newer SDKs derive from a name: Tiger of the name with
// ASCII letters lowercased (WSOP 2008 0x33ecf0).
func FoldedNameID(name []byte) uint64 {
	folded := bytes.Clone(name)
	for i, c := range folded {
		if c >= 'A' && c <= 'Z' {
			folded[i] = c + ('a' - 'A')
		}
	}
	return dwcrypto.UserID(folded)
}

// LoginIDs lists every id a supported title derives from an account name.
func LoginIDs(name string) []uint64 {
	raw, folded := dwcrypto.UserID([]byte(name)), FoldedNameID([]byte(name))
	if raw == folded {
		return []uint64{raw}
	}
	return []uint64{raw, folded}
}
