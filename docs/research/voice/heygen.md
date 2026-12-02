# HeyGen Voice (HeyGen direct API and OpenRouter) - research, 2 December 2026

Marks: [OK] = official page read today (URL given); [CURL] = public endpoint queried today; [НЕ ПРОВЕРЕНО] = inference or no source.
Docs were fetched as Markdown (`developers.heygen.com/docs/<page>.md`). Raw copies are not kept.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `heygen-voice-1` / `heygen/heygen-voice-1` | current. No deprecation or successor found. | HeyGen $30 per 1M chars [OK]; OR $15 per 1M chars [CURL] | maker: public library (size unpublished, needs key) + instant + professional clones; OR: 10 fixed ids | maker: yes (stored instant voice, stored professional, design from text). OR: yes, stateless clip + optional scene image | yes, `preview_audio_url` in maker's voice API (needs key); static playground .wav on heygen.com |
| `heygen-voice-1-turbo` / `heygen/heygen-voice-1-turbo` | current | HeyGen $15 per 1M chars [OK]; OR $4 per 1M chars [CURL] | maker: public + instant (no professional); OR: same 10 | same as above, except professional clones | same |
| `heygen-voice-1-turbo-free` / `heygen/heygen-voice-1-turbo:free` | current (experimental tier, no availability guarantee) | free. Maker: 3 generations per workspace in total. OR: $0 with OR free-model quota | same as Turbo | yes (instant clones; OR stateless reference too, [НЕ ПРОВЕРЕНО] for the free variant) | same |
| `heygen-voice-sts-0` (speech to speech, maker only) | current | $0.12 per minute of output audio [OK, heygen.com/models/heygen-voice-1] | instant voices only | needs an instant voice | n/a |

Not on OpenRouter: speech to speech, voice design, professional clones (BYOK only [НЕ ПРОВЕРЕНО]), MP3 and other formats, WebSocket streaming, timestamps, pronunciation dictionary, speed, pitch, seed, expressiveness_boost, similarity.
Not at HeyGen: nothing found that OpenRouter has and the maker lacks, apart from the OpenRouter-side stateless reference-clip request shape.

## 1. Current or outdated

- All three models appear in the maker's docs as current [OK https://developers.heygen.com/docs/models/heygen-voice.md]. The page lists no deprecation, shutdown date or replacement. The changelog [OK https://developers.heygen.com/docs/changelog.md] shows only additions to these models (audio tags, output formats, pronunciation, WebSocket, seed/prosody on instant clones, public voice filters, `preview_audio_url`). A breaking change in the changelog removed the `fil` language enum and the `mel` similarity enum on voice creation. The `mel` similarity value is gone, so use `medium`, `high`, `extra_high`, `max`.
- Instant voices made before HeyGen Voice 1 "must be cloned again before they can speak here" [OK heygen-voice-speech.md].
- OpenRouter lists all three, `created` timestamps 1791929559 (voice-1) and 1793030422 (turbo, page says "Released Oct 26, 2026") [CURL]. Canonical slugs carry `20261009`. No `expiration_date` [CURL].
- Naming mismatch: maker calls the free model `heygen-voice-1-turbo-free`; OpenRouter calls it `heygen/heygen-voice-1-turbo:free`.
- Inventory: `GET /api/v1/audio/speech/models/heygen/heygen-voice-1-turbo:free` returns 404 "No text-to-speech model found" [CURL], but the model appears in `/api/v1/models?output_modalities=speech` and in `/audio/speech/models` and its own `/endpoints` page returns 200. So the per-model speech endpoint cannot be used for the free slug. framy should read its voices/params from `heygen-voice-1-turbo`.

## 2. Request fields

### 2.1 HeyGen direct API

Base `https://api.heygen.com`, header `X-Api-Key` or `Authorization: Bearer`; scope `voices:write` for TTS [OK heygen-voice-speech.md]. Default rate limit: 30 requests/minute per workspace member per endpoint.

`POST /v3/models/audio/tts` (completed audio, waits, no polling) and `POST /v3/models/audio/tts/stream` (SSE with base64 WAV parts, or raw bytes if `output_format` set). Schema from the OpenAPI embedded in https://developers.heygen.com/docs/reference/generate-model-speech.md [OK]:

| Field | Type / range / default |
|---|---|
| `model` | `heygen-voice-1` (default), `heygen-voice-1-turbo`, `heygen-voice-1-turbo-free`; null/unknown = 400 |
| `voice_id` | required; ACTIVE public voice or workspace clone |
| `text` | required, 1-10,000 chars (tags count). Plain prose; Markdown not interpreted |
| `language` | lowercase ISO 639-1 base code only (no `en-US`; `fil` accepted; Cantonese `yue` unsupported). Optional: detected from text. Response header `Content-Language` says what was used |
| `output_format` | object `{encoding: pcm|mp3|ulaw|alaw, sample_rate_hertz, bitrate_bps}`. Mono only. pcm/mp3 rates 8000, 16000, 22050, 24000, 44100, 48000, default 44100; ulaw/alaw 8000 only. MP3 bitrate 32000/48000/64000 below 32 kHz (default 64000), or 64000/96000/128000/192000 at 44.1/48 kHz (default 128000). Omitted = mono PCM16 44.1 kHz WAV with header. pcm is headerless |
| `expressiveness_boost` | 0.0-1.0, default 1.0; public and instant voices; professional voices reject it; NOT applied when text has any tag other than `[pause]` |
| `seed` | 0-4294967295; omitted = random; best-effort repeatability; instant and professional voices |
| `speed` | 0.75-1.25; instant and professional only |
| `pitch_shift` | -4 to 4 semitones; instant and professional only |
| `pitch_variance` | 0.5-2.0 (1.0 = voice default); instant and professional only |
| `pronunciation_dictionary` | up to 100 terms (term max 128 chars) to IPA in slashes (max 512 chars); also inline `<pron ipa="/.../">word</pron>`; public/instant voices on voice-1 and turbo only |
| `apply_text_normalization` | `auto` (default), `on`, `off` |
| `with_timestamps` | bool; completed endpoint returns `original_characters` and `original_words`; must be false with raw-byte `/stream` |
| `previous_request_ids` / `next_request_ids` | up to 3 each, request stitching for instant voices, IDs under 2 h old |
| `<break time="0.5s"/>` | professional voices on voice-1 only (max 5 s); on instant/Turbo it returns 400 |

Response: `audio_url`, `duration`; headers `X-Request-Id`, `Content-Language`. No `price` or usage field in the response body [OK]; `X-Request-Id` is used "to match usage records and any billing settlement". GET request logs / usage under "Account and usage" API [OK llms.txt]; exact endpoint not read. [НЕ ПРОВЕРЕНО] how to read the cost per run.

Streaming: SSE audio parts, or raw bytes; WebSocket (`stream-input`, `multi-stream-input` up to 5 contexts, ElevenLabs-style messages, single-use token endpoint, 15 min token). WebSocket query `output_format` strings (pcm_8000..pcm_48000, mp3_*, ulaw_8000, alaw_8000). Latency: Turbo is "faster" / "lower latency", no numbers; Turbo Free has no latency or TTFA guarantee [OK].

Instructions/style prompt: none. Delivery is steered only by audio tags, `expressiveness_boost`, `speed`/`pitch_*`. Multi-speaker dialogue: none in the API (one voice per request; WebSocket multi-context is parallel streams, not dialogue) [НЕ ПРОВЕРЕНО beyond docs not mentioning it]. Max audio length: not stated; max input 10,000 chars (changelog: raised to 10,000 on both endpoints and each WS context) [OK]. Tags are performed on ~233-char chunks (about 17 s); a span tag needs repeating.

Languages (39 codes) [OK heygen-voice-speech.md]: ar be bg ca cs da de el en es fa fi fr he hi hr hu id it ja ko mk ms nl pl pt ro ru sk sl sr sv ta th tl tr uk vi zh (+ `fil` alias). Includes ru, uk, be.

Errors worth mapping: 400 invalid_parameter, 400 voice_expired, 402 insufficient_credit (Turbo Free: 3 free generations used, do not retry), 402 usage_limit_reached, 403 forbidden (professional not enabled), 409 voice_not_ready, 429 rate_limit_exceeded (Retry-After sometimes absent), 500, 503.

### 2.2 Through OpenRouter

Source: `/api/v1/audio/speech/models/heygen/heygen-voice-1(-turbo)` and `/endpoints` [CURL], OpenRouter TTS guide section "HeyGen Voice" (OR TTS guide) [OK].

- `voice` enum (10): `nadine, tabitha, bram, gareth, noelle, meredith, sabrina, lucian, weston, vincent`; `references: excluded` means voice cannot be combined with `input_references` [CURL]. Voices are lowercase names; no gender, language or description is published in the OpenRouter metadata or on its model page [CURL/OK]. Default voice: none stated; per the guide, omit `voice` only when sending a reference recording.
- `response_format`: only `pcm` (44.1 kHz mono, 16-bit LE per HeyGen docs). `mp3` and `speed != 1` return 400. Guide also lists `wav` as Gemini-only, so HeyGen `wav` is a 400. [OK]
- `input`: guide says 10,000 chars max; the OpenRouter model pages for turbo and turbo:free say "up to 5,000 characters per request" [OK]. Sources disagree; treat 5,000 as the safe limit. [НЕ ПРОВЕРЕНО] which is enforced.
- `instructions`: no effect on HeyGen. Tags go inline in `input`, passed through unchanged, billed as input characters.
- `provider.options.heygen.language`: the only HeyGen option documented. Sets the language of the text; with `input_references` it also sets the recording's language. Without it HeyGen detects. Language list per OpenRouter: 39 [OK OR TTS guide]. [Region: base ISO 639-1 per HeyGen, not BCP 47. НЕ ПРОВЕРЕНО whether OpenRouter normalises `en-US`.]
- Not reachable: `expressiveness_boost`, `seed`, `pitch_*`, `speed`, `pronunciation_dictionary`, output formats, timestamps, stitching, stored voices by id (BYOK only, see below).
- Reference cloning: `input_references` with exactly one `input_audio` (min 1, max 1) and optionally one `image_url` (needs audio). Endpoint flags: `supports_voice_cloning: true`, `supports_multiple_audio_references: false`, `supports_image_reference: true` [CURL]. See section 4.
- BYOK: both model descriptions say "bring your own HeyGen key to use voice clones from your own account" [CURL]. That reaches stored instant and professional clones, but professional clones do not perform tags and Turbo refuses them (per maker). [НЕ ПРОВЕRENO] how a stored `voice_id` is passed (probably `voice`), no example in the guide. framy should not rely on it.
- Streaming: model description says it streams PCM [CURL]. Default `output_delivery: stream` raw bytes; `url` mode available generally [OK].
- Pricing and billing unit: per character of `input`, tags included [OK].

## 3. Voices and samples

- OpenRouter's 10 voices have names only. HeyGen does not document which public voice each name maps to. The HeyGen playground sample file names on the HeyGen model page use `elowen`, `marielle`, `nadine`, `vincent` (four voices "free in the app"), so `nadine` and `vincent` overlap with OpenRouter's list; `elowen` and `marielle` are not in OpenRouter's list [CURL on https://www.heygen.com/models/heygen-voice-1]. [НЕ ПРОВЕРЕНО] that OpenRouter's names equal HeyGen public voice names; likely but only Nadine is confirmed: Nadine = `83548de556df48ba8c09c42a57c51d85` [OK heygen-voice-speech.md].
- Static samples (public, no key) for four voices x five scripts, pattern `https://dynamic.heygen.ai/www/audio/models-playground/heygen-voice-1-<voice>-<script>.wav` with voice in {elowen, marielle, nadine, vincent} and script in {default, narration, product-intro, support-reply, welcome-message} [CURL, found in the page HTML, files not downloaded]. Only nadine and vincent match OpenRouter ids. Use at your own risk: URL pattern is on a marketing page, not an API contract.
- HeyGen API public voice list: `GET /v3/models/audio/voices?type=public` with filters `language`, `locale` (e.g. `es-MX`), `gender` (male/female), `age` (young/middle_aged/old, comma list), `tags` (e.g. `Calm,Deep`), `query` (free text up to 256 chars), `limit` (max 50 for public), `token` paging [OK overview.md, changelog.md]. Each voice has `voice_id, mode, name, language, status, preview_audio_url`, plus `gender`, `tags`, `locale` for public voices. Languages/locales listing: `GET /v3/models/audio/voices/languages` (scope `voices:read`). The call returns 401 without a key [CURL: `unauthorized`], so the library size and voice contents could not be read today. Voice count in the HeyGen public library: [НЕ ПРОВЕРЕНО].
- `preview_audio_url` (WAV, about 15 s, the voice reading a fixed script in its own language) is on each ACTIVE voice, public, instant and professional [OK heygen-voice-instant-clone.md, changelog]. "The URL can expire, so read the voice again rather than storing it." So samples are a URL field in the HeyGen API, but they need a HeyGen key. Via OpenRouter there is no per-voice preview field (voice enum only) [CURL].
- Public voices can be read by any workspace with `GET /v3/models/audio/voices/{voice_id}` [OK changelog].
- Tag demo samples: `https://developers.heygen.com/docs/images/heygen-voice/delivery-steering/<name>.mp3` (e.g. `calm.mp3`, `excited.mp3`, `whispers.mp3`, `no-tags.mp3`) are public audio tags in the docs [OK heygen-voice-audio-tags.md]; one instant voice, not per default voice.

## 4. Cloning

### 4.1 Through OpenRouter (what the owner is shipping)

- Stateless: send one recording in `input_references` each request, no stored voice [OK OR TTS guide]. HeyGen "clones the reference recording on each request" ("temporary voice").
- Clip: WAV or MP3 (JPEG/PNG/WebP for the image). Only first 3 minutes used. Count exactly 1 (max 1). Transcript not needed (HeyGen has no transcript field; OpenRouter transcript `text` part up to 10,000 chars, ignored by HeyGen [НЕ ПРОВЕРЕНО]). OpenRouter limits: inline base64 up to 20 MiB (15 MiB decoded); URL download capped at 15 MiB (413 above) [OK].
- Scene image (optional, requires the recording): one JPEG/PNG/WebP "of the speaker in their setting"; the voice takes the room acoustics and ambience of the scene (studio clean, beach/car/factory add matching sound). Accent and phrasing kept [OK heygen-voice-adaptive-image.md]. OpenRouter flag `supports_image_reference: true`. Do not send an image without a recording (400).
- Omit `voice` when sending a recording (recording is the voice).
- Language: `provider.options.heygen.language` or autodetect.
- No documented consent field via OpenRouter. No `similarity` (maker default `extra_high` presumably applies [НЕ ПРОВЕРЕНО]).
- Whether the clone accepts tags via OpenRouter: the guide says tags work "with the default voices and with cloned voices" [OK]. `expressiveness_boost` cannot be set.

### 4.2 HeyGen direct (stored voices)

- Instant voice: `POST /v3/models/audio/voices` `mode: "instant"`, returns 202 + `voice_id`, poll `GET /v3/models/audio/voices/{id}` until `ACTIVE` (seconds) or `FAILED` (`INVALID_AUDIO`, `PREPROCESSING_FAILED`, `DESIGN_FAILED`, `INTERNAL_ERROR`) [OK heygen-voice-instant-clone.md]. Fields: `name` 1-64 chars, `language` (autodetected if omitted), `audio` exactly one item (asset_id, public HTTPS URL, or base64), `similarity` (`medium|high|extra_high` default `extra_high`|`max`, fixed per clone), `remove_background_noise` default true, `image` (scene, not with `gender`/`age`), `gender`, `age`. Idempotency-Key optional (24 h).
- Recording: about 1 minute ideal, first 3 minutes used, formats MP3/WAV for assets and base64 (OGG via public URL only), file up to 100 MiB (16 MB decoded inline), URL must download in 30 s, a silent clip fails. No minimum length stated. No transcript. Cannot be retrained, create a new voice.
- Cost and quota: free to create "during the preview"; counts toward the workspace's voice clone allowance. Free-plan workspaces: 20 clone calls per rolling 24 h, shared by all members [OK]. Lifetime of a stored instant voice: not stated [НЕ ПРОВЕРЕНО] (listed until deleted via `DELETE /v3/models/audio/voices/{id}`).
- Professional clone: 1-10 recordings, 20+ minutes total, paid: one purchased slot per voice, five pooled trainings per slot per month; not on Turbo, no tags, no `expressiveness_boost`; `heygen.com` says add-on from $29/mo and "30 min to 2 hr of audio" [OK professional-voice-clone.md, heygen.com model page].
- Voice design from text: `mode: "design"`, `name`, `language`, `description` (age, tone, accent, pace). 202, 20 calls/24 h on Free plan [OK overview.md]. Not available via OpenRouter.
- Speech to speech `POST /v3/models/audio/sts`: recording up to 300 s, 100 MB asset / 32 MB URL / 16 MB inline, WAV/MP3/FLAC/OGG/M4A/AAC, returns WAV; instant voices only; up to 150 s per call; $0.12/min of output [OK].
- Consent rules: no consent step or attestation field was found for the voice clone endpoints (instant, professional, design) in the docs I read. Consent is documented only for avatar (digital twin) creation (`POST /v3/avatars/{group_id}/consent`, three consent levels) [OK llms.txt index, https://developers.heygen.com/docs/avatar-consent.md not read in full]. The 403 `resource_access_denied` "The workspace is not allowed to create voice clones" shows cloning is gated per workspace. HeyGen's terms of use for voice clones: [НЕ ПРОВЕРЕНО]. For framy: have the person confirm they own the voice or have permission, in framy's own UI, since HeyGen does not enforce it on the voice endpoints. [Suggestion, not a source claim.]

## 5. Audio tags (full list)

Source: https://developers.heygen.com/docs/voices/heygen-voice-audio-tags.md [OK]. 201 tags supported per changelog; I count 203 distinct backticked tags in the page's "All supported tags" accordion (the docs' number and my count differ by 2, probably tags shared between groups such as `[sings]`, `[clears throat]`; the list below is verbatim). Works on public and instant voices on all three models; professional voices do not perform tags. Lowercase English, always in brackets, one tag per position, never two side by side, no closing tags. Delivery/emotion/scenario tags last about 233 chars (about 17 s), so repeat them. Moment tags act once: `[pause]`, `[hesitates]`, `[after a long pause]`, `[voice cracking]`, `[trailing off]`, `[catching themselves mid-sentence]`, and all acoustic events. Intensity: prefix `slightly` or `extremely` before a Feelings or Tone tag (`[slightly sad]`, `[extremely angry]`); `[very sad]` is not a tag. Unknown bracketed text "is usually not spoken". Tags make `expressiveness_boost` inactive unless the only tag is `[pause]`.

**Emotion**
- Attitude: [barely containing excitement], [deadpan, dry humor], [defensive, a little hurt], [genuinely impressed], [mock serious], [nostalgic and wistful], [passive aggressive], [quietly furious], [reluctantly admitting], [skeptical, raising an eyebrow], [trying to sound casual], [with a shrug in their voice], [with forced politeness]
- Feelings: [amused], [angry], [annoyed], [anxious], [awestruck], [bored], [confident], [confused], [curious], [determined], [disgusted], [embarrassed], [excited], [exhausted], [frustrated], [grateful], [guilty], [happy], [heartbroken], [hopeful], [jealous], [lonely], [melancholic], [nervous], [panicked], [proud], [relieved], [sad], [scared], [shy], [sleepy], [surprised], [tender], [worried]
- Mid-line change: [rising panic], [suddenly serious]
- Situation: [in disbelief], [on the verge of tears], [rolling their eyes], [with a knowing smile], [with a lump in their throat]
- Tone: [apologetic], [authoritative], [calm], [cheerful], [cold], [dismissive], [dreamy], [encouraging], [enthusiastic], [firm], [flirtatious], [gentle], [matter-of-fact], [mischievous], [playful], [reassuring], [sarcastic], [serious], [sincere], [smug], [solemn], [stern], [suspicious], [thoughtful], [warm]

**Delivery**
- Articulation: [drawls], [enunciating clearly], [mumbles], [mutters], [sings], [slurring], [stammers]
- Attitude: [as an afterthought], [over-the-top dramatic]
- Mid-line change: [barely audible], [building to a shout], [catching themselves mid-sentence], [laughing while speaking], [lowering their voice], [singing it softly], [softer than before], [trailing off], [voice cracking], [voice dropping to a whisper], [whispering urgently]
- Pace and pauses: [hesitates], [pause], [quickly], [rushed], [slowly]
- Pitch and voice quality: [booming], [breathless], [breathy], [deep voice], [high voice], [hoarse], [low voice], [monotone], [nasal], [raspy], [sing-song], [squeaky voice], [trembling voice]
- Situation: [after a long pause], [speaking through a smile], [through gritted teeth], [trying not to laugh]
- Volume and force: [bellows], [calls out], [loudly], [murmurs], [quietly], [screams], [shouts], [shrieks], [softly], [under their breath], [whispers], [yells]

**Acoustic event**
- Body: [clears throat awkwardly], [clears throat], [coughs], [gulps], [hiccups], [sneezes], [sniffs], [snores], [snorts], [yawns]
- Breath: [exhales], [gasps], [huffs], [inhales], [long tired sigh], [pants], [sharp intake of breath], [sighs], [wheezes]
- Crying: [muffled sob], [sniffles], [sobs], [whimpers]
- Laughter: [belly laugh], [cackles], [chortles], [chuckles], [giggles], [guffaws], [laughs], [nervous laugh], [short disbelieving laugh], [snickers]
- Non-voice events (experimental): [applause], [claps], [knocks], [snaps fingers]
- Vocal reactions: [exasperated groan], [groans], [grunts], [hmm], [hums], [scoffs], [shushes], [small happy hum], [tsks], [whistles]

**Scenario**
- Attitude: [as if sharing a secret], [quoting someone mockingly]
- Audience / role: [addressing a crowd], [comforting a friend], [explaining to a confused customer], [like a drill sergeant], [like a game show host], [like a late-night radio host], [like a museum tour guide], [like a news anchor], [like a sports commentator], [like reading a bedtime story], [talking to a small child], [teasing a close friend]
- Situation: [from across the room], [half asleep], [into a phone, distracted], [leaning in conspiratorially], [walking fast, slightly out of breath], [while catching their breath], [with a mouth full of food]

The page also gives an LLM prompt that adds tags to a script, using only the "common tags" subset (about 55 tags). Page text includes "[matter-of-fact]", "[shy]", "[talking to a small child]", "[surprised]" in accent demo samples (all in the full list above).

## 6. Pricing

| | HeyGen direct | OpenRouter |
|---|---|---|
| heygen-voice-1 | $30 per 1M characters [OK www.heygen.com/models/heygen-voice-1] | $0.000015 per char = $15 per 1M [CURL] |
| heygen-voice-1-turbo | $15 per 1M characters ("half the price of HeyGen Voice") [OK same page] | $0.000004 per char = $4 per 1M [CURL; model page also says "$4 /M characters"] |
| turbo free | free, 3 generations per standard direct API workspace, then 402 | $0 [CURL] |
| speech to speech | $0.12 per minute of output, billed per second | not offered |
| instant clone | free "during the preview" | free (stateless, part of the request) |
| professional clone | add-on from $29/mo per slot | not offered (BYOK only) |
| design | not priced in docs read | not offered |

- Unit is characters of input, tags included. No minimum charge, "no minimums" per HeyGen page. Timestamps do not change the price [OK].
- OpenRouter is cheaper than the HeyGen list price shown on the marketing page: 2x for voice-1 ($15 vs $30) and 3.75x for Turbo ($4 vs $15). The figures are as displayed today; platform.heygen.com/pricing needs a sign-in and was not readable, so HeyGen's actual API-dashboard prices may differ from the marketing page. [НЕ ПРОВЕРЕНО] Treat the HeyGen direct numbers as marketing list prices.
- How the real cost is known after a run: OpenRouter bills per input character (`prompt` price x characters); the response is raw audio, with `X-Generation-Id` to look up the generation [OK OR TTS guide]. HeyGen: no cost in the response; use `X-Request-Id` against usage records [OK]. [НЕ ПРОВЕРЕНО] exact usage endpoint and unit (credits vs dollars).

## 7. OpenRouter free variant (`heygen/heygen-voice-1-turbo:free`)

- Price 0 on prompt and completion [CURL]. Same voices, same flags (cloning, image reference) as paid Turbo [CURL]. Served by 1 provider, HeyGen.
- Limits: OpenRouter's generic free-model quota: 1000 free requests per day with at least 10 credits purchased, otherwise 50 per day [OK https://openrouter.ai/docs/faq.md "How are rate limits calculated?"]. A per-minute cap exists for free models in OpenRouter docs [НЕ ПРОВЕРЕНО: 20 rpm was not read today]. Maker's own limit for Turbo Free (3 generations per workspace, 30 req/min, shared capacity, 429 and 500 possible) applies on the direct API; whether HeyGen counts OpenRouter requests against that cap is [НЕ ПРОВЕРЕНО]. It is probably a partner arrangement ("Partner platforms ... have their own free limits" [OK heygen-voice.md/speech.md]).
- No latency or availability guarantee. Not offered through EU in-region routing (per model page).
- Free variant hides from `/audio/speech/models/{author}/{slug}` (404), see section 1.

## 8. Other things in the maker's speech API worth knowing

- Request stitching (`previous_request_ids`/`next_request_ids`) for long narration continuity, instant voices.
- Character and word timestamps (`with_timestamps`) for captions, completed endpoint only.
- IPA pronunciation dictionary.
- WebSocket input streaming for LLM token streams.
- Speech to speech `heygen-voice-sts-0` in an instant voice.
- Voice design from text and the public voice library with filters (`language`, `locale`, `gender`, `age`, `tags`, `query`).
- Feedback endpoint `POST /v3/feedback` (rating a speech call by X-Request-Id).
- Models page also mentions "HeyGen Voice Mirroring" for videos; irrelevant to TTS.
- CLI: HeyGen has its own `heygen` CLI and MCP; not needed for framy.

## 9. Disagreements and gaps

- `input` limit: OpenRouter guide 10,000 chars vs OpenRouter model page 5,000 chars (maker: 10,000).
- HeyGen price table: marketing page ($30 / $15) vs OpenRouter ($15 / $4); API dashboard price page not readable without sign-in.
- Tag count: docs say 201, page lists 203 distinct strings by my count.
- 10 OpenRouter voices: no gender, locale or sample published. HeyGen's public voice library requires a key. Cannot say which voices speak which language natively; OpenRouter says the 39 languages work with any voice (guide) [НЕ ПРОВЕРЕНО for quality].
- Consent for voice cloning: not found for voice endpoints.
- Speed through OpenRouter is not available (400 for `speed != 1`), though HeyGen supports 0.75-1.25 on instant voices.
