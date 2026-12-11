# Matchmaking

DemonWare lobby service 5 (`bdMatchMaking`). A host registers a session; others
search for and look up sessions. Sessions live only as long as the host's
gateway connection and are never stored.

| Task | Request | Reply |
| --- | --- | --- |
| 1 | create(u8, session info) | blob id[8], blob key[16] assigned by the server |
| 2 | update(u8, session info) | — |
| 3 | delete(u8, blob id) | — |
| 4 | find by id(u8, blob id) | the stored info |
| 5 | find(u8, query) | matching infos, at most `MaxResults` (default 20) |

A session info starts with the common base (host address blob, id, key, four
i32 slot counts) followed by the title's fields; the host's info is returned to
searchers unchanged except for the id and key the server assigned.

## Options and hooks

| Field | Default | Purpose |
| --- | --- | --- |
| `Validate` | accept | reject a malformed title-specific info |
| `Search` | none: no rooms are returned | the title's query policy over candidate rooms; every title that lists rooms must set it |
| `EncodeReply` | `service.ListReply` | SDKs with another list envelope (Stacked) |
| `AddressSize` | 25 | serialized host address length (Stacked: 33) |
| `MaxResults` | 20 | search result cap |
| `Disclosed`, `Removed` | none | a title's native peer transport admits viewers of a room (OutRun's relay) |
| `InspectConnectivity`, `Completed`, `ObserveConnectivity` | none | WWE's two-player direct-completion observer |
| `Describe` | `SlotCounts` | a room's players, capacity, game type, map and settings for the [stats document](../stats-api.md); never names |

`Install(rt)` registers service 5 and a close hook that drops the host's
sessions, and installs `Runtime.ListRooms`. Rooms are per title even on a shared
listener.

`Rooms()` snapshots the open sessions under the matchmaking lock, oldest first,
for the stats document. Each room's id is its creation counter, and it counts
at least one player, its host, since a session lives only while the host is
connected (WWE hosts register with zero used slots). `SlotCounts` reads players
and capacity from the common slot fields (public plus private, used and
maximum); a title whose slots mean something else (Stacked: free and maximum
seats) or that decodes its game fields supplies its own `Describe`. Each title's
"Stats" section in `docs/games/<key>/` lists what it reports.

Tests: `internal/service/matchmaking` (observer, in-package),
`tests/games/<key>` (each title's search policy and room lifecycle),
`tests/server` (rooms stay in their title for a shared account), `tests/app`
(every title's rooms in the stats document).
