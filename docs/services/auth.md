# Auth

DemonWare's auth service (`bdAuthService`). One TCP connection per request on
the shared auth/lobby port; `internal/server` routes it by the title id every
request starts with. Requests use even message types; replies use type + 1 and
start with a u32 status (700 OK, 701 failed, 704 bad account, 707 name exists).

| Request | Answer |
| --- | --- |
| `0x00` create account: 0x60-byte block (magic, name, Tiger(password)) under the fixed signup key | creates the account with the title's user id and every other title's login id for the name; 707 when the name or any of those ids is taken |
| `0x02` change password, `0x06` delete account: a block encrypted with the current Tiger(password) | proves the password, then changes it, or deletes the account and its data in every title, revokes its tickets and closes its open gateway connections |
| `0x0A` login: 8-byte user id the client derived from the typed name | `0x0B` ticket encrypted with the account's Tiger(password) (`verify` mode) or `0x11` in the clear (`open` mode) |
| `0x10` guest login (titles that opt in) | `0x11` ticket for a fresh random identity; no account is written |

Login (read the account, issue the ticket) and password change or deletion
(prove the password, change the account, revoke its tickets, close its
connections) hold a per-user lock (`Sessions.LockUser`). So a deletion's
cleanup reaches only the account it deleted, never a re-registered one, and a
password is checked against the same account it changes. A login whose second
read finds the login id on another account is refused.

The ticket block carries the account's own user id, the title id, the name and
the 24-byte lobby session key; the opaque lobby ticket after it is redeemed by
the gateway. Both bind the title key and the wire dialect.

## Login ids

A client derives its user id from the typed name: `Tiger(name)[:8]`, or for
WSOP 2008 of the name with ASCII letters lowercased (`FoldedNameID`). The id a
login sends is looked up in the shared `account_logins` table, so either id
signs in to the one account, and the session and ticket carry the account's
own id. The exception is an older account whose other-title id another account
already held when ids were backfilled ("BOB" when "Bob" is older): it keeps
signing in only with its own id, in the titles that derive it. `LoginIDs(name)` lists every id a supported title derives; new
accounts register all of them and the server backfills them for older accounts
at startup (see [shared accounts](../architecture.md#shared-accounts)).

Whether WSOP accepts a ticket whose user id differs from the one it sent (a
mixed-case account made in another title) is not yet confirmed on a retail
client; before this change that login failed outright.

## Options

`title.Auth(env, titleID, protocol)` fills in the process-wide settings. A
title may then set `NameID` (its signup hashing rule), `AllowGuest`, and
`ObserveLogin` (WWE's peer rewriter learns each login's public seed).

## Logs

Logins, signups, password changes and deletions log the account name and user
id (and the login id when it differs). Passwords, hashes, tickets and session
keys are never logged.

Tests: `tests/games/svr2007` (signup, verified and open login, password change,
deletion), `tests/server` (shared accounts, login ids across titles),
`internal/server` (first-frame routing, in-package), `tests/games/familyfeud`
(guests).
