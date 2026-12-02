-- SPDX-License-Identifier: Apache-2.0
-- Validates the three CHECKs 045 added NOT VALID. VALIDATE CONSTRAINT reads
-- the rows under a lock that lets writes through, in a transaction of its
-- own after 045's.
ALTER TABLE voice_sample VALIDATE CONSTRAINT voice_sample_group_check;
ALTER TABLE voice_sample VALIDATE CONSTRAINT voice_sample_display_name_check;
ALTER TABLE voice_sample VALIDATE CONSTRAINT voice_sample_description_check;
