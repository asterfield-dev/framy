# AssemblyAI text-to-speech (read 2026-12-02)

Owner decision of 4 December 2026: framy supports every model OpenRouter carries, so `assemblyai-tts-1` is no longer hidden. The recommendation to skip it below is the 2 December research view. On 4 December 2026 both endpoints (`assemblyai`, `assemblyai/eu-north-1`) were live at $0.000015 a character [CURL].

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `assemblyai-tts-1` / `assemblyai/assemblyai-tts-1` (slug `assemblyai-tts-1-20261028`) | current, the only model; no successor, no deprecation notice found | $15 per 1M input characters at both | maker: "thousands" in a dashboard catalog (34 documented); OpenRouter enum: 20 | maker: yes (dashboard only, no create API); OpenRouter: no (`supports_voice_cloning:false`, `{"id":...}` voice refused) | web only (dashboard catalog); no URL in any API |

Sources: [OK] = docs read today via https://www.assemblyai.com/docs/llms-full/text-to-speech-{1..4}.txt (Markdown dump of every TTS page), https://www.assemblyai.com/pricing.md, https://www.assemblyai.com/docs/api-reference/specs/streaming-tts-speech.yaml (OpenAPI). [CURL] = public endpoints queried today.

## 1. Launch and model status

- Launched October 27, 2026: "Model: AssemblyAI-TTS-1, Launched: October 27, 2026" [OK pricing.md]. OpenRouter slug date 20261028, `created` 1793217672 = 28 Oct 2026 [CURL openrouter.ai/api/v1/models/assemblyai/assemblyai-tts-1/endpoints]. Docs say Python SDK 1.8.2 / JS SDK 4.42.0 or later carry TTS [OK quickstart].
- Maker has one marketed model, `assemblyai-tts-1`, the default for all six languages in both regions [OK voices]. Error code `model_retired` exists ("message names its successor") but no retired model is listed [OK].
- **Discrepancy (flag):** the maker's public key-free model lists show six per-language models `assemblyai-tts-en/es/de/it/fr/pt`, `is_ready:false`, pricing `<TBD>` [CURL https://tts.us.assemblyai.com/v1/openrouter/models, /v1/openai/models]. The OpenAI-route spec says `model` accepts either `assemblyai-tts-en` or `assemblyai-tts-1` [OK spec.yaml]. The OpenRouter guide says the per-language names "don't exist on OpenRouter" [OK .../docs/tts/openrouter]. Treat `assemblyai-tts-1` as the only usable model; the per-language names look like legacy or pre-launch ids [НЕ ПРОВЕРЕНО].
- OpenRouter has the same single model, two endpoints: `assemblyai` (US, us-east-1) and `assemblyai/eu-north-1` (EU) [CURL]. Maker-only: cloning, word timings, WebSocket, WAV/G.711, other sample rates, speed field, EU choice on a normal key.

## 2. Request fields

### Direct HTTP API: `POST https://tts.us.assemblyai.com/v1/speech` (EU: `tts.eu.assemblyai.com`) [OK spec.yaml, http-api/overview]
| Field | Values |
|---|---|
| `text` | 1 to 5,000 code points, required |
| `voice_id` | slug (`aai-kyla`), UUID, or own cloned-voice slug. Default: default voice of the language (English: `aai-kyla`) |
| `model_id` | `assemblyai-tts-1` (optional) |
| `language` | full English name: `english spanish german italian portuguese french`, case-insensitive; not a code. Default: voice's own language, else English |
| `encoding` | `pcm_s16le` (default), `pcm_mulaw`, `pcm_alaw`, `mp3` |
| `container` | `raw` (default), `wav` (needs a pcm encoding) |
| `sample_rate` | 8000, 16000, 22050, 24000 (default), 44100, 48000 |
| `bit_rate` (MP3) | 32000, 48000, 64000 (default), 96000, 128000; max 64000 at 8 kHz |
| `stream` | default true; false returns a whole file with Content-Length |
| `speed` | accepted only if equal to 1 |
| `extend_biometric_consent` | bool, renews a cloned voice |
Auth: raw key or `Bearer` in `Authorization`; temporary tokens (product `tts`). Mono audio only. CORS open. Unknown fields ignored and echoed in `X-TTS-Unknown-Params`.
Also: `POST /v1/speech/events` (SSE: base64 PCM/G.711 plus per-word timings in ms), WebSocket `wss://tts.{us,eu}.assemblyai.com/v1/ws` (one session per call, Generate/Flush/Cancel, word boundaries), `POST /v1/openai/audio/speech` (OpenAI shape; `response_format` mp3 default, pcm, wav, mulaw, alaw; `stream_format:"sse"`; opus/aac/flac refused; `instructions` ignored), `GET /v1/openai/models`, `GET /v1/openrouter/models` (no key).

### Through OpenRouter [OK .../docs/tts/openrouter, CURL OpenRouter]
- `POST https://openrouter.ai/api/v1/audio/speech`; `input` 1 to 5,000 chars; `voice` string (slug, UUID, or OpenAI name like `alloy`, which maps to the language's default voice; bare `kyla` refused 400); `response_format` `pcm` (default, 24 kHz 16-bit mono) or `mp3` (64 kbps mono 24 kHz) only; `speed` must be 1 or omitted (else 400); `instructions` accepted and ignored.
- `provider.options.assemblyai.language`: the only forwarded option (name or ISO 639-1 code). Top-level `language` is silently ignored. `sample_rate`, `voice_id`, `extend_biometric_consent` and any other key are dropped without error.
- OpenRouter `/audio/speech/models` lists voice enum of 20 and formats mp3/pcm, no speed field [CURL]. The AssemblyAI doc says any slug or UUID is accepted as a string, so the 20-voice enum is probably only the OpenRouter picker list [НЕ ПРОВЕРЕНО by a live call; no POSTs allowed].
- Endpoint flags: `supports_voice_cloning`, `supports_multiple_audio_references`, `supports_image_reference` all false [CURL].
- Not reachable via OpenRouter: cloned voices, WAV/G.711, other sample rates and MP3 bit rates, word timings, WebSocket, temporary tokens, `X-TTS-*` headers. Response has `X-Generation-Id` only. EU routing needs OpenRouter in-region endpoint (Business/Enterprise plan) [OK].

## 3. Voices
- Maker: dashboard catalog "thousands of voices across six languages" [OK voices]. Docs table lists 34 starter voices with description, accent, gender/age; all 20 OpenRouter voices are among them. Voice recorded in one language, but `assemblyai-tts-1` speaks every voice in all six languages (best in its own language).
- OpenRouter 20 voices [CURL]: aai-antonioluis, aai-audrey, aai-carrie, aai-constanza, aai-donatien, aai-ernest, aai-ewald, aai-gunther, aai-hailey, aai-jorg, aai-kyla, aai-magdalena, aai-malvina, aai-nancy, aai-oriol, aai-peter, aai-sara, aai-steven, aai-titus, aai-troy.
- Documented voices not in OpenRouter's enum: aai-aaliyah, abdiel, annabelle, april, buford, cloyd, dorsey, gunnar, lilla, percival, yasmin (English); giada (Italian); benicio, nelson (Portuguese BR). Italian and French have only one documented voice each (giada, donatien).
- Documented voice details [OK voices]:
  - English American: aaliyah (F young), annabelle (F young high), april (F young fast), audrey (F middle, warm raspy), dorsey (M older raspy), ernest (M middle, high, fast), ewald (M middle), gunnar (M older), hailey (F young), kyla (F young, energetic; default), peter (M middle), sara (F young, soft), titus (M young, deep).
  - English British: buford (M older deep), carrie (F middle, crisp), cloyd (M older, high), lilla (F middle nasal), nancy (F middle), percival (M older), yasmin (F middle).
  - English Scottish: abdiel (M older warm), troy (M young deep). Australian: steven (M middle deep).
  - Spanish (Mexican): antonioluis (M deep; default), constanza (F young), malvina (F middle), oriol (M middle gravelly).
  - German: gunther (M middle), jorg (M middle), magdalena (F young whisper; default).
  - Italian: giada (F young; default). French: donatien (M middle; default). Portuguese (Brazil): benicio (M young), nelson (M older raspy; default).
  - Gender is stated in prose only ("man", "woman"), not a field.
- Voice list API: none found. `GET /v1/voices` answers 401 (exists or is a generic auth gate; undocumented) [CURL]. Only documented voice endpoint is `DELETE /v1/voices/{voice}`. The catalog is a dashboard page behind login [OK].
- **Samples:** no per-voice preview URL in any API, spec or doc. "Listen to each voice" is only in the dashboard catalog and playground [OK voices]. The docs table has no audio links. To get samples framy would have to synthesize them itself (cheap: ~100 chars = $0.0015).

## 4. Prosody, tags, dialogue
- No speed (fixed 1), pitch, volume, temperature, seed, or style field. No `instructions` support (ignored) [OK].
- Control is via text only [OK prompting-guide]: `!` emphasis, `?!` surprise, comma/ellipsis for short pause, trailing `--` for cutoff, ALL CAPS for stress, fillers ("uh, um"), stutters `c-c-can't`, false starts. Numbers: `4-3-2-1` digit by digit, `4,321` whole number. Server normalizes currency, phones, dates, emails, URLs, measurements, times in each language.
- **No inline tags.** Square brackets are read aloud: `[laughs]` is spoken as "laughs"; strip them. Emoji and Markdown/HTML are dropped [OK].
- No multi-speaker dialogue: one voice per request or session.

## 5. Cloning [OK cloned-voices; НЕ ПРОВЕРЕНО for anything beyond docs]
- Created only in the AssemblyAI dashboard ("Create voice clone", record or upload). No public create-voice API (only DELETE). So framy cannot create clones through the API; the person would clone in the dashboard and paste the slug.
- Sample: one speaker, in the voice's language, 10 to 30 seconds (dashboard uses up to 30 s of a recording under 2 minutes); WAV recommended. No transcript requested. Consent attested at creation; account must accept biometric data terms (dashboard data-controls page), else 403 `biometric_terms_not_accepted`.
- Lifetime: usable 60 days after consent last given (`voice_expires_at`); renewable by `extend_biometric_consent:true` on a request (owner only); expired voice cannot be revived, recreate it. Delete: dashboard or `DELETE /v1/voices/{slug|uuid}` (204); data removed within ~2 days.
- Bound to the data zone where created (US or EU host only).
- Price: same $15/1M chars, no creation fee stated [OK pricing.md]. Quota for number of clones not stated.
- Not through OpenRouter. No voice design from text or image. No stateless reference-clip cloning.

## 6. Limits, pricing, streaming
- Text 5,000 chars per HTTP request (2,000 per WebSocket Generate). Request max 600 s of audio; first audio must come within 20 s; body 131,072 bytes. Rate: 50 requests/min on free plan, 1,000+ on paid; US and EU count separately [OK http-api/overview].
- Price: $15 per 1M input characters (unicode code points), same in EU, same for clones; $50 free credits at signup, no card [OK pricing.md]. OpenRouter: `pricing.prompt 0.000015` per char = same $15/1M, `discount 0` [CURL]. No markup visible. No minimum charge stated.
- Real cost: direct, `X-TTS-Billed-Characters` header (sent with first audio on a streamed response; final count in SSE `Termination.billed_characters`). Errors before audio cost nothing; mid-stream cut by their failure is free. OpenRouter: cost via `X-Generation-Id` and its generation API; the `X-TTS-*` headers are not passed [OK].
- Streaming: yes; first audio usually within a few hundred ms (`Server-Timing` header). Latency-oriented model aimed at voice agents.
- Languages: English, Spanish, German, Italian, Portuguese, French only. No Russian, Ukrainian, Belarusian; no language detection.

## 7. Is it worth offering
- Through OpenRouter: marginal for framy. Fixed speed, no style control, no tags, no cloning, 20 voices, six languages without ru/uk/be. Price equals most mid-tier rivals; not cheap.
- Direct: the only reason is cloning (dashboard-only, 60-day expiry, no API creation, so framy's cloning flow cannot use it) and word timings. Not worth a direct integration.
- Recommendation: list the OpenRouter model as a plain "speech" option only if the catalog wants breadth, with voice enum of 20, formats mp3/pcm, `provider.options.assemblyai.language` as the single parameter, no cloning. I would skip it for the first release because the owner's priorities (cloning, samples, ru/uk/be audience) are not met.

## 8. Not verified
- Live synthesis (no POSTs). Whether OpenRouter really accepts voices outside its 20 enum values. Real quality of any voice. Whether `GET /v1/voices` is a real route. Voice count in the dashboard beyond "thousands". Why per-language models `assemblyai-tts-en…pt` are listed as not ready.
