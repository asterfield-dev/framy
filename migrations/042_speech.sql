-- SPDX-License-Identifier: Apache-2.0
-- Voice (docs/design.md, Voice): a model and a job of the kind 'speech', a
-- voice read from a text. A speech job keeps its text in prompt and its
-- voice, language and format in settings, as every job keeps its settings;
-- what it makes is a result asset of an audio type (audio/mpeg, audio/wav),
-- kept and deleted as any result is.
--
-- not additive: catalog_model_kind_check and job_kind_check widen to
-- 'speech'. Every kind the released binary writes stays allowed. Only
-- production syncs the catalog (docs/design.md, Stacks), so no speech model
-- is in it, and no job can be of the kind, until production runs a release
-- with this migration and the code that reads it. Both go in NOT VALID, so
-- adding them scans no row under the table's lock; 043 validates them.
ALTER TABLE catalog_model DROP CONSTRAINT catalog_model_kind_check;
ALTER TABLE catalog_model ADD CONSTRAINT catalog_model_kind_check CHECK (kind IN ('image', 'video', 'speech')) NOT VALID;

ALTER TABLE job DROP CONSTRAINT job_kind_check;
ALTER TABLE job ADD CONSTRAINT job_kind_check CHECK (kind IN ('image', 'video', 'speech')) NOT VALID;
