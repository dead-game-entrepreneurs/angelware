package app_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/codbro"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/familyfeud"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

func TestSingleIPExampleIncludesMixedSDKAndNativeDiscovery(t *testing.T) {
	b, err := os.ReadFile("../../configs/single-ip.example.json")
	require.NoError(t, err)
	var c app.Config
	require.NoError(t, json.Unmarshal(b, &c))
	a, err := buildForTest(c)
	require.NoError(t, err)
	const lost = "single-IP example lost a game or created duplicate listeners"
	require.Len(t, a.TCP, 1, lost)
	require.Len(t, a.UDP, 2, lost)
	require.Len(t, a.Services, 1, lost)
	require.Len(t, a.UDP[0].Games, 4, lost)
	tcp := a.TCP["203.0.113.10:3074"]
	require.Len(t, tcp.Auth, 5, "single-IP composition lost title routing")
	require.NotNil(t, tcp.Auth[stacked.TitleID], "single-IP composition lost title routing")
	require.NotNil(t, tcp.Auth[wsop2008.TitleID], "single-IP composition lost title routing")
	// Resolution must not depend on whether v1 or v2 owns the common sockets.
	for i := range c.Games {
		switch c.Games[i].Game {
		case stacked.Key:
			c.Games[i].STUN = app.Connectivity{Mode: stun.Adaptive}
		case svr2007.Key, familyfeud.Key, wsop2008.Key:
			c.Games[i].STUN = app.Connectivity{ShareTransportWith: stacked.Key}
		case outrun2006.Key:
			c.Games[i].STUN = app.Connectivity{ShareWith: stacked.Key}
		}
	}
	a, err = buildForTest(c)
	require.NoError(t, err, "v1 owner composition failed")
	require.Len(t, a.UDP, 2, "v1 owner composition failed")
	require.Equal(t, stacked.Key, a.UDP[0].Games[0], "v1 owner composition failed")
	require.Len(t, a.UDP[0].Games, 4, "v1 owner composition failed")
}

func definitions() []title.Definition {
	return []title.Definition{svr2007.Definition(), outrun2006.Definition(), codbro.Definition(), familyfeud.Definition(), wsop2008.Definition(), stacked.Definition()}
}

func TestStackedStandaloneListener(t *testing.T) {
	a, err := buildForTest(app.Config{Games: []app.GameConfig{{Game: stacked.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"}}})
	require.NoError(t, err, "Stacked listener composition failed")
	require.Len(t, a.UDP, 1, "Stacked listener composition failed")
	require.EqualValues(t, 1, a.UDP[0].DiscoveryVersion, "Stacked listener composition failed")
	require.Equal(t, stun.Adaptive, a.UDP[0].Mode, "Stacked listener composition failed")
	require.NotNil(t, a.TCP["127.0.0.1:3074"].Auth[stacked.TitleID], "Stacked listener composition failed")
}

func TestCommonSDKTransportAndDiscoveryOnlyChild(t *testing.T) {
	config := app.Config{Games: []app.GameConfig{
		{Game: familyfeud.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{ShareTransportWith: svr2007.Key}},
		{Game: outrun2006.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{ShareWith: svr2007.Key}},
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{Mode: stun.Adaptive}, Options: []byte(`{"relay_rewrite":true,"observer":true}`)},
	}}
	built, err := buildForTest(config)
	require.NoError(t, err)
	const dup = "same-version SDK sharing created duplicate listeners or lost title routing"
	require.Len(t, built.UDP, 1, dup)
	require.Len(t, built.TCP, 1, dup)
	require.Len(t, built.TCP["127.0.0.1:3074"].Auth, 3, dup)
	require.Equal(t, stun.Adaptive, built.UDP[0].Mode, "SDK transport did not retain its policy/members")
	require.Len(t, built.UDP[0].Games, 2, "SDK transport did not retain its policy/members")
	// The socket owner need not be the title that installs a peer hook. Resolve
	// aliases before factories run, including when the hook belongs to a child.
	reversed := config
	reversed.Games = append([]app.GameConfig(nil), config.Games...)
	reversed.Games[0].STUN = app.Connectivity{Mode: stun.Adaptive}
	reversed.Games[1].STUN = app.Connectivity{ShareWith: familyfeud.Key}
	reversed.Games[2].STUN = app.Connectivity{ShareTransportWith: familyfeud.Key}
	built, err = buildForTest(reversed)
	require.NoError(t, err, "SDK owner reversal failed")
	require.Len(t, built.UDP, 1, "SDK owner reversal failed")
	require.Equal(t, familyfeud.Key, built.UDP[0].Games[0], "SDK owner reversal failed")
	for name, edit := range map[string]func(*app.Config){
		"missing owner": func(c *app.Config) { c.Games = c.Games[:1] },
		"self":          func(c *app.Config) { c.Games[0].STUN.ShareTransportWith = familyfeud.Key },
		"cycle":         func(c *app.Config) { c.Games[2].STUN = app.Connectivity{ShareTransportWith: familyfeud.Key} },
		"different discovery ports": func(c *app.Config) {
			c.Games = append(c.Games, app.GameConfig{Game: "codbro", Bind: "127.0.0.1", PublicIP: "127.0.0.1"})
			c.Games[0].STUN.ShareTransportWith = "codbro"
		},
		"native owner":      func(c *app.Config) { c.Games[0].STUN.ShareTransportWith = outrun2006.Key },
		"native child":      func(c *app.Config) { c.Games[1].STUN = app.Connectivity{ShareTransportWith: svr2007.Key} },
		"override":          func(c *app.Config) { c.Games[0].STUN.Mode = stun.Relay },
		"different bind":    func(c *app.Config) { c.Games[0].Bind = "127.0.0.2" },
		"different public":  func(c *app.Config) { c.Games[0].PublicIP = "127.0.0.2" },
		"two sharing modes": func(c *app.Config) { c.Games[0].STUN.ShareWith = svr2007.Key },
	} {
		t.Run(name, func(t *testing.T) {
			c := config
			c.Games = append([]app.GameConfig(nil), config.Games...)
			edit(&c)
			_, err := buildForTest(c)
			require.Error(t, err, "ambiguous SDK sharing accepted")
		})
	}
}

func buildForTest(c app.Config) (*app.App, error) {
	return app.Build(c, definitions(), storage.NewMemoryDB(), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestBuildComposesGamesAndSharedTCP(t *testing.T) {
	c := app.Config{Games: []app.GameConfig{
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"},
		{Game: outrun2006.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{Port: 13074, AltPort: 13075}},
		{Game: "codbro", Bind: "127.0.0.1", PublicIP: "127.0.0.1"},
	}}
	built, err := buildForTest(c)
	require.NoError(t, err)
	require.Len(t, built.TCP, 1, "capabilities did not determine listeners")
	require.Len(t, built.UDP, 3, "capabilities did not determine listeners")
	tcp := built.TCP["127.0.0.1:3074"]
	require.Len(t, tcp.Auth, 2, "TCP title routes missing")
	require.Len(t, tcp.Lobby.Applications, 2, "TCP title routes missing")
	require.False(t, tcp.Auth[svr2007.TitleID].Store == tcp.Auth[outrun2006.TitleID].Store, "games share store handle")
	require.False(t, tcp.Lobby.Applications[svr2007.Key] == tcp.Lobby.Applications[outrun2006.Key], "games share transient state")
	require.Equal(t, stun.Relay, built.UDP[2].Mode, "game defaults lost")
	require.Equal(t, stun.Direct, built.UDP[1].Mode, "game defaults lost")
}

func TestBuildRejectsAmbiguousOrUnsupportedConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name  string
		games []app.GameConfig
		want  string
	}{
		{"unknown", []app.GameConfig{{Game: "unknown"}}, "unknown game"},
		{"duplicate", []app.GameConfig{{Game: svr2007.Key, PublicIP: "127.0.0.1"}, {Game: svr2007.Key, PublicIP: "127.0.0.1"}}, "duplicate enabled"},
		{"overlap", []app.GameConfig{{Game: svr2007.Key, PublicIP: "127.0.0.1"}, {Game: outrun2006.Key, PublicIP: "127.0.0.2"}}, "UDP"},
		{"wildcard", []app.GameConfig{{Game: svr2007.Key, Bind: "0.0.0.0", PublicIP: "127.0.0.1"}, {Game: outrun2006.Key, Bind: "127.0.0.2", PublicIP: "127.0.0.2"}}, "UDP"},
		{"outrun relay", []app.GameConfig{{Game: outrun2006.Key, PublicIP: "127.0.0.1", STUN: app.Connectivity{Mode: stun.Relay}}}, "direct"},
		{"invalid options", []app.GameConfig{{Game: svr2007.Key, PublicIP: "127.0.0.1", Options: []byte(`{"typo":true}`)}}, "unknown field"},
		{"stun only", []app.GameConfig{{Game: "codbro", PublicIP: "127.0.0.1", TCPPort: 3074}}, "no TCP"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildForTest(app.Config{Games: tt.games})
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestNativePortsOnSeparateAddresses(t *testing.T) {
	built, err := buildForTest(app.Config{Games: []app.GameConfig{{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"}, {Game: outrun2006.Key, Bind: "127.0.0.2", PublicIP: "127.0.0.2"}}})
	require.NoError(t, err)
	require.Len(t, built.TCP, 2, "separate native endpoints not composed")
	require.Len(t, built.UDP, 2, "separate native endpoints not composed")
}

func TestOptionalNativeTransportAndPortConflicts(t *testing.T) {
	config := app.Config{Games: []app.GameConfig{{Game: outrun2006.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", Options: []byte(`{"native_relay":true}`)}}}
	built, err := buildForTest(config)
	require.NoError(t, err)
	require.Len(t, built.Services, 1, "native relay not composed")
	require.Equal(t, "127.0.0.1:3658", built.Services[0].UDPAddress().String(), "native relay not composed")
	config.Games[0].STUN = app.Connectivity{Port: 3658, AltPort: 3659}
	_, err = buildForTest(config)
	require.ErrorContains(t, err, "UDP", "missing native UDP conflict")
}

func TestSharedDiscoveryResolvesAfterOwnerAndPreservesGameIsolation(t *testing.T) {
	config := app.Config{Games: []app.GameConfig{
		{Game: outrun2006.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{ShareWith: svr2007.Key}, Options: []byte(`{"native_relay":true}`)},
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{Mode: stun.Adaptive}},
	}}
	built, err := buildForTest(config)
	require.NoError(t, err)
	const dup = "shared discovery bound duplicate sockets or lost native relay"
	require.Len(t, built.TCP, 1, dup)
	require.Len(t, built.UDP, 1, dup)
	require.Len(t, built.Services, 1, dup)
	require.Len(t, built.TCP["127.0.0.1:3074"].Auth, 2, "shared TCP title routing lost")
	for name, edit := range map[string]func(*app.Config){
		"missing owner":     func(c *app.Config) { c.Games = c.Games[:1] },
		"override":          func(c *app.Config) { c.Games[0].STUN.Port = 13074 },
		"different address": func(c *app.Config) { c.Games[0].Bind = "127.0.0.2" },
		"traversal owner":   func(c *app.Config) { c.Games[1].STUN = app.Connectivity{ShareWith: outrun2006.Key} },
	} {
		t.Run(name, func(t *testing.T) {
			c := config
			c.Games = append([]app.GameConfig(nil), config.Games...)
			edit(&c)
			_, err := buildForTest(c)
			require.Error(t, err, "ambiguous discovery sharing accepted")
		})
	}
}

func TestMMP3SharesExistingListeners(t *testing.T) {
	c := app.Config{Games: []app.GameConfig{
		{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{Mode: stun.Adaptive}},
		{Game: familyfeud.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{ShareTransportWith: svr2007.Key}},
		{Game: wsop2008.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1", STUN: app.Connectivity{ShareTransportWith: svr2007.Key}},
	}}
	a, err := buildForTest(c)
	require.NoError(t, err)
	require.Len(t, a.TCP, 1, "MMP3 created duplicate listeners")
	require.Len(t, a.UDP, 1, "MMP3 created duplicate listeners")
	require.Len(t, a.UDP[0].Games, 3, "MMP3 created duplicate listeners")
	auth := a.TCP["127.0.0.1:3074"].Auth
	require.Equal(t, frame.MMP3, auth[wsop2008.TitleID].Protocol, "incorrect protocol binding")
	require.Equal(t, frame.Legacy, auth[svr2007.TitleID].Protocol, "incorrect protocol binding")
	require.Equal(t, frame.Legacy, auth[familyfeud.TitleID].Protocol, "incorrect protocol binding")
}
