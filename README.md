<p align="center"><img src="docs/images/angelware-logo.png" alt="AngelWare" width="480"></p>

# AngelWare

A revival of DemonWare's online services, so unmodified games can sign in and
play online again. DemonWare ran the online backend for many games of its era;
AngelWare answers in its place.

The supported games so far are PlayStation 2 titles, but nothing in the server is
tied to one platform: any game that spoke DemonWare's protocols can be added.

One server runs every supported game. Players create one account and use it in
all of them. Each game gets the online features it shipped with: accounts and
sign-in (or guest sign-in), friends, presence and invitations, notifications kept
for offline players, matchmaking, leaderboards and player files, and NAT
discovery with a relay so players behind home routers can host and join.

## How it works

DemonWare was an auth service and a lobby connection carrying a set of task
services, plus UDP NAT discovery. AngelWare keeps that shape: auth, the lobby
gateway, matchmaking, stats, mailbox, friends, storage and title utilities, and
STUN with a relay. Each game composes the services it uses and supplies small
codecs for its own record layouts, so adding a game means writing those codecs,
not a new server.

- [Architecture](docs/architecture.md): services, how games compose them, shared accounts, adding a game
- [Service reference](docs/services/README.md): what each service does and which tasks it answers
- [Connecting a game](docs/playing.md): what works in each game, and client setup
- [Deployment](docs/deployment.md): configuration, connection modes, automatic deployment, backups
- [Ports and packet identification](docs/ports.md)
- [Logging](docs/logging.md)
- Per-game protocol notes: `docs/games/<key>/`

## Supported games

| Game | Platform | Key | Status |
| --- | --- | --- | --- |
| WWE SmackDown vs. Raw 2007 | PS2 | `svr2007` | Full online service |
| OutRun 2006: Coast 2 Coast | PS2 | `outrun2006` | Experimental; optional client relay patch |
| Family Feud | PS2 | `familyfeud` | Guest sign-in, matchmaking, two-player games |
| World Series of Poker 2008: Battle for the Bracelets | PS2 | `wsop2008` | Experimental |
| Stacked with Daniel Negreanu | PS2 | `stacked` | Experimental; no multi-table tournaments |
| Call of Duty 2: Big Red One | PS2 | `codbro` | NAT discovery and relay only (lobby is GameSpy) |

[Connecting a game](docs/playing.md) has each game's details, and
[Adding a game](docs/architecture.md#adding-a-title) covers bringing another
title, from any platform, onto the server.

## Running a server

Requires Docker with Compose on a Linux host.

```sh
cp .env.example .env
chmod 600 .env
# Set ANGELWARE_PUBLIC_IP (the IPv4 players reach) and POSTGRES_PASSWORD.
docker compose up -d --build
docker compose ps   # angelware turns healthy once its listeners accept connections
```

Compose starts PostgreSQL and AngelWare. AngelWare uses host networking so NAT
discovery sees players' real addresses; PostgreSQL stays on loopback. To use an
existing PostgreSQL server instead of the bundled one, set `COMPOSE_PROFILES=`
and `ANGELWARE_DATABASE_URL` ([external PostgreSQL](docs/deployment.md#using-an-external-postgresql));
an `.env` from before this option needs `COMPOSE_PROFILES=postgres` added. The `.env`
settings start WWE and CoD BRO; to choose games and give each its own addresses,
use the game JSON (`configs/angelware.example.json`, or
[`configs/single-ip.example.json`](configs/single-ip.example.json) for every game
on one IPv4). [Deployment](docs/deployment.md#configuration) covers every
setting, upgrades and backups.

### DNS

AngelWare includes no DNS server. Point each enabled game's names at the server:

| Game | Names |
| --- | --- |
| `svr2007` | `smackdownvsraw2007.us.ps2.auth.mmp.demonware.net`, `smackdownvsraw2007.us.ps2.lsg.mmp.demonware.net`, `smackdownvsraw2007.stun.us.demonware.net`, `smackdownvsraw2007.stun.eu.demonware.net` |
| `outrun2006` | `auth.outrun2.mmp.demonware.net`, `lsg.outrun2.mmp.demonware.net`, `outrun2.stun.us.demonware.net`, `outrun2.stun.eu.demonware.net` |
| `familyfeud` | `familyfeud.auth.mmp.demonware.net`, `familyfeud.lsg.mmp.demonware.net`, `familyfeud.stun.us.demonware.net`, `familyfeud.stun.eu.demonware.net` |
| `wsop2008` | `wsop2008-ps2-auth.mmp3.demonware.net`, `wsop2008-ps2-lsg.mmp3.demonware.net` |
| `stacked` | `auth.stacked.mmp.demonware.net`, `lsg.stacked.mmp.demonware.net`, `stacked.stun.us.demonware.net` |
| `codbro` | `bro.stun.activision.com` |

Family Feud and WSOP 2008 also look up DemonWare's shared SDK discovery names
during startup: `stun.us.demonware.net`, `stun.eu.demonware.net`,
`stun.jp.demonware.net` and `stun.au.demonware.net`. Everything else resolves
normally.

Platform services the games check before reaching DemonWare, such as the PS2's
DNAS, are not part of this repository; the PS2 community DNAS replacement's
resolver is `45.7.228.197` ([connecting a game](docs/playing.md)).

<details>
<summary>Example: dnsmasq</summary>

Replace `203.0.113.10` with your server's IP.

```
address=/smackdownvsraw2007.us.ps2.auth.mmp.demonware.net/203.0.113.10
address=/smackdownvsraw2007.us.ps2.lsg.mmp.demonware.net/203.0.113.10
address=/smackdownvsraw2007.stun.us.demonware.net/203.0.113.10
address=/smackdownvsraw2007.stun.eu.demonware.net/203.0.113.10
address=/auth.outrun2.mmp.demonware.net/203.0.113.10
address=/lsg.outrun2.mmp.demonware.net/203.0.113.10
address=/outrun2.stun.us.demonware.net/203.0.113.10
address=/outrun2.stun.eu.demonware.net/203.0.113.10
address=/wsop2008-ps2-auth.mmp3.demonware.net/203.0.113.10
address=/wsop2008-ps2-lsg.mmp3.demonware.net/203.0.113.10
address=/auth.stacked.mmp.demonware.net/203.0.113.10
address=/lsg.stacked.mmp.demonware.net/203.0.113.10
address=/stacked.stun.us.demonware.net/203.0.113.10
address=/familyfeud.auth.mmp.demonware.net/203.0.113.10
address=/familyfeud.lsg.mmp.demonware.net/203.0.113.10
address=/familyfeud.stun.us.demonware.net/203.0.113.10
address=/familyfeud.stun.eu.demonware.net/203.0.113.10
address=/stun.us.demonware.net/203.0.113.10
address=/stun.eu.demonware.net/203.0.113.10
address=/stun.jp.demonware.net/203.0.113.10
address=/stun.au.demonware.net/203.0.113.10
address=/bro.stun.activision.com/203.0.113.10
server=/dnas.playstation.org/45.7.228.197
```

</details>

### Ports to open

| Game | TCP | UDP |
| --- | --- | --- |
| `svr2007`, `familyfeud`, `wsop2008`, `stacked` | 3074 | 3074-3075 |
| `outrun2006` | 3074 | 3074-3075; 3658 with the optional native relay |
| `codbro` | — | 2273-2274 |
| Relay (any game in `relay` or `adaptive` mode) | — | 20000-20199 |

PostgreSQL and the HTTP listener (`/healthz` and the public
[stats document](docs/stats-api.md) on 18100) listen on loopback only. Behind
NAT, forward these ports to the server's bind address. [Ports](docs/ports.md) explains how titles share them.

### Connection modes

Each game's NAT service runs in one of three modes: `direct` (players connect to
each other; AngelWare only introduces them), `relay` (all peer traffic goes
through the server, so anyone can play with anyone), or `adaptive` (direct
first, the relay offered when a direct connection hasn't worked in time). A
game's default is a documented compatibility decision: WWE stays `direct`,
because its matches run over the game's own netcode, which the plain relay
cannot carry; an experimental rewrite makes relayed WWE matches work. See
[connection modes](docs/deployment.md#connection-modes) and the
[STUN service](docs/services/stun.md).

## Accounts, data and logs

Players create an account from any game's online menu and use it in every game.
Friends, friend requests and blocks follow the account everywhere, and friends
see each other online whichever game they are in; profiles, stats and
leaderboards stay with each game ([shared accounts](docs/architecture.md#shared-accounts)).
The games never send a plain password: they send a hash that the protocol uses as
the login key, stored as `password_tiger`, so keep the database and its backups
as private as passwords. AngelWare stores no email addresses or real names.
Everything lives in PostgreSQL (the `angelware_postgres` volume, or an external
database); back it up with `pg_dump` ([deployment](docs/deployment.md)).

`GET /api/v1/stats` on the loopback HTTP listener reports, for each enabled
game, how many players are online and its open rooms with their capacity and
settings, in the format every revival service shares
([stats API](docs/stats-api.md)). It holds counts and settings only: no account
or room names and no addresses.

Logs contain client IP addresses and account names, so keep them as private as
the database; passwords, message text, request contents and keys are never
logged. `debug` adds per-request sizes and timing ([logging](docs/logging.md)).
Hosted beta servers can add private, rotated packet captures with
`compose.beta.yaml` ([beta diagnostics](docs/beta-diagnostics.md)).

## Development

`scripts/go` runs the pinned Go toolchain in Docker; no local Go install is needed.

```sh
scripts/go fmt ./...
scripts/go vet ./...
scripts/go mod tidy -diff
scripts/go test ./...
scripts/test-postgres -race ./...   # adds the PostgreSQL-backed tests
python3 tools/publication_audit.py --git
python3 -m unittest discover -s tools -p 'test_*.py'
python3 -m unittest discover -s ops/capture -p 'test_*.py'
```

The race detector needs cgo, which `scripts/test-postgres` has. The audit's
`--git` mode checks tracked and staged files, so `git add` new files before
running it.

Tests use testify. Suites that test a package through its public API live in
`tests/`; unit tests of internals sit next to the code. CI runs formatting, vet,
the race-detector suite against PostgreSQL, the publication audit, the OutRun
patch test and a Compose start-up check. A push to `main` that passes it is
deployed automatically, which restarts the server when the image changed
([automatic deployment](docs/deployment.md#automatic-deployment)). Pull requests
are reviewed by CodeRabbit (`.coderabbit.yaml`). Start with
[AGENTS.md](AGENTS.md) for where code goes and the working rules.

Research tools for analysing your own copies of the games are scripts under
`tools/`; the OutRun client relay patch is in `patches/outrun2006/`. No game
assets, extracted code, captures, credentials or deployment secrets are
distributed.

## License

Original project code is licensed under **GPLv3**. The Go modules shipped in the
image keep their [third-party notices](THIRD_PARTY_NOTICES.md).
