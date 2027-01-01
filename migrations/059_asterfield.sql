-- SPDX-License-Identifier: Apache-2.0
-- Sign-in through the Asterfield account (docs/design.md, Accounts). A person
-- of framy stays core.person.telegram_user_id, the number the account sends
-- as telegram_id; these tables only say which account a sign-in came of.
-- Nothing of them is read or written while ASTERFIELD_ISSUER is not set, but
-- for the link of a session made before it was taken away.
--
-- Four new tables and no change of an old one: the released binary goes on
-- as it was, and what it deletes takes its row here with it.

-- The account's number for a person in framy, `sub`, beside the Telegram
-- number its last sign-in was for. When the person makes another Telegram
-- their main one, the next sign-in is for that number: the row then shows
-- that framy opens as another person, which the site says. No file, run or
-- key moves between the two numbers.
CREATE TABLE asterfield_person (
  sub      UUID PRIMARY KEY,
  user_id  BIGINT NOT NULL REFERENCES core.person(telegram_user_id) ON DELETE CASCADE,
  first_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A person's deletion, in framy and in core.
CREATE INDEX asterfield_person_by_person ON asterfield_person (user_id);

-- The sessions that came of a sign-in through the account: the site's, and
-- those of a CLI such a session let in. "Sign out everywhere" in the account
-- ends exactly these.
CREATE TABLE asterfield_session (
  token_hash BYTEA PRIMARY KEY REFERENCES session(token_hash) ON DELETE CASCADE,
  sub        UUID NOT NULL
);

CREATE INDEX asterfield_session_by_sub ON asterfield_session (sub);

-- A device sign-in such a session approved and no CLI has collected yet.
CREATE TABLE asterfield_device (
  device_hash BYTEA PRIMARY KEY REFERENCES device_login(device_hash) ON DELETE CASCADE,
  sub         UUID NOT NULL
);

CREATE INDEX asterfield_device_by_sub ON asterfield_device (sub);

-- The events of the account framy has taken, by their id: the account sends
-- one again until framy answers, for a week, and the second time changes
-- nothing. A row goes after eight days.
CREATE TABLE asterfield_event (
  jti     TEXT PRIMARY KEY CHECK (char_length(jti) BETWEEN 1 AND 128),
  seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX asterfield_event_by_time ON asterfield_event (seen_at);
