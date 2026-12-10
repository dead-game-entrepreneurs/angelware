# Deployment and upgrades

Production runs from `~/angelware-service` on the host and is updated by
[automatic deployment](#automatic-deployment): a push to `main` that passes CI
is built, backed up, started and checked, and rolled back if it does not become
healthy. The legacy environment configuration still starts WWE and CoD BRO;
every other title needs the structured game JSON (below). Redirect each game's
DNS names and the shared SDK discovery names listed in the README.

## Configuration

### Settings

The legacy environment configuration (`.env`) starts WWE and, optionally, CoD
BRO.

| Variable | Default | What it does |
| --- | --- | --- |
| `ANGELWARE_PUBLIC_IP` | required | IPv4 address players reach the server on |
| `POSTGRES_PASSWORD` | required with the bundled database | Password of the bundled PostgreSQL |
| `COMPOSE_PROFILES` | `postgres` in `.env.example` | `postgres` starts the bundled database; empty uses an [external PostgreSQL](#using-an-external-postgresql) |
| `ANGELWARE_DATABASE_URL` | the bundled database | PostgreSQL URL, password inline; set it for an external server |
| `ANGELWARE_BIND` | `0.0.0.0` | Address to listen on |
| `ANGELWARE_PORT` | `3074` | Main port, TCP and UDP (the game expects 3074) |
| `ANGELWARE_STUN_ALT_PORT` | `3075` | Second UDP port for NAT detection |
| `ANGELWARE_STUN_MODE` | `direct` | SvR 2007 connection mode; keep `direct` (see below) |
| `ANGELWARE_SVR_RELAY_REWRITE` | `off` | Experimental SvR match-address rewrite on relayed connections; see below |
| `ANGELWARE_SVR_OBSERVER` | `off` | Observe authenticated stock-host peer-count reports; requires adaptive + rewrite |
| `ANGELWARE_BRO` | `on` | `off` disables the CoD BRO service |
| `ANGELWARE_BRO_PORT`, `ANGELWARE_BRO_ALT_PORT` | `2273`, `2274` | CoD BRO's NAT detection ports |
| `ANGELWARE_BRO_MODE` | `relay` | CoD BRO connection mode (see below) |
| `ANGELWARE_RELAY_PORTS` | `20000-20199` | UDP ports for relay endpoints, one per player |
| `ANGELWARE_RELAY_MAX_CLIENTS` | `64` | Players a title's relay serves at once |
| `ANGELWARE_DIRECT_WINDOW` | `1.0` | Seconds `adaptive` lets a direct connection try before offering the relay |
| `ANGELWARE_PG_PORT` | `55433` | Local-only port the bundled PostgreSQL is published on |
| `ANGELWARE_HTTP_BIND` | `127.0.0.1` | Address of the HTTP listener (`/healthz` and the [stats document](stats-api.md)); keep it on loopback |
| `ANGELWARE_HTTP_PORT` | `18100` | Its port; `0` disables it |
| `ANGELWARE_AUTH_MODE` | `verify` | `verify` checks passwords. `open` lets anyone log in as any name |
| `ANGELWARE_LOG_LEVEL` | `info` | `debug` logs every lobby request (sizes and timing, never contents); see [logging](logging.md) |

### Multiple games

The original environment variables continue to start WWE and optional CoD BRO. To select games
and give each its own network addresses, copy `configs/angelware.example.json` to
`configs/angelware.json`, replace the example IPs, and set
`ANGELWARE_CONFIG=/etc/angelware/angelware.json` in `.env`. Compose mounts `configs/` at that path.
Outside Docker, set `ANGELWARE_CONFIG` to the local file path. The database URL can remain in
`ANGELWARE_DATABASE_URL`; it does not need to appear in the JSON file. The HTTP listener's
`ANGELWARE_HTTP_BIND` and `ANGELWARE_HTTP_PORT` always come from the environment.

The JSON file selects enabled games. Each entry supplies `game`, `bind`, `public_ip`, optional
`tcp_port`, `stun`, and game-specific `options`. Unknown game names and options fail startup.
Defaults come from the game's definition. Empty `games` is an error.

WWE, OutRun, Family Feud, WSOP 2008 and Stacked can share one IPv4 and UDP
3074/3075 with [`configs/single-ip.example.json`](../configs/single-ip.example.json).
Give every entry the same `bind` and `public_ip`. Family Feud, WSOP and Stacked use
`"stun": { "share_transport_with": "svr2007" }`; OutRun uses
`"stun": { "share_with": "svr2007" }` and retains its native peer transport.
Rooms, invitations and lobby handlers remain game-scoped; accounts and friends are
shared by every game. WWE's peer hook only
rewrites packets bound to WWE room keys.

The shared SDK transport accepts both discovery formats and replies in the client's
format. Stacked and OutRun both send padded v1 discovery, which carries no game or
DNS name, so enabling both uses the owner's common real-address discovery policy.
Use **adaptive** mode for the example: SDK games can fall back to the relay, while
OutRun's optional PNACH gameplay relay stays on UDP 3658. Discovery-only clients
with an overlapping format share SDK discovery state and relay capacity. Always-relay
mode is rejected for that overlap because it would advertise virtual SDK addresses
to OutRun. Without an overlapping SDK member, OutRun keeps its separate direct
discovery router. This does not enable adaptive OutRun gameplay.

Sharing aliases cannot chain or override the owner's listener settings. Titles requiring different
SDK routing policies need separate addresses/listeners. Ambiguous binds fail startup.
TCP auth/lobby routes by title ID and ticket. CoD BRO uses UDP 2273/2274 on the same IP.
Behind NAT, forward the selected ports to the configured server bind address.

Games that use account names and passwords share those credentials, along with friends, friend requests, blocks
and friend notifications. Rooms, game invitations, profiles, statistics and uploaded files remain separate. Existing gameplay records migrate into `svr2007`; existing
credentials become unified accounts. Numbered migrations run transactionally under
a database lock. Take a database backup before upgrading an existing installation; older binaries
cannot use the new schema.

### Connection modes

Each game's NAT service runs in one of three modes, all on a single public IPv4 address:

- **`direct`**: players connect to each other directly; angelware only introduces them. Players
  behind strict NATs may fail to connect. This is how SvR 2007 has been tested.
- **`relay`**: every player is given a relay endpoint on this server and all peer traffic flows
  through it. The game sees every player as Open NAT, so anyone can play with anyone, at the cost of
  server bandwidth and an extra hop.
- **`adaptive`**: players keep their real addresses and try to connect directly first. If a direct
  connection hasn't worked within `ANGELWARE_DIRECT_WINDOW`, the relay is offered instead.

All players must sign in again and create new rooms after the mode changes. The relay and adaptive
modes are a port of codstun, written for CoD BRO.

**SvR 2007 defaults to `direct`; relay mode needs the experimental rewrite below.** Its matches don't run over DemonWare. The game's own netcode
connects to the host's public address, or to the host's LAN address when both players share a public
IP. Every relay endpoint shares the server's IP, so in `relay` mode every pair takes the LAN branch
and the match fails. The host sends the address the joiner uses over an encrypted DemonWare peer
channel, which the ordinary relay forwards unchanged. Rewriting only the matchmaking result does
not work: the host replaces that result after joining.

An experimental fix is available with `ANGELWARE_SVR_RELAY_REWRITE=on` and `ANGELWARE_STUN_MODE=relay`
or `adaptive`. The server records login randomness, reconstructs a peer key against the actual
handshake public key, and rewrites both host-address copies in the encrypted join-accept to the
host's relay endpoint. It then re-encrypts the packet and recomputes its HMAC. Only connections
already admitted to a relay pair are changed; direct connections retain their addresses.
Captured-packet tests pass for distinct and shared public IPs. Live two-client tests reached
controllable gameplay through both adaptive branches: blocked direct UDP triggered relay fallback
and verified game DATA/ACK cycles through the relay; a fresh unblocked room used direct game
DATA/ACKs with no relay-port game traffic. Both players must sign in again and create a new room
after enabling it. See
[peer encryption and relay rewriting](games/svr2007/peer-encryption.md).

`ANGELWARE_SVR_OBSERVER=on` observes the stock host's authenticated matchmaking updates.
A fresh two-player room changing from fewer than two native peers to two can confirm prematch
connection completion when exactly one guest gateway received its room key and that guest's IP
identifies one registered non-host UDP endpoint. The observer checks room generation, ownership,
and relay admission before recording a direct result. A current direct result suppresses extra
relay offers only for that same outstanding signed traversal. Multiple key recipients, ambiguous
UDP registrations, or missing reports remain unmeasured and keep native-retry fallback intact.
It adds no peer, opens no extra UDP port, and does not alter room capacity. This measures native
prematch completion, not the later GSS address's reachability.

Without `ANGELWARE_SVR_RELAY_REWRITE=on`, `adaptive` can help the lobby join, but the match still goes direct.

### Using an external PostgreSQL

By default Compose runs a bundled PostgreSQL (the `postgres` profile, enabled by
`COMPOSE_PROFILES=postgres` in `.env`). AngelWare can instead use a database on
another PostgreSQL server, for example one shared by several services with a
database and login role per service. AngelWare needs one database it can create
tables in: a role that owns its database is enough, no superuser. Its tables and
`angelware_migrations` live in that database's `public` schema; titles are
scoped by a `game_id` column, not by schemas.

1. On the server, create the role and its database, for example
   `CREATE ROLE angelware LOGIN PASSWORD '...'; CREATE DATABASE angelware OWNER angelware;`.
2. In `.env`, disable the bundled database and point AngelWare at the server:

   ```sh
   COMPOSE_PROFILES=
   ANGELWARE_DATABASE_URL=postgres://angelware:PASSWORD@127.0.0.1:55430/angelware?sslmode=disable
   ```

   The password goes before the `@` (not in a `?password=` parameter, which
   `pg-client` refuses); percent-encode reserved characters
   (`@`, `:`, `/`, `?`, `#`, `%`). AngelWare uses host networking, so
   `127.0.0.1` is the host's loopback. `POSTGRES_PASSWORD` and
   `ANGELWARE_PG_PORT` are then unused.
3. `docker compose up -d`. AngelWare runs its migrations on the new database at
   start-up. To move existing data, restore a dump into it first (as under
   [automatic deployment](#automatic-deployment)) with AngelWare stopped.

Dumps and restores, in either mode, use the `pg-client` Compose service: a
throwaway `postgres:18` container on the host network that gets the same
`ANGELWARE_DATABASE_URL` as AngelWare, so it always reaches the database
AngelWare uses and nothing is installed on the host. Its entrypoint moves the
URL's password into `PGPASSWORD` and gives commands the rest as `$PGURL`, so the
password is in no process's arguments. `docker compose run --rm --no-deps -T
pg-client sh -c 'exec pg_dump -d "$PGURL" -Fc' > angelware.dump` takes a dump. Without the profile, `docker compose down` leaves a bundled
PostgreSQL that is still running alone; stop it with
`COMPOSE_PROFILES=postgres docker compose stop postgres` once nothing needs it.

An `.env` written before the profile existed has no `COMPOSE_PROFILES` line.
Plain `docker compose` then starts AngelWare without its database, so add
`COMPOSE_PROFILES=postgres` when upgrading. The deployed host's scripts
(`bin/angelware`, `bin/backup`, the deploy script) keep the bundled database for
such an `.env` and print a notice.

## Listeners and ports

[Ports and packet identification](ports.md) lists every listener and how
titles share them. Defaults come from each title's definition; the game JSON
can move a title's TCP and STUN ports or bind it to its own address.

### Firewall

Open TCP 3074, UDP 3074-3075, UDP 2273-2274 for CoD BRO, the relay range UDP
20000-20199 when any title relays, and UDP 3658 for OutRun's native relay.
PostgreSQL and the HTTP listener (18100) stay on loopback. Behind NAT, forward these ports to the bind
address.

## Start and inspect

On the deployed host, `bin/angelware` is `docker compose` for the current
release (project `angelware`, the shared `.env`, and the beta overlay when
`shared/beta` exists):

```sh
cd ~/angelware-service
bin/angelware ps                        # angelware turns healthy once its TCP listeners accept
bin/angelware logs --since 10m angelware
bin/angelware exec -T postgres psql -U angelware -d angelware -c 'select max(version) from angelware_migrations'
curl -s 127.0.0.1:18100/api/v1/stats    # the public stats document (docs/stats-api.md)
```

With an external database, the `psql` line is
`bin/angelware run --rm --no-deps -T pg-client sh -c 'exec psql -d "$PGURL" -c "select max(version) from angelware_migrations"'`.

The healthcheck runs `angelware health`, which connects to every enabled TCP
listener and requests `/healthz` from the HTTP listener. In a plain checkout the same commands are `docker compose ...` with
the repository's `compose.yaml` (add `-f compose.beta.yaml` for the beta
overlay). Do not run Compose from another checkout on the production host: it
is the same `angelware` project and would replace the running containers.

## Persistence

PostgreSQL (the `angelware_postgres` volume, or the external database) holds accounts and their login
ids, friends, friend requests, blocks and notifications, profiles, stats and
player files ([shared accounts](architecture.md#shared-accounts)). Rooms,
sessions, invitations and presence are transient and reset on restart. The beta
capture service keeps its rotated captures in `angelware_beta-captures`. The
`password_tiger` column is password-equivalent, so the database, its dumps and
its backups are as private as passwords.

## Backup and restore

`bin/backup` ([`deploy/bin/backup`](../deploy/bin/backup)) takes a daily
`pg_dump` into `backups/<timestamp>/angelware.dump`, checks it with
`pg_restore --list` and keeps the fourteen newest;
`/etc/cron.d/angelware-backup` runs it at 03:37 UTC, logging to
`shared/backup.log`. It dumps through `pg-client`, so it always takes the
database AngelWare uses, under the deployment lock, and writes that database's
identity (cluster system identifier and name) to `database` beside the dump. Each
deployment also takes its own dump into `backups/pre-deploy-<timestamp>-<revision>/`
before starting the new release, and keeps the ten newest. To restore one, use
the procedure under [automatic deployment](#automatic-deployment).

## Updating and rollback

### Automatic deployment

[`.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) runs when
"Test and audit" ([`ci.yml`](../.github/workflows/ci.yml)) succeeds on a push to
`main`, the same way Tubisoft deploys. In the `production` environment
(restricted to `main`) it streams `git archive` of that revision over SSH with a
key that may run only [`deploy/angelware-deploy`](../deploy/angelware-deploy):

1. accept only `deploy <40-hex revision>`, under `shared/deployment.lock`;
2. refuse archive paths that are absolute or contain `..`, and unpack the
   revision into `releases/<revision>`;
3. validate the Compose configuration, build `angelware:<revision>` (and the
   capture image when `shared/beta` exists);
4. take this deployment's own `pg_dump` into
   `backups/pre-deploy-<timestamp>-<revision>/angelware.dump`, printing its path
   (migrations cannot be undone by an older image). It dumps the database the
   candidate will migrate, through the candidate's `pg-client`, and records its
   identity in `database` beside the dump. A bundled PostgreSQL is first started
   (if stopped) from the deployed release's Compose file, before any change the
   candidate makes to it. Only a host's first deployment with the bundled
   database, no `current` release and no PostgreSQL volume, skips it;
5. tag the running image `angelware:rollback`, make the new one
   `angelware:local`, and `docker compose up -d --no-build --wait`. The
   container is healthy once `angelware health` (the image's healthcheck)
   connects to every enabled TCP listener, which happens after migrations;
6. if it does not become healthy within 120 s, retag `:rollback` and bring the
   previous release back up (after a migration this fails; restore the dump from
   step 4 as below); on success, point `current` at the release and keep the ten
   newest pre-deploy dumps.

A failed deployment whose rollback did not come up healthy writes
`shared/recovery-required`, naming its dump and database; until that file is
removed the deploy script refuses every revision. Both restores below first
check that the configuration still points at the database the dump came from
(dumps from before this check have no `database` file; skip that line for
them). To restore the bundled database, with the deployment lock held:

```sh
dump=backups/pre-deploy-<timestamp>-<revision>/angelware.dump  # from the deploy's output
cd ~/angelware-service && bash -euo pipefail -s "$dump" <<'RESTORE'
dump=$1
exec 9>shared/deployment.lock && flock 9   # no deployment can start meanwhile
readlink current                           # the release the dump belongs to
bin/angelware stop angelware
bin/angelware up -d --no-build --wait postgres
test "$(docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' angelware-postgres-1)" = "angelware_postgres "
# The dump came from this bundled database (not a URL override elsewhere).
test "$(bin/angelware exec -T postgres psql -XAt -U angelware -d angelware \
  -c 'select system_identifier, current_database() from pg_control_system()' < /dev/null)" \
  = "$(cat "$(dirname "$dump")/database")"
bin/angelware exec -T postgres pg_restore --list < "$dump" > /dev/null
bin/angelware exec -T postgres dropdb -U angelware --if-exists angelware < /dev/null
bin/angelware exec -T postgres createdb -U angelware angelware < /dev/null
bin/angelware exec -T postgres pg_restore -U angelware -d angelware --no-owner \
  --exit-on-error --single-transaction < "$dump"
bin/angelware up -d --no-build --wait --wait-timeout 120 angelware
rm -f shared/recovery-required             # allow deployments again (only once healthy)
RESTORE
```

With an external database the role cannot drop or create its database, so the
restore drops everything the role owns in it and replays the dump, in one
transaction (tables a failed migration added go too):

```sh
dump=backups/pre-deploy-<timestamp>-<revision>/angelware.dump  # from the deploy's output
cd ~/angelware-service && bash -euo pipefail -s "$dump" <<'RESTORE'
dump=$1
exec 9>shared/deployment.lock && flock 9   # no deployment can start meanwhile
readlink current                           # the release the dump belongs to
dbid() { bin/angelware run --rm --no-deps -T pg-client sh -c 'exec psql -XAt -d "$PGURL" -c "select system_identifier, current_database() from pg_control_system()"' < /dev/null; }
test "$(dbid)" = "$(cat "$(dirname "$dump")/database")"   # the database the dump came from
bin/angelware stop angelware
bin/angelware run --rm --no-deps -T pg-client pg_restore --list < "$dump" > /dev/null
bin/angelware run --rm --no-deps -T pg-client sh -euc 'pg_restore --no-owner -f /tmp/restore.sql
  psql -X -q -1 -v ON_ERROR_STOP=1 -d "$PGURL" -c "DROP OWNED BY CURRENT_USER" -f /tmp/restore.sql' \
  < "$dump" > /dev/null
bin/angelware up -d --no-build --wait --wait-timeout 120 angelware
rm -f shared/recovery-required             # allow deployments again (only once healthy)
RESTORE
```

The daily `bin/backup` archives (`backups/<timestamp>/`) may have been taken
after a migration, so restore from the dump the failed deployment printed, with
`current` and `angelware:local` pointing at the release that matches the
dump (the previous image is `angelware:rollback`). A deploy that changes the
image restarts the server, which disconnects everyone signed in; merge when a
restart is acceptable.

The host layout is `~/angelware-service/{releases/<revision>, current,
shared/.env, shared/configs/angelware.json, shared/compose.local.yaml,
shared/beta, bin/angelware, bin/backup, backups/}`. `bin/angelware` ([`deploy/bin/angelware`](../deploy/bin/angelware)) runs
`docker compose --project-name angelware --env-file shared/.env -f current/compose.yaml
[-f current/compose.beta.yaml] -f shared/compose.local.yaml`, so the project,
its PostgreSQL volume and the capture volume are the same as before the move.
`bin/backup` is described under [backup and restore](#backup-and-restore).
`shared/.env` sets `COMPOSE_PROFILES=postgres` (or an external database), `ANGELWARE_CONFIG=/etc/angelware/angelware.json` and
`ANGELWARE_CONFIG_DIR` to the absolute `shared/configs` directory. To set it up
on a new host, as the deploy user (in the `docker` group):

1. Create the layout: `mkdir -m 700 -p ~/angelware-service/{releases,shared/configs,bin,backups}`.
2. Write `shared/.env` (mode 0600, from `.env.example`), the game JSON in
   `shared/configs/`, and `shared/compose.local.yaml` (at least `services: {}`).
   The server runs as UID 65534, so `shared/configs` must be mode 0755 and the
   JSON 0644; with 0700 it exits with `permission denied` and never becomes
   healthy.
   Touch `shared/beta` for the beta capture service and debug log rotation.
3. Install `deploy/bin/angelware` and `deploy/bin/backup` as `bin/angelware` and
   `bin/backup` (mode 0700), and the daily cron for `bin/backup` as root-owned
   `/etc/cron.d/angelware-backup`. They are not updated by deployments; copy
   them again when they change.
4. Install `deploy/angelware-deploy` as root-owned `/usr/local/sbin/angelware-deploy`.
5. Deploy the first revision once by hand with the manual command below, so that
   `current` exists: a failed deployment rolls back to `current`, and the first
   one has none.
6. Add a dedicated ed25519 key to the deploy user's `authorized_keys` as
   `restrict,command="/usr/local/sbin/angelware-deploy" <key>`, and set the
   `production` environment secrets `ANGELWARE_DEPLOY_KEY` (the private key),
   `ANGELWARE_KNOWN_HOSTS` (the host's verified `known_hosts` lines),
   `ANGELWARE_RACK_HOST` and `ANGELWARE_RACK_USER`.

The workflow skips a revision that is no longer the tip of `main` when its turn
comes, so a push whose CI finishes late cannot replace a newer deployment. A
manual deploy is the same command over a normal SSH session:
`git archive <revision> | ssh host 'SSH_ORIGINAL_COMMAND="deploy <revision>" /usr/local/sbin/angelware-deploy'`.

### Upgrading across a schema change

Migrations are transactional and serialize through a PostgreSQL advisory lock. Existing WWE
credentials become shared accounts; its profiles, stats and files remain scoped to `svr2007`.
Migration 4 shares friends, friend requests, blocks and friend notifications across titles,
and on the first start afterwards the server adds every account's login ids for the other
titles' name hashing (logged once as `account login ids added`). What happens to existing
rows is listed under [shared accounts](architecture.md#shared-accounts); before upgrading a
populated database, these queries on the backup's restored copy show how many players it touches:

```sql
SELECT count(*) FROM accounts WHERE name <> lower(name);              -- gain the other titles' login id
SELECT lower(name), count(*) FROM accounts GROUP BY 1 HAVING count(*) > 1;  -- names that differ only in case
SELECT count(*) FROM (SELECT DISTINCT user_id, friend_id FROM friends) f; -- existing distinct friendship rows
```

The last count omits reverse rows the union adds and friendships made from
requests sent both ways.

The upgrade does not import a development database or test accounts.

### Rollback

An old binary refuses a schema newer than it supports. A release without a
schema change rolls back by deploying the previous revision again (or retagging
`angelware:rollback` as `angelware:local` and `bin/angelware up -d --no-build`);
gameplay data stays. After a schema change, restore that deployment's
pre-deploy dump together with the previous release, as described above. A
restore replaces newer writes, so take an extra dump first if the new release
accepted gameplay.

## Diagnostics

For structured configuration, set `log_level` in the game JSON (on the deployed
host, `shared/configs/angelware.json`) to `debug` for a hosted beta; see
[logging](logging.md) for what each level records. Set
`ANGELWARE_CAPTURE_EXTRA_UDP_PORTS=3658,4070` in `shared/.env` when OutRun's native relay and
Stacked are enabled (use only the needed ports for a smaller configuration). The
[diagnostics runbook](beta-diagnostics.md) describes retention and private incident bundles.
Raw captures, `.env` files, database dumps and recovered ticket/key material stay private.

## Publication boundary

The repository holds source, tests, documentation with documentation addresses
(192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24) and loopback, example
configuration, the deploy script and research tools that read your own discs.
It never holds `.env` files or the game JSON with real addresses, credentials or
keys, database dumps, captures, logs, disc images, extracted game code or
decompiler output. `tools/publication_audit.py --git` checks tracked files in CI.
