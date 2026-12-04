# OpenRouter speech platform (not a company): research report, 2026-12-02

Tags: [OK] = official page read today (URL given); [CURL] = public key-free endpoint queried today; [НЕ ПРОВЕРЕНО] = inference or not verifiable without a key.
Raw JSON and pages are not kept; the endpoints are named in the text.

Rechecked 4 December 2026 (15:49-16:05 UTC). Counts that moved: `/audio/speech/models` 44 models (39 on 2 December), `/models?output_modalities=speech` 47 (43), the three `:free` ids being `heygen-voice-1-turbo:free`, `fish-audio/s2.1-pro-free:free`, `fish-audio/s3-pro:free`. MiniMax now has live endpoints, Deepgram Flux lists 149 voices in 10 languages, Speechify Simba 3.5 costs $15 per million characters (discount gone), Qwen-Audio 3.1 and Seed Audio 1.5 are listed. Rows below say "2 December" where they were not rewritten.

## Summary table (the platform's own behaviour)

| Item | Verdict |
|---|---|
| Real cost of a speech run | Not in the response (raw audio, headers `Content-Type` + `X-Generation-Id` only). Only route: `GET /api/v1/generation?id=gen-tts-...` (needs key). The reference lists `api_type: tts` and `total_cost`/`usage`, but has no character or second field. Availability delay not documented. [OK] [НЕ ПРОВЕРЕНО live] |
| Cloning flags | `supports_voice_cloning` / `supports_multiple_audio_references` / `supports_image_reference` exist per endpoint, in `/models/{id}/endpoints`. [CURL] |
| `languages` field | Documented, but ABSENT from the live `/audio/speech/models` (0 occurrences, all 39 models on 2 December; 44 on 4 December 2026). Only the guide's prose table has languages. [CURL] |
| minimax (2) | 2 December: in `/models?output_modalities=speech` but `endpoints: []`, dropped from the speech list. 4 December 2026: live endpoint, in `/audio/speech/models`, route returns 200. [CURL] |
| `:free` variants (2) | Have live endpoints, but are variants, not in `/audio/speech/models` and `/audio/speech/models/{id}` returns 404 for them. Reason is inference. [CURL] / [НЕ ПРОВЕРЕНО] |
| Free caps | 20 req/min, 50 req/day if < $10 credits bought ever; 1000/day if >= $10. Generic `:free` rule, nothing speech-specific. [OK] |
| Batch for speech | Contradiction in docs; do not use (see 5). |
| Samples | No API. Web model pages embed ~11-22 example WAV/MP3 on `model-assets.openrouter.ai` (one voice per model page example set, not per voice). |
| Expiring | `fish-audio/s1`, `microsoft/mai-voice-2`, `microsoft/mai-voice-2-flash`: `expiration_date: 2026-12-31`. [CURL] |

## 1. Real cost of a speech run

- Speech response is raw audio; headers documented: `Content-Type`, `X-Generation-Id` (example `gen-tts-1795432965-I0l4lmqIVyoTcf5pkYi0`). No usage/cost header documented. [OK https://openrouter.ai/docs/guides/overview/multimodal/tts.md, "Response Format"; OR create-speech reference has no header section beyond that]. With `output_delivery: url` the JSON is only `{url, expires_at, media_type}`: no cost either. [OK]
- `GET /api/v1/generation?id=` [OK https://openrouter.ai/docs/api/api-reference/generations/get-request-&-usage-metadata-for-a-generation.md]: `id` must match `^gen-[0-9A-Za-z-]+$` (so `gen-tts-...` fits), max 128 chars. `api_type` enum includes `tts` (also `stt`, `image`, `video`). Response fields: `total_cost` (USD, required), `usage` (USD), `upstream_inference_cost` (only for BYOK per the usage-accounting page, else null/0), `cache_discount`, `latency`, `generation_time`, `provider_name`, `upstream_id`, `tokens_prompt/completion`, `native_tokens_*`, `num_input_audio_prompt`, `num_media_*`, `is_byok`, `cancelled`, `request_id`, `created_at`.
  - No `num_characters`, no seconds field. For per-character models the characters billed are not echoed; `total_cost` is the only number. For Gemini (per-token) `native_tokens_prompt/completion` probably carry tokens [НЕ ПРОВЕРЕНО].
  - Needs an API key: without one it returns 401 `No cookie auth credentials found` [CURL]. So I could not verify a real speech response. Everything above is the schema, not an observed run.
  - Delay: nothing documented. The usage-accounting page says generation-id lookup is for "after the completion has finished" and "asynchronously" [OK https://openrouter.ai/docs/cookbook/administration/usage-accounting.md]. Practical advice: poll with backoff (e.g. 1 s, 2 s, 4 s...) on 404 [НЕ ПРОВЕРЕНО].
- Contrast with framy's Images/Videos: `internal/providers/openrouter/openrouter.go` reads `usage.cost` and `cost_details.upstream_inference_cost` from the response body; speech has no body to carry it. So speech needs a second GET and a fallback: estimate from `pricing` (chars x prompt rate, seconds x completion rate for Seed Audio, tokens for Gemini) when the lookup fails.
- Estimate inputs from the catalog pricing: unit is per character for most, per token for Gemini (prompt = text token, completion = audio token), per second of generated audio for Seed Audio 1.0 (`pricing.completion`) [OK tts guide "Pricing"].
- Tag/instructions add billed characters: Fish adds `instructions` as bracket text and `<|speaker:N|>` tags, "Fish bills these added characters"; HeyGen tags count toward input chars [OK guide].

## 2. Endpoints API: speech-related fields, per model

[CURL] `GET /api/v1/models/{author}/{slug}/endpoints` returns, per endpoint, only these speech-relevant fields: `supports_voice_cloning`, `supports_multiple_audio_references`, `supports_image_reference`, `supports_diarization` (false everywhere, STT-oriented), `pricing{prompt,completion,discount}`, `status` (0 = ok), `uptime_last_5m/30m/1d`, `latency_last_30m`/`throughput_last_30m` (null), `max_prompt_tokens`, `max_completion_tokens`, `context_length`, `tag`, `provider_name`. No `languages`, no voices, no instructions/speed fields there. Voices, formats, speed, instructions, turns, reference counts live in `/audio/speech/models` (below). [CURL]

Everything below combines the endpoints API (flags, price, uptime) with `/audio/speech/models` (live list identical to the earlier snapshot, 39 models, diff empty). Price = USD per unit in `pricing.prompt` / `.completion`.

| Model | Provider tag(s) | Clone (refs min-max) | Multi refs | Image ref | Multi-speaker turns | Instructions | Speed | Formats | Voices | Price (unit) | Uptime 1d |
|---|---|---|---|---|---|---|---|---|---|---|---|
| heygen/heygen-voice-1 | heygen | yes (1) | no | yes (needs audio) | no | no (tags in text) | no | pcm | 10 | 0.000015 /char | 100 |
| heygen/heygen-voice-1-turbo | heygen | yes (1) | no | yes (needs audio) | no | no | no | pcm | 10 | 0.000004 /char | 100 |
| heygen/heygen-voice-1-turbo:free | heygen | yes (1) | no | yes | no | no | no | pcm | 10 | 0 | 100 |
| fish-audio/s2.1-pro | fish-audio | yes (1) | no | no | yes (optional turns) | yes (as [bracket] text) | 0.5-2 | mp3, pcm | unknown (open IDs) | 0.000015 /char | 100 |
| fish-audio/s2.1-pro-free:free | fish-audio | yes (1) | no | no | n/a (not in list) | yes presumably | n/a | n/a | n/a | 0 | 99.8 |
| fish-audio/s2-pro | fish-audio | no | no | no | yes | yes | 0.5-2 | mp3, pcm | unknown | 0.000015 /char | 100 |
| fish-audio/drama-3 | fish-audio | yes (1) | no | no | yes | yes | 0.5-2 | mp3, pcm | unknown | 0.00001 /char | 100 |
| fish-audio/s1 | fish-audio | no | no | no | no (400) | yes | 0.5-2 | mp3, pcm | unknown | 0.000015 /char | n/a; expires 2026-12-31 |
| bytedance-seed/seed-audio-1-0 | seed | yes (1-3, `@Audio1..3`) | yes | yes (image alone = voice design; not with audio) | no (use @AudioN) | no (prompt is the instruction) | 0.5-2 | mp3, pcm | unknown; `voice` = Seed speaker ID, mutually exclusive with references | 0.0025 /s of audio (completion) | 100 |
| bytedance-seed/seed-tts-3-0 | seed | no | no | no | no | yes | 0.5-2 | mp3, pcm, wav | 502 | 0.00002 /char | 99.6 |
| qwen/qwen3-tts-1.7b | together | yes (1) | no | no | no | no | no | mp3, pcm | 9 | 0.00002 /char | 100 |
| qwen/qwen-audio-3.0-tts-flash / plus | alibaba | no | no | no | no | yes | no | mp3, pcm | 2 | 0.000015 / 0.00002 /char | 100 |
| google/gemini-3.8-flash-tts | google-ai-studio, google-vertex/global | no | no | no | yes (optional turns) | yes (-> `speech_metadata.style`) | no | pcm, wav | 30 | 0.0000005 /text token + 0.000009 /audio token | 100 |
| google/gemini-3.8-flash-lite-tts | same two | no | no | no | yes | yes | no | pcm, wav | 30 | 0.0000005 + 0.000006 | 100 |
| google/gemini-3.1-flash-tts-preview, 2.5-flash/pro-tts | vertex | no | no | no | yes | yes | no | pcm, wav | 30 | token pricing | 100 |
| mistralai/voxtral-mini-tts-3-0 | mistral/zdr (list also shows mistral/eu) | no via OR (stored Mistral voice IDs only) | no | no | no | no | no | mp3, pcm | 66 | 0.000013 /char | 100 |
| mistralai/voxtral-mini-tts-2603 | mistral/zdr | no | no | no | no | no | no | mp3, pcm | 30 | 0.000016 /char | 100 |
| elevenlabs v4 / v4-turbo / v3 / flash / turbo / multilingual (9) | elevenlabs | no | no | no | no | no | v3 and older 0.7-1.2; v4 none | mp3, pcm | 21 each | 0.00004-0.00008 /char | 94.6-100 |
| microsoft/mai-voice-2.1, -2.1-flash, -2, -2-flash | azure | no | no | no | no | no | 0.5-2 | mp3, pcm | 97 / 97 / 4 / 4 | 0.000022 / 0.000015 /char | 100 |
| x-ai/grok-voice-tts-1.0 | xai | no | no | no | no | no | 0.7-1.5 | mp3, pcm | 5 | 0.000015 /char | 100 |
| speechify/simba-3.5 | speechify | no | no | no | no (live list shows no turns; guide mentions "Speechify dialogue models") | no | 0.5-2 | mp3, pcm | 20 | 0.000015 /char (0.00001125 with discount 0.25 on 2 December; 4 December 2026: discount 0) | 100 |
| assemblyai/assemblyai-tts-1 | assemblyai (+eu-north-1) | no | no | no | no | no | no | mp3, pcm | 20 | 0.000015 /char | 100 |
| deepgram/aura-2 / flux-tts | deepgram | no | no | no | no | no | 0.7-1.5 / 0.5-1.5 | mp3, pcm | 90 / 36 on 2 December, 149 in 10 languages on 4 December 2026 | 0.00003 / 0.000045 /char | 100 |
| sesame/csm-1b, canopylabs/orpheus, hexgrad/kokoro | deepinfra, together | no | no | no | no | no | 0.25-4 | mp3, pcm | 7 / 8 / 54 | 0.00000099-0.000015 /char | 100 |
| minimax/speech-2.8-hd / turbo | none | n/a | n/a | n/a | n/a | n/a | n/a | n/a | 45 voices listed in catalog | 0.0001 / 0.00006 /char | no endpoints |

Cloning summary: only 6 paid models clone via OR: heygen-voice-1, heygen-voice-1-turbo (+ :free), fish s2.1-pro (+ free) and drama-3, qwen3-tts-1.7b (Together), seed-audio-1-0. Multiple references: only Seed Audio (up to 3). Image reference: HeyGen (scene image, requires a recording) and Seed Audio (voice design from an image alone, not with audio). Notably `fish-audio/s2-pro` and `s1` do NOT clone via OR although Fish does natively. All stateless: reference sent in each request as `input_references`; OR has no stored-voice API. [CURL, OK guide]

Reference clip rules [OK guide "Limits and Requirements"]: 1-3 `input_audio` parts (each optionally with a `text` transcript, max 10,000 chars), at most 1 `image_url`; inline base64 max 20 MiB (15 MiB decoded) else 400; remote URL download cap 15 MiB else 413; URL must be public http(s), <= 2048 chars; OpenRouter downloads it, provider never sees the URL. Clip formats/lengths are provider-specific; HeyGen: WAV or MP3 only, only first 3 minutes used; image JPEG/PNG/WebP. HeyGen needs audio with image (400 otherwise); Seed rejects audio + image and `voice` + references together.

Provider options keys seen in the guide [OK]: `google-ai-studio` (temperature, `speech_metadata.*`, `speechConfig`), `elevenlabs.language_code`, `xai.language`, `speechify.language`, `heygen.language`, `assemblyai.language`; Seed takes none.

Status/uptime: all `status: 0`; 1d uptime 94.6% (eleven-v3-conversational) to 100%; latency/throughput fields null for all (no latency data published). [CURL]

## 3. Why some models are in /models but not /audio/speech/models

- `minimax/speech-2.8-hd`, `-turbo` (state of 2 December; on 4 December 2026 both have a live endpoint and the route returns 200): `GET /models/minimax/speech-2.8-hd/endpoints` returned `"endpoints": []` [CURL]. They are catalogued (created 2026-07-16, 45 voices listed, price 0.0001/0.00006 per char) but have no serving provider right now, so the speech list (which merges endpoints) has nothing to show; `/audio/speech/models/minimax/speech-2.8-hd` = 404 "No text-to-speech model found". The guide still describes MiniMax behaviour (pcm only after full synthesis, >2.5 min pcm returns 502), so it exists in code, but it is not routable today. [CURL] + [OK guide line on response_format]. Do not offer it.
- `heygen/heygen-voice-1-turbo:free` and `fish-audio/s2.1-pro-free:free`: both have live endpoints with price 0 [CURL] but `/audio/speech/models/{id}` returns 404 and the list has 39 entries vs 43 in the catalog (39 = 43 - 2 minimax - 2 free) [CURL]. The OR free-variant page says a `:free` variant is its own catalog entry with its own pricing and endpoints [OK https://openrouter.ai/docs/guides/routing/model-variants/free.md]. Reason for absence from the speech list (variants are filtered out, or the list dedupes by base model) is inference [НЕ ПРОВЕРЕНО]. Practical rule for framy: take params from the base model (`heygen/heygen-voice-1-turbo`, `fish-audio/s2.1-pro`) and treat `:free` as the same schema; the catalog lists `:free` ids only in `/models`.
- Free variant limits: Fish description says "no-cost variant ... intended for testing, prototyping, low-volume ... without production latency or availability guarantees" (text truncated in the API) [CURL description]. Caps are the generic free-model caps, applying to any ID ending `:free`: 20 requests/minute; per day 50 requests (under $10 credits ever bought) or 1000 (at least $10) [OK https://openrouter.ai/docs/api_reference/limits.md]. Counter visible via `GET /api/v1/key` -> `free_model_daily_requests {used,limit,remaining}`; a 429 carries `X-RateLimit-Limit/Remaining/Reset`. Negative credit balance gives 402 even for free models. A `models` fallback array can silently fall back to a paid model when the free one is rate-limited, so billing happens (guide). No speech-specific character caps stated for free variants.

## 4. `languages` per model

- Live `/audio/speech/models` and `/audio/speech/models/{id}` contain NO `languages` key for any model (searched all 39) [CURL], although the API reference/guide say it is a sibling of `supported_parameters` (BCP 47 tags). So framy cannot read languages from the API today; it must come from the guide table [OK tts.md "How the language is chosen"] plus maker docs. Re-check later: the field may be rolled out.
- Guide table (verbatim summary):
  - heygen-voice-1 / turbo: 39 languages; detected from text, or `provider.options.heygen.language`; with cloning the same option sets the recording language.
  - fish s2.1-pro: 83; s2-pro 80+; s1: 13; detected from text. drama-3: no list published.
  - seed-audio-1-0, seed-tts-3-0, qwen-audio-3.0 flash/plus, drama-3: no per-language list; test with a short request.
  - qwen3-tts-1.7b: 10 (zh, en, fr, de, it, ja, ko, pt, ru, es); from text.
  - gemini-3.8-flash-tts: 130+; 3.8-flash-lite: 100+; gemini-2.5 / 3.1 preview: 24 GA locales + 60+ preview; from text.
  - voxtral-mini-tts-3-0: 35 languages, preset voices in 22; chosen by voice; for others create a cloned voice at Mistral first (not via OR). 2603: en-US, en-GB, fr.
  - elevenlabs v4 90+, v3 70+, multilingual-v2 29, flash/turbo-v2.5 32, flash/turbo-v2 English; `language_code` option.
  - mai-voice-2.1 (+flash): 23 languages, from the voice locale prefix; mai-voice-2: en-US, fr-FR, de, es-MX.
  - grok-voice-tts-1.0: 20, every voice any language; `xai.language`. speechify: 48; assemblyai: 6; deepgram aura-2: 7 via voice suffix; kokoro: 8; csm/orpheus/flux: English.
- Russian/Ukrainian/Belarusian check [НЕ ПРОВЕРЕНО beyond the table]: Russian is explicit for qwen3-tts, mai-voice-2.1, fish s1 (Russian listed), elevenlabs/gemini/heygen/fish s2.x (big lists). Ukrainian/Belarusian are never named in the guide; the linked maker lists must be read per model.

## 5. Limits

- Input length: not a platform-level number. Stated per model: Seed Audio 1.0 input <= 3000 chars, audio <= 120 s, speed 0.5-2.0 (400 otherwise); HeyGen input <= 10,000 chars (tags counted); Speechify dialogue ~2 min pcm / ~6 min mp3 per request; Gemini `wav` output up to 32 MiB (24 kHz mono) and `max_prompt_tokens` 8192 / `max_completion_tokens` 16384 on the Gemini 3.8 endpoints [CURL]; MiniMax pcm > ~2.5 min -> 502. Others: not stated by OR [OK guide, OR create-speech reference]. Gemini 2.x/3.1 `max_prompt_tokens` not checked.
- `url` delivery: stores audio, signed URL valid 24 h, copy deleted within the next day; if storage/URL creation fails, audio up to 10 MiB (10,485,760 bytes) is returned as raw bytes, bigger returns 502; with ZDR or no workspace it streams raw bytes with no error, so check `Content-Type` before parsing JSON. [OK tts.md; zdr.md "Signed URLs for Generated Media"]
- Timeouts: the API reference lists 524 "Provider request timed out at edge network" and 529 "Provider overloaded" for `/audio/speech`; no timeout value or per-model time limit given [OK OR create-speech reference]. Other statuses: 400, 401, 402, 403, 404, 413, 429, 500, 502, 503. Non-streaming models (Seed Audio) are the likeliest 524 candidates [НЕ ПРОВЕРЕНО].
- Rate limits: paid models have "no platform-level request cap" (only provider limits and 402 credit-based in-flight budget); 429 can come from OR or from the provider; successful responses carry no `X-RateLimit-*` headers; 429 may include `Retry-After` when all providers gave hints. [OK limits.md]
- Batch: API reference for `POST /batches` lists `/v1/audio/speech` as an allowed endpoint [OK https://openrouter.ai/docs/api/api-reference/batch/create-a-batch.md], but the Batch guide says endpoints are only chat/responses/messages/embeddings, "Image or audio output: use the sync API. Batch returns text and embeddings", ~50% of the per-token price, up to 24 h, and no ZDR [OK https://openrouter.ai/docs/guides/features/batch-api.md]. Sources disagree. Not worth it for framy: the person waits for a result; speech is per character not per token (the 50% rule is stated for per-token price); and batch keeps data 30 days (conflicts with cloning privacy). Verdict: skip.
- ZDR / data_collection [OK zdr.md, data-collection.md, provider-logging.md]:
  - `provider.zdr: true` routes only to ZDR endpoints (plus Safety Retention endpoints if the account allows). `provider.data_collection: deny` excludes endpoints that may train/retain per provider policy. Both are in the speech request schema.
  - The speech endpoint tags show `mistral/zdr`, `mistral/eu`, `assemblyai/eu-north-1`, google-vertex/* variants (Vertex is Safety Retention from 2026-10-18, flagged content kept up to 90 days). For HeyGen, Fish, Seed (ByteDance), Together/Qwen the endpoint ZDR status is NOT in the endpoints API response I read (no data-policy field) and the provider-logging page text did not name them in what I extracted [НЕ ПРОВЕРЕНО].
  - Is the reference audio retained? OR does not store prompts unless the account opts into logging; OR downloads the reference URL and sends only bytes; whether the maker keeps the clip is the maker's policy. No cloning-specific retention statement found on any OR page. With `output_delivery: url` OR keeps the generated audio 24-48 h unless ZDR applies. Since cloning endpoints are mostly non-ZDR, a ZDR-enforcing account would just get no route for `input_references` requests (requests with references route only to endpoints whose capability flags allow them). Treat reference clips as personal data and show a consent text. [НЕ ПРОВЕРЕНО on maker retention]
  - CSAM screening of all inference requests incl. ZDR from 2026-10-27 may retain flagged content. [OK zdr.md]
  - 1% discount for opting in to OpenRouter's use of inputs/outputs: off by default. [OK data-collection.md]

## 6. Voice samples

- No API field with preview audio: the speech models JSON has only `voice.values` (names), no URLs; `/audio/speech/models/{id}` the same. No `/examples` endpoint (404). [CURL]
- Model pages (e.g. https://openrouter.ai/heygen/heygen-voice-1) carry embedded example "tiles" (challenges like `plain-sentence`, `one-word`, `other-language`, `bracketed-cue`) with real WAV/MP3 URLs: `https://model-assets.openrouter.ai/model-examples/heygen/heygen-voice-1-20261009/<uuid>/original-0.wav` (HTTP 200, `audio/wav`, CORS `*`, range requests OK) plus transcript, voice used (`nadine`), duration, ms, scores [CURL page HTML]. Counts today: heygen 12, fish s2.1-pro 13, gemini-3.8-flash-tts 11, eleven-v4 22 files. These are benchmark examples (one fixed voice mostly), not per-voice previews, and they are only in the page's hydrated state (not a public API): scraping would be fragile. Verdict: per-voice samples must come from the makers (ElevenLabs preview_url, Google voice samples page, etc.), not OR. Use the other research files for those.

## 7. Changes in the last months

No changelog page for the speech API exists in the docs index (the only "Changelog" is for the Ori CLI). So this is derived from the `created` timestamps of catalog entries [CURL the speech catalog] and doc text:
- 2026-04-19/24: first wave (voxtral-mini-tts-2603, gemini-3.1-flash-tts-preview, kokoro, csm, orpheus). 2026-05-15 grok-voice-tts-1.0. 2026-06-02 mai-voice-2. 2026-07-16 deepgram aura-2, minimax (no endpoint now). 2026-07-23 qwen-audio-3.0, mai-voice-2-flash. 2026-07-29 Fish s1, s2-pro, s2.1-pro (+ free). 2026-08-13 deepgram flux-tts.
- 2026-09-23 Gemini 3.8 TTS (flash, flash-lite); 2026-09-25 Seed Audio 1.0 (first multi-reference and image voice-design model); 2026-10-01 MAI-Voice-2.1; 2026-10-07 ElevenLabs v4/v4-turbo/v3 family (9 models); 2026-10-13 drama-3; 2026-10-14 HeyGen Voice (scene-image cloning); 2026-10-20 voxtral-mini-tts-3-0; 2026-10-26 HeyGen Turbo + free; 2026-10-28 AssemblyAI TTS; 2026-11-11 Speechify simba-3.5; 2026-11-20 gemini-2.5 flash/pro TTS (added late, older generation) and qwen3-tts-1.7b; 2026-11-25 seed-tts-3-0 (newest).
- Capabilities added over time (docs text): stateless cloning with `input_references`, multi-clip `@AudioN`, image references, `output_delivery: url` (24 h signed URL), per-turn `instructions` and multi-speaker `input` as turns array, `/audio/speech/models` with `endpoints`, batch API listing `/v1/audio/speech`, STT sibling API. Dates for these features are not published [НЕ ПРОВЕРЕНО].
- Scheduled: `fish-audio/s1`, `mai-voice-2`, `mai-voice-2-flash` expire 2026-12-31 [CURL `expiration_date`]. Outdated pairs from the catalog: Gemini 3.8 Flash TTS is "the successor to Gemini 3.1 Flash TTS Preview" [CURL description]; mai-voice-2 -> 2.1; s2-pro -> s2.1-pro (Fish naming, not stated by OR) [НЕ ПРОВЕРЕНО]; elevenlabs older v2/v2.5 vs v3/v4 (no deprecation notice).

## Surprises and gaps

1. Speech cost cannot be read from the response; framy needs `GET /generation` plus a fallback estimate, and the 401 stopped me from observing a real record.
2. `languages` is documented but not served.
3. Two catalogue "speech" models (MiniMax) have no endpoints; free variants are invisible to the speech list but usable.
4. Batch docs contradict each other; recommend not using.
5. Only Seed Audio takes multiple clips or an image alone; HeyGen needs a recording with its image.
6. OR does not retain reference audio by itself; maker retention not stated per endpoint here.
