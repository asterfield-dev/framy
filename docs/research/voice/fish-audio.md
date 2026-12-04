# Fish Audio TTS: research for framy (read 2026-12-02)

Raw downloads (docs as .md, openapi.json) are not copied; every URL is in the text.

Rechecked 4 December 2026 (15:49-16:05 UTC): the claims about OpenRouter, the free ids, the s1 successor and the cloning flags below were wrong or stale two days after the snapshot and are corrected in place, each with its date. A free live run through OpenRouter on 4 December 2026 with `fish-audio/s3-pro:free` cost $0 and accepted `voice`, `instructions`, `speed`, `mp3` and `pcm` (`wav` refused), a multi-speaker input, one cloning clip and a language option; `fish-audio/s2.1-pro-free:free` also answers (Fish routes it to S3 Pro free).

## Summary table

| Model id (Fish / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `s3-pro` / OpenRouter: `fish-audio/s3-pro:free` only; the paid `fish-audio/s3-pro` has no endpoint (4 December 2026) | **current, recommended** (Fish docs, Dec 2026). Successor of S2.1-Pro. Free tier `s3-pro-free`: fair use, no `latency: low` | $15 / M UTF-8 bytes | public library (~1000 reachable by API, 455 `licensed`) + own models | yes (stateless `references` via msgpack, or stored model) | yes (library API `samples[].audio` URL) |
| `drama-3` / `fish-audio/drama-3` | **current** (expressive branch, a sibling of S3 Pro, not a replacement) | Fish list $50 / M bytes; promo $10 through 2026-12-14 08:00 UTC. OR shows $10 now | same library | yes | yes |
| `s2.1-pro` / `fish-audio/s2.1-pro` | **legacy**: still served, replaced by `s3-pro` (docs "Legacy Models"); still the default for requests with no `model` header (4 December 2026) | $15 / M bytes (OR: $15 / M bytes) | same library | yes | yes |
| `s2-pro` / `fish-audio/s2-pro` | **legacy**: previous generation, replaced by S2.1-Pro, then S3 Pro | $15 / M bytes | same library | Fish: yes; OR flag `supports_voice_cloning` false on 2 December, true on 4 December 2026 | yes |
| `s1` / `fish-audio/s1` | **deprecated, retires 2026-12-31**; afterwards requests are served and billed as `s2.1-pro` | $15 / M bytes | same library | Fish: yes; OR: no | yes |
| `s2.1-pro-free` / `fish-audio/s2.1-pro-free:free` | Fish, 4 December 2026: replaced by `s3-pro-free`; requests are routed there and stay free. OR lists it at $0 with a live endpoint | OR: $0 | same library | OR flag: yes | yes |

Also at Fish only: `voice-design-1` (POST /v1/voice-design, $0.01 per successful request), `live3` (full-duplex agent platform, not a TTS endpoint for framy), `POST /v1/audio/infill` (drama-3 edit of a take).

## 1. Models, status, sources

- [OK] https://docs.fish.audio/developer-guide/models-pricing/models-overview.md: "Text to speech: S2.1-Pro branches into three model series. S3 Pro is for accurate, steady speech, Drama 3 for directed performances, and Live 3 for full-duplex conversation." Lineage: S1 (deprecated) -> S2-Pro -> S2.1-Pro -> {S3 Pro, Drama 3, Live 3}. Table: `s2.1-pro` Legacy, `s2-pro` Legacy, `s1` "Deprecated, retiring December 31, 2026".
- [OK] https://docs.fish.audio/developer-guide/models-pricing/deprecations.md: S1 retires 2026-12-31; after that date requests that specify `s1` are served and billed as `s3-pro` (page of 4 December 2026; on 2 December it said `s2.1-pro`). `s2.1-pro-free`: "replaced by `s3-pro-free`. Requests that send `model: s2.1-pro-free` are routed to `s3-pro-free` and stay free" (4 December 2026; the 2 December text, "taken offline ... served and billed as the default model ... 402", is gone from the page). speech-1.5/1.6 deprecated 2026-02-28.
- [OK] https://docs.fish.audio/developer-guide/models-pricing/models/s3-pro.md: `s3-pro` is "most capable", Fish benchmarks as of Dec 2026 (AA Speech Arena tied #1, pronunciation robustness #1). Switching from s2.1-pro is one header change.
- Release dates on OpenRouter [CURL]: s2.1-pro / s2.1-pro-free / s2-pro / s1 created 2026-07-29 (`created` 1785353732-4); drama-3 created 2026-10-13 (endpoint `drama-3-20261013`). On 2 December S3 Pro appeared nowhere in `GET /api/v1/models?output_modalities=speech`. As of 4 December 2026 15:49 UTC it lists 6 fish ids; `fish-audio/s3-pro:free` has `created` 1796082674 (2026-11-30), canonical `fish-audio/s3-pro-20261202`, price 0, `expiration_date` null. `/audio/speech/models` still lists only drama-3, s1, s2-pro, s2.1-pro. [CURL]
- OpenRouter `expiration_date` 2026-12-31 on `fish-audio/s1` [CURL], matching Fish.
- On OR `s3-pro` is absent as a paid model (`endpoints: []`) and present as `:free` only (4 December 2026). Absent at Fish API: none; all OR models exist at Fish, the free ids as aliases of `s3-pro-free`.
- Drama 3 vs S2.1 Pro [OK drama-3.md, models-overview.md]: Drama 3 is a separate model branched from S2.1-Pro for "directed performances" (free-form direction in brackets, sounds/pauses, paired tags, experimental mid-line language switch `<french>…</french>`, phoneme tags, audio infill). It costs 3.3x more at list price ($50 vs $15). S3 Pro is the steady/accurate production model. Same endpoint, same request body; only the `model` header differs. Unknown/missing `model` header silently falls back to `s2.1-pro` (billed so).

## 2. Fish native API (`POST https://api.fish.audio/v1/tts`) [OK text-to-speech.md + openapi.json]

Model selected by HTTP header `model: s3-pro|drama-3|s2.1-pro|s2-pro|s1|s2.1-pro-free`. Body JSON or msgpack (msgpack required for inline `references` audio bytes). Response: chunked audio bytes.

| Field | Details |
|---|---|
| `text` | required. No documented max chars; internally chunked (`chunk_length` 100-300, default 300). Free-tier blog: "no hard character cap". [НЕ ПРОВЕРЕНО] hard per-request limit on paid |
| `reference_id` | string (voice model id) or array of strings (multi-speaker) |
| `references` | inline zero-shot clones: `[{audio: bytes, text: transcript}]` (2D array for multi-speaker). WAV/MP3/FLAC per OpenAPI ("10-30 s recommended") |
| `format` | `wav`, `pcm`, `mp3` (default), `opus` |
| `sample_rate` | wav/pcm 8/16/24/32/44.1 kHz (default 44.1); mp3 32/44.1 kHz; opus 48 kHz |
| `mp3_bitrate` | 64 / 128 (default) / 192 |
| `opus_bitrate` | -1000 (auto) / 24000 / 32000 / 48000 / 64000 |
| `prosody.speed` | 0.5-2.0, default 1.0 |
| `prosody.volume` | dB, default 0 |
| `prosody.normalize_loudness` | bool, default true (S2 family; no effect on s1) |
| `temperature`, `top_p` | 0-1, default 0.7 each. S3 Pro: "sampling and chunking parameters are managed automatically" (they are ignored) |
| `language` | BCP-47 tag, ONLY for text normalization and timestamps; not passed to the model; does not change voice or accent. Language is detected from text |
| `normalize` | bool default true (S3 Pro: context-aware, 11 Tier-1 languages) |
| `latency` | `low` / `balanced` (default) / `normal` |
| `max_new_tokens` 1024, `repetition_penalty` 1.2, `min_chunk_length` 50, `condition_on_previous_chunks` true, `early_stop_threshold` 1, `features` (`["quality-guard"]`) | engine knobs |
| `pronunciation_dictionary` | up to 3 dictionaries (by id+version or inline items, phoneme or alias) |

Streaming: HTTP chunked, SSE with word timestamps (`/v1/tts/stream/with-timestamp`), WebSocket TTS. Latency: S3 Pro median TTFA about 40 ms (`low`) / 60 ms (`balanced`) server side (Fish claim). S2-Pro 100 ms (Fish claim).

Languages [OK]: S3 Pro 68 (4 tiers; list in s3-pro.md; Tier 1: en, ja, de, ko, es, ru, ar, fr, pt, hi, zh). S2.1-Pro 83, S2-Pro 80+, S1 13 (en, zh, ja, de, fr, es, ko, ar, ru, nl, it, pl, pt). Drama 3: OR text says "80+ languages". Russian is Tier 1 on S3 Pro; Ukrainian Tier 3 (Conversational); Belarusian NOT in S3 Pro's list (S2 Tier-3 list contains `be`). Language is chosen from the text, not a parameter.

Delivery control [OK]:
- S2 family, S3 Pro, Drama 3: free-form `[bracket]` directions anywhere in text, not a fixed set: `[whispers sweetly]`, `[laughing nervously]`; common: `[whisper] [laugh] [emphasis] [sigh] [gasp] [pause] [angry] [excited] [sad] [surprised] [inhale] [exhale]`.
- Paired tags (S3 Pro and Drama 3): `<whisper> <emphasis> <soft> <fast> <slow> <stress> <forceful>` wrapping words.
- Drama 3 extras: sounds/pauses in brackets, directions in any language, `<french>`, `<spanish>`, `<german>`, `<japanese>`, `<chinese>`, `<korean>`, `<italian>` language tags (experimental), `<|phoneme_start|>…<|phoneme_end|>` (English CMU Arpabet, Chinese pinyin, Japanese romaji).
- S1: `(parenthesis)` tags, ~64 expressions; S2 does not interpret them. Dead after 2026-12-31 anyway.
- There is no separate instructions field at Fish; OpenRouter's `instructions` is simply prepended in brackets (see section 4).

Multi-speaker [OK]: `reference_id: ["id0","id1",...]` plus `<|speaker:0|>`, `<|speaker:1|>` tags before each turn. Supported on S2 family, S3 Pro, Drama 3; not S1. No documented speaker count limit. [НЕ ПРОВЕРЕНО] any maximum.

## 3. Voice library and samples

Native list API [CURL, no key]: `GET https://api.fish.audio/model?page_size=100&page_number=N&language=ru&title=…&tag=…&sort_by=score|task_count|created_at&licensed=true&author_id=…`. Works anonymously (HTTP 200 today). Also `GET /model/{id}` (anonymous works, checked with Adrian).
- Page size max 100. **Result window is capped at 1000** (`window_limited: true`, `total: 1000`, `total_is_exact: false`) for en/ru/uk/zh/ja and the unfiltered list. So the library has more than 1000 public voices per language; only the top 1000 per query are reachable. `language=be`: 693 exact. `licensed=true` (voices Fish has rights for): 455 exact.
- Each item [CURL]: `_id` (use as `reference_id`), `title`, `description`, `tags` (gender, age, style, e.g. `female`, `old`, `narration`), `languages` (array of codes, e.g. `["ru"]`, `["en","ru"]`), `state` (`trained`), `visibility`, `licensed`, `like_count`, `task_count`, `author{nickname,avatar}`, `default_text`, `cover_image` (relative path), and **`samples[]` with `{title, text, task_id, audio}` where `audio` is a direct MP3 URL** like `https://platform.r2.fish.audio/task/<task_id>.mp3`. HEAD on one such URL returned 200 `audio/mpeg`, 218 KB, public, CDN-cached [CURL]. In the first 100 `licensed` voices all 100 had a sample.
- Samples are MP3 of the voice reading `samples[].text` (the sample's language is that of the text). Quality varies; user-generated voices can be profane/NSFW (a top Russian voice sample contains profanity). A framy catalog should prefer `licensed=true` and filter by `dmca_taken_down`, `takedown_category`.
- Also no fixed enum of voices: the library is user-generated and changes. Voice ids from docs: Adrian `bf322df2096a46f18c579d0baa36f41d` (EN-US male), Delia `c70cfb98867a4bfb9ae20d2401257b92` (EN-US female), Sheila `f3a2b90078d54a65af4b95f63bc7798e` (EN-US female) [OK drama-3.md].
- No default voice: if neither `reference_id` nor `references` is sent Fish synthesizes with a default/random voice [НЕ ПРОВЕРЕНО]; the doc does not say. OpenRouter's `voice` for Fish models is `type: unknown` [CURL] (no list).
- Open questions: whether a voice can be used with any model/language (S3 says "any Voice Library voice"); cross-language use works per Fish ("works across all 83 languages", blog) [OK, vendor claim].

## 4. Through OpenRouter

[CURL] `GET /api/v1/audio/speech/models/fish-audio/{slug}` for s2.1-pro, s2-pro, s1, drama-3 (the `:free` slug returns 404 on this route but appears in `/api/v1/models` and endpoints API):
- `output_modalities[0].supported_parameters`: `voice: {type: unknown}`, `response_format: enum [mp3, pcm]`, `speed: range 0.5-2`, `instructions: {type: unknown}`. Same for all five. So via OR: only mp3 and pcm (no wav, no opus, no sample_rate, no bitrate), speed only (no volume, temperature, latency, language).
- `input_modalities`: s2.1-pro, drama-3 (and the free): `audio references min 1 max 1` (single reference clip). s2-pro and s1: text only.
- Endpoint flags [CURL]: `supports_voice_cloning` true for s2.1-pro, s2.1-pro-free, s3-pro:free, drama-3; false for s2-pro and s1 on 2 December, true for both on 4 December 2026 (works live on these two: not checked). `supports_multiple_audio_references` false everywhere. `supports_image_reference` false. `supports_diarization` false.
- Pricing [CURL]: `prompt` 0.000015 for s2.1-pro, s2-pro, s1 ($15 / M); drama-3 0.00001 ($10 / M; this is Fish's promo price; list is $50 after 2026-12-14, whether OR raises it is unknown); free 0. OR's page labels the unit "UTF-8 bytes" (https://openrouter.ai/fish-audio/s2.1-pro, "$15 /M UTF-8 bytes"), while OR's TTS guide says "most models priced per character" (OR TTS guide) [sources disagree on wording; Fish bills bytes. For Cyrillic text one char = 2 bytes, so Russian costs 2x per character]. No markup visible: OR price equals Fish list price. Fish also bills the extra characters OR adds (`instructions` brackets and speaker tags) [OK OR TTS guide].
- Fish notes [OK OR TTS guide]: `instructions` "is added to the text the same way [as brackets], at the start of the input or of each turn"; multi-speaker: OR sends one `reference_id` per distinct turn voice and `<|speaker:N|>` tags; S1 returns 400 on multi-speaker; **reference audio cannot be combined with multi-speaker**. So `voice` string is presumably forwarded as Fish `reference_id` [НЕ ПРОВЕРЕНО: the guide does not state that `voice` = `reference_id`; the brief states it].
- Cloning via OR [OK OR TTS guide]: stateless `input_references` with `input_audio` (base64 or `data:` URI or public URL downloaded by OR) plus optional `text` part with transcript ("Fish Audio sends each clip's transcript to the model"). Exactly one clip. Clip format/length limits not published on OR; Fish side: wav/mp3/flac, 10-30 s recommended. Not reachable via OR: stored voice creation (`POST /model`), voice design, infill, wav/opus, volume, latency, language, sampling params, pronunciation dictionaries, timestamps. S3 Pro is reachable only as the free id (4 December 2026).
- `provider.options.fish-audio`: the OR schema lists the key `fish-audio` as `additionalProperties: {}` (free-form) [OK OR create-speech reference]; no documented keys. [НЕ ПРОВЕРЕНО] anything is read from it.
- Languages on OR [OK OR TTS guide]: 83 (S2.1 Pro), 80+ (S2 Pro), 13 (S1), drama-3 "no per-language list". Detected from text.
- Max input: OR guide gives no Fish-specific limit [НЕ ПРОВЕРЕНО] (HeyGen 10,000, others stated).

## 5. Free variants `fish-audio/s2.1-pro-free:free` and `fish-audio/s3-pro:free`

- OR [OK page https://openrouter.ai/fish-audio/s2.1-pro-free:free + CURL]: "no-cost variant of Fish Audio S2.1 Pro, intended for testing, prototyping, and low-volume applications ... without production latency or availability guarantees". Price 0; clone flag true; single clip. Uptime 1d 99.83%.
- No TTS-specific limits published. General OR rule for free models [OK https://openrouter.ai/docs/faq.md]: 50 requests/day, or 1000/day with at least 10 credits purchased.
- Fish's own free tier: fair use, no hard character cap, no SLA, requests may be retained for model improvement [OK blog https://fish.audio/blog/s2-1-pro-free-api/ and changelog]. On 2 December this read "that free period ended 2026-11-30 and the model was taken offline at Fish". As of 4 December 2026 Fish says `s2.1-pro-free` is replaced by `s3-pro-free` and routes its requests there, still free (deprecations.md and changelog of 2 December). `s3-pro-free` is the same model at $0 "for testing, prototyping, and development, under fair-use limits and without the TTFA, DPA, and ZDR guarantees"; `latency: "low"` is not available on it; no end date is stated. OR lists both ids at $0 with live endpoints and no `expiration_date`. OR's limits for any `:free` id (openrouter.ai/docs/api/reference/limits.md, 4 December 2026): 20 requests a minute, 50 a day under $10 of credit bought, 1000 a day from $10. A free live run of `fish-audio/s3-pro:free` on 4 December 2026 cost $0 (see the note at the top). Not production-grade by Fish's own words, so S2.1 Pro stays the default.

## 6. Cloning at Fish [OK voice-cloning.md, create-model.md, openapi.json]

1. Stateless (instant): `references: [{audio, text}]` in `/v1/tts`, msgpack body required. Nothing stored. Transcript required in the schema (`text` required; accuracy "important"). Formats wav/mp3/flac (OpenAPI), 10-30 s recommended; several clips allowed.
2. Stored voice model: `POST /model` multipart (`type=tts`, `title`, `voices` 1-20 files, `texts` up to 20 (ASR if omitted), `train_mode=fast` (instant), `visibility` private default / unlist / public (public downgraded to private; publish via web), `enhance_audio_quality` default on, `tags`, `description`, `cover_image`, `voice_design_signatures`). Files wav/mp3/m4a/opus; at least 10 s per clip, 1-2 min improves fidelity. State created -> trained (fast: usually already trained). Update/Delete/Get/List endpoints exist (`self=true` lists own). No documented lifetime expiry, quota, or creation price found [НЕ ПРОВЕРЕНО: quota per plan]. Creation appears free (not in pricing page).
3. Consent [OK best-practices/voice-cloning.md]: "Only clone voices you have permission to use" (own voice, or written permission; no celebrities). Policy text only; no API consent field or attestation found. Professional Voice Clone (verified studio-quality, web app only).
4. Voice design [OK voice-design.md]: `POST /v1/voice-design` header `model: voice-design-1`, body `{instruction, reference_text, language, n}`, returns `candidates[]` with `audio_base64` WAV (+ `sample_rate`, `duration_ms`), $0.01 per request regardless of n; candidate `signature` can be passed to `POST /model` to store. Text-only, no image input at Fish.

## 7. Pricing and cost accounting

- Fish [OK pricing-and-rate-limits.md]: TTS per UTF-8 byte of input text: s3-pro / s2.1-pro / s2-pro / s1 $15 per M bytes; drama-3 $50 per M (promo $10 through 2026-12-14). "1M bytes is about 180,000 English words, about 12 hours of speech". Latin text is 1 byte/char; Cyrillic 2 bytes/char (UTF-8, [НЕ ПРОВЕРЕНО] that Fish counts exactly bytes of the final text including tags; pronunciation alias expansions are billed, phoneme rules not). Bracket tags and speaker tags count as text. No minimum charge documented. Plans: PAYG concurrency 5; Starter $20 -> 10, Growth $100 -> 15, Scale $500 -> 50.
- Real cost after a run: no cost field documented in the TTS response (raw audio stream). Compute from `len(text.encode('utf-8'))`. [НЕ ПРОВЕРЕНО] whether Fish returns a usage header. OpenRouter: check OR generation endpoint / `usage` in generation record (not read here).
- New accounts may get one-time free API credit (quickstart).
- 402 when no credit (`s3-pro` at Fish is billed to credit; `s3-pro-free` is the no-credit route).

## 8. Things framy should know

- As of 4 December 2026 the newest model, `s3-pro`, is reachable through OpenRouter only as `fish-audio/s3-pro:free`; the paid model needs Fish direct (a fourth provider next to OpenRouter, AI Studio and SpaceXSI) or a later OR release. Through OR the paid options are `s2.1-pro` (legacy) and `drama-3`.
- OR `voice` is free-form; to give users a voice picker framy must call Fish's anonymous `GET /model` itself (no Fish key needed) and pass the `_id` as `voice` to OR. Verify that OR forwards `voice` as `reference_id` with one cheap real call (not done here, rules forbid).
- Library caveats: capped at 1000 reachable items per query, user-generated, mixed quality and content. `licensed=true` gives 455 curated voices; tags and `languages` give gender and language. For russian: filter `language=ru`.
- Drama 3 has the OR price promo ending 2026-12-14; price will likely jump 5x at list. Catalog should read price from OR `/models` each time rather than hard-coding.
- S1: remove from catalog; expires 2026-12-31 (OR `expiration_date`).
- Suggested framy catalog entries via OR: `fish-audio/s2.1-pro` (speed 0.5-2, mp3/pcm, instructions, bracket tags, multi-speaker, one reference clip), `fish-audio/drama-3`. Skip s2-pro (superseded), s1 (expiring). Free ids: `s3-pro:free` is offered as a free-only model (4 December 2026); `s2.1-pro-free:free` is a duplicate of it and stays hidden.

## Not verified

- Whether OR forwards `voice` as `reference_id`; whether OR's `speed` maps to `prosody.speed`.
- Max input length via OR or at Fish.
- How long `fish-audio/s3-pro:free` stays free: no end date on OR or at Fish (4 December 2026).
- Whether OR will change Drama 3 price after Dec 14.
- Cloning clip length limits via OR; stored-voice quota/expiry; consent enforcement beyond policy text.
- Exact tag list for S3 Pro beyond docs examples (open-ended).
- Emotions page (`developer-guide/core-features/emotions.md`) was downloaded but not read in full.
