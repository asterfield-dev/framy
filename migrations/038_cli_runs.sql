-- SPDX-License-Identifier: Apache-2.0
-- Runs of the agent API (docs/agents.md, Runs): the jobs of one POST runs
-- are surface 'cli' and share a batch, and a run sends its results to the
-- person's Telegram DM only when it asks (deliver), and the person's own
-- switch for those messages is on. The run keeps the digest of its request
-- and the key each job was sent with.
--
-- not additive: job.surface is widened by 'cli'. Every surface the released
-- binary writes stays allowed, and it reads a job of any surface as it
-- reads a site's: it lists it in the library and sends no DM of it, since
-- its sender reads only surface 'site'. The new check is NOT VALID, as
-- AGENTS.md asks of a check on a table with rows; every row holds to it,
-- and a later migration validates it.
ALTER TABLE job DROP CONSTRAINT job_surface_check;
ALTER TABLE job ADD CONSTRAINT job_surface_check
  CHECK (surface IN ('site', 'mini_app', 'group', 'dm', 'guest', 'cli')) NOT VALID;

-- deliver: the run asked for its results in the DM. Only a run of the
-- agent API sets it; the site's results go to the DM by the person's switch
-- alone.
ALTER TABLE job ADD COLUMN deliver BOOLEAN NOT NULL DEFAULT false;

-- request_digest: the SHA-256 of the run's request in the vocabulary,
-- shown left out, on every job of the run, so a repeat of its
-- Idempotency-Key with another request is told so rather than answered
-- with this run.
ALTER TABLE job ADD COLUMN request_digest TEXT;

-- key_last4: the last four characters of the person's key the job was sent
-- with, written when the adapter submits it, so a run's charge names the
-- key that paid and not one that replaced it since. NULL for a free run and
-- for a job never sent.
ALTER TABLE job ADD COLUMN key_last4 TEXT;

-- What the sender of DMs looks for among the agent's runs, beside
-- job_site_press_end (031). Every job of the agent API is in a batch, so a
-- run of one job is found by this index too.
CREATE INDEX job_cli_press_end ON job (finished_at) WHERE surface = 'cli' AND deliver AND batch IS NOT NULL;
