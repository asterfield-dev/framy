-- SPDX-License-Identifier: Apache-2.0
-- Voice cloning (#114, docs/design.md, Voice): the voices people keep at a
-- provider, and the word a person gave that a voice is theirs, or that they
-- may use it, on every run that speaks with one that is not the model's own.
--
-- voice: a voice made at AI Studio from the person's clip and the recording
-- of Google's consent phrase (provider_voice_id voice_..., on their own
-- Gemini key), or a custom voice of SpaceXSI made in its console and pasted
-- (provider_voice_id of eight letters and digits). Google drops a stored
-- voice a year after it was last used, so expires_at is that day and moves
-- with last_used_at; SpaceXSI keeps one until it is deleted, so expires_at is
-- NULL. consent_* are who confirmed, when, and which wording they confirmed
-- (voices.ConsentVersion). A row is deleted when the person deletes the
-- voice (at the provider first), when its day has passed, and with the
-- account.
--
-- job_voice: the voice of a speech run that is not one of the model's own:
-- reference clips the run takes (job_input), or a stored voice (voice_id).
-- A run that has neither has no row. Deleting a voice is refused while a run
-- that speaks with it is queued or running, and a finished run's voice_id
-- goes NULL with it. The row goes with the job, and with the account.
--
-- Both are new tables the released binary never reads, so this is additive.
CREATE TABLE voice (
  id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id           BIGINT NOT NULL REFERENCES core.person(telegram_user_id),
  provider          TEXT NOT NULL CHECK (provider IN ('gemini', 'xai')),
  provider_voice_id TEXT NOT NULL CHECK (provider_voice_id <> '' AND char_length(provider_voice_id) <= 256),
  name              TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  -- The model the voice was made on, where the provider binds it to one;
  -- Gemini's work on both 3.8 TTS models.
  model             TEXT,
  consent_by        BIGINT NOT NULL,
  consent_at        TIMESTAMPTZ NOT NULL,
  consent_version   TEXT NOT NULL CHECK (consent_version <> ''),
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_used_at      TIMESTAMPTZ,
  expires_at        TIMESTAMPTZ,
  UNIQUE (user_id, provider, provider_voice_id)
);

CREATE INDEX voice_expires ON voice (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE job_voice (
  job_id          BIGINT PRIMARY KEY REFERENCES job(id) ON DELETE CASCADE,
  voice_id        BIGINT REFERENCES voice(id) ON DELETE SET NULL,
  consent_by      BIGINT NOT NULL,
  consent_at      TIMESTAMPTZ NOT NULL,
  consent_version TEXT NOT NULL CHECK (consent_version <> '')
);

CREATE INDEX job_voice_voice ON job_voice (voice_id);
