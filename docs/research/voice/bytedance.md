# ByteDance Seed (BytePlus Seed Speech / ModelArk): TTS research, read 2026-12-02

Tags: [OK] official page read today (URL given), [CURL] public endpoint queried today, [НЕ ПРОВЕРЕНО] inference or third-party only.
BytePlus docs are a JS app; I read them by pulling the page data out of the HTML (`curl` of `https://docs.byteplus.com/en/docs/<lib>/<code>`, then the embedded `_ROUTER_DATA.Content`). `.md` and `llms.txt` do not work there (they return the HTML shell). Table cell order in my extraction can be scrambled; where a table mattered I rebuilt rows from cell ids and say so.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| Seed TTS 3.0: `dola-seed-tts-3.0` (maker) / `bytedance-seed/seed-tts-3-0` (OR, canonical `…-20261125`) | CURRENT. Newest BytePlus TTS. Predecessors TTS 2.0 and 1.0 are filed under "Legacy" in the docs, still served. No shutdown date found. | Maker $20 / 1M chars, pay-as-you-go only. OR $0.00002 / char (= $20 / 1M). Same. | Maker docs: 512 preset voices (288 female, 224 male). OR enum: 502 (286 f / 216 m). Sets differ, see below. | Maker: yes, stored voice, two calls. OR: NO (`supports_voice_cloning=false`). | Maker: yes, one audio file per voice, URL on the docs page only (no API). OR: none. |
| Seed Audio 1.0: `seed-audio-1.0` (maker, OpenSpeech API) / `bytedance-seed/seed-audio-1-0` (OR, canonical `…-20260630`) | OUTDATED by Seed Audio 1.5 (`dola-seed-audio-1-5-261128`, ModelArk). 1.0 "remains available through its original product"; no retirement date published ("Refer to official announcements"). Not on OR in 1.5 form. | Maker $0.15/min = $0.0025/s of output. OR completion $0.0025/s. Same. | No preset list on OR (`voice` type `unknown`). Maker: any TTS 2.0 speaker id or a cloned id. | Yes, stateless, up to 3 reference clips (OR and maker). Plus voice design from 1 image. | No per-voice samples for this model. The TTS 2.0 voice list has previews. |
| Seed Audio 1.5: `dola-seed-audio-1-5-261128` (ModelArk only) | CURRENT, successor of 1.0. On OpenRouter since 2 December 2026 (20:38 UTC) as `bytedance-seed/seed-audio-1-5`, $0.0025 a second. | ModelArk table lists $0.15 for text-to-audio (unit cell lost in extraction, per minute is probable [НЕ ПРОВЕРЕНО]); $0.90 with video; track separation $0.05. | Presets via `speaker://<id>` (TTS 2.0 voices) | Yes: stored voice via Files API, or reference clips (up to 6) | TTS 2.0 voice list previews |
| Seed TTS 2.0 / 1.0 (maker only) | OUTDATED (superseded by 3.0, in "Legacy" docs section). No retirement date found. | 2.0: $30 / 1M chars | n/a | Voice Replication 1.0/2.0 | n/a |

OR has no Seed TTS 2.0, no Seed Audio 1.5. [CURL] `GET /api/v1/models?output_modalities=speech` returns 43 models, only these two from ByteDance.

## 1. Models, current vs outdated

- Seed TTS 3.0 docs ("TTS 3.0", code `seed-tts-3`, `…/byteplusvoice/seed-tts-3`) [OK]. Nav tree (page data of `…/byteplusvoice/voicelist`) has "TTS 3.0" and "Voice List" at the top; "TTS 2.0" and "TTS 1.0 Voice List" are Status 5 (hidden/old), and "Legacy > Text-to-Speech > TTS 1.0 / TTS 2.0 HTTP / WebSocket" hold the old API docs [OK].
- Billing page says "TTS 3.0 is available on a pay-as-you-go basis only" [OK `…/byteplusvoice/TTS_Billing`].
- Seed Audio 1.5 page (ModelArk) [OK `https://docs.byteplus.com/en/docs/ModelArk/seed-audio-1-5`): "Seed Audio 1.5 is available on ModelArk and uses the Content Generation API… Seed Audio 1.0 remains available through its original product and uses the OpenSpeech API." Migration guide [OK `…/ModelArk/migrate-from-seed-audio-1-0`]: "Refer to official announcements for the retirement date of Seed Audio 1.0." Model id suffix 261128 suggests 28 Nov 2026 [НЕ ПРОВЕРЕНО]; I found no dated announcement.
- Seed Audio 1.0 announcement dated 2026-07-20 [OK `https://seed.bytedance.com/en/blog/from-speech-to-audio-creation-introducing-the-seed-audio-1-0-audio-creation-model`]. OR lists it created 2026-09-25 (ts 1790372476) with canonical slug `…-20260630`; the three dates disagree. A directory site says 23 June 2026 [НЕ ПРОВЕРЕНО].
- OR flags [CURL `…/models/bytedance-seed/<slug>/endpoints`]: seed-tts-3-0: `supports_voice_cloning:false`, `supports_multiple_audio_references:false`, `supports_image_reference:false`, uptime 1d 99.6 %. seed-audio-1-0: all three true, uptime 100 %. Single provider on OR for both, slug `seed`.

## 2a. Seed TTS 3.0

### Request fields at the maker
Endpoint [OK `…/byteplusvoice/seed-tts-3-0-http-streaming`]:
`POST https://voice.ap-southeast-1.bytepluses.com/api/v3/text-to-speech/{voice_id}/streaming`, header `X-Api-Key` (+ optional `X-Request-Id`). Response is JSONL events: `ready`, `audio` (base64 chunk), `alignment`, `final`, `error`. WebSocket variant `wss://…/api/v3/text-to-speech/{voice_id}/streaming-input` with `init`/`text`/`flush`/`interrupt`/`close` events [OK `…/seed-tts-3-0-websocket`].

| Field | Detail |
|---|---|
| `voice_id` (path) | preset id from voice list or own cloned id |
| `text` | up to 10000 chars; or `ssml` (mutually exclusive, SSML tags "confirm for your version") |
| `model_id` | default `dola-seed-tts-3.0`; must match voice and be enabled for the account |
| `language_code` | default `auto`; code or dialect code (`zh-CN-x-sichuan` picks accent). Explicit recommended |
| `output_format.format` | `mp3` (default), `pcm`, `ogg_opus` |
| `sample_rate` | mp3/pcm default 24000; 8000, 16000, 22050, 24000, 32000, 44100, 48000. ogg_opus always 48000 |
| `bit_rate` | mp3/ogg_opus default 64000, allowed 64000 or 160000 (at 8000 Hz mp3 only 64000); pcm none |
| `voice_settings.speed` | default 1.0, 0.5 to 2.0 |
| `voice_settings.volume` | default 1.0, 0.5 to 2.0 |
| `voice_settings.pitch` | integer, default 0, -12 to 12 |
| `voice_settings.instructions` | string[], default [], e.g. `["Warm and natural"]` (free-text delivery instructions) |
| `voice_settings.similarity_boost` | bool, cloned voices only |
| `enable_subtitle` | word timestamps (`alignment` events), only for languages with "Subtitle timestamps: Supported" |
| `pronunciation_dictionary.tone` | string[] "term/(pin1)(yin1)" or "term/replacement" |
| `session_id` | links sequential requests for context (turn limit and timeout, values not stated) |
| `text_normalization` | default true |
| `enable_markdown_filter` | default false |
| `silence_duration` | 0 to 30000 ms appended after last sentence |

Not stated: max audio length, timeout, concurrency (see 2.0 billing: default concurrency 10, extra $10/QPS/month; that text is under TTS 2.0 [OK], 3.0 unknown [НЕ ПРОВЕРЕНО]). Latency: streaming; no figure given.
Dialogue: no multi-speaker field. `session_id` is for context only.

### Audio tags (inline)
[OK `…/byteplusvoice/seed-tts-3`, and best-practice page `…/byteplusvoice/audiotags`]. 82 tags in square brackets, English spelling even in other languages. Emotion/delivery tags go before the words, vocal tags at the spot.
- Emotion (31): happy, excited, bored, sad, distressed, angry, nervous, fearful, panicked, surprised, disgusted, curious, puzzled, confident, serious, commanding, pleading, reassuring, sarcastic, laughing, crying, disappointed, hopeless, desperate, frustrated, worried, embarrassed, guilty, thoughtful, sympathetic, indifferent.
- Delivery (23): very low pitch, low pitch, high pitch, very high pitch, very slow, slow, fast, very fast, very quiet, quiet, loud, very loud, hurried, stammering, whispering, soft, shouting, muttering, weak, tired, in pain, panting, trembling.
- Vocal (28): laughs, chuckles, giggles, whimpers, cries, sobs, wails, screams, scoffs, inhales, inhales deeply, gasps, exhales, exhales sharply, sighs, pants, wheezing, clears throat, coughs, grunts, groans, sniffs, sneezes, smacks lips, clicks tongue, yawns, laughing hysterically, swallows. (The page counts 28 but lists these 28 names; count matches.)
- Billing note (TTS 2.0 section): "Audio tag characters also count toward billing at USD 20 / million characters" [OK TTS_Billing]. Assume tags are billed as characters in 3.0 too [НЕ ПРОВЕРЕНО].

### Languages
- 100+ languages and dialects [OK `…/seed-tts-3-0-language-support`]. All preset voices can speak all of them ("regardless of the original speaker's language"), the model auto-detects, mixed-language text works. But the voice list note says "Using a voice with an unsupported language may result in synthesis failure" and each voice has a home language. Contradiction in the docs (list note vs "all preset voices support all languages"); treat home language as the safe choice [НЕ ПРОВЕРЕНО which is right].
- Language chosen by `language_code` (default `auto`). Includes Chinese dialects (Beijing, Sichuan, Shanghai, Hakka, Min Nan, Taiwan accent etc.), `en`, `en-GB`, `es-MX`, `es`, `pt-BR`, `pt`, `ru`, `uk`, `be`, `de`, `fr`, `ja`, `ko`, `ar`, `hi`, etc. Full table is on the page (the extracted cell order is scrambled, so it is not copied here).
- Subtitle timestamps supported for roughly half of them (e.g. en, zh, ja, ko, ru, uk, fr, de, es, pt-BR, ar, th, vi, id, tr, fi, da, ...) but not for e.g. hi, pt-PT, pl, ro, cs? (Pl "Not supported"). Check the table before relying on it.

### Voices
- Source of truth at the maker is a web page only: `https://docs.byteplus.com/en/docs/byteplusvoice/voicelist-3-0` [OK]. Columns: Name, Scenario, Accent, Sample, Description, Language, Gender, Speaker ID. No voice-list API without credentials. The CLI has `speech-cli resources list` but it needs cloud credentials [OK `…/speech-cli-resources`]. [НЕ ПРОВЕРЕНО] whether an authenticated list exists.
- 512 rows, 512 unique ids, all of form `multi_<gender>_<name>_v3_uranus_bigtts`. I rebuilt it into `docs/research/voice/data/seed-tts-3-0-voices.csv` (id, display name, gender, language, scenario, accent, description, sample URL).
- By language (maker docs): English 105, Chinese 76, Indonesian 74, Spanish 52 (incl. 25 flagged Spanish accent plus 27 Mexican/other), Japanese 49, Malay 22, Korean 20, Thai 20, Portuguese 18, Russian 17, Vietnamese 14, French 11, Arabic 7, German 7, Filipino 5, Swahili 4, Italian 4, Gujarati 2, Telugu 2, 3 rows with no language cell parsed. No Ukrainian/Belarusian voice, no Hindi voice (only Gujarati/Telugu), no Polish/Dutch/Turkish voice, although the model speaks them via other voices (cross-language, see above).
- Scenarios: General, AudioBook, Dubbing, CustomerService, Conversational, Education, RolePlay. Accents: standard, American, Mandarin, Mexican, Brazilian, British, Indian, Kenyan. Gender is `male` or `female`.
- Every voice has a one-sentence English description and a display name (e.g. `multi_female_skye_v3_uranus_bigtts`, see CSV).
- No default voice: `voice_id` is a required path parameter.
- OR enum has 502 voices: 286 female, 216 male [CURL `…/audio/speech/models/bytedance-seed/seed-tts-3-0`]. Comparison with the maker's page today: 18 ids on the maker page are not in OR (hyphenated ids, e.g. `multi_male_adam-imitation_…`, `multi_male_michael-mouse_…`, `multi_male_father-christmas_…`, `multi_male_evil-guy-oxley_…`), and 8 OR ids are not on the maker page: `multi_female_zendaya_p1_…`, `multi_male_brad_pitt_p1_…`, `multi_male_tom_hiddleston_p1_…`, `multi_female_lana_del_rey_parky_s_p1_…`, `multi_female_lana_del_rey_kelley_d_p1_…`, `multi_female_tianmeitaozi_…`, `multi_male_zhuangzhou_…`, `multi_male_zhubajie_…`. So OR (or the upstream catalog it copied) still carries 5 voices whose ids carry real celebrity names; the maker's public list does not. Whether those 5 still synthesize [НЕ ПРОВЕРЕНО] (no paid calls).
- Names are not shown on OR: only the opaque id. framy would need the maker's names and descriptions (CSV) to label voices; join by id works for 494 of 502.

### Celebrity-like names: policy risk
- The 5 ids above embed real people's names (an actress, an actor x2 for Hiddleston/Pitt, a singer x2). These look like licensed or "inspired by" voices named by the maker's catalogue, but I found no licence statement [НЕ ПРОВЕРЕНО]. They are absent from the maker's current voice page, which suggests they were withdrawn or renamed; the docs now use neutral display names ("Rowan", "Clark", "Owen", "Leo" for ids `adam-imitation`, `valentino_corey`, `mpho`, `chandler_p1`).
- Other ids resemble famous people or characters: `…_p1_` suffix voices (`scarlet_p1`, `rachel_p1`, `simba_p1`, `chandler_p1`), `knightley`, `assistantrobertclinton`/`newsrobertclinton`, `godfather`, `joker`, `gollum`, `hades`, `peiqi` ("Peppa Pig" on the docs page), `sunwukong`, `tangseng`, `zhubajie`. Characters and public figures are an IP/likeness risk for a product that shows names. Recommendation: hide all ids matching `zendaya|brad_pitt|tom_hiddleston|lana_del_rey` and, to be safe, the `_p1_` set and character names (`peiqi`, `gollum`, `joker`, `godfather`, `grinch`); show the maker's neutral display names from the CSV instead of the ids.
- The commitment statement users must accept [OK `…/byteplusvoice/commitment-statement`]: you warrant you own or are authorised for all input (text, audio, images), including portrait and publicity rights; no illegal/infringing content; you are solely responsible for generated content; breach can lead to suspension and compensation.

### Samples
- Yes, per voice, on the voice-list page only (`Sample` column, an audio file per row; 512 of 512 rows have one) [OK `…/voicelist-3-0`]. No URL field in any API.
- URLs, all fetchable without auth (`curl -I` → 200, `audio/x-wav`, 0.3 to 0.46 MB) [CURL]:
  - 222 rows: `https://lf3-static.bytednsdoc.com/obj/eden-cn/lm_hz_ihsph/ljhwZthlaukjlkulzlp/portal/bigtts/audio/<lang>_<gender>_<name>_uranus_bigtts.wav` (a few `.mp3`, a few without `/audio/`). Static, look stable.
  - 290 rows: signed `https://lf{3,6,9,26}-bigspeech-sign.bytetos.com/bigspeech-platform/<hash>.wav?lk3s=…&x-expires=…&x-signature=…`. The `x-expires` values I saw run from 2029-08-01 to 2029-08-14, so long-lived, but they are re-signed whenever the page is rebuilt [НЕ ПРОВЕРЕНО] whether old ones keep working.
  - Samples are in each voice's home language, one sentence each [НЕ ПРОВЕРЕНО length of text].
  - Recommendation for the CLI/site: scrape the page data once into a catalog file (my CSV) rather than at runtime; or generate the samples yourself once.
- OR publishes no sample URLs for these voices.

### Voice cloning (maker, TTS 3.0 voices)
Stored voice, made by `POST https://voice.ap-southeast-1.bytepluses.com/api/v3/tts/voice_clone` [OK `…/seed-tts-3-0-voice-cloning-register`]; look up with `POST …/api/v3/tts/get_voice` [OK `…/seed-tts-3-0-voice-query`].
- Body: `speaker_id` (existing slot id, or the literal `custom_speaker_id` plus `custom_speaker_id` name, postpaid only), `audio{format, data(base64)}`, `language` (int; 0 Chinese, 1 English, others from the language table), `extra_params{model_type:5, prompt_text, demo_text(4–300 chars), prosody_boost, enable_audio_denoise, disable_volume_normalization}`.
- Sample: 10–60 s, ≤10 MB; formats wav, mp3, ogg, m4a, aac, pcm (pcm 24 kHz mono, format field required for pcm/m4a). Transcript `prompt_text` Required for ~half the languages (e.g. de, ja, pt, es-ES, ru in my read? ru is "Optional"; check table), optional (auto-ASR) for the rest, incl. en, zh.
- One clip per voice. Quality gates reject noisy or quiet samples (error 45001114, SNR check 45001112).
- Result: `speaker_id`, `status` (0 not found, 1 training, 2 success, 4 active; usable at 2 or 4), `available_training_times`, `demo_audio` (preview URL, expires after 1 hour).
- Lifetime and quota: a voice slot is trained up to 15 times; slots "no longer incur storage fees or expire" [OK `…/byteplusvoice/voicereplication`]. Postpaid voice slot fee is charged at first TTS use, after which the voice is fixed (cannot be retrained). A postpaid voice only tested (not used) is deleted after 7 days. Account trial: 10 voices free.
- Price: slot price is not in the pages I could read cleanly. The billing table for voice replication shows "$2 / voice, Piece, Permanent" and character rate $30 / 1M (pay-as-you-go) [OK `…/voicereplicationbilling`, cells reordered; the $2 is clear, its association with "Voice" is my reading]. 3.0 cloning price may differ [НЕ ПРОВЕРЕНО].
- Consent: no checkbox or recording-of-consent field in the API. Terms: commitment statement above. Seed Audio blog says voices come from "an authorized reference sample" [OK blog]. Voice Replication 2.0 intro says 5–15 s is enough but best practice is 14–30 s WAV [OK `…/voicereplicationv2`], which contradicts the 10–60 s limit of the 3.0 API; the API limit is the one that binds.
- Cross-lingual: a cloned voice can speak any supported language [OK].
- NOT reachable via OR for Seed TTS 3.0: stored voices belong to a BytePlus account, and OR's endpoint has `supports_voice_cloning:false`.

### Pricing
- $20 per 1M characters, pay-as-you-go [OK TTS_Billing, second table "$20 | Pay-as-you-go | USD / million characters"; the 3.0 table was separate from the 2.0 table with $30 / packages]. Character counting rule is stated for 2.0 (Chinese char = 2, others 1, SSML counted); for 3.0 unknown [НЕ ПРОВЕРЕНО].
- OR: $0.00002 per char = same $20 / 1M, `discount 0` [CURL]. So no markup at OR.
- How real cost is known: the maker's response has no usage field in the events I read; billing is by input characters [НЕ ПРОВЕРЕНО]. Estimate from text length; OR response headers (see OR guide) carry cost info.
- Free tier: 2.0 and replication pages mention 20,000 chars trial; 3.0 says nothing.

### Through OpenRouter
[CURL `/api/v1/audio/speech/models/bytedance-seed/seed-tts-3-0`] `supported_parameters`: `voice` enum (502), `response_format` enum `mp3|pcm|wav` (wav is not in the maker's list; OR must wrap pcm), `speed` range 0.5 to 2, `instructions` type `unknown`. No pitch, volume, language_code, SSML, subtitles, sample rate, bit rate, session_id, pronunciation dictionary, ogg_opus. Audio tags work because `input` is passed as text (OR description: "inline audio tags, delivery instructions") [НЕ ПРОВЕРЕНО how OR maps `instructions` to `voice_settings.instructions`]. OR's guide says no per-language list is published for the model, test in the target language [OK OR TTS guide]. Streaming: OR returns a raw byte stream. The `provider.options` key for this provider would be `seed`; the OR guide documents no options for Seed (it says Seed Audio takes none) [OK].

## 2b. Seed Audio 1.0 (OR + maker OpenSpeech API)

Maker endpoint [OK `…/byteplusvoice/seedaudio-01`]: `POST https://voice.ap-southeast-1.bytepluses.com/api/v3/tts/create`, header `X-Api-Key`. Non-streaming, returns base64 `audio`, `url` (valid 2 h), `duration`, `original_duration` (billed, max 120 s), optional subtitles.
- Fields: `model` ("seed-audio-1.0"), `text_prompt` (≤3000 chars; text to speak or a scene prompt; `@AudioN` placeholders), `references[]`, `audio_config{format wav|mp3|pcm|ogg_opus (default wav), sample_rate (8000..48000; default wav/pcm 40000? as printed, mp3 44100), speech_rate -50..100 (100=2.0x, -50=0.5x), loudness_rate -50..100, pitch_rate -12..12, enable_subtitle}`, `watermark{aigc_watermark, aigc_metadata{enable, content_producer, produce_id, content_propagator, propagate_id}}`.
- References: up to 3 audio clips, each ≤30 s and ≤10 MB, wav/mp3/pcm/ogg_opus; each given by `audio_url`, `audio_data` (base64) or `speaker` (a TTS 2.0 voice id or a cloned id); exactly one of the three per reference. Or 1 image (≤10 MB, jpeg/png/webp; `image_url` or `image_data`), not mixable with audio. No transcript needed (OR says 1.0 ignores transcripts).
- Limits: 120 s output, 3000 chars. Timing control in the prompt at 100 ms precision (blog). Languages "20+" in blog; API page lists English, Chinese, Japanese, Korean, Mexican Spanish, Indonesian, German, Brazilian Portuguese, French, Thai, Vietnamese, Malay, Filipino, Italian, Russian, Dutch, Polish, Turkish, Swedish, Castilian Spanish. Language is chosen by the prompt/text, no parameter.
- Non-speech: yes (sound effects, ambience, scenes) via prompt.
- Voice design from text: describe the voice in the prompt; from an image: 1 image reference. Cloning is stateless (reference clip each call); "authorized reference sample" is the only consent wording [OK blog].
- Pricing: $0.15/min, billed by `original_duration` to the second [OK `…/byteplusvoice/audiopricing`]; 60 min free trial on activation; prepaid packs (e.g. 200 min $28.5, 200k min $27,000 as read from a reordered table [НЕ ПРОВЕРЕНО pairings]).
- OR [CURL]: `voice` type `unknown` with `references:"excluded"` (a Seed speaker id OR input_references, not both: 400), `response_format` `mp3|pcm`, `speed` 0.5 to 2 (maps to `speech_rate`? [НЕ ПРОВЕРЕНО]), input modalities text + audio (1–3 refs) + image (1, `audio:"excluded"`). OR limits (400): 3000 chars, 120 s. Inline reference ≤15 MiB decoded. OR pricing: completion $0.0025/s. Cost known after run only (per generated second; max 120 s, i.e. ≤ $0.30 per call).
- Not reachable via OR: wav/ogg_opus output, pitch/volume, sample rate, subtitles, watermark, stored voices, `speaker` ids as a list (no enum), anything of 1.5.

## 2c. Seed Audio 1.5 (maker only, ModelArk)

[OK `https://docs.byteplus.com/en/docs/ModelArk/seed-audio-1-5`, `…/seed-audio-1-5-prompt-guide`, `…/migrate-from-seed-audio-1-0`, pricing `…/ModelArk/model-pricing`]
- `POST https://ark.ap-southeast.bytepluses.com/api/v3/contents/generations`, `Authorization: Bearer $ARK_API_KEY`, model `dola-seed-audio-1-5-261128`. Non-streaming, synchronous, RPM 120, concurrency 5. Result URLs live 24 h, 100 downloads.
- Tasks: text-to-audio, reference-to-audio (up to 1 image, or 1 video + up to 6 audio refs), track separation (≤6 tracks), video translation/dubbing (30 target languages, ~10 min).
- Limits: prompt ≤10,000 chars; output ≤6 min per request (doubled from 2 min); references: audio 2–30 s, ≤15 MB, wav/mp3, ≤6 clips including voices, total ≤180 s. Speech needs the exact dialogue in the prompt, otherwise an error.
- Fields: `output_format` wav|mp3|pcm|ogg_opus (default wav), `audio_config{sample_rate 44100 default, speech_rate, loudness_rate, pitch_rate}`, `include` (subtitles.srt/jsonl, video_url), `watermark` (default false).
- 29 generation languages (zh, en, ja, ko, es-MX, de, fr, pt-BR, th, id, vi, ms, ar, es-ES, pt-PT, fil, it, ru, nl, pl, tr, fi, da, no, cs, hu, el, ro, hi).
- Voices: `speaker://<TTS 2.0 speaker id>` (preview audio in the TTS 2.0 voice list) or `file://<id>` for a custom voice enrolled with the Files API (`purpose=voice`, wav/mp3, ≤15 MB, 2–30 s; up to 1000 voices per account, 20 GB total; `expire_at=-1` for no expiry in the example). Stored voice, not stateless; reusable.
- Price: text-to-audio and reference-to-audio without video $0.15, with video $0.90, track separation $0.05 per the table; unit cell is lost in my extraction. Billing text says billable usage = `usage.duration_ms` (original, before speed change); failed/moderated audio not billed [OK]. Per-minute is probable by analogy with 1.0 [НЕ ПРОВЕРЕНО].
- Not available at OR. If framy wants 1.5 it needs a direct BytePlus ModelArk integration (a fourth provider), which is outside the three planned.
- Update, 2 December 2026, evening: OR added `bytedance-seed/seed-audio-1-5` (canonical `…-20261128`, created 1796243905) [CURL `/api/v1/audio/speech/models`, `/api/v1/models/bytedance-seed/seed-audio-1-5/endpoints`]. One provider (`seed`), completion $0.0025 (per second of audio, as 1.0; OR's model page says "$0.15/minute"), the same flags and settings as 1.0: 1 to 3 audio references, or 1 image with `audio: excluded`; `voice` type `unknown`; `response_format` mp3|pcm; `speed` 0.5 to 2. OR's guide gives its 3000-character and 120 s limits for 1.0 only and none for 1.5. The ModelArk page, read again the same day, confirms 10,000 characters (the rest truncated), up to 6 min of audio, clips of [2, 30] s and 15 MB, 1 image of 10 MB, and the 29 generation languages above; the pricing table still loses its unit cell.

## 3. Other things in the maker's speech API
- WebSocket streaming input and an iOS/Android SDK for TTS (not needed).
- ASR 2.0, live interpretation 2.0, `speech-cli` (BytePlus CLI with `tts`, `audio create/dub/translate/separate`), and a documentation MCP server / "speech-docs" skill [OK `…/byteplusvoice/speech-cli-tts` etc.]. Not relevant to framy's three providers.
- Explicit (audio rhythm marker at end) and implicit (metadata) watermarks, off by default [OK].
- Pronunciation dictionary and Markdown filter in 3.0.

## Open questions I could not settle
1. Whether the 5 celebrity-named ids still work on OR/BytePlus, and under what licence. Voice-list page removed them.
2. Retirement date of Seed Audio 1.0 and TTS 2.0 (none published).
3. Seed Audio 1.5 price unit; 3.0 character counting; 3.0 concurrency and free trial; whether OR forwards `instructions`.
4. Whether signed sample URLs keep working after the docs page is rebuilt.
5. Whether home-language-only is a hard requirement per voice.
6. Whether Seed Audio 1.0 on OR accepts TTS 3.0 `uranus` ids as `voice` (maker says TTS 2.0 or cloned ids; OR says "a Seed speaker ID").
