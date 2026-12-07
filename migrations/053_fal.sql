-- SPDX-License-Identifier: Apache-2.0
-- fal.ai as a seventh provider (OpenRouter, OpenAI, Google, SpaceXSI,
-- Alibaba Token Plan, ElevenLabs, fal.ai; docs/design.md, Providers and
-- keys): its hand-written offers in catalog_offer and a person's key of it
-- in connection. fal.ai keeps no voices of a person, so voice is untouched.
--
-- not additive: catalog_offer_provider_check and connection_provider_check
-- widen to 'fal', a provider only a release with this migration writes. The
-- released binary reads offers and connections by the providers it knows, so
-- it passes the new rows by: the catalog sync that writes fal.ai's offers
-- runs on production only, and the settings route that saves its key belongs
-- to this release. Both CHECKs go in NOT VALID, so adding them scans no row
-- under the table's lock; migration 054 validates them, as AGENTS.md asks.
-- The test bot (dev) and production share this schema, so the file reaches
-- production before the code that writes the new value does, as migration
-- 051 (ElevenLabs) did before it; the old binary only meets rows it can read.
ALTER TABLE catalog_offer DROP CONSTRAINT catalog_offer_provider_check;
ALTER TABLE catalog_offer ADD CONSTRAINT catalog_offer_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba', 'elevenlabs', 'fal')) NOT VALID;

ALTER TABLE connection DROP CONSTRAINT connection_provider_check;
ALTER TABLE connection ADD CONSTRAINT connection_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba', 'elevenlabs', 'fal')) NOT VALID;
