-- SPDX-License-Identifier: Apache-2.0
-- The browsers a person put out of framy from another one: "Sign out
-- everywhere", a device ended in the settings, the account deleted
-- (docs/design.md, Accounts, Signing in by itself). Such a browser still has
-- its cookie and may still be signed in to the Asterfield account. Without
-- this row it would sign in to framy again by itself the next time somebody
-- opens the page there. A press of Sign in gives it a new cookie, and the row
-- goes when the old one would have.
--
-- Nothing of who it was: the hash of a cookie that opens nothing any more.
CREATE TABLE session_put_out (
  token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  until      TIMESTAMPTZ NOT NULL
);

CREATE INDEX session_put_out_by_time ON session_put_out (until);
