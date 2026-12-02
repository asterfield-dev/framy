-- SPDX-License-Identifier: Apache-2.0
-- The SHA-256 of the catalog files (catalog/*.yaml, embedded in the binary)
-- the last catalog sync was built from, beside catalog_synced_at. A start
-- whose files differ, or find NULL, syncs at once instead of waiting out the
-- hour, so a deploy that changed the overlay shows it at once
-- (catalog.Syncer.Run). Only production syncs the catalog, so only it
-- writes and reads the column; a release before this one leaves it as it
-- is and the next start of this one syncs at once.
ALTER TABLE runtime_state ADD COLUMN catalog_files_sha256 TEXT;
