# Friends

DemonWare lobby service 9 (`bdFriends`): friendships, requests, blocks, friend
messages, game invitations and presence. Friendships, requests and blocks are
shared by every title, as accounts are.

| Task | Request | Effect |
| --- | --- | --- |
| 1 | propose(u8, u64 user[, blob, u32]) | request and notification 1; ignored between friends or towards a blocker; a repeat is not re-sent; a crossed request is an acceptance |
| 13 | withdraw(u8, u64 user) | notification 4 |
| 2, 3 | accept, reject(u8, u64 user) | friendship and notification 2, or notification 3; between players where either blocked the other, the request is answered but makes no friendship (the block check and the friendship write are one store operation, atomic with `SetBlock`) |
| 4 | remove(u8, u64 user) | friendship removed in both directions |
| 19 | pending requests(u8) | u64 user, name |
| 5 | friend list(u8) | u64 user, name, online (in any title) |
| 6, 7 | block(u8, u64 user, u8 level), block list(u8) | |
| 12 | message(u8, u64 user, ..., blob text) | notification 8 |
| 8 | invite(u8, u64 user, blob session id[8]) | notification 5, in this title only |
| 9, 10 | accept, reject invitation(u8, u64 user) | notification 6 or 7 to the inviter; the answer is recorded before the invite notification is cleared |

A user id a client sends is resolved through the account's login ids, so a
title that hashes names differently still reaches the same player.

Presence: the friend list reports a friend online if they are connected to any
title. When a player's first connection to any title opens, their online
friends get an online push (type 9) in whatever title they are in, and when the
last one closes, an offline push (10), if that title can push them: Stacked
only polls and has no presence messages, and presence is never stored. When a player's last connection to a
title closes, their pending invitations in that title are withdrawn. The
invitation lock is acquired with a deadline: a busy lock fails an invite or an
answer (error reply, nothing lost, so the player can retry), and cleanup on close
retries a busy lock up to twelve times.

## Options

`friends.Options` in `title.Lobby` (friends needs the mailbox):

| Field | Default | Purpose |
| --- | --- | --- |
| `Decode` | task id is the operation | SDKs that renumber or combine operations (Stacked) |
| `EncodeListReply` | `service.ListReply` | another list envelope or presence type |

Tests: `tests/service/friends` (reconnect during invitation cleanup),
`tests/games/svr2007` (requests, mailbox, presence),
`tests/games/{wsop2008,stacked}` (title variants), `tests/server` (friends and
presence across titles).
