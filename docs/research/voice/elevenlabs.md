# ElevenLabs text-to-speech: research for framy (read 2 Dec 2026)

Marks: [OK] official page read today (URL given), [CURL] public endpoint queried today, [НЕ ПРОВЕРЕНО] inference or not confirmed.
Raw copies of the pages are not kept; every URL is in the text.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price per 1K chars (maker = OpenRouter) | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `eleven_v4` / `elevenlabs/eleven-v4` | current, flagship | $0.08 | 21 on OR (maker: 21 defaults + 10,000+ library + own) | maker: yes (IVC, PVC, design); OR: no | yes (`preview_url`) |
| `eleven_v4_turbo` / `elevenlabs/eleven-v4-turbo` | current (real-time) | $0.04 | same | maker: yes; OR: no | yes |
| `eleven_v3` / `elevenlabs/eleven-v3` | current but "previous generation"; v4 is the stated successor | $0.08 | same | maker: yes; OR: no | yes |
| `eleven_v3_conversational` / `elevenlabs/eleven-v3-conversational` | current, "previous generation" realtime; v4 Turbo is the successor | $0.04 | same | maker: yes; OR: no | yes |
| `eleven_multilingual_v2` / `elevenlabs/eleven-multilingual-v2` | current, "previous generation", still recommended for long-form/numbers | $0.08 | same | maker: yes; OR: no | yes |
| `eleven_flash_v2_5` / `elevenlabs/eleven-flash-v2.5` | current (cheap/fast) | $0.04 | same | maker: yes; OR: no | yes |
| `eleven_flash_v2` / `elevenlabs/eleven-flash-v2` | current, English only | $0.04 | same | maker: yes; OR: no | yes |
| `eleven_turbo_v2_5` / `elevenlabs/eleven-turbo-v2.5` | outdated: listed under "Deprecated models", replacement `eleven_flash_v2_5`; no shutdown date found | $0.04 | same | no (OR) | yes |
| `eleven_turbo_v2` / `elevenlabs/eleven-turbo-v2` | outdated: same, replacement `eleven_flash_v2` | $0.04 | same | no (OR) | yes |

OpenRouter price = `pricing.prompt` per character: 0.00008 ($0.08/1K) or 0.00004 ($0.04/1K); identical to the maker's list prices, no markup [CURL] `https://openrouter.ai/api/v1/models?output_modalities=speech`; maker [OK] `https://elevenlabs.io/pricing/api`.

## Biggest findings

1. **The 21 OpenRouter voices are ElevenLabs "Default voices", and ElevenLabs says all Default voices expire on December 31, 2026** and become inaccessible; they are being replaced by "Infinity" voices [OK] `https://elevenlabs.io/docs/overview/capabilities/voices.md`. The OpenRouter enum (george, sarah, adam, alice, bella, bill, brian, callum, charlie, chris, daniel, eric, harry, jessica, laura, liam, lily, matilda, river, roger, will) matches name-for-name the 21 premade voices returned by the key-free `GET https://api.elevenlabs.io/v1/voices` [CURL]. So in about a month the OpenRouter voice enum for ElevenLabs will probably break or change. OpenRouter has no statement on this [НЕ ПРОВЕРЕНО how OR will react]. Do not hard-code this list; read `/audio/speech/models/{id}` at runtime.
2. **Voice cloning is NOT reachable through OpenRouter for ElevenLabs.** All nine endpoints report `supports_voice_cloning:false`, `supports_multiple_audio_references:false`, `supports_image_reference:false` [CURL] `https://openrouter.ai/api/v1/models/elevenlabs/{slug}/endpoints` (checked v4, v3, flash-v2.5, multilingual-v2; the other five share the same listing shape, not individually queried). OpenRouter's `input_references` would be rejected/not routed. Cloning needs ElevenLabs direct (key + separate voice-creation call, see below).
3. **Per-voice preview audio exists and is key-free.** `GET https://api.elevenlabs.io/v1/voices` with no key returned HTTP 200 and exactly the 21 default voices, each with `preview_url`, `labels` (gender, age, accent, language, use_case, descriptive) and `description` [CURL, today]. All 7 preview URLs I fetched returned audio (mp3, 16-31 KB). `GET /v2/voices` (search, paging) needs a key (401) [CURL]. The `/v1/models` endpoint is not anonymous (404 workspace_not_found) [CURL].
4. **Character limit disagreement.** OpenRouter says v4 = 10,000 chars [CURL description]. The maker raised `eleven_v4` and `eleven_v4_turbo` to 100,000 chars on 1 Dec 2026 [OK] `https://elevenlabs.io/docs/changelog.md` (entry "100,000 characters per Eleven v4 request") and `/docs/overview/models.md` (table). The pricing page FAQ still says 10,000 for v4 [OK] `https://elevenlabs.io/pricing/api`, so that page is stale. For OpenRouter keep 10,000 until OR updates.
5. **v4 has no speed control** at the maker ("Style and Speed sliders are not available in Eleven v4, and SSML is not supported" [OK] `https://elevenlabs.io/docs/overview/capabilities/text-to-speech/eleven-v4.md`), and OpenRouter's v4 / v4-turbo entries correctly show only `voice` and `response_format` (no `speed`). All other OR ElevenLabs models show `speed` 0.7-1.2.
6. Other latency number disagreement: v3 Conversational is "~165 ms" on the models page, "~280 ms" on the pricing page; Flash is "~100 ms" (models) vs "~75 ms" (pricing). Medians excluding network.

## 1. Which models are current

[OK] `https://elevenlabs.io/docs/overview/models.md`

Maker TTS ids: `eleven_v4`, `eleven_v4_turbo`, `eleven_v3`, `eleven_v3_conversational`, `eleven_multilingual_v2`, `eleven_flash_v2_5`, `eleven_flash_v2`. Also `eleven_ttv_v3` and `eleven_multilingual_ttv_v2` (voice design, not speech), `eleven_multilingual_sts_v2` / `eleven_english_sts_v2` (voice changer).

- v4 page: "latest and most advanced... net upgrade over Eleven v3... strongly recommend switching to v4" [OK] `.../text-to-speech/eleven-v4.md`. The models page calls v3, v3 Conversational and Multilingual v2 "previous generation". No deprecation date for them.
- Deprecated: `eleven_turbo_v2_5` -> `eleven_flash_v2_5`; `eleven_turbo_v2` -> `eleven_flash_v2`. Text: "functionally equivalent to Flash... Flash latency lower on average. We recommend using the Flash models over Turbo in all use cases." No shutdown date on the page. The same page lists real shutdown dates for `music_v1` (31 Jan 2027) and `eleven_text_to_sound_v2` (1 Mar 2027), not for Turbo [OK]. Turbo and Flash cost the same.
- The maker model list also has `eleven_multilingual_v1` in the character-limit table only (legacy, not listed as a TTS model).
- OpenRouter has all 9 ids above. Maker-only (not on OR): `eleven_ttv_v3`, `eleven_multilingual_ttv_v2` (voice design), STS models, Scribe (STT), Music, sound effects, Realtime agent models, dialogue endpoint, audio effects. OR-only: nothing.

Suggested catalog set for framy: v4, v4 Turbo, v3, Flash v2.5, Multilingual v2 (and optionally Flash v2 English). Mark both Turbo ids outdated/skip. v3 Conversational is meant for the agent websocket (`/text-to-dialogue` websocket), questionable for a one-shot site [НЕ ПРОВЕРЕНО on OR what it does differently].

## 2. Request fields

### 2a. Maker API: `POST https://api.elevenlabs.io/v1/text-to-speech/{voice_id}` [OK] `https://elevenlabs.io/docs/api-reference/text-to-speech/convert.md`

Auth header `xi-api-key`. Regional hosts: api.us / api.eu.residency / api.in.residency / api.sg.residency.elevenlabs.io.

- Query: `output_format` (default `mp3_44100_128`), `enable_logging` (false = zero retention, enterprise only), `optimize_streaming_latency` (deprecated).
- Body:
  - `text` (required), `model_id` (default `eleven_multilingual_v2`)
  - `language_code` (ISO 639-1; ISO 639-3 for ast, yue, ceb, fil, kam, ckb; ignored for Multilingual v2 and if the model does not support it)
  - `voice_settings`: `stability` (default 0.5), `similarity_boost` (0.75), `style` (0), `use_speaker_boost` (true), `speed` (1; 0.7-1.2 per best-practices page [OK] `.../text-to-speech/best-practices.md`), `clone_strength` (0-1, PVC fine-tuned for v4 only). v4 uses only Stability and Similarity.
  - `seed` (0-4294967295, best effort deterministic)
  - `previous_text`, `next_text`, `previous_request_ids` (max 3), `next_request_ids` (max 3) for continuity when splitting long text
  - `pronunciation_dictionary_locators` (max 3), `apply_text_normalization` (auto/on/off; default auto; Flash v2.5 off unless set "on"), `use_pvc_as_ivc`
  - `audio_effects`: `filter_preset_id` (e.g. phone, old_radio), `distance` 0-1, `environment_id` (reverb, e.g. small_room, hall), `background_noise_id` (e.g. cafe), `send_level` 0-1, `pan` -1..1; ids from `GET /v1/audio-effects/catalog`; "effects don't change the cost"; reverb/pan produce stereo and are rejected for ulaw/alaw/pcm.
- No `instructions`/style-prompt field. Delivery is controlled by audio tags in the text (v4, v3, v3 Conversational) or by settings.
- Output formats [OK, same page]: `mp3_22050_32`, `mp3_24000_48`, `mp3_44100_32/64/96/128/192`, `opus_48000_32/64/96/128/192`, `pcm_8000/16000/22050/24000/32000/44100/48000`, `wav_*` (same rates), `ulaw_8000`, `alaw_8000`. mp3 192 kbps needs Creator plan or above; PCM/WAV 44.1 kHz needs Pro or above.
- Stream variant `POST /v1/text-to-speech/{voice_id}/stream` (same fields) [OK] `.../text-to-speech/stream.md`; also websocket realtime TTS exists [OK] llms index; `with-timestamps` variants [НЕ ПРОВЕРЕНО, not fetched].
- Response: audio bytes. Real cost after a run: [НЕ ПРОВЕРЕНО] (billing is per character of `text`, so cost = len(text)/1000 x rate; a character-count response header exists historically, not confirmed today).

Audio tags (v4 / v3 / v3 Conversational) [OK] `.../text-to-speech/best-practices.md`, section "Audio tags", square brackets, free-form, examples:
- voice: `[laughs]`, `[laughs harder]`, `[starts laughing]`, `[wheezing]`, `[whispers]`, `[sighs]`, `[exhales]`, `[sarcastic]`, `[curious]`, `[excited]`, `[crying]`, `[snorts]`, `[mischievously]`, plus free text like `[quietly curious]`, `[low, gravelly voice]`
- sound effects: `[gunshot]`, `[applause]`, `[clapping]`, `[explosion]`, `[swallows]`, `[gulps]`
- special: `[strong X accent]`, `[sings]`, `[woo]`, `[fart]`
- Tags are not a closed list; a tag may be read as a sound effect. v4 and v3 do not support SSML `<break>`; use ellipses, punctuation. v2/Flash use `<break time="x.xs" />` (up to 3 s) and phoneme tags (phoneme tags only on `eleven_flash_v2`; v4 understands IPA in slashes).
- Tags in v2/Flash/Turbo models: not supported [НЕ ПРОВЕРЕНО explicitly, but the docs tie tags to v3/v4 only].

Per-model:

| | v4 | v4 Turbo | v3 | v3 Conv. | Multilingual v2 | Flash v2.5 | Flash v2 |
|---|---|---|---|---|---|---|---|
| Languages | 90+ | 90+ | 70+ | 70+ | 29 | 32 | en |
| Max chars (maker) | 100,000 (since 1 Dec 2026) | 100,000 | 5,000 | not stated | 10,000 | 40,000 | 30,000 |
| Max chars (OR) | 10,000 | 10,000 | 5,000 | 5,000 | 10,000 | 40,000 | 30,000 |
| Latency (median) | n/s | ~100 ms | n/s | ~165/280 ms | n/s | ~100/75 ms | ~135 ms |
| Audio tags | yes | yes | yes | yes ("custom") | no | no | no |
| speed | no | no | OR 0.7-1.2 | OR 0.7-1.2 | 0.7-1.2 | 0.7-1.2 | 0.7-1.2 |
| Dialogue | yes (REST) | websocket | yes (REST) | websocket | no | no | no |

Sources: models.md and pricing page [OK]; OR columns [CURL] the speech models list descriptions. Language list per model on the models page (v4 list given with codes). Language is chosen from text, or `language_code`. Multilingual v2 "language_code accepted but ignored".

### 2b. Through OpenRouter [CURL] `https://openrouter.ai/api/v1/audio/speech/models/elevenlabs/{slug}`, [OK] OR TTS guide

- `voice`: enum, 21 values (above), same on all nine. Default: none stated (OR rule: voice may be omitted only when the provider has a default; not documented for ElevenLabs [НЕ ПРОВЕРЕНО], send `voice` always). Voice IDs through OR are lowercase first names, not ElevenLabs IDs. Whether OR also accepts raw ElevenLabs voice IDs or library voices: [НЕ ПРОВЕРЕНО] (the OR guide says a provider "can also accept custom or cloned voices that aren't listed"; I could not test without POST).
- `response_format`: `mp3`, `pcm` only (no wav, opus, ulaw). Sample rate and bitrate are not stated by OR for ElevenLabs [НЕ ПРОВЕРЕНО] (likely maker defaults mp3_44100_128 / pcm_?).
- `speed`: 0.7-1.2 on 7 models, absent on v4 and v4 Turbo. Default 1.0 (OR guide).
- `instructions`: "Ignored by other providers"; ElevenLabs is not in the list of providers that honor it [OK] OR TTS guide row `instructions`. Use inline tags in `input` for v4/v3.
- `input` string only; multi-speaker `input` array is only for Gemini, Fish Audio, Speechify, so ElevenLabs dialogue is not reachable [OK] same guide ("Other providers return a 400").
- `provider.options.elevenlabs`: only `language_code` is documented (ISO 639-1; ignored for Multilingual v2; not applicable for Flash v2/Turbo v2) [OK] guide language table. `elevenlabs` key exists in the request schema as an open object [OK] `OR create-speech reference`. Other maker fields (voice_settings, seed, stability, previous_text, output_format, pronunciation dictionaries, audio_effects) are not documented as passed through [НЕ ПРОВЕРЕНО whether silently forwarded; since the object is `additionalProperties: {}`, it might forward anything, test with a real request].
- `output_delivery: "url"` (24 h signed URL) and streaming are OR-level features.
- Pricing: per character of input, `pricing.prompt` = 0.00008 or 0.00004 USD [CURL]. Actual cost after run: use `X-Generation-Id` and OR's generation lookup [OK] guide mentions the header; the lookup endpoint is not tested [НЕ ПРОВЕРЕНО]. Because pricing is flat per character, cost = len(input) x rate.
- Not reachable through OR: cloning, voice design, stored voices, dialogue (Text to Dialogue), seed, stability/similarity, audio effects, continuity (`previous_text`), pronunciation dictionaries, 100k v4 limit, other output formats.

## 3. Voices

### Default/premade voices [CURL] `GET https://api.elevenlabs.io/v1/voices` (no key, 21 voices, 2 Dec 2026)

All `category: premade`, all English (`labels.language=en`), `verified_languages` lists 7-16 languages/locales per voice for older models. Voice IDs map to OR names:

| OR name | ElevenLabs voice_id | Gender, age, accent | use case | description (maker) |
|---|---|---|---|---|
| roger | CwhRBWXzGAHq8TQ4Fs17 | male, middle-aged, American | conversational | Laid-Back, Casual, Resonant |
| sarah | EXAVITQu4vr4xnSDxMaL | female, young, American | entertainment_tv | Mature, Reassuring, Confident |
| laura | FGY2WhTYpPnrIDTdsKH5 | female, young, American | social_media | Enthusiast, Quirky Attitude |
| charlie | IKne3meq5aSn9XLyUdCD | male, young, Australian | conversational | Deep, Confident, Energetic |
| george | JBFqnCBsd6RMkjVDRZzb | male, middle-aged, British | narrative_story | Warm, Captivating Storyteller |
| callum | N2lVS1w4EtoT3dr4eOWO | male, middle-aged, American | characters_animation | Husky Trickster |
| river | SAz9YHcvj6GT2YYXdXww | neutral, middle-aged, American | conversational | Relaxed, Neutral, Informative |
| harry | SOYHLrjzK2X1ezoPC6cr | male, young, American | characters_animation | Fierce Warrior |
| liam | TX3LPaxmHKxFdv7VOQHJ | male, young, American | social_media | Energetic, Social Media Creator |
| alice | Xb7hH8MSUJpSbSDYk0k2 | female, middle-aged, British | informative_educational | Clear, Engaging Educator |
| matilda | XrExE9yKIg1WjnnlVkGX | female, middle-aged, American | informative_educational | Knowledgable, Professional |
| will | bIHbv24MWmeRgasZH58o | male, young, American | conversational | Relaxed Optimist |
| jessica | cgSgspJ2msm6clMCkdW9 | female, young, American | conversational | Playful, Bright, Warm |
| eric | cjVigY5qzO86Huf0OWal | male, middle-aged, American | conversational | Smooth, Trustworthy |
| bella | hpp4J3VqNfWAUOO0d1Us | female, middle-aged, American | informative_educational | Professional, Bright, Warm |
| chris | iP95p4xoKVk53GoZ742B | male, middle-aged, American | conversational | Charming, Down-to-Earth |
| brian | nPczCjzI2devNBz1zQrb | male, middle-aged, American | social_media | Deep, Resonant and Comforting |
| daniel | onwK4e9ZLuTAKqWW03F9 | male, middle-aged, British | informative_educational | Steady Broadcaster |
| lily | pFZP5JQG7iQjIQuC4Bku | female, middle-aged, British | informative_educational | Velvety Actress |
| adam | pNInz6obpgDQGcFmaJgB | male, middle-aged, American | social_media | Dominant, Firm |
| bill | pqHfZKP75CvOlQylNhV4 | male, old, American | advertisement | Wise, Mature, Balanced |

(Mapping OR name to ID is by first name; OR does not publish the IDs [НЕ ПРОВЕRENО that OR uses these exact IDs, but the 21 names are identical].) The `labels` also carry `descriptive` (e.g. classy). They speak other languages on multilingual models even though labeled `en`; the v4 page says cross-language output is native-sounding rather than accented.

### Preview audio
- Maker voices API returns `preview_url` per voice and per `verified_languages` entry [OK] `https://elevenlabs.io/docs/api-reference/voices/search.md` (VoiceResponseModel), and I confirmed values today [CURL].
- Two URL shapes: 8 are plain `https://storage.googleapis.com/eleven-public-prod/premade/voices/{voice_id}/{uuid}.mp3` (no auth; served with `content-type: text/plain` but mp3 bytes, so set the type yourself), 5 are signed-looking `https://api.us.elevenlabs.io/v1/voices/{id}/previews/audio?payload=...` (200 audio/mpeg without a key). The payload URLs may expire [НЕ ПРОВЕРЕНО], so a CLI should re-fetch the list rather than cache URLs forever. (I tested 7 URLs; all 200.)
- OpenRouter's speech models API has no preview URLs, only voice names [CURL]. Use ElevenLabs' public `/v1/voices` to get them, map by lowercase first name. After 31 Dec 2026 this endpoint will presumably no longer list the defaults [НЕ ПРОВЕРЕНО].
- Full voice search (`GET /v2/voices`: `search`, `gender`, `age`, `accent`, `language`, `use_cases`, `category`, `voice_type`, `page_size` up to 100, `next_page_token`) needs a key [OK] reference, 401 [CURL]. The shared library `GET /v1/shared-voices` answers without a key today [CURL] (returned voices with `preview_url`, `gender`, `accent`, `language`, `locale`, `use_case`); library has 10,000+ voices [OK] `.../capabilities/voices.md`. "Voice Library voices are not available via the API to free tier users" [OK]. Using a library voice via the API needs the voice to be added to the account first (`POST /v1/voices/add/{public_user_id}/{voice_id}`) [OK from the IVC "library_voice_match" text]; a framy user on a paid key would need that step [НЕ ПРОВЕРЕНО details].

## 4. Voice cloning (maker only)

Through OpenRouter: not supported (see finding 2).

At ElevenLabs:
- **Instant Voice Clone (IVC)**: `POST https://api.elevenlabs.io/v1/voices/add`, multipart: `name` (required), `files` (required, audio files), `remove_background_noise`, `description`, `labels` (language, accent, gender, age). Returns `voice_id`, `requires_verification`, optional `library_voice_match` [OK] `.../api-reference/voices/ivc/create.md`. Stored voice (persistent in the account, reuse as `voice_id` in TTS), not stateless. No transcript needed. Lifetime and per-plan slot count: not found [НЕ ПРОВЕРЕНО] (plan-dependent voice slots exist in the product; I did not find the numbers). Docs: files at least 5 s each and 10 s total in the app, 1-2 min good audio recommended, avoid more than 3 min, MP3 192 kbps recommended, WAV can cause upload problems, one clean speaker, -23 to -18 dB RMS [OK] `.../voice-cloning/instant-voice-cloning.md`. Max file size/count for the API: [НЕ ПРОВЕРЕНО].
- Consent: the dashboard requires confirming the right/consent; "voice-captcha" verification applies to PVC (and "both IVC and PVC include a voice verification step" on the concepts page) [OK] `https://elevenlabs.io/docs/eleven-api/concepts/voice-cloning.md`. IVC API returns `requires_verification` when the audio matches a protected library voice.
- **Professional clone (PVC)**: `POST /v1/voices/pvc` creates the shell (name, language), then samples, verification (voice captcha), fine-tune (3-6 h), needs Creator plan or above, 30-180 min audio; fine-tuning on v4/v4 Turbo is available to all workspaces [OK] changelog. Too heavy for framy.
- IVC is usable with all current models; v4 has "major step forward" IVC accuracy [OK] v4 page; v4 gives native accent in the target language when a different language is generated.
- Who may call it: IVC needs a paid plan [НЕ ПРОВЕРЕНО exact; the pricing FAQ says custom voices work via API "including professional and instant clones and designed voices", with Voice Library voices blocked on Free].
- Price of making a clone: none listed for IVC; PVC/IVC availability is tied to the plan [НЕ ПРОВЕРЕНО].
- **Voice Design** (text description to voice): `POST /v1/text-to-voice/design` with `voice_description` (20-1000 chars), `model_id` (`eleven_multilingual_ttv_v2` default, or `eleven_ttv_v3`), `text` (100-1000 chars) or `auto_generate_text`, `loudness`, `seed`, `guidance_scale`, `quality`, `should_enhance`, `reference_audio_base64` + `prompt_strength` (v3 only: design from an audio reference). Returns 3 previews, each `generated_voice_id` + base64 mp3; saving one is a second call (`POST /v1/text-to-voice`) [OK] `.../text-to-voice/design.md`, `.../voices.md`. Design from an image: not offered [OK, no such field]. Cost of design: [НЕ ПРОВЕРЕНО].

Practical consequence for framy: if cloning ships "at once", it is two-step and ElevenLabs-direct only: (1) upload clip(s) to `/v1/voices/add` with the user's ElevenLabs key, (2) call TTS with the new `voice_id`. This needs ElevenLabs as a fourth provider, or an explicit statement that cloning on OpenRouter is not available for ElevenLabs. If the user only has an OpenRouter key, cloning must come from other OR models (HeyGen etc., other agents' files).

## 5. Dialogue

`POST /v1/text-to-dialogue` [OK] `.../text-to-dialogue/convert.md`: `inputs` = list of `{text, voice_id}`, max 10 unique voices, keep total at or below 2,000 chars for reliable generation; `model_id` default `eleven_v3`; `language_code`, `settings` (`stability`, `similarity`, `clone_strength`), `seed`, `previous_text`/`future_text` (100 chars max), request ids, pronunciation dictionaries, `audio_effects`. v4 is "available via the Text to Dialogue API"; v4 Turbo and v3 Conversational via websocket. Not available through OR.

## 6. Pricing and limits

[OK] `https://elevenlabs.io/pricing/api`:
- TTS API: $0.08 per 1K chars on v4, v3, Multilingual v2; $0.04 on v4 Turbo, v3 Conversational, Flash and Turbo models. Dollar prices same on every plan; subscriptions only change included credits.
- Plans: Free, Starter $6/mo (first month $1), Creator $22/mo, Pro $99/mo, Scale $299/mo, Business $990/mo; pay as you go with prepaid usage.
- Free tier: 10,000 chars on v4/v3/Multilingual v2, 20,000 on Turbo-class; Library voices not usable through API on Free.
- No minimum charge found. Concurrency limits per plan: [НЕ ПРОВЕРЕНО] (docs link a concurrency estimator).
- Zero retention (`enable_logging=false`): enterprise only.
- Timeouts, max audio length: ~1 char = ~1 s of speech by the doc's "approximate duration" table (100,000 chars ≈ 100 min). Timeouts: [НЕ ПРОВЕРЕНО].
- Streaming: yes (stream endpoint, websockets). Latency class: Flash/Turbo/v3 Conversational/v4 Turbo are real-time (~75-280 ms median, excluding network).
- OR: price per character equals maker price; OR also routes only to ElevenLabs (`provider_slug: elevenlabs`, one endpoint each, uptime ~100%) [CURL].

Deprecation of OR slugs: OR canonical slugs carry date `20260930` (e.g. `elevenlabs/eleven-v4-20260930`), i.e. all nine were added 30 Sep 2026 [CURL] `created` 1791386207-1791386285 (about 7 Oct 2026 as unix times; the slug date is 2026-09-30).

## 7. Other things framy might want

- Audio effects (phone, old radio, room reverb, cafe noise, distance, pan) at no extra cost; maker only.
- Pronunciation dictionaries; `previous_text/next_text` stitching for long text (v4's 100k limit makes stitching less necessary); `seed`.
- Text to Sound Effects `eleven_text_to_sound_v3`, Music `music_v2_5`, Voice Changer `eleven_multilingual_sts_v2`: not TTS, left out.
- A public CLI/MCP exists [OK] llms index ("ElevenLabs MCP server"), irrelevant to framy.

## 8. What I could not verify

- Whether OR accepts raw ElevenLabs voice IDs or a `voice_settings`/`seed` passthrough in `provider.options.elevenlabs` (needs a POST).
- OR's sample rate/bitrate for `mp3`/`pcm` on ElevenLabs.
- How OR will handle the 31 Dec 2026 default-voice expiry.
- IVC file limits via API, slot quotas, price of cloning/design, voice lifetime.
- Cost-after-run header at ElevenLabs; OR generation-cost lookup.
- v3 Conversational character limit at the maker; whether v3 Conversational on OR works as a plain REST TTS model.
- Remaining five OR endpoints' flags individually (listings follow the same shape; four were fetched).
