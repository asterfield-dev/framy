-- SPDX-License-Identifier: Apache-2.0
-- Runs of the agent API (docs/agents.md, Runs): the jobs of one POST runs
-- are surface 'cli' and share a batch, and a run sends its results to the
-- person's Telegram DM only when it asks (deliver), and the person's own
-- switch for those messages is on.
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

-- What the sender of DMs looks for among the agent's runs, beside
-- job_site_done and job_site_press_end (020, 031).
CREATE INDEX job_cli_done ON job (finished_at) WHERE surface = 'cli' AND deliver AND status = 'done' AND deleted_at IS NULL;
CREATE INDEX job_cli_press_end ON job (finished_at) WHERE surface = 'cli' AND deliver AND batch IS NOT NULL;
