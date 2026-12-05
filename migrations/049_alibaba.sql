-- SPDX-License-Identifier: Apache-2.0
-- Alibaba Cloud Model Studio Token Plan as a fifth provider
-- (docs/design.md, Providers and keys): its hand-written offers in
-- catalog_offer, a person's key of it in connection, and the Token Plan
-- region the key belongs to (ap-southeast-1, us-east-1, eu-central-1,
-- ap-northeast-1, cn-beijing or cn-shanghai).
--
-- not additive: catalog_offer_provider_check and connection_provider_check
-- widen to 'alibaba', a provider only a release with this migration writes.
-- The released binary reads offers and connections by the provider it asks
-- for, so it passes the new rows by: the catalog sync that writes Alibaba's
-- offers runs on production only, and the settings that save its key are a
-- release's. Both CHECKs go in NOT VALID, so adding them scans no row under
-- the table's lock; every row already there is one of the four the old
-- CHECK allowed, and migration 050 validates them, as AGENTS.md asks.
ALTER TABLE catalog_offer DROP CONSTRAINT catalog_offer_provider_check;
ALTER TABLE catalog_offer ADD CONSTRAINT catalog_offer_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba')) NOT VALID;

ALTER TABLE connection DROP CONSTRAINT connection_provider_check;
ALTER TABLE connection ADD CONSTRAINT connection_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba')) NOT VALID;

-- Regional endpoint of a connection whose provider isolates keys by region
-- (Alibaba Token Plan's token-plan.<region>.maas.aliyuncs.com). NULL for
-- providers with one global API root.
ALTER TABLE connection ADD COLUMN region TEXT;
