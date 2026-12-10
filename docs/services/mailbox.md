# Mailbox

DemonWare lobby service 6 (`bdMessaging` as the PS2 SDKs use it): stored
notifications the game polls about once a second and acknowledges, so a player
who was offline sees them at their next login.

| Task | Request | Reply |
| --- | --- | --- |
| 1, 5 | fetch(u8, u32 offset, u32 count, bool, bool) | u32 count, messages (at most 50) |
| 4 | ack(u8, u64 message id) | — |
| 6 | mark(u8, u64 message id, bool) | — |

In the default codec (`DefaultFields`) a message is u32 type, u64 timestamp,
u64 id, u32 0, bool 0, u64 sender, sender name, then per type: friend request
(1) a u16 length, always written, and the blob only when it is non-zero;
invitation and its answers (5-7) the session id blob, then the same u16 length
and optional blob; friend message, online, offline (8-10) a blob. A push (gateway message 2) carries one message in the
same encoding.

## Shared and per-title messages

Friend notifications (types 1-4 and 8) are stored once for every title: the
first title the player opens that can encode the type delivers it, and an ack
or clear from any title removes it. Invitations and their answers (5-7) stay in
the title that sent them. Presence (9, 10) is pushed, never stored. A fetch
also deletes friend-request notifications whose request was already resolved,
each by its message id, so a fresh request between the same pair keeps its own.

`Notify` stores a message only if the sending title's codec can encode it,
then pushes it to the recipient's open connections: in any title for a shared
type, in this title otherwise. Each connection encodes with its own title's
codec, and a title that cannot encode a type skips the push.

## Options

`mailbox.Options` in `title.Lobby`:

| Field | Default | Purpose |
| --- | --- | --- |
| `Codec` | `mailbox.DefaultFields` | the title's message layout; returning nil omits a type the SDK lacks |
| `Poll` | pushes on | SDKs that only poll (Stacked) |

`title.Lobby.MailboxHandler` replaces the fetch handler for an SDK whose task
layout differs (Stacked's poll); it should call `Service.Fetch`, which applies
the scope rules above.

Tests: `tests/games/svr2007` (fetch alignment, acks, pushes),
`tests/games/{wsop2008,stacked}` (title codecs), `tests/server` (shared
notifications reach only titles that decode them), `tests/storage` (scopes).
