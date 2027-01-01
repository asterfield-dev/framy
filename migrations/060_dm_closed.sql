-- SPDX-License-Identifier: Apache-2.0
-- The people whose DM a stack's bot may not write to (docs/design.md, Results
-- made on the site). Telegram Login asked for that right as a person signed
-- in; the Asterfield account does not, so the site has to know when a result
-- cannot come to the chat and offers to open the bot. A row is written when
-- Telegram refuses the bot, and goes when it is let through or the person
-- presses Start. Each stack has a bot of its own.
CREATE TABLE dm_closed (
  user_id   BIGINT NOT NULL REFERENCES core.person(telegram_user_id) ON DELETE CASCADE,
  stack     TEXT NOT NULL DEFAULT '',
  closed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, stack)
);
