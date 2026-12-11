# Working on AngelWare

AngelWare revives DemonWare's online service for unmodified PS2 game clients.
One server runs every title; each title composes shared services (auth,
matchmaking, stats, mailbox, friends, files, title utilities, STUN) and
supplies small codecs and policies. Read the [README](README.md) and
[architecture](docs/architecture.md) first, then the
[service pages](docs/services/README.md) and the title's notes under
`docs/games/<key>/` before changing wire behavior. Real-console compatibility
is the requirement; emulator-only fixes are out of scope, and client patches
(OutRun's PNACH) stay optional.

## Where code goes

| Path | Owns |
| --- | --- |
| `cmd/angelware` | Process entry point; `definitions` registers every title |
| `internal/app` | Configuration (`ANGELWARE_*`, game JSON), building runtimes, listener validation, the login-id backfill at startup, the loopback HTTP listener (`/healthz`, the [stats document](docs/stats-api.md)) |
| `internal/server` | The shared auth/lobby TCP port: first-frame classification, routing by title id and ticket |
| `internal/service` | Framework: gateway connection and task envelope, sessions and tickets, `Runtime`, `Conn`, shared `Presence` |
| `internal/service/<name>` | A shared service and its options or codec hooks (`auth`, `matchmaking`, `stats`, `mailbox`, `friends`, `files`, `titleutil`, `stun`) |
| `internal/title` | `Definition`, `Env`, `Lobby` and `Assemble` (registration order) |
| `internal/game` | `game.Info` and helpers shared by titles |
| `internal/games/<key>` | A title's identity, composition, codecs, policies and peer transport |
| `internal/protocol/{frame,bitbuf,dwcrypto}` | Wire framing (legacy and MMP3), typed bit buffers, Tiger and 3DES |
| `internal/storage` | Store interfaces, the PostgreSQL and memory stores, embedded migrations |
| `tests/` | Public-API suites mirroring the source path; harnesses in `tests/support` |
| `tools/`, `patches/`, `ops/` | Research scripts for your own discs and the publication audit, the OutRun PNACH, the beta capture service |
| `deploy/` | `angelware-deploy`, the production deploy entrypoint, and `bin/angelware` and `bin/backup` for the host |

Shared behavior belongs in `internal/service/<name>`; title wire formats and
policy belong in `internal/games/<key>`. A shared service never checks a
title's key: add an option or a codec hook instead. Services depend on each
other through small consumer-side interfaces. Accounts, login ids, friends,
requests, blocks, friend notifications and presence are shared by every title;
profiles, stats, files, rooms and invitations are per title. Adding a title
follows [Adding a title](docs/architecture.md#adding-a-title).

## Work from client evidence

1. Identify the title, region, disc serial and menu action. Trace the path
   through the client and the server before editing either side.
2. Establish wire behavior from Ghidra (`tools/ghidra_*.sh`), the PCSX2
   debugger, a redacted capture or a retail test. Cite client addresses in a
   short comment and in the title's notes, and label what was observed in a
   retail run, what was read from client code, and what is still a candidate.
3. Reproduce the problem over the wire with `tests/support/titletest` and add a
   focused regression case. Use synthetic accounts and frames; when a test
   reproduces a retail packet, keep only the public fields, not the capture.

Changing a title's connectivity (introductions, relay, adaptive mode, peer
rewriting) needs the evidence in `docs/games/<key>/`, including working-direct
and blocked-direct outcomes. Don't guess a title from IP, port or DNS history.

## Verify

`scripts/go` runs the Go version pinned in [go.mod](go.mod) in Docker. CI
(`.github/workflows/ci.yml`, "Test and audit") runs the equivalent of:

```sh
scripts/go fmt ./...                # CI fails on: gofmt -l cmd internal tests
scripts/go vet ./...
scripts/go mod tidy -diff
scripts/test-postgres -race ./...   # disposable PostgreSQL; runs every test, including database-backed ones
python3 tools/publication_audit.py --git
python3 -m unittest discover -s ops/capture -p 'test_*.py'
python3 -m unittest discover -s tools -p 'test_*.py'
```

`scripts/go test ./...` is the quick run without a database. `-race` needs
cgo, which `scripts/test-postgres` has (or set `ANGELWARE_GO_IMAGE=golang:1.27.4`
for `scripts/go`). CI also builds the PNACH transport and both Docker images and starts the
Compose stack until the healthcheck passes. The audit's `--git` mode reads only
tracked and staged files, so `git add` new files first.
Untracked local Go programs (for example under the ignored `work/`) are part of
`./...` on your machine, so keep them building or list packages explicitly.
A push to `main` deploys to production automatically once CI passes
([automatic deployment](docs/deployment.md#automatic-deployment)).

## Docs, logs and publication

Keep handwritten code comments to about two lines; put protocol rationale in
`docs/games/<key>/` and link to it. Update `.env.example`, `compose.yaml`, the
example game JSON in `configs/`, the README, [ports](docs/ports.md) and
[configuration](docs/deployment.md#configuration) together when a setting or port
changes, the title's "Stats" section in `docs/games/<key>/` when its
matchmaking `Describe` hook changes (the [stats document](docs/stats-api.md)
never carries names or addresses), and [connecting a game](docs/playing.md) when what a game supports or
its client setup changes. Keep the [architecture](docs/architecture.md) and
[service pages](docs/services/README.md) current with the code.

Logging follows [docs/logging.md](docs/logging.md): client IPs, account names
and user ids are logged on purpose; passwords and their Tiger hashes, message
text, task and file contents, session keys, tickets and recovered peer key
material never are, at any level. One `info` line per meaningful event; packet
and task flows at `debug`. Use the documented field keys (`conn`, `ip`, `user`,
`user_id`, `reason`, ...).

Docs, tests and fixtures use only documentation addresses (192.0.2.0/24,
198.51.100.0/24, 203.0.113.0/24) and loopback; `tools/publication_audit.py`
rejects other IPv4 addresses (apart from OutRun's virtual relay range and the
community DNAS address), email addresses, home-directory paths and key material. Never commit `.env` files,
credentials, database dumps, captures, logs, disc images, extracted game code
or decompiler output; `disc/`, `work/` and `ghidra/` stay local
([publication boundary](docs/deployment.md#publication-boundary)). Captures from
the beta capture service can hold credentials and stay private.
