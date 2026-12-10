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

`Install(rt)` registers service 5 and a close hook that drops the host's
sessions. Rooms are per title even on a shared listener.

Tests: `internal/service/matchmaking` (observer, in-package),
`tests/games/<key>` (each title's search policy and room lifecycle),
`tests/server` (rooms stay in their title for a shared account).
