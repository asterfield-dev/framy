-- SPDX-License-Identifier: Apache-2.0
-- Validates the two CHECKs 042 added NOT VALID. VALIDATE CONSTRAINT reads
-- the rows under a lock that lets writes through, in a transaction of its
-- own after 042's.
ALTER TABLE catalog_model VALIDATE CONSTRAINT catalog_model_kind_check;
ALTER TABLE job VALIDATE CONSTRAINT job_kind_check;
