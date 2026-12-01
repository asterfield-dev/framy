-- SPDX-License-Identifier: Apache-2.0
-- Contact sheets (#69, docs/agents.md, Sheets): one JPEG that shows the
-- results of a run, or files the person names, cell by cell. A sheet is the
-- person's file: counted in storage and deleted with the account like any
-- other, and deleted with any file it shows. It is a copy the CLI
-- downloads at once, so it lives a day after it was last asked for.
--
-- sheet_of: the files a sheet shows, in its order, so deleting one of them
-- finds the sheets to delete with it.
-- sheet_key: the SHA-256 of what was asked (the run, the files, the frames
-- per clip, the size of a cell), so the same request finds the same sheet
-- instead of drawing it again.
-- sheet_cells: what each cell shows (the file, its number in the run, the
-- time of a clip's frame), as the agent API answers it.
-- sheet_used_at: when the sheet was last asked for; the sweep deletes it a
-- day later.
--
-- not additive: asset_kind_check widens to 'sheet', a kind only a release
-- with this migration writes. The released binary picks files by kind
-- ('upload' for the sweep, 'result' and 'joined' for thumbnails and
-- shares), so it passes sheets by; it counts them in storage and deletes
-- them with the account, as it should. It does not delete a sheet with a
-- file it shows: while it runs beside the test bot on this schema, such a
-- sheet stays until a release with this migration sweeps the sheets whose
-- files are gone, within the hour. Every CHECK here, the wider kind and the
-- four that tie the new columns to it, goes in NOT VALID, so adding it
-- scans no row under the table's lock; a later migration validates them,
-- as AGENTS.md asks. The columns come bare and NULL, which rewrites
-- nothing, and the unique index is on a column that no row has yet.
ALTER TABLE asset DROP CONSTRAINT asset_kind_check;
ALTER TABLE asset ADD CONSTRAINT asset_kind_check CHECK (kind IN ('upload', 'result', 'joined', 'sheet')) NOT VALID;

ALTER TABLE asset
  ADD COLUMN sheet_of BIGINT[],
  ADD COLUMN sheet_key BYTEA,
  ADD COLUMN sheet_cells JSONB,
  ADD COLUMN sheet_used_at TIMESTAMPTZ;

ALTER TABLE asset
  ADD CONSTRAINT asset_sheet_of_check CHECK (sheet_of IS NULL OR kind = 'sheet') NOT VALID,
  ADD CONSTRAINT asset_sheet_key_check CHECK (sheet_key IS NULL OR (kind = 'sheet' AND octet_length(sheet_key) = 32)) NOT VALID,
  ADD CONSTRAINT asset_sheet_cells_check CHECK (sheet_cells IS NULL OR kind = 'sheet') NOT VALID,
  ADD CONSTRAINT asset_sheet_used_at_check CHECK (sheet_used_at IS NULL OR kind = 'sheet') NOT VALID;

CREATE UNIQUE INDEX asset_sheet_key ON asset (user_id, sheet_key) WHERE sheet_key IS NOT NULL;
CREATE INDEX asset_sheet_of ON asset USING gin (sheet_of) WHERE sheet_of IS NOT NULL;
CREATE INDEX asset_sheet_used ON asset (sheet_used_at) WHERE kind = 'sheet';
