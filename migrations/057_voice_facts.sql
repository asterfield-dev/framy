-- SPDX-License-Identifier: Apache-2.0
-- What a voice is like, where its maker's library says it (Fish's and
-- ElevenLabs', docs/design.md, Voice samples): its language, gender, age,
-- tones, uses and how much it is used, as samples.Facts in JSON. NULL is a
-- voice nothing is known of, as every row is until the next sync fills it in.
ALTER TABLE voice_sample ADD COLUMN facts jsonb;
