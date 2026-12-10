package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/codbro"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

// Synthetic names that must never appear in the public document.
var secretNames = []string{
	"stats-host-alpha", "stats-guest-bravo", "Ringmaster Zed", // WWE accounts and the host's room name
	"outrun-charlie", "Sunset Lobby", // OutRun host and lobby strings
	"FeudRoomDelta",            // Family Feud room name
	"poker-echo", "Echo Table", // WSOP account and table name
	"stacked-fox", "Foxtrot Felt", // Stacked account and table name
}

func statsSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	f, err := os.Open("testdata/stats-v1.schema.json")
	require.NoError(t, err)
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	require.NoError(t, err)
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	require.NoError(t, c.AddResource("stats-v1.schema.json", doc))
	s, err := c.Compile("stats-v1.schema.json")
	require.NoError(t, err)
	return s
}

// getStats fetches /api/v1/stats, checks the headers the spec requires and
// validates the body against the schema.
func getStats(t *testing.T, a *app.App) ([]byte, app.Stats) {
	t.Helper()
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	body := rec.Body.Bytes()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, statsSchema(t).Validate(inst), "%s", body)
	var doc app.Stats
	require.NoError(t, json.Unmarshal(body, &doc))
	return body, doc
}

func game(t *testing.T, doc app.Stats, slug string) app.StatsGame {
	t.Helper()
	for _, g := range doc.Games {
		if g.Slug == slug {
			return g
		}
	}
	require.Failf(t, "missing game", "%s not in %+v", slug, doc)
	return app.StatsGame{}
}

func blobs(sizes ...int) []bitbuf.Field {
	var f []bitbuf.Field
	for _, n := range sizes {
		f = append(f, bitbuf.Bytes(bitbuf.Blob, make([]byte, n)))
	}
	return f
}
func i32s(vs ...int32) []bitbuf.Field {
	var f []bitbuf.Field
	for _, v := range vs {
		f = append(f, bitbuf.Int(bitbuf.I32, uint64(uint32(v))))
	}
	return f
}
func str(s string) bitbuf.Field { return bitbuf.Bytes(bitbuf.String, []byte(s)) }
func create(info []bitbuf.Field) []bitbuf.Field {
	return append([]bitbuf.Field{titletest.U8(0)}, info...)
}

// Every title, driven over the wire the way consoles use it, reports its
// players and rooms in a document that matches the shared schema and carries
// no names or addresses.
func TestStatsDocumentReportsEveryTitle(t *testing.T) {
	b, err := os.ReadFile("../../configs/single-ip.example.json")
	require.NoError(t, err)
	var c app.Config
	require.NoError(t, json.Unmarshal(b, &c))
	a, err := buildForTest(c)
	require.NoError(t, err)
	s := a.TCP["203.0.113.10:3074"]
	require.NotNil(t, s)

	signup := func(title uint32, name string) {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(title, name, name+"-pw")))
		require.EqualValues(t, 700, code, "signup %s", name)
	}

	// WWE: a ranked room on arena 4, match type 12, with entrances and CAS
	// (game fields 0 ranked, 1 host name, 2 arena, 3 CAS, 7 entrance, 9 match type).
	signup(svr2007.TitleID, "stats-host-alpha")
	signup(svr2007.TitleID, "stats-guest-bravo")
	wweHost := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "stats-host-alpha", "stats-host-alpha-pw")
	wweGuest := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "stats-guest-bravo", "stats-guest-bravo-pw")
	wwe := append(blobs(25, 8, 16), i32s(2, 0, 0, 0)...)
	wwe = append(wwe, i32s(1)...)
	wwe = append(wwe, str("Ringmaster Zed"))
	wwe = append(wwe, i32s(4, 1, 0, -1<<31, 1<<31-1, 1, 0, 12, 0, 0, 0, 10, 0, 0, 0)...)
	count, _ := wweHost.Task(5, 1, 1, create(wwe)...).U32()
	require.EqualValues(t, 1, count)
	wweGuest.Task(8, 1, 4, titletest.U8(0)) // online without a room
	// A second client on the same account is a second live session (stats-v1).
	titletest.LoginGatewayFor(t, s, svr2007.TitleID, "stats-guest-bravo", "stats-guest-bravo-pw").Task(8, 1, 4, titletest.U8(0))

	// OutRun: one game integer, host and lobby strings, thirteen criteria.
	signup(outrun2006.TitleID, "outrun-charlie")
	outrun := titletest.LoginGatewayFor(t, s, outrun2006.TitleID, "outrun-charlie", "outrun-charlie-pw")
	or := append(blobs(25, 8, 16), i32s(6, 1, 0, 0, 0)...)
	or = append(or, str("outrun-charlie"), str("Sunset Lobby"))
	or = append(or, i32s(0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)...)
	count, _ = outrun.Task(5, 1, 1, create(or)...).U32()
	require.EqualValues(t, 1, count)

	// Family Feud: a guest's room as create setup 0x19be58 fills it.
	feud, _ := titletest.GuestGateway(t, s)
	ff := append(blobs(25, 8, 16), i32s(2, 1, 0, 0)...)
	ff = append(ff, str("FeudRoomDelta"))
	ff = append(ff, i32s(5, 101)...)
	count, _ = feud.Task(5, 1, 1, create(ff)...).U32()
	require.EqualValues(t, 1, count)

	// WSOP 2008 (MMP3): thirteen integers, the table name, two integers.
	_, code := titletest.Status(t, titletest.DialMMP3(t, s).Exchange(titletest.MMP3Signup("poker-echo", "poker-echo-pw")))
	require.EqualValues(t, 700, code)
	poker := titletest.OpenMMP3(t, s, "poker-echo", "poker-echo-pw")
	ws := append(blobs(25, 8, 16), i32s(6, 2, 0, 0)...)
	ws = append(ws, i32s(0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)...)
	ws = append(ws, str("Echo Table"))
	ws = append(ws, i32s(0, 1)...)
	count, _ = poker.Task(5, 1, create(ws)...).U32()
	require.EqualValues(t, 1, count)

	// Stacked: slots are free and maximum seats (7,0,8,0 with the host seated).
	signup(stacked.TitleID, "stacked-fox")
	fox := titletest.LoginGatewayFor(t, s, stacked.TitleID, "stacked-fox", "stacked-fox-pw")
	fox.SignedStatus = true
	st := append(blobs(33, 8, 16), i32s(7, 0, 8, 0)...)
	for range 25 {
		st = append(st, bitbuf.Int(bitbuf.U32, 0))
	}
	st = append(st, i32s(0, 0, 0)...)
	st = append(st, str("Foxtrot Felt"))
	fox.Task(5, 1, 1, create(st)...)

	body, doc := getStats(t, a)

	require.Equal(t, app.StatsSchema, doc.Schema)
	require.Equal(t, "angelware", doc.Service)
	var slugs []string
	for _, g := range doc.Games {
		slugs = append(slugs, g.Slug)
		require.Equal(t, "PS2", g.Platform)
		require.NotEmpty(t, g.Name)
	}
	require.Equal(t, []string{"svr2007", "outrun2006", "codbro", "familyfeud", "wsop2008", "stacked"}, slugs, "registration order")

	w := game(t, doc, svr2007.Key)
	require.Equal(t, 3, w.PlayersOnline, "one per connected client")
	require.Equal(t, 1, w.PlayersInLobbies)
	require.Len(t, w.Lobbies, 1)
	l := w.Lobbies[0]
	require.Equal(t, "waiting", l.State)
	require.Equal(t, 1, l.Players, "the host is in the room before the slot counts include them")
	require.Equal(t, 2, *l.MaxPlayers)
	require.Equal(t, "match type 12", *l.GameType)
	require.Equal(t, "arena 4", *l.Map)
	require.Equal(t, map[string]any{"ranked": true, "entrances": true, "created_superstars": true}, l.Attributes)
	require.Nil(t, l.StartedAt)

	for slug, want := range map[string][2]int{outrun2006.Key: {1, 6}, familyfeud.Key: {1, 2}, wsop2008.Key: {2, 6}, stacked.Key: {1, 8}} {
		g := game(t, doc, slug)
		require.Equal(t, 1, g.PlayersOnline, slug)
		require.Len(t, g.Lobbies, 1, slug)
		require.Equal(t, want[0], g.Lobbies[0].Players, slug)
		require.Equal(t, want[1], *g.Lobbies[0].MaxPlayers, slug)
		require.Nil(t, g.Lobbies[0].GameType, slug)
		require.Nil(t, g.Lobbies[0].Map, slug)
		require.Empty(t, g.Lobbies[0].Attributes, slug)
	}
	require.Equal(t, 1, game(t, doc, wsop2008.Key).PlayersInLobbies, "never more players in rooms than online")
	bro := game(t, doc, "codbro")
	require.Zero(t, bro.PlayersOnline)
	require.Empty(t, bro.Lobbies)

	// Privacy: no synthetic account, room or lobby name, and no address.
	for _, name := range secretNames {
		require.NotContains(t, string(body), name)
	}
	require.NotContains(t, string(body), "203.0.113.")
	require.NotContains(t, string(body), "127.0.0.1")

	// A room closes with its host's connection, and the host goes offline.
	wweHost.Conn.Close()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		_, doc = getStats(t, a)
		w = game(t, doc, svr2007.Key)
		if w.PlayersOnline == 2 && len(w.Lobbies) == 0 && w.PlayersInLobbies == 0 {
			break
		}
		require.True(t, time.Now().Before(deadline), "room outlived its host: %+v", w)
	}
}

// A title with nobody online, or without a lobby at all, still appears.
func TestStatsListsTitlesWithNobodyOnline(t *testing.T) {
	a, err := app.Build(app.Config{Games: []app.GameConfig{
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"},
		{Game: "codbro", Bind: "127.0.0.1", PublicIP: "127.0.0.1"},
	}}, []title.Definition{svr2007.Definition(), codbro.Definition()}, storage.NewMemoryDB(), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	body, doc := getStats(t, a)
	require.Len(t, doc.Games, 2)
	for _, g := range doc.Games {
		require.Zero(t, g.PlayersOnline, g.Slug)
		require.Zero(t, g.PlayersInLobbies, g.Slug)
		require.NotNil(t, g.Lobbies, g.Slug)
		require.Empty(t, g.Lobbies, g.Slug)
	}
	require.Contains(t, string(body), `"lobbies":[]`)
}

// The listener serves both paths over loopback and the healthcheck uses it.
func TestHTTPListenerServesHealthAndStats(t *testing.T) {
	ports := map[int]bool{}
	for len(ports) < 4 { // availablePort closes its listener, so calls can repeat
		ports[availablePort(t)] = true
	}
	var p []int
	for port := range ports {
		p = append(p, port)
	}
	port := p[0]
	cfg := app.Config{HTTPBind: "127.0.0.1", HTTPPort: port, Games: []app.GameConfig{{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1",
		TCPPort: p[1], STUN: app.Connectivity{Port: p[2], AltPort: p[3]}}}}
	defs := []title.Definition{svr2007.Definition()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx, cfg, defs, slog.New(slog.DiscardHandler)) }()
	t.Cleanup(func() { cancel(); <-done })
	require.Eventually(t, func() bool { return app.Health(cfg, defs) == nil }, 2*time.Second, 20*time.Millisecond)

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	res, err := http.Get(base + "/healthz")
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	res, err = http.Get(base + "/api/v1/stats")
	require.NoError(t, err)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	require.Contains(t, string(body), `"slug":"svr2007"`)
	res, err = http.Post(base+"/api/v1/stats", "application/json", nil)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusMethodNotAllowed, res.StatusCode)
}

func TestHTTPPortCannotOverlapAGameListener(t *testing.T) {
	_, err := buildForTest(app.Config{HTTPBind: "127.0.0.1", HTTPPort: 3074, Games: []app.GameConfig{{Game: svr2007.Key, Bind: "0.0.0.0", PublicIP: "127.0.0.1"}}})
	require.ErrorContains(t, err, "overlaps")
	_, err = buildForTest(app.Config{HTTPBind: "localhost", HTTPPort: 18100, Games: []app.GameConfig{{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"}}})
	require.Error(t, err)
}
