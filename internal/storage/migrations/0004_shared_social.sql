-- One account works in every title (0003 unified credentials). This finishes
-- the job: login ids for other titles' name hashing, shared friends, requests,
-- blocks and friend notifications. docs/architecture.md#shared-accounts.

-- Every id that signs in to an account. The server adds the ids other titles
-- derive from each name at startup (Tiger is not available in SQL); accounts
-- with logins_version 0 have not been visited yet. Own ids are inserted first,
-- so another account's alias can never take them.
CREATE TABLE account_logins (
 login_id bigint PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES accounts (user_id) ON DELETE CASCADE
);
CREATE INDEX account_logins_user ON account_logins (user_id);
INSERT INTO account_logins (login_id, user_id) SELECT user_id, user_id FROM accounts;
ALTER TABLE accounts ADD COLUMN logins_version smallint NOT NULL DEFAULT 0;

-- Friendships from every title are unioned (both directions kept).
ALTER TABLE friends RENAME TO game_friends;
CREATE TABLE friends (
 user_id bigint NOT NULL,
 friend_id bigint NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (user_id, friend_id)
);
INSERT INTO friends (user_id, friend_id, created_at)
 SELECT user_id, friend_id, min(created_at) FROM (
  SELECT user_id, friend_id, created_at FROM game_friends
  UNION ALL SELECT friend_id, user_id, created_at FROM game_friends
 ) f WHERE user_id <> friend_id GROUP BY user_id, friend_id;
DROP TABLE game_friends;

-- A block in any title applies everywhere, at its strongest level.
ALTER TABLE blocks RENAME TO game_blocks;
CREATE TABLE blocks (
 user_id bigint NOT NULL,
 blocked_id bigint NOT NULL,
 level smallint NOT NULL,
 PRIMARY KEY (user_id, blocked_id)
);
INSERT INTO blocks (user_id, blocked_id, level)
 SELECT user_id, blocked_id, max(level) FROM game_blocks GROUP BY user_id, blocked_id;
DROP TABLE game_blocks;

-- One pending request per pair: the earliest. Requests both ways are consent
-- both ways, so they become a friendship, as a crossed proposal does live,
-- unless either player blocked the other in any title.
ALTER TABLE friend_requests RENAME TO game_friend_requests;
CREATE TABLE friend_requests (
 from_id bigint NOT NULL,
 to_id bigint NOT NULL,
 data bytea,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (from_id, to_id)
);
INSERT INTO friend_requests (from_id, to_id, data, created_at)
 SELECT DISTINCT ON (from_id, to_id) from_id, to_id, data, created_at FROM game_friend_requests
 ORDER BY from_id, to_id, created_at, game_id;
DROP TABLE game_friend_requests;
CREATE INDEX friend_requests_to ON friend_requests (to_id);
INSERT INTO friends (user_id, friend_id)
 SELECT r.from_id, r.to_id FROM friend_requests r
 JOIN friend_requests back ON back.from_id = r.to_id AND back.to_id = r.from_id
 WHERE NOT EXISTS (SELECT 1 FROM blocks b WHERE (b.user_id, b.blocked_id) IN ((r.from_id, r.to_id), (r.to_id, r.from_id)))
 ON CONFLICT DO NOTHING;
DELETE FROM friend_requests r
 WHERE EXISTS (SELECT 1 FROM friends f WHERE f.user_id = r.from_id AND f.friend_id = r.to_id)
 OR EXISTS (SELECT 1 FROM blocks b WHERE b.user_id = r.to_id AND b.blocked_id = r.from_id);

-- Friend notifications (types 1-4 and 8, mailbox.sharedTypes) are delivered in
-- any title: game_id NULL. Invites stay in their title. Keep one notification
-- per still-pending request.
ALTER TABLE mailbox ALTER COLUMN game_id DROP NOT NULL;
UPDATE mailbox SET game_id = NULL WHERE type IN (1, 2, 3, 4, 8);
DELETE FROM mailbox m WHERE m.type = 1 AND (
 NOT EXISTS (SELECT 1 FROM friend_requests r WHERE r.from_id = m.from_id AND r.to_id = m.to_id)
 OR EXISTS (SELECT 1 FROM mailbox o WHERE o.type = 1 AND o.to_id = m.to_id AND o.from_id = m.from_id AND o.id < m.id));
DROP INDEX mailbox_to_id;
CREATE INDEX mailbox_to_id ON mailbox (to_id, id);
