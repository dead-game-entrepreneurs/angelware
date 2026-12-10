# Stats

DemonWare lobby service 4 (`bdStats`): per-title leaderboards.

| Task | Request | Reply |
| --- | --- | --- |
| 1 | write(u8, u8 flag, i32 board, u64 0, i64 rating, values...) | — |
| 2 | delete(u8, i32 board, u64 user): user 0 is the caller | — |
| 3, 4 | read players(u8, i32 board, one or n u64 users) | rows |
| 5 | read range(u8, i32 board, u64 user, u64 position, i64 count) | rows around a player, or from a 1-based position |
| 6 | read filtered | no rows |

A read reply is u32 count, u32 total rows on the board, then rows of u64 user,
i64 rating, u64 rank, string name and the board's columns as written. Ranks are
unique; ties are ordered by user id.

## Options

`stats.Handler(stats.Options{...})`:

| Field | Default | Purpose |
| --- | --- | --- |
| `Ascending(board)` | descending | boards where lower is better (lap times) |
| `DecodeWrite` | i32 values | the title's write layout, extra opaque columns |
| `EncodeRow` | i32 values | the title's row layout |
| `ParseRead` | `stats.ParseRead` | the title's query layout |
| `EncodeReply` | count, total, rows | another list envelope |

Stacked wraps the shared reads in its own handler for its signed write format.

Stats are never shared across titles, even for one account.

Tests: `tests/games/svr2007` (leaderboards), `tests/games/{outrun2006,wsop2008,stacked}`
(title codecs), `tests/storage` (ranking on both stores).
