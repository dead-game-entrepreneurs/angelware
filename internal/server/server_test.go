package server

import (
	"bufio"
	"bytes"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

// These cases call readFirst directly; wire-level suites live in tests/server
// and tests/games (tests/support/titletest builds the same server).
func multiTCP(t *testing.T) *TCP {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := service.NewSessions()
	db := storage.NewMemoryDB()
	presence := service.NewPresence()
	tcp := &TCP{Auth: map[uint32]*auth.Service{}, Lobby: &service.Gateway{Sessions: sessions, Applications: map[string]service.Application{}}, Log: log}
	for _, d := range []title.Definition{svr2007.Definition(), outrun2006.Definition(), familyfeud.Definition(), wsop2008.Definition(), stacked.Definition()} {
		r, err := d.Build(title.Env{Info: d.Info, Store: db.ForGame(d.Info.Key), Sessions: sessions, Presence: presence, AuthMode: auth.Verify, Log: log})
		require.NoError(t, err)
		tcp.Auth[d.Info.TitleIDs[0]] = r.Auth
		tcp.Lobby.Applications[d.Info.Key] = r.Lobby
	}
	return tcp
}

func TestFirstFrameBindsProtocolToTitleAndTicket(t *testing.T) {
	s := multiTCP(t)
	for _, p := range []frame.Protocol{frame.Legacy, frame.MMP3} {
		other := frame.MMP3
		title := svr2007.TitleID
		if p == frame.MMP3 {
			other = frame.Legacy
			title = wsop2008.TitleID
		}
		_, ticket := s.Lobby.Sessions.Issue("test", title, 1, "test", p)
		s.Lobby.Applications["test"] = s.Lobby.Applications[svr2007.Key]
		for _, wire := range [][]byte{
			other.Plain(10, bitbuf.NewWriter(true).U32(42).U32(title).Raw(make([]byte, 8)).Bytes()),
			other.Plain(7, bitbuf.NewWriter(true).U32(42).U32(0).Raw(ticket).Bytes()),
		} {
			_, err := s.readFirst(bufio.NewReader(bytes.NewReader(wire)))
			require.Error(t, err, "accepted wrong wire protocol %d", other)
		}
	}
	// A peer cannot force a 2 GB allocation with a u32 length prefix.
	_, err := s.readFirst(bufio.NewReader(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0x7f, 0, 10})))
	require.Error(t, err, "oversized first frame accepted")
}

func TestMMP3RetailPreambleLeavesQueuedTasks(t *testing.T) {
	s := multiTCP(t)
	_, ticket := s.Lobby.Sessions.Issue(wsop2008.Key, wsop2008.TitleID, 123, "test", frame.MMP3)
	hello := frame.MMP3.Plain(7, bitbuf.NewWriter(true).U32(123).U32(42).Raw(ticket).Bytes())
	require.Len(t, hello, 144, "retail hello size %d", len(hello))
	// Retail capture: eight raw introduction bytes, a 144-byte hello, and
	// three 25-byte encrypted tasks can arrive in a single TCP segment.
	wire := append([]byte{180, 0, 0, 0, 0, 0x3c, 0, 0}, hello...)
	task := append([]byte{21, 0, 0, 0, 1, 0, 0, 0, 0}, make([]byte, 16)...)
	for range 3 {
		wire = append(wire, task...)
	}
	r := bufio.NewReader(bytes.NewReader(wire))
	first, err := s.readFirst(r)
	require.NoError(t, err, "retail intro rejected")
	require.Equal(t, frame.MMP3, first.Protocol, "retail intro rejected")
	require.EqualValues(t, 7, first.Type, "retail intro rejected")
	require.Equal(t, hello[6:], first.Payload, "retail intro rejected")
	for range 3 {
		f, err := frame.MMP3.Read(r)
		require.NoError(t, err, "queued task consumed by intro")
		require.True(t, f.Encrypted, "queued task consumed by intro")
		require.Len(t, f.Payload, 16, "queued task consumed by intro")
	}
	wire[0] = 181
	_, err = s.readFirst(bufio.NewReader(bytes.NewReader(wire)))
	require.Error(t, err, "accepted unknown SDK preamble")
}
