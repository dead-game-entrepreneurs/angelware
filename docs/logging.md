# Logging

AngelWare writes structured JSON logs (`log/slog`) to stdout, the same shape
as Tubisoft. The default level is meant to be left on in production and still
be enough to investigate a player's report: who connected, from where, what
they did and why it ended. Packet-level detail is one setting away.

The level is `log_level` in the game JSON (`ANGELWARE_CONFIG`) or
`ANGELWARE_LOG_LEVEL` in the legacy environment configuration: `debug`, `info`
(default), `warn` or `error`. Hosted beta servers run at `debug`.

Logs contain client IP addresses and account names. Treat them like the
database: keep them private. Passwords and their Tiger hashes, message text
(friend messages, verified strings), task and file contents, session keys,
tickets and recovered peer key material are never logged at any level. Log
sizes, counts and types instead.

## Levels

| Level | Use it for |
| --- | --- |
| `error` | A service failed or stopped: a listener died, the database was unreachable or a store call failed, startup failed. |
| `warn` | Something an operator should look at: a frame or task that did not parse, a gateway hello rejected, a push dropped for a full client queue, relay or adaptive capacity exhausted, an invitation lock busy, a peer key not recovered. |
| `info` | One line per meaningful event (below). Never one per packet. |
| `debug` | Packet and task flows: every gateway task and reply (service, task, slot, sequence, sizes and timing), keepalives, auth responses, STUN discovery and introductions, relay probes, flows and drops, native relay sends. |

Events logged at `info`:

- Startup: each title (`title enabled`: its STUN port and mode or the title it
  shares with, extra UDP services, lobby services, TCP address and title ids);
  each listener (`tcp listening`, `stun listening`, `native relay listening`,
  `http listening`); HTTP requests are not logged;
  shared discovery; the login-id backfill (`account login ids added`).
- Connections: `connection opened` (`conn`, `ip`, `port`, `local_port`) once
  the first frame identifies an auth or gateway client, and `connection closed`
  (`reason`, `duration_ms`). A connection that never sends a usable frame (the
  container healthcheck, scanners) logs one `debug` line instead.
- Accounts: created, refused (`reason`), password changed, deleted (with the
  tickets revoked and connections closed); logins accepted (`login accepted`)
  or rejected (`reason`); guest logins; account changes refused (`reason`).
- Gateway: `gateway connected` once the ticket is redeemed.
- Matchmaking: sessions created, deleted and closed with their host; searches.
- Friends and mailbox: messages queued (type, sender and recipient ids, whether
  the recipient was online; never the text); friend requests ignored or dropped
  (`reason`); crossed requests accepted; mailbox deliveries (counts).
- Stats and files: stats deleted; files uploaded and downloaded.
- STUN and relay: introductions forwarded, blocked or mismatched; relay
  clients registered and expired; relay flows started and ended; adaptive
  relay routes offered; WWE's peer relay keys established and match addresses
  rewritten; OutRun native peers registered.
- Unimplemented tasks: `<service> task not implemented` with the task number.

## Fields

Use these keys consistently, so one player's session can be filtered end to
end.

| Key | Meaning |
| --- | --- |
| `game` | title key (every runtime line; on a connection once it is classified) |
| `conn` | short id of a TCP connection; every line from that connection carries it |
| `ip`, `port` | client address (`local_port` is the server port it reached) |
| `user` | account name as the account was created, once known |
| `user_id` | the account's user id, as 16 hex digits; `login_id` when a login used another of the account's ids |
| `from_id`, `to_id` | sender and recipient user ids of a message |
| `session` | a matchmaking session id, as hex |
| `service`, `task`, `slot`, `seq` | a lobby task: service number, task number, and the client's slot and sequence |
| `type` | an auth request, gateway message or mailbox message type |
| `bytes`, `size` | payload or file sizes |
| `from`, `endpoint`, `source`, `target` | UDP addresses in STUN and relay lines |
| `reason` | why something was refused or closed |
| `duration_ms` | how long a connection lasted |
| `err` | an error value |

The message (`msg`) is a short event name in lower case, such as
`login accepted` or `session created`; details go in fields, not in the
message text.

Services log through the connection's logger (`Conn.Log`), which already
carries `conn`, `ip`, `port`, `game`, `user` and `user_id`, or through the
runtime's logger for events without a connection.

`tests/server/logging_test.go` runs a session at `debug` and checks the
connection fields and that message text never reaches the log.
