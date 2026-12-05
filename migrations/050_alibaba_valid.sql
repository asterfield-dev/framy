-- SPDX-License-Identifier: Apache-2.0
-- Validates the two CHECKs migration 049 widened to 'alibaba' NOT VALID
-- (AGENTS.md, Migrations). VALIDATE CONSTRAINT scans the table under a lock
-- that lets writes through. Every row in either table holds one of the five
-- providers the CHECK names.
ALTER TABLE catalog_offer VALIDATE CONSTRAINT catalog_offer_provider_check;
ALTER TABLE connection VALIDATE CONSTRAINT connection_provider_check;
