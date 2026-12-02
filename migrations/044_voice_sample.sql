-- SPDX-License-Identifier: Apache-2.0
-- Voice samples (#115, docs/design.md, Voice samples): one short recording
-- per voice of a voice model, kept in R2 and served by framy, so the picker
-- and the CLI let a person hear a voice before paying for a run.
--
-- A row is one (model, voice). The file is addressed by what it holds: the
-- same bytes under two models (ElevenLabs' voices on its nine models) are one
-- object, and r2_key names it. source_url is where a synced sample came from,
-- empty for one framy made itself (origin 'synthesized'); checksum is the
-- file's SHA-256, and fetched_at is when it was last read or made. A sample
-- belongs to no person and to no stack: production's sync writes it, and the
-- test bot only reads it.
CREATE TABLE voice_sample (
    model        text        NOT NULL,
    voice        text        NOT NULL,
    origin       text        NOT NULL CHECK (origin IN ('synced', 'synthesized')),
    source_url   text        NOT NULL DEFAULT '',
    r2_key       text        NOT NULL,
    content_type text        NOT NULL CHECK (content_type LIKE 'audio/%'),
    size_bytes   bigint      NOT NULL CHECK (size_bytes > 0),
    checksum     text        NOT NULL CHECK (checksum ~ '^[0-9a-f]{64}$'),
    fetched_at   timestamptz NOT NULL,
    PRIMARY KEY (model, voice)
);
