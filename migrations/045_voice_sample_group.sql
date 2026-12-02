-- SPDX-License-Identifier: Apache-2.0
-- Which voices a maker made and which people uploaded (#115, docs/design.md,
-- Voice samples). Fish's library holds its own voices and clones uploaded by
-- people, and the picker and the CLI show them apart: voice_group is
-- 'official' for a voice of the maker's own and 'community' for one a person
-- uploaded. NULL is a sample whose maker has no such split, which the API
-- answers as official. display_name and description are what the maker's list
-- calls the voice, kept as it gives them (cleaned of control characters and
-- cut at 200 and 2000 characters).
--
-- Three new columns, all NULL for the rows there are, which the next sync
-- fills in.
--
-- not additive: the three checks are on columns this migration adds. A
-- release before it names none of them, so every row it writes leaves them
-- NULL, which each check allows. They go in NOT VALID, as the table has
-- rows, so adding them scans no row under the table's lock; 046 validates
-- them.
ALTER TABLE voice_sample ADD COLUMN voice_group text;
ALTER TABLE voice_sample ADD COLUMN display_name text;
ALTER TABLE voice_sample ADD COLUMN description text;

ALTER TABLE voice_sample ADD CONSTRAINT voice_sample_group_check
    CHECK (voice_group IN ('official', 'community')) NOT VALID;
ALTER TABLE voice_sample ADD CONSTRAINT voice_sample_display_name_check
    CHECK (char_length(display_name) <= 200) NOT VALID;
ALTER TABLE voice_sample ADD CONSTRAINT voice_sample_description_check
    CHECK (char_length(description) <= 2000) NOT VALID;
