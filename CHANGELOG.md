# Changelog

All notable framy changes are documented here.

The `## <tag>` section of this file *is* the GitHub Release body: the release
workflow copies it verbatim and refuses a tag that has no section. Write it
for whoever has to decide whether to upgrade.

See [`docs/versioning.md`](docs/versioning.md) for what the numbers mean and
[`docs/releases.md`](docs/releases.md) for how a release is published.

## Unreleased

## v0.1.0-alpha.42 - 2027-01-01

### Added

- **Sign-in through the Asterfield account**, for whoever runs framy beside
  one: set `ASTERFIELD_ISSUER`, `ASTERFIELD_CLIENT_ID` and
  `ASTERFIELD_CLIENT_SECRET` (or `ASTERFIELD_CLIENT_SECRET_FILE`), and Sign in
  leads to the account in place of Telegram Login. A person stays their
  Telegram number: the same works, keys and settings as before, and nobody is
  signed out. Without `ASTERFIELD_ISSUER` nothing changes, and taking it away
  brings Telegram Login back. The Telegram Login client has to stay in both
  cases.
- **Signing out in the account signs out of framy.** "Sign out everywhere"
  there, or taking a way to sign in off the account, ends every session of the
  person here: on the site, in the Mini App and of every `framy login`, also
  those from before the account. Signing another browser out there ends what
  was signed in from it, a `framy login` too. And Sign out here goes through
  the account, so that the next person at a shared computer is in neither; the
  agents connected from that browser go on. When the account does not answer,
  the page says that it is still open.
- **With the account, whoever is signed in on one Asterfield site is signed in
  here too** when they open framy, without a press. After Sign out here, "Sign
  out everywhere", an end from the list of devices or Disconnect in the account
  it takes a press of Sign in again. `framy login` is still confirmed by a
  press. When the account does not answer, the site opens as for a guest.
- With the account, the site says when the bot may not write to a person yet
  and opens it with one press. The results of the last hour then come to the
  chat.
- With the account, the settings link to it, and a sign-in says so when the
  account's main Telegram is another one than before: works, keys and settings
  belong to a Telegram, and the earlier ones come back with it.

### Changed

- **framy lives at [framy.asterfield.dev](https://framy.asterfield.dev).** The
  old address, framy.ws04.cc, goes on for a while: a page opened there leads to
  the same page at the new one, and the buttons under messages already sent
  open the Mini App as before. You sign in on the site once more. Works, keys
  and settings are where they were.
- **The command line stays signed in.** An installed `framy` works as it is.
  After `framy update` it asks the new address and uses the token saved for the
  old one, for this pair of addresses and no other. A `framy login` begun before
  the update starts again.
- The family menu leads to asterfield.dev and to the new addresses of ranky and
  maply.
- **For whoever runs framy:** a browser that opens a page under another address
  than `SITE_URL` goes on to `SITE_URL`. localhost and a Mini App stay. The
  default of `RANKY_PLACES_URL` is `https://ranky.asterfield.dev/api/places`.
  What our own move takes outside the code, in order and with the way back, is
  in `docs/releases.md`, Moving to asterfield.dev.

### Migrations

- Migration 059 (`059_asterfield.sql`) adds four tables for the account and
  changes no old one.
- Migration 060 (`060_dm_closed.sql`) adds the table `dm_closed`: the people a
  stack's bot may not write to.
- Migration 061 (`061_asterfield_out.sql`) adds two tables with the moments a
  person signed out in the account, and columns that may stay empty to
  `session`, `device_login` and the tables of 059.
- Migration 062 (`062_session_put_out.sql`) adds the table `session_put_out`:
  the hashes of the cookies of browsers a person put out from another one.

## v0.1.0-alpha.41 - 2026-12-23

### Added

- **A link opens framy on a model**: `/?model=<id of the catalog>`, such as
  `/?model=bytedance%2Fseedance-2.6`, for images, videos and voices, signed in
  or not. What was in the composer stays, and nothing runs by a link.
- **The picker sorts models by strength**: "Best", beside By maker and By
  price, puts them by their places on [ranky](https://ranky.ws04.cc), our
  board of AI benchmarks. The places are those for the job at hand: with a
  photo attached, of editing photos or of making videos from them; with a clip,
  of editing videos. Each row shows its place and its price, a family goes by
  its best version, and the models ranky has no place for come after the rest.
- **A model's card says its place on ranky**: "2nd of 24 in Photo editing", its
  best one or two, with a link to the model's page there. On a phone the line
  is in the run settings. framy's server reads the places once an hour
  (`RANKY_PLACES_URL`; set it empty to turn this off), and without them the
  card has no such line and the picker no such order.
- The settings end with a line on whose site framy is, with links to
  Asterfield, ranky and [maply](https://maply.ws04.cc).

### Changed

- The site's motion comes from the family's motion kit,
  [`asterfield-dev/kit`](https://github.com/asterfield-dev/kit), shared with
  ranky, and no longer from a copy of framy's own. The site moves as it did.

### Fixed

- Signing in keeps the voice model and the takes that were in the composer, as
  it kept those of images and videos.

## v0.1.0-alpha.40 - 2026-12-22

### Added

- **Seedance 2.6 Flash from ByteDance**, on fal.ai (its pages and schemas read
  22 December 2026; not on OpenRouter that day): Seedance 2.6 at 720p and
  1080p with sound, 4 to 30 s, from text, a first and a last frame, or up to
  10 pictures, 5 clips and 5 sounds. 5 s cost about $1.02 at 720p and $2.06 at
  1080p. Attach a clip of yours and it edits or continues it.
- **mischief 2 from TBC**, on OpenRouter and fal.ai (both read 22 December
  2026): 5, 10 or 15 s at 768p with sound for $0.02 a second, from text, a
  first frame, or a first and a last one.
- HappyWan Prime, with its Edit and Extend, makes 4K on fal.ai, in HDR too: 5 s
  of 4K cost $2.55, or $2.95 in HDR, and half of that until 14 January 2027.
- **Inworld TTS-2 and TTS-2 Flash**, on OpenRouter since 22 December 2026: 499
  voices, each of which speaks any of 80+ languages, and a speed from 0.5 to
  1.5. TTS-2 also takes words on how to read; it costs $20 for a million
  characters, Flash $15. The voices have no samples to hear yet.
- **Voxtral TTS 3.1 from Mistral**, on OpenRouter since 21 December 2026 at
  the price of 3.0 and with its 66 voices.
- MAI-Voice 2.1 and 2.1 Flash run on a fal.ai key too: $22 and $15 for a
  million characters, in MP3, WAV or Opus.

### Changed

- Seedance 2.5 Flash, 2.0 Fast and 2.0 Mini are among Seedance's older
  versions, under 2.6 Flash, and Muse Video 2 takes the place of 2.5 Flash
  among the suggested video models.
- **Dubbing is ElevenLabs' Dubbing v2.5** now, which dubs sung words too, at
  v2's $2.20 a minute.
- Dubbing offers the languages ElevenLabs lists for it on 22 December 2026:
  Cantonese, Kikuyu, Luganda, Tibetan, Uyghur, Swati, Tsonga and more came,
  with the Spanish of Argentina, Chile and Spain and the Portuguese of Portugal. Bengali, Irish, Khmer, Lao, Maltese, Odia, Pashto,
  Serbian, Sinhala, Somali and seven more are not on the list and left.
- Eleven v4 and v4 Turbo list 127 languages (91 before), as ElevenLabs does
  since 14 December 2026.
- Voxtral 3.0 is among the older versions, under 3.1. Fish S1, which closes on
  31 December, names S3 Pro as its successor.
- HappyWan Extend and Extend Prime take your clip alone: fal.ai no longer
  accepts reference pictures and sounds with it.
- **fal.ai's prices of 22 December 2026**, read that day from its model pages.
  Up: Kling 4.5 costs $0.066 a second at 480p and $0.246 at 1080p (was $0.049
  and $0.197), HeyGen Video 1 $0.035 at 768p and $0.075 at 1080p and 2K (was
  $0.02 and $0.06), and Seedance 2.6 about 3.5% more. Krea 3 and K3 Edit now
  cost what they do on OpenRouter: $0.03 an image at 1K, $0.06 at 2K, $0.02
  more for high effort.
- HeyGen Video 1 on fal.ai has its own rates with references, $0.025 to $0.095
  a second, a clip's seconds beside the ones made; the first two pictures are
  free and each one more is $0.02.
- The estimate takes fal.ai's discounts: 50% off HappyWan and Recast Pro to 14
  January 2027, 25% off FLUX 3.1 Video to 6 January 2027. fal.ai takes 50% off
  FLUX 3.1 Video until 08:00 UTC on 23 December.

## v0.1.0-alpha.39 - 2026-12-18

### Added

- **Seedance 2.6 from ByteDance**, out on 18 December 2026 at OpenRouter and
  fal.ai (both read that day): 4 to 30 s with sound at 720p, 1080p or 4K,
  from text, a first and a last frame, or up to 30 pictures, 10 clips and 10
  sounds as references. 5 s at 720p cost about $1.27 on OpenRouter and $2.46
  on fal.ai. ElevenLabs does not have it yet.
- Attach a clip of yours and Seedance 2.6 edits it (4 to 30 s, keeping its
  length) or continues it with 4 to 30 s more, through fal.ai; the clip's
  seconds are billed beside the new ones, of a long clip only the last 30.2 s.
- **Topaz Bit Depth among the tools**: a clip of yours of up to 60 s becomes
  10-bit H.265, without the banding in its gradients, at the same size and
  length. On fal.ai (its page read 18 December 2026) 10 s at 30 fps cost
  $2.40 up to 1080p and $5.10 at 4K. `--can bit_depth` finds it in the CLI.
- **The files you attach pick the provider on the site.** Nano Banana 3 makes
  an image from a clip at Google and fal.ai, and not at OpenRouter: attach
  one, and the run goes to whichever of the two your key works at, then back
  once you remove it. The same holds for any model that takes a photo, a clip
  or a sound at some of its providers only. With no such key the composer
  names the providers and links to connecting one.

### Changed

- Seedance 2.5, 2.0, 2.0 Fast and 2.0 Mini are older versions now and stay in
  Seedance's row under the older versions. 2.5 Flash stays current beside 2.6
  until 2.6 Flash is out. Seedance 2.6 takes the place of 2.5 among the
  suggested models that edit a video.

### Fixed

- Edit and Extend of a clip run at the provider the composer shows as the
  payer. HappyWan paid at Alibaba went to its edit on fal.ai, and so on the
  person's fal.ai key, while the composer named Alibaba.

- A run of Seedance 2.5 or 2.5 Flash with a reference clip shorter than 4 s is
  estimated with 4 s of it, as BytePlus bills it, not 3 s.

## v0.1.0-alpha.38 - 2026-12-17

### Added

- **Muse Image 2 and Muse Video 2 from Meta**, out on 16 December 2026 at
  OpenRouter and fal.ai (both read 17 December 2026). Muse Image 2 costs
  $0.01 an image on either, makes up to 10 at once and takes up to 10
  pictures to edit or draw from. Muse Image stays among the older versions
  of its row, and runs on fal.ai too, also at $0.01 an image.
- Muse Video 2 makes 4 to 30 s at 720p with its own sound, $0.08 a second.
  On OpenRouter it takes up to 20 pictures, 5 clips of 4 s or more (30 s
  together) and 5 sounds as references, and a reference clip's seconds are
  billed at the same rate. On fal.ai it takes a start frame, or pictures and
  sounds as references. Attach a clip of yours and Muse Video 2 edits it
  (4 to 30 s) or continues it with a new clip, through fal.ai; the clip's
  seconds are billed beside the new ones, of a continued clip only the last
  30 s, which is all fal.ai reads.
- **fal.ai's 50% off Muse Video 2 is in the price** until 1 January 2027:
  a quote shows the discounted figure beside the listed one, and from the
  first instant of 1 January UTC the full price, with nothing to change by
  hand. A hand-written offer of `catalog/` can carry a discount with the
  day it ends (`discount: {share, until}`); one without an end is refused.

## v0.1.0-alpha.37 - 2026-12-16

### Changed

- The site and Mini App ask for fewer prices on startup and draw model
  lists in batches. A new search replaces one still being drawn. Switching
  settings takes effect immediately, and the preview keeps its place.
- Sheets change direction when interrupted. Drag a sheet down by its header
  on a phone to dismiss it. Library results open from their tiles. The
  model picker, prices and result reveal use shorter transitions, with
  reduced motion respected throughout.

### Fixed

- On narrow phones the sign-in label stays readable while the site font
  loads. The Telegram icon returns when there is room.
- Switching library filters keeps the controls in place and the previous
  results visible until the chosen list is ready. Quick changes cancel
  earlier requests and continue the indicator from its current position.
- A late quote from a previous currency or session can no longer replace
  a current price. Closing the model picker releases its rows.

## v0.1.0-alpha.34 - 2026-12-16

### Added

- **PixVerse V7 takes V6 Max's place** (fal.ai's model list and prices
  read 16 December 2026): clips of 3 to 60 s at 480p to 2K, from $0.036 a
  second at 480p to $0.27 at 2K, their sound at no charge. It takes a start
  frame, or up to 30 pictures, 5 clips and 5 sounds as references, which a
  prompt names as @Image1, @Video1 and @Audio1; a reference clip's seconds
  are billed beside the video's. A sound goes only with a picture or a clip
  among the references. V6 Max stays among the older versions.
- **Descript Lip Sync v2.5** makes the lips of the speaker in a clip follow
  a sound of yours, which replaces the clip's own: $0.08 a second of the
  result, as long as the sound. Agents find it as `lip_sync`.
- **LTX 2.5 Layout to Render** renders a 3D layout of up to 12 s, such as a
  clay render, in the look of one image: from $0.15 a second, up to $0.30
  above 1080 px. A switch of LTX 2.5, and `render` for agents.
- **StepAudio 3 TTS** of StepFun, on OpenRouter since 15 December 2026: seven
  voices, English, Chinese and Japanese, a text of up to 1,000 characters,
  $14 a million characters. A Chinese character is counted as three and a
  Japanese one as two and a half, as StepFun bills them. Its voices have
  StepFun's names, their uses, and six of them StepFun's recordings.
- **Marks of StepFun and Descript.**

### Changed

- **Kling 4.0 and 4.0 Flash are older versions of Kling 4.5.** 4K, HDR,
  references and edits of a clip are still there, under the older versions.
- **Fish S3 Pro is paid on OpenRouter too** since 16 December 2026, at
  $15 a million characters, with its free route kept: a voice from words is
  still free, and a voice cloned from a clip is priced. When the day's free
  requests are spent, S2.1 Pro is offered as before.

### Fixed

- **No second Fish S3 Pro, HeyGen Voice Turbo or Recraft Remove
  Background.** Since 15 December 2026 OpenRouter's list of voices also
  names free ids, and OpenRouter lists Recraft's background removal: each
  showed as a model of its own, the free ones with no price. A free id is
  again the free route of its model, and OpenRouter's background removal is
  a second way to Recraft Remove Background.

## v0.1.0-alpha.32 - 2026-12-15

### Fixed

- **Prices are back in the list of models.** v0.1.0-alpha.31 showed "…" in
  place of every price there, and by tools and voices priced per second or
  per minute: the page sent two fields of its own with the question, and the
  server refuses a question with a field it does not know, with up to 200
  prices in it. No run was priced or charged wrongly.

## v0.1.0-alpha.31 - 2026-12-14

### Breaking

- **The agent API and the CLI have no free allowance.** framy pays for no
  run since 10 December 2026, so `pay: free` and `--pay free` are
  refused with `free_gone` (HTTP 422, exit 4, field `pay`, or
  `frames[i].pay` and `items[i].pay` in a batch and a quote), and so is
  `GET models?free=true`; `framy models --free` is a usage error. Gone from the answers: `free_left` and
  `free_limit` in `GET status`, a model's `free` field, and the error
  codes `free_limit`, `free_closed` and `not_free`; `auto` no longer
  tries a free run first. A script that named the allowance gets a code
  that says why, and a past run framy paid still shows its charge as
  `free`. OpenRouter's `:free` routes on the person's own key stay, as
  does `free_daily`.

- **framy puts no model forward to an agent.** `GET models`, `framy models`
  and `framy pick` have no `suggested` field and no suggestions first: the
  list goes by kind, maker and family, and a pick is spread over the prices.
- **`framy models`, `framy pick` and `framy jobs` answer in short**: a line
  for each model or run. `--full` gives what they gave before. `framy
  models` leaves the older versions out and says how many; `--all` shows
  them. The flags of fields in `--help` are named in one list.

### Added

- **An agent sees what a model can do and what it weighs.** Each model says
  what it `does` (28 abilities, from `create` and `edit` to `depth`, `stems`
  and `dub`), the most it gives (`up_to`), what its price is for, a video's
  price per second, and its `weight`: light, medium or heavy by price among
  its kind. `--can` takes an ability, and `--search "lip sync"` looks by
  words.
- **`--max-usd`** on `framy image`, `video`, `speech`, `again` and `vary`
  refuses a command that could cost more (`over_cap`, exit 4) before
  anything is uploaded or charged.
- **`--prompts <file>`** starts up to 20 different runs from one command, a
  prompt or a JSON object a line. A dry run gives one price for all of them,
  and none starts when one would be refused.
- **A result is an input by its name**: `--ref 812-1` is the first result of
  run 812, with nothing uploaded again.
- **Layers and tracks say what they are**: each has a `name` (`background`,
  `red car`, `voice`, `music`), in the run and in its sidecar, and a layer its
  place in the picture (migration `058_result_about.sql`).
- **`framy depth`** reads a rainbow depth map into meters and writes it as a
  grey map and a 16-bit one in millimeters, on the person's machine and free.
- **Nine models of fal.ai that came out by 14 December 2026** (fal.ai's model
  list and prices read that day). Kling 4.5 makes clips at $0.049 a second at
  480p and $0.197 at 1080p, and the row opens on it; Kling 4.0 stays beside it
  for 4K, references and edits of a clip. Nano Banana 3 has three more
  switches, folded under More tools: cut out objects, split into layers, and
  a map of depth, normals or objects. They go through AI Studio too, where Google
  has them as prompts to the model. LTX 2.5 blends a rough
  composite of the person's own, folded away too, from $0.20 a second. Recast Pro puts another person into a clip, $0.12 to $0.48
  a second. Unlimited SVG turns an image into an SVG for up to $3.07. Seed
  Audio 1.5 dubs a clip into another language for $0.90 a minute, and splits
  a recording into tracks for $0.05 a minute of each.
- **Marks of Baidu, Creatify and Kandinsky**, which had a letter or Hugging
  Face's mark in their place.
- **Every result of one run on the stage.** A photo split into layers and a
  recording split into tracks showed only the first; now each has its frame
  and its Download, with Download all under them.
- **`map_kind` and `keep_outfit`** in the agent API, `--map-kind` and
  `--keep-outfit` in the CLI, and `language` for a video that is dubbed.

### Removed

- **The free allowance** (5 images a day and 1 video a week on framy's
  OpenRouter key, with its daily budget and the fuse on the key's limit).
  Every run, on the site, the Mini App, the chats and the agent API, goes
  on a key the person connected, at the provider's price. A signed-out
  visitor still sees the models and their prices, and Create asks to
  sign in; a signed-in person without a key gets Connect in its place,
  and the bot answers with where to connect one. A free draft or button
  left in a chat is answered that framy has no free runs any more. Past
  free runs still show in the library, without a price, and Again runs
  them on the person's key. The `job.free` column stays; there is no
  migration.
- **Operators:** `OPENROUTER_API_KEY` (and `_FILE`),
  `OPENROUTER_WEBHOOK_SECRET` (and `_FILE`) and `FREE_DAILY_BUDGET_USD`
  are no longer read; remove them and their secret files from the stack.
  The metrics `framy_free_refused_total` and `framy_free_closed_total` are
  gone, the operator chat no longer hears of the free tier's fuses, and
  `framy_job_cost_usd_total` has only `payer="key"`. An OpenRouter webhook
  is checked by its path alone, as a person's always was.

### Changed

- **A run takes up to 70 files**, where it took 16: as many as the model
  that takes the most does (HappyWan: 50 photos, 10 clips and 10 sounds; as
  of 14 December 2026). Each model's own limits are the same, and the site
  says on a file why it does not go. The same on the site, in `POST
  /api/jobs`, in a batch and in the agent API. Many files scroll in a place
  of their own, and the limit of uploads is 40 a minute with a burst of 100
  for a person (it was 20 and 20), so all of them go up at one press.
- **A voice's settings stand by what they are about.** A tool that takes no
  words (Dubbing, Voice Changer, an upscaler) has its seed under its file,
  where the prompt has it, and Dubbing its key terms. Voice Changer v2 shows
  the settings of the mode chosen, Speech or Singing, and not the other's.
  Dubbing's source language is a list, with Auto first, in place of a code
  to type. Background sound is a list as Filter and Space are, and Reverb
  stands under Space.
- **Voices in the library are lines, not tiles.** Each is played where it
  stands, one at a time, with its words, its voice and its length; a press
  of several is one line with its count. The player of a voice is one line
  everywhere, on the stage and in the viewer, with the sound drawn as bars
  that fill as it plays.
- **What stands under a result is cells too.** The model with its mark and
  the price are one line as wide as the result, and the buttons under it
  fill the line to both ends, or two lines of equal cells where they do not
  fit. A frame a little narrower than the stage has them end where it ends.
- **A voice on the stage is one line in every state**: flat before the run,
  a wave while it is made, its own bars once it plays, and flat with a
  warning when it failed, in the place of an empty frame with corners.
  Several takes stand one under another, each with its voice where they
  differ.
- **The viewer is made of cells, as the form is**: the model and the price
  on one line, the actions two to a line, then the prompt, the settings by
  name and the files it was made from. A voice has its words under its
  player, and its instructions are written whole.
- **The settings are new.** The connected keys stand first, each with its
  last four characters, its state, what went through it in 30 days and in
  all, and its buttons, with the sum of 30 days over them; the providers
  not connected come under them. The default models, the chat, the language,
  the currency, the devices and the account have a column of their own on a
  wide screen. The currency is a list, as the language is.
- **A voice is found by what it is like.** The sheet of voices has a search
  by name or by sound ("low, warm"), filters by language, gender and use,
  and under each name what its maker says of the voice: gender, age, tone
  and accent, in the page's language. A press plays the voice and marks it
  without closing the sheet, so voices can be compared; Choose takes the one
  marked. Fish's library stands with the most used first. The facts come
  from the makers' documentation (2,200 voices) and, for Fish and
  ElevenLabs, from their libraries; what a maker does not say is left
  empty. `GET /api/voice-samples` answers them in `voices`, and
  `framy voices` lists and searches them
  (`framy voices s3-pro --search "female warm narration"`). Migration 057
  (`057_voice_facts.sql`) adds the column `facts` to `voice_sample`; it
  fills at the first samples sync, minutes after the start. A voice
  without a recording has no dead play button, voices that can be heard and
  voices their maker describes stand first, and AssemblyAI's go by name
  ("Oriol", not `aai-oriol`).
- **The form is two whole blocks**, for an image, a video and a voice
  alike: the words, and the model with its versions, tools and settings as
  cells on one grid. Each setting is a line of the same height with its
  name and value in columns, the whole of a line can be pressed, and it
  lights up to its edges. What to leave out, the seed, the files and a
  video's start, end and references are cells of the words' block. The note
  that repeated what the chosen version is good at is gone, and so is the
  warning about real people under an attached file: the model's card in
  the picker still says it, and so does a run the model refused. Two voices
  stand side by side. The accent of Voice Changer v2 is a list, not a
  slider.
- **The list of models looks as the form does**: cells on one grid, for
  images, videos and voices. The maker stands in a column beside its
  models, what a model takes and gives is a plain line under its name, its
  versions are cells under it, and the one chosen is white. The
  recommended models stand in three columns with their names, facts and
  prices on the same lines, each with what its price is for. A maker's only
  model goes by its own name (S3 Pro, not Fish Audio twice).
- **What else a voice model does is a switch of it**, as an upscale is of a
  video model. Dubbing, changing the voice and removing noise are switches
  of Eleven, and voicing a clip is one of Seed Audio 1.5; they were models
  of their own in the list. Each says what it does and what a minute costs.
- **Seed Audio is priced per minute** ($0.15), which is how it is billed.
  The list said "up to $0.90 for 1,000 characters", the price of its
  longest result. A run with its text still says the most it can cost.
- **Eleven Flash v2.5 and Flash v2 are outdated** by v4 Turbo, and stand
  among the old versions.
- **The format of the file stands by the price**, for a voice and a video
  alike (MP4 or MOV on Seedance 2.5): on a wide screen it is a small list
  beside who is paid, by the Create button, and no longer a row of the
  settings.
- **A voice model is not refused for the photos of another kind.** With
  photos attached in Image, the versions of a voice said they take none.
- **How a voice reads the text stands under the text.** Delivery (tone,
  pace, feeling) is a line of the prompt's own box, always open, on the
  phone too, where it was behind the settings. The voice chosen shows its
  whole name, with what it is like on a line of its own, as slim as every
  other setting. A second voice is added by a plus at the end of the first
  one's line and taken away by a cross, with no row for it before. A voice is heard
  in the sheet of voices, not in the form. Text normalization
  (ElevenLabs) is a button at the foot of the text, beside the seed, and
  its choices roll out of it.
- **The second voice of Fish's models is used.** Where the voice is free
  text (Fish S2 Pro, S2.1 Pro, S3 Pro, Drama 3) the site forgot the second
  voice a person chose, so a dialogue could not be made there.
- **A voice of one maker is not sent to another.** A voice of Fish's
  library stayed chosen after a change to an ElevenLabs model, which has
  no such voice, and went with the run. It is kept for Fish's models.
- **Seed Audio 1.5 Video Dubbing shows its price per minute of video**
  before a clip is attached, where it read $0.
- **695 more voices can be heard.** The recordings ByteDance publishes now
  cover the 515 short names of Seed-TTS 3.0's voices ("rory_en") and all
  180 voices of Seed Audio 1.5, whose recordings are of the same speakers
  under Seed-TTS 2.0. They come at the first samples sync.
- **A setting that waits for another stays in sight.** In the image, video
  and voice composer a setting or a value that cannot go with what else is
  chosen is no longer hidden: it shows turned off, not to be pressed, with
  what it goes with ("Not in a GIF", "Reverb only when Space
  is set", "Fast mode only with fal.ai"). LTX 2.5 Fast's lengths past 10 s
  at 2K or 4K, and the lengths references, frames or a clip take away
  (Veo 3.1, Omni 1.2, Grok Imagine Video), stay on their list or slider,
  dashed, with a line saying why. Ideogram 4.6's ratio and background in a
  precise edit and a second voice beside your own voice show the same way.
- **FLUX 3.1 is the only current FLUX for images.** FLUX 3 Klein and
  FLUX.2 Max, Pro and Flex join FLUX 3 and FLUX.2 Klein 4B among the older
  versions, still there to choose. For more than five photos framy suggests
  FLUX 3.1 first, in place of FLUX 3 Klein.
- **Seedream 5.5 is the only current Seedream.** 5.0 Pro, 5.0 Flash and
  5.0 Lite join 4.5 among the older versions, still there to choose: 5.0
  Lite is the one that makes 4K.
- **The system instruction stands under the prompt** (Nano Banana 3, its SVG
  and 2.1 on fal.ai), a line of its own as a voice's delivery is, and no
  longer among the sliders.
- **Seedream 5.5 through OpenRouter is priced by its size again.**
  OpenRouter added a price for pictures over 2K on 14 December 2026, and
  framy showed every size as "up to $0.079": 1K and 1.5K are $0.02, 2K
  $0.035.
- **Qwen Image 3 and 3 Pro are the row's current models.** 2.1 Pro, 2.1
  Turbo and Wan 2.7 Image, which had a row of its own, join its older
  versions.
- **The settings of a GIF are simpler.** The frames are a row of cells to
  press or drag, which plays the loop; any shape can be chosen, and the
  resolutions are that shape's, with one too large for so many frames saying
  how many it takes. The background, which a GIF has none of, is gone from
  its form.
- **Creatify Aurora 1.0 is outdated** by 2.0, at the same price.
- **A clip for Nano Banana through fal.ai is at most 15 MB**, as fal.ai takes
  it, and a larger one is refused before the run rather than by fal.ai.
- **Krea 2 stands in Krea 3's row**, outdated by it, instead of a row of its
  own: Large, Medium and Medium Turbo are among its older versions.
- **Names under a slider no longer run into each other**: a name of two words
  goes in two lines, and only one that has no room even so is a dot until it
  is chosen. Four providers no longer push into Create, and the
  model's card fits a phone of 320 px.
- **RMBG 3.0 and Seedream's Split into layers ask for the photo first**, and
  say that the words are optional: what to keep or remove, what to put on
  layers.
- **FLUX Video is one row in the picker**: FLUX 3.1 Video, which it opens
  on, with BFL's Video Edit and Video Upscale as tools of the row. FLUX 3
  Video and 3 Max Video are shown as outdated by 3.1 (cheaper at 720p and
  1080p, and takes clips and sounds as references). In alpha.30 they stood
  as four unrelated rows.
- **One model, one place in the picker.** Kling 4.0 Video Edit and 4.0
  Flash Video Edit are no longer models of their own: a clip attached to
  Kling 4.0 or 4.0 Flash to edit runs the maker's edit endpoint, at its
  price and with its settings, while a clip among the references stays a
  reference (`edit_of` in the overlay).
- **Edit or extend a clip.** A model that does both asks what to do with
  the clip attached to work on, Edit by default: HappyWan (its Edit and
  Extend on fal.ai) and Gemini Omni on OpenRouter (its own task). Hailuo
  H3 Max goes on from
  a clip through H3 Max Extend. Those endpoints are no longer models of
  their own in the picker (`extend_of` in the overlay).
- **Grok Imagine Video Edit and Extend are tools of the Grok row**: 1.5
  neither edits nor extends, so the two are pills of their own. Grok
  Imagine Video 1.0 is shown as outdated by 1.5.
- **Sound is a switch** in a video's settings, as Fast is, instead of two
  buttons.
- **A transparent background is a switch** in a picture's settings,
  instead of Auto, Opaque and Transparent: off leaves the background to the
  model.
- **Veo 3.1, Fast and Lite stand in the Gemini Omni row**, outdated by
  Gemini Omni 1.2 Flash, instead of a Veo row of their own.
- **HappyHorse 1.1 and 1.0 stand in the HappyWan row**, outdated by
  HappyWan, instead of a row of their own.
- **A maker's tools are inside its model**, not rows of the picker beside
  it. A tool of one very model is a switch in that model's card: Nano
  Banana 3's Upscale and Layered SVG, Seedream 5.5's Split into layers,
  Hailuo H3 Max's Camera move and Relight (`family.of` in the overlay). Krea
  3 edits an attached photo by itself, through K3 Edit. A tool whose
  version its maker does not name is a switch of the whole row, with no
  version chosen while it is on: LTX 2.5's Edit, Reframe and
  Upscale, FLUX Video's Upscale, Grok Imagine Video's tools, Kandinsky Video SR
  (`family.tool`). The model's row says that it works on a clip, and a
  search by the tool's name finds it.
  Only a newer tool of the same name outdates a tool.
- **Tools of no model stand at the end of the picker**, under "Clip tools"
  and "Photo tools", and say what they do instead of "Needs a clip": Topaz,
  VEED Reframe, Runway's Aleph 2.0, Bria Upscale Exact, RMBG, Recraft Remove
  Background and Vectorize Pro, and Kandinsky Image SR (`tool` in the
  overlay).
- **FLUX Video Edit is among FLUX Video's older versions**, outdated by
  3.1, which edits a clip better. A clip attached to a model that takes none
  moves to FLUX 3.1 Video, and no longer to FLUX Video Edit. `/edit` in
  Telegram still runs on it.
- **Upscale and Topaz's frame rate are sliders of steps.** Upscale goes by
  ×1, ×1.5, ×2, ×3 and ×4 with the price under each: fal.ai bills Topaz by
  the size of the result, so ×3 and ×4 of a 720p clip cost what ×2 does. The
  frame rate starts at "Original", the clip's own, where it said "The model's
  own", and goes to 60. Gaia 2 and Proteus Natural, which only double, are
  offered with ×2 only (`needs` in `catalog/fal.yaml`, which can now name a
  range), where a run with another factor was refused after Create.
- **The switches of the settings go last**, under the lists, the sliders
  and the fields to type in.
- **Fish's voices go by name alone**, without the code of 32 digits beside
  it. The search still finds a voice by its code.
- **Qwen3 TTS 1.7B is among Qwen-Audio TTS's older versions**, outdated by
  3.1 Flash, in place of a row of its own.
- **Fish S2.1 Pro is among the older versions**, outdated by S3 Pro. It is
  still offered in S3 Pro's place once the day's free requests are spent.
- **A discount stands by the price it is of**, not by the provider's mark, and
  the button is as tall as the price and the providers' marks under it, on a
  phone too.
- **Who pays is beside the button**: the providers stand as marks under the
  price, the chosen one by name, in place of a row of its own among the
  settings. The price of another and whether it has a key are in its hint.
- **Recraft's card is one row of versions**, Pro, V4.1 and Flash, with SVG,
  Utility and Style from photos (V4 Styles) as switches under it, in place
  of the rows Line, Tier and Format. A switch stays on from one version to
  another, and one a version does not have says which do. A style can be
  drawn as SVG, with both on.
- **A GIF is a switch in GPT Image's card**, with its price, in place of
  the Format row of Image and GIF. With a photo attached it offers to
  animate it, and paid through OpenRouter it says who makes GIFs.
- **What a model can do is shown in badges** in the model list, an icon or
  a word each: what it takes (a photo, a clip, a sound) and what it gives
  (`8K`, `30 s`, `SVG`, a transparent background), with the words under
  the mouse. The composer's card has the same badges on one line under
  the model's name; the card beside the list says it in words, under
  "Takes" and "Gives", in place of a table of ten lines.
  All of it is of the provider in "Pay with": it was the most that any of
  the model's providers does, so Nano Banana 3 said 8K on OpenRouter too,
  which gives 4K. The list opens faster: rows out of sight are laid out
  when they are scrolled to.
- **Several shots says what it does** (PixVerse V6 Max: the clip cuts
  between camera angles). Its art style and FIBO 2.0's are labelled
  "Style", and one not chosen reads "No style" in place of "The model's own".
- **Ideogram Vector 1 is a row of its own**, as it is a model of its own
  with its own version, not the vector form of Ideogram 4.6.
- **Start or References**: a video's two empty slots have "or" between
  them, so they no longer read as a start and an end.
- **Kling O3 4K is shown as outdated**, by 4.0, which makes 4K too and
  clips up to 30 s against 15.
- **Seedance 2.0, 2.0 Fast and 2.0 Mini are shown as outdated**, by 2.5
  (which makes 4K too through fal.ai and ElevenLabs) and by 2.5 Flash.
- **Video suggestions**: FLUX 3.1 Video first in place of HeyGen Video 1,
  Seedance 2.5 Flash second in place of 2.0 Mini, and HappyWan third in place of Wan 3.0 (the same list price, more
  references, up to 45 s).

- **The seed and what to leave out stand in the prompt's box**, at its
  foot, not among the settings: each is a button until it is wanted. What
  to leave out opens a second line under the words, and the seed's button
  turns into its field, white once set. Only a model that takes one has its
  button; what was typed stays for the next model that does. On a phone the seed is an icon, in the prompt's corner where it
  is alone. A tool with no prompt keeps its seed in the settings. The text
  that explained what a seed is for is gone.

### Fixed

- **The CLI saves an SVG as `.svg`**, where it wrote `.bin`.
- **Voices no longer show as broken pictures in the library**: a press of
  several voices (S3 Pro most of all, made by an agent) asked for its sounds
  as pictures, in its tile and under the viewer. A voice known by a long id
  says its name once the list of voices is read, not the id.
- **A result shows through the dots from the start.** The whole picture
  flashed for a moment before they began, and the cells under a new run
  covered the foot of its frame while it took its place.
- **The filters of the library keep their words whole**: "Images" in a long
  language ran out of its button.
- **A tool that works on a clip has a price before one is attached**: an
  edit, an upscale or a reframe that keeps the clip's length (FLUX Video
  Edit and Upscale, Grok Imagine Video Edit, Aleph 2.0, Topaz, LTX 2.5's
  tools and others) shows its price per second ("$0.03/s"), worked out on ten seconds
  of 720p, instead of "$?". With a clip attached, the price is of that clip.
  The same for a photo that speaks to a recording (OmniHuman v2, Creatify
  Aurora), per second of the sound.
- **Videos made only from a clip or a sound of yours** (OmniHuman v2, LTX
  2.5's tools, Topaz and others) come after the models that start from
  words, in a maker's rows and in the order of prices: OmniHuman stood over
  Seedance.
- **A tool that works on a clip asks for a clip**: Kandinsky Video SR,
  Topaz, VEED Reframe and LTX 2.5's Reframe and Upscale asked for "a photo
  and a sound, and the photo speaks it". One that works on a photo (Topaz,
  Recraft, Nano Banana 3 Upscale) asks for a photo, where it asked for a
  sound.
- **An upscale of three factors or more is a slider**, as a resolution is,
  and a length that is always the same (Kandinsky 6.0 Pro's 5 s, Hailuo
  2.3's 6 s) is on the model's card only, not a setting with nothing to set.
- **Prices are written in the page's language** for a person not signed in
  who chose another one than their browser's: an English page of a Russian
  browser read "0,25 $".
- **Kling 4.0's HDR** is in sight at 720p, off and not to be pressed,
  saying it goes with 1080p and 4K, instead of appearing only once one of
  them is chosen.
- **A tool that keeps the clip's length** says the longest clip it takes
  ("Clip up to 20 s") instead of "As long as the clip", which read as any
  length.
- **Sand AI and VEED** have their marks in the model picker instead of
  letters (Magi 2 and VEED Reframe).

### Security

- **Go 1.27.5 and go-jose 4.1.6.** As of 11 December 2026 govulncheck
  reports, for Go 1.27.4, three fixes in `net/http` and its HTTP/2
  (GO-2026-7049, GO-2026-7051, GO-2026-7052) and one in `encoding/json`
  (GO-2026-7038), and three in go-jose 4.1.4 (GO-2026-6810, GO-2026-6812,
  GO-2026-6813), which sign-in reaches through go-oidc. The service and
  its image are built with Go 1.27.5.

## v0.1.0-alpha.30 - 2026-12-10

### Added

- **FLUX 3.1 Video** (`black-forest-labs/flux-3-1-video`, on OpenRouter
  since 9 December 2026): text or a first frame, 5 to 20 s, 720p to 4K, with
  sound. Its `quality` (low or high) is framy's Effort and picks the rate.
  OpenRouter's video models now pass `supported_qualities` on as a `quality`
  setting.
- **ElevenLabs Voice Changer v2** (`elevenlabs/voice-changer-v2`,
  `elevenlabs:eleven_voice_changer_v2`), ElevenLabs' newest voice changer,
  which also turns a sung recording into another voice. It has ElevenLabs'
  six controls with their defaults: `voice_mode` (`speech` or `singing`),
  `pitch` (-24 to 24 semitones, singing only), `accent` and
  `accent_strength`, `melody_strength` and `cadence_strength` (speech only).
  Billed as v1, $0.002 a second of the clip (ElevenLabs' voice changer page,
  10 December 2026).
- **Nano Banana 3 on fal.ai** (`fal:google/nano-banana-3`, a second route of
  `google/gemini-nano-banana-3`): text-to-image and edit up to 8K, 14
  references, a video as context, Google Search and Image Search, transparent
  background (PNG only), at fal.ai's token rates ($1.764 per million input
  tokens, $8.823 text and thinking output, $35.294 image output; model page,
  10 December 2026).
- **Nano Banana 3 Upscale and SVG on fal.ai**
  (`fal:google/nano-banana-3/upsample` for
  `google/gemini-nano-banana-3-upscale`, 2K, 4K or 8K;
  `fal:google/nano-banana-3/svg-layering` for `google/gemini-nano-banana-3-svg`,
  1K or 2K, keeping the SVG and leaving out fal.ai's PNG preview), at the same
  rates.
- **Seedream 5.0 Pro on fal.ai** (`fal:bytedance/seedream/v5/pro/us`, fal.ai's
  US endpoints, for `bytedance-seed/seedream-5-0-pro`): $0.0675 a picture up to
  1536x1536 and $0.135 up to 2048x2048, plus $0.0045 per picture for each
  reference after the first (model page, 10 December 2026). The size is
  always sent, rounded down so a picture never crosses into the dearer tier.
- **MiniMax H3 Image and H3 Image Highspeed on fal.ai**
  (`fal:minimax/h3-image`, `fal:minimax/h3-image/highspeed`): 1K to 4K, 16
  references, up to 10 pictures a run, billed on MiniMax's tokens ($2.30 per
  million input text tokens, $1.50 input image, $3.80 output image; Highspeed
  $2.30, $3.00 and $7.60; model pages, 10 December 2026).
- **Recraft Remove Background** (`recraft/recraft-remove-background`, fal.ai
  `recraft/remove-background`, out on 9 December 2026): one picture to a
  transparent PNG or lossless WebP, $0.01 a picture.
- **New fal.ai videos** (read from fal.ai's schemas and model pages on 10
  December 2026): Magi 2 by Sand AI (`sand-ai/magi-2`: text, start and end
  frames, or up to 10 pictures, 5 clips and 5 sounds; 1080p, 4 to 30 s,
  $0.10/s); FLUX 3.1 Video (`black-forest-labs/flux-3-1-video` through
  `fal:blackforestlabs/flux-3.1/video`: quality low goes to BFL's fast
  endpoints, 720p to 4K, 5 to 20 s, up to 8 references, $0.10 to $0.44/s as
  on OpenRouter); and VEED Reframe (`veed/veed-reframe`: a video with speech
  turned 9:16, $0.50/min).
- **`price.free_clips`** in the overlay: a model whose reference clips are
  not billed beside the seconds it makes (FLUX 3.1 Video, Magi 2) is no
  longer estimated as if they were.

### Changed

- **Only Nano Banana 3 is current in its family.** A family can be marked
  `newest_only` in the overlay, and Nano Banana is: Nano Banana Pro and 2
  Lite now show as outdated by 3, which costs the same as 2 Lite and a
  quarter of Pro per image ($30 a million output tokens against $120) and
  ranks above both. Pro is no longer featured. Both stay available.
- **ElevenLabs Voice Changer v1 is deprecated**: `elevenlabs/voice-changer`
  and `elevenlabs/voice-changer-en` are now named Voice Changer v1 and
  Voice Changer v1 English, with Voice Changer v2 as their successor and no
  shutdown day (ElevenLabs keeps them working until it announces one). framy
  keeps sending their `model_id`, since a request without one now runs v2.
- **Eleven v4 and v4 Turbo take 100,000 characters** per request at
  ElevenLabs since 23 November 2026 (up from 10,000); the overlay says so. A
  voice run still reads at most 10,000 characters on every model.

## v0.1.0-alpha.29 - 2026-12-08

### Added

- **Nano Banana 3** (`google/gemini-nano-banana-3`, released 8 December 2026)
  on OpenRouter and directly on the Gemini API (1K, 2K, 4K and 8K on Gemini,
  14 references, video input, `thinking_level`, Google Search and Image Search
  grounding, same token rates as 2.1; 8K is 11,340 tokens / $0.3402).
  Replaces Nano Banana 2.1 in `recommend.image` and `recommend.many_photos`,
  drops `featured` from 2.1, and becomes the replacement named on deprecated
  `google/gemini-3.1-flash-image`.
- **Transparent background on Nano Banana 3** (direct Gemini API):
  `response_format.background` (`auto`, `opaque`, `transparent`), rejecting
  transparent JPEG before calling Google.
- **Nano Banana 3 Upscale** (`google/gemini-nano-banana-3-upscale`, direct
  Gemini API): dedicated upscale offer (`image_config.task: "upscale"`) for
  one image at 2K, 4K or 8K with no prompt and no aspect ratio.
- **Nano Banana 3 SVG** (`google/gemini-nano-banana-3-svg`, direct Gemini
  API): layered SVG offer (`image_config.task: "svg_layering"`) for 1K and 2K;
  the adapter keeps the SVG and discards the flat PNG preview.
- **OpenRouter Speech dialogues**: models whose text input declares
  `turns: optional` (Gemini TTS and Fish except S1) expose `second_voice` and
  send structured multi-turn `input` arrays to `/api/v1/audio/speech`.
- **OpenRouter Videos `supported_tasks`, `required_input_modalities`,
  `progress` and `status_detail`**: catalog sync parses video tasks and
  required inputs, the adapter validates and sends `task` (`generate`, `edit`,
  `extend`), and polls record `stage` and `progress` on `job` (additive
  migration `056_job_progress.sql`) so SSE and `GET /api/jobs/{id}` report
  live video progress.
- **Exposed OpenRouter passthrough parameters** mapped onto existing fields:
  `web_grounding` (`search` on MAI-Image-2.6 and 2.6 Flash), `regional_edit`
  (`edit_precision` on Krea K3 Edit), `output_format` (`format` on Seedance
  2.5 and 2.5 Flash) and `random_seed` (`seed` on Recraft V4 Styles).
- **New fal.ai offers**: `alibaba/qwen-audio-3.1-tts/plus` and `/flash` as
  second offers on Qwen-Audio 3.1 TTS Plus and Flash, `krea/v3/edit` as a
  second offer on `krea/k3-edit`, `krea/krea-3` (`krea/v3/text-to-image`), and
  `bytedance-seed/seed-audio-1-5-video-dubbing`
  (`fal:bytedance/seed-audio-1.5/video-dubbing`, $0.60/min video).

### Changed

- **8K media and copy limits**: `media.DefaultMaxPixels` raised from 64 to
  80 MP (covering 8192x8192), `gemini.DefaultMaxResponse` from 128 to
  256 MiB (with `DefaultMaxFetch` 192 MiB shrinking oversized 8K PNG inputs),
  and `imageKeep` R2 copy cap from 2 to 5 minutes.
- **Image call timeout raised from 180 s to 300 s** (following Google's
  guidance for Nano Banana 3 at 4K/8K with `high` thinking and upscale), with
  `JOBS_STOP_GRACE` default raised from `3m30s` to `5m30s` and container
  `stop_grace_period` from `4m` to `6m`.
- **Gemini Omni frame inputs** no longer prepend deprecated `<FIRST_FRAME>` /
  `<LAST_FRAME>` prompt tags; frames go in order and a lone first frame sets
  `video_config.task: "image_to_video"`.
- **MAI-Image-2.6 and 2.6 Flash** carry Microsoft's `2027-05-01` shutdown
  date and `2.7` successors in the overlay.

### Fixed

- **OpenRouter speech `separate_tracks`** (on Seed Audio 1.5) is ignored
  instead of surfacing as a free-text setting in the catalog.

## v0.1.0-alpha.28 - 2026-12-08

### Added

- **AssemblyAI TTS 1.1** (`assemblyai/assemblyai-tts-1-1`, on OpenRouter
  since 7 December 2026): 24 of its 25 languages, any voice speaking any of
  them, at TTS 1's $15 a million characters and 5,000 characters a run.
  TTS 1 and 1.1 are now one AssemblyAI TTS family, so TTS 1 shows as the
  older generation instead of a second unrelated row. Norwegian waits for a
  run: AssemblyAI writes it `no`, framy would send `nb`.
- **Runway Gen-4.5** is described in the overlay (720p, 2 to 10 s, a first
  frame, $0.12 a second), so the sync no longer warns about it.

### Breaking

- **HappyWan Edit and Extend take OpenRouter's spelling**:
  `alibaba/happywan-edit`, `alibaba/happywan-edit-prime`,
  `alibaba/happywan-extend` and `alibaba/happywan-extend-prime` replace the
  `alibaba/happy-wan-*` ids, as `alibaba/happywan` did in alpha.27, so they
  join OpenRouter's models if it carries them. Migration 055 moves the runs
  made under the old ids (two runs of `alibaba/happy-wan` on production),
  which had lost their "again" button in the library. A script or agent
  that names an old id gets an unknown model.

### Fixed

- **Seven `:batch` ids of OpenRouter** (GPT Image 2.5 and 2.6, Nano Banana
  2.1, Nano Banana 2 Lite, Grok Imagine Image 2.0) are hidden by one
  pattern; the sync warned about each of them every hour.
- **Qwen-Audio 3.1 TTS Next** (`qwen/qwen-audio-3.1-tts-next`, on OpenRouter
  since 7 December 2026) is hidden until Alibaba or a run says how many
  tokens a second of its audio takes: OpenRouter bills it in tokens, and
  without that count the site showed it with no price before the run.

## v0.1.0-alpha.27 - 2026-12-08

### Changed

- **HappyWan deduplicated onto OpenRouter's canonical IDs** (`alibaba/happywan`
  and `alibaba/happywan-prime`, replacing `alibaba/happy-wan` and
  `alibaba/happy-wan-prime`): OpenRouter, fal.ai and Alibaba Token Plan now
  merge into one `HappyWan` card instead of showing duplicate cards.
- **OpenRouter `input_video_seconds_*` SKU pricing:** the video price estimator
  now parses `input_video_seconds_<res>` SKUs (used by OpenRouter's
  `alibaba/happywan` and `alibaba/happywan-prime`) as a separate input-video
  rate without double-counting reference clip seconds or logging unknown SKU
  warnings.
- **Kandinsky brand mark:** gave `kandinsky/image-sr-2`,
  `kandinsky/kandinsky-6-pro` and `kandinsky/video-sr-2` the Hugging Face mark
  (`mark: huggingface`), matching other open-weight models whose maker has no
  separate mark.

### Removed

- **Provider-side prompt enhancement settings** (`enhance_prompt` /
  `--enhance-prompt` and `prompt_expansion` / `--prompt-expansion`) across
  fal.ai, ElevenLabs Flows, the site, the agent API and the CLI, ahead of
  framy's own built-in prompt enhancement.
- **`return_last_frame` (`--return-last-frame`)** on fal.ai's Seedance 2.5
  offers: framy already extracts the final frame locally for any video run.

## v0.1.0-alpha.25 - 2026-12-08

### Added

- **14 more fal.ai endpoints across 6 new offers and 5 upgraded models**
  (as of 8 December 2026: 71 fal.ai offers on 129 endpoints):
  - **New offers on existing models:** `fal:microsoft/mai-image-2.7`
    (text-to-image + edit), `fal:fal-ai/recraft/v4.1`,
    `fal:fal-ai/recraft/v4.1/pro`, `fal:fal-ai/recraft/v4.1/vector`,
    `fal:fal-ai/recraft/v4.1/pro/vector`, and `fal:elevenlabs/tts/eleven-v4`
    (5,000-char limit).
  - **Upgraded video offers:** `kling/v4/reference-to-video` on `fal:kling/v4`
    (up to 10 reference images + 5 reference videos), `first-last-frame-to-video`
    on `fal-ai/veo3.1`, `veo3.1/fast` and `veo3.1/lite`, `reference-to-video`
    on `fal-ai/veo3.1` and `veo3.1/fast` (up to 3 reference images, 8 s), and
    `heygen/heygen-video/reference-to-video` on `fal:heygen/heygen-video` (up
    to 9 images, 3 videos, 3 audio clips).

### Breaking

- **Removed four fal.ai settings** that had no real effect or broke pricing:
  `--draft`, `--enable-text-recognition`, `--watermark` and `--shot-type`
  (Seedream 5.5 and Seedream Layerize now always send `watermark: false`).
- **Merged `black-forest-labs/flux-3-1-image-fast` into
  `black-forest-labs/flux-3-1-image`** via `--effort low|high` (default `low`),
  matching OpenRouter's `quality` parameter.
- **Split LTX 2.5 Fast and Hailuo H3 Max Turbo out of `fast_of`** into
  first-class family variants (`ltx`, `hailuo`), because their capabilities and
  resolutions differ from Pro / H3 Max.

### Fixed

- **Offer sort order preserved from PostgreSQL.** `Store.Catalog` now sorts
  each model's offers by provider rank (`catalog.SortOffers`) instead of
  alphabetically by offer id, so direct APIs and OpenRouter come before fal.ai
  and ElevenLabs again.
- **Accurate pricing across all 34 audited makers:**
  - Updated 22 fal.ai offer prices from live `fal.ai/models/...` pricing pages
    (7 December 2026).
  - Fixed boolean variant matching (`price.toString` for `bool`), so Kling 4.0
    HDR and Video Edit HDR bill at HDR rates instead of SDR.
  - Fixed Kling 4.0 Video Edit and Flash Video Edit (removed `duration` /
    `aspect_ratio` that silently truncated clips to 5 s, and combined input +
    output SKUs).
  - Fixed HappyWan Edit / Extend resolution-tiered `input_video` pricing on
    fal.ai.
  - Fixed ElevenLabs GPT Image 2K / 4K token pricing (`openAISize` reads
    `resolution` when `size` is absent).
  - Added exact formulas for Kandinsky Video SR 2.0 (megapixel-frames),
    Kandinsky Image SR 2.0 (output MiB-megapixels), Kandinsky 6.0 Pro
    (inference steps scaling), Topaz Upscale Video (stepped output height,
    FPS/30 and $0.10 rounding), Topaz Upscale Image and Bria Upscale Exact
    (24 MP tiers), Bria FIBO 2.0 edit ($0.04), Ideogram 4.6 edit (`high` $0.22
    and explicit quality variants), Ideogram Vector (`image-to-vector` $0.10
    and high-with-refs $0.32), Seedream 5.5 fal `input_image` per output `n`,
    MAI-Image 2.7 Flash 2K tokens (4,096), Seedance 2.5 Flash video-input SKU,
    and MiniMax Hailuo H3 Max Turbo reference rate with audio clips.
- **Provider request, voice and routing fixes:**
  - OpenRouter pinned `upstreams` now always send `provider.only` (`Route.Pinned`),
    preventing fallback to costlier upstreams on Kokoro and Orpheus.
  - OpenRouter `FreeVariant` now checks `supported_voices`, so HeyGen Voice 1
    Turbo voices outside the 10-voice free set route to the paid model.
  - Alibaba `SpeechSynthesizer` now puts `voice`, `format`, `rate` and
    `instruction` inside `input` as DashScope's HTTP API requires; HappyHorse
    1.1 supports `first_frame` only and `aspect_ratio` on t2v/r2v (omitted on
    i2v); HappyWan takes up to 50 image references.
  - fal.ai deduplicates output file URLs (fixing 2x duplicate files on FIBO 2.0
    and Seedream Layerize), adds `.svg` extension fallback, enforces integer
    `duration`, checks `Param.Needs` in `listed()`, checks per-offer
    `text_limit` (5,000 chars on HeyGen Voice and Eleven v4 Turbo), accepts
    lowercase HeyGen voice ids while preserving legacy Title Case retries,
    omits Ideogram `background: auto`, enforces Topaz `proteus_natural`/`gaia_2`
    2x upscale, and removes `video` modality from `fal:google/gemini-omni-flash/v1.2`.
  - ElevenLabs maps Norwegian `nb` to `no` on TTS and Dubbing, removes
    unsupported `second_voice` dialogue from `eleven_v4_turbo`, and caps Aurora
    2.0 audio at 59.6 s (14.375 s at 2K).
  - Catalog limits and exclusions: Deepgram Aura-2 `max_chars: 2000`, Runway
    Aleph 2 `max_mib: 30` and optional `aspect_ratio`, LTX 2.5 Reframe
    opposite-orientation default, LTX 2.5 Shot Edit `max_seconds: 8` and 1
    keyframe image, LTX 2.5 Upscale `max_seconds: 60` and frame-count guard,
    Grok Imagine Image 2.0 `exclude: {quality: [auto]}` and removal of
    unverified `1.5K` on fal, Sourceful Riverflow 2.5 Fast `exclude: {output_format: [jpeg]}`,
    Seed Audio 1.5 `exclude: {voice: [Zendaya]}`, Gemini Omni 1.2 Flash
    `exclude: {generate_audio: [false]}`, and OpenRouter speech ignores
    `stream_format` and `timestamp_granularities`.
- **Site, API and Telegram chat fixes:**
  - Site `defOf` now respects `default: true` on booleans, steps `duration`
    sliders by 1 s, picks nearest allowed value on `Param.Needs` conflicts,
    defaults voices to the page language, hides single-value resolutions and
    broken PCM toggles on speech offers, hides Change/Animate on SVG results
    (API also rejects SVG inputs), hides mode-irrelevant controls on Kling
    Flash, FIBO 2.0 and Ideogram 4.6, filters `axesControl` by compatible
    variants, and renders fixed `5 s` instead of `5–5 s` when `picks_length`
    min equals max.
  - Telegram `/img` excludes textless image utilities (Vectorize Pro,
    upscalers), and multi-photo video runs send all photos as references when
    they exceed the model's frame slots.

## v0.1.0-alpha.24 - 2026-12-07

### Added

- **fal.ai as a seventh provider (`fal`).** Paste a fal.ai key (`fal_…:…`, or
  the older `<UUID>:…`) in the settings; framy checks it with a free call that
  needs no balance, and a message in a DM shaped like one is deleted like any
  other key. As of 7 December 2026, `catalog/fal.yaml` lists 66 offers on 115
  of fal.ai's endpoints, read from each endpoint's schema and fal.ai's pricing
  API: 38 models framy did not carry before (among them Kling 4.0, Hailuo H3
  Max, LTX 2.5, FLUX 3 Max Video, Ideogram, Recraft, Bria, Topaz and Vidu) and
  28 offers of models it already had, where fal.ai becomes one more source on
  the card. One offer is one model: framy picks fal.ai's endpoint (text to
  video, image to video, reference, edit) from the run's inputs.
  - **Runs and cost.** Every run goes through fal.ai's queue. Its webhook is
    signed with Ed25519 and only brings the next poll forward, so a fast
    picture does not wait for the 30 s poll. The cost after a run is fal.ai's
    own count of billable units at the endpoint's price.
  - **32 new settings**, one name each in the vocabulary, with a flag in the
    CLI and a control on the site in all 16 languages: `--hdr`, `--fps`,
    `--camera-motion`, `--enable-thinking`, `--auto-fix`, `--draft`,
    `--codec`, `--bitrate-mode`, `--keep-audio`, `--edit-precision`,
    `--effect-strength`, `--system-prompt`, `--art-style`,
    `--return-last-frame`, `--watermark`, `--enable-text-recognition`,
    `--prompt-expansion`, `--multi-clip`, `--shot-type`, `--extend-output`,
    `--steps`, `--image-creativity`, `--shape-stacking`, `--preserve-alpha`,
    `--input-sharpness`, `--max-layers`, `--enhance-model`,
    `--face-enhancement`, `--subject-detection`, `--pitch`, `--volume` and
    `--expressiveness`. `--res` goes up to 8K, `--format` takes `mp4` and
    `mov` for a video, `--effort` and `--enhance-prompt` work on video and
    pictures, and `--upscale` on pictures too.
  - **Agent API and CLI.** `--pay fal` and `source: fal`. On a shared card
    fal.ai comes after OpenRouter, so OpenRouter wins a tie in `auto`, and a
    `no_payer` refusal names fal.ai among the sources that could pay.
  - **Migrations `053_fal.sql` and `054_fal_valid.sql`.** 053 widens the
    provider CHECKs of `catalog_offer` and `connection` to `fal` as
    `NOT VALID`; 054 validates them without blocking writes.
- **Three more video models on Alibaba Token Plan.** `wan3.0-video-prime`
  (Wan 3.0 Prime, the model behind Wan 3.0's `--fast`), `happywan` (HappyWan,
  2 to 45 s) and `happyhorse-1.1` (HappyHorse 1.1: text, first and last
  frame, or up to 9 references, 3 to 15 s). Token Plan took all three on 7
  December 2026, and their prices are Alibaba's reference rates read that day.

### Changed

- **Voice samples are made only for OpenRouter's voices.** The synthesis runs
  on OpenRouter, so the voices of a model that only fal.ai offers (its 24
  HeyGen voices) are left out of the plan, which says why.

## v0.1.0-alpha.23 - 2026-12-06

### Fixed

- **ElevenLabs audio tools in the speech picker.** Voice Changer, Voice Isolator
  and Dubbing v2 now show their per-minute price (`$0.12` or `$2.20` per minute)
  before a file is attached instead of `$?`, drop the misleading 10,000-character
  limit from textless tools, show a concise purpose fact for each tool, and sit
  below the main Eleven TTS family (`v4`, `v4 Turbo`, `Flash v2.5`, `Flash v2`)
  without repeating "Eleven" on every row.

## v0.1.0-alpha.22 - 2026-12-06

### Added

- **ElevenLabs as a sixth provider, the fifth direct one (`elevenlabs`).** Connect an
  ElevenLabs API key (`sk_…`, including EU/IN/SG isolated data residency
  detection); framy checks `/v1/user/subscription` (with `/v1/models` fallback
  for scoped keys) and probes `/v1/flows/image?page_size=1` to detect the
  account's plan, credit balance, instant voice cloning access and whether
  Pro+ Image & Video Flows are open.
  - **Voice (all plans):** direct TTS (`eleven_v4`, `eleven_v4_turbo`,
    `eleven_flash_v2_5`, `eleven_flash_v2`, `eleven_v3`,
    `eleven_multilingual_v2`) with multi-voice dialogue (`/v1/text-to-dialogue`),
    all voice controls (`--stability`, `--similarity`, `--style`,
    `--speaker-boost`, `--text-norm`, `--seed`, `opus` format), free post-run
    audio effects (`--audio-filter`, `--audio-space`, `--audio-bg`,
    `--audio-distance`, `--audio-reverb`, `--audio-pan`), a curated voice
    assortment from ElevenLabs' shared library with previews, and Instant Voice
    Cloning / custom voice import under My Voices.
  - **Voice tools (under Speech):** **Eleven Voice Changer**
    (`eleven_multilingual_sts_v2`, `eleven_english_sts_v2`, with
    `--remove-noise`), **Eleven Voice Isolator** (`audio-isolation`), and
    **Eleven Dubbing v2** (`dubbing_v2`, async audio/video dubbing across 90+
    languages with `--source-language`, `--clone-strength` and `--keyterms`).
  - **Image & Video Flows (Pro+ gated):** `gpt-image-2*`, `gemini-3*`,
    `bytedance-seedream-5*`, `veo-3.1*` (with `--enhance-prompt`),
    `bytedance-seedance-v2*`, and lip-sync video models **Creatify Aurora** and
    **Creatify Aurora 2.0** (`image` + `audio` with `--visual-guidance` and
    `--audio-guidance`; the result is as long as the `--source` sound). Shown on the site, Mini App, CLI (`--pay elevenlabs`)
    and agent API only when the connected key has Pro+ Image & Video access
    confirmed; hidden otherwise so lower-tier keys never clutter image/video
    model pickers. Reference USD estimates come from underlying maker rates.
  - **Dubbing needs `--language`.** It has no default, so a paid run never
    goes out in a language nobody chose; it makes dubbed audio (FLAC), even
    from a video clip. A sound or a clip as `--source` is at most 60 s on the
    card, the CLI and the server alike.
  - **A recording given as `--source` needs the person's word.** Voice
    Changer, Voice Isolator and Dubbing hear the speakers, so a plan that
    works on a recording or a clip carries `consent`, and the run takes
    `--voice-consent` as a clone does.
  - **A prompt on a model that reads no text is refused.** Voice Changer,
    Voice Isolator, Dubbing and Creatify Aurora answer `bad_value` on
    `prompt` instead of dropping it.
  - **`paid_plan_required` (exit 4).** A run on an ElevenLabs image or video
    offer, or on a gated-only model, is `402 no_connection` when the person
    has no ElevenLabs key and `403 paid_plan_required` when the key has no
    Pro plan or Image & Video permission (it was `403 key_forbidden`).
  - **`status` shows `region` and `capabilities`.** A connection lists its
    server region (Alibaba Token Plan, ElevenLabs) and, for ElevenLabs, the
    tier, Image & Video access, instant voice cloning (`ivc`, absent when the
    key cannot read its subscription) and credits; the CLI prints "speech
    only" only when a tier was actually read.
  - **Offer order.** The sources of a card, and the tie-break of `auto`, go
    the makers' own USD-billed APIs first, then OpenRouter, then Alibaba Token
    Plan and ElevenLabs, whose dollar figures on shared models are reference
    equivalents of credits; OpenRouter's real bill wins a tie.
  - **`framy vary` on voices.** It works on any model with a `seed` field,
    ElevenLabs text to speech included.
  - **Migrations `051_elevenlabs.sql` and `052_elevenlabs_valid.sql`** widen
    provider CHECK constraints on `catalog_offer`, `connection` and `voice` to
    include `'elevenlabs'` and add nullable `connection.capabilities` JSONB.

## v0.1.0-alpha.21 - 2026-12-05

### Changed

- **Alibaba models grouped under Qwen.** Mapped maker `Alibaba` to `Qwen` in
  `catalog/overlay.yaml` so Wan Image, Wan Video, HappyHorse, Qwen Image and
  Qwen-Audio appear together under Qwen in the picker.

## v0.1.0-alpha.20 - 2026-12-05

### Added

- **Alibaba Token Plan as a fifth provider (`alibaba`).** Connect a Token
  Plan API key (`sk-sp-…`) from any regional server (`ap-southeast-1`,
  `us-east-1`, `eu-central-1`, `ap-northeast-1`, `cn-beijing`, `cn-shanghai`);
  framy probes international servers first, falls back to mainland China if
  needed, and stores the detected region in `connection.region`. Runs images
  (`qwen-image-3.0-pro`, `wan2.7-image`, `wan2.7-image-pro`), video
  (`wan3.0-video` with async task polling, frames, references, `negative_prompt`
  and `adaptive` aspect ratio) and speech (`qwen-audio-3.0-tts-plus` via
  DashScope `SpeechSynthesizer`). Because Token Plan deducts subscription
  credits and reports DashScope usage units rather than dollars, estimates and
  post-run USD figures are reference equivalents at Alibaba International's
  published list rates, and shared model cards keep OpenRouter's billed USD
  prices first. Available on the site, Mini App, bot, CLI (`--pay alibaba`)
  and agent API. Migrations `049_alibaba.sql` and `050_alibaba_valid.sql`
  widen the provider checks on `catalog_offer` and `connection` and add
  `connection.region`.

## v0.1.0-alpha.19 - 2026-12-04

### Changed

- **A voice opens on S3 Pro.** The site and the Mini App suggest three
  voices, Fish S3 Pro, Gemini 3.8 Flash TTS and ElevenLabs v4, and open on
  the first that speaks the person's language: S3 Pro in every language of
  the site but Belarusian, which opens on Gemini. S3 Pro is also the one
  Fish's row opens on; S2.1 Pro stays in the row as the paid one with no
  daily limit. ElevenLabs v4 and v4 Turbo now list their 91 languages.
- Fish's row is named Fish Audio, so its voices read Fish Audio S3 Pro and
  Fish Audio S2.1 Pro, not Fish Audio S S3 Pro.

### Added

- **A free voice past its day offers the paid one.** Once the day's free
  requests on the person's OpenRouter key are spent, an S3 Pro run ends at
  once instead of waiting, with nothing charged, and says so: "S3 Pro's
  free requests on your OpenRouter key are spent for today. S2.1 Pro has
  the same voices and settings for $X". The site and the Mini App offer
  Switch to S2.1 Pro, which puts the text back in the composer on it;
  the CLI exits 4 with `free_daily` and hints at the same command on
  `fish-audio/s2.1-pro` as a dry run. The minute's limit still waits and
  goes again.
- **Voices by language for agents.** `framy pick` and `framy models` take
  `--language uk` (the agent API's `language`), keeping the voices that
  speak it and those whose maker lists no languages.
- **Marks for AssemblyAI, Sesame and Canopy Labs.** AssemblyAI's mark is
  lobe-icons'; Sesame's and Canopy Labs' come from the makers' own sites,
  as lobe-icons has none. Their models no longer show the Hugging Face
  mark, and their groups in the picker no longer show a monogram.

## v0.1.0-alpha.18 - 2026-12-04

### Added

- **Fish Audio S3 Pro, free.** Fish's newest voice is in the picker beside
  S2.1 Pro, in the same family. It runs on the person's OpenRouter key and
  costs nothing, a voice cloned from a clip too: OpenRouter carries it only
  as the free id `fish-audio/s3-pro:free` (since 2 December 2026), so its
  runs count toward OpenRouter's limits on free models for that account,
  20 a minute, and 50 a day on an account that bought less than $10 of
  credit, 1,000 after. It speaks 68 languages, Russian and Ukrainian among them,
  Belarusian not. S2.1 Pro stays the one the row opens on: it speaks 83
  and has no daily limit. No migration.
- **Models OpenRouter serves only free.** The catalog takes a model that
  OpenRouter lists only as `<id>:free`, with no settings published, once
  the overlay names the model whose settings it takes (`params_from`).
  Such a model costs nothing, leaves when OpenRouter drops the id, and
  becomes an ordinary model with a free variant once OpenRouter serves it
  paid.
- **The sync says what it left out.** Each hour it logs, once per id, a
  model OpenRouter lists that it took for no model and the overlay does
  not hide (`catalog model not taken`), and a model it took that has no
  entry in the overlay (`catalog model not in the overlay`), so a new
  model no longer shows up without a family unnoticed.
- **FLUX 3.1 Image.** Black Forest Labs' FLUX 3.1 Image, on OpenRouter
  since 3 December 2026, opens the FLUX row in place of FLUX 3 Image, which
  stays as the older generation. It has two modes, fast and quality,
  offered as Effort (low and high), and starts on fast, the cheaper. Up to
  10 reference photos and sizes from 1K to 4K. As of 4 December 2026
  OpenRouter bills BFL's launch price, half the list price until
  17 December and 25% off until 31 December: $0.0075 fast and $0.015
  quality at 1K, $0.055 and $0.14 at 4K. The catalog follows OpenRouter's
  price every hour.
- **Recraft V2**, Recraft's model of February 2024, listed by OpenRouter
  on 3 December 2026: in the Recraft row as an older generation, words
  only, $0.022 a picture.
- **More voices.** framy offers every voice model OpenRouter carries
  (owner, 4 December 2026), so five that were hidden are in the voice
  picker: MiniMax Speech 2.8 HD and Turbo (a live endpoint since
  4 December, $100 and $60 a million characters, OpenRouter's 45 English
  voices), AssemblyAI TTS 1 (six languages, $15 a million characters),
  and two English-only open models on DeepInfra, Orpheus 3B and Sesame
  CSM 1B ($7 a million characters each); CSM has no voice of its own, so
  its voice can change from run to run. Orpheus runs on DeepInfra only,
  as Kokoro does: Together's route costs $15 and takes no speed.

### Changed

- Deepgram Flux speaks 10 languages through OpenRouter as of 4 December
  2026, Russian among them (9 voices), and the voice sheet filters its
  149 voices by language. It was tagged English only.
- Voxtral TTS 26.03 retires on 30 April 2027 (Mistral, read 4 December
  2026), and hides itself 14 days before, with Voxtral TTS 3 in its
  place.
- The dated notes of the catalog are rechecked as of 4 December 2026:
  Gemini Omni 1.1's prices on OpenRouter are now 1.2's, HeyGen Video 1's
  50% off on OpenRouter has ended (5 s at 768p costs $0.175), Kling, Wan
  2.6 and 2.7 and MAI-Image 2.5 have pages but no endpoint, and
  HY-World 2.1 Panorama stays hidden: OpenRouter prices its output
  tokens, but nobody says how many a panorama takes. No migration.

## v0.1.0-alpha.17 - 2026-12-02

### Added

- **Seed Audio 1.5.** ByteDance's Seed Audio 1.5, on OpenRouter since
  2 December 2026, is in the voice picker in one family with Seed Audio
  1.0, which stays as the older generation. It bills each second it makes
  at $0.0025, as 1.0 does, and makes up to 6 minutes, so a run is priced
  "up to" $0.90 (1.0: 120 s, $0.30). It speaks 29 languages (Russian among
  them, Swedish not) and clones from up to 3 clips of 2 to 30 s, or
  designs a voice from one picture. OpenRouter does not yet say how long a
  text it takes for 1.5, so framy keeps it at the 3,000 characters it
  documents for 1.0. No migration.

### Fixed

- A deploy that changes the catalog files (`catalog/overlay.yaml` and the
  hand-written descriptors) shows them at once. A start used to wait out
  the hour since the last catalog sync, so on 2 December the new Qwen-Audio
  3.1 voices showed for up to an hour with no family, no languages and the
  price "$?". The sync now keeps the SHA-256 of the files it was built from
  (migration 048, `048_catalog_files.sql`), and a start whose files differ,
  or with no SHA-256 kept, syncs at once; an ordinary restart still waits.

## v0.1.0-alpha.16 - 2026-12-02

### Added

- **Qwen-Audio 3.1 voices.** Alibaba's Qwen-Audio 3.1 Plus and 3.1 Flash,
  on OpenRouter since 2 December 2026, are in the voice picker and take
  the place of 3.0, which stays as the older generation. Flash has 153
  voices; 65 of them speak one language each, among them one Russian
  (Veter), one Ukrainian (Zoria) and one Belarusian (Zorka), and the voice
  sheet names each one's language and filters by it. Plus has four voices
  in Mandarin and English. Plus costs $0.30 per 10,000 characters, a
  Chinese character counted twice. Flash bills tokens: $0.23 a million of
  the text and $1.87 a million of the audio, at 12.5 a second (about
  $0.085 an hour of speech), so its price before a run is an estimate.
  A voice's name loses its version (Emily, not Emily_v3.1). No migration.
- **Takes of a voice.** One press of Create can read the same text with up
  to 4 voices or models, to compare them, as frames compare pictures; in a
  voice they are called takes ("Дубль" in Russian) in all sixteen
  languages. The price is the sum of the takes, each take is its own job,
  and a take can speak with a voice of the person's: `POST /api/batches`
  takes `custom_voice` on a frame and `voice_consent` on the press. No
  migration.

### Fixed

- The model picker opens in the voice kind again. It threw on a family
  whose one variant names one language and the others none (Eleven: Flash
  v2 English, v4 none), so nothing opened on v0.1.0-alpha.15.
- A voice model with one voice or none shows no voice field, chip or label
  on its take; the stage showed "The model’s own" where there was nothing to
  choose.
- A voice being made shows the player's bars with a wave running along
  them on the stage, in the library and in the viewer, not the frame and
  dots of a picture; with reduced motion the bars stand still.
- The file chooser of a voice offers sounds alone, the voice to clone; a
  photo or a clip dropped or pasted there is refused with the line on
  sounds. The other kinds keep their lists.
- The samples of a voice that failed to load are asked again a minute
  later, not on every render: the page asked for them without end and
  never settled.

### Known Limitations

- Qwen-Audio 3.1 Flash's price before a run counts 12.5 audio tokens a
  second, the figure Alibaba gives for its realtime Qwen-Audio models and
  two resellers give for 3.1 Flash; Alibaba's own row names none. The
  first runs' usage is checked against it.
- A voice of the person's is kept for a model, not for a take: two takes
  on one model that speak with voices of the person's speak with the same
  one.

## v0.1.0-alpha.15 - 2026-12-02

### Added

- **Voices on the site and in the Mini App (#116).** The composer has a
  third kind, Voice. The text is counted against the offer's limit as it
  is typed: the model's own, never above 10,000 characters, so the answer
  comes within the request's 10 minutes; a run or a quote over it is
  refused with 400 and the limit. The voice opens a sheet with a search, a
  language filter where the voices speak their own, and each voice's
  sample, one playing at a time; Fish's own voices are shown apart from
  the community's. Language, format, speed and delivery show where the
  offer takes them, and Gemini takes a second voice for a two-voice
  script. The price follows the text, with the server's "about" and "up
  to". A voice plays on the stage, in the library (a Voices filter) and in
  the viewer, with its text, its length and the download. A setting can
  now be required: a Gemini run with no voice is refused at creation with
  400, not in the worker, and so are a Gemini script that is no dialogue
  and a voice of the model's beside a picture or a clip that is the
  voice. The free allowance makes no voice. The bot and the chats stay
  without voices, and a voice made on the site is not sent to the DM.
  No migration.

- **Voices in the CLI and the agent API (#117).** `framy speech "<text>"
  --model <id> --voice <voice>` reads a text aloud: the price and the payer
  come first, as for a picture, and the sound is saved as an audio file.
  The text can come from a file or stdin, and `--language`, `--speed`,
  `--direction`, `--second-voice` and `--format` set what the model takes.
  `framy voices <model>` lists a model's voices, and `--sample <voice>`
  saves a free recording of one. The agent API shows voice models with
  their fields, a `speaking` block and `required` on a field a run must
  give; a text over the model's limit (10,000 characters, less where the
  model takes less) is refused before anything is paid, so that a reply
  fits in the request's 10 minutes. The free allowance covers no voice,
  and a voice is not sent to Telegram. `--clone <file>` speaks with a
  voice recorded in a local file, on the models that take one: the plan
  shows the wording the person confirms (`consent`), and a run without
  `--voice-consent <version>` ends with `voice_consent` before anything is
  uploaded; `again` and `vary` ask again. The agent API runs a kept voice
  as `custom_voice` at its provider; the CLI does not manage kept voices
  yet. `framy voices --search` narrows a long list, and the samples list
  names a voice's `language` where its id says it.
- **Dated prices in the hand-written catalog (#128).** A rate of
  `catalog/openai.yaml`, `gemini.yaml` or `xai.yaml` can list the rates the
  provider has announced, each from its day (`dated: [{from: 2027-01-01,
  cost_usd: …}]`, midnight UTC), and a list out of order or with a day
  twice stops the start. Gemini 3.8 Flash TTS goes from $0.50 in and
  $9.00 out per million tokens to $1.00 and $18.00 on 1 January 2027, and
  Flash-Lite from $0.50 and $6.00 to $1.00 and $12.00, as Google
  announced. A run is estimated at the rates of the moment it is made,
  also between midnight and the next hourly sync, which is when the
  catalog shows the new ones. Its cost is read at the dearest rate in
  force from its creation to a minute after its request went out, so a
  run made on 31 December and sent after midnight costs the new rate:
  Google does not say which moment counts, so framy takes the dearer.
  Without this a direct run after that day would have been priced and
  costed at half of Google's bill. No migration: the dated rates are kept
  with the route.
- Marks for ElevenLabs, Fish Audio, Mistral, Deepgram and Speechify, which the speech models of OpenRouter name as their makers, and for Meta, whose Muse Image showed none. Muse Image shows Muse's own mark, and an open-weight model whose maker has no mark can show Hugging Face's: both are the overlay's `mark` of a model, which the catalog API gives and the site reads, not a guess from the model's description. A maker's group in the picker is headed by the maker's mark.
- **SpaceXSI, a fourth provider, on a person's own key (#108).** The
  backend: Grok Imagine Image 2.0 (1K, 1.5K and 2K at low or medium
  quality, up to 5 pictures to edit) and 1.0 (outdated by 2.0, half its
  price), Grok Imagine Video 1.5 (a first and a last frame, or up to 14
  reference images), 1.5 Lite and 1.0, and 1.0's edit and extension of a
  clip as two models of their own. The prices are SpaceXSI's list, and the
  cost of a run is SpaceXSI's own figure, `usage.cost_in_usd_ticks`. A key
  is checked with `GET /v1/api-key`, which spends nothing, and a message
  with an `xai-` key in it is deleted as the others are.
- **SpaceXSI on the site, the Mini App, the CLI and the agent API (#109).**
  The settings have a SpaceXSI row to connect, check and remove a key,
  with the console (`console.x.ai`) as the place a key is made, and
  SpaceXSI's mark and name show wherever providers are listed: the model
  picker, the pay chooser, the run and the library. The agent API names
  `xai` as a source: `--pay xai` (and `framy config set pay xai`), cards
  list SpaceXSI's offers beside the others, and `framy status` shows a
  SpaceXSI key as `xai`. Runs and charges already said `xai`, so every old
  request and answer reads as before; the new value is only added.
- Grok Imagine Video 1.0 with reference images offers lengths up to 10 s,
  the most SpaceXSI makes from references, on OpenRouter too.
- The bot's profile and the About card name SpaceXSI beside OpenRouter,
  OpenAI and Google, in all sixteen languages.
- **Voices in the catalog.** The hourly sync reads OpenRouter's
  text-to-speech models (`/api/v1/audio/speech/models`) and each one's
  rates, as a new kind of model, `speech`, with the owner's lineup of
  2 December in the overlay: families, outdated and deprecated models with
  their successors, hidden models (MiniMax Speech 2.8 and Fish's free
  S2.1 Pro by name, should OpenRouter ever list them), the voices of every
  Seed-TTS named after actors and singers left out, what each model speaks
  and how it takes the language. Gemini TTS offers Ukrainian, which
  Google's own table leaves out. A failed or empty speech list keeps the
  voices as they were and still refreshes the images and the videos.
  Kokoro is kept to DeepInfra by the provider, so a renamed region keeps
  its route.
- **The price of a voice.** The estimate reads a voice's price per
  character, per character with a Chinese character as two (Qwen and
  Seed-TTS), per UTF-8 byte (Fish Audio, so Cyrillic costs twice a letter),
  in tokens (Gemini) and per second. A length read from the text is taken
  at a slow pace, 9 letters or 3 syllables a second, and the price "about"
  is that figure, so it is not shown low; Seed Audio, whose prompt
  describes a scene and whose length the model picks, is "up to" its
  longest, 120 s. Nothing runs a voice yet: the adapters come next, the bot
  and the chats never offer one, and the site and the CLI leave voices out
  until their own pickers.
- **SpaceXSI's voice (#113).** Grok Voice TTS 1.0 through `POST /v1/tts`
  on a person's own SpaceXSI key: 28 voices, 20 languages and `auto`, mp3
  or wav, a pace of 0.7 to 1.5, a text of up to 60,000 characters with
  SpaceXSI's tags (`[pause]`, `[laugh]`, `<whisper>…</whisper>`) as written.
  The model is one entry of two offers, SpaceXSI's and OpenRouter's, which
  keeps its 5 voices. SpaceXSI reports no cost for a voice, so the run
  costs what the text says, every character counted (the tags and spaces
  too) at $0.000015, the figure the estimate showed, bit for bit.
  SpaceXSI does not document whether it bills characters or bytes; framy
  counts characters, so if it bills bytes Cyrillic costs twice what is
  shown: the owner checks one Cyrillic run against the console's billing
  before voice goes live. A text for WAV is limited to 15,000 characters
  (MP3 keeps 60,000), the answer to 128 MiB, and it is read once, so a
  long voice does not fill a worker's memory. A run whose answer was cut
  off or too large keeps its cost. A custom voice's id goes as it is. The site, the CLI and the agent API still leave voices
  out. A failed or empty OpenRouter speech list no longer shows the voice
  with SpaceXSI's offer alone.
- A job can hold a voice: its text, voice, language and format, in a River
  queue of its own (`openrouter_speech`), and its result is kept in R2 as a
  sound of the type its bytes say, with no thumbnail.
- **Gemini 3.8 TTS at AI Studio (#112).** Flash and Flash-Lite are offered
  on a person's own Gemini key, beside OpenRouter's offer of the same model,
  through the Interactions API. One voice of Google's 30, or a dialogue of
  two (`second_voice`, the text a script with a line `Name: words` for each
  turn, and `Name (how to say it): words` or `Name [how to say it]: words`
  for the style of one turn; a colon not followed by a space, as in a time or
  a link, and a start of more than three words are words, not a speaker; a
  name in another case is the same speaker), and a style in words
  (`instructions`). The sound is kept as a WAV, and raw PCM
  is given a header. The cost after the run is the tokens Google reports,
  text in and audio out, at the catalog's rates; with no usage the job
  keeps its estimate. A key's trouble reads as it does for pictures: no
  billing, a spent balance, a wrong key. Google doubles every 3.8 price on
  1 January 2027, and the catalog holds both rates (#128). Nothing offers a
  voice to a person yet.
- **Voices run on OpenRouter (#111).** A voice job goes to
  `POST /api/v1/audio/speech` with its text, voice, speed and direction,
  and its language as the upstream's own option where it takes one
  (ElevenLabs, HeyGen, Speechify, xAI). It is asked as MP3, or as WAV
  where the model makes no MP3 (Gemini), so the kept voice plays in a
  browser; HeyGen's raw PCM is put in a WAV at its 44.1 kHz. What it cost
  is read afterwards from `GET /api/v1/generation`, asked again for a few
  seconds while the record is not written; without it the run keeps its
  estimate, labelled as one. A setting the model does not take, or a
  format framy could not keep, is refused before anything is paid. The
  site and the CLI still offer no voices.

  A voice's request has 10 minutes, apart from an image's 3, and the ask
  for its cost 20 s more after it; the limit goes by the kind, so it holds
  on whichever provider reads the voice. A voice whose sound breaks off on
  that limit, or on a stop, after the answer began ends as a timeout or as
  interrupted with its cost read, since it was likely paid; a stop waits
  3 min 30 s, so a long voice can be cut that way on a deploy. ElevenLabs,
  HeyGen and AssemblyAI get the language without its region (`pt` of
  `pt-BR`), xAI and Speechify the whole tag. A WAV that comes without its
  header is put in one. A cost that never comes is logged and counted in
  `framy_speech_cost_missing_total`, and a voice that could not be kept
  says why the copy failed.
- **Voice cloning, on the server (#114).** A voice run can speak with a
  voice that is not the model's own, and only with the person's word that
  the voice is theirs or that they have permission to use it. The word is
  versioned, kept on the job (who, when, which wording), and asked for by
  the queue itself, so no surface can skip it; a run or a new voice without
  it is `422 voice_consent`, with the wording to show. On OpenRouter the
  run's sounds and a picture go as `input_references`: HeyGen Voice 1 and
  1 Turbo (one clip, and a scene picture with it), Fish S2.1 Pro and
  Drama 3 (one clip), Seed Audio 1.0 (up to three clips named `@Audio1` to
  `@Audio3` in the text, or a picture alone) and Qwen3-TTS 1.7B (one clip,
  experimental); what each takes is overlay data. At AI Studio a voice is
  made once from 10 to 30 s of the speaker and their reading of Google's
  consent sentence, on a paid project only, and kept until a year after its
  last use; deleting it deletes it at Google. A SpaceXSI custom voice is
  brought by its id, checked on the person's key. `GET`, `POST` and
  `DELETE /api/voices` (and the same under `/api/agent/v1/voices`) list,
  make and delete them, and a run names one as `custom_voice`. The
  site's own `POST /api/jobs` takes no voice run until it shows them
  (#116). Cloning
  costs what the run costs: no model bills a clone apart, and an estimate
  with reference sounds stays "about". The `voice` setting of SpaceXSI's
  own offer now takes only its 28 voices: a custom voice goes as a kept
  voice, with the word. Fish's `voice` takes only the public library voices
  framy offers (those the samples sync keeps), so a clone someone made at
  Fish never goes without the word; any other id is `400 bad_value`, and
  the adapter checks again. Seed Audio's free-text `voice` refuses the five
  ids named after actors and singers that Seed-TTS already leaves out. A
  repeated run keeps its `custom_voice` and asks for the word again.
  SpaceXSI's 403 to a custom voice that says nothing of the key is
  `voice_refused`, not a key to replace. A Gemini voice deleted without a
  working key is forgotten by framy, which says it stays in the person's
  Google project until removed in AI Studio or expired. The voice routes'
  types are in `agentapi` for the CLI.

- **Voice samples (#115).** framy keeps a short recording of each voice of
  each voice model in R2 and serves it itself, so the picker and the CLI
  can let a person hear a voice before paying for a run. Production copies
  the makers' public files every few hours, only for the voices the catalog
  offers: ElevenLabs' previews, every voice of Fish's library that is
  trained, public and not taken down (455 of 456 on 2 December 2026, read
  page by page), Fish's own 7 as `official` and the 448 that people
  uploaded as `community`, each with the name and description Fish gives,
  SpaceXSI's `voice_<id>.mp3` of the docs, Seed-TTS 3.0's 512 voices,
  Mistral's Voxtral 3 presets, Qwen-Audio's four voices of 3.0 (and every
  voice of 3.1, which no catalog lists yet) and Deepgram's Aura-2. A
  file that is gone is "no sample", never an error, and a copy already
  kept stays; the five Seed-TTS voices named after actors and singers are
  never kept. `GET /api/voice-samples?model=<id>` lists a model's samples,
  each with its `group` (`official` or `community`; every other maker's
  voice is `official`) and, where the maker gives them, its `name` and
  `description`, so the picker and the CLI can show the two groups apart,
  and `GET /api/voice-samples/audio?model=<id>&voice=<id>` answers 302 to a
  link into R2 that lives 20 minutes; both read no person and are limited
  per address (the rate class `sample`). The voices no maker publishes a
  file of are made once with `framy voice-samples synthesize`, which lists
  them, the line each reads and the estimate, and spends nothing until it
  is run with `--go`. HeyGen Voice 1 and Voice 1 Turbo, which make raw PCM
  only, are among them, their sound put in a WAV at 44.1 kHz; Turbo is
  priced as the paid run it is, not as its free variant. The dry run ends
  with the total and the `--budget` that covers it (426 voices, $0.33 on 2
  December 2026). That takes the owner's own OpenRouter key from
  `--key-file` (or `FRAMY_SAMPLES_OPENROUTER_KEY_FILE`) and refuses without
  one: the service's `OPENROUTER_API_KEY` pays for the free allowance and is
  never used. Before it spends, it prints the key's last four characters and
  its usage and limit, which OpenRouter gives for nothing. The dry run needs
  no key; it only reads the makers' public lists.
  A sample is a sound only if its first bytes say so: an `ftyp` file counts
  as M4A only with an audio brand, so a video or a photo is none. A file
  several models name is read once per sync, and a voice whose bytes did not
  change has its object put back if the bucket lost it. A stored Fish sample
  whose voice stops passing the filters is no longer served. A model or voice
  id in the query that is not valid UTF-8 is a 400.

- **A voice of your own on the site and in the Mini App (#114).** A model
  that clones takes a clip of the voice beside its text (HeyGen, Fish S2.1
  Pro and Drama 3, Seed Audio, Qwen3-TTS), and on Gemini's and SpaceXSI's
  own offers the sheet of voices lists the person's kept voices first, with
  a way to make one at AI Studio from two clips (Google's consent sentence
  is shown to read) or to add a SpaceXSI custom voice by its id, and to
  delete one; a voice a waiting run still uses is not deleted, and says
  so. A run with a voice of one's own shows the server's wording under a
  box the person checks for that run alone: it is never checked for them,
  Create waits for it, and the next run, Again among them, asks again. A
  refusal for a missing word or an expired voice says what to do. A job
  now names the kept voice it spoke with as `custom_voice`.

### Fixed

- A run with a voice of the person's no longer gets a voice of the model's
  by default: a SpaceXSI custom voice and a clone on a model with a default
  voice were refused, and a kept voice on Gemini, whose `voice` is
  required, could not run at all.
- A run shown free whose free variant is gone by the time it runs is
  refused before it is paid on a person's key too, for images as for
  voices. Before, only a run of the free allowance was; one on a person's
  key went to the paid route at a price they never saw.

### Known Limitations

- SpaceXSI does not document whether its voice bills characters or bytes.
  framy counts characters; if SpaceXSI bills bytes, a Cyrillic text costs
  up to twice the figure framy shows. One Cyrillic run is checked against
  SpaceXSI's console after this release.
- The voices that have no recording at their maker get one after the
  deploy (`framy voice-samples synthesize`); until then they show no
  sample in the picker.
- The site takes the clip of a voice to clone as a file; recording it in
  the browser is still to come. The CLI runs a kept voice but does not
  make, list or delete one.
- A sound sent to a video model as a reference (lip sync) is not yet asked
  the person's word that the voice is theirs (#132).

### Migrations

- `040_xai.sql`: `catalog_offer` and `connection` take the provider `xai`.
  Both checks are widened `NOT VALID` and scan no row; a release before it
  reads offers and connections by the provider it asks for, so it passes
  SpaceXSI's by.
- `041_xai_valid.sql`: validates the two checks of migration 040 (`VALIDATE
  CONSTRAINT` lets writes through).
- `042_speech.sql`: catalog models and jobs may be of the kind `speech`.
  The widened checks go in `NOT VALID`; a release before it writes only
  images and videos, which they allow, and only production syncs the
  catalog, so no voice is in it before production runs a release that
  reads one.
- `043_speech_valid.sql`: validates the two checks, which does not block
  writes.
- `044_voice_sample.sql`: the table `voice_sample`, one row for each voice of
  each voice model: the file's key in R2, its type, size and SHA-256, where
  a synced one came from and when it was read, and whether it was synced
  or synthesized. A new table, which no release before it reads.
- `045_voice_sample_group.sql`: `voice_sample` gets `voice_group`
  (`official` or `community`), `display_name` and `description`, NULL
  until a sync fills them, with their checks added `NOT VALID`. A release
  before it names none of them.
- `046_voice_sample_group_valid.sql`: validates the three checks, which
  does not block writes.
- `047_voice.sql`: two new tables, `voice` (a person's voices at Google
  and SpaceXSI, with the word for each and its day) and `job_voice` (the
  word a voice run went with, and its kept voice). Nothing existing
  changes, so a release before it runs beside it.

## v0.1.0-alpha.14 - 2026-12-02

### Fixed

- The place `framy pick` keeps for the cheapest model on a key goes to a
  current model. In alpha.13 an outdated one, Recraft V4.1 Flash, took it
  ahead of the current models; outdated and deprecated models stay at the
  end again.

## v0.1.0-alpha.13 - 2026-12-02

### Fixed

- **`framy pick` no longer promises a free run it cannot give.** A model of
  the free allowance runs free only with the fields its plan leaves open:
  FLUX 3 Image Klein was listed as free, and `--aspect 16:9` sent the run
  to the person's key. The model list now carries `free_fields`, the fields
  a free run may set; the reason says what keeps the run free ("on the free
  allowance if no field is set"), and `--can` with a field the allowance
  does not set prices the model as a key's and drops it from `--free`.
  The dry run's payer names the field that sent the run to a key.
- **The cheapest model a key pays for keeps a place in `framy pick`.**
  Suggestions and free models filled all five places, so the cheapest video
  model on a key, TBC Mischief 1 at $0.05, showed only in `framy models`.
  It now takes the last place when it would fall outside `--limit`, with
  the reason "cheapest that fits on a key".

## v0.1.0-alpha.12 - 2026-12-02

### Added

- MAI-Image 2.7 and 2.7 Flash from Microsoft, through OpenRouter: cheaper
  than 2.6 ($34 and $10 a million output tokens against $38 and $19) and
  with a background setting, opaque or transparent. They outdate 2.6 and
  2.6 Flash, which move among the older variants.
- Seedance 2.5 Flash, the faster and cheaper tier of 2.5: 480p and 720p, 4
  to 30 s, up to 10 reference images, 5 clips and 5 sounds.
- **Effort for Krea K3 Edit** (owner, 1 December): "Thinking" under More
  settings, `fast` (Krea's default) or `high` for $0.02 more a run, with the
  price of each. It goes to Krea as `thinking_mode` among the route's own
  options only when `high` is picked: on `fast` nothing is sent, as before.
  Krea's `ultra` is not offered: it needs Krea's Max plan and OpenRouter
  lists no price for it.
- GPT Image 2.6 on OpenRouter takes "Planning" (`complexity`) too, as on an
  OpenAI key: OpenRouter lists it among the options its OpenAI route takes
  (1 December). It starts on `high`, OpenAI's own default, which is not
  sent: only `low` or `medium` goes, as `complexity` among the route's
  options. It costs nothing extra.
- Muse Image from Meta is shown in the picker (owner, 1 December): $0.01 an
  image, up to 10 at once and up to 10 reference pictures. OpenRouter gave
  it an endpoint in November; it was hidden as having none. It is not among
  the suggestions until someone has looked at what it draws.
- **The agent API describes every model in one vocabulary of fields.**
  `catalog/fields.yaml` names 20 fields and 4 input roles, each with one
  meaning, and maps every parameter of a shown offer to exactly one of them:
  `aspect` and `res` are a size's parts where a model takes only sizes,
  `effort` is GPT Image's `quality` and Gemini's `thinking_level`, `seed` is
  a whole number where the catalog only says a route takes one. The hourly
  sync logs a parameter the vocabulary does not map (`catalog field not
  mapped`), so a new one shows up before an agent needs it, and one an offer
  cannot send yet (`catalog field cannot be sent`): a video's own setting on
  OpenRouter while OpenRouter names no one upstream it goes under. A read of
  that upstream that fails keeps the one the catalog had, so one bad answer
  changes no card.
- One function turns an agent's run into the job of an offer, in the
  composer's order (`catalog.Resolve`): the fast mode, the files by role,
  the fields, the free plan's locks, the frames and the length the files
  allow, the defaults, and every field read back with where its value came
  from: the agent, a default, an input (Veo's 8 s from a picture), the free
  plan, or `derived`, chosen to go with another field the agent set (16:9
  for `--res 4K`). A card's prices come from it, and the quote and the runs
  will. The site's frames and length now come from the same functions
  (`catalog.FillFrames`, `catalog.FitDuration`), with the site unchanged.
- GPT Image on OpenAI says in the catalog that `output_compression` goes
  only with JPEG or WebP, and that a transparent background needs PNG or
  WebP (`needs`, a new key of a hand-written parameter). An agent's card
  states both, and a run that breaks one is refused before a job is made.
- `GET /api/agent/v1/meta`, `fields`, `models` and `models/{id}`, for anyone.
  A model's card lists who can pay for it, its inputs with their limits, its
  fields with their values, defaults and the price of each value (with the
  offer it is priced on and, in `at`, any field it is priced at that is not
  the card's default, such as 4K at 16:9), the pairs of aspect and res that
  exist, and its rules as sentences made from the catalog's data. A model
  that cannot run without files, such as an edit model, is priced with the
  fewest it takes, and its prices name them in `at` (`{"ref": 1}`). A
  card's `card_version` changes only when what an agent must know changes.
  The list filters by `kind`, `can`, `free` and `max_usd` and sorts by
  `price`, `time` or `name`, the catalog's suggestions first.
- Every shown model has a short id, the part of its id after the slash
  (`veo-3.1`), unless the overlay names another (`short_id`). When two shown
  models would share one, the one the overlay names keeps it, else the one
  that held it in the catalog before, else the one OpenRouter listed first;
  the other gets none, the sync says so, and the catalog is still saved. A
  model shown again after a while takes no short id back.
- `framy_agent_requests_total{route}` counts the agent API's requests.
- **The `framy` command line program, its core.** `go build -o framy
  ./cmd/framy-cli` builds it for macOS, Linux and Windows, with nothing of
  the server inside (a test checks its imports). It signs in with a device
  code (`framy login`: an agent's first call ends at once with the link and
  the code for the person, and the next one waits for the answer, since the
  person takes longer than an agent's command may last), signs out
  (`framy logout`), shows the free runs left and the keys' spending
  (`framy status`, once the server has the agent API), checks the install,
  the token, the server and the skill (`framy doctor`), keeps a machine's
  defaults (`framy config`: the payer, the output folder, the sheet) and
  prints its version. Its output follows docs/agents.md: text on a
  terminal, one JSON envelope anywhere else, and an exit code for every
  error code, from the contract's table. The NDJSON writer for the commands
  that wait is in place for `framy wait` and the runs.
- An agent gets JSON even when it runs `framy` in a terminal of its own
  (Cursor, Gemini CLI, Codex), and every command that does not wait ends
  within 90 seconds, retries included, inside the 120 an agent's shell
  allows. A command that starts a run keeps its idempotency key for 10
  minutes when the outcome is unknown: no answer, a reset, a timeout, an
  interrupted command, a 5xx, or a 2xx whose body could not be read.
  Running it again then finds the run the server may have started instead
  of paying for a second one. Any read 2xx or 4xx forgets the key, so the
  same command run again on purpose starts a new run.
- **The framy skill, and `framy skill install`.** `skill/framy/SKILL.md`
  teaches an agent when to use framy, how to sign in (hand the person the
  link and the code, then wait), the pipeline from `framy status` to the
  report of what was made, what it cost and who paid, the vocabulary of
  fields, the first-run gate, when to ask the person before spending, what to
  do when the provider refuses content (tell the person, never reword a
  prompt to get past a filter), how to wait under a shell tool's time limit,
  and what each exit code asks of it. It is in the format Claude Code and
  Codex both read and is embedded in the binary. `framy skill install` writes
  it into `~/.claude/skills/framy` where `~/.claude` exists and into
  `~/.agents/skills/framy` always, which Codex reads too (`--agent codex`
  writes `~/.codex/skills/framy`, `--dir` a project's skills folder); it
  stamps the binary's version into the file, updates an older copy, leaves a
  `SKILL.md` it did not write, or a link, alone unless `--force`, and says
  for each place what it did. `framy skill show` prints the skill as
  Markdown and `framy skill path` says where it is installed. `framy doctor`
  now compares each installed copy with the binary's version. A test keeps
  the skill to the commands, verbs, flags, codes and numbers of
  docs/agents.md, `internal/agentapi` and the commands themselves.
- **`framy` finds models, and keeps track of the model cards it has
  shown.** `framy fields` prints the vocabulary of fields and roles with
  their meanings; `framy models` lists the models with their price at the
  defaults, typical time, and whether they are free and payable now,
  filtered by kind, the roles and fields they must have, a price bound, and
  sorted; `framy model <id>` prints a model's whole card, in text as fully
  as in JSON; `framy pick` ranks the models that fit a need, each with a
  one-line reason, and with `--fast` the quickest first; `framy quote`
  prices a run without running it, on one model or several. The CLI records
  each card it prints whole, one small file per model in the cache folder
  (or in a folder of its own in the temp folder when the cache cannot be
  written), so CLIs started in parallel lose no record. The runs that come
  next (`framy image`, `framy video`) will refuse a model whose current card
  this machine has not shown, with `inspect_first` and the card; the check
  and its refusal are in place for them. One grammar of flags serves the
  quote now and the runs next: a flag per field and `--field name=value`
  for any field, converted by the field's type (`--duration 8` is a number,
  `auto` a word), true or false fields that stand alone, `--ref` again for
  each file, the prompt from `--prompt-file` or stdin, and `--` before a
  prompt that starts with `-`. A local file is described by type, size,
  width and height, and a clip's seconds and frame rate are read from its
  MP4 boxes (fragmented ones included) or a WAV's header, with nothing
  uploaded for a quote; a length the CLI cannot read is left out, never
  sent as 0 seconds, and a file of a type framy does not take is refused
  before anything is sent.
- **`framy image` and `framy video` start runs.** Each quotes first, stops
  at the model's card the first time (`inspect_first`), uploads the local
  files (pictures to `/api/uploads`, clips and sounds by the presigned link
  the site uses, waiting out `busy`), and starts the run with the payer and
  the price the person was shown: those of the command's `--dry-run` within
  10 minutes, else of its own quote. A payer or a price that changed since
  the dry run is refused with the new plan instead of charged, and the hint
  is the dry run again, not the paid command. `--dry-run` prints the plan
  and, on a model this machine has not shown, its whole card, and uploads
  nothing. A plan the server would refuse (no free slot, no key) stops
  before anything goes up. The run's idempotency key is kept by the command
  as written, its files by path, size and time of change, so the same
  command after a lost answer gets the run it started though its files go
  up again under new ids; while such a key is kept, a refusal before the
  start says a run may have started and points to `framy jobs --running`.
  A clip whose length only framy can read, now priced higher, comes back
  with a dry run that names the uploaded files by id. `--deliver` sends the
  results to the person's Telegram chat too.
- **Runs are waited for and their files downloaded.** `framy image` and
  `framy video` wait for the run they start unless `--no-wait`, and
  `framy wait <runs>` waits for any of the person's runs: one stream for
  all of them, a line on every change, a heartbeat every 30 s while runs
  go on or their files come, and each run's files in `--out`
  (`./framy-out`) as `<run>-<n>.<ext>` the moment it ends. A folder that
  cannot take the files stops the run before its quote, not after it is
  paid. When the person holds every stream, framy restarts, or a stream
  goes silent for 70 s, the CLI opens it again or asks every 3 seconds
  instead. At `--timeout` (100 s for the whole command) runs still going,
  or files not all downloaded, end the wait with `wait_timeout`, exit 7,
  and `framy wait` on them as the hint; a failed run ends it with its
  job's code, and a sign-in keeps `framy login` as its hint. Waiting again
  fetches only the files that are missing and goes on from where a cut
  download stopped (`Range`), so a large clip comes over several waits; a
  download link that ran out is had anew. `framy get` shows a run and
  downloads its results, giving the run with the error when a download
  fails; `framy jobs` lists the person's runs (`--running` for queued and
  running together, without missing a run that starts between the two);
  and `framy cancel` cancels a run's queued jobs, and a second cancel is
  not an error.
- **A result can be made again, or with new seeds, from its sidecar.**
  Beside every result the CLI downloads, `<run>-<n>.framy.json` says how it
  was made: the model, the prompt, the seed, every field, the payer asked
  for, what the run cost and who paid, and the files it came from by id.
  `framy again <run>` sends the same request, the seed included;
  `framy vary <run> --count 4` sends it in four runs, each with a new random
  seed of its own, so every result has a seed it can be made again with.
  Either takes the sidecar in place of the run's id, and `--dry-run` gives
  the plan and its price first, the price of all four for a vary. Both
  quote, stop at a plan the server would refuse, pass the inspect gate and
  start with the payer and price the plan showed; the payer is the run's own
  (the source that paid for it, when its request said `auto`) unless `--pay`
  names another, and the results go to Telegram only with `--deliver`. The
  price of a vary is its runs': four times the price of one. `again` run
  twice on purpose makes two runs, and the same command after a lost answer
  gets the run the first one started, though its price moved meanwhile; a
  vary that loses one run's answer says that run may exist and points to
  `framy jobs --running`. The sidecar is private, as the results are.
- **A contact sheet comes with every run, and on demand.** Once a run has
  ended and its files are downloaded, the CLI asks for its sheet and saves
  `<run>.sheet.jpg` beside them: one picture with a numbered cell for each
  picture of the run, or for the frames of each clip, with `sheet_cells` in
  the output saying which result each cell shows and, for a clip, the time
  of its frame. `--sheet-frames` (4 to 36) and `--sheet-density`
  (`low`, `mid`, `high`) shape it, `framy config` sets their defaults, and
  `--sheet none` leaves it out; `framy image`, `framy video`, `framy again`,
  `framy vary` and `framy wait` take them. A sheet still being drawn
  (`busy`) is asked for again after its `Retry-After`, unless that is longer
  than the time left or a minute; sheets are drawn beside the downloads, so
  one that is slow holds up no run's files. One that cannot be had ends the
  command with its error and `framy wait` as the hint, and costs no result. `framy sheet` makes one by hand of a run, of one result
  (`812-2`) or of files (`@123`). `framy open <run>` prints the run's page
  and opens it in the browser, or opens a downloaded picture, clip or
  sound; it opens nothing over SSH or without a display, nothing but a page
  of the server itself (never a link a run carries), nothing but a file of a
  type framy makes (by its resolved path), and no network path on Windows.
- **Agents sign in with a device code.** `framy login` asks for a code, the
  person confirms it on the site, and the CLI gets a token of its own
  (`fy_…`) that lasts 90 days from its last use. The token reaches only the
  agent API, uploads and its own sign-out; every other route answers it 403
  `not_for_agents`. This is the server side: `POST /auth/device`,
  `POST /auth/device/token`, `GET /api/device/{user_code}` with `/approve`
  and `/deny`, `GET /api/sessions` and `DELETE /api/sessions/{id}`. The
  `/link` page and the list in the settings come with #66. An address
  starts at most 6 sign-ins a minute; a CLI that polls faster than every
  5 seconds is told `slow_down`. Sign-ins are counted in
  `framy_device_logins_total{result}`.
- **Confirm a device on the site, and end any session from the settings.**
  `/link?c=KXWP-RTMB`, the address `framy login` prints, shows what the
  device says of itself, the country its request came from beside the
  country of the person's browser (with a warning when they differ) and the
  code to compare with the terminal, and connects the device or refuses it
  with one press; someone not signed in signs in with Telegram first and
  comes back to the same page. The settings gain "Devices and agents": every
  session of the person on this stack, with its label, its client, when it
  began and when it was last used, an End button for each, and the session
  the page runs on tagged and with Sign out, which has moved there from the
  account row; Sign out everywhere stays. Both in the sixteen languages.
- **Contact sheets for agents** (#69). `POST /api/agent/v1/sheets` draws one
  JPEG of a run's results or of files the person names: a cell for each
  picture and 4 to 36 frames of each clip, taken at even times from its
  first frame to its last, each cell numbered in its corner, at 192, 320 or
  512 px a cell. The answer says which file and which result of the run
  each cell shows, and the time of a clip's frame, so an agent can look at
  one picture instead of many and name "the third". The sheet is kept as the
  person's file for 24 hours after it was last asked for, counted in their
  storage and deleted with the account or with any file it shows; the same
  request finds it again instead of drawing it twice. An answer comes
  within 90 s: a sheet still being drawn then is 503 `busy`, and the same
  request asked again joins the drawing or gets the sheet.
- `POST /api/agent/v1/quote` plans a run in the vocabulary as the site would
  start it: the payer, the offer, every field with where its value came
  from, the jobs a `count` takes and the price, priced and checked by the
  very code of the site's quote. `pay: auto` takes the free allowance when
  the whole run fits a plan and a slot is left for every result, else the
  cheapest key whose offer has every field and input asked, a key without a
  problem first and a maker's own API before OpenRouter at an equal price.
  A run nobody can pay now still gets its plan, with the refusal (exit 4)
  and the person's keys that could pay once replaced, each with its status;
  `compare` prices the same run on up to 20 more models.
- `POST /api/agent/v1/runs` starts the plan as the site starts a press:
  through the site's own checks, as one batch of surface `cli`, at most 6
  pictures or 4 videos. It needs an `Idempotency-Key`: a repeat with the
  same key starts nothing and answers with the run it started, even when
  the two arrive at once, and the same key with another request is
  `idempotency_key_reused`. A run on a key carries the payer and the price
  the agent was shown, and is refused with the new plan when another
  source, offer or key would pay (`payer_changed`) or the price the jobs
  are queued with would show higher (`price_changed`).
- `GET /api/agent/v1/runs/{id}` and `GET /api/agent/v1/runs?ids=` (up to 50)
  show a run as one: its status summed from its jobs, its results numbered
  by the frame each job was queued for, its charge billed, estimated, at
  least the known part, or not known, with the key each job was sent with,
  and its request in the vocabulary. Any job's id finds its run, whose id
  stays its first job's after that one is deleted; a job of the site, the
  Mini App or a chat is a run of its own. `GET runs?ids=` reads its runs in
  two queries.
- `deliver: true` sends the run's results to the person's DM as the site's
  are, unless the person turned those messages off.
- `framy_agent_runs_total{kind,payer}` counts the runs the agent API starts.
- `GET /api/agent/v1/events?ids=` follows up to 50 runs on one stream: each
  run whole on every change, a ping after 30 s of quiet, the end when every
  run has ended. It is one of the person's 3 streams, the site's tabs
  included.
- `GET /api/agent/v1/runs?status=&limit=&before=` lists the person's runs
  from every surface, newest first; `POST /api/agent/v1/runs/{id}/cancel`
  cancels a run's queued jobs; `GET /api/agent/v1/status` shows the person,
  the free meters, each key with what framy's runs on it cost since it was
  saved, and the files framy keeps. For an OpenRouter key it adds
  `left_usd`, what the key may still spend before OpenRouter refuses it (its
  own limit or the budget that binds it, whichever is lower), asked of
  OpenRouter with the key at most once a minute. What framy does not count
  is left out rather than shown as 0.
- **The image carries the `framy` CLI, and the site serves it.** Builds for
  macOS (arm64, amd64), Linux (amd64, arm64) and Windows (amd64), made from
  the same source and with the same version as the server, and their
  `SHA256SUMS`, sit in `/usr/share/framy/cli`. `/cli/latest.json` names the
  server's version and every build with its checksum and size, and
  `/cli/<version>/<file>` serves the files of that version alone, so a CLI
  installed from a stack is always the release of its API. The service
  checks each file against `SHA256SUMS` at the start and serves none when
  one differs. The GitHub Release of each version gets the same five files
  and `SHA256SUMS`, taken out of the published image.
- **Deploy a version only once its GitHub Release has `SHA256SUMS`**
  (docs/releases.md, The CLI on the Release). The release workflow now
  publishes the Release with the CLI attached and checked before it tags the
  image, so a tag never exists without its files. The builds carry the
  commit's time, not the run's, so a run started again makes the same bytes.
  A published Release's files are never replaced: a run whose builds differ
  from them stops with an error.
- **`CLI_DIR`** names the folder of the CLI's builds; the default is the
  image's `/usr/share/framy/cli`, and nothing on the host changes.
- **Installers on the site.** `curl -fsSL <site>/install.sh | sh` on macOS
  and Linux, and on Windows
  `[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm <site>/install.ps1 | iex`
  (the first half lets Windows PowerShell 5.1 use TLS 1.2), install the CLI
  of the server they come from into a folder of the person's own, with no
  sudo or administrator rights. Each checks the build against the server's
  `SHA256SUMS` and, for a released version, against the GitHub Release, and
  refuses a build the Release does not have. The new build has to run
  before it replaces a framy that works. Then the installer says how to
  put the folder on `PATH`, or on Windows adds it to the user's Path
  without touching the entries already there, and runs `framy skill
  install`. Both need a `SITE_URL` of the form `https://<host>[:<port>]`,
  which every stack has; with another the service logs one line and the
  installers answer 503.
- **`framy update`** replaces the binary with the server's version when it
  is newer, checked the same way and run once before it replaces anything,
  and then installs the skill again with the new binary. A server that
  names a version GitHub cannot answer for is refused, and running out of
  time is never mistaken for GitHub being down. `framy update --check`
  only says whether there is one.
- **Give to your agent.** A button in the header of the site and the Mini App opens a small panel with a prompt to paste into a coding agent: install the framy CLI with one line, run `framy skill install` and `framy login`, and send the link and the code it prints. The prompt is in the page's language, in all sixteen, with the commands kept literal and the site's own address in them. The name beside the mark stays; where the header has no room the button gives way, and the settings keep the same entry. If the clipboard is refused, the words are selected and copied from the selection.
- **`/agents`**, a page in English on what framy gives an agent, with the prompt, the commands and the pipeline, and **`/llms.txt`**, the same in short for an agent that was given only the site's address, in the llms.txt convention. Both name the configured `SITE_URL`.

### Changed

- **The free image model is MAI-Image 2.7 Flash** (owner, 1 December), in
  place of 2.6 Flash. It costs about $0.0102 an image against $0.0195, so
  the free tier's $1 a day pays about 100 images instead of 50. It is also
  the first image the picker suggests. The 5 images a day are counted as
  before: runs made on 2.6 Flash in the last 24 hours still count. A free
  draft made on 2.6 Flash before the change is refused at Generate with a
  message that names 2.7 Flash as the free model now, in the chat and on the
  site, and the chat closes its preview. A default model set to 2.6 Flash in
  the site's settings counts as none, so the site and the chat open on the
  free model as before, not on a paid run of 2.6 Flash; nothing in the
  database changes.
- Wan 3.0 takes Kling 3.0 Pro's place among the suggested video models.
- GPT Image 2.5 Sunburst and Flare are outdated by 2.6 (owner, 1 December):
  they stay in the catalog among the older variants.
- GPT Image 2 is marked deprecated: OpenAI shuts it down on 10 February 2027
  and names 2.6 Sunburst as its successor. OpenRouter's date already hid its
  own offer 14 days before; the direct OpenAI offer has no date, so it was
  never hidden, and the picker named no successor. Both are hidden from 28
  January 2027, and the picker offers 2.6 Sunburst in its place.
- H3 Image Highspeed is priced by its own token counts from MiniMax's
  examples (4,643, 4,766 and 17,106 at 1K, 2K and 4K), not the standard
  model's; its estimate was 6 to 29% high.
- **A GIF of GPT Image 2.6 is priced as one picture: the sheet of its
  frames** (owner, 1 December). This reverses the rule of 6 November that
  counted every frame as a picture. OpenAI draws the frames on one sheet,
  ⌈√F⌉ to a row, and bills it as a still of that size; three GIFs measured
  on 1 December match to the cent (12 frames of 512×512 at medium: 1,835
  tokens, $0.055).
- A GIF has frame sizes of its own, from 432×768 to 1536×1024, in place of
  the picture sizes, named by their long side in pixels ("960 px"). The
  sheet is held to the four limits of a picture: 655,360 to 8,294,400
  pixels, at most 3,840 px a side and 3:1, so 2 frames of 512×512, 768×432
  or 1280×720 are not offered. The composer and the chat offer only the
  sizes whose sheet fits the frames and step the size down as frames are
  added; on the site the size chosen comes back when frames are taken away
  or the format is a picture again. The API refuses a sheet that does not
  fit; an agent's `--format gif` takes the largest frame of its aspect that
  fits. A GIF nobody chose a size for gets 960×960 at 9 frames, and Again or
  Try again on a GIF made at the old default makes one at frames that fit.
- The composer prices Image and GIF as pressing them makes the run, with
  the size and the frames the person chose, not the settings of the format
  on screen.
- GPT Image 2.6's token count is rounded up after its factor, as OpenAI
  support described: 196 × 4.2 is billed as 824 tokens, not 823.2. A
  low-quality 1024×1024 picture is now $0.02472 against $0.02469.
- **The image is about 33 MB larger** (14 MB compressed): the five builds of
  the CLI. They build in a stage of their own beside the server's, from only
  the CLI's packages, with Go's build cache kept between builds on the same
  machine; CI keeps the stages in GitHub's cache.

- Dependencies: River 0.51.2, pgx 5.13, chromedp 0.24 and the `golang.org/x`
  modules; the base images at newer digests of the same `golang:1.27.4-alpine`
  and `alpine:3.24`; River brings no migration of its own.

### Fixed

- An estimate on a model whose price depends on a setting nobody chose
  counts what the provider does without it, where the catalog says: K3
  Edit without a choice is priced at `fast`, not with the $0.02 of `high`.
- A GIF whose sheet OpenAI would not draw, outside a picture's limits
  (655,360 to 8,294,400 pixels, 3,840 px a side, 3:1), is refused in the
  quote and on create with `unknown_setting` on `size` and a message that
  says to pick other frames or another number of them. Before, it was
  priced and sent.
- Seedance 2.5 no longer offers a length of -1. OpenRouter lists it since
  11 November to let the model pick the length; framy showed it as a length
  and priced it from below zero. A length a model picks is now priced from
  the shortest length the model lists to the longest, should one offer it
  again.
- A deleted account's jobs lose their dedupe keys when framy forgets whose
  they were. The site's keys and the agent API's hold the person's id, so a
  forgotten job still said whose it had been.

### Removed

- Kling 3.0 Pro, 3.0 Standard and O1, Wan 2.6 and 2.7, and MAI-Image 2.5 and
  2.5 Pro are gone from the overlay. OpenRouter stopped serving them in
  November (Wan on 21, Kling on 24, MAI on 27 November) and the catalog
  disabled them, but the leftover entries made every hourly sync log
  `catalog overlay mismatch`.
- HeyGen Avatar 6 and 6 Turbo, new on OpenRouter, are hidden: they make a
  talking head from a photo and a voice, and the composer takes no voice
  yet.

### Known Limitations

- Images from words are not free for now: Recraft's free variant
  (`recraft-v4.1-flash-v2:free`) left OpenRouter on 28 November, so they go
  to MAI-Image 2.7 Flash and count against the 5 a day. Nothing needs to
  change if the variant comes back: the plan opens again by itself.

### Migrations

- `037_agent_sessions.sql`: sessions get the kind `cli`, a public id, a
  label, the client and the time of their last use, and the table
  `device_login` keeps a device sign-in for its ten minutes, its two codes
  only as HMAC under a key of the stack's own. The widened
  check of the kind is `NOT VALID`; every new column has a default, so a
  release before it keeps signing people in.
- `038_cli_runs.sql`: a job may be of surface `cli`, and keeps `deliver`,
  whether its results go to the DM, `request_digest`, the digest of the
  run's request its `Idempotency-Key` is checked against, and `key_last4`,
  the last four of the key it was sent with; a partial index for the DM's
  sender. The surface's check is widened `NOT VALID`; a release before it
  reads a `cli` job as a site's in the library, sends no DM of it and
  leaves the new columns empty.
- `039_sheet.sql`: the file kind `sheet`, and the columns that say what a
  sheet shows, what was asked for it and when. A release before it passes
  sheets by, counts them in storage and deletes them with the account; a
  sheet of a file such a release deletes goes at the next hourly sweep of a
  release with it. Its checks, the widened `asset_kind_check` and the four
  on the new columns, go in `NOT VALID` and scan no row; a later migration
  validates them.

## v0.1.0-alpha.11 - 2026-12-01

The same code as alpha.10 in an image rebuilt on Alpine's current packages.
Nothing a person sees in Telegram changes; no migrations and no changes on
the host.

### Security

- **OpenSSL, libxml2, expat and Mbed TLS are updated in the image.** The
  weekly scan found high-severity fixes the released image lacked: OpenSSL
  3.5.9-r1 (CVE-2026-95691, CVE-2026-95692, CVE-2026-88823, CVE-2026-107496),
  libxml2 2.13.9-r5 (CVE-2026-86138 to CVE-2026-86144, CVE-2026-11979),
  expat 2.11.0 and Mbed TLS 3.6.8. The image takes them from `apk upgrade` at
  build time; the code is unchanged.
- `main` gets this release, so the weekly scan reads the image production
  runs: alpha.10 never reached `main`, and the scan kept reading alpha.9.

## v0.1.0-alpha.10 - 2026-11-17

The GitHub organization FreshLabDev is now asterfield-dev, and the bot moves
with it. Nothing a person sees in Telegram changes.

### Changed

- **Images are published as `ghcr.io/asterfield-dev/framy`.** The organization
  was renamed, and GitHub Container Registry does not redirect the old name:
  `ghcr.io/freshlabdev/framy` answers 403. Point the deployment's image at the
  new path; every earlier digest is there under it too.
- tg moves from `v0.2.0-alpha.3.0.20261031203103-b5a82887d903` to
  `v0.4.0-alpha.2`, whose module path is `github.com/asterfield-dev/tg`.
  `SendMediaGroup` takes `tg.MediaGroupOptions` instead of a thread id; albums
  are sent as before.
- Links, the module path and the docs point at `github.com/asterfield-dev`.
  Old links still redirect.

## v0.1.0-alpha.9 - 2026-11-16

A fix for several frames on the free Recraft model, and the older Recraft
Flash marked outdated. No migrations and no changes on the host.

### Fixed

- Several frames on Recraft V4.1 Flash V2 paid with your own key were shown
  at $0 each, but on Create framy joined them into one run of n images,
  which the free variant does not take. The run went to the paid route, and
  the site stopped it with "the price is now $0.028 instead of $0" before
  anything was charged. Each frame on a free variant is now a run of its
  own at $0, in the quote and on Create alike.

### Changed

- Recraft V4.1 Flash is outdated by V4.1 Flash V2, its update, and the
  picker shows it among the older variants. Recraft V4.1 stays the model the
  family opens on.

## v0.1.0-alpha.8 - 2026-11-16

Images from words are free and do not count against the 5 a day. New models
from OpenRouter: Recraft V4.1 Flash V2, Seedream 5.5 and MiniMax H3 Image.
No migrations and no changes on the host.

### Added

- An image from words alone goes to `recraft/recraft-v4.1-flash-v2:free`,
  which OpenRouter serves at $0. It takes no run of the free allowance and no
  cent of the day's budget, and there is no cap per person. Telegram uses it
  for `/img` and plain prompts without a photo; the site opens on it while no
  photo is attached and moves to MAI 2.6 Flash when one is, unless you picked
  a model yourself. The aspect ratio is yours to choose. A photo, two results
  or a video go to the paid models as before.
- On your own OpenRouter key the same run goes to the same free variant at $0,
  so free images from words keep working when framy's free requests are used
  up.
- Seedream 5.5 from ByteDance, with a 2K variant.
- MiniMax H3 Image as one model with a Fast switch for H3 Image Highspeed, as
  Wan 3.0 has. Its price before the run is worked out from MiniMax's own
  token examples.

### Changed

- The price line, the preview card in Telegram and the site say
  "free · not counted" for these runs.
- A new fuse, `free_requests`, closes only the free variant when OpenRouter's
  daily requests for free models run out (50 a day below $10 of credits
  bought, 1,000 above), until 00:00 UTC. Images from words then go to MAI and
  count as before. The operator chat is not told about it, and the
  `free_closed` refusal now carries the fuse that closed it.

### Known Limitations

- Tencent HY World 2.1 Panorama stays hidden: OpenRouter gives no price for
  it before the run, and every model framy shows has one.

## v0.1.0-alpha.7 - 2026-11-14

A Go security update and a quieter catalog. No migrations and no changes on
the host.

### Security

- Go moves from 1.27.3 to 1.27.4: a crafted HTTP/1 request could crash the
  server through a race on the `MaxBytesReader` header (GO-2026-6859).

### Removed

- Seedance 1.5 Pro is gone from the overlay. OpenRouter stopped serving it on
  11 November and the catalog disabled it that day, but the leftover overlay
  entry made every hourly sync log `catalog overlay mismatch`.

## v0.1.0-alpha.6 - 2026-11-06

Animated GIFs from GPT Image 2.6 on the site, the Mini App and Telegram,
Gemini Omni 1.2 Flash in place of 1.1, GPT Image 2.6 Flare as the suggested
GPT model, and fixes to the library and to video lengths. No migrations and
no changes on the host.

### Added

- Gemini Omni 1.2 Flash, out on 5 November, on a Gemini key and through
  OpenRouter: videos of 3 to 15 s at a length you choose, so the price is
  exact rather than "up to", 30% below 1.1, and a clip to edit or extend of
  up to 15 s. It takes 1.1's place in the picker; 1.1 is marked as closing
  on 3 December, when Google moves its requests to 1.2.
- Animated GIFs from GPT Image 2.6 on an OpenAI key. GIF under Format
  turns the form into frames (2 to 16, 9 by default) and frame length
  (50 ms to 1 s, 200 ms by default) and shows how long the loop runs,
  with a strip that lights a cell per frame at its pace. With a photo
  attached, one tap animates it. OpenAI publishes no price for a GIF, so the estimate counts
  one still of the same quality and size per frame and says it is an
  estimate; the cost is the usage OpenAI reports. The key's account needs
  OpenAI's GIF preview. OpenRouter takes no frame settings, so there is no
  GIF through it.
- A GIF plays on the stage, in the library and on the whole screen, and a
  button stops it on its first frame. In Telegram it comes as an animation
  in a direct chat, a group, a guest answer and inline mode, several of
  them one by one, and `/img` asks for one under Settings.

### Changed

- GPT Image 2.6 Flare is suggested for an image and for many photos in
  place of 2.5 Flare, and the GPT Image row opens on 2.6. 2.5 stays in the
  row: at low and medium quality it costs a quarter to a third of 2.6.

### Fixed

- The library wrote "null" under its heading once the failed filter was
  turned off, and the settings wrote it in place of the stored files until
  they were known.
- Choosing another kind, the failed filter or a search no longer shows a
  loading line that jumps: the list keeps what is read of it while the
  page comes, and an empty one says it is loading only when the wait is
  long enough to see.
- A model that makes fewer lengths from frames, on a clip or when it goes
  on from its own video offers only those then, and a run that asks for
  another is refused before it starts: Omni 1.2 makes 3 to 10 s in those
  cases, where words go to 15 s. Extending a clip by a set length is priced
  up to the whole clip, which Google may bill.
- The estimate of a video priced in tokens by resolution found no count
  for 4K, written in capitals in the catalog.

## v0.1.0-alpha.5 - 2026-11-06

The review of 5 November, worked through: about 490 findings across the
bot, the site, the Mini App, jobs, prices, storage and deployment. Six
migrations, and changes on the host, below, before this image runs on
either stack.

### Before you deploy

- Each stack reads its database URL from `secrets/database-url` (one line,
  framy_core's URL with its password, uid 101, mode 0400) instead of
  building it from `FRAMY_CORE_PASSWORD`: a variable shows in
  `docker inspect`, a file does not.
- `TRUSTED_PROXIES` is cloudflared's own address on the management
  network, no longer the network's range: any other container in that range
  could write `CF-Connecting-IP`.
- The KEK file must be readable by its owner only (`chmod 400`); one that
  group or others can read stops the start and names the file. Keep it out
  of the host's backup of the stack directory, since the database dumps hold
  the keys it opens.
- The container's own files are read-only, `/metrics` listens on the
  container's loopback only, and the stacks get four CPUs. The Bot API
  directory comes in as the volume `bot-api`, so `docker inspect` no longer
  shows the bot's token in a mount; after a new token, remove
  `framy_bot-api` with the stack down.
- The test bot goes through the local Bot API, as production does.
- Optional: `R2_INCOMING_BUCKET` with a token of its own puts the site's
  clips in a bucket that token alone can write.

### Migrations

The test bot applies them first, and production on alpha.4 keeps running on
them.

- `031_site_press_end.sql`: an index for the DM's sender of site presses.
- `032_session_stack.sql`: a session works only on the stack that made it.
  Every session before it counts as production's, so people signed in on the
  test bot sign in there once more. A release before it reads sessions of
  any stack.
- `033_job_notice_and_index.sql`: a job's notice names the job and nobody,
  since any role on core-postgres can listen; indexes for chat runs that
  point at a file and for the runs of the last month.
- `034_deleted_provider_message.sql`: clears what providers said about runs
  deleted before the code did.
- `035_job_forget.sql`: the jobs of a deleted account stop saying whose they
  were once the free allowance no longer counts them.
- `036_oauth_ticket.sql`: one-time tickets to connect OpenRouter from the
  Mini App.

### Added

- Seed and Leave out (a negative prompt) in the settings, where the model
  takes them: Veo, Kling, Wan and the image models with a seed.
- Connect OpenRouter from the Mini App without signing in again in the
  browser: the Mini App hands the browser a five-minute ticket.
- Sign out everywhere, in the settings.
- The library can show only the runs that did not work, and delete them
  all.
- A picture made goes on as a photo to change or as a video's first frame.
- Google's search suggestions and sources show with a grounded result.
- A visitor picks the language before signing in.
- The operator chat hears a disk past 80% and jobs nothing takes, and
  `/healthz` turns unhealthy when calls to Telegram keep failing.
- `@framyin_bot a fox` in a group framy is in makes a fox; framy greets a
  group it joins.

### Changed

- The bot's button under a preview is Create, as on the site, in every
  language; it was Generate.
- A sign-in lasts 30 days after the last visit, not from the sign-in, and
  signing in again ends the browser's earlier session.
- The Mini App uses Telegram's own feedback: haptics when a run ends, a
  closing confirmation while a run is being set up, the main button's
  progress.
- Prices: FLUX.2 Pro and Max count the references' megapixels, Nano Banana
  counts its inputs, FLUX Video Upscale is priced by creativity and frame
  rate, Seedream 5.0 Pro at 1K costs its base rate, and an "up to" run holds
  the free budget for its top.
- Money and lists follow each language's way of writing them.
- The texts in all 16 languages were reread: one word per thing in each
  language, a run is a generation where the language says so, and French
  has its non-breaking spaces.

### Fixed

- A paid video is no longer lost when its key, River's last attempt, a slow
  copy to R2 or a moment without the database interrupts the check on it;
  pictures kept before a lost ending make the run done, with their cost.
- A second press of Create is a repeat, not a used-up allowance, and a run
  on a key starts at the price the bar shows.
- A result Telegram refuses ends its run instead of being sent again
  forever, and one that went out is not sent twice when its record failed.
- A busy group is paced, and a 429 holds that chat until its wait.
- The site works from the keyboard and a screen reader, in forced colours,
  with less motion and right to left in Arabic, and every control on a touch
  screen is a finger wide.

### Security

- A key pasted into a prompt or a text setting goes nowhere: the run is
  refused before anything keeps it.
- Sessions: the login cookie is signed, a session ended anywhere is refused
  everywhere at once, and a Mini App token ends with the launch it came
  from.
- Storage: no Telegram id in file names, a link to put a clip holds that
  clip and no more, and deleting a run or an account clears what the
  provider said about it and the DM message it went in.
- The release publishes the image CI tested, built from pinned base images,
  and scans its packages.

## v0.1.0-alpha.4 - 2026-11-02

Fixes for what the first two days of alpha.3 showed in production's logs:
a refusal shown as a failure, a group `/start` read after downtime, and a
closed model in the catalog's overlay. No migrations.

### Fixed

- A picture Azure's moderation blocks for MAI Image is a refusal: the
  person reads that the model refused the request, not "try again", which
  would fail the same way. Like any refusal, a free one counts toward the
  daily free pictures.
- A `/start` sent in a group while framy was down is no longer an error when
  framy reads it: Telegram takes an ephemeral answer for 15 seconds only, so
  framy leaves it and the person sends it again.
- Grok Imagine Image Quality is out of the catalog's overlay. xAI shut it
  down on 2 November, and every catalog sync since warned that the overlay
  named a model no source has.

## v0.1.0-alpha.3 - 2026-10-31

Several results from one press, end to end: the site and the Mini App make
frames, each with its own model and settings, the library keeps a press as
one card, and the DM gets it as one album. The site carries framy's mark. No
migrations: production and the test bot take the same image in any order.

### Known Limitations

- The `framy` schema still has no backups (#28).
- Switching the library between All, Images and Videos makes the page jump
  (#51).

### Added

- A press of several frames comes to the DM as one album, in the order of
  its frames, once its last job ended. The caption gives the prompt once and
  numbers the frames by model, so three models on one prompt read as a
  comparison. Videos keep their covers in the album.
- Frames on the site and in the Mini App. Frame, over the stage on a
  computer and over the strip of frames on a phone, adds a result with its
  own model or settings, up to 6 pictures or 4 videos. All sets what every
  frame shares; a frame picked sets only itself and marks what is its own.
  On a phone a swipe in the settings goes to the next frame and the strip
  rolls with it. Create sends the frames as one press, at the price framy
  sums for the paid ones. The results stand in place of their frames, with
  their number and, when the models differ, the model, each with its own
  actions; a frame that failed leaves and the others go on.
- The library shows a press as one card with its pictures together. Its
  viewer goes between the frames, and Again and Edit the prompt bring every
  frame back, a job of several results as that many frames.
- The site carries framy's mark: in the browser tab, on an iPhone's home
  screen, and before the name in the header.

### Changed

- On a phone, files are added in the row under the prompt, for pictures as
  for video, and the plus in the row over the prompt is gone: in video it
  stood beside the slots' own pluses. The settings there are an icon only,
  with the number of frames beside it when there are several.

### Fixed

- On a phone 320 px wide the sign-in button no longer breaks onto two lines
  past its edges: the header shows the mark without the name there, and a
  sign-in line too long for the button ends in an ellipsis.

## v0.1.0-alpha.2 - 2026-10-31

The test bot moves onto production's database, so a person has one history
on both sites, and each bot still works only its own jobs and chats. The
backend for several results from one press comes with it. Deploy production
first; the test bot's stack follows (Breaking).

### Known Limitations

- The `framy` schema still has no backups (#28).
- The site does not send several results from one press yet: the API is
  there, the composer that uses it comes next.

### Changed

- The test bot and production share one database: the `framy` schema in
  core-postgres. A person sees the same history, settings and connected keys
  on framy.ws04.cc and framy-test.ws04.cc, and the free tier's daily budget
  is counted once over both bots instead of once on each.
- Each bot works only its own jobs and tells only its own chats. A job runs
  on the bot whose chat or site started it, and a result made on a site goes
  to the DM from that site's bot. Inline mode, replies to a result, albums
  and Send to Telegram use only what the bot itself sent or saw, since a
  Telegram file id works only for the bot that got it.
- The catalog sync, the currency rates, the sweep of uploads no job took,
  the thumbnails and the operator chat run on production only. The test bot
  shows production's catalog, so a catalog change reaches it with the
  release that takes it to production.

### Added

- `FRAMY_STACK` names the bot when two share one schema: empty for
  production, `test` for the test bot. A stack other than production puts its
  name before its River queues and its Telegram dedupe keys.
- Several results from one press, each with its own model and settings
  (`POST /api/batches`). framy decides how many requests that is: frames
  that are the same run go together, as many as the model makes at once,
  so five pictures where a model makes four at once are two requests, four
  and one. A press is queued whole or not at all, and the history keeps it
  as one run. A quote with `batch: true` says which frames go together and
  what the press costs.

### Breaking

- Migration `029_stack.sql` marks jobs, chat runs and album items with their
  bot and changes the album cache's key. v0.1.0-alpha.1 cannot write the
  album cache after it, so a rollback past this release loses albums sent
  until the next deploy.
- Deploy production first. The test bot's stack then moves onto
  core-postgres: `FRAMY_STACK=test`, `DATABASE_URL` as `framy_core`, the
  network `core_net`, production's KEK in `secrets/kek`, no `R2_PREFIX`
  (`deploy/ws04-test/compose.yaml`). Its own PostgreSQL goes; its data is not
  moved, and the volume stays.
- The test bot runs `dev` and applies its migrations to production's schema
  before production does, so every migration from now on is additive
  (AGENTS.md, Migrations).

### Fixed

- Switching an empty composer from Image to Video no longer flashes the
  hint of the row of files at the left edge of the page, one word to a
  line.

## v0.1.0-alpha.1 - 2026-10-31

The first alpha of framy: images and videos from AI models on the site
https://framy.ws04.cc, in the Telegram Mini App and in chats with
`@framyin_bot`. A few images a day and a video a week are free; everything
else runs on the person's own OpenAI, Gemini or OpenRouter key. Everything
below is written and tested, and most of it has not met real traffic yet.

### Known Limitations

- The `framy` schema has no backups yet: the daily encrypted dump into the
  `framy-backups` bucket is not set up (#28). R2 keeps its own copy of the
  files.
- `/img` in reply to a photo sent before framy joined the group gets no
  photo: the Bot API gives a bot no message it did not see.
- Transparency in HEIF and AVIF photos is lost when they are normalized.

### Added

- The Go service skeleton. Configuration comes from the environment, and any
  secret can instead come from a file named by `NAME_FILE`, as Docker secrets
  do. PostgreSQL is used in the `framy` schema, with migrations embedded in
  the binary. Long polling records every sender, and every group framy is in,
  in `core` through `core.touch`. `Preflight` runs before polling starts.
  `/healthz` reports the version, the database and how fresh polling is.
  SIGTERM stops polling at once, but the updates already taken get up to 15
  seconds to finish, so a `/img` that comes in as framy stops still gets its
  preview instead of a draft cancelled halfway. The HTTP server stops within
  20 seconds.
- `/start` and the family's panels, in the sixteen languages of the family
  and the shape every sibling bot uses (`core/docs/panels.md`): home, help,
  about and the language picker in a direct chat; in a group `/start` is
  ephemeral, so the panel reaches only the one who asked, with the group's
  language for its admins. The language is core's, shared with the other bots:
  a pick writes a manual observation and Follow Telegram withdraws it. The
  command menu and the profile descriptions are published per language at
  start, and a description is written only when it changed.
- The home panel of a direct chat says where the person stands: how many of
  the free images (5 in any 24 hours) and the free video (1 in any 7 days)
  are left, which providers they have connected, their language, and the
  currency prices are shown in. A provider is named with a word beside it
  only when something is wrong with the key (invalid, needs billing, needs
  verification, no credits); no part of a key is ever shown. The currency is
  the person's choice, else the language's (Ukrainian, Belarusian and Polish
  map to UAH, BYN and PLN), else USD, since the bot has no country to go by.
  Each part is read when the panel is drawn, all under a 3-second deadline;
  one that cannot be read is left out and `/start` still answers. A group's
  panel shows none of this. With an https `SITE_URL` the panel gets an Open
  framy button that opens the site as a Mini App, and at start the menu
  button of every direct chat is set to open it, labelled framy. Without
  `SITE_URL`, or with one that is not https (Telegram refuses it), neither is
  set and the menu button is left as it was. The default models are not
  shown yet, since nothing stores them. The text that described the free
  allowance in words is gone from the panel, replaced by the numbers.
- `/metrics` with framy's counters in the Prometheus text format, on its own
  listener (`METRICS_ADDR`, `:9090` by default), apart from the public one.
- The model catalog. Every hour framy reads OpenRouter's public catalogs: the
  image models with the price of every upstream route, the video models, and
  their expiration dates. OpenAI's and Gemini's models are written by hand in
  `catalog/openai.yaml` and `catalog/gemini.yaml`, and `catalog/overlay.yaml`
  joins the offers of one model, so Nano Banana 2.1 comes from Gemini and from
  OpenRouter. The overlay also gives display names, the featured and free
  flags, the effort setting, values not to offer such as OpenAI's `auto`,
  pass-through settings, reference counts, what a model needs from an
  attached video, continuation and the face policy. The video editors and the
  upscaler (Aleph 2, FLUX Video Edit, FLUX Video Upscale) are in the video
  list and run only on an attached video; FLUX Video Edit takes up to 15 s and
  50 MiB. Hidden: models within 14 days of leaving, Google's preview ids,
  wrappers, closed OpenAI models and the talking-head model, which needs a
  voice the composer does not take yet. A model gone
  upstream gets `disabled_at` and comes back when it returns. A failed sync
  changes nothing, and one that would disable more than half of OpenRouter's
  offers is refused. `CATALOG_SYNC_INTERVAL` (`1h`, or `off`) and
  `OPENROUTER_API_BASE` configure it.
- The price estimate. Before a run framy works out its price from the
  catalog's rates and the run's settings: OpenRouter's price lines and video
  SKUs, OpenAI's token formula, Gemini's tokens per size, Seedance's video
  tokens, per-reference charges and Aleph's minimum. Each estimate says
  whether it is exact, about, up to, from, or known only after the run, and
  keeps the rates and quantities it used. It agrees with OpenAI's published
  gpt-image-2 prices and OpenRouter's 16:9 example. The overlay's `price` hints fill in what the rates leave out, and
  every sync logs the price lines the estimate cannot read. MAI counts an
  input image by its size, about 1,100 tokens a megapixel as measured, so an
  edit's estimate includes its photos. Of two video SKUs that fit a run
  equally, one whose rate a broader SKU already has is left out, so Seedance
  with a clip and no sound is no longer dearer than with sound, and Kling
  with sound is exact. A model that takes clips as references bills every
  clip's seconds beside the output's, so the estimate counts them all,
  each rounded up to a hundredth of a second: Wan 3.0 and Hailuo 3 at the
  output's rate, HeyGen at its reference rate, Seedance as video tokens at
  the output's size. Two runs on the test bot showed it: Wan 3.0 with a
  15 s clip cost $0.85 against an estimate of $0.21, HeyGen $0.70 against
  $0.05; both estimates now come within a hundredth of a cent. GPT Image 2
  and 2.5 count an input image in 32 px patches, at most 1,536, as worked
  out on OpenAI's forum, so an edit's estimate includes its photos: a
  1280×853 photo took 1,080 tokens on the test bot, which the estimate had
  left out. Seedance is priced as it bills: at the size it makes (864×496
  at 480p 16:9 on Seedance 2.0, where OpenRouter lists 854×480), 24 frames
  a second and one more, and a reference clip as at least 3 s. Two paid runs
  of Seedance 2.0 Mini, 4 s of 480p with a 2 s and with a 3 s clip, cost
  $0.1485 each where the estimate said $0.121 and $0.141; it now matches
  both to the token. A size the overlay does not list, such as 9:21 or 4K,
  is "about".
- OpenRouter's discounts come off the price. The sync reads them from
  `/api/v1/models/{id}/endpoints`, the only place that carries them, and the
  estimate takes them off the total and keeps the listed price beside it, so
  the composer can show it struck through. On 28 October that is 15% off Wan
  3.0 and 50% off HeyGen Video 1, the free weekly video: framy showed $0.50
  for 5 s of Wan 3.0 at 720p, where OpenRouter charges $0.425. A discount
  that could not be read counts as none, so a bad hour only makes a price
  dearer.
- The job queue, on River in the `framy` schema. A job is a row in
  `framy.job` and a River job, created in one transaction, and it moves
  through draft, queued, running and done, failed, cancelled or expired. The
  rules about money: the mark that a paid request is out is written before the
  request goes, so a run cut short by a crash is never sent again; a
  provider's job id is saved the moment it comes back, so a retry asks
  instead of paying; only a 429 or a 5xx before the run started is retried,
  after the provider's wait. A repeated Telegram update starts nothing, one
  person runs at most two jobs at once and the rest wait in order, and a job
  keeps its estimate next to what the provider charged. A stop waits for runs
  in progress up to `JOBS_STOP_GRACE` (3m30s).
- The OpenRouter adapter for images, on `POST /api/v1/images`. A job sends
  its settings, its pass-through settings under the routes' own options and
  its reference images, and goes only to the routes that take them, the
  cheapest first. What no route takes is refused before the call, so it costs
  nothing. Such a run, in every adapter, fails as `invalid_request` with
  framy's own words, so the site does not show them as the provider's. `usage.cost` becomes the job's actual cost. A moderated prompt ends
  as `moderation` with its reasons, apart from money, key, refused, timeout
  and provider failures, and an error inside a 200 is read too. OpenAI's own
  filter, which OpenRouter passes on as a bare 400, is told apart by its
  words. Only a 429, a
  provider that is down or overloaded, and a connection never made are
  retried. framy's own key for the free allowance is `OPENROUTER_API_KEY`
  (or `OPENROUTER_API_KEY_FILE`).
- The OpenAI adapter for images, for a person's own key. A run is one call:
  `POST /v1/images/generations`, or `/v1/images/edits` when it has reference
  images, which go as the presigned R2 link OpenAI fetches. `quality` is
  always one of the model's levels, `low` to `max`, and never `auto`; `size`
  is a concrete WxH, any size up to 3840 px that OpenAI's rules allow. A run
  framy can tell is wrong is refused before the call, so it costs nothing.
  `safety_identifier` is a hash of the person's id, never the id. A
  `moderation_blocked` answer ends the run as `moderation` with its stage and
  categories, apart from money, key, refused, timeout and provider failures;
  only a 429 for the rate, a 503 and a connection never made are retried. The
  actual cost is the usage tokens times the catalog's rates for text, image
  input and image output.
- The Gemini adapter for images, for a person's own key. Nano Banana 2.1,
  3.1 Flash, 3.1 Flash Lite and 3 Pro run through the Interactions API, with
  `thinking_level` and Google Search grounding, which OpenRouter does not
  pass. References are fetched from their links and sent inline, so no link
  reaches Google, and the run is sent with `store: false`. A block or a
  `NO_IMAGE` answer is a refusal, not a failure, and the model's own words are
  kept for the person. A key from a project without billing (a 429 with
  `limit: 0`) fails at once as `key` with the status `needs_billing` and is
  never retried; a spent prepaid balance and a wrong key are told apart too.
  The actual cost is the usage tokens times the catalog's rates.
- Gemini Omni 1.1 Flash on a person's Gemini key, as a background
  interaction: video from words, from a start frame or from a start and an
  end frame (named in the prompt with `<FIRST_FRAME>` and `<LAST_FRAME>`),
  from up to 6 reference images, and from a source video of up to 10 s to
  edit or extend, every file sent inline. The interaction's id is saved
  before the first poll, so a retry never pays twice, and a poll every 30 s
  finishes the run. A video Google leaves as a file is downloaded with the
  key from the adapter's own base, never from the link in the answer. A
  background run needs `store: true`, so Google keeps it, for 55 days on a
  paid project; images still go with `store: false`. `previous_interaction_id`
  continues an earlier run when a run's settings carry it. A video may be at
  most 128 MiB, as on OpenRouter. A run that ends without a video says why
  and keeps what Google billed. Extending a clip is priced up to the
  source's length plus 10 s, since the whole result may be billed.
- More of Nano Banana on the Gemini key: Google Image Search grounding on
  2.1 and 3.1 Flash (`image_search`, beside web search or alone), PNG or
  JPEG output (`output_format`), the detail each input is read at
  (`media_resolution`, low to ultra high), and one video of up to 60 s as an
  input to 2.1, 3.1 Flash and Lite. A grounded run keeps what Google's terms
  ask to show with it, the Search Suggestions, with the queries and the
  cited pages (migration 016, `job.grounding`), and `GET /api/jobs/{id}`
  gives them as `grounding`. `/img` never turns search on, since a Telegram
  message cannot show them. Google's charge for search queries past its
  monthly allowance is in neither the estimate nor the cost. The actual cost
  is read by modality now, so thinking, tool use and a video input are each
  priced at their own rate.
- The free allowance: 5 images in any 24 hours and 1 video in any 7 days per
  Telegram user id, across every surface, counted from the job table. Free
  runs go through framy's own OpenRouter key with fixed settings: MAI 2.6
  Flash with one result, FLUX.3 Klein at 1K for albums of more than 5 photos,
  and the weekly video models. Any other model, setting or number of files is
  refused. A failed run does not count; a run refused for its content does.
  The check and the insert are one transaction under a lock per person and
  one for the budget, so two requests at once cannot both take the last slot.
  Two fuses close the tier for everyone: a budget of `FREE_DAILY_BUDGET_USD`
  ($1 by default) a day, until 00:00 UTC, and the limit on framy's OpenRouter
  key, read every minute from `GET /api/v1/key`. A free run that fails for
  lack of money pauses the tier for 15 minutes. The operator chat is told
  once a day per fuse. A refusal is a typed error that says when the slot
  frees up or until when the tier is closed, for the bot and the site to
  word. A message from the bot says the date and the time of the next free
  image or video, which Telegram shows in the reader's own time zone; an
  alert under a button, which takes no formatting, says how long until it.
- Provider keys that people paste in: OpenAI, Gemini and OpenRouter. A key is
  checked with the provider when it is saved (the list of models, which costs
  nothing) and kept only encrypted: a new data key for every record,
  AES-256-GCM with the person, the provider and the connection as associated
  data, and the data key wrapped by a key-encryption key read from a file
  (`FRAMY_KEK_FILE`), apart from the database and its backups. A new line in
  that file starts a rotation at the next start: only the data keys are
  rewrapped, the encrypted keys stay as they are. A connection shows its last
  four characters and a status: valid, verified, needs billing, needs
  verification, no credits or invalid. The list of models cannot tell the
  last three apart from a key that works, so those are set by what a run
  shows. A run on OpenRouter, OpenAI or Gemini pays from the person's own
  connection and never falls back to framy's key.
- A key pasted into a direct chat is deleted at once and the bot says that
  keys go in the settings, in all sixteen languages. A key pasted in by
  editing a message already sent is deleted the same way. If Telegram
  refuses the delete, the bot says the message stayed.
- Storage in Cloudflare R2. A photo a person brings goes through one ffmpeg
  subprocess: its format is read from its bytes (JPEG, PNG, WebP, HEIC,
  AVIF), its size from its header, so anything above 64 MP is refused before
  it is decoded, and ffmpeg reads only local files under a name framy picks.
  It joins the tiles of an iPhone HEIC, turns the picture by its orientation,
  drops EXIF and GPS, converts Display P3 to sRGB and brings the long side
  down to 2048 px, keeping PNG for a picture with alpha. Results are copied
  into the bucket the moment a run ends, so they outlive the provider's link,
  and a result fetched from a link goes only to public addresses. Inputs go
  to providers as presigned links that live 15 minutes; an input deleted
  before the run fails the job as `storage` before anything is paid, a job
  takes only its owner's files, and a provider's error that echoes a link
  is stored and logged without it. Deleting a file removes its object and
  its row. The host keeps working files only while their work lasts, and
  stray ones are swept every hour. The operator chat hears each time the
  bucket passes another 10 GB. `R2_ACCOUNT_ID` (or `R2_ENDPOINT`),
  `R2_BUCKET`, `R2_ACCESS_KEY_ID` and `R2_SECRET_ACCESS_KEY` (both also as
  `_FILE`), `WORK_DIR` and `OPERATOR_CHAT_ID` configure it; the image ships
  ffmpeg 8.1. `go test -tags r2live ./internal/r2` checks the real buckets
  and their token by hand.
- Prices in the person's currency: USD, UAH, EUR, PLN or BYN. Rates come
  from the NBU every day, and the next day's after 15:35 Kyiv, with
  `fawazahmed0/currency-api` behind it and for BYN, which the NBU does not
  list; when both fail the last saved rate stays. The sync asks only when the
  saved rates are behind, so a restart costs no request. Days missed while
  framy was down, weekends included, are read by date from both sources, up
  to 31 days back, so a price never falls back to an older day's rate. The
  default currency
  comes from the country on the site and from the language in the bot, and a
  person's choice is kept in `profile`. An amount is written the way the
  person's language writes it and never rounds down, with the rate's date
  beside it, and a job keeps the rate its price was shown with. `FX_SYNC=off`
  stops the sync.
- The pictures framy puts in a chat before and instead of a result, drawn on
  the CPU without a browser: the album preview, where the photos (one to ten),
  numbered 1 to N, float together over a soft shadow and never leave their
  places; the loop shown while a job runs, where a halftone of dots keeps
  turning from one figure into the next (a blob, a wave, a heart, mountains
  with a sun, a flower, a crescent); and a card for a job that failed, with
  the bot's line beside the cross in the person's language. All three are
  1280×720, 16:9, so a chat shows them as wide as a video. The loops are
  H.264 with no sound track, which Telegram plays as animations, and each
  ends on its own first frame, so they have no seam. A ten-photo album
  renders in under a second and is about 140 KB; the loop takes 0.6 s and
  530 KB. The loop and the cards are kept on disk under a key that changes
  with the design, so each is drawn and uploaded once. The card has no line
  in Chinese, Japanese and Arabic, whose letters the bundled fonts lack.
- The public listener's foundation, in `internal/web`: the site, the API, the
  event streams, the OAuth callbacks and the providers' webhooks all register
  on one server that gives them the same rules. Every HTML response carries
  one CSP that lets only Telegram Web frame the site and lets files in and out
  of the R2 endpoint; there is no X-Frame-Options, and nosniff, no-referrer,
  COOP same-origin and HSTS go on every response. A POST from another site is
  refused (`http.CrossOriginProtection`), except under `/hooks/`. `/api`,
  `/auth`, `/oauth`, `/events` and `/hooks` are never stored; only a hashed
  file under `/assets/` is cached for a year; a person's page is never
  `public`. Cloudflare Free allows one rate-limit rule, so the limits are in
  the service: a bucket per address and per signed-in person, stricter
  for sign-in, uploads and job creation, answering 429 with `Retry-After`.
  The visitor's address is read from `CF-Connecting-IP` only when the request
  comes from `TRUSTED_PROXIES`, the addresses cloudflared connects from. An
  event stream or a slow upload asks for longer deadlines per route.
- The site and the Mini App, first two stages, at `/`. A person signs in
  with Telegram on the site, or is signed in by the Mini App itself, and
  makes an image or a video from a prompt and photos: the kind, the model
  with its variants, the way to pay (the free allowance or a key), the
  settings the model has, and the price of exactly that run, which follows
  every choice. A model's `size` is a choice only where it is the one way to
  set the shape and the resolution, as on GPT Image; a video model that lists
  it beside its own ratio and resolution shows one row of each and runs
  without it. Fast mode is the site's own switch: on, the run goes to the
  model's fast mode (Wan 3.0 Prime for Wan 3.0). The model picker shows
  recommendations, the families by maker or by price with the cheapest way
  to run each, and a detail card. Every maker in the catalog has its mark;
  HeyGen's, Sourceful's and TBC's come from the makers' own sites.
  Create starts the run and the stage follows it live over the event stream
  (polling every 5 seconds when too many streams are open) until the result
  shows. On a phone the composer is a dock at the bottom and the settings
  open in a sheet; in Telegram, its main and back buttons stand in for ours.
  The page paints a skeleton at once and fetches the catalog and the person
  in its first line, the rest arrives as one script and one stylesheet of
  hashed names, and nothing comes from outside but Telegram's script. All
  the lines are in the sixteen languages. The editor of a result comes next.
- The site's stage, third stage: what happens when a run gives no result.
  A failed job says why in the person's words for each `error.class`,
  what came of the money (a run on the person's key that cost nothing shows
  its price as 0, one the provider may have charged says up to how much, a
  free one says the free run came back), and offers what helps: try again,
  edit the prompt, top up the key, or run a free run on the person's own
  key. The provider's own words show, small on the frame under its label,
  only for a refusal by its rules, a request it did not accept, or its
  failure, as its message without framy's prefixes or the JSON around it.
  A model that takes no real people (Seedance) or no children (Veo, Gemini
  Omni) says so in the picker's card and under the files before the run,
  and when the provider refuses a file for a person in it, the stage says
  "A person in the clip" or "in the photo" and offers another model. A
  refused sound (`sound`) says "Sound refused", costs nothing, and offers
  Try without sound, the same run with the sound off. A run
  framy did not send (`invalid_request`) and a setting the server refused
  before any job (`unknown_setting`) say "Not sent" and to reload the page.
  A job that
  waits for a retry counts down to `retry_at`, and one still in the queue can
  be cancelled; one already running says it cannot be stopped. A press the
  server refused before any job (a higher price, the free allowance used up
  or paused, files that do not fit, a clip too long) says so with the next
  step, such as "Create for" the new price. The page tells when it lost and
  regained its connection, and marks a run it reads every 5 seconds instead
  of the stream. A result has Again, Edit the prompt, Continue for a video
  (on the same model where it goes on, else from its last frame, which the
  composer marks with Continue's icon and prices with the frame in it) and a
  copy button for the prompt. A run that went on from a last frame shows,
  saves and sends the clip joined to it, everywhere the site shows a result,
  and saves its new part on its own with New part; Continue then takes the
  last frame of the whole clip. A video plays in the site's own player, the
  same in every browser and in the Mini App: play, a bar to seek on, the
  time, the sound and the whole screen, and on a joined clip the bar is cut
  into its parts with the one playing standing taller. In the Mini App it
  also has Share, which opens Telegram's chat picker with the result; one
  Telegram will not take says to download it instead.
- A video is made from its slots on the site: Start, End once Start holds a
  picture, and References for pictures and clips. Frames go alone, first,
  with `frame_images` naming them, so a picture is never sent as a
  reference by mistake. The picker and the variants leave out the models
  that cannot take what is in the slots (a last frame hides the models with
  no last frame), and a model that cannot take it gives way to the nearest
  one that can. Gemini Omni says the model picks the length, and the wait
  shows how long it has gone, never a percentage.
- References on the site take sounds: MP3, WAV, Ogg, FLAC, AAC or M4A, up
  as a clip goes, within the model's count, length and size. A sound
  goes on a key, since a free run takes none, and hides the models that
  take no sound.
- When the free pictures or the week's video are used up, the site says the
  date and the time of the next free one in the browser's time zone, on the
  refusal and under Generate, instead of how long until it.
- The stage shows every state of a run as a halftone of dots in the frame,
  as the bot's previews do: the bot's generating loop while the job runs,
  and a figure of its own for the start, the queue, a wait with what is left
  of it, photos going up, a clip filling up as it uploads, the film running
  while framy takes or cuts it, and each reason a run gave nothing (refused
  by the rules, no money, the key, too long, interrupted, no answer, files
  that do not fit, cancelled). The dots flow from one figure to the next,
  dim and stop while the page has lost framy, and stay still with reduced
  motion. A result shows through the dots as they swell until they touch,
  then settles in sharp. It is one canvas at 30 frames a second, and no task
  holds the main thread over 50 ms on the slowed CPU of the browser tests.
- Clips on the site. A clip is added like a photo, turns the composer to
  video and to a model that takes one, and shows its length; one longer than
  the model takes, or than a free run takes, opens an editor that picks the
  part, frame by frame, with a timeline of its frames. On Create the clip goes straight to the bucket by a
  presigned PUT with its progress shown, framy takes it or cuts the part, and
  a clip framy keeps already is only cut. A clip over a minute, a file that is
  not a video, or a format framy cannot read is refused with a line that says
  so; a clip only too long keeps its upload for a part.
- Settings on the site and in the Mini App, behind the account button at
  the top and, in the Mini App, Telegram's Settings button. OpenRouter
  connects through its own sign-in; in the Mini App that opens in the
  browser, and the sheet reads the account again when the person comes back.
  A key for OpenRouter, OpenAI or AI Studio (Google's, for Gemini; the site
  names the provider AI Studio, where the key is made) can be pasted
  instead: the field
  refuses what cannot be a key before anything is sent, framy checks the key
  with the provider, and the sheet says what the provider answered (a wrong
  or revoked key, a key that may not list the models, or no answer, with a
  10-second countdown before the next try). A connected key shows only its
  last 4 characters and what its last run showed (it works, the account is
  out of money, billing is off, the organization needs verifying, the
  provider no longer accepts it), with Check, Paste again and Disconnect;
  after a disconnect the sheet links to the provider's page to revoke the key
  there. The composer's step that needs a key, and a run refused for a
  missing or dead key, open that key's form. Under a key, what framy's runs
  on it cost by the provider's bill, in all and over 30 days. The sheet also
  shows the free runs left with when the next one comes; the models Create
  opens on, for pictures and for videos, chosen in the model picker, which
  goes back to the settings, or left to framy's choice; whether the site's
  results also come to the chat with framy; the currency prices show in (USD,
  UAH, EUR, PLN or BYN at the day's rate); framy's language, shared with the
  family's bots, Automatic until the person picks one in framy (the page
  reloads in it and keeps the prompt); how many files are stored; and
  sign-out. Deleting the account asks first and says that
  runs, files and keys go, on the site and in Telegram; runs still waiting
  can be cancelled from there, and a deletion that stopped halfway goes on
  with one more press.
- The library and the viewer, on the site and in the Mini App. Two tabs at
  the top switch between Create and the library, and on the site the
  address follows: `/library`, and `/r/<id>` for one run, which opens only
  for its owner. The library shows every run, newest first and by day, made
  on the site or in Telegram, with its cover, prompt, model and cost; a run
  still going shows its state and is read again every 5 seconds until it
  ends. It filters to images or videos, finds runs by a word of the prompt,
  and loads the next 30 as the end comes near. A run made by guest mode says
  so on its tile. The viewer shows the result (each one, for a run that made
  several), the settings, what it cost, the files it started from, and when
  and where it was made (the site, the Mini App, the chat with framy, a group
  or guest mode); the arrow keys go to the next and previous run. A result
  opens on the whole screen, where a swipe or the arrows go between the
  results of the run. Again runs it once more with the photos and clip framy
  still keeps, at today's price, which shows on the button before the press.
  Download, Edit the prompt, Continue and, in the Mini App, Share work as on
  the stage. Delete is there once a run has ended; it asks first, says that
  what the bot already sent to chats stays, and for a free run that the free
  run does not come back. When framy could not delete the files, the run
  stays and a second press carries on. In the Mini App, Telegram's back
  button closes the whole screen, then the viewer, then goes back to the
  composer.
- Sign-in, in `internal/auth`. On the site it is Telegram Login, Telegram's
  OpenID Connect with PKCE: framy checks the id token's signature, issuer,
  audience, expiry, nonce and state, and takes the account from the `id`
  claim, the same number a bot update carries. The session is framy's own,
  since Telegram gives no refresh token: a `__Host-` cookie that lasts 30
  days from sign-in, with only its hash in the database. A refused sign-in
  returns to `/?sign_in=cancelled`, `expired` or `failed`. In the Mini App
  `POST /auth/miniapp` checks `initData` (at most an hour old) and answers
  with a bearer token for an hour, because cookies in the Telegram Web frame
  are unreliable. It has a rate limit of its own, 120 a minute per address,
  since everyone who opens the Mini App calls it and a carrier puts many of
  them behind one address. Every sign-in keeps the name and photo Telegram
  gave (migration 012), since framy may not read names from `core`; the
  photo stays Telegram's link, and only links on `t.me` and Telegram's CDN
  are kept, the only Telegram hosts the CSP lets images come from. Sign out ends one
  session; sign out everywhere ends all of a person's sessions and tokens. The per-person rate limits now count the
  signed-in person. Without `TELEGRAM_LOGIN_CLIENT_ID` and
  `TELEGRAM_LOGIN_CLIENT_SECRET` the site's sign-in answers 503 and the rest
  runs.
- Connect OpenRouter, the way in for people without a key to paste:
  OpenRouter's OAuth with PKCE (S256). `GET /oauth/openrouter/start` sends a
  signed-in person to OpenRouter (anyone else signs in first and comes back);
  the callback checks a `__Host-` cookie against the state, so a flow can be
  finished only in the browser that started it, by the same person, within
  ten minutes, and once. The key OpenRouter issues is checked and encrypted
  like a pasted one. Every outcome returns to
  `/?connect=openrouter&result=connected`, `cancelled`, `expired`, `signin`,
  `refused` or `unavailable`; the code, the verifier and the key are in no
  URL, log line or error. It needs `SITE_URL` and the KEK.
- The job API the site and the Mini App will use, in `internal/api`, for
  the signed-in person. `GET /api/me` says who is signed in: the name and
  photo of the last sign-in, the language, and the currency prices are shown
  in. `POST /api/uploads` takes one photo through the storage pipeline. `POST /api/jobs` starts a job and answers 202 at once
  with its price in the person's currency; a required `Idempotency-Key`
  makes a repeated request return the same job. `GET /api/jobs/{id}` shows a
  job to its owner only, and `GET /api/jobs/{id}/events` follows it over
  SSE: the state now, then every change, a ping every 15 s, a resume from
  `Last-Event-ID`, at most three streams per person. No request waits for a
  generation, so Cloudflare's 125-second limit never cuts one. Changes come
  from triggers on the job row (`pg_notify`), so every path that changes a
  job is announced and a rolled-back change is not.
- What the composer needs before Generate. `GET /api/catalog` lists every
  model and offer with its parameters and the free allowance's locked
  settings, for anyone. `POST /api/quote` prices up to 200 runs at once with
  the estimate `POST /api/jobs` keeps, files still in the browser included,
  and for a signed-in person says what would stop each run: no connection,
  the free limit and when it frees up, the tier closed. `GET /api/me` now
  lists the person's connections (last four characters, status) and what is
  left of the free allowance. `POST /api/jobs` takes the price the person
  saw and refuses with 409 `price_changed` when the run would now show a
  higher one. A free video from a start frame started on the site names the
  frame, as the chat does, instead of being refused by the allowance, and a
  setting may be a short list such as `frame_images`.
- What the site's History and Settings need. `GET /api/jobs` is the
  history, newest first, by kind and by a part of the prompt, in pages of up
  to 100 with the links of every file signed in one read; each job now
  carries its model, prompt, settings, surface and inputs. `DELETE
  /api/jobs/{id}` deletes a job that ended with its results and the uploads
  no other job takes, and `POST /api/jobs/{id}/cancel` stops one that is
  still queued. `PUT`, `DELETE` and `POST .../check` on
  `/api/connections/{provider}` save, delete and re-check a key, and say
  plainly why a key was refused. `PATCH /api/me` sets the currency and the
  language or puts them back to the default, and `GET /api/me` tells how
  many files and bytes framy keeps for the person. `DELETE /api/me` deletes
  the account: every file, the keys, the prompts and results, the profile,
  and last every session; a failure half way leaves what is left to a
  second try. A deleted job keeps a cleared row (migration 017), so
  deleting a run, or the account, does not give free runs back.
- The model picker's shape comes from `catalog/overlay.yaml`, so a new model
  needs no code: families with their generations and tiers, the variant a
  family opens on, outdated variants worked out from newer generations,
  Wan 3.0 Prime as the fast switch of Wan 3.0 instead of a model of its own,
  suggestions for an image, an album, a video and a video edit, one name per
  maker, and display names for Kling and Hailuo. A variant's note is
  interface text in all sixteen languages. `GET /api/catalog` carries all of
  it.
- One rule picks the value of a setting nobody chose (`catalog.Defaults`):
  the shape of the attached photo, 1K or 720p, 5 seconds, medium quality.
  The catalog lists the defaults, a quote prices them, and a run on a key
  goes with them, so what is priced is what is sent. A setting some upstream
  of OpenRouter would not take keeps the provider's default, since sending
  it would narrow the upstreams that may run it.
- What a run may attach, per offer. `GET /api/catalog` gives every offer its
  `inputs`: how many images, and of them how many references and how many
  start and end frames; how many videos and sounds, each with its role (a
  reference, or the source an editor works on), the length of one clip and
  of all of them together, and the largest file; and how many files in all.
  A count is set in the overlay only where OpenRouter lists that kind of
  input for the model and the maker publishes the number: Seedance 2.x, Wan
  3.0, Hailuo 3, HeyGen Video 1, Grok Imagine Video 1.0, HappyHorse, and
  Seedream 5.0 capped at the 10 BytePlus takes. A quote or a job with more,
  or with frames and references together, which OpenRouter would drop, is
  refused with 422 `wrong_inputs` and the offer's `inputs`. A photo sent to
  a video model that takes no references goes as its start frame. A setting
  the offer does not have, such as `fast` on Wan 3.0, is refused with 422
  `unknown_setting` and its name, before a job exists.
- A model its maker deprecated says so: `deprecated`, `shuts_down` and
  `successor` in the catalog, from `deprecated` in the overlay. Its family
  opens on the successor and counts it outdated, and it is hidden 14 days
  before its shutdown day. A variant's `keep` stops a newer generation from
  outdating it while it still does what the newer one does not: Seedance
  2.0 makes 1080p and 4K, Grok Imagine Video 1.0 takes 7 reference images
  where 1.5 takes a start frame, and Qwen Image 2.1 Pro came out after Qwen
  Image 3. Marked on 28 October: Gemini 3.1 Flash Image, MAI-Image-2.5 and 2.5
  Pro, Grok Imagine Image Quality (2 November), Veo 3.1 and its Fast and
  Lite, Seedance 1.5 Pro (11 November). Seedance 2.0 Mini takes Veo 3.1
  Fast's place among the video suggestions.
- The catalog checked against every maker's documentation on 28 October.
  FLUX Video Upscale's `creativity` is 0 or 1, as BFL takes it, where the
  default was 0.5, which BFL refuses. HY Image's price is known: Tencent
  counts 15,000 tokens an image up to 2K and 20,000 at 4K. The first 2
  reference images of HeyGen Video and the first 5 of Hailuo H3 are free,
  as OpenRouter's pages say, so 5 s of HeyGen at 768p with two references
  is $0.50 before the discount, not $0.58 (`price.free_images` in the
  overlay). Riverflow 2 Fast
  offers no 4K, Kling Video O1 is hidden as it costs what Kling 3.0 Pro
  costs and does less through OpenRouter, Krea 2 opens on Medium, Aleph 2
  takes a source of 2 to 30 s, FLUX Video Edit of at least 0.7 s and FLUX
  Video Upscale of up to 20 s and 50 MiB, and Nano Banana 2 Lite on the
  Gemini key takes all 14 aspect ratios. `docs/research/makers.md` lists
  what each maker's own API offers beyond OpenRouter, for the direct ports
  to come.
- Riverflow 2.6 Pro, out on 29 October, opens the Riverflow family in place
  of 2.5 Pro, which is now outdated, at the same price. TBC's mischief 1, an
  image-to-video model out on 30 October, from $0.005 a second, runs only
  from a photo: `references.frame_required` in the overlay makes a run need a
  start frame, and the picker dims the model until a photo is attached.
- Video through OpenRouter (`POST /api/v1/videos`), with start and end
  frames and references sent as presigned links. The provider's job id is
  saved before the first poll, so a retry never pays twice; results are
  downloaded with the key from `/videos/{id}/content`, never from links in
  the answer. A poll every 30 s finishes every video. With `HOOK_PATH_SECRET`
  set and an https `SITE_URL`, a request also carries a webhook address with
  a path nobody can guess, and the webhook only brings the next poll
  forward: it never carries a result. On framy's own key its signature is
  checked when `OPENROUTER_WEBHOOK_SECRET` is set, and a repeated delivery
  does nothing twice. A finished video may be at most 128 MiB, since it is
  held in memory while it is copied to R2. The poll that downloads it gets
  5 minutes and the copy 3 more, where an image's call keeps its 3, so a
  large clip on a slow link is not cut off after it was paid. The free video
  plans (HeyGen, Grok Lite, FLUX Video Edit) run through it. Checked through
  the tunnel: a video finishes through the webhook on a person's OAuth key
  and, with a checked signature, on framy's own key; a forged signature or
  none is refused with 401.
- framy names itself to OpenRouter as `https://t.me/framyin_bot` (HTTP-Referer)
  and `framy` (X-Title) from every stack, so OpenRouter's activity and app
  pages point at the bot, not at this repository.
- The album cache that `/img` in reply to one photo of an album reads.
  Telegram sends every photo of an album as a message of its own, and a reply
  names only one, so framy keeps the photos, videos and image or video
  documents of the albums it sees (migration 013, table `album_item`): where
  they are and the ids Telegram needs to hand each file over again, never the
  text or the caption. A DM is always seen whole. A group is seen only while
  framy is an admin, which needs no right at all, so privacy mode stays on.
  Items are deleted 48 hours after framy first saw them, checked every hour.
  `Bot.Album` returns an album once no new photo has come for 1.5 s, at most
  a cap the caller sets, and `Bot.SeesEveryMessage` asks Telegram on every
  call whether framy is an admin of the chat, so the preview can say how much
  of the album it took. framy now also asks Telegram for `edited_message`,
  since an edit can swap the photo of an item.
- `/img` in groups and DMs, the first way to make an image from Telegram.
  `/img a prompt` alone makes one from scratch; in reply to a photo, an image
  document or a photo of an album, or as the caption of one's own photos, it
  edits them, up to 10 photos. framy answers the command with a preview
  card: the photos it takes, numbered, or the shape of the result; the maker
  and the model; the settings; and the price, as what is left of the free
  allowance or the estimate on the person's key. The caption is the prompt
  and what was left out. Nothing runs until the
  requester presses Generate, and No deletes the preview. Generate turns the
  preview into the generating loop, with the elapsed time in the caption and
  a Stop button; a result ready within 25 s replaces the loop in place, a
  slower one comes as a reply, and a failed run becomes a card that names the
  reason. Only the requester can press the buttons. A run is paid from the
  free allowance first (MAI Image 2.6 Flash up to 5 photos, FLUX.3 Klein up
  to 10) and from the person's own
  OpenRouter key when the allowance is used up or paused. framy keeps every
  run in `chat_run` (migration 014), so a restart picks it up where it was.
  `/edit` is in the group menu for video and answers that video in chats is
  not open yet.
- A provider's refusal of a real person in a photo or a clip is its own
  error class, `faces`: Seedance on BytePlus answers so through OpenRouter.
  The chat says the model does not take real people and to try another
  model, in all sixteen languages, instead of "the model could not make it".
  A failed job's `error.message` is now the provider's own words, without
  framy's prefixes, the JSON OpenRouter wraps them in and the request id;
  the whole line stays in the job's error for the logs (migration 023).
- A provider's refusal of the sound a model made is its own error class,
  `sound`: Seedance 2.0 Mini with sound on failed with "the output audio may
  be related to copyright restrictions" and was not billed, and the same
  run without sound went through. The chat says to turn sound off and try
  again, in all sixteen languages, instead of "the model could not make
  it". Neither `faces` nor `sound` is recorded against the person's key any
  more, since neither says anything about it.
- The chat preview is a rich message: the card on top, the prompt quoted
  under it, then Model and Settings as sections that open in place, and
  Generate and No below. Model lists every model of the run's kind the way
  the site's picker does: makers A to Z, each under its name, a maker's
  families in the catalog's order and a family's variants strongest first,
  one button a model with what it would cost the run. No suggestions. A
  model the run cannot take stays in its place, disabled, with the reason:
  it needs a photo, takes none or fewer, needs a clip, or needs a key the
  person has not connected. Vector models are left to the site, since
  Telegram shows an SVG as a file. Settings, on the person's key, are the
  composer's first ones with the model's values: the shape, the resolution,
  the quality and the background, up to 4 results, a video's length and
  sound, and the size where a model has neither shape nor resolution. A
  video from a photo now picks its model and settings the same way, with the
  photo as its first frame where the model takes frames, and a model on the
  key starts from the site's defaults. A pick revises the draft and redraws
  the message; after a setting the settings stay open. Generate says what a
  run on the key costs. A preview already sent as a photo keeps its Model
  and Settings buttons until it expires, and so does a guest run. When framy
  is an admin of the group, or the command was ephemeral, the preview goes
  to the requester alone, and Generate posts the loop for the chat.
  Migration 015 keeps where the preview and the panel are.
- An upload that no job took within an hour is deleted, object and row,
  checked at start and every hour. The site will upload on Generate and the
  chat uploads right before its draft, so such a file is left from a
  failure. A file a job took, a cancelled draft's included, stays until the
  person deletes it. A job that tries to take a file at the moment the sweep
  deletes it is refused as if the file were not the person's.
- `R2_PREFIX` puts every object of a test bot under its own prefix, such as
  `test/`, so it can share the bucket without writing where production
  does. `deploy/ws04-test/compose.yaml` is the test bot's stack on ws04: its
  own PostgreSQL with the core stand-in, and the image built on the host
  from a commit of `dev` until there is a release. It pays the free
  allowance with the production key and counts its own budget, so it is
  stopped when nobody tests. Its site is `https://framy-test.ws04.cc`,
  through the ws04 Cloudflare tunnel, with no port published on the host.
  It checks webhook signatures with the signing secret of the OpenRouter
  workspace the production key belongs to.
- A free run that fails on framy's own OpenRouter key says the model could
  not make it, instead of blaming the person's key.
- `/img` is off, and the log says why, when there is no R2 bucket or ffmpeg
  lacks libx264. The loops and cards are kept in `ANIM_CACHE_DIR` (by default
  `framy-anim` in the system temp directory), outside `WORK_DIR`, which is
  swept every hour.
- Clips from the site, and videos that go on. `POST /api/videos/uploads`
  gives a presigned PUT into `incoming/` for one clip of up to 512 MiB, past
  Cloudflare's 100 MB per request; `POST /api/videos` then takes it, or cuts
  a part of a clip framy keeps, as a task the client polls at
  `GET /api/videos/{task}`, since encoding can outlast Cloudflare's 100 s.
  A clip is only remuxed when it is H.264 yuv420p up to 1920 px, 60 fps and
  10 Mbit/s with AAC or no sound, and encoded again otherwise; HDR comes to
  BT.709, a rotated clip comes upright, and its metadata, location included,
  goes. Its length, frame rate and sound are kept with the file (migration
  018), for uploads and for the videos providers make, so a run on a clip is
  checked and priced by what framy read, not by the browser. Until 31
  October a provider's video kept its length and frame rate in whole
  seconds and frames, cut down, and an upload its frame rate: 5.04 s was
  kept as 5, so a run on that clip was priced a little low.
  `POST /api/files/{id}/last-frame` keeps a clip's last frame as a photo, the
  frame before a fade when the last one is flat. A run names the job it
  continues with `continues`: framy fills `previous_job_id` or Omni's
  `previous_interaction_id` from that job, only the person's own finished
  job on the same model and provider, on their key, and prices the whole
  clip. A client that sends either setting itself is refused. The free edit
  on FLUX Video Edit now takes a clip of up to 5 s only, checked from the
  stored length in the queue's transaction.
- Continue joins the clips. A run that starts from a clip's last frame
  keeps its own video as the result and, beside it, the clip up to that
  frame with the new video after it, as one file: `joined` in the job, with
  its own link, download (`framy-<job>-joined.mp4`) and thumbnail. The two
  parts take the larger size and the higher frame rate, a part without
  sound gets silence, and the new video's first frame, which repeats the
  frame it started from, is dropped. Continuing the joined clip adds to all
  of it, up to 180 s, and `segments` says where each part begins, for the
  player to mark (migration 027). A join that fails leaves the run's video as it is.
  The frame remembers its clip (migration 026). Omni's own continuation is
  not joined, since its video may already hold the earlier one. A joined run
  made on the site goes to the DM as the joined clip, not as the new part
  alone; the chat run keeps which file its message is (migration 028), so
  Send to Telegram does not send the new part as the joined clip.
- Sounds as references. `POST /api/videos/uploads` and `POST /api/videos`
  take a sound the way they take a clip: an MP3, WAV, Ogg, FLAC, AAC, or an
  M4A or WebM with no picture. An MP3 is kept as it came without its tags,
  anything else and any cut part as a 16-bit WAV at 48 kHz, in stereo at
  most. A run and a quote take a sound where the model's `inputs.audio`
  does, and refuse one of unknown length. No rate names a reference sound
  and no bill with one has been seen, so such a price is "about".
- `typical_seconds` of an offer in `GET /api/catalog`: the median time from
  queued to done of its runs that went well in the last 30 days, rounded
  up, once there are at least 5, for the wait on the site.
- `/edit` in a chat. In reply to a video, a GIF, a round video or a video
  document, or as the caption of one's own video, it edits the clip on FLUX
  Video Edit: the week's free video first, then the person's OpenRouter key.
  The free run takes the first 5 s of a longer clip and a run on the key up
  to 15 s, and the preview says so before Generate, so nothing is cut
  unseen. The preview card shows the clip's first frame and its length, with
  Generate and No. The result is remuxed with its index at the front and
  comes as a video Telegram streams, as a reply that notifies, and the loop
  goes. The week's limit is said in days and hours, and a refusal
  downloads nothing. `/img` on a video and `/edit` on a photo point to the
  other command, and the command menu calls `/edit` "Change a video".
- The length of a clip in chat is the person's choice. The free preview of a
  clip over 5 s offers all of it on the person's key, or the first 15 s past
  what FLUX Video Edit takes, marked 🔑 while no key is connected; the
  preview on the key offers the free 5 s back while the week's video is
  left. framy reads the clip from Telegram again for that, since only the
  part a run takes is kept (migration 019), and a draft's files can now be
  replaced in a revision, checked by the free allowance like new ones.
- Make a video and Make an image on a chat preview. A run of a prompt and at
  most one photo turns into the week's free video, HeyGen at 5 s and 768p
  (Grok Imagine Video Lite while the catalog lacks HeyGen), with the photo as
  its start frame, and back; past the week's video it runs on the person's
  key.
- Animate under an image result in chat: the image becomes the start frame
  of a new video draft with the same prompt. Its preview replies to the
  result, and in a group only the requester sees it, admin rights or not. A
  double tap makes one draft.
- Again and Original under a result in chat, and what helps under the error
  card. Again makes a new draft of a run made in the chat, with its prompt,
  files, model and settings, as a preview that replies to the result; who
  pays is asked again, so a free run past its slot shows the price on the
  person's key before anything runs. Original, under an image that went as a
  photo, sends the file as the model made it, once, as a document: a photo
  is Telegram's copy, at most 2560 px and a JPEG. The error card has the
  site's answers to a failure: Try again, Another model (the same draft with
  the list of models open) and Try without sound after a model refused its
  own sound. A key out of credits or refused is fixed on the site and gets
  no button. The list of models said `[web.go.need_key]` under a model that
  needs a key since the site dropped that line; the chat has its own line
  now, and a test fails on any key the code names that the translations
  lack.
- A direct chat needs no command. Words, alone or with a photo, get the
  question "an image or a video", and the answer starts `/img` or the free
  video with the message as the prompt. Words with a clip go straight to
  `/edit` and an album with words to `/img`; a photo or a clip without words
  gets a line on what to send. A reply to framy's preview takes none of its
  pictures, a reply to a result takes the result.
- A video result in chat opens on a cover: the frame its preview card shows,
  the first that is not one colour, sent as a JPEG beside the video, so every
  client shows the same picture before it plays. A frame Telegram would not
  take as a photo, or a cover it refuses, leaves the video without one rather
  than holding it back.
- Results made on the site arrive in the person's DM when the bot may write
  there: the person allowed it at sign-in (`telegram:bot_access`) or pressed
  `/start`. framy checks with a chat action before any upload, so a person
  who allowed neither costs one call and gets nothing. An image comes with
  Animate and works as any result in the DM, several pictures come as one
  album, and a video with its cover. Each result goes at most once, a
  restart included (migration 020), and one that ended over an hour ago is
  not sent.
- Inline mode: `@framyin_bot` in any chat lists the person's results that
  went out as a photo or a video, newest first, 20 at a time, and typing
  filters them by the prompt. A result is sent again by its `file_id`, with
  its caption, so nothing is uploaded. The button above the results opens
  the bot's chat, whose panel opens the Mini App signed in: a Mini App
  opened straight from inline mode gets no sign-in data from Telegram and
  asked the person to sign in again. framy now records what kind of file each result went out as
  (migration 021); a result from before that is not listed. Inline mode has
  to be turned on in BotFather (`/setinline`).
- Each result in the job API has a `download` link that saves the file as
  `framy-<job>-<n>.<ext>`, so the site and the Mini App save a result under
  framy's name rather than the bucket's key.
- Send to Telegram from the Mini App: `POST /api/files/{id}/share` saves a
  result as a prepared inline message, and the Mini App hands it to
  `shareMessage`, so the person sends it to any chat, framy in it or not. A
  result that went out in a chat goes by its `file_id`; any other goes by a
  link Telegram fetches from framy, which makes a JPEG of a picture and
  passes an MP4 on as it is. The links are signed and last an hour. A video
  over 20 MB or a WebM cannot go and gets `not_shareable`. framy now builds
  on tg `dev` (fe692f2) for `savePreparedInlineMessage`.
- Guest mode: `@framyin_bot …` works in a chat framy is not in, in reply to
  a photo or not. The run is the one a group gets, in a single message: the
  preview's text and buttons with the card above them as a link preview,
  then the loop with the time and Stop, then the result or the error card,
  each an edit of the answer. Telegram takes no upload there, so the cards,
  the loop and the result go by links Telegram fetches from framy, signed
  as Send to Telegram's are; without an https `SITE_URL` a guest message
  gets no answer. A video result over 20 MB stays in the history, and the
  answer says so. An inline message cannot be deleted, so No and an expired
  preview shrink the answer to one line, "Cancelled.", and Stop leaves the
  card the run started from, "Stopped.". A reply to framy's answer while it
  still has buttons gets a line to use them instead of a second run. Only
  the person is recorded, with their own language, not the chat. Migration
  022 adds the `guest` surface and the run's `inline_message_id`. framy
  builds on tg `dev` (5e0a6c2) for `answerGuestQuery` and the text preview.
  Guest Mode has to be turned on in BotFather, and the live test (T9) is
  still to run.
- A result has a thumbnail for the site's grids: a WebP at most 480 px on
  the long side, of a video its poster frame, kept next to the result in R2
  and shown in the API as `thumb: {url, width, height}`. framy makes it when
  it keeps the result; a result kept before thumbnails gets one in the
  background, 20 a minute, newest first, and a file it cannot read is tried
  three times and then left without. Deleting a result deletes its
  thumbnail, and the thumbnails count towards what the person keeps
  (migration 024). The image's ffmpeg has the WebP encoder; without it
  framy makes no thumbnails and keeps the results as before.
- More of the site's settings. `GET /api/me` tells whether the language is
  the person's own pick (`language_chosen`), what framy's paid runs on each
  key cost since it was saved, in all and over the last 30 days, in the
  person's currency, the default image and video models and whether results
  made on the site go to the DM. `PATCH /api/me` sets the default models,
  checked against the catalog, and turns that DM on or off; a result that
  ends while it is off is not sent later. Migration 025 adds the columns to
  `profile` and the `off` end of a site delivery.
- A link to a person's file is the same for a whole hour: it is signed at
  the start of the hour, lives 10 minutes past it, and its answer carries
  `Cache-Control: private, max-age=4200`, so the browser shows a file it has
  seen from its cache instead of fetching it on every page.
- The production stack, `deploy/ws04/compose.yaml`: `@framyin_bot` and
  `https://framy.ws04.cc` on ws04, on the shared `core-postgres` as
  `framy_core` and on the family's `telegram-bot-api`. Operators: the
  manifest's header lists the `.env` variables and the files in `secrets/`.
- `BOT_API_FILES_DIR`, required with any Bot API server but Telegram's own.
  A `--local` server hands a photo over by a path on its own disk and serves
  none over HTTP, so without the bot's media directory mounted there every
  photo sent to framy would fail to download. framy now reads it from that
  directory, removes it after, and refuses to start when the directory is not
  there or not writable.
- Metrics of the jobs on the internal listener: what the providers billed
  by provider, model and payer (`framy_job_cost_usd_total`), the time from
  the queue to the result (`framy_job_duration_seconds`), the reasons jobs
  failed (`framy_job_failures_total`), the jobs queued and running
  (`framy_jobs`) and the event streams open (`framy_sse_streams_open`).
- CI on every push and weekly: modules, gofmt, build, vet, race tests,
  database tests on PostgreSQL 17, govulncheck, the image build, the photo
  and storage tests inside the image, on the ffmpeg it ships, and the local
  Compose file. A tag publishes the image to GHCR and the GitHub Release only
  after CI passed on the tagged commit. Dependabot opens grouped updates
  against `dev`.

- `docs/design.md`: what framy is, the surfaces (site, Mini App, groups, DMs),
  accounts through Telegram, providers and people's keys, the model catalog,
  prices in USD and the person's currency, the free allowance, jobs, `/img`
  and `/edit` in a group with albums, storage in Cloudflare R2, security and
  operations, the changes framy needs in `tg`, and the stages.
- `docs/research/`: the research of 26 October 2026 behind the design, in
  Russian, with sources: image and video models, providers, Telegram, and how
  to build and run the service.
