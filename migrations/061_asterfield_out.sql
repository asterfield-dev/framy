-- SPDX-License-Identifier: Apache-2.0
-- Signing out everywhere in the Asterfield account ends every session of the
-- person here (docs/design.md, Accounts, Events): those that came of the
-- account, those from before it, and every CLI that any of them let in. 059
-- tied only the first kind to it. And what the account says to have happened
-- at a moment reaches what began by then, never what began after.
--
-- Two new tables, and columns of old ones that may stay empty: the released
-- binary writes none of them, and reads them never.

-- When the proof a session came of was signed: the iat of an id_token, the
-- auth_date of a Mini App's initData, and for a CLI what the session had that
-- let it in. So a program let in with a session that should have ended by
-- then ends with it. Empty is created_at.
ALTER TABLE session ADD COLUMN began_at TIMESTAMPTZ;
-- The same of the session that approved a device sign-in, for the CLI that
-- will collect it. Empty is answered_at.
ALTER TABLE device_login ADD COLUMN began_at TIMESTAMPTZ;

-- The session of the account the sign-in was made with, as the account names
-- it to framy: signing out of that one there ends only what came of it.
-- id_token is kept for the site's sessions and goes with them: it is how
-- framy shows the account whose session in this browser to end.
ALTER TABLE asterfield_session
  ADD COLUMN sid TEXT NOT NULL DEFAULT '',
  ADD COLUMN id_token TEXT;
ALTER TABLE asterfield_device ADD COLUMN sid TEXT NOT NULL DEFAULT '';

-- Every Telegram of the account, the main one too, and when the account said
-- so: the sessions from before the account are known by these numbers alone.
-- version is the account's own count of its changes: of two things it said it
-- tells which is the newer, also within one second and in the wrong order.
ALTER TABLE asterfield_person
  ADD COLUMN telegram_ids BIGINT[] NOT NULL DEFAULT '{}',
  ADD COLUMN version BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN told_at TIMESTAMPTZ NOT NULL DEFAULT 'epoch';

-- The moments up to which a sign-in of the account opens nothing any more. An
-- event may come between the account's token and the session made of it, and
-- would find no session to end. sid '' is all of them; a session of the
-- account that has a row of its own is over, whatever the time. With main,
-- only the sign-ins for another Telegram: the main one changed then.
CREATE TABLE asterfield_out (
  sub  UUID NOT NULL,
  sid  TEXT NOT NULL DEFAULT '',
  main BIGINT NOT NULL DEFAULT 0,
  at   TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (sub, sid, main)
);

-- The same of a person, for a sign-in that names no account: a Mini App's
-- initData is good for an hour, and would sign in anew whoever signed out.
-- No reference to core.person: the account may name a Telegram that was
-- never here. The rows of both tables go after a day, when no proof that old
-- is taken.
CREATE TABLE asterfield_out_person (
  user_id BIGINT PRIMARY KEY,
  at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX asterfield_out_by_time ON asterfield_out (at);
CREATE INDEX asterfield_out_person_by_time ON asterfield_out_person (at);
