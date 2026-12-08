-- SPDX-License-Identifier: Apache-2.0
--
-- Provider-reported progress for a running video job (OpenRouter's
-- status_detail and progress percentage). Both columns are nullable so older
-- binaries keep working during a rolling deploy.
ALTER TABLE job
    ADD COLUMN stage text,
    ADD COLUMN progress real;
