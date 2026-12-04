# Speechify (Simba) TTS research, read 2 Dec 2026

Legend: [OK] = official page read today; [CURL] = public key-free endpoint queried today; [НЕ ПРОВЕРЕНО] = inference / not reachable without a key.

Main doc root: https://docs.speechify.ai/build/ (append `.md` for Markdown; index https://docs.speechify.ai/llms.txt and https://docs.speechify.ai/build/llms.txt; OpenAPI https://docs.speechify.ai/openapi.json). API base https://api.speechify.ai (also eu./us. pinned hosts). The old `docs.sws.speechify.com` / `api.sws.speechify.com` host stops serving 19 Jan 2027 [OK changelog 2026/10/17 title].

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `simba-3.5` / `speechify/simba-3.5` | CURRENT, recommended since 18 Oct 2026, launched 21 Oct | Maker list $15 / $12 / $10 per 1M chars (Starter/Pro/Scale); OpenRouter $15 per 1M chars on 4 December 2026 (`0.000015`/char, `discount: 0`); on 2 December $11.25 (`0.00001125`, `discount: 0.25`) | Maker: whole catalog (count not published; every voice speaks all 48 languages). OpenRouter: 20 | Maker yes (stored voice, paid plan, verified consent). OpenRouter: NO (`supports_voice_cloning:false`) | Maker: `preview_audio` URL field in `GET /v1/voices` (key needed). OpenRouter: no |
| `simba-3.2` / not on OpenRouter | CURRENT, English only, not deprecated; not replaced (3.5 recommended) | $10 / $8 / $6 per 1M | all English voices | yes (same stored voices) | same |
| `simba-3.0` / not on OpenRouter | CURRENT, API default when `model` omitted, not deprecated; 6 languages/7 locales | $10 / $8 / $6 per 1M | whole catalog | yes | same |
| `simba-english`, `simba-multilingual` (Simba 1.6) / not on OpenRouter | OUTDATED. Retired at API version 2026-09-21 (new workspaces get `400 model_retired`); since 2026-11-21 both ids are served and billed as `simba-3.5` | billed as simba-3.5 | n/a | n/a | n/a |
| `simba-dialogue-1.0` (endpoint `POST /v1/audio/dialogue`) / NOT on OpenRouter | CURRENT (only dialogue model), English only, `default:true` in the `dialogue_models` list | not published [НЕ ПРОВЕРЕНО] | English voices | not documented | n/a |

Sources: models table and `GET /v1/audio/models` sample https://docs.speechify.ai/build/guides/concepts/models.md [OK]; changelog https://docs.speechify.ai/build/changelog/llms.txt [OK]; pricing https://speechify.ai/pricing and changelog 2026/11/9 [OK]; OpenRouter `GET /api/v1/models/speechify/simba-3.5/endpoints`, `/audio/speech/models` [CURL].

## 1. Models: current vs outdated

- `simba-3.5`: 48 languages under one id, English included. Recommended; blind English listening test preferred it over 3.2 in 63% of comparisons (Speechify's own claim) [OK models.md]. Model "created" on OpenRouter 1794421740 (about 11 Nov 2026), canonical slug `speechify/simba-3.5-20261111` [CURL].
- `simba-3.2`: English-only streaming model. Not deprecated ("both stay available and are not deprecated") [OK]. Its price stays $10/$8/$6, so it is the cheap English option at the maker (cheaper than 3.5 list price).
- `simba-3.0`: default model when `model` omitted; en, de-DE, es-ES, es-MX, fr-FR, it-IT, pt-BR [OK].
- Simba 1.6 (`simba-english`, `simba-multilingual`): retired 2026-09-21 (version pin kept it until 2026-11-21), now routed to 3.5 and billed as 3.5 [OK models.md, changelog 2026/11/10]. Successor: `simba-3.5` (or `simba-3.2` for English). Note: they still appear with `retired_at`/`sunset_at` in `/v1/audio/models` only for workspaces pinned below 2026-09-21.
- Maker has `simba-3.2`, `simba-3.0`, `simba-dialogue-1.0` that OpenRouter lacks. OpenRouter has nothing the maker lacks. OpenRouter's speech model list (39 models) contains exactly one Speechify entry, `speechify/simba-3.5` [CURL].

### The "Speechify dialogue models" question
- The OpenRouter guide text ("Speechify dialogue models need a voice for every turn and at least two distinct voices... ignore per-turn `instructions`, don't support `speed`, about 2 min pcm / 6 min mp3") [OK OR TTS guide] refers to Speechify's `simba-dialogue-1.0`.
- Maker side: `GET /v1/audio/models` returns a separate `dialogue_models` array: `simba-dialogue-1.0`, "Multi-speaker model that renders a speaker-attributed script as one conversation with natural turn-taking", English only, endpoint `/v1/audio/dialogue`, English voices only, no pronunciations [OK models.md]. Changelog line: "`POST /v1/audio/dialogue` stays on `simba-dialogue-1.0`" (Simba 1.6 retirement entry, 2026/11/10 area) [OK].
- There is NO API reference page, no OpenAPI path and no guide for `/v1/audio/dialogue` on the docs site (fetched `.../v1/audio/dialogue.md` and guessed guide URLs: "Page Not Found"; openapi.json paths contain only voices paths among voice/dialog). So request shape, speaker limits and price are undocumented publicly [НЕ ПРОВЕРЕНО].
- OpenRouter does NOT list a dialogue model: `/audio/speech/models` has no id with "dialogue" except bytedance seed-tts-3-0, elevenlabs/eleven-v3-conversational, fish-audio s2/s2.1 (not Speechify) [CURL]. `speechify/simba-3.5`'s `supported_parameters` has only voice, response_format, speed [CURL]. Whether OpenRouter routes multi-turn `input` to Speechify dialogue behind `simba-3.5` is not shown anywhere; the guide wording suggests OpenRouter has (or plans) a dialogue-capable Speechify path but it is not a listed model today [НЕ ПРОВЕРЕНО]. Practical advice for framy: treat Speechify multi-speaker as unavailable on OpenRouter; use Gemini TTS or Fish S2 for dialogue there.

## 2. simba-3.5 request fields

### At the maker: `POST /v1/audio/speech` [OK api-reference/v1/audio/speech.md]
Auth `Authorization: Bearer <key>`. Not ElevenLabs/OpenAI-shaped: `input`, `model`, `voice_id`; no `voice_settings`.
| Field | Notes |
|---|---|
| `input` (req) | Plain text or SSML. Max 2,000 spoken chars (billed chars; SSML tags don't count); markup-included max 20,000. |
| `voice_id` (req) | Catalog or cloned voice id. |
| `model` | `simba-3.0` (default), `simba-3.2`, `simba-3.5`. |
| `language` | e.g. `fr-FR`, or bare `fr`; language of the text. If omitted the voice's locale decides (so for Russian text with an English voice, set `language`). |
| `audio_format` | `wav` (default), `mp3`, `ogg`, `aac`, `pcm`. |
| `output_format` | Overrides `audio_format`: `pcm_8000/16000/22050/24000/44100/48000`, `mp3_{22050,24000}_{32,64,96,128,160,192}`, `wav_24000`, `wav_48000`, `ulaw_8000`, `ogg_24000`, `aac_24000` (23 values) [OK audio-formats.md]. Default mp3 = 128 kbps (changelog 2026/8/18). `pcm_16000` is truly 16 kHz from version 2026-09-30. |
| `options.loudness_normalization` | bool, default false (-14 LUFS, -2 dBTP, 7 LU). |
| `options.text_normalization` | bool, default true. |
| `pronunciations[]` | up to 200 entries, `text` + `ipa` or `alias`, `case_sensitive`; works on 3.5 in all 48 languages incl. English since 17 Nov 2026; not billed. |
| `safety_identifier` | opaque end-user id (recommended for framy: hash of user id). |
| Response | JSON: `audio_data` (base64), `audio_format`, `billable_characters_count`, `speech_marks` (word timing), `output_format`. |

- Other endpoints: `POST /v1/audio/stream` (raw audio chunks, 20,000 spoken chars, same body, no wav output formats), `POST /v1/audio/stream/with-timestamps`, WebSocket `GET /v1/audio/stream/ws` (text-in streaming) [OK].
- No `speed`, `pitch`, `temperature`, `seed`, `stability`, `style` field. Prosody only through SSML: `<prosody rate|pitch|volume>`.
- Rate/format of pcm headerless: consumer must be told the rate.
- Limits: 2,000 chars per `/speech`; 20,000 chars per stream request; Free 3 concurrent / 1 rps, Starter 15/20, Pro 30/40, Scale 60/80 per account [OK api-limits.md]. Max audio length not stated beyond the character cap [НЕ ПРОВЕРЕНО].
- Latency: 3.2 median first audio 47 ms (WS) / 64 ms (HTTP stream) on 9 Oct 2026; no numbers for 3.5 found [OK latency.md title].

### Delivery control
- SSML applied by 3.5/3.2/3.0: `<break>`, `<prosody rate>` (x-slow..x-fast or -50%..+9900%), `<prosody pitch>` (-83%..+100%), `<prosody volume>` (-60dB..+20dB, etc.), `<sub alias>`. NOT applied (accepted silently): `<emphasis>`, `<speechify:style emotion>` [OK ssml.md, emotion-control.md].
- Emotion: none on current models. Emotion tag values (angry, cheerful, sad, terrified, relaxed, fearful, surprised, calm, assertive, energetic, warm, direct, bright) worked only on Simba 1.6, now gone.
- No delivery-instructions / style prompt field, no inline tags like `[laugh]` (none documented) [OK; absence not proven beyond docs read].

### Through OpenRouter (`POST /api/v1/audio/speech`, model `speechify/simba-3.5`) [CURL + OR TTS guide]
- `voice`: enum of 20 ids (below); the guide says `voice` is optional for Speechify (one of few providers accepting no voice) [OK OR create-speech reference]. Default voice when omitted: not stated [НЕ ПРОВЕРЕНО].
- `response_format`: `mp3`, `pcm` only. (Maker also has wav/ogg/aac/ulaw and explicit rates: not reachable.)
- `speed`: 0.5 to 2 (OpenRouter field; Speechify has no native speed, so OpenRouter probably maps it to SSML prosody rate [НЕ ПРОВЕРЕНО]). Default presumably 1.
- `provider.options.speechify.language` (BCP 47) selects language; without it the voice's locale applies [OK OR TTS guide]. The `speechify` options object is a free-form object in the schema (`additionalProperties: {}`) [OK OR create-speech reference]; other keys (model switch, pronunciations, options, output_format, safety_identifier) are NOT documented as passed through [НЕ ПРОВЕРЕНО].
- Endpoint flags: `supports_voice_cloning:false`, `supports_multiple_audio_references:false`, `supports_image_reference:false`, `supports_diarization:false` [CURL]. So no cloning/ref audio via OpenRouter.
- Input string only for single voice; list-of-turns input ignores `instructions` and requires dialogue model (not available, see above).
- Not reachable via OpenRouter: simba-3.2/3.0 (cheaper English), stored voices and cloning, `pronunciations`, `output_format`, wav/ogg/aac, streaming endpoints/WebSocket, speech marks, loudness normalization, dialogue.
- Real cost after a run: OpenRouter bills prompt rate per input char ($15/M on 4 December 2026; $11.25 on 2 December); exact usage field in the response not checked (no POST) [НЕ ПРОВЕРЕНО]. At the maker the response carries `billable_characters_count` (exact billed chars).

## 3. Voices

### Maker catalog
- `GET /v1/voices` (needs key; 401 without) lists the shared catalog plus workspace clones; paged (default 50, max 200, `cursor`, `has_more`); filters `type` (personal|shared), `locale` (prefix match), `gender` (male|female|not_specified), `model`, `project_id`. Each voice: `id`, `display_name`, `gender`, `locale`, `models[]` (each with `languages[]` {`locale`, `preview_audio`}), `type`, `avatar_image`, `preview_audio` (string URL or null), `staff_pick_rank`, `tags`, `can_manage`, `project_id` [OK voices/get.md, openapi.json].
- Total catalog size is not published. Voice language: every voice speaks all 48 languages on 3.5 but keeps the accent of its recording; use a voice native to the language (staff picks) [OK language-support.md].
- Per-voice preview audio: published as URL fields in the API (`preview_audio`, plus per-language `models[].languages[].preview_audio`), so the CLI can fetch them after listing with a key. Whether the URLs are public (no auth) is [НЕ ПРОВЕРЕНО] (could not call the list without a key). No key-free samples page found.
- Staff picks per locale (voice id; name; gender) [OK language-support.md, full table]:
  - en-US: harper_32 (F), wyatt_32 (M), geffen_32 (F), dominic_32 (M), george (M), henry (M), carly (F), oliver (M)
  - en-GB: beatrice_32 (F), imogen_32 (F), edmund_32 (M), hugh_32 (M)
  - ru-RU: `tikhon` (shown "Vladimir", M), `savva` (shown "Aleksey", M), `vasilisa` (F)
  - uk-UA: zoriana (F), ostapp (M, id with double p), yarema (M), lesia (F). Belarusian (be): no staff-pick row.
  - de-DE: henrik-agent (M), runa-agent (F), benedikt-agent (M); fr-FR: isabelle-agent (F), romain-agent (M), augustin-agent (M); es-ES: vega, guille, unai, iness, lola; es-MX: fidel-agent, gabi-agent, ramon-agent, chuy-agent; it-IT: benedetta-agent, daniele-agent, rosanna, stefano-agent, vittoria; pt-BR: fabio-agent, leticia-agent, cristiane-agent, thiago, patricia-agent, wesley; pt-PT: madalena, gaspar, vasco, iris; ja-JP: saku, tsumugi, shiorii, ritsu; ko-KR: da-on, yun-seul, han-gyeol, do-yun; zh-CN: xubai, yanchuan, tinglan, nanxu; hi-IN: mihika, shlok, kathan; ar-AE: aseel, taym, jad; tr-TR: yusuf, elif; pl-PL: kajetan, iga, tymon, jagna. (About 45 more locales in the page; use it as the source for a locale-to-voice map.)
- Languages (48, codes): ar be bn bs my ca zh hr cs da nl en fi fr ka de el gu he hi hu id it ja kk ko la ms mr no fa pl pt ro ru sr sk sl es sv tl ta te th tr uk ur vi. Not in the 48: Estonian, Cantonese [OK].
- Language is chosen by the `language` request field (BCP-47, bare or with region); fallback = voice's own locale.

### OpenRouter's 20 voices [CURL]
`geffen_32, alec, alfonso, alicia, alton, amon, ankit, anthony, archie, arun, beatrice_32, belinda, benjamin, bertha, beth, beverly, brenda, bridget, bwyneth, byronagent`.
- Known from the maker table: geffen_32 = en-US female, beatrice_32 = en-GB female. The other 18 (alec, alfonso, alicia, alton, amon, ankit, anthony, archie, arun, belinda, benjamin, bertha, beth, beverly, brenda, bridget, bwyneth, byronagent) are not in any public table I read; their locale/gender are unknown without the key-only `GET /v1/voices` [НЕ ПРОВЕРЕНО]. Names suggest English (and possibly Indian English: ankit, arun) voices. Gender could be guessed from names but that is inference.
- Surprise for framy: OpenRouter exposes none of Speechify's native non-English staff picks (no tikhon/vasilisa, no Ukrainian voices). Russian through OpenRouter means an English-accent voice with `language: ru` (accent warning from the docs applies).
- OpenRouter has no voices list with locales or preview URLs for this model: `/audio/speech/models` gives only the id enum [CURL].

## 4. Voice cloning (maker only)
[OK voice-cloning overview/consent/API pages, api-reference/v1/voices/post.md]
- Type: stored voice made by a separate call, then used by `voice_id` on any speech endpoint. Not stateless. Zero-shot only for self-serve; "fine-tuned" (hours of audio) via sales (legacy 1.6 tiers).
- Plan: paid plans only (Starter and above; Free gets `voice_cloning_not_included` / 402). No stated limit on number of voices ("no limit to the number of voices"; error code `too_many_voices` exists, so some cap may exist) [НЕ ПРОВЕРЕНО]. No separate price for creating a voice found; synthesis billed as usual [НЕ ПРОВЕРЕНО for creation fee].
- Flow (2 legs, verified consent mandatory since 2026-09-23, old `consent` form switched off):
  1. `POST /v1/voices/consent-challenges` JSON `{full_name}` -> `{id, phrase, expires_at}`; single use; short-lived (use `expires_at`); tighter rate limit.
  2. Speaker records reading the phrase exactly (5-30 s, <=25 MB, any common container, same person as the sample).
  3. `POST /v1/voices` multipart: `name` (req), `gender` (req; male|female|not_specified), `locale` (optional, e.g. en-US), `sample` (req; 10-30 s clean speech, under 1 minute, under 5 MB), `avatar` (opt), `consent_challenge_id` (req), `consent_recording` (req); header `Idempotency-Key` recommended. Returns the voice object (`id` = `voice_id`). No transcript needed.
- Language: record in the language you will generate; the clone keeps the recording's accent in other languages (deliberate).
- Works on simba-3.5, 3.2 (English clones only), 3.0.
- Region block: cloning refused with 403 `voice_cloning_unavailable_in_region` based on the IP of the machine sending the request (server IP, not end user) [OK]. Relevant for framy (server-side call) and for the Mini App. Jurisdiction list not published.
- Lifetime: no expiry stated; voice belongs to the workspace until deleted. `GET /v1/voices/{id}`, `DELETE /v1/voices/{id}`, `GET /v1/voices/{id}/sample` (WAV of the original sample) [OK manage.md]. Per-key/project scoping exists.
- Voice design from text/image: none found.
- Watermark: Speechify offers `POST /v1/audio/watermark/detect` (with key) and `/verify` (no credential) [OK changelog 2026/8/28-29 titles]. Content-policy screening of input text; refused = 400 `content_policy_violation`, not billed.
- Consent implication for framy: the person must be able to record a live consent phrase through the UI; can't be done from a file alone. This is heavier than other providers' stateless cloning. Not reachable via OpenRouter anyway.

## 5. Pricing
- Maker (https://speechify.ai/pricing, changelog 2026/11/9 [OK]): simba-3.5 list $15 (Free/Starter) / $12 (Pro) / $10 (Scale) per 1M characters; simba-3.0 and 3.2 $10 / $8 / $6. Launch offer (3.5 at 3.0 rates) ended 21 Nov 2026; new rates from 22 Nov. Plans: Free $0 (500K chars/month, i.e. 333K of simba-3.5, pauses at end), Starter $10/month (balance of $10 usage = 2M chars of 3.0/3.2 or 1.3M of 3.5, top-up allowed). Pro and Scale fees not captured (page truncated in my read) [НЕ ПРОВЕРЕНО]. Spend limits per key (402 `spend_cap_exceeded`). Billed unit = spoken characters (SSML tags excluded, `<sub>` counts its alias; one code point = one char).
- OpenRouter, 4 December 2026: $15 per 1M chars, equal to the maker's Starter list price [CURL: `pricing.prompt 0.000015`, `discount 0`]. On 2 December it was $11.25 with a 25% discount; the discount is gone. Pro ($12) and Scale ($10) at the maker are cheaper. Cheaper maker route exists only with 3.2/3.0 for English ($6-$10).
- Known after a run: maker returns `billable_characters_count`; workspace usage/balance endpoints exist (`/v1/workspaces/current/usage`, `/balance`). OpenRouter: via its generation/usage accounting [НЕ ПРОВЕРЕНО].
- No minimum charge found.

## 6. Other things in the maker API framy may want
- Speech marks (word timing) in the response and `/stream/with-timestamps` [OK].
- Pronunciation dictionary field (names, brands) in 48 languages [OK].
- Watermark verification, projects, webhooks, per-key spend caps, `safety_identifier`.
- Docs MCP server https://docs.speechify.ai/_mcp/server (no key; tool `searchDocs`), possible way to ask about `/v1/audio/dialogue`; not queried (POST).
- Python/TS SDKs; GitHub org Speechify-AI.

## 7. Recommendations for framy (for the orchestrator to weigh)
1. Via OpenRouter only `speechify/simba-3.5` exists; ship it as: text, voice (20 ids), `provider.options.speechify.language`, `speed` 0.5-2, `response_format` mp3/pcm, price $15/1M chars (4 December 2026), no cloning, no dialogue, no samples.
2. Direct Speechify is not one of the three framy providers, so cloning for this maker would require adding a fourth provider. Not recommended unless cloning with Speechify is wanted.
3. Do not list dialogue for OpenRouter-Speechify.

## 8. Not verified
- The key-only `GET /v1/voices` content: total voices, 18 of 20 OpenRouter voices' locale/gender, whether `preview_audio` URLs are public.
- `POST /v1/audio/dialogue` shape, limits, price (no public docs).
- OpenRouter pass-through beyond `language` and whether `speed` maps to SSML.
- Default voice on OpenRouter when `voice` omitted.
- Pro/Scale plan fees, cloning creation fee, voice cap.
