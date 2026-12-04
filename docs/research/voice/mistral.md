# Mistral Voxtral TTS: research for framy (read 2 December 2026)

Marks: [OK] official page read today (URL given), [CURL] public endpoint queried today, [НЕ ПРОВЕРЕНО] inference or third-party only. Raw downloads are not kept; every URL is in the text.

## Summary table

| Model id (Mistral / OpenRouter) | Verdict | Price | Preset voices | Cloning | Samples |
|---|---|---|---|---|---|
| `voxtral-mini-tts-3-0` (aliases `voxtral-mini-tts-3`; `voxtral-mini-tts-latest` "will point to Voxtral 3 within a month of GA") / `mistralai/voxtral-mini-tts-3-0` (OR created 2026-10-20, canonical slug `...-20261020`) | **Current.** Lifecycle stage on its model page: "Premier, Public Preview". | $13 per 1M characters at Mistral; OR $0.000013 per char, the same | 36 own voices + 30 Voxtral 2 presets = 66 in OR and in the Mistral docs | Yes at Mistral (one-off `ref_audio`, saved voice by API). **No through OR** (`supports_voice_cloning:false`, `input_references` not accepted) | Yes, 37 static files on the docs site (not in the API). The API sample endpoint needs a key |
| `voxtral-mini-tts-2603` (model page "Voxtral TTS 26.03", open weights 4B, CC BY-NC 4.0) / `mistralai/voxtral-mini-tts-2603` | **Outdated.** Deprecated since 31 October 2026; successor `voxtral-mini-tts-3-0`. Retires 30 April 2027 (Mistral model list, docs.mistral.ai/models, 4 December 2026; on 2 December no date was found). | OR $0.000016 per char ($16/M). Mistral's own current price is no longer listed; $0.016 per 1k chars per press at launch [НЕ ПРОВЕРЕНО, third party] | 30 (Paul, Jane, Oliver, Marie with emotion variants) | Same API as above at Mistral; none through OR | No per-voice samples found for the 30 Voxtral 2 voices (only through the keyed API) |

There is no larger Voxtral TTS model. Mistral's model list shows exactly two TTS entries: "Voxtral Mini TTS 3" and "Voxtral TTS" (the deprecated 2603) [OK https://docs.mistral.ai/models]. Nothing at Mistral is missing from OpenRouter, and OpenRouter has nothing extra.

## 1. Models and lifecycle

- 2603 replaced by 3.0: yes. Mapping table: `voxtral-mini-tts-2603` -> Voxtral TTS 3, ID `voxtral-mini-tts-3-0` [OK https://docs.mistral.ai/studio/audio/migrate-from-voxtral-2].
- Deprecation date: the 2603 model page says "This model is deprecated since October 31, 2026. Use Voxtral Mini TTS 3 for new integrations." [OK https://docs.mistral.ai/models/voxtral-tts-26-03, read in the HTML page; the `/llms/` text mirror of this page is an empty shell]. The "Deprecation timeline" section of the migration page is empty in HTML and in the text mirror [OK https://docs.mistral.ai/studio/audio/migrate-from-voxtral-2]. So on 2 December: deprecated 2026-10-31, retirement date not found on these pages. As of 4 December 2026 Mistral's model list (deprecated table) gives **retirement 30 April 2027**, alternative Voxtral Mini TTS 3. Mistral policy: deprecated = "still accessible until the retirement date"; retired = requests go to the replacement or are rejected [OK https://docs.mistral.ai/inference/model-lifecycle].
- Voxtral 2 presets (`en_paul_*`, `gb_*`, `fr_marie_*`) keep working on the 3.0 model: "The Voxtral 2 presets are still accepted" [OK migration page]. So framy can drop 2603 and still expose those 30 voices through 3.0 (OR lists all 66 on 3.0 [CURL https://openrouter.ai/api/v1/audio/speech/models]).
- Stage conflict: the 3.0 model page says Public Preview. The lifecycle page says Public Preview models "allow silent updates", "don't support data collection opt-out", and "don't support Zero Data Retention (ZDR)" [OK model-lifecycle]. Yet OpenRouter lists the 3.0 endpoint `mistral/zdr` and OR's `/api/v1/endpoints/zdr` contains it [CURL https://openrouter.ai/api/v1/endpoints/zdr]. The sources disagree. What the ZDR flag at OR means in detail is OR's tag; whether Mistral's own ZDR applies to a Public Preview model is unclear.
- OpenRouter: both models present, `expiration_date` null for both [CURL https://openrouter.ai/api/v1/models?output_modalities=speech]. Per-model endpoints API shows only `mistral/zdr` for each [CURL https://openrouter.ai/api/v1/models/mistralai/voxtral-mini-tts-3-0/endpoints]; on 2 December the speech-models API showed `mistral/eu` and `mistral/zdr`, on 4 December 2026 one endpoint, `mistral/zdr` [CURL /api/v1/audio/speech/models]. Both flags `supports_voice_cloning`, `supports_multiple_audio_references`, `supports_image_reference`, `supports_diarization` are false on both models.
- `mistral/eu` vs `mistral/zdr`: OR documents only data-policy tiers (ZDR, Safety Retention, Retention and Training) [OK https://openrouter.ai/docs/guides/features/zdr.md]. `zdr` = OR's ZDR tier: no routine storage of prompts or responses; with `provider.zdr:true` only ZDR endpoints are used, and it also affects `output_delivery:url` (OR then streams raw bytes instead of a signed URL, per OR TTS guide). `eu` presumably is Mistral's EU-regional inference (Mistral prices regional inference at +10% [OK https://docs.mistral.ai/inference/pricing]); OR shows no price difference [НЕ ПРОВЕРЕНО: `eu` price not exposed by endpoints API]. The meaning of `eu` is inference, not documented.

## 2. Request fields: Mistral direct

Endpoint `POST https://api.mistral.ai/v1/audio/speech`, model `voxtral-mini-tts-3-0` [OK https://docs.mistral.ai/studio/audio/text-to-speech/generate-speech; schema `SpeechRequest` in https://docs.mistral.ai/openapi.yaml, CURL].

| Field | Meaning | Constraints |
|---|---|---|
| `model` | model id | optional in schema |
| `input` | text, required; may carry `[emotion=..]`, `[pace=..]`, disfluency tags | max length not published (see limits) |
| `voice_id` | preset slug (`voice_478`, `gb_jane_neutral`) or UUID of a saved voice | one of `voice_id` / `ref_audio` is required, else 400 "Either ref_audio or voice must be provided." |
| `ref_audio` | base64 MP3 or WAV, one-off clone | URL not accepted; 400 "Failed to load audio file" if not mp3/wav |
| `response_format` | `mp3` (default), `wav`, `pcm`, `flac`, `opus` | output is mono, 24 kHz [OK https://docs.mistral.ai/studio/audio/specs-and-limits/audio-formats]. Bit rates and the PCM sample type: not published |
| `expressiveness` | number 1.0 to 5.0; "higher values trade voice similarity and stability for stronger delivery"; default "set by the service" (value not stated) | schema: minimum 1, maximum 5 |
| `phoneme_hints` | object word -> list of IPA phonemes, case-sensitive | fixed inventory (about 70 symbols; `g` plain, no stress/length marks); invalid phoneme -> 422 listing accepted ones |
| `stream` | `true` gives SSE `speech.audio.delta` (base64 chunk) and `speech.audio.done` with `usage` | default false |
| `conversation_history` | prior turns with audio ("contextual TTS") | see below |
| `instruction` | style instruction | **not available at launch**; docs say the checkpoint does not support it |
| `metadata`, `prompt_cache_key` | in schema, no docs | |

Non-stream response: JSON `{"audio_data": "<base64>"}` only, no usage, no duration [OK generate-speech page].

- **Speed**: no speed field. Rate only through pace tags `very-slow, slow, moderate, fast, very-fast` [OK https://docs.mistral.ai/studio/audio/text-to-speech/emotion-tags]. No pitch, volume, temperature, seed, stability fields.
- **Emotion/pace/disfluency tags** [OK emotion-tags page]: syntax `[emotion=happy]`, `[pace=slow]`, combinable (`[emotion=calm][pace=slow]`), one of each type per section, a tag applies until the next tag or the end, not spoken. 34 emotions: amused, angry, anxious, apologetic, appreciative, assertive, bored, calm, confident, confused, critical, curious, determined, disappointed, disgusted, excited, frustrated, grateful, happy, hopeful, playful, proud, reflective, resigned, sad, sarcastic, skeptical, somber, surprised, tense, tired, urgent, warm, wistful. Unknown values do not error and are not spoken. Disfluencies (non-exhaustive): um, uh, laugh, breath, sigh, gasp, sniff, cough, throat clearing, yawn, chuckle, laugh hard, gasping, rire. Tags work in English; "untested but expected" in French, German, Spanish, Italian, Portuguese, Hindi. Known bug in the docs: a tag before a long sentence can end the audio early at a comma [OK troubleshooting page]. The model also infers emotion from text without tags.
- **Multi-speaker dialogue**: none. One voice per request.
- **Contextual TTS**: `conversation_history` = alternating user/assistant turns, assistant turns need `text` and `audio` (base64), must end on a user turn; incompatible with `ref_audio`, `instruction`, `realtime_context`. Docs disagree on the voice requirement: prose says "a Voxtral 3 preset voice", OpenAPI says the voice must have `kind` `pvc`. Needs user audio, not useful for framy.
- **Languages**: set by the voice, not by a parameter; write `input` in the target language [OK https://docs.mistral.ai/studio/audio/specs-and-limits/languages]. The page says "35 languages, 50+ dialects", but its table has 39 rows (38 languages, English split in en_GB and en_us). Preset voices exist for 22; the rest need a cloned voice in that language. Languages with no preset: Bulgarian, Croatian, Czech, Danish, Filipino, Finnish, Greek, Icelandic, Indonesian, Latvian, Luxembourgish, Slovak, Slovenian, Swedish, Tamil, Thai, Urdu. The page lists `en_GB` 6 and `en_us` 4 preset voices, but the voices page has 7 UK and 4 US voices (one of the two pages is stale).
- **Streaming**: SSE as above. Time to first audio, only from the older 2603 docs: about 0.8 s `pcm` and about 3 s `mp3` on one page, about 0.7 s vs 2 s on another [OK https://docs.mistral.ai/studio/audio/deprecated/text-to-speech and .../speech]; model latency about 90 ms. Not restated for 3.0; the 3.0 page says to measure. Chunks concatenate into one valid file in the chosen format.
- **Realtime**: WebSocket `/v1/audio/speech/realtime`, `session.update` fields `voice` (default `voice_447`), `ref_audio`, `streaming_mode` (`responsive` or `long_form`), `response_format` (default `wav`); messages `input_text.append|flush|end`; multiple generations per connection [OK .../speak-in-realtime]. Not reachable through OR. Not needed for framy.
- **Limits**: max input characters, max audio length and timeouts are not published anywhere I could read. Hints only: "keep prompts under 300 words for best results" (2603 doc); OR sets context 4096 and max completion 3276 for the model [CURL] (this is a token-style figure, I cannot say it equals a character limit [НЕ ПРОВЕРЕНО]). Content moderation: certain text gets a 403 (2603 doc; assumed same).
- **Pricing**: $13 per 1M characters, input only [OK https://docs.mistral.ai/inference/pricing and https://docs.mistral.ai/models/voxtral-mini-tts-3-0]. Regional (EU) inference is a +10% option on supported models per the pricing page; the page does not say whether TTS is included [НЕ ПРОВЕРЕНО]. No free tier, no minimum charge found. Real cost after a run: the non-stream response has no usage; only the stream `speech.audio.done` event has `usage` (`prompt_tokens`, `completion_tokens`, `total_tokens`, `prompt_audio_seconds`, `prompt_tokens_details`), and the older doc example shows tokens, not characters (56 prompt tokens), so billed characters cannot be read from it. Practical rule: cost = len(input in characters, tags included probably) x $0.000013 [НЕ ПРОВЕРЕНО whether tags are billed].

## 3. Voices

### Voice list API
- `GET /v1/audio/voices` (offset paging, marked as going away) and `GET /v2/audio/voices` (cursor: `page_size` 1-100, `page_token`, `type` all|custom|preset, `gender` list of female|male|neutral, `language` list, `query` name, `kind` ivc|pvc) [OK openapi.yaml]. Item fields: `name`, `slug`, `languages`, `gender`, `age`, `tags`, `color`, `description`, `retention_notice`, `id` (uuid), `created_at`, `user_id`, `trimmed_seconds`, `kind`, `type` (preset|custom). Both return 401 without a key [CURL https://api.mistral.ai/v1/audio/voices], so I could not see the real preset records (the docs also say `sharing_scope`: private/workspace/global). Python SDK uses `voices.search`; `voices.list` is deprecated.
- Per-voice sample: `GET /v1/audio/voices/{voice_id}/sample` returns `audio/wav`; keyed (401 without key) [CURL]. Not a URL field.
- OR: only the `voice` enum (ids) in `/api/v1/audio/speech/models`; no language, gender or sample metadata, and no sample URL. Framy would have to carry that metadata itself.

### Voxtral 3 preset voices (36) with static sample files
Language, gender and name from [OK https://docs.mistral.ai/studio/audio/text-to-speech/voices]. Sample URLs are static files embedded on the same page (found in its HTML, each returned 200 with `audio/mpeg` or `audio/mp4`, 13 to 35 KB) [CURL]. Mei has two samples (Beijing, Sichuan dialects). Names for the four files named only `Language-default` (Arabic, Hungarian, Polish, Russian) are matched by language; each of those languages has exactly one voice. No emotion is tied to these voices: emotion comes from tags.

| Voice | Voice ID | Language | Gender | Sample |
|---|---|---|---|---|
| Sheila | `voice_478` | English (US) | Female | https://docs.mistral.ai/audio/voxtral-3/voices/English-American-Sheila.mp3 |
| Margaret | `voice_447` | English (US) | Female | https://docs.mistral.ai/audio/voxtral-3/voices/English-American-Margaret.m4a |
| Rob | `voice_485` | English (US) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-American-Rob.m4a |
| James | `voice_3150` | English (US) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-American-James.m4a |
| Mary | `voice_1787` | English (UK) | Female | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Mary.m4a |
| Sky | `voice_1786` | English (UK) | Female | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Sky.mp3 |
| David | `voice_1788` | English (UK) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-David.m4a |
| Harriet | `voice_590` | English (UK) | Female | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Harriet.m4a |
| Fred | `voice_591` | English (UK) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Fred.m4a |
| Hugo | `voice_3149` | English (UK) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Hugo.m4a |
| Howard | `voice_3147` | English (UK) | Male | https://docs.mistral.ai/audio/voxtral-3/voices/English-British-Howard.m4a |
| Marie | `voice_592` | French | Female | https://docs.mistral.ai/audio/voxtral-3/voices/French-France-Marie.m4a |
| Manon | `voice_3137` | French | Female | https://docs.mistral.ai/audio/voxtral-3/voices/French-France-Manon.m4a |
| Lea | `voice_589` | French | Female | https://docs.mistral.ai/audio/voxtral-3/voices/French-France-Lea.m4a |
| Camille | `voice_3141` | French | Female | https://docs.mistral.ai/audio/voxtral-3/voices/French-France-Camille.mp3 |
| Elena | `voice_483` | Spanish | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Spanish-Spain-Elena.mp3 |
| Heidi | `voice_481` | German | Female | https://docs.mistral.ai/audio/voxtral-3/voices/German-German-Heidi.mp3 |
| Lorenzo | `voice_482` | Italian | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Italian-default-Lorenzo.mp3 |
| Gabriela | `voice_480` | Portuguese | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Portuguese-Brazilian-Gabriela.mp3 |
| Maryam | `voice_479` | Arabic | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Arabic-default.m4a |
| Jordi | `voice_3143` | Catalan | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Catalan-default-Jordi.mp3 |
| Ananya | `voice_3139` | Hindi | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Hindi-default-Ananya.mp3 |
| Himanshu | `voice_3153` | Hindi | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Hindi-default-Himanshu.m4a |
| Olivia | `voice_3146` | Hungarian | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Hungarian-default.m4a |
| Haruto | `voice_3133` | Japanese | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Japanese-default-Haruto.mp3 |
| Sung | `voice_3136` | Korean | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Korean-default-Sung.m4a |
| Jin | `voice_3135` | Korean | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Korean-default-Jin.mp3 |
| Lotte | `voice_3145` | Dutch | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Dutch-default-Lotte.mp3 |
| Lars | `voice_3134` | Norwegian | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Norwegian-default-Lars.mp3 |
| Leon | `voice_3154` | Polish | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Polish-default.m4a |
| Irina | `voice_3155` | Romanian | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Romanian-default-Irina.m4a |
| Tatiana | `voice_3132` | Russian | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Russian-default.m4a |
| Oran | `voice_3138` | Turkish | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Turkish-default-Oran.mp3 |
| Taras | `voice_3140` | Ukrainian | Male | https://docs.mistral.ai/audio/voxtral-3/voices/Ukrainian-default-Taras.mp3 |
| Huong | `voice_3144` | Vietnamese | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Vietnamese-default-Huong.mp3 |
| Mei | `voice_3142` | Chinese | Female | https://docs.mistral.ai/audio/voxtral-3/voices/Chinese-Beijing-Mei.mp3, https://docs.mistral.ai/audio/voxtral-3/voices/Chinese-Sichuan-Mei.mp3 |

Defaults: realtime default voice is `voice_447` (Margaret). The HTTP endpoint has no default: a request with no voice returns 400. Through OR, if `voice` is omitted OR rejects unless the adapter has a provider default [OK OR TTS guide]; for Mistral always send a voice. Docs' own examples use `voice_478`, `voice_592`, `gb_jane_neutral`.

### Voxtral 2 presets (30), still accepted by 3.0 and listed by OR
Gender is not published; the names suggest Paul and Oliver male, Jane and Marie female [НЕ ПРОВЕРЕНО]. Each ID is one speaker with a baked-in emotion [OK voices page].

| Speaker | Language | IDs |
|---|---|---|
| Paul | English US (`en_us`) | `en_paul_neutral`, `_happy`, `_cheerful`, `_excited`, `_confident`, `_sad`, `_frustrated`, `_angry` (8) |
| Jane | English UK (`en_gb`) | `gb_jane_neutral`, `_confident`, `_curious`, `_confused`, `_sarcasm`, `_sad`, `_shameful`, `_jealousy`, `_frustrated` (9) |
| Oliver | English UK | `gb_oliver_neutral`, `_cheerful`, `_excited`, `_confident`, `_curious`, `_sad`, `_angry` (7) |
| Marie | French (`fr_fr`) | `fr_marie_neutral`, `_happy`, `_excited`, `_curious`, `_sad`, `_angry` (6) |

OR's 2603 list matches (30 ids) [CURL]. OR's 3.0 list = these 30 + the 36 `voice_NNNN` ids, identical to the docs set [verified by script].

## 4. Voice cloning (Mistral direct only)

- **Zero-shot, stateless**: `ref_audio` in the speech request, base64 MP3 or WAV; no transcript field, so no transcript needed or accepted; one clip only. Not saved [OK .../voice-cloning].
- **Clip length**: the current cloning page has its "Prepare a reference clip" bullets blank in both HTML and text mirror (docs rendering defect). Other sources: audio-formats page says "a few seconds to a few minutes" [OK .../audio-formats]; the older 2603 page says 3 to 25 seconds, single speaker, clean, neutral prosody, expressive pitch (flat voices give flat output) [OK .../deprecated/text-to-speech/speech], and "as little as 2-3 seconds" in the overview. Use 3 to 25 s as the safe range. No documented maximum file size. The clone copies delivery and recording conditions (noise, mic, emotion, pace) [OK concepts/voices]. Cross-lingual use works: a cloned voice is not limited to its recording's language.
- **Saved voice**: `POST /v1/audio/voices` JSON: `name` (1-128, required), `sample_audio` (base64), `sample_filename` (for extension), `languages` (up to 16 codes), `gender` (female|male|neutral), `age` (0-120), `tags` (up to 16, each up to 32 chars), `color`, `description` (up to 500), `retention_notice` (days, 1 to 365, default 30). Returns `id` (uuid) used as `voice_id`. Also `GET`, `PATCH` (name, gender, languages, age, tags, description, retention_notice), `DELETE` on `/v1/audio/voices/{id}` [OK openapi.yaml, voices page]. "Saved voices carry a `retention_notice` field (default 30 days)": whether the voice is deleted after that many days is not stated in plain words; the name suggests expiry [НЕ ПРОВЕРЕНО].
- **Kinds**: `ivc` (instant, from a short clip) and `pvc` (professional, 30 min to 3 hours of one clean speaker; "the recommended workflow for custom voices"). How a PVC is enrolled is not documented in what I read.
- **Quota and price of making a voice**: not published. No separate price on the pricing page; generation with a cloned voice is billed as normal characters.
- **Consent**: a usage-policy warning (no impersonation, no cloning without explicit consent, disclose AI content where required), no attestation field in the API [OK https://docs.mistral.ai/studio/audio/deprecated/text-to-speech/voices]. The "Cloning and consent" section of the concepts page is empty. Framy should add its own consent checkbox.
- **Voice design from text or image**: none at Mistral.
- **Through OpenRouter**: not available. Both endpoints have `supports_voice_cloning:false`; OR guide says "Voxtral endpoints don't accept `input_references`" and suggests creating a cloned voice at Mistral first and passing its ID in `voice` [OK OR TTS guide]. That route needs the voice to exist under the key OR uses; OR uses its own key unless BYOK, and the `voice` field is an enum of presets in the models API, so it is unlikely to work for an ordinary OR user [НЕ ПРОВЕРЕНО, no test made].
- **Consequence for the owner's decision "cloning ships at once"**: Voxtral cloning is only reachable with a direct Mistral API key. Mistral direct is not in framy's provider list (OR, AI Studio, SpaceXSI). Either add a Mistral provider or do not offer Voxtral cloning.

## 5. What OpenRouter passes through for Mistral

[OK https://openrouter.ai/api/v1/audio/speech/models and the OR TTS guide / create-speech reference]
- Published parameters for both models: `voice` (enum) and `response_format` (enum `mp3`, `pcm` only). No `speed` range published; OR says `speed` is ignored or returns 400 for providers with no speed control; which one for Mistral is unknown [НЕ ПРОВЕРЕНО].
- `instructions`: OR documents support only for OpenAI gpt-4o-mini-tts, Gemini TTS, Fish; "Ignored by other providers". Mistral has none at launch anyway.
- Tags are plain text in `input`, so `[emotion=..]` and `[pace=..]` pass through as written.
- `provider.options`: the schema has a `mistral` key (free-form object) [OK OR create-speech reference]; there is no documentation of which keys are forwarded. `expressiveness`, `phoneme_hints`, `stream` are probably reachable that way but this is a guess [НЕ ПРОВЕРЕНО].
- OR output formats listed in its guide: `mp3`, `pcm` (raw), `wav` for Gemini only; so `wav`, `flac`, `opus` are unreachable via OR.
- Not reachable via OR: cloning, saved voices, `ref_audio`, `conversation_history`, realtime WebSocket, voice listing with metadata, per-voice samples.
- OR billing: per input character at $0.000013 (3.0) or $0.000016 (2603), same as the maker's price for 3.0. Actual cost after a run: `X-Generation-Id` response header, then OR generation lookup [OK OR TTS guide; the lookup endpoint itself I did not query].
- `output_delivery:url` gives a signed URL valid 24 h, but with ZDR (which is the only Mistral endpoint OR lists) OR falls back to streaming raw bytes [OK OR TTS guide].

## 6. Notes for the framy catalog

1. Ship only `voxtral-mini-tts-3-0`; do not add 2603. Its 30 voices are inside the 3.0 list.
2. Through OR the 3.0 model is: text in, `voice` enum of 66, `response_format` mp3|pcm, tags in text. No speed, no instructions, no cloning. Suggested `supported_parameters` there: voice (enum), response_format (enum), nothing else.
3. Direct Mistral gives: expressiveness 1..5, phoneme_hints, 5 formats, voice clone (one-off or saved), contextual TTS. Not needed: realtime.
4. Voice samples: not in an API with a URL field; the docs site has 37 static files at `https://docs.mistral.ai/audio/voxtral-3/voices/...` (list above). These paths are not an official contract and may change [НЕ ПРОВЕРЕНО stability]; copying them into framy's own storage is safer. The 30 Voxtral 2 voices have no public sample.
5. Voice metadata (language, gender, name) is only in the docs table; for the catalog copy it from the table above. The documented gender for Voxtral 2 voices is missing.
6. Open items nobody published: max input length, max audio length, `expressiveness` default, PCM sample format, billing of tag characters, what `mistral/eu` means.

## Sources read today
- https://docs.mistral.ai/llms.txt and the `/llms/studio/audio/...` mirrors; HTML pages for models, pricing, migration, voices
- https://docs.mistral.ai/studio/audio/text-to-speech (+ generate-speech, voices, voice-cloning, emotion-tags, style-instructions, custom-pronunciation, stream-speech, speak-in-realtime, troubleshooting)
- https://docs.mistral.ai/studio/audio/specs-and-limits/languages, /audio-formats
- https://docs.mistral.ai/studio/audio/migrate-from-voxtral-2, /concepts/voices
- https://docs.mistral.ai/models/voxtral-mini-tts-3-0, /models/voxtral-tts-26-03, https://docs.mistral.ai/inference/pricing, /inference/model-lifecycle
- https://docs.mistral.ai/openapi.yaml (SpeechRequest, Voice* schemas)
- https://docs.mistral.ai/studio/audio/deprecated/text-to-speech (+ /speech, /voices)
- OpenRouter: /api/v1/audio/speech/models, /api/v1/models?output_modalities=speech, /api/v1/models/mistralai/{slug}/endpoints, /api/v1/endpoints/zdr, docs zdr.md, the OR TTS guide and create-speech reference
- Third party (launch price and size only): web search results citing mistral.ai/news/voxtral-tts, TechCrunch, VentureBeat
