-- SPDX-License-Identifier: Apache-2.0
-- ElevenLabs as a sixth provider, the fifth direct one (OpenRouter, OpenAI,
-- Google, SpaceXSI, Alibaba Token Plan, ElevenLabs; docs/design.md, Providers
-- and keys): its hand-written offers in catalog_offer (speech TTS, dialogue, voice
-- changer, voice isolator, dubbing, and Pro+ Flows image/video), a person's
-- key of it in connection with detected capabilities/plan metadata, and
-- cloned/imported voices of it in voice.
--
-- not additive: catalog_offer_provider_check, connection_provider_check and
-- voice_provider_check widen to 'elevenlabs', a provider only a release with
-- this migration writes. The released binary reads offers, connections and
-- voices by the providers it knows, so it passes the new rows by: the catalog
-- sync that writes ElevenLabs' offers runs on production only, and the
-- settings and voice routes that save its key or voices belong to this
-- release. All three CHECKs go in NOT VALID, so adding them scans no row
-- under the table's lock; migration 052 validates them, as AGENTS.md asks.
-- The test bot (dev) and production share this schema, so the file reaches
-- production before the code that writes the new values does, as migration
-- 049 (Alibaba) did before it; the old binary only meets rows it can read.
ALTER TABLE catalog_offer DROP CONSTRAINT catalog_offer_provider_check;
ALTER TABLE catalog_offer ADD CONSTRAINT catalog_offer_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba', 'elevenlabs')) NOT VALID;

ALTER TABLE connection DROP CONSTRAINT connection_provider_check;
ALTER TABLE connection ADD CONSTRAINT connection_provider_check
  CHECK (provider IN ('openrouter', 'openai', 'gemini', 'xai', 'alibaba', 'elevenlabs')) NOT VALID;

ALTER TABLE voice DROP CONSTRAINT voice_provider_check;
ALTER TABLE voice ADD CONSTRAINT voice_provider_check
  CHECK (provider IN ('gemini', 'xai', 'elevenlabs')) NOT VALID;

-- Capabilities and plan summary detected when the key was checked (for
-- ElevenLabs: tier, whether Pro+ image/video Flows are open on the key and
-- plan, whether IVC is allowed, and credit usage). NULL for providers without
-- per-key capability gating.
ALTER TABLE connection ADD COLUMN capabilities JSONB;
