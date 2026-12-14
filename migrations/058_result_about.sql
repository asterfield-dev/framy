-- SPDX-License-Identifier: Apache-2.0
-- What a result is where a run gives several unlike ones (jobs.About): a
-- layer of a picture or a track of a recording, with the provider's name and
-- description of it and the place of a layer in the picture, in JSON. NULL is
-- a result like any other, as every row is until then.
ALTER TABLE asset ADD COLUMN about jsonb;
