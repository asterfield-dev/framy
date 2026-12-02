# Google Gemini TTS: research for framy (read 2 Dec 2026)

Tags: [OK] = official page read today (URL given); [CURL] = public endpoint queried today; [НЕ ПРОВЕРЕНО] = inference or not reachable without a key.
Copies of the pages are not kept; every URL is in the text.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price (paid tier, per 1M tokens; 25 audio tokens/s) | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `gemini-3.8-flash-tts` / `google/gemini-3.8-flash-tts` | CURRENT (GA 22 Sep 2026; no shutdown date) | Maker: in $0.50 text, out $9.00 audio until 31 Dec 2026; **$1.00 / $18.00 from 1 Jan 2027** ($0.00225 -> $0.0045 per 10 s). OR: $0.50 / $9.00 now | 30 prebuilt + Extended Voice Library (150+ incl. custom, per changelog) | Maker: yes (stored or stateless, consent audio). OR: **no** (`supports_voice_cloning:false`) | Only for voices you design (`sample_audio` WAV). No preview URL/audio for prebuilt or library voices |
| `gemini-3.8-flash-lite-tts` / `google/gemini-3.8-flash-lite-tts` | CURRENT (GA 22 Sep 2026; no shutdown date); recommended replacement for 3.1 preview | Maker: in $0.50, out $6.00 until 31 Dec 2026; **$1.00 / $12.00 from 1 Jan 2027** ($0.0015 -> $0.003 per 10 s). OR: $0.50 / $6.00 now | same | same | same |
| `gemini-3.1-flash-tts-preview` / `google/gemini-3.1-flash-tts-preview` | OUTDATED: shutdown **18 Dec 2026**, replace by 3.8 Flash or Flash-Lite | $1.00 / $20.00 (maker and OR) | 30 prebuilt | no | no |
| `gemini-2.5-flash-preview-tts` / `google/gemini-2.5-flash-tts` | OUTDATED: shutdown **18 Dec 2026** (preview since 20 May 2025), replace by 3.8; since 18 Sep 2026 limited to projects that used it before | Maker $0.50 / $10.00. OR $0.50 / $10.00 | 30 prebuilt | no | no |
| `gemini-2.5-pro-preview-tts` / `google/gemini-2.5-pro-tts` | OUTDATED: shutdown **18 Dec 2026**, replace by 3.8 | Maker $1.00 / $20.00. OR $1.00 / $20.00 | 30 prebuilt | no | no |

Sources: https://ai.google.dev/gemini-api/docs/deprecations.md.txt (table rows for the four old models and "No shutdown date announced" for 3.8) [OK]; https://ai.google.dev/gemini-api/docs/pricing.md.txt [OK]; https://ai.google.dev/gemini-api/docs/changelog (22 Sep 2026, 18 Sep 2026) [OK]; OR `/api/v1/models/google/*/endpoints` and the speech catalog [CURL].

Maker-only vs OR-only: OR carries every maker TTS model. The maker has the Voices API (design, replication, remix, library), mu-law/A-law output and streaming, none reachable through OR. OR's 2.5 ids are `gemini-2.5-flash-tts` / `gemini-2.5-pro-tts` (not "preview"); OR serves them from Vertex only. [НЕ ПРОВЕРЕНО] whether OR keeps 2.5/3.1 alive after 18 Dec 2026; OR's endpoint lists have no expiration_date set (`expiration_date: null` in catalog [CURL]), so expect them to break or vanish then. The 3.8 endpoints are pinned to snapshot `-20260922` on OR [CURL].

The Gemini 3.8 TTS models are the only ones with design/replication/remix and structured `speech_metadata`. [OK] https://ai.google.dev/gemini-api/docs/speech-generation.md.txt, "Supported models".

## 1. Request shape at the maker (Interactions API) [OK]

`POST https://generativelanguage.googleapis.com/v1beta/interactions`, header `x-goog-api-key`. **`v1beta` is required** for these models (model page note).

```json
{
  "model": "gemini-3.8-flash-tts",
  "input": [{"type": "user_input", "content": [{
      "type": "text", "text": "Have a wonderful day!",
      "annotations": [{"type": "speech_metadata", "style": "cheerful and friendly"}]}]}],
  "response_format": {"type": "audio"},
  "generation_config": {"speech_config": [{"voice": "Kore"}]}
}
```

- Response: `steps[]` with `type:"model_output"`, `content[]` blocks of `type:"audio"` with base64 `data`; take the last audio block. SDK shortcut `interaction.output_audio`. Streaming: `stream:true`, events `step.delta` with `delta.type=="audio"`.
- `speech_config` is an **array** `[{voice, language?, speaker?}]` for one voice, an **object** `{"speakers":[{speaker, voice}], "text_normalization"?}` for multi-speaker. API reference (https://aistudio.google.com/api-reference/interactions-api/create-interaction.md [OK]) lists per item `voice`, `language`, `speaker`, and `text_normalization` enum `auto | enabled | disabled` (digits, currencies, dates, units; `disabled` for pre-normalised or phonetic text). The guide says language is auto-detected; the reference has a `language` field with no documented values [НЕ ПРОВЕРЕНО what it accepts].
- Style: `annotations[].speech_metadata.style` (string, free text, per turn) and `.speaker`. `text` is a verbatim transcript, so stage directions in text get read aloud.
- No speed, pitch, volume, seed or temperature field in the TTS docs. Pace and pitch go through `style` ("speaking rapidly", "high pitch"). The legacy generateContent schema has `speechConfig.textNormalization`, `voiceConfig.voice` (discovery doc `v1beta` revision 20261201 [CURL]); OR's adapter forwards generation config such as `temperature` (see section 6), but Google's TTS docs do not document temperature [НЕ ПРОВЕРЕНО effect].
- Limits: input token limit 8,192, output token limit 16,384 (= ~655 s of audio at 25 tokens/s) for both 3.8 models (model pages [OK]). No character limit published; OR shows `max_prompt_tokens: 8192`, `context_length: 32768`, `max_completion_tokens: 16384` [CURL]. Timeouts, rate limits per model: not on the pages read [НЕ ПРОВЕРЕНО].
- Capabilities (model page): text in, audio out; no caching, tools, Live API, thinking. Batch, Flex and Priority tiers listed. Latency class: Flash-Lite "high throughput, low latency", Flash "maximum fidelity" (no numbers).

### Differences from framy's current use (video, `internal/providers/gemini`)
- Same base URL, `x-goog-api-key`, `/interactions`, and `usage` object (`total_input_tokens`, `total_output_tokens`, `output_tokens_by_modality`), so `cost()` in response.go applies with a new `output_audio` line and `input_text`.
- framy sends flat `input:[{type:"text",text}]` blocks and `Background:true, Store:true` for video. TTS docs use `input:[{type:"user_input",content:[{type:"text",annotations:[...]}]}]` and a synchronous call; use `store:false` (framy already does for images) [НЕ ПРОВЕРЕНО whether flat blocks plus annotations work; docs only show the user_input wrapper].
- framy's `inputBlock` has no `annotations`, `generationConfig` only has `thinking_level` (needs `speech_config`), `responseFormat` has `mime_type` but no `sample_rate`/`delivery`; `collect` reads kinds image/video only, audio blocks would need adding.
- framy pins revision `2026-05-20` for the steps schema; the TTS pages use the same `steps` shape. Fine.
- Audio comes inline base64 (`delivery:"inline"` default; reference also lists `delivery:"uri"`, not documented for TTS).
- Voices need a second endpoint family (`/v1beta/voices`) with the same key. Voice creation is separate from the interaction.

## 2. Voices

### Prebuilt (30) [OK] speech-generation.md "Prebuilt voices"; same 30 names in OR enum [CURL]
Zephyr Bright; Puck Upbeat; Charon Informative; Kore Firm; Fenrir Excitable; Leda Youthful; Orus Firm; Aoede Breezy; Callirrhoe Easy-going; Autonoe Bright; Enceladus Breathy; Iapetus Clear; Umbriel Easy-going; Algieba Smooth; Despina Smooth; Erinome Clear; Algenib Gravelly; Rasalgethi Informative; Laomedeia Upbeat; Achernar Soft; Alnilam Firm; Schedar Even; Gacrux Mature; Pulcherrima Forward; Achird Friendly; Zubenelgenubi Casual; Vindemiatrix Gentle; Sadachbia Lively; Sadaltager Knowledgeable; Sulafat Warm.
The docs give one-word descriptors only; no gender, no locale per voice on that page. `GET /v1beta/voices?type=prebuilt` should return gender, pitch, accent, etc. per voice [НЕ ПРОВЕРЕНО: needs a key; unauthenticated call gives 403 PERMISSION_DENIED [CURL]]. No default voice: `voice` is required in the examples; OR needs a voice or a provider default (OR enum has no default [CURL]).

### Extended Voice Library [OK] same page, "Extended Voice Library and filtering"; API ref https://aistudio.google.com/api-reference/voices/list-voices.md
- `GET /v1beta/voices` (SDK `client.voices.list`). Order: your stored voices newest first, then prebuilt catalog voices matching the filter. "Hundreds" per the guide; "150+ prebuilt and custom" per the 22 Sep changelog (sources differ; count unknown [НЕ ПРОВЕРЕНО]).
- Filters (list values OR within a parameter, AND across): `language_code` (BCP-47, case-insensitive exact), `region_code` (ISO 3166-1 alpha-2 / UN M.49), `accent`, `gender` (female/male/neutral), `pitch` (low/medium/high), `persona`, `context` (REST name; `contexts` in SDK: e.g. Audiobook, Conversational, News), `type` (`prebuilt`, `prompted`, `replicated`), `search` (substring over `display_name` and `description`), `page_size` (default 50, max 1000), `page_token`.
- Voice resource fields (https://aistudio.google.com/api-reference/voices.md): `type`, `id` (prebuilt id is the speaker name; custom `voice_...`), `model`, `key` (`voicekey_...`), `expire_time`, `display_name`, `prompted{input, base_voice}`, `language_code`, `region_code`, `accent`, `persona`, `context`, `gender`, `pitch`, `description`, `usage` (tokens, only on prompted create), `sample_audio`.
- Any library voice id can be passed as `voice` in `speech_config` and as `prompted.base_voice`.
- **Sample audio: no preview URL and no audio for prebuilt or library voices.** The API reference states `sample_audio` is "populated only when creating or getting a voice with type prompted; unset when listing voices and for replicated or prebuilt voices". Auditioning the library is a feature of the AI Studio web UI (https://aistudio.google.com/generate-speech), with no documented API. So framy must synthesize its own preview sentence per voice (cost: ~25 tokens/s) and cache it, or link to AI Studio. Older-doc "voice samples" (Cloud TTS) not checked.

### Languages [OK]
Auto-detected from the text; no language parameter documented for 3.8 TTS in the guide (reference lists `language`, unexplained). Flash TTS "over 130" (page table: 132 rows), Flash-Lite "over 100" (model page says 101, table shows 103 ticks; sources differ slightly). Includes Russian, Ukrainian is not in the table I read as a row name (rows are alphabetical; Ukrainian absent between Turkish and Uyghur; Belarusian present) [OK, table read]. Check before promising uk: **Ukrainian is missing from both columns** (Turkish, Uyghur, Vietnamese follow). Flash-Lite lacks e.g. Finnish, Swedish, Thai, Lithuanian, Slovenian. OR doc lists 130+/100+ the same way (OR TTS guide).

## 3. Voice design [OK] https://ai.google.dev/gemini-api/docs/voice-design.md.txt
- `POST /v1beta/voices`, body `{"store":true,"voice":{"model":"gemini-3.8-flash-tts","type":"prompted","display_name":..,"gender":..,"language_code":..,"prompted":{"input":"<1-2 sentence persona>"}}}`. Voice design needs `store:true`.
- Response: `id` (`voice_...`), and `sample_audio` {mime_type `audio/wav`, base64 `data`} (24 kHz mono WAV preview). Same on `GET /v1beta/voices/{id}`; omitted by list. Also a `usage` block (tokens) on creation: the creation is token-billed on the voice model [НЕ ПРОВЕРЕНО: the pricing page has no separate voice-creation line, so the price of one design is unstated; likely billed as TTS tokens].
- Model default when omitted: latest voice design model. Stored voice works with both 3.8 models.
- Design from image: not offered by Google (text only).
- Put permanent traits (age, gender, accent) in design; `style` only for situational delivery.

## 4. Voice replication (cloning) [OK] https://ai.google.dev/gemini-api/docs/voice-replication.md.txt
- Needs **two** recordings of the same adult speaker: `source_audio` (10-30 s of clean natural speech) and `consent_audio` (the speaker reading the consent sentence verbatim, in one of 30 locales; includes ru-RU: "Я являюсь владельцем этого голоса и даю согласие Google на использование этого голоса для создания модели синтетического голоса."; English: "I am the owner of this voice and I consent to Google using this voice to create a synthetic voice model."). Ukrainian and Belarusian are not among the 30 consent locales (list: ar-XA, bn-IN, zh-CN, nl-NL, en-US/GB/IN/AU, fr-FR/CA, de-DE, gu-IN, hi-IN, id-ID, it-IT, ja-JP, kn-IN, ko-KR, ml-IN, mr-IN, pl-PL, pt-BR, ru-RU, es-ES/US, ta-IN, te-IN, th-TH, tr-TR, vi-VN).
- Format: 24 kHz mono 16-bit WAV recommended; API accepts other IANA types (`audio/wav`, `audio/mpeg` shown in the Voice reference). Clips are base64 `data` + `mime_type` in `voice.replicated.source_audio` / `consent_audio`. No transcript needed. Both clips must be authentic human audio: synthetic speech or audio with SynthID/C2PA watermarks is rejected. Record both on the same mic/room or speaker verification may fail.
- Body: `{"store":true|false,"voice":{"model":"gemini-3.8-flash-tts","type":"replicated","display_name":..,"replicated":{...}}}`.
- **Stored** (`store:true`, called the default in the guide): `voice_...` id; max **200 voices per project**, shared with designed/remixed ones; TTL **1 year from last use** (sliding `expire_time`, reset by synthesis or use as base voice). Google keeps extracted conditioning features, not the raw consent recording; `DELETE /v1beta/voices/{id}` removes at once.
- **Stateless** (`store:false`): returns encrypted `voice_key` `voicekey_...` bound to the project with fixed **7-day** `expire_time`; expired key gives `400 INVALID_ARGUMENT`; renew by calling create again with the same two clips. Pass the key as `voice` in `speech_config`.
- Disagreement: the API reference for `store` says "When false (default)", while the guide says stateful is the default. Always send `store` explicitly.
- Requires **paid tier (Tier 1+)** project; no allowlist; available in all supported regions incl. EEA/UK/CH.
- **Price of making a voice: not published** on the pricing page or guide [НЕ ПРОВЕРЕНО]; replicated create returns no `usage`. Synthesis with a cloned voice costs the normal TTS token rate.
- All output carries an imperceptible SynthID watermark.
- Combining cloned/designed voices in multi-speaker: not in one request (see below).
- Flash-Lite page calls itself "reliable voice replication".

## 5. Voice remixing [OK] https://ai.google.dev/gemini-api/docs/voice-remixing.md.txt (released 4 Nov 2026 per changelog)
Same create call with `type:"prompted"`, `store:true`, `prompted.base_voice` (prebuilt name, library id, or any of your `voice_...` prompted ids) plus `prompted.input` with relative edits ("older, warmer, British, slower"). Creates a new independent `voice_...` (counts toward the 200), returns `sample_audio` WAV. Remixes can be chained. Creation model default `gemini-3.8-flash-tts`. Replicated voices as base: the reference says "any prompted or replicated voice that the user has access to", while the remix guide lists only prebuilt, library and prompted (sources differ).

## 6. Style, tags, multi-speaker [OK] speech-generation.md

**`speech_metadata`** per text item: `speaker` (required on every turn in multi-speaker) and `style` (free text, sustained delivery: emotion, pace, volume, pitch, e.g. "whispered urgently", "out of breath", "speaking slowly"). Keep it short; long persona blocks cause drift. Do not put age, gender, name or accent in `style`.

**Inline tags** (angle brackets, English even in other languages, human sounds only, no sound effects): `<argh> <breath> <heavy breath> <exhales> <cackle> <cheer> <chuckle>/<chuckles> <cough> <cry> <gasp> <giggle> <groan> <growl> <grunt> <grr> <hiss> <laugh>/<laughter> <moan> <pant> <pff>/<phew> <scream> <shout> <shriek> <sigh>/<sighs> <sneeze> <snicker> <snort> <sob> <throat-clearing> <tsk> <whimper> <whispers>/<whispering> <yawn> <short pause> <long pause>`.
Other: capitalised words give stress; `...`/`--` hesitations; **backchannels** `|oh really?|` inside a turn (listener reactions, overlap; best on Flash).

**Multi-speaker:** up to **2 speakers**, **prebuilt voices only** in one request. To mix designed/cloned voices, synthesise each turn separately and join the PCM (request `audio/l16` to avoid 44-byte WAV headers). Each turn needs `speaker` matching `speech_config.speakers[].speaker`. OR supports multi-speaker for Gemini (turn list in `input`, each turn with own `voice`/`instructions`).

## 7. Output formats [OK] "Audio output formats" and API reference

| `response_format.mime_type` | Notes |
|---|---|
| `audio/wav` (unary default) | RIFF header, 24 kHz mono 16-bit PCM |
| `audio/l16` (streaming default) | raw headerless 16-bit LE PCM, 24 kHz mono |
| `audio/mulaw`, `audio/alaw` | G.711, "8 kHz" telephony |
| `sample_rate` | optional integer; guide gives 24000 (default), 16000, 8000 |

Sources disagree: the API reference enum for `AudioResponseFormat.mime_type` also lists `audio/mp3` and `audio/ogg_opus`, but the TTS guide's table has only the four above. [НЕ ПРОВЕРЕНО] whether TTS accepts mp3/opus (needs a paid call). Plan on WAV/PCM and convert to mp3/opus in framy (ffmpeg or Go encoder). No bit rate setting. `delivery:"uri"` exists in the reference, undocumented for TTS.
Via OR: `pcm` (default, `audio/pcm`) and `wav` (Gemini only, 24 kHz mono, up to 32 MiB); `mp3` returns 400 for Gemini (OR guide). OR `response_format` enum for these models: `["pcm","wav"]` [CURL].

## 8. Pricing, tokens, cost reporting

At the maker (Standard, paid tier, per 1M tokens) [OK] pricing page and model pages:

| Tier | 3.8 Flash in / out | 3.8 Flash-Lite in / out |
|---|---|---|
| Standard, to 31 Dec 2026 | $0.50 / $9.00 | $0.50 / $6.00 |
| Standard, from 1 Jan 2027 | $1.00 / $18.00 | $1.00 / $12.00 |
| Batch and Flex, 2026 -> 2027 | $0.25 / $4.50 -> $0.50 / $9.00 | $0.25 / $3.00 -> $0.50 / $6.00 |
| Priority, 2026 -> 2027 | $0.90 / $16.20 -> $1.80 / $32.40 | $0.90 / $10.80 -> $1.80 / $21.60 |

- **Price doubles on 1 January 2027** for both 3.8 models, every tier, input and output. Priority tier is 1.8x Standard; Priority is the only paid tier that keeps a free-tier column on the page.
- Input = text tokens; output = audio tokens; "Audio tokens correspond to **25 tokens per second** of audio" (pricing page footnote [OK]). 10 s = 250 tokens = $0.00225 (Flash, 2026).
- Free tier: input and output "Free of charge" on Standard; "Used to improve our products: Yes" on free, No on paid. Batch/Flex have no free tier. Free-tier rate limits for TTS are not on the pages read [НЕ ПРОВЕРЕНО]. Voice replication needs paid tier.
- No minimum charge stated. No per-character price; to estimate before a run: text tokens (~chars/4, [НЕ ПРОВЕРЕНО] for non-Latin) plus seconds-of-speech x 25. Speech length is not known in advance (about 14-17 characters/s English is a rule of thumb, [НЕ ПРОВЕРЕНО]).
- Older models (maker): 3.1 preview $1.00/$20.00 (batch $0.50/$10.00); 2.5 Flash preview $0.50/$10.00 (batch $0.25/$5.00); 2.5 Pro preview $1.00/$20.00 (batch $0.50/$10.00).
- **Actual cost after a run:** the interaction response carries `usage` with `total_input_tokens`, `input_tokens_by_modality[]`, `total_output_tokens`, `output_tokens_by_modality[]` (modality `audio`), cached tokens (API reference "Usage" [OK]; framy already parses the same object). Seconds of audio = audio tokens / 25. TTS-specific example of the usage payload: not shown in docs [НЕ ПРОВЕРЕНО]. Prompted voice creation returns `usage` too; replicated does not.

At OpenRouter [CURL] `/api/v1/models/google/*/endpoints`, the speech catalog:

| OR model | prompt $/token | completion $/token | per 1M | endpoints |
|---|---|---|---|---|
| gemini-3.8-flash-tts | 0.0000005 | 0.000009 | $0.50 / $9.00 | google-ai-studio, google-vertex/global |
| gemini-3.8-flash-lite-tts | 0.0000005 | 0.000006 | $0.50 / $6.00 | google-ai-studio, google-vertex/global |
| gemini-3.1-flash-tts-preview | 0.000001 | 0.00002 | $1 / $20 | google-vertex/us-central1 only |
| gemini-2.5-flash-tts | 0.0000005 | 0.00001 | $0.5 / $10 | google-vertex/global only |
| gemini-2.5-pro-tts | 0.000001 | 0.00002 | $1 / $20 | google-vertex/global only |

OR passes Google's price through at the same token rates, no markup visible (`discount:0`). Unlike most OR TTS models (per character), Gemini is **per token**: OR guide says "most models per character", but these report `pricing.prompt/completion` per token. [НЕ ПРОВЕРЕНО] whether OR raises the 3.8 prices on 1 Jan 2027 (probably, since upstream does); re-read `/models?output_modalities=speech` in January. OR cost after a run: `X-Generation-Id` response header, then OR generation lookup (needs key) [НЕ ПРОВЕРЕНО]; Google-side `usage` is not returned in the audio byte stream. OR's `context_length` 32,768 vs maker input 8,192 (OR `max_prompt_tokens` 8192 [CURL]).

## 9. OpenRouter route [OK OR TTS guide, OR create-speech reference; CURL endpoints]

- `POST /api/v1/audio/speech`: `model`, `input` (string or list of turns `{text, voice?, instructions?}`), `voice` (enum of the same 30), `instructions` -> sent as `speech_metadata.style` on the text part, `response_format` pcm|wav, `speed` (not published for Gemini; enum has no `speed` key [CURL] so expect it ignored or 400, [НЕ ПРОВЕРЕНО]), `output_delivery` stream|url (24 h signed URL), `provider`.
- `provider.options.google-ai-studio.<key>` (also `google-vertex`): "Any other `speech_metadata` fields can be passed in provider options and are merged onto the same text part. All remaining provider options are forwarded as generation config" (example `temperature: 0.7`). If you pass your own `speechConfig` it replaces OR's. Multi-speaker: OR builds `multiSpeakerVoiceConfig` itself (so it uses the generateContent schema upstream, not Interactions) [inferred from the field names, НЕ ПРОВЕРЕНО].
- Endpoint flags for all five models, both providers: `supports_voice_cloning:false`, `supports_multiple_audio_references:false`, `supports_image_reference:false`, `supports_diarization:false` [CURL]. So `input_references` is not usable with Gemini on OR.
- **Not reachable via OR:** voice design, replication, remix, Extended Voice Library (voice enum is only the 30 names), `voice_...`/`voicekey_...` ids (they belong to a Google project; with OR's own key they do not exist; BYOK of an AI Studio key might make them resolve [НЕ ПРОВЕРЕНО]), mulaw/alaw, `sample_rate`, streaming of unary vs l16 choice, `text_normalization` (only via passthrough if it maps [НЕ ПРОВЕРЕНО]), Batch/Flex/Priority tiers, `sample_audio`.
- Languages and tags: same as the maker (OR lists 130+/100+ and "detected from the text").

## 10. Anything else worth knowing for framy
- The maker's CLI/SDK minimums: `google-genai >= 2.25.0`, `@google/genai >= 2.24.0`; Gemini CLI `gemini-api tts` (v0.5.0+).
- Output WAV has a 44-byte header; PCM is 24 kHz, so framy can read duration as bytes/48000 for a cost check against `output_tokens_by_modality`.
- Stateful voices carry lifecycle: framy must store `voice_...` ids per user key, delete on request, and renew within a year; stateless keys need a re-create every 7 days with the original clips, so framy would need to keep the clips (privacy tradeoff) or use stateful. Quota of 200 is per Google project (per user key in framy's model).
- Live API (bidirectional audio) is separate and not needed.
- The consent step makes cloning a two-clip form; the CLI must accept both files. Consent text must be read in a supported locale.
- `store` semantics, `language` field, mp3/opus support, price of voice creation, per-voice metadata of the library, and rate limits are the unverified gaps.

## Not verified (needs a key or a paid call)
`GET /v1beta/voices` real payloads (counts, per-voice gender/language/description), whether it carries any audio URL (docs say no), TTS `usage` sample, mp3/opus support, `language` field values, voice-creation price, free-tier rate limits, OR behaviour on `speed`, `temperature` effect, OR price after 1 Jan 2027.
