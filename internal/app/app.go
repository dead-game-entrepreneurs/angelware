// Package app composes enabled games and owns process resources and listeners.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/game"
	"github.com/dead-game-entrepreneurs/angelware/internal/server"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
)

type App struct {
	TCP      map[string]*server.TCP
	UDP      []*stun.Server
	Services []title.PacketService
	// HTTP is the loopback listener's address, or "" when it is disabled.
	HTTP   string
	Log    *slog.Logger
	titles []publicTitle
}

// publicTitle is an enabled title as the stats document reports it.
type publicTitle struct {
	info     game.Info
	activity title.Activity
	order    int
}

func Build(c Config, definitions []title.Definition, db storage.Database, log *slog.Logger) (*App, error) {
	registry := map[string]title.Definition{}
	order := map[string]int{}
	for i, d := range definitions {
		order[d.Info.Key] = i
		if d.Info.Key == "" || d.Build == nil {
			return nil, fmt.Errorf("invalid game definition")
		}
		if _, ok := registry[d.Info.Key]; ok {
			return nil, fmt.Errorf("duplicate game definition %s", d.Info.Key)
		}
		registry[d.Info.Key] = d
	}
	if c.AuthMode == "" {
		c.AuthMode = auth.Verify
	}
	if c.AuthMode != auth.Verify && c.AuthMode != auth.Open {
		return nil, fmt.Errorf("invalid auth_mode %q", c.AuthMode)
	}
	if len(c.Games) == 0 {
		return nil, fmt.Errorf("no games enabled")
	}
	app := &App{TCP: map[string]*server.TCP{}, Log: log}
	sessions := service.NewSessions()
	presence := service.NewPresence()
	enabled := map[string]bool{}
	type socket struct {
		bind netip.Addr
		port int
		game string
	}
	var udp []socket
	owners := map[string]*stun.Server{}
	type sharedDiscovery struct {
		game, owner  string
		bind, public netip.Addr
		version      uint16
		log          *slog.Logger
	}
	var shared []sharedDiscovery
	type configuredGame struct {
		spec         GameConfig
		definition   title.Definition
		bind, public netip.Addr
		connectivity *stun.Server
	}
	var configured []configuredGame
	for _, spec := range c.Games {
		d, ok := registry[spec.Game]
		if !ok {
			return nil, fmt.Errorf("unknown game %q", spec.Game)
		}
		if enabled[d.Info.Key] {
			return nil, fmt.Errorf("duplicate enabled game %q", d.Info.Key)
		}
		enabled[d.Info.Key] = true
		if spec.Bind == "" {
			spec.Bind = "0.0.0.0"
		}
		bind, err := netip.ParseAddr(spec.Bind)
		if err != nil || !bind.Is4() {
			return nil, fmt.Errorf("%s: bind must be IPv4", d.Info.Key)
		}
		public, err := netip.ParseAddr(spec.PublicIP)
		if err != nil || !public.Is4() || public.IsUnspecified() {
			return nil, fmt.Errorf("%s: public_ip must be reachable IPv4", d.Info.Key)
		}
		glog := log.With("game", d.Info.Key)
		var connectivity *stun.Server
		if spec.STUN.ShareTransportWith != "" {
			if d.Info.DiscoveryOnly || d.Info.DiscoveryVersion < 1 || d.Info.DiscoveryVersion > 2 || d.Info.STUNPort == 0 {
				return nil, fmt.Errorf("%s cannot share the SDK transport", d.Info.Key)
			}
			sc := spec.STUN
			sc.ShareTransportWith = ""
			if sc != (Connectivity{}) {
				return nil, fmt.Errorf("%s: share_transport_with cannot override listener settings or share_with", d.Info.Key)
			}
		} else if spec.STUN.ShareWith != "" {
			if !d.Info.DiscoveryOnly || d.Info.DiscoveryVersion == 0 || d.Info.STUNPort == 0 {
				return nil, fmt.Errorf("%s cannot share discovery: native peer transport and an SDK wire version are required", d.Info.Key)
			}
			sc := spec.STUN
			sc.ShareWith = ""
			if sc != (Connectivity{}) {
				return nil, fmt.Errorf("%s: share_with cannot override discovery listener settings", d.Info.Key)
			}
			shared = append(shared, sharedDiscovery{d.Info.Key, spec.STUN.ShareWith, bind, public, d.Info.DiscoveryVersion, glog.With("svc", "stun")})
		} else if d.Info.STUNPort != 0 {
			sc := spec.STUN
			if sc.Port == 0 {
				sc.Port = d.Info.STUNPort
			}
			if sc.AltPort == 0 {
				sc.AltPort = d.Info.AltPort
			}
			if sc.Mode == "" {
				sc.Mode = d.Info.Mode
			}
			if sc.RelayPorts == "" {
				sc.RelayPorts = "20000-20199"
			}
			if sc.MaxClients == 0 {
				sc.MaxClients = 64
			}
			if sc.DirectWindow == 0 {
				sc.DirectWindow = 1
			}
			lo, hi, err := portRange(sc.RelayPorts)
			if err != nil {
				return nil, err
			}
			cfg := stun.Config{PublicIP: public, Port: sc.Port, AltPort: sc.AltPort, Mode: sc.Mode, RelayLo: lo, RelayHi: hi, RelayMaxClients: sc.MaxClients, DirectWindow: time.Duration(sc.DirectWindow * float64(time.Second))}
			if err = cfg.Validate(); err != nil {
				return nil, fmt.Errorf("%s: %w", d.Info.Key, err)
			}
			for _, port := range []int{sc.Port, sc.AltPort} {
				for _, used := range udp {
					if port == used.port && (used.bind == bind || used.bind.IsUnspecified() || bind.IsUnspecified()) {
						return nil, fmt.Errorf("UDP %s:%d conflicts between %s and %s; use separate bind IPs for games with overlapping ports", spec.Bind, port, used.game, d.Info.Key)
					}
				}
				udp = append(udp, socket{bind, port, d.Info.Key})
			}
			connectivity = &stun.Server{Config: cfg, Bind: spec.Bind, Log: glog.With("svc", "stun"), DiscoveryVersion: d.Info.DiscoveryVersion, Games: []string{d.Info.Key}}
			owners[d.Info.Key] = connectivity
		} else if spec.STUN.Port != 0 || spec.STUN.AltPort != 0 || spec.STUN.Mode != "" {
			return nil, fmt.Errorf("%s has no connectivity service", d.Info.Key)
		}
		configured = append(configured, configuredGame{spec: spec, definition: d, bind: bind, public: public, connectivity: connectivity})
		if connectivity != nil {
			app.UDP = append(app.UDP, connectivity)
		}
	}
	// Resolve shared sockets before constructing runtimes. A common SDK server
	// owns generic peer state; game factories still own rooms, auth and hooks.
	for i := range configured {
		g := &configured[i]
		key := g.spec.STUN.ShareTransportWith
		if key == "" {
			continue
		}
		owner := owners[key]
		d := registry[key]
		if owner == nil || d.Info.DiscoveryOnly || d.Info.STUNPort != g.definition.Info.STUNPort || d.Info.AltPort != g.definition.Info.AltPort {
			return nil, fmt.Errorf("%s: transport owner %q must have its own SDK listener with the same discovery ports", g.definition.Info.Key, key)
		}
		if owner.Bind != g.bind.String() || owner.PublicIP != g.public {
			return nil, fmt.Errorf("%s: shared transport must use the owner's bind and public_ip", g.definition.Info.Key)
		}
		if err := owner.AddTransport(g.definition.Info.DiscoveryVersion); err != nil {
			return nil, fmt.Errorf("%s: %w", g.definition.Info.Key, err)
		}
		g.connectivity = owner
		owner.Games = append(owner.Games, g.definition.Info.Key)
		owner.Log = log.With("svc", "stun", "transport", key)
	}
	for _, share := range shared {
		owner := owners[share.owner]
		if owner == nil {
			return nil, fmt.Errorf("%s: discovery owner %q must have its own enabled listener", share.game, share.owner)
		}
		if owner.Bind != share.bind.String() || owner.PublicIP != share.public {
			return nil, fmt.Errorf("%s: shared discovery must use the owner's bind and public_ip", share.game)
		}
		if err := owner.AddDiscovery(share.version, share.log); err != nil {
			return nil, fmt.Errorf("%s: %w", share.game, err)
		}
	}
	for _, g := range configured {
		spec, d, bind, public, connectivity := g.spec, g.definition, g.bind, g.public, g.connectivity
		glog := log.With("game", d.Info.Key)

		runtime, err := d.Build(title.Env{Info: d.Info, Presence: presence, Bind: bind, PublicIP: public, Store: db.ForGame(d.Info.Key), Sessions: sessions, AuthMode: c.AuthMode, Log: glog, Connectivity: connectivity, Settings: spec.Options})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Info.Key, err)
		}

		activity := runtime.Activity
		if rt, ok := runtime.Lobby.(*service.Runtime); ok && activity == nil {
			activity = rt
		}
		app.titles = append(app.titles, publicTitle{info: d.Info, activity: activity, order: order[d.Info.Key]})

		for _, svc := range runtime.Services {
			address := svc.UDPAddress()
			if !address.IsValid() || !address.Addr().Is4() || address.Port() == 0 {
				return nil, fmt.Errorf("%s: invalid UDP service address", d.Info.Key)
			}
			for _, used := range udp {
				if int(address.Port()) == used.port && (address.Addr() == used.bind || address.Addr().IsUnspecified() || used.bind.IsUnspecified()) {
					return nil, fmt.Errorf("UDP %s conflicts between %s and %s", address, used.game, d.Info.Key)
				}
			}
			udp = append(udp, socket{address.Addr(), int(address.Port()), d.Info.Key})
			app.Services = append(app.Services, svc)
		}
		enabled := []any{}
		if connectivity != nil {
			enabled = append(enabled, "stun_port", connectivity.Config.Port, "stun_mode", connectivity.Config.Mode)
		}
		if owner := spec.STUN.ShareTransportWith + spec.STUN.ShareWith; owner != "" {
			enabled = append(enabled, "stun_shared_with", owner)
		}
		for _, svc := range runtime.Services {
			enabled = append(enabled, "udp_service", svc.UDPAddress().String())
		}
		if rt, ok := runtime.Lobby.(*service.Runtime); ok {
			enabled = append(enabled, "lobby_services", rt.Services())
		}
		if len(d.Info.TitleIDs) == 0 {
			if spec.TCPPort != 0 {
				return nil, fmt.Errorf("%s has no TCP service", d.Info.Key)
			}
			glog.Info("title enabled", enabled...)
			continue
		}
		if runtime.Auth == nil || runtime.Lobby == nil {
			return nil, fmt.Errorf("%s: missing auth or lobby", d.Info.Key)
		}
		port := spec.TCPPort
		if port == 0 {
			port = d.Info.TCPPort
		}
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("%s: invalid TCP port", d.Info.Key)
		}
		address := net.JoinHostPort(spec.Bind, strconv.Itoa(port))
		for existing := range app.TCP {
			host, p, _ := net.SplitHostPort(existing)
			if p == strconv.Itoa(port) && existing != address && (host == "0.0.0.0" || bind.IsUnspecified()) {
				return nil, fmt.Errorf("TCP wildcard bind overlaps %s", existing)
			}
		}
		tcp := app.TCP[address]
		if tcp == nil {
			tcp = &server.TCP{Auth: map[uint32]*auth.Service{}, Lobby: &service.Gateway{Sessions: sessions, Applications: map[string]service.Application{}}, Log: log}
			app.TCP[address] = tcp
		}
		tcp.Lobby.Applications[d.Info.Key] = runtime.Lobby
		glog.Info("title enabled", append(enabled, "tcp", address, "title_ids", d.Info.TitleIDs)...)
		for _, title := range d.Info.TitleIDs {
			if _, ok := tcp.Auth[title]; ok {
				return nil, fmt.Errorf("duplicate title %d on %s", title, address)
			}
			a := *runtime.Auth
			a.TitleID = title
			tcp.Auth[title] = &a
		}
	}
	slices.SortStableFunc(app.titles, func(a, b publicTitle) int { return a.order - b.order })
	if c.HTTPPort != 0 {
		bind, err := netip.ParseAddr(c.HTTPBind)
		if err != nil || !bind.Is4() {
			return nil, fmt.Errorf("http bind must be IPv4")
		}
		if c.HTTPPort < 1 || c.HTTPPort > 65535 {
			return nil, fmt.Errorf("invalid HTTP port %d", c.HTTPPort)
		}
		port := strconv.Itoa(c.HTTPPort)
		for existing := range app.TCP {
			host, p, _ := net.SplitHostPort(existing)
			if p == port && (host == c.HTTPBind || host == "0.0.0.0" || bind.IsUnspecified()) {
				return nil, fmt.Errorf("HTTP port %s overlaps game listener %s", port, existing)
			}
		}
		app.HTTP = net.JoinHostPort(c.HTTPBind, port)
	}
	return app, nil
}

func Run(ctx context.Context, c Config, definitions []title.Definition, log *slog.Logger) error {
	var db storage.Database = storage.NewMemoryDB()
	if c.DatabaseURL != "" {
		pg, err := storage.OpenPostgres(ctx, c.DatabaseURL)
		if err != nil {
			return err
		}
		db = pg
	} else {
		log.Warn("memory store in use", "reason", "no database url")
	}
	defer db.Close()
	if added, err := db.BackfillLogins(ctx, auth.LoginIDs); err != nil {
		return err
	} else if added > 0 {
		log.Info("account login ids added", "ids", added)
	}
	app, err := Build(c, definitions, db, log)
	if err != nil {
		return err
	}
	return app.Run(ctx)
}
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listeners := map[string]net.Listener{}
	defer func() {
		for _, l := range listeners {
			l.Close()
		}
	}()
	for address := range a.TCP {
		l, err := net.Listen("tcp4", address)
		if err != nil {
			return err
		}
		listeners[address] = l
		games := make([]string, 0, len(a.TCP[address].Lobby.Applications))
		for key := range a.TCP[address].Lobby.Applications {
			games = append(games, key)
		}
		slices.Sort(games)
		if a.Log != nil {
			a.Log.Info("tcp listening", "address", address, "games", games)
		}
	}
	var web net.Listener
	if a.HTTP != "" {
		l, err := net.Listen("tcp4", a.HTTP)
		if err != nil {
			return err
		}
		web = l
		defer l.Close()
		if a.Log != nil {
			a.Log.Info("http listening", "address", a.HTTP)
		}
	}
	errs := make(chan error, len(a.TCP)+len(a.UDP)+len(a.Services)+1)
	var wg sync.WaitGroup
	launch := func(run func() error) { wg.Add(1); go func() { defer wg.Done(); errs <- run() }() }
	if web != nil {
		srv := &http.Server{Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second}
		launch(func() error {
			go func() { <-ctx.Done(); srv.Close() }()
			if err := srv.Serve(web); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return ctx.Err()
		})
	}
	for address, s := range a.TCP {
		l := listeners[address]
		launch(func() error { return s.Serve(ctx, l) })
	}
	for _, s := range a.UDP {
		launch(func() error { return s.Run(ctx) })
	}
	for _, svc := range a.Services {
		launch(func() error { return svc.Run(ctx) })
	}
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case err = <-errs:
	}
	cancel()
	wg.Wait()
	return err
}

// Health reports whether every TCP listener the configuration enables accepts
// connections and /healthz answers; a wildcard bind is checked on loopback.
func Health(c Config, definitions []title.Definition) error {
	a, err := Build(c, definitions, storage.NewMemoryDB(), slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	for address := range a.TCP {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		conn, err := net.DialTimeout("tcp4", net.JoinHostPort(host, port), 2*time.Second)
		if err != nil {
			return err
		}
		conn.Close()
	}
	if a.HTTP != "" {
		host, port, _ := net.SplitHostPort(a.HTTP)
		if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		client := http.Client{Timeout: 2 * time.Second}
		res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("/healthz: %s", res.Status)
		}
	}
	return nil
}
