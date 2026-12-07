-- SPDX-License-Identifier: Apache-2.0
-- Validates the two CHECKs migration 053 widened to 'fal' NOT VALID
-- (AGENTS.md, Migrations). VALIDATE CONSTRAINT scans each table under a lock
-- that lets writes through.
ALTER TABLE catalog_offer VALIDATE CONSTRAINT catalog_offer_provider_check;
ALTER TABLE connection VALIDATE CONSTRAINT connection_provider_check;
