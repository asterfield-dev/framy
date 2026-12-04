# MiniMax speech (TTS) research, read 2 December 2026

Rechecked 4 December 2026 (15:49-16:05 UTC): both models have a live OpenRouter endpoint now (section 1 and the first bullet below are corrected with the date). Owner decision of 4 December: framy offers every model OpenRouter carries, so MiniMax Speech 2.8 is no longer hidden.

Marks: [OK] = page read today (URL given); [CURL] = public key-free endpoint queried today; [НЕ ПРОВЕРЕНО] = inference or not confirmed.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `speech-2.8-hd` / `minimax/speech-2.8-hd` | **current** (flagship, released 23 Jan 2026; no successor found, no "Speech 3.0" anywhere in docs) | $100 / 1M chars (both) | 332 system voices at maker (45 English); OpenRouter exposes a list of 45 English only, but says "accepts arbitrary MiniMax voice IDs" | yes at maker (stored voice, separate calls, $1.50 each); not through OpenRouter | no per-voice preview audio in API or docs |
| `speech-2.8-turbo` / `minimax/speech-2.8-turbo` | **current** | $60 / 1M chars (both) | same | same | same |
| `speech-2.6-hd`, `speech-2.6-turbo` / none | **outdated** (superseded by 2.8 on 23 Jan 2026; still in API enum and priced under "Legacy Models", no shutdown date found) | $100 / $60 per 1M | same | same | same |
| `speech-02-hd`, `speech-02-turbo`, `speech-01-hd`, `speech-01-turbo` / none | **outdated** (02 released Apr 2025; 01 older; both still in the API enum, 02 listed as legacy at same prices; 01 not priced on the page) | $100 / $60 for 02 | same | same | same |

Biggest facts:
- **On 2 December OpenRouter had zero live endpoints for both MiniMax speech models; on 4 December 2026 both have one** (Minimax, status 0, price $0.0001 and $0.00006 a character, in `/audio/speech/models` with 45 English voices, `/audio/speech/models/minimax/...` returns 200) [CURL]. The details below describe 2 December. How OpenRouter forwards language, emotion and arbitrary voice ids is not checked.
- Direct MiniMax is the only working path. No voice list with audio preview URLs exists; sample audio is only on the minimax.io web app (not checked, behind a login).
- Voice cloning at MiniMax needs account identity verification (individual or business).

---

## 1. Why the two models are in the pricing catalog but not in `/audio/speech/models`

- [CURL] `GET /api/v1/models?output_modalities=speech` returns 43 models, including `minimax/speech-2.8-hd` ($0.0001 per char = $100/M) and `minimax/speech-2.8-turbo` ($0.00006 = $60/M). `created` = 1784164000/1 = 2026-07-16, canonical slugs `minimax/speech-2.8-hd-20260716`, `...-turbo-20260716`.
- [CURL] `GET /api/v1/audio/speech/models` returns 39. The difference is exactly 4 ids: `heygen/heygen-voice-1-turbo:free`, `fish-audio/s2.1-pro-free:free`, `minimax/speech-2.8-hd`, `minimax/speech-2.8-turbo`.
- [CURL] `GET /api/v1/audio/speech/models/minimax/speech-2.8-hd` and `.../speech-2.8-turbo` return `404 {"message":"No text-to-speech model found for ...", "code":404}`.
- [CURL] `GET /api/v1/models/minimax/speech-2.8-hd/endpoints` (also with the dated slug) returns `"endpoints": []`. Same for turbo. The two `:free` variants have 1 endpoint each (they are absent from the speech list for another reason: `:free` variant ids are probably folded into the base id; НЕ ПРОВЕРЕНО).
- State of 2 December (superseded on 4 December 2026, see the first bullet of the table notes). Conclusion (inference, consistent with every observation then): the speech models list only includes models that have at least one live provider endpoint. The MiniMax models exist in the catalog (created 16 July 2026) but have no endpoint attached, so they are listed with pricing but not routable. [CURL] `/api/v1/providers` does list a provider "Minimax" (slug `minimax`, datacenters US), so the provider exists; it just has no TTS endpoint. A request to `/audio/speech` with these models would most likely fail with "no endpoints" (not tested: POST forbidden).
- The OpenRouter TTS guide still documents MiniMax behaviour (`pcm` returned only after the whole clip; `pcm` over about 2.5 min returns 502; `mp3` streams) [OK] https://openrouter.ai/docs/guides/overview/multimodal/tts (OR TTS guide). That text is true of an earlier or planned adapter; today the endpoints list is empty, so the guide and the live state disagree. Re-check before shipping; the endpoint may return.
- Voice list on OpenRouter (`supported_voices` in the catalog): 45 English voice ids only (the same 45 as the maker's English block, in the same order). The description says it "accepts arbitrary MiniMax voice IDs", so Chinese, Russian etc. ids and cloned ids would presumably pass through [НЕ ПРОВЕРЕНО].
- OpenRouter provider options: the guide's `provider.options` schema has a `minimax` key with `additionalProperties: {}` (free-form) [OK OR create-speech reference], but the guide documents no MiniMax-specific option. Nothing is documented about how emotion, pitch, volume, language_boost, etc. would be passed. Through OpenRouter only these are known to map: `voice`, `speed` (probably to voice_setting.speed, НЕ ПРОВЕРЕНО), `response_format` (`mp3`/`pcm`; `wav` only Gemini), `output_delivery`. `input_references` (cloning): `supports_voice_cloning` flag absent, endpoints empty, and MiniMax cloning is stored-voice based, so stateless cloning is not reachable [НЕ ПРОВЕРЕНО but follows from empty endpoints].

## 2. Model status at the maker

Sources: [OK] https://platform.minimax.io/docs/release-notes/models.md, [OK] https://platform.minimax.io/docs/guides/pricing-paygo.md, [OK] https://www.minimax.io/news/minimax-speech-28.

Release history: Speech-01 (older), Speech-02-turbo/hd 2 Apr 2025, Speech-2.5 6 Aug 2025, Speech-2.6 29 Oct 2025, **Speech-2.8 23 Jan 2026**. No later speech model in the release notes up to 10 Nov 2026 (latest entries are H3 Image, M3.1 Flash, H3 video, Music-3.0). Nothing named Speech 3.0 found (grep over all docs fetched, plus the news page). 2.5 is not in the API enum (enum: 2.8-hd/turbo, 2.6-hd/turbo, 02-hd/turbo, 01-hd/turbo) [OK api-reference/speech-t2a-http.md].

Pricing page lists 2.6 and 02 under an accordion "Legacy Models" at the same $60/$100. No deprecation or shutdown date was found anywhere [НЕ ПРОВЕРЕНО that none exists elsewhere]. Several 2.8-only features: interjection tags; `emotion: whisper` is NOT supported on 2.8 (2.6 only), `fluent` only 2.6.

Models only at the maker, not on OpenRouter: everything (2.6, 02, 01 all absent; 2.8 listed but with no endpoint). Models only on OpenRouter: none.

## 3. Request fields (maker): `POST https://api.minimax.io/v1/t2a_v2` [OK api-reference/speech-t2a-http.md]

US-West mirror `https://api-uw.minimax.io/v1/t2a_v2` (lower time to first audio) [OK guides/speech-t2a-websocket.md#endpoints]. Auth: `Authorization: Bearer <key>`. All in JSON.

| Field | Details |
|---|---|
| `model` | enum: speech-2.8-hd, 2.8-turbo, 2.6-hd, 2.6-turbo, 02-hd, 02-turbo, 01-hd, 01-turbo |
| `text` | required; **< 10,000 characters**; over 3,000 chars streaming is recommended; newline = paragraph. Pause marker `<#x#>` x in [0.01, 99.99] s. Inline pronunciation `(he2)` pinyin / IPA `(lɪv)` / Jyutping in parentheses |
| `stream` | bool, default false; SSE-like chunks of hex audio; `stream_options.exclude_aggregated_audio` (final chunk carries the full audio unless true) |
| `voice_setting.voice_id` | required (or `timbre_weights`); system, cloned or designed voice; case and internal spaces significant |
| `voice_setting.speed` | 0.5 to 2, default 1.0 |
| `voice_setting.vol` | (0, 10], default 1.0 |
| `voice_setting.pitch` | integer -12 to 12, default 0 |
| `voice_setting.emotion` | enum happy, sad, angry, fearful, disgusted, surprised, calm, fluent, whisper. Default: model picks from text. On 2.8 `whisper` unsupported (and `fluent` is 2.6 only per doc) |
| `voice_setting.text_normalization` | deprecated bool; use top-level `text_normalization_mode` |
| `voice_setting.latex_read` | bool, Chinese only, formulas wrapped in `$$` |
| `text_normalization_mode` | `basic` (rules) or `quality` (LLM+rules, extra latency, non-streaming only, 2.8/2.6 models) |
| `language_boost` | enum of 40 languages (Chinese, Chinese,Yue, English, Arabic, Russian, Spanish, French, Portuguese, German, Turkish, Dutch, Ukrainian, Vietnamese, Indonesian, Japanese, Italian, Korean, Thai, Polish, Romanian, Greek, Czech, Finnish, Hindi, Bulgarian, Danish, Hebrew, Malay, Persian, Slovak, Swedish, Croatian, Filipino, Hungarian, Norwegian, Slovenian, Catalan, Nynorsk, Tamil, Afrikaans) or `auto`; default null. 01/02 series do not support Persian, Filipino, Tamil |
| `audio_setting.format` | mp3 (default), pcm, flac, wav, pcmu_raw (G.711 mu-law 8 kHz headerless), pcmu_wav, opus (Ogg/Opus) |
| `audio_setting.sample_rate` | 8000, 16000, 22050, 24000, 32000, 44100 |
| `audio_setting.bitrate` | 32000, 64000, 128000, 256000 (mp3 only) |
| `audio_setting.channel` | 1 (default) or 2 |
| `audio_setting.force_cbr` | bool, streaming mp3 only |
| `pronunciation_dict.tone` | array of `"orig/replacement"` strings (text, pinyin, IPA, kana) |
| `timbre_weights` | up to 4 `{voice_id, weight 1..100}` to mix voices (legacy per doc) |
| `voice_modify` | `pitch` -100..100, `intensity` -100..100, `timbre` -100..100, `sound_effects` one of spacious_echo, auditorium_echo, lofi_telephone, robotic; formats non-stream mp3/wav/flac, stream mp3 |
| `subtitle_enable`, `subtitle_type` | sentence / word / word_streaming; non-stream returns `subtitle_file` URL; stream returns `subtitle` in chunks |
| `output_format` | `hex` (default) or `url` (non-stream only; URL valid 24 h) |

Not present at MiniMax: seed, temperature, stability, style prompt / free-text delivery instruction. Delivery is controlled by `emotion` (enum), speed/vol/pitch, and inline tags. [OK]

Inline tags (2.8-hd and 2.8-turbo only): `(laughs) (chuckle) (coughs) (clear-throat) (groans) (breath) (pant) (inhale) (exhale) (gasps) (sniffs) (sighs) (snorts) (burps) (lip-smacking) (humming) (hissing) (emm) (sneezes)` on the T2A page; the voice-clone preview page lists three more: `(whistles) (crying) (applause)`. The two pages disagree; the T2A page is the safer set. [OK]

Response: JSON `{data:{audio:<hex>,status}, extra_info:{audio_length ms, audio_sample_rate, audio_size, bitrate, audio_format, audio_channel, word_count, invisible_character_ratio, usage_characters, usage_voice_count, ...}, trace_id, base_resp}`. `data` may be null (check). Error codes: 1002 RPM, 1039 TPM, 1042 invisible chars >10%, 2013 bad input, 2038 cloning forbidden. `invisible_character_ratio` > 10% fails.

**Real cost after a run:** `extra_info.usage_characters` (billable chars) and `usage_voice_count` (voice fee incurred on first use). `word_count` is explicitly not for billing. So framy can compute cost = usage_characters x rate + usage_voice_count x voice fee. Note "each Chinese character counts as 2 characters" is stated for the async guide [OK guides/speech-t2a-async.md]; the sync page says "billable characters" without defining it, so probably the same rule applies [НЕ ПРОВЕРЕНО]. That matters for estimation: for Russian/English count 1 per character.

Other surfaces:
- WebSocket sync `wss://api.minimax.io/ws/v1/t2a_v2` and bidirectional `.../t2a_v2_bidi` (stream LLM output char by char) [OK].
- **Async long TTS** (`/v1/t2a_async_v2`, query endpoint, then File API download): up to 100,000 chars direct text or per file, up to 1,000,000 chars per task (zip); sentence-level subtitles; download link valid 9 h (32,400 s). Same price as sync. [OK guides/speech-t2a-async.md, pricing page]. Useful for long audio, avoids the 10k-char cap.
- Speech-to-text exists ($0.38/hour), not relevant.

Limits: input < 10,000 chars (sync). No max audio length stated for sync. Rate limits: T2A 60 RPM, voice cloning 60 RPM, voice design 20 RPM [OK guides/rate-limits.md]. Free-tier details: not found [НЕ ПРОВЕРЕНО]. Audio Packages (monthly points, voice slots 10 to 800, RPM 10 to 800) exist as an alternative to pay-as-you-go.

Latency class: turbo "speed", hd "ultra-realistic"; 2.6 described "ultra-low latency". No numbers published in docs read. [OK]

Multi-speaker dialogue: not supported in a single request (one voice_id per request, or a weighted mix via timbre_weights, which is a blend, not turns). [OK absence]

## 4. Languages

40 languages (list above) for all current models [OK guides/speech-t2a-websocket.md]. Language is chosen by the **text**, with `language_boost` optionally forcing/auto-detecting, and by **voice** (each system voice has a language and the voice list is grouped by language). Russian and Ukrainian are in the list; Belarusian is not (nearest: Russian). Cross-lingual: 2.8 fixed accent bleed starting with Mandarin-Japanese; other pairs "soon" [OK news page].

## 5. Voices

[OK] https://platform.minimax.io/docs/faq/system-voice-id.md lists 332 system voices as of today: English 45, Chinese (Mandarin) 34, Japanese 15, Cantonese 6, Korean 49, Spanish 47, Portuguese 73, French 6, Indonesian 9, German 3, Russian 8, Italian 4, Dutch 2, Vietnamese 1, Arabic 2, Turkish 2, Ukrainian 2, Thai 4, Polish 4, Romanian 4, Greek 3, Czech 3, Finnish 3, Hindi 3. (Counted by script; languages with no system voice despite being in the 40: Bulgarian, Danish, Hebrew, Malay, etc.; use cloned voices or language_boost with an English/other voice.)

Each row has: No., Language, voice_id, display name (e.g. `English_expressive_narrator` = "Expressive Narrator"). Gender is only in the name or description, not a field.

Russian: Russian_HandsomeChildhoodFriend (Handsome Childhood Friend), Russian_BrightHeroine (Bright Queen), Russian_AmbitiousWoman, Russian_ReliableMan, Russian_CrazyQueen (Crazy Girl), Russian_PessimisticGirl, Russian_AttractiveGuy, Russian_Bad-temperedBoy. Ukrainian: Ukrainian_CalmWoman, Ukrainian_WiseScholar.

English (45, same as OpenRouter list): English_expressive_narrator, English_radiant_girl, English_magnetic_voiced_man, English_compelling_lady1, English_Aussie_Bloke, English_captivating_female1, English_Upbeat_Woman, English_Trustworth_Man, English_CalmWoman, English_UpsetGirl, English_Gentle-voiced_man, English_Whispering_girl, English_Diligent_Man, English_Graceful_Lady, English_ReservedYoungMan, English_PlayfulGirl, English_ManWithDeepVoice, English_MaturePartner, English_FriendlyPerson, English_MatureBoss, English_Debator, English_LovelyGirl, English_Steadymentor, English_Deep-VoicedGentleman, English_Wiselady, English_CaptivatingStoryteller, English_DecentYoungMan, English_SentimentalLady, English_ImposingManner, English_SadTeen, English_PassionateWarrior, English_WiseScholar, English_Soft-spokenGirl, English_SereneWoman, English_ConfidentWoman, English_PatientMan, English_Comedian, English_BossyLeader, English_Strong-WilledBoy, English_StressedLady, English_AssertiveQueen, English_AnimeCharacter, English_Jovialman, English_WhimsicalGirl, English_Kind-heartedGirl. The full 332-row table is on the MiniMax docs page `faq/system-voice-id` (not copied here).

Note the T2A doc also mentions voice ids not in the table (e.g. `English_Insightful_Speaker`, `English_Persuasive_Man`, `English_Lucky_Robot`, `moss_audio_<uuid>` ids), so the table is not exhaustive; the Get Voice API is the source of truth. [OK]

Default voice: none; `voice_id` is required. [OK]

**Voice list API:** yes. `POST https://api.minimax.io/v1/get_voice` with `{"voice_type":"system"|"voice_cloning"|"voice_generation"|"all"}` returns `system_voice[]` ({voice_id, voice_name, description[] (text), created_time}), `voice_cloning[]`, `voice_generation[]` (voice_id, description[], created_time). Needs the API key (not called). Cloned/designed voices appear only after first successful use. [OK api-reference/voice-management-get.md]

**Per-voice preview audio: not published in any API field or docs page read.** The voice list has no URL field; the system-voice FAQ has no audio links (grepped for http: none). Previews exist only in the MiniMax Audio web app (minimax.io/audio voice library), not verified (login). For samples, framy would have to generate its own once per voice (332 x short sentence, about 30 chars x $0.0001 = $0.003 per voice with hd, about $1 total for all voices) and host them, or limit to the languages it ships. [НЕ ПРОВЕРЕНО for the web app]

## 6. Voice cloning and design at MiniMax

Not stateless. Stored voices created by separate calls. [OK]

1. `POST /v1/files/upload` (multipart, `purpose=voice_clone`) with the source clip: mp3/m4a/wav, **10 s minimum, 5 min maximum, up to 20 MB** -> `file_id`.
2. Optional `purpose=prompt_audio` upload: example clip under 8 s, mp3/m4a/wav, 20 MB, plus transcript (`prompt_text`, must match and end with punctuation) to improve similarity.
3. `POST /v1/voice_clone` `{file_id, voice_id (custom, 8 to 256 chars, starts with a letter, letters/digits/-/_, not ending - or _, must be new), clone_prompt{prompt_audio, prompt_text}, text (optional preview up to 1000 chars), model (required with text), language_boost, text_validation (ASR check of the sample transcript, up to 200 chars), accuracy (0..1, default 0.7), need_noise_reduction, need_volume_normalization, aigc_watermark}`. Response: `demo_audio` URL of the preview, `input_sensitive` content-safety result, `extra_info.usage_characters`.
- Transcript of the main clip is NOT required (only needed for the optional prompt clip, and optional `text_validation`).
- Lifetime: **an unused cloned voice is deleted after 7 days**; using it (a synthesis call) keeps it (stated on the clone API page; whether use resets the 7-day clock vs makes it permanent is not spelled out [НЕ ПРОВЕРЕНО]). `POST /v1/delete_voice` deletes cloned/designed voices; deleted ids cannot be reused.
- Price: **$1.50 per voice, charged on first use for synthesis**, not at clone time; preview characters billed at the preview model's T2A rate [OK pricing page]. `usage_voice_count` is reported in T2A `extra_info`.
- Consent/verification: **account identity verification is required** (individual or business), else error 2038 "voice clone user forbidden" [OK errorcode.md, api-overview.md]. No per-clip speaker consent field or consent recording is documented. Content safety check runs on input (`input_sensitive`). `aigc_watermark` option appends an audible watermark tone to the preview. Implication for framy: with MiniMax the verification is on the key owner (the user's own key), so it works only when the user's MiniMax account is verified.
- Quota: voice slots tied to Audio Packages (10 to 800, "unlimited" on top plan); pay-as-you-go quota not stated. Rate limit 60 RPM. [OK]
- Stored voices are per account; `get_voice` lists them.

Voice design (text prompt -> stored voice), [OK api-reference/voice-design-design.md]: `POST /v1/voice_design {prompt (voice description), preview_text (max 500 chars), voice_id (optional)}` -> `{voice_id, trial_audio (hex preview)}`. Price: $3 per voice, charged when first used for synthesis; the preview is billed at $30 per 1M characters per the API page and "$60/M" per the pricing page (the two pages disagree). Rate limit 20 RPM. Image-based design: not offered.

Through OpenRouter: neither is reachable (see section 1).

## 7. Pricing, MiniMax vs OpenRouter

| Item | MiniMax direct | OpenRouter |
|---|---|---|
| speech-2.8-hd | $100 / 1M chars | $0.0001 per char = $100 / 1M (identical) |
| speech-2.8-turbo | $60 / 1M chars | $0.00006 per char = $60 / 1M (identical) |
| Async | same prices | not offered |
| Clone | $1.50 per voice on first use | n/a |
| Design | $3 per voice on first use | n/a |
| Min charge / free tier | none stated | none stated |

Sources: [OK] https://platform.minimax.io/docs/guides/pricing-paygo.md; [CURL] OpenRouter catalog. No markup visible on OpenRouter, but nothing can be bought there today. Billing unit: characters (CJK may count double; see above).

## 8. What framy could want

- Async long TTS for audio beyond 10,000 chars.
- Subtitles with sentence or word timestamps (`subtitle_enable`), good for captioning video; non-stream returns a JSON file URL.
- `output_format: url` (24 h) to avoid hex decoding.
- `voice_modify` effects and `timbre_weights` blends as optional extras; likely skipped for minimal UI.
- Emotion enum is the only style control (no free-text instruction): map framy's "style" prompt to emotion on MiniMax or leave it out.

## 9. Not verified

- Whether OpenRouter will restore MiniMax endpoints, and how it maps `provider.options.minimax`.
- Per-voice sample audio in the web app (login wall).
- Exact 7-day cloned-voice lifetime semantics and designed-voice lifetime.
- Sync-API billing rule for CJK characters and the voice-design preview price conflict ($30 vs $60 per M).
- Free tier / sign-up credit.
- Live responses (no key, no POST by rule).
