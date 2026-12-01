-- SPDX-License-Identifier: Apache-2.0
-- Sign-in for agents (docs/agents.md, Sign-in): `framy login` asks for a
-- device code, the person confirms it on the site, and the CLI gets a
-- bearer token of a session of kind 'cli'. Every session also gets what the
-- settings need to list and end it one by one: a public id, a label, the
-- client and when it was last used.
--
-- not additive: session.kind is widened by 'cli'. Every kind the released
-- binary writes stays allowed, and it looks a session up by the kind its
-- credential implies, so it never takes a 'cli' row for anything. The new
-- check is NOT VALID, as AGENTS.md asks of a check on a table with rows;
-- every row holds to it, and a later migration validates it.
ALTER TABLE session DROP CONSTRAINT session_kind_check;
ALTER TABLE session ADD CONSTRAINT session_kind_check CHECK (kind IN ('site', 'miniapp', 'cli')) NOT VALID;

-- public_id names a session to its owner (GET /api/sessions, DELETE
-- /api/sessions/{id}) and opens nothing. The database draws it, for the
-- rows already here and for those the released binary writes as for
-- framy's own. label and client are what the device said of itself (a
-- CLI's "Claude Code on MacBook-Pro" and "framy-cli/0.1.0"), or the system
-- and the browser of a site session. last_used_at is written at most once
-- an hour per session.
ALTER TABLE session
  ADD COLUMN public_id UUID NOT NULL DEFAULT gen_random_uuid(),
  ADD COLUMN label TEXT NOT NULL DEFAULT '' CHECK (char_length(label) <= 64),
  ADD COLUMN client TEXT NOT NULL DEFAULT '' CHECK (char_length(client) <= 64),
  ADD COLUMN last_used_at TIMESTAMPTZ;

-- A device sign-in waiting for the person (RFC 8628). Neither code is kept,
-- only its HMAC-SHA256 under a key derived from the stack's Telegram Login
-- client secret: device_hash is the CLI's secret, user_hash the eight
-- letters the person types or follows a link with, which a plain hash would
-- not hide from whoever read the table (20^8 codes are tried in seconds).
-- So a copy of the table alone answers no pending sign-in. A row lives ten
-- minutes; the poll that finds it approved makes the session and deletes it
-- in one transaction, so a code gives one token. It is answered and polled
-- on the stack that made it, and its session is of that stack. How often a
-- CLI may poll is held in memory (web.ClassDevicePoll), so a poll of a
-- pending row writes nothing.
CREATE TABLE device_login (
  device_hash BYTEA PRIMARY KEY CHECK (octet_length(device_hash) = 32),
  user_hash   BYTEA NOT NULL UNIQUE CHECK (octet_length(user_hash) = 32),
  stack       TEXT NOT NULL DEFAULT '' CHECK (stack ~ '^([a-z][a-z0-9]{0,15})?$'),
  client      TEXT NOT NULL DEFAULT '' CHECK (char_length(client) <= 64),
  label       TEXT NOT NULL DEFAULT '' CHECK (char_length(label) <= 64),
  -- CF-IPCountry of the request that started it, believed only from a
  -- trusted proxy: two letters, T1 for Tor, '' when unknown.
  country     TEXT NOT NULL DEFAULT '' CHECK (country ~ '^([A-Z]{2}|T1)?$'),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at  TIMESTAMPTZ NOT NULL,
  state       TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'denied')),
  -- Who answered, and when. A person's deletion and "sign out everywhere"
  -- take an approval nobody has collected yet with them.
  user_id     BIGINT REFERENCES core.person(telegram_user_id) ON DELETE CASCADE,
  answered_at TIMESTAMPTZ,
  CHECK ((state = 'pending') = (user_id IS NULL)),
  CHECK ((state = 'pending') = (answered_at IS NULL))
);

CREATE INDEX device_login_by_person ON device_login (user_id);
-- The sweep of expired rows.
CREATE INDEX device_login_by_expiry ON device_login (expires_at);
