package server

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/princebyyourlogic/angelware/internal/games/familyfeud"
	"github.com/princebyyourlogic/angelware/internal/games/outrun2006"
	"github.com/princebyyourlogic/angelware/internal/games/stacked"
	"github.com/princebyyourlogic/angelware/internal/games/svr2007"
	"github.com/princebyyourlogic/angelware/internal/games/wsop2008"
	"github.com/princebyyourlogic/angelware/internal/protocol/bitbuf"
	"github.com/princebyyourlogic/angelware/internal/protocol/dwcrypto"
	"github.com/princebyyourlogic/angelware/internal/protocol/frame"
	"github.com/princebyyourlogic/angelware/internal/service"
	"github.com/princebyyourlogic/angelware/internal/service/auth"
	"github.com/princebyyourlogic/angelware/internal/storage"
	"github.com/princebyyourlogic/angelware/internal/title"
)

func multiTCP(t *testing.T) (*TCP, *storage.MemoryDB) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := service.NewSessions()
	db := storage.NewMemoryDB()
	presence := service.NewPresence()
	tcp := &TCP{Auth: map[uint32]*auth.Service{}, Lobby: &service.Gateway{Sessions: sessions, Applications: map[string]service.Application{}, Log: log}, Log: log}
	for _, d := range []title.Definition{svr2007.Definition(), outrun2006.Definition(), familyfeud.Definition(), wsop2008.Definition(), stacked.Definition()} {
		r, err := d.Build(title.Env{Info: d.Info, Store: db.ForGame(d.Info.Key), Sessions: sessions, Presence: presence, AuthMode: auth.Verify, Log: log})
		if err != nil {
			t.Fatal(err)
		}
		tcp.Auth[d.Info.TitleIDs[0]] = r.Auth
		tcp.Lobby.Applications[d.Info.Key] = r.Lobby
	}
	return tcp, db
}
func TestSharedAccountWorksAcrossGamesWithoutSharingRooms(t *testing.T) {
	s, db := multiTCP(t)
	if _, code := status(t, dial(t, s).roundTrip(signupFor(svr2007.TitleID, "same-name", "shared-password"))); code != 700 {
		t.Fatal("signup failed")
	}
	if _, code := status(t, dial(t, s).roundTrip(signupFor(outrun2006.TitleID, "same-name", "other-password"))); code != 707 {
		t.Fatalf("duplicate shared account status %d, want 707", code)
	}
	wwe := loginGatewayFor(t, s, svr2007.TitleID, "same-name", "shared-password")
	outrun := loginGatewayFor(t, s, outrun2006.TitleID, "same-name", "shared-password")
	// OutRun's service 8 bootstrap has no WWE profile side effects.
	outrun.task(8, 1, 1, bitbuf.Int(bitbuf.U8, 0))
	// Session data from the PS2 serializer: shared base plus game flag, two names,
	// and thirteen menu fields. The same user's WWE connection cannot retrieve it.
	info := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)), bitbuf.Int(bitbuf.I32, 6), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Bytes(bitbuf.String, []byte("same-name")), bitbuf.Bytes(bitbuf.String, []byte("race"))}
	for range 13 {
		info = append(info, bitbuf.Int(bitbuf.I32, 0))
	}
	args := append([]bitbuf.Field{bitbuf.Int(bitbuf.U8, 0)}, info...)
	r := outrun.task(5, 2, 1, args...)
	count, _ := r.U32()
	id, _ := r.Field()
	key, _ := r.Field()
	if count != 1 || len(id.Bytes) != 8 || len(key.Bytes) != 16 {
		t.Fatal("OutRun room was not created")
	}
	r = wwe.task(5, 3, 4, bitbuf.Int(bitbuf.U8, 0), id)
	if count, _ := r.U32(); count != 0 {
		t.Fatal("WWE retrieved an OutRun room")
	}
	r = wwe.task(5, 4, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1))
	if count, _ := r.U32(); count != 0 {
		t.Fatal("WWE search returned an OutRun room")
	}
	// A distinct guest can find and fetch that room inside OutRun.
	if _, code := status(t, dial(t, s).roundTrip(signupFor(outrun2006.TitleID, "guest", "guest-password"))); code != 700 {
		t.Fatal("guest signup")
	}
	guest := loginGatewayFor(t, s, outrun2006.TitleID, "guest", "guest-password")
	query := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 25)}
	for range 13 {
		query = append(query, bitbuf.Int(bitbuf.I32, 0x7fffffff))
	}
	r = guest.task(5, 5, 5, query...)
	if count, _ := r.U32(); count != 1 {
		t.Fatal("guest did not find OutRun room")
	}
	found, _ := r.Fields()
	if len(found) != 23 || !bytes.Equal(found[1].Bytes, id.Bytes) {
		t.Fatal("OutRun session reply layout changed")
	}
	// OutRun's six unsigned stats columns and 64-bit ghost ID survive storage and readback.
	row := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 42), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 9000)}
	for i := range 6 {
		row = append(row, bitbuf.Int(bitbuf.U32, uint64(i+10)))
	}
	row = append(row, bitbuf.Int(bitbuf.I64, 0xfedcba9876543210))
	outrun.task(4, 6, 1, row...)
	r = outrun.task(4, 7, 5, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 42), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 10))
	count, _ = r.U32()
	total, _ := r.U32()
	fields, _ := r.Fields()
	if count != 1 || total != 1 || len(fields) != 11 || fields[1].Type != bitbuf.U64 || fields[10].Type != bitbuf.I64 || fields[10].Int != 0xfedcba9876543210 {
		t.Fatalf("OutRun stats reply: %v", fields)
	}
	if count, _ := db.ForGame(svr2007.Key).StatsTotal(context.Background(), 42); count != 0 {
		t.Fatal("stats crossed games")
	}
	// Bootstrap query must not masquerade as WWE CreateProfile.
	_, code := outrun.taskStatus(8, 8, 1, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Bytes(bitbuf.Blob, make([]byte, 48)))
	if code == 0 {
		t.Fatal("OutRun accepted WWE's profile shape")
	}
}
func TestUnknownAuthTitleRejected(t *testing.T) {
	s, _ := multiTCP(t)
	client, server := net.Pipe()
	defer client.Close()
	go s.handle(context.Background(), server)
	client.SetDeadline(time.Now().Add(time.Second))
	if _, err := client.Write(loginFor(999999, "unknown")); err != nil {
		t.Fatal(err)
	}
	if _, err := frame.Read(bufio.NewReader(client)); err != io.EOF {
		t.Fatalf("unknown title: %v", err)
	}
}

// WSOP hashes lowercased names; the other titles hash the name as typed. Both
// ids sign in to the one account, which keeps the id of the title that made it.
func TestMixedCaseAccountSignsInWhereTitlesHashNamesDifferently(t *testing.T) {
	s, _ := multiTCP(t)
	if _, code := status(t, dial(t, s).roundTrip(signupFor(svr2007.TitleID, "MixedCase", "pw"))); code != 700 {
		t.Fatal("signup failed")
	}
	if _, code := status(t, dialMMP3(t, s).exchange(mmpSignup("MixedCase", "other"))); code != 707 {
		t.Fatalf("WSOP signup for an existing name: status %d, want 707", code)
	}
	if _, code := status(t, dial(t, s).roundTrip(signupFor(svr2007.TitleID, "mixedcase", "other"))); code != 707 {
		t.Fatalf("signup differing only in case: status %d, want 707", code)
	}
	if _, code := status(t, dialMMP3(t, s).exchange(mmpSignup("OtherCase", "pw2"))); code != 700 {
		t.Fatal("WSOP signup failed")
	}
	watcher := loginGatewayFor(t, s, svr2007.TitleID, "OtherCase", "pw2")
	poker := openMMP3(t, s, "MixedCase", "pw")
	poker.task(8, 1, bitbuf.Int(bitbuf.U8, 0))
	otherID := auth.FoldedNameID([]byte("OtherCase"))
	poker.task(9, 1, bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.U64, dwcrypto.UserID([]byte("OtherCase"))))
	m := watcher.push()
	if m[0].Int != 1 || m[5].Int != dwcrypto.UserID([]byte("MixedCase")) || string(m[6].Bytes) != "MixedCase" {
		t.Fatalf("request from a WSOP login carries the account's own id: %v", m)
	}
	r := watcher.task(9, 2, 19, u8(0))
	if n, _ := r.U32(); n != 1 {
		t.Fatal("request addressed by the other title's id did not reach the account")
	}
	if requests, _ := s.Lobby.Applications[svr2007.Key].(*service.Runtime).Store.FriendRequestsTo(context.Background(), otherID); len(requests) != 1 {
		t.Fatal("request is not stored under the account's own id")
	}
}

func TestFriendsAndPresenceAreSharedAcrossTitles(t *testing.T) {
	s, _ := multiTCP(t)
	for _, name := range []string{"alpha", "beta"} {
		if _, code := status(t, dial(t, s).roundTrip(signupFor(svr2007.TitleID, name, "pw"))); code != 700 {
			t.Fatal("signup failed")
		}
	}
	alphaID, betaID := dwcrypto.UserID([]byte("alpha")), dwcrypto.UserID([]byte("beta"))
	alpha := loginGatewayFor(t, s, svr2007.TitleID, "alpha", "pw")
	beta := openMMP3(t, s, "beta", "pw")
	ctx := bitbuf.Int(bitbuf.U8, 0)
	beta.task(8, 1, ctx)

	alpha.task(9, 1, 1, u8(0), u64(betaID))
	if m := beta.push(); m[0].Int != 1 || m[5].Int != alphaID {
		t.Fatalf("WWE friend request did not reach the WSOP player: %v", m)
	}
	beta.task(9, 2, ctx, bitbuf.Int(bitbuf.U64, alphaID))
	if m := alpha.push(); m[0].Int != 2 || m[5].Int != betaID {
		t.Fatalf("WSOP acceptance did not reach the WWE player: %v", m)
	}
	r := alpha.task(9, 2, 5, u8(0))
	n, _ := r.U32()
	friends, _ := r.Fields()
	if n != 1 || friends[0].Int != betaID || friends[2].Int != 1 {
		t.Fatalf("friend online in another title is listed offline: %v", friends)
	}
	beta.conn.Close()
	if m := alpha.push(); m[0].Int != 10 || m[5].Int != betaID {
		t.Fatalf("leaving the other title was not announced: %v", m)
	}
	r = alpha.task(9, 3, 5, u8(0))
	r.U32()
	if friends, _ = r.Fields(); friends[2].Int != 0 {
		t.Fatal("friend still listed online")
	}
}

// Stacked's mailbox fails a poll holding a message it cannot decode, so shared
// notifications it lacks (friend messages) must wait for a title that has them.
func TestSharedNotificationsReachOnlyTitlesThatDecodeThem(t *testing.T) {
	s, _ := multiTCP(t)
	for _, name := range []string{"sender", "reader"} {
		if _, code := status(t, dial(t, s).roundTrip(signupFor(svr2007.TitleID, name, "pw"))); code != 700 {
			t.Fatal("signup failed")
		}
	}
	readerID := dwcrypto.UserID([]byte("reader"))
	sender := loginGatewayFor(t, s, svr2007.TitleID, "sender", "pw")
	sender.task(9, 1, 1, u8(0), u64(readerID))
	sender.task(9, 2, 12, u8(0), u64(readerID), bitbuf.Int(bitbuf.U32, 4), bitbuf.Bytes(bitbuf.Blob, []byte("gg")), bitbuf.Int(bitbuf.U32, 0))

	stackedReader := loginGatewayFor(t, s, stacked.TitleID, "reader", "pw")
	stackedReader.signedStatus = true
	f, err := stackedReader.task(6, 1, 1, u8(0), bitbuf.Int(bitbuf.Bool, 0)).Fields()
	if err != nil || len(f) != 8 || f[0].Int != 1 || f[1].Int != 1 {
		t.Fatalf("Stacked poll should show only the friend request: %v %v", f, err)
	}
	stackedReader.conn.Close()
	msgs := loginGatewayFor(t, s, svr2007.TitleID, "reader", "pw").fetch(1)
	if len(msgs) != 2 || msgs[0][0].Int != 1 || msgs[1][0].Int != 8 {
		t.Fatalf("WWE fetch: %v", msgs)
	}
}
