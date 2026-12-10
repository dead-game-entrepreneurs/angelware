# Services

Each page describes one shared service: what it was in DemonWare, the tasks or
datagrams it answers, its options, the hooks a title supplies and their
defaults, what it shares across titles, and where its tests live. The framework
they run on (gateway, sessions, runtimes, presence) is described in
[architecture](../architecture.md#runtime-connections-and-services).

| Service | Package | Wire |
| --- | --- | --- |
| [Auth](auth.md) | `internal/service/auth` | TCP auth requests (even message types) |
| [Matchmaking](matchmaking.md) | `internal/service/matchmaking` | lobby service 5 |
| [Stats](stats.md) | `internal/service/stats` | lobby service 4 |
| [Mailbox](mailbox.md) | `internal/service/mailbox` | lobby service 6, gateway push (message 2) |
| [Friends](friends.md) | `internal/service/friends` | lobby service 9 |
| [Files](files.md) | `internal/service/files` | lobby service 10 (DemonWare storage) |
| [Title utilities](titleutil.md) | `internal/service/titleutil` | lobby service 12 |
| [STUN](stun.md) | `internal/service/stun` | UDP discovery, introduction and relay |

Profiles (lobby service 8) have no shared service: each title answers it in its
own package (WWE stores versioned profile records; the poker titles and OutRun
answer a bootstrap query).

## Composition

What each title composes in `internal/games/<key>/game.go`. "Default" means the
shared behavior with no title hooks.

| Title | Auth | Matchmaking | Profiles | Stats | Mailbox | Friends | Files | Title utilities | STUN | Extra |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `svr2007` | legacy, name as typed | search, two-player connectivity inspection | versioned records | board codecs | default | default | yes | yes | direct, discovery v2 | WWE peer rewriter and observer (settings) |
| `outrun2006` | legacy, name as typed | search, validation, 50 results | bootstrap | configurable board order | default | default | yes | — | direct only, native discovery v1 | native relay on UDP 3658 (setting) |
| `familyfeud` | legacy, guests only | search, validation | — | — | — | — | — | — | adaptive, discovery v2 | — |
| `wsop2008` | MMP3, lowercased name | search, validation | bootstrap | poker codecs | own codec | default | — | — | adaptive, discovery v2 | — |
| `stacked` | legacy, name as typed | 33-byte addresses, 35 results, own reply codec | bootstrap and account check | own handler on shared reads | own codec, poll only, own fetch handler | renumbered tasks, I32 presence | — | — | adaptive, discovery v1 | service 33 (tournaments, empty) |
| `codbro` | — | — | — | — | — | — | — | — | relay, discovery v1 | — |

## Tests

Each service page ends with where its tests live. Wire-level suites run whole
titles through `tests/support/titletest` (`tests/games/<key>`, `tests/server`);
storage behaviour is in `tests/storage` on both stores; service internals that
need unexported state stay next to the code (`internal/service/...`). See
[Tests](../architecture.md#tests).

## Adding a title

See [Adding a title](../architecture.md#adding-a-title).
