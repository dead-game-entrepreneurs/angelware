# Architecture

AngelWare is organized the way DemonWare's online service was: as a set of
cooperating **services** reached over one lobby connection. A title doesn't
implement "a server"; it picks the services it uses and supplies small
title-specific codecs and policies for each. Someone adding a game reads the
[service pages](services/README.md), not a router.

The service names follow the DemonWare SDK as the PS2 clients name it: the
auth service (`bdAuthService`), the lobby service gateway (`bdLobbyService`)
and the task services behind it, numbered by gateway message type:
matchmaking (5), stats (4), mailbox (6), profiles (8), friends (9), storage (10)
and title utilities (12). STUN discovery and the DemonWare relay run on UDP.

## Runtime, connections and services

`internal/service` is the framework:

- **Gateway**: one lobby TCP connection. It redeems the login ticket, decrypts
  tasks into a `Task` (service, slot/seq or MMP3 transaction, task id, typed
  arguments), writes replies in order and keeps a bounded outbox (64 frames; a
  client that stops reading loses pushes, which stay in its mailbox). `Reply`,
  `ErrorReply` and `ListReply` build the shared reply envelope.
  The ticket crosses the network in the clear, so the title's runtime opens
  (the player comes online and can receive pushes) only when the first task
  decrypts and verifies under the session key, and only if the ticket is still
  valid then. Server frames, pushes included, are not encrypted: the PS2
  clients accept them in the clear, and whether they accept encrypted pushes
  is unverified.
- **Sessions**: login tickets issued by auth and redeemed by the gateway. A
  ticket binds the account (or guest), the title key, the wire title id and the
  wire dialect (legacy or MMP3). Deleting an account revokes its tickets and closes
  its open gateway connections in every title, because its user id can be
  registered again. Login and deletion hold a per-user lock, so a login under
  way gets its ticket before the deletion (and loses it) or fails after it, and
  the cleanup never reaches a successor account's login. (In `open` auth mode,
  which accepts any login without a password, a login for a deleted account
  still gets a ticket as an unknown account, as any unknown id does there.)
  Password changes and deletions check the password and change the account
  under the same lock.
- **Runtime**: one enabled title's lobby services. Handlers are registered by
  service number while the title is assembled; a task for a service nobody
  registered gets an error reply. Open and close hooks run in registration
  order. `Conn` is one player's gateway connection to that runtime.
- **Presence**: one directory shared by every runtime, mapping each player to
  their open gateway connections in any title. `Conn.FirstOnline` and
  `Conn.LastOnline` tell hooks when a player came online or left every title.

State is guarded by small per-service mutexes (the matchmaking rooms, friends
invitations, presence), and handlers call storage directly with a five-second
timeout. Unlike Tubisoft, there is no single runtime lock: DemonWare tasks are
independent request/reply pairs with no ordering inherited from an earlier
implementation.

Services depend on each other through small consumer-side interfaces. Friends
needs "notify and clear" from the mailbox (`friends.Notifier`), not the whole
mailbox. An arrow reads "depends on":

```
auth ──► sessions ◄── gateway ──► runtime ◄── matchmaking, stats, files, titleutil
                                     ▲
                        friends ──► mailbox ──► presence
```

The mailbox installs `Runtime.Push`, so any service can push a notification to
a connection in its own title's encoding (`Conn.Push`). Matchmaking installs
`Runtime.ListRooms` for the stats document below.

## HTTP listener and stats document

`internal/app` also runs a small HTTP listener, on loopback by default
(`ANGELWARE_HTTP_BIND`, `ANGELWARE_HTTP_PORT`, 18100). It serves `/healthz`
(which `angelware health` checks) and `GET /api/v1/stats`, the public
[stats document](stats-api.md) every revival service shares. For each enabled
title, in registration order, it reports its live gateway connections, one
per connected client (`Runtime.Online`, from presence) and its open matchmaking
sessions as lobbies (`Runtime.Rooms`). A title supplies its rooms' game type,
map and settings through matchmaking's `Describe` hook, so the shared code never
interprets a title's fields. `title.Runtime.Activity` names the source when a
title wraps its lobby (OutRun); CoD BRO has no lobby here and always reports
nobody. The snapshot reads presence and matchmaking under their own locks and
never touches storage. It holds counts and settings only: never account, persona
or room names, ids derived from them, or addresses; `tests/app` checks this.

## Services

| Package | DemonWare role | Owns | Title supplies |
| --- | --- | --- | --- |
| `service/auth` | auth service | signup, login (keyed or open), guest login, password change and account deletion; login ids | title id, wire dialect, name hashing rule, guest opt-in |
| `service/matchmaking` | service 5 | hosted sessions, ids and keys, search, host lifetime, disclosure tracking | session validation, search policy, reply codec, address size, peer-transport hooks |
| `service/stats` | service 4 | writes, reads by user, list and range, deletion | board order, row codecs, query parser |
| `service/mailbox` | service 6 | stored notifications, fetch, ack, pushes; which ones are shared | message codec, poll-only SDKs, a replacement fetch handler |
| `service/friends` | service 9 | friendships, requests, blocks, messages, invitations, presence announcements | operation decoder and list codec for SDKs that renumber tasks |
| `service/files` | service 10 (storage) | player file upload, update, list and download | — |
| `service/titleutil` | service 12 | string verification (accepts everything) | — |
| `service/stun` | NAT discovery and relay (UDP) | discovery, traversal, DemonWare relay, shared SDK transports, adaptive mode | discovery version, default mode, peer rewriter |

Profiles (service 8) and title-only services are handlers in the title's
package. `service/files` is DemonWare's storage service under another name so
it doesn't shadow `internal/storage`.

`internal/server` accepts TCP connections on a shared auth/lobby port and
classifies each by its first frame: the gateway opens with plain message 7,
auth requests use even message types. It routes auth by title id and the
gateway by ticket. `internal/app` reads configuration, builds one runtime per
enabled title from its definition, resolves shared UDP sockets, validates every
listener and runs them.

## Titles

`internal/games/<key>` holds a title's identity (`game.Info`: key, display name
and platform, title ids, default ports, STUN mode and discovery version) and its `title.Definition`,
whose `Build` composes the services it uses:

```go
func Definition() title.Definition {
	return title.Definition{Info: game.Info{Key: Key, TitleIDs: []uint32{TitleID}, TCPPort: 3074,
		STUNPort: 3074, AltPort: 3075, Mode: stun.Adaptive, DiscoveryVersion: 2}, Build: Build}
}

func Build(env title.Env) (title.Runtime, error) {
	mm := matchmaking.New(env.Log)
	mm.Validate, mm.Search = ValidateSession, Search
	lobby := title.Assemble(env, title.Lobby{
		Matchmaking: mm,
		Profiles:    BootstrapQuery,
		Stats:       stats.Handler(StatsOptions()),
		Mailbox:     &mailbox.Options{Codec: MessageFields},
		Friends:     &friends.Options{},
	})
	a := title.Auth(env, TitleID, frame.MMP3)
	a.NameID = auth.FoldedNameID
	return title.Runtime{Auth: a, Lobby: lobby}, nil
}
```

`title.Assemble` registers services in a fixed order: matchmaking, profiles,
stats, mailbox, friends, files, title utilities, then the title's extra
services. Close hooks run in the same order, so a host's rooms are dropped
before their presence ends. A service a title doesn't list isn't there. Titles
plug in with plain functions and option structs; a title that needs a whole
different wire handler (Stacked's mailbox poll and stats) supplies one and
still reuses the shared storage and lifecycle underneath.

A title can return extra UDP services (`title.PacketService`, such as OutRun's
native relay) and can wrap its lobby application. CoD BRO composes only STUN.

## State and storage

`internal/storage` defines `Accounts`, `Social`, `Leaderboards` and `Files`,
each implemented by the PostgreSQL store and the memory store used by tests and
quick local runs. `Database.ForGame(key)` returns a `Store` whose gameplay data
is permanently scoped to that title. Migrations are embedded SQL applied in one
transaction under an advisory lock; an old binary refuses a newer schema. Rooms,
sessions, invitations and presence are transient and reset on restart.

### Shared accounts

One account works in every title. Shared across titles:

- **Accounts**: name, password hash and the account's user id.
- **Login ids** (`account_logins`): every id that signs in to an account. A
  PS2 client derives its user id from the typed name: WSOP 2008 hashes the
  lowercased name, every other title hashes the name as typed. Each account
  answers to both, so "PlayerOne" made in WWE signs in to WSOP and the reverse.
  The ticket and session always carry the account's own id (the one the
  creating title derived), so a player is one user to every title. New names
  are unique ignoring ASCII case, because a new account may not take an id that
  already signs in elsewhere.
- **Friends, friend requests and blocks**, and **presence**: a friend made in
  one title is online, offline and messageable from any other.
- **Friend notifications** (requests, answers, cancellations, friend messages):
  stored once and delivered by whichever title the player opens, if that
  title's codec can show them. Stacked cannot show friend messages, so those
  wait for a title that can.

Per title: profiles, stats and leaderboards, player files, matchmaking rooms
and game invitations (an invitation names a session of one title).

Migration 0003 unified credentials and refuses to start when two titles'
accounts for one user id disagree, rather than choosing between them. Migration
0004 finishes the job:

| Data | What happens to existing rows |
| --- | --- |
| Login ids | Each account signs in with its own id. At startup the server adds the other titles' ids for accounts not yet visited (`BackfillLogins`), oldest account first. An id another account already holds stays with it: an account's own id is never given away, and where two names fold to the same id ("Bob" and "BOB"), the older account gets it. The other keeps signing in exactly as before, in the titles that hash its name as typed. Nobody is renamed or merged. |
| Friendships | Unioned across titles, in both directions. |
| Blocks | Unioned; a pair blocked in several titles keeps the strongest level. |
| Friend requests | One per pair, the earliest. Requests both ways become a friendship (as a crossed proposal does live), unless either player blocked the other in any title. Requests between friends or to a player who blocked the sender are dropped. |
| Mailbox | Friend notifications become shared, one per still-pending request. Invitations and their answers keep their title. |

## Identity and isolation

The internal game key identifies an isolation scope. Numeric title ids identify
auth requests; a definition can register more than one wire id for variants
sharing a runtime. Registration on the same TCP listener rejects duplicate wire
ids.

Auth selects a registered title before touching its store. A gateway redeems a
ticket and opens the corresponding title's runtime; it never accepts a title
identity from lobby tasks. A ticket for a title unavailable on that listener is
rejected.

Anonymous SDK request `0x10` is enabled only by titles that opt into guest
login. It issues a fresh random temporary identity and a title-scoped ticket
without writing an account; neither source IP nor request seed identifies an
account. Password titles reject it. Family Feud registers only matchmaking for
these guests.

Gameplay SQL filters, conflicts and mutations include the game scope;
account-name joins use the shared directory. Password changes affect the
unified account. Authenticated account deletion removes the identity, its login
ids and its owned data in every title; profile deletion affects only that
title.

## Network configuration

`ANGELWARE_CONFIG` selects a JSON file; the original environment configuration
remains supported when it is absent. Title settings are decoded by the title's
`Build` with unknown fields rejected. Database credentials may remain in
`ANGELWARE_DATABASE_URL`.

TCP listeners group compatible titles by bind address and port. Auth routes by
title id; lobby routes by ticket. UDP discovery packets carry no auth title id.
A definition declares its SDK discovery version and whether it uses an
independent native peer transport. Such a title can set `stun.share_with` to
another enabled listener. Bind/public addresses must match, aliases cannot
chain, and aliases cannot override the owner's socket settings. DNS names are
not a UDP routing key.

Compatible SDK titles may instead set `stun.share_transport_with`. Supported
discovery versions can differ: both use packed-v2 traversal. Definitions must
use the same discovery ports. Members inherit one owner's complete SDK router,
relay capacity and adaptive policy. Bind/public addresses must match;
native-transport members, setting overrides, cycles and alias chains are
rejected. Discovery replies retain each request's wire format.

A native-only discovery version gets an independent direct router without an
SDK relay allocator or peer hook. Traversal follows the endpoint learned during
discovery; a new explicit discovery updates ownership. If a native title and an
SDK member use the same discovery version, their packets are
indistinguishable. That version instead uses the common SDK router under direct
or adaptive policy. Always-relay mode is rejected because its virtual
advertised addresses would break native transport. These overlapping clients
share peer state, admission limits and relay capacity; native gameplay still
uses its own service. Thus OutRun remains separate when sharing only with v2
SDK titles, and joins the common real-address discovery policy when v1 Stacked
is also enabled. No title is guessed from IP, source port, uninitialized padding
or DNS history. TCP authentication identifies the account and title but supplies
no UDP endpoint; discovery can precede login, and multiple clients behind NAT
share the TCP source IP.

Room lookup and lobby tickets remain title-scoped, and encrypted peer protocols
authenticate their own sessions. Title-owned rewrite hooks (WWE's) must verify
their own room/key bindings before modifying anything; their registry is frozen
before serving packets. WWE's direct-completion observer keeps its
authenticated room-generation checks and declines ambiguous endpoint matches.
Shared UDP logs identify the transport rather than guessing a title.
Independent per-title NAT/relay policies require separate listeners. Startup
rejects overlapping discovery or native sockets and conflicting TCP wildcard
binds. Relay ranges may be shared: each runtime binds free ports and keeps its
own admission and routing state.

## Adding a title

1. Record its build, title id, endpoints and protocol evidence under
   `docs/games/<key>/` (what was observed in a retail run, what was read from
   client code, what is still a candidate).
2. Create `internal/games/<key>` with `Definition()` (its `game.Info`) and
   `Build`, composing the shared services with `title.Assemble` and supplying
   codecs and policies; the [service pages](services/README.md) list each
   service's hooks and defaults. Keep peer processing in the title's package
   until independent evidence establishes a shared format. Set matchmaking's
   `Describe` for the [stats document](stats-api.md) and add a "Stats" section
   to its notes: decode game type, map and settings only where the evidence
   establishes them, never names.
3. If its SDK derives user ids from names by a new rule, add the rule to
   `auth.LoginIDs` so existing accounts sign in to it, and set `NameID`.
4. Persistent data: add a storage interface or method in `internal/storage`,
   implement it in both the PostgreSQL and memory stores, scope it to the title
   unless it is account or social data, and add a numbered migration.
5. Register it in `definitions` in `cmd/angelware/main.go`, add it to
   `configs/angelware.example.json` (and `configs/single-ip.example.json` if it
   shares the SDK transport), to the supported-games, DNS and ports tables of
   the README, to [ports](ports.md) if it adds a listener, and a section in
   [connecting a game](playing.md).
6. Add its row to the [composition table](services/README.md#composition).
7. Test it over the wire in `tests/games/<key>` with `tests/support/titletest`,
   using synthetic accounts and frames, and add it to the multi-title builder
   there so cross-title tests cover it.

## Service pages

Each service has a page under [`docs/services/`](services/README.md): what it
was in DemonWare, the tasks it answers, its options, the hooks a title supplies
and their defaults, what it shares across titles, and where its tests live.

## Tests

Tests use [testify](https://github.com/stretchr/testify) (`require` by default,
`assert` only where a test deliberately keeps going) and follow the same hybrid
layout as Tubisoft:

- Suites that exercise a package through its public API (wire-level title
  tests, the server, storage behind its interfaces) live in `tests/`, mirroring
  the source path without `internal/` (for example `tests/games/stacked`,
  `tests/storage`), as external `_test` packages.
- Unit tests that need a package's unexported internals stay next to the code
  (the gateway outbox, first-frame classification, matchmaking's observer, the
  STUN router, title query parsers and codecs, migrations, PostgreSQL rows).
- Shared harnesses live in `tests/support`: `titletest` (titles assembled as
  the server does, plus console-side legacy and MMP3 clients) and `pgtest`.

`scripts/go test ./...` runs everything that needs no database;
`scripts/test-postgres ./...` adds the PostgreSQL-backed cases.
