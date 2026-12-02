# SpaceXSI (xAI) direct API for framy: images, videos, voice

Read on 2 December 2026. Official pages: `https://docs.grok.com/developers/...` (append `.md`; llms.txt at `https://docs.x.ai/llms.txt`), OpenAPI at `https://docs.grok.com/openapi.json`, API at `https://api.x.ai`.
Tags: [OK] = official page or OpenAPI read today; [CURL] = key-free request I made today; [НЕ ПРОВЕРЕНО] = inference or not documented.
No key was used, no generation call was made. Only file written: this one.

## 0. Table of models

Prices in USD. "in-img" = fee per input image. Source of every price: docs.grok.com/developers/pricing (HTML table; the `.md` version of that page drops the per-resolution table) [OK], and the same numbers sit in the page's embedded model JSON [OK].

| Model id (direct) | OpenRouter id | Verdict | Price | Key limits | Direct beats OR? |
|:--|:--|:--|:--|:--|:--|
| `grok-imagine-image-2.0` | `x-ai/grok-imagine-image-2.0` | current, ship | quality x res per image: low 1K $0.04, 1.5K $0.05, 2K $0.06; medium 1K $0.06, 1.5K $0.07, 2K $0.08. Edit adds $0.01 per input image | n 1-10, 5 sources, 16 aspect values incl. 21:9, 5:2, `auto` | yes: 1.5K, deferred, b64_json, storage_options, upload_urls |
| `grok-imagine-image` (1.0, alias `grok-imagine-image-2026-03-02`) | not listed | current but superseded by 2.0, no shutdown date; ship as cheap tier (optional) | $0.02 per image at 1K and 2K; edit adds $0.002 per input image | no `quality`; n 1-10 | direct only |
| `grok-imagine-image-quality`, `grok-imagine-image-pro` | none | retired 2 Nov 2026; both slugs now served by 2.0 at `quality: low` | n/a | hide | n/a |
| `grok-imagine-video-1.5` | `x-ai/grok-imagine-video-1.5` | current, ship | 480p $0.08/s, 720p $0.14/s, 1080p $0.25/s; in-img $0.01 | 1-15 s; T2V, I2V, R2V (14 imgs, 3 voices), first/last/4 keyframes; R2V max 720p; native 1080p for T2V/I2V | yes, large: R2V, keyframes, voices, `generate_audio`, storage |
| `grok-imagine-video-1.5-lite` | `x-ai/grok-imagine-video-1.5-lite` | current, ship | 480p $0.02/s, 720p $0.03/s, 1080p $0.14/s (upscaled from 720p); in-img $0.01 | 1-15 s; T2V and I2V only | small: only `generate_audio` flag (OR has it too) |
| `grok-imagine-video` (1.0) | `x-ai/grok-imagine-video` | current for edit and extend, superseded for generation by 1.5; ship for edit/extend | 480p $0.05/s, 720p $0.07/s; in-img $0.002; input video $0.01 per second | 1-15 s; R2V 7 imgs, 10 s, 720p; edit source <= 8.7 s; extend source 2-15 s, adds 2-10 s | yes: edit, extend (OR has neither) |
| TTS: `POST /v1/tts` (no model field; priced as `grok-tts` 1.0) | `x-ai/grok-voice-tts-1.0` | current, ship | $15 per 1M characters ($0.000015 per char) | 60,000 chars per request; 28 built-in voices on the docs page; 20 languages + auto | yes: 23 more voices, 5 codecs, tags, timestamps, replace, WebSocket, custom voices |
| Custom voices (`/v1/custom-voices`, console) | not reachable | current; create is free in console (30 per team), API create is Enterprise only | free to create; synthesis at $15/1M chars | clip <= 120 s | direct only |
| `grok-voice-3.0` (speech to speech) | none | out of scope; `grok-voice-2.0` deprecated | $0.08/min | realtime WebSocket | n/a |
| `grok-voice-transcribe-2.0` (STT) | none | out of scope | $0.10/h REST, $0.20/h streaming | | n/a |

Per-voice samples: yes, as static mp3 files on the docs site, not in the API (section 3.3).

## 1. Images

### 1.1 Models [OK pricing, models, release-notes]
- `grok-imagine-image-2.0`: text + image in, image out. Batch API supported. Rate limit 6 requests/s at tier 0 (12/25/50/100 at tiers 1-4), 300 rpm. Clusters us-east-1, us-west-2.
- `grok-imagine-image` (1.0): same shape, $0.02. The Models page still lists it as a normal model; `quality`, 5 sources and the 21:9/5:2 ratios are documented for 2.0 only [OK migration guide: "grok-imagine-image-2.0 additionally accepts quality, up to five source images, and 21:9 and 5:2"].
- Retired: `grok-imagine-image-quality` retired 2 Nov 2026 and is served by 2.0 at `low`; `grok-imagine-image-pro` redirects to the same [OK migration/imagine-image-quality-nov-2, release-notes]. After the redirect `usage.cost_in_usd_ticks` shows the lower price.

### 1.2 Request fields for `POST /v1/images/generations` and `/v1/images/edits` [OK images.md, rest-api-reference/inference/images.md, openapi.json]
| Field | Values |
|:--|:--|
| `model` | `grok-imagine-image-2.0` or `grok-imagine-image` |
| `prompt` | string, required for edits |
| `n` | 1-10 (default 1) |
| `aspect_ratio` | `1:1 3:4 4:3 9:16 16:9 2:3 3:2 9:19.5 19.5:9 9:20 20:9 1:2 2:1 21:9 5:2 auto`. Default `auto`. "Only supported by grok-imagine models" |
| `resolution` | `1k` (default), `2k`, `1.5k`. The guide prose lists only `1k` and `2k`; the OpenAPI enum and the price table both carry `1.5k` |
| `quality` | `low`, `medium`, `auto` (2.0 only; default `auto`). `auto` = `low` for generation, `medium` for editing; billed at the quality actually served. The REST reference page and openapi.json do not list `quality` as a request field (they lag the guide and the price table, which has `supportedQualities: [low, medium, auto]`, `defaultQuality: auto`) |
| `response_format` | `url` (default) or `b64_json`. Deferred mode: `url` only |
| `deferred` | `true` returns `request_id`; poll `GET /v1/images/{request_id}`: 202 `pending`; 200 `done` with `data`+`usage`; 200 `failed` with `error.code` in `invalid_argument, permission_denied, failed_precondition, service_unavailable, internal_error`. Result kept 24 h |
| `storage_options` | `{filename (required), expires_after (3600-2592000 s), public_url: bool or {expires_after}}`: stores the output in the Files API and returns `file_output {file_id, public_url, ...}` next to the ephemeral URL |
| `output.upload_urls` | signed PUT URLs, one per image; the list length must equal `n` (required for ZDR teams) |
| `user` | end-user id for abuse monitoring |
Edit-only: `image` `{url or file_id}` for one source, or `images` [..] for several (mutually exclusive). Each entry: public URL, base64 data URI, or Files `file_id` (mixing allowed). Formats JPEG, PNG, WebP. In the prompt, sources are `<IMAGE_0>`, `<IMAGE_1>`, ... Output aspect follows the first source unless `aspect_ratio` is set. 5 sources since August 2026 (3 before) [OK release-notes, multi-image-editing].
Not documented: max input image size/pixels for imagine edits (the chat-vision rule says 25 MiB, JPEG/PNG/WebP/ICO [OK models.md], but that is for chat) [НЕ ПРОВЕРЕНО for imagine]; max prompt length for imagine (an old example shows `max_prompt_length: 1024` for 1.0) [НЕ ПРОВЕРЕНО].
The OpenAI SDK's `images.edit()` does not work (multipart vs JSON); send JSON [OK editing.md].

### 1.3 Response and cost [OK]
`data[] {url | b64_json, mime_type, file_output?}`; `mime_type` is `image/jpeg` unless the quality produces PNG. `usage.cost_in_usd_ticks` is the exact charge (1 USD = 10^10 ticks; 400000000 = $0.04) [OK cost-tracking]. Images are billed at the quality served. `url` is "temporary" on `imgen.x.ai`; no lifetime is stated (batch results: 1 hour) [OK imagine/files]. Moderation: `respect_moderation` exists in the SDK; a request that violates the usage guidelines is still billed for generation [OK pricing].
Edit billing: input images are charged ($0.01 each on 2.0, $0.002 on 1.0) on top of the output [OK overview + pricing table]. Example: 5 sources, medium 1K, n=1 = $0.06 + $0.05 = $0.11.

### 1.4 framy mapping sketch (not written to the repo)
```yaml
provider: spacexsi
models:
  - id: grok-imagine-image-2.0
    kind: image
    supported_parameters:
      resolution: {type: enum, values: [1K, 1.5K, 2K]}   # 1.5K is in the OpenAPI enum and price table only
      aspect_ratio: {type: enum, values: ["1:1","3:4","4:3","9:16","16:9","2:3","3:2","9:19.5","19.5:9","9:20","20:9","1:2","2:1","21:9","5:2","auto"]}
      quality: {type: enum, values: [low, medium, auto], default: auto}
      n: {type: range, min: 1, max: 10}
      input_references: {type: range, min: 0, max: 5}
    pricing:   # variant = quality_resolution, as OpenRouter writes it
      - {billable: input_image, unit: image, cost_usd: 0.01}
      - {billable: output_image, unit: image, variant: low_1k, cost_usd: 0.04}
      - {billable: output_image, unit: image, variant: low_1_5k, cost_usd: 0.05}
      - {billable: output_image, unit: image, variant: low_2k, cost_usd: 0.06}
      - {billable: output_image, unit: image, variant: medium_1k, cost_usd: 0.06}
      - {billable: output_image, unit: image, variant: medium_1_5k, cost_usd: 0.07}
      - {billable: output_image, unit: image, variant: medium_2k, cost_usd: 0.08}
```
`quality: auto` bills as `low` for text-to-image and `medium` for edits, so the estimate must resolve `auto` by the mode.

## 2. Videos

### 2.1 Models and capabilities [OK video/overview.md, generation.md, reference-to-video.md, pricing]
| | 1.5 | 1.5-lite | 1.0 (`grok-imagine-video`) |
|:--|:--|:--|:--|
| Text to video | up to 1080p native (runs as text-to-image, then image-to-video; the first frame is not returned) | up to 1080p upscaled from 720p (same two-step) | up to 720p |
| Image to video | native 1080p; output follows the image's aspect, `aspect_ratio` ignored | 1080p upscaled | 720p |
| Reference images | 14, 15 s, 720p max | no | 7, 10 s, 720p |
| Voice references | 3 (`reference_audios`, preset `voice_id`) | no | no |
| First / last frame | yes (`image` + `last_frame`) | no | no |
| Keyframes | up to 4 `{image, timestamp_s}`, 1/3 s grid, strictly inside the clip | no | no |
| Edit (`/v1/videos/edits`) | no | no | yes: source <= 8.7 s, mp4, output same duration/aspect/res capped 720p |
| Extend (`/v1/videos/extensions`) | no | no | yes: source 2-15 s, `duration` 2-10 (default 6) is the added part, output = source + extension, capped 720p |
| Durations | 1-15 s (default 8) | same | same (R2V <= 10 s) |
| Resolutions | 480p (default), 720p, 1080p | same | 480p, 720p |
| Aspect ratios | `1:1 16:9 9:16 4:3 3:4 3:2 2:3 21:9 5:2` (default 16:9) | same | same (OpenRouter lists no 21:9/5:2 for 1.0) |
| Audio | native, lip-synced speech; `generate_audio: false` for silent | same | generated audio |
Rate limit 10 requests/s at tier 0 (20/39/79/158), 480 rpm; image and video limits above tier 0 are raised only through sales [OK rate-limits]. Models run in us-east-1 and us-west-2.

### 2.2 Request fields, `POST /v1/videos/generations` [OK videos.md, openapi.json, generation.md]
`model`, `prompt` (required for T2V and R2V only), `duration` (1-15; also accepts `seconds`; number or string), `aspect_ratio`, `resolution`, `image` (first frame), `last_frame` (1.5 only), `keyframes[]` (1.5 only, max 4), `reference_images[]` (14 / 7), `reference_audios[]` (max 3: `{voice_id}` preset from the TTS roster, case-insensitive, unknown id -> 400 listing the voices; `{url}` your own clip <= 15 s is "trusted partners on request" only), `generate_audio` (bool), `storage_options`, `output.upload_url`, `user`.
Discrepancy: `last_frame` and `generate_audio` are in the guide prose but absent from the REST reference page and from openapi.json. The guide examples are specific (`"generate_audio": false`, `"last_frame": {"url": ...}`), so I treat them as real; a first paid run should confirm [НЕ ПРОВЕРЕНО by a call].
Reference tags in prompts: `<IMAGE_0>`..., `<AUDIO_0>`... If `image` is set with references, `image` takes `<IMAGE_0>`. `image` combined with `last_frame`, `keyframes`, `reference_images` or `reference_audios` is reference-to-video with a pinned first frame (so capped at 720p). `last_frame` or `keyframes` alone is valid. Same image as `image` and `last_frame` = loop. Classic 1.0 rejects `last_frame`, `keyframes` and `image` + reference inputs.
Edit and extend: `{model: grok-imagine-video, prompt, video: {url | file_id}}` (+ `duration` for extend). Source must be `.mp4` (H.264, H.265, AV1...). No `duration`, `aspect_ratio` or `resolution` on edit; none of `aspect_ratio`/`resolution` on extend. Only one input video; no endpoint takes more.

### 2.3 Async flow, statuses, errors [OK]
1. POST returns `{request_id}`. 2. `GET /v1/videos/{request_id}`: `status` `pending` (with `progress` 0-99), `done` (`video {url, duration, respect_moderation, file_output?}`, `usage.cost_in_usd_ticks`, `model`), `failed` (`error {code, message}`). The poll loops in the docs also test `expired`, but the status table lists only the first three [OK generation.md vs extension.md].
`error.code`: `invalid_argument` (bad input or moderation block), `permission_denied`, `failed_precondition` (feature not available for the model or settings), `service_unavailable` (overload, HTTP 503 equivalent), `internal_error`. Auth, unknown model and rate limits come back as ordinary HTTP errors before a job exists. Typical time "up to several minutes"; SDK default timeout 10 min, poll 1-5 s.
Webhooks: none documented for image or video generation (the docs' "webhooks" pages are for Grok Build cloud agents) [OK grep]. Polling is the only way.
Result URL lifetime: "temporary" on `vidgen.x.ai`, no number given (batch: 1 hour) [OK]. For long-lived output use `storage_options` (Files, up to 30-day expiry or permanent; storage billed $0.025/GiB/day, downloads $0.20/GiB [OK pricing]) or `output.upload_url` (signed PUT to your bucket, `Content-Type: video/mp4`).
If moderation rejects the video, `respect_moderation` is false and `url` is empty; generation is still billed [OK pricing page: violation fee rule].

### 2.4 Cost examples [OK, computed]
8 s: lite 480p $0.16; lite 720p $0.24; 1.5 480p $0.64; 1.5 720p $1.12; lite 1080p $1.12 (equal to 1.5 at 720p); 1.5 1080p $2.00. 15 s of 1.5 at 1080p = $3.75. Input images add $0.01 each on 1.5 and lite (whether reference images are charged is not stated; I assume yes) [НЕ ПРОВЕРЕНО]. 1.0 edit: output seconds x $0.05/$0.07 plus input video seconds x $0.01 (inference from `pricePerInputVideoSecond`) [НЕ ПРОВЕРЕНО]. Real cost always comes back in `usage.cost_in_usd_ticks`.
Lite's 1080p ($0.14) costs 4.7x its 720p ($0.03) for an upscale, so a UI should price it visibly or hide it.

## 3. Voice

### 3.1 `POST https://api.x.ai/v1/tts` [OK text-to-speech.md, rest-api-reference/inference/voice.md]
| Field | Details |
|:--|:--|
| `text` | required, <= 60,000 chars. Tags below allowed |
| `voice_id` | default `eve`; built-in or custom id; case-insensitive |
| `language` | required: `auto` or BCP-47: `en ar-EG ar-SA ar-AE bn zh fr de hi id it ja ko pt-BR pt-PT ru es-MX es-ES tr vi` (20 + auto; more work "with varying accuracy"). Voice and language are independent: any voice speaks any language |
| `output_format` | `{codec: mp3 | wav | pcm | mulaw | alaw, sample_rate: 8000 | 16000 | 22050 | 24000 | 44100 | 48000 (default 24000), bit_rate (mp3 only): 32000 | 64000 | 96000 | 128000 (default) | 192000}`. Default MP3 24 kHz 128 kbps |
| `speed` | 0.7 to 1.5, default 1.0 |
| `optimize_streaming_latency` | 0 default, 1, 2 (guide and WebSocket table); the REST reference lists only "0" or "1" (disagree) |
| `text_normalization` | bool, default false; expands numbers, abbreviations, symbols |
| `with_timestamps` | bool; response becomes JSON `{audio (base64), content_type, duration, audio_timestamps {graph_chars[], graph_times[[start,end]]}}`, per character, adds alignment latency |
| `replace` | map phrase -> respelling or IPA (`"/ˈɛndʒɪn ˈɛks/"`); <= 200 entries, key <= 100 chars (letters, digits, apostrophes, spaces), value <= 128; whole-word, case-insensitive; text after replace <= 240,000 chars; billed on the text you sent |
No pitch, volume, stability, style, seed, temperature, or instruction field. Style is controlled only through inline tags.
Response: raw audio bytes by default (guide); the REST reference page shows the JSON envelope as the response and does not mention raw bytes. Plan for both: JSON when `with_timestamps` is true, bytes otherwise [OK guide; mismatch noted].
Timeout 15 min per unary request. Rate: 50 requests/s and 100 concurrent sessions at tier 0 (tier 5 listed up to 1000 rps) [OK pricing JSON].

Speech tags [OK REST reference lists all of them; the TTS guide has a sample mp3 for each at `https://data.x.ai/audio-samples/tts-tag-<name>.mp3`]:
- Inline (14): `[pause] [long-pause] [hum-tune] [laugh] [chuckle] [giggle] [cry] [tsk] [tongue-click] [lip-smack] [breath] [inhale] [exhale] [sigh]`
- Wrapping (12): `<soft> <whisper> <loud> <build-intensity> <decrease-intensity> <higher-pitch> <lower-pitch> <slow> <fast> <sing-song> <singing> <emphasis>`
Tags can be combined (`<slow><soft>...</soft></slow>`). Tags count as input characters in `graph_chars`; whether they are billed is not stated [НЕ ПРОВЕРЕНО].

Streaming: `wss://api.x.ai/v1/tts?language=en&voice=eve&codec=mp3&sample_rate=24000&bit_rate=128000&speed=1&optimize_streaming_latency=0&text_normalization=false&with_timestamps=false` with `Authorization: Bearer`. Client frames `text.delta`, `text.done`, `text.clear`, `session.update {replace}`; server frames `audio.delta` (base64 chunk, plus `audio_timestamps` and `audio_duration` when requested), `audio.done {trace_id}`, `audio.clear`, `session.updated`, `error`. No total text limit (each delta <= 60,000), 50 concurrent sessions per team, permit TTL 600 s, multi-utterance, moderation runs after audio is sent, billing per session by input characters [OK]. framy does not need it for a "make a file" button.
`mulaw` alias `ulaw` accepted on the socket.

Pricing and cost: $15.00 per 1M characters [OK]. No `cost_in_usd_ticks` is documented for TTS (REST reference shows only audio, content_type, duration, audio_timestamps). framy should compute `len(text) x 0.000015` and treat it as an estimate; whether the billed count includes tags or counts runes versus bytes is not stated [НЕ ПРОВЕРЕНО]. No free tier or minimum charge stated. Audio is watermarked with AudioSeal (inaudible); team admins can opt a voice model out except where law requires it [OK faq/security, watermarking].

### 3.2 Voices [OK voice page HTML read today; REST reference example JSON]
`GET /v1/tts/voices` returns `{voices: [{voice_id, name, language}]}` and `GET /v1/tts/voices/{voice_id}` returns one; `language` is `en` for every voice in the sample; no gender, description, tags, or preview URL in the API. Custom voices are not in this list, only in `GET /v1/custom-voices`. [CURL] I could not call the live list: keyless `GET /v1/tts/voices` returned HTTP 504 twice (11:56 and 11:57 UTC) and `/v1/models` returned 401, so the live roster is unconfirmed [НЕ ПРОВЕРЕНО live].
The docs voice page lists 28 voices with a one-line description and use-case labels; the REST reference example JSON lists 26 (it lacks `aurora` and `liora`); the 6 July 2026 announcement says 21 new voices plus the original five = 26 [OK]. So 28 is the newest count, 26 the older.
Original five (retrained July 2026): `ara` warm and friendly; `eve` energetic and upbeat, British accent (default); `leo` authoritative and strong, British accent; `rex` confident and clear; `sal` smooth and balanced.
New voices (description | use-case labels on the docs page):
carina soft, empathetic, soothing | wellness, support. zagan powerful, dramatic | characters, narration. helix bold, dynamic, adrenaline-fueled | commentary, podcast. orion rich, cinematic, resonant | narration, audiobooks. luna gentle, patient, nurturing | education, assistant. iris friendly, upbeat, charming | sales, support. altair elegant, refined, premium | advertising, narration. zenith sharp, focused, driven | sales, advertising. perseus strong, confident, trustworthy | advertising, narration. helios upbeat, energetic, versatile | assistant, wellness. lux grounded, calm, quietly wise | wellness, narration. kepler inventive, forward-thinking, charismatic | advertising, podcast. rigel precise, professional, calmly confident, Australian accent | assistant, support. cosmo bright, curious, easy to follow | education, podcast. celeste compassionate, confident, reassuring | support, assistant. ursa friendly, warm, steadfast | assistant, podcast. sirius quick-witted, clever, playful | commentary, characters. lumen warm, articulate, engaging | education, advertising. castor charismatic, down-to-earth, easygoing | sales, support. naksh warm, thoughtful, wise, Indian accent | assistant, support. atlas confident, commanding, reassuring | sales, assistant. aurora serene, steady, radiant | support, assistant. liora calm, grounded, luminous | wellness, assistant.
Gender is not published for built-in voices [НЕ ПРОВЕРЕНО beyond the descriptions]. All voices claim every listed language ("natively multilingual", 25+ languages in the announcement vs 20 in the TTS page).

### 3.3 Per-voice samples [CURL + OK]
Published as static files, key-free, no API field:
`https://docs.grok.com/assets/audio/voice_<voice_id>.mp3` for all 28 ids. [CURL] checked today: carina 244,608 bytes, ara 165,120, naksh 253,440, liora 332,160, sal 128,640, all HTTP 200 `audio/mpeg`. The path comes from the docs voice page's table (`data-track="docs-voice-sample-<id>"`). Also, the five originals have marketing-site mp3s at `https://media.x.ai/v1/custom/grok-marketing-site/audio-originals-<id>-<hash>.mp3` (hash differs per file, so use the docs path). The CLI can fetch the docs path; because it is a docs asset and not an API contract, it may move: pin it in the catalog and treat a 404 as "no sample". [НЕ ПРОВЕРЕНО that the path is stable]. Alternative: synthesize a sample with the user's key at $15/1M (a 100-char line = $0.0015).
Custom voices: `GET /v1/custom-voices/{voice_id}/audio` streams the original reference clip (needs the key) [OK].

### 3.4 Custom voices (cloning) [OK custom-voices.md, voice.md, REST reference]
This is the biggest constraint for framy's "cloning ships at once".
- Creating in the console is free: up to 30 voices per team, usable at once in `/v1/tts`, the WebSocket and speech-to-speech.
- `POST /v1/custom-voices` (multipart) is gated to Enterprise teams ("contact our team to enable API access"); error 403 otherwise. So a normal framy user's key cannot clone through framy. What works for everyone: the user creates the voice in the console (Voice library), copies the Voice ID (8 lowercase alphanumerics), pastes it into framy; framy then calls `/v1/tts` with it. A pasted id can be checked with `GET /v1/custom-voices/{id}` (404 for unknown or foreign) [OK; works with a normal key if the team has custom voices enabled, else 403] [НЕ ПРОВЕРЕНО].
- Region: "Custom Voices is currently only available in the United States, with the exception of Illinois" (stated as the feature's availability; it does not say whether that tests the account's or the speaker's location) [OK, ambiguous].
- Clip: one file, any length up to 120 s (no minimum; 90-120 s recommended, under 30 s "may lack detail"), WAV recommended; also MP3, FLAC, OGG, Opus, M4A, AAC, MKV, MP4 (anything ffmpeg decodes); 24 kHz 16-bit mono recommended; single speaker, no music. No transcript field. No count of clips: exactly one `file`.
- Optional labels on create: `name, description, gender (male|female|neutral), accent, age (young|middle-aged|old), language (en or en-US), use_case, tone`.
- Stored voice: persists until deleted (no TTL stated); scoped to the team; `PATCH` changes metadata only; `DELETE` removes voice and audio; list is paginated (`limit` 1-1000, default 100, `pagination_token`). Quota 30 per team, 400 when full, more on request.
- Price of making one: none stated (free in console); synthesis at the normal $15/1M. No per-voice storage fee stated.
- Consent: I found no consent or verification requirement in the API docs (searched "consent", "permission", "rights", "authoriz") [НЕ ПРОВЕРЕНО in the terms of use]. The only compliance notes: output watermarking and the US-only rule.
- Voice design from a text description or an image: not offered. Video R2V `reference_audios` accepts custom voice ids only "for models configured for custom voices"; own clips there are partner-only.

### 3.5 Other speech APIs, one line each (framy does not need them now)
- Speech to speech: `wss://api.x.ai/v1/realtime`, `grok-voice-3.0` (alias `grok-voice-latest`), $0.08/min, 2.0 deprecated since October; also SIP phone calls and ephemeral client tokens.
- Speech to text: `POST /v1/stt` (multipart) and a streaming socket, `grok-voice-transcribe-2.0` (1.0 reached end of life 2 Oct 2026), 15 formats, 38+ languages, diarization, word timestamps, $0.10/h REST.

## 4. Files API integration [OK imagine/files*.md, files/managing-files.md]
- Inputs: anywhere a URL or data URI is accepted (`image`, `images[]`, `last_frame`, `keyframes[].image`, `reference_images[]`, `video`), pass `{file_id}` instead. Types: images PNG/JPEG/WebP, video MP4; the file must be fully uploaded. Works for generated outputs stored with `storage_options`, so edit chains need no re-upload.
- Upload: Files API, max 512 MB per file, optional `expires_after` 3600-2592000 s (field must come before `file` in the multipart body), default permanent. Storage $0.025/GiB/day, download $0.20/GiB.
- Outputs: `storage_options` as in 1.2; response `file_output {file_id, filename, expires_at?, public_url?, public_url_expires_at?, public_url_error?}`; public URLs are unauthenticated, revocable (`POST /v1/files/{id}/public-url/revoke`), 1 h to 30 d expiry, max 1,000 active per team.
- A ZDR team cannot use Files at all: no `file_id` inputs, no stored outputs; it must send `output.upload_urls` or `output.upload_url` (own signed PUT URLs) and for images may use `b64_json` [OK faq/security].
- Downloading the ephemeral URL needs no key; for framy's R2 storage the cheapest route is `b64_json` for images and a plain GET of `video.url` right after `done`.

## 5. Account, limits, errors

Check a key without spending [OK openapi.json; [CURL] error shapes]:
- `GET /v1/api-key` returns `redacted_api_key, api_key_id, name, create_time, modify_time, modified_by, user_id, team_id, acls[] (e.g. "api-key:endpoint:*", "api-key:model:*"), team_blocked, api_key_blocked, api_key_disabled`. Free. Reading `acls` tells framy whether the key may call image/video/voice (`api-key:endpoint:image`, `api-key:model:<name>` exist per the management guide). Restricted keys are a real case: management keys can limit endpoints and models.
- `GET /v1/me` returns `user_id, team_id, team_blocked, zdr_status (no_zdr|zdr|pii_scrubbing legacy), api_key {redacted_api_key, api_key_id, blocked, disabled}` or `oauth`. Free; it is the way to learn the ZDR state before choosing `b64_json` and upload URLs. Every response also carries `x-zero-data-retention: true|false` [OK faq/security].
- Not reachable keyless; with a key a model list is `GET /v1/models`, `GET /v1/image-generation-models`, `GET /v1/video-generation-models` (the image one carries `pricing[]` per quality x resolution in 1e-8 cents, the video one carries only modalities).
- Balance: not available to an inference key. The Management API (`https://management-api.x.ai`, separate management key from Console -> Settings) has `GET /v1/billing/teams/{team_id}/prepaid/balance`, postpaid invoice preview and spending limits [OK billing.md]. So framy cannot show a balance from the normal key. Spend per call comes from `usage.cost_in_usd_ticks` (images, videos, text; not TTS).
- Team billing: prepaid credits or postpaid invoices; spend tiers by cumulative spend since 1 Jan 2026: T0 $0, T1 $50, T2 $250, T3 $1,000, T4 $5,000 [OK]. Tier raises limits for text and voice; image and video limits above the tier's number need sales.
Errors [OK debugging.md, CURL]:
- Body shape `{"code": "...", "error": "human text"}`. [CURL] no key -> 401 `{"code":"unauthenticated:no-credentials","error":"No credentials presented."}`; bad key -> 400 `{"code":"invalid-argument","error":"Incorrect API key provided. You can obtain an API key from https://console.x.ai."}` (bad key is 400, not 401, on `/v1/api-key` and `/v1/me`; on `/v1/tts` the `code` field held the English phrase "Client specified an invalid argument").
- Codes: 400 bad request or wrong key, 401 no credentials, 403 key/team blocked or no permission, 404 unknown model or voice, 405, 415 missing JSON content type, 422 bad field, 429 rate limit (back off), 500, 503 (TTS and video overload). Deferred image/video failures are 200 with `status: failed`.
- Fee: a request caught by the usage-guideline check before generation costs $0.05 on the Responses API; for images and videos "we will still charge for the generation" [OK pricing].
Regions: global `api.x.ai` routes between regions "for capacity or reliability" with no location guarantee; the US endpoint `us.api.x.ai` serves only `grok-4.7` and `grok-4.6`, so no image, video or voice [OK regions]. Image/video clusters: us-east-1, us-west-2 [OK model pages].
Retention: all API requests and responses are stored 30 days for abuse review, not trained on; ZDR is a team setting that removes that and disables Files, Batch, deferred results, stored media outputs [OK faq/security]. Custom voices are US-only.

## 6. What changed (Aug-Dec 2026) [OK release-notes.md, migration pages, models.md]
- Nov: `grok-imagine-image-quality` and `-pro` retired (2 Nov), served as 2.0 low; `grok-build-0.1` ended 19 Nov (text, not framy's).
- Oct: Grok Voice 3.0 (speech to speech) replaced 2.0; `grok-voice-transcribe-1.0` end of life 2 Oct. Custom moderation controls (text only).
- Sep: Grok 4.7; `grok-voice-transcribe-2.0`; 60-day notice for the image-quality retirement.
- Aug: 2.0 `quality: auto` (default moved from medium to auto), 5 edit sources (was 3), 21:9 and 5:2 for images.
- Jul: video 1.5 modalities (T2V, I2V, R2V with preset voices, native 1080p T2V/I2V); 21 new TTS voices (6 Jul); `vad_threshold` for STT.
- Jun: Files integration for image and video (file ids in, storage_options out, public URLs).
- May: custom voices; March: TTS generally available; image/video in Batch API.
Not in the November release notes but in the docs: video 1.5 `last_frame`, `keyframes`, `generate_audio`, 1.5k resolution, a `deferred` image mode, and docs of 28 voices; the notes have no dated entry for them. Announced but not shipped to normal accounts: own-audio voice references for video (partners on request), custom-voice creation by API (Enterprise only). No deprecation page entry touches image, video or TTS: `rest-api-reference/inference/legacy` covers the Anthropic-style `/v1/messages` and completions only [OK]. Nothing dated after 30 Nov appears in the notes.

## 7. Direct vs OpenRouter [CURL OpenRouter /images/models, /videos/models, /audio/speech/models, endpoints, read today]
| Item | Direct | OpenRouter |
|:--|:--|:--|
| Image 2.0 params | resolution 1k/1.5k/2k, quality, n 1-10, 5 sources, 16 aspect values, deferred, b64_json, storage | resolution 1K/2K only, quality low/medium/auto, n 1-10, 5 sources, same 16 aspect values, no deferred, no passthrough |
| Image 2.0 price | see 0 table (six output variants plus $0.01 per input image) | identical: input image $0.01, low_1k .04, low_2k .06, medium_1k .06, medium_2k .08 (no 1.5K variants) |
| Image 1.0 | yes, $0.02 | not listed |
| Video 1.5 | T2V, I2V, R2V, 14 refs, 3 voices, last frame, keyframes, `generate_audio`, storage | T2V and I2V with `first_frame`, `last_frame` roles, `generate_audio`, 480/720/1080p, all 9 ratios, 1-15 s; no references, no voices, no keyframes; passthrough list empty; endpoint flags `supports_image_reference` false |
| Video 1.5 price | 8 / 14 / 25 c per s | identical (`cents_per_video_output_second_480p` 8, 720p 14, 1080p 25), input image 1 c |
| Video lite | as above | same; roles `first_frame` only; 2 / 3 / 14 c per s, input image 1 c; `generate_audio` true |
| Video 1.0 | R2V 7 imgs, edit, extend, 21:9, 5:2 | first frame only, 7 ratios (no 21:9, 5:2), explicit `supported_sizes` list, 480p/720p, 5 / 7 c per s, input image 0.2 c; no edit, no extend, no reference images, no `generate_audio` field |
| TTS | 28 voices, 5 codecs, tags, normalization, timestamps, replace, 20 languages, custom voices, WebSocket | `x-ai/grok-voice-tts-1.0`: 5 voices (eve, ara, rex, sal, leo), `response_format` mp3 or pcm, `speed` 0.7-1.5; no language field, no custom voices (`supports_voice_cloning` false), context 15,000, `max_completion_tokens` 13,500; price $0.000015 per char (same $15/1M) |
Direct also adds things OpenRouter cannot carry: the 1.5K tier, deferred mode, own-bucket upload (`output.upload_*`), Files `file_id` inputs and public URLs, `cost_in_usd_ticks` as the exact charge, the TTS tags and `replace`.
OpenRouter's one edge: one key and one bill across providers, no separate SpaceXSI account.
Prices are equal everywhere I could compare, so the direct provider is justified by capability, not price: R2V with voices and keyframes, video edit and extend, 28 voices and custom voice ids, 1.5K.

## 8. Recommendations for framy
1. Ship in this order: image 2.0, video 1.5, video lite, video 1.0 (only for edit/extend and as a 7-reference option), TTS. Image 1.0 is optional; at $0.02 it is the cheapest direct image and costs half of 2.0 low.
2. Voice cloning: with a normal key cloning cannot be done by framy. Ship "paste a Voice ID from the console" (validate with `GET /v1/custom-voices/{id}`); offer the create-by-API path only when `GET /v1/api-key` plus a 403 probe says the team is Enterprise; do not promise cloning from an uploaded clip. This changes the owner's "cloning ships at once" for SpaceXSI.
3. Samples: point the site and CLI at `https://docs.grok.com/assets/audio/voice_<id>.mp3`; ship the voice list with descriptions in the catalog (the API gives only id, name, language).
4. Cost: images and video return exact ticks, TTS does not, so the TTS report is an estimate (chars x $0.000015).
5. Preflight: `GET /v1/me` (ZDR status, blocked) and `GET /v1/api-key` (ACLs) are free and answer "does this key work and for what".
6. When ZDR is on, use `b64_json` for images and `output.upload_url` for video, since Files and deferred results are off.

## 9. Could not verify
- Live `GET /v1/tts/voices` (keyless 504, then no key): the roster of 28 comes from the docs page, 26 from the API example.
- Whether the `last_frame`, `generate_audio` and `quality` fields behave as the guide says (REST reference omits them).
- Billing of reference images and of TTS tags; edit-video billing formula.
- Lifetime of `imgen.x.ai` and `vidgen.x.ai` URLs (no number published).
- Max input image size and prompt length for imagine; consent terms for voice cloning; stability of the docs-hosted sample paths.
- x.ai/news index was blocked by Cloudflare for my request; I did not look for announcements there beyond the docs and the voices post.
