-- SPDX-License-Identifier: Apache-2.0
-- SpaceXSI as a fourth provider (#108, docs/design.md, Providers and keys):
-- its hand-written offers in catalog_offer, and a person's key of it in
-- connection.
--
-- not additive: catalog_offer_provider_check and connection_provider_check
-- widen to 'xai', a provider only a release with this migration writes. The
-- released binary reads offers and connections by the provider it asks for,
-- so it passes the new rows by: the catalog sync that writes SpaceXSI's
-- offers runs on production only, and the settings that save its key are a
-- release's. Both CHECKs go in NOT VALID, so adding them scans no row under
-- the table's lock; every row already there is one of the three the old
-- CHECK allowed, and a later migration validates them, as AGENTS.md asks.
ALTER TABLE catalog_offer DROP CONSTRAINT catalog_offer_provider_check;
ALTER TABLE catalog_offer ADD CONSTRAINT catalog_offer_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai')) NOT VALID;

ALTER TABLE connection DROP CONSTRAINT connection_provider_check;
ALTER TABLE connection ADD CONSTRAINT connection_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai')) NOT VALID;
