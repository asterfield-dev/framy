# Alibaba / Qwen TTS: research for framy (read 2026-12-02)

Legend: [OK] = official page read today (URL given). [CURL] = public key-free endpoint queried today. [НЕ ПРОВЕРЕНО] = inference or third-party only.
Doc base: `https://www.alibabacloud.com/help/en/model-studio/` (append `.md` for Markdown; `llms.txt` exists). The parsed voice table is `docs/research/voice/data/qwen-voices.json`.

## Summary table

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `qwen-audio-3.1-tts-plus` / OR since 2 December 2026 | **current** (newest Plus) | $0.30 / 10k chars (Singapore/International) [OK] | 4 system | yes (stored voice) + voice design | yes, public WAV URLs on a doc page only |
| `qwen-audio-3.1-tts-flash` / OR since 2 December 2026 | **current** (newest Flash) | $0.23 / M input tokens + $1.87 / M output tokens (Singapore) [OK]; token-billed, not per char | ~153 system voices incl. 60+ per-language voices (Russian, Ukrainian, Belarusian included) | yes + voice design | yes, WAV URLs on a doc page only |
| `qwen-audio-3.0-tts-plus` / `qwen/qwen-audio-3.0-tts-plus` | **outdated-but-live**: superseded by 3.1-plus; no shutdown date found | $0.20 / 10k chars (International). OR: $0.00002/char = $0.20/10k, same [CURL] | 2 system (+500 "base voices" via xlsx) | cloning yes at Alibaba, **no via OR**; voice design **no** | yes (doc page) |
| `qwen-audio-3.0-tts-flash` / `qwen/qwen-audio-3.0-tts-flash` | **outdated-but-live**: superseded by 3.1-flash; no shutdown date found | $0.15 / 10k chars (International). OR: $0.000015/char = $0.15/10k, same [CURL] | 11 system (+500 base voices) | cloning yes at Alibaba, **no via OR**; voice design **no** | yes (doc page) |
| `qwen3-tts-flash` (+ `-realtime`) / not on OR | older generation, still listed; **not recommended** | $0.10 / 10k chars (Intl.) [OK] | 17 | no | doc page |
| open weights `Qwen3-TTS-12Hz-1.7B-*` / `qwen/qwen3-tts-1.7b` (Together) | current open model (Jan 2026 weights) | $20 / 1M chars = $0.20 / 10k [OK Together docs, CURL OR] | 9 preset | OR flags `supports_voice_cloning: true` (1 clip), unverified at Together | no |

Headline points:
- On 2 December OpenRouter's two Qwen-Audio models were **3.0**. Alibaba ships **3.1** (Plus and Flash) with a much bigger voice set, voice design for both, and Russian/Ukrainian voices. As of 4 December 2026 3.1 Plus (4 voices) and Flash (153 voices) are on OpenRouter, listed since 2 December 2026 (16:19 UTC); 3.0 remains, and Alibaba's model list shows no closing notice for it.
- OR's "only 2 voices" is not a truncation of an API list: it is a hand-picked subset. At Alibaba, 3.0-plus officially has exactly those 2 system voices (`longanlingxin`, `longanlufeng`). 3.0-flash has 11 system voices, OR exposes 2 (`loongjohn`, `longanhuan_v3.6`). Plus >500 undocumented-in-API "base voices" at Alibaba.
- Via OpenRouter, Alibaba endpoints have `supports_voice_cloning: false` for both Qwen-Audio models [CURL]. Cloning needs Alibaba direct.
- Alibaba direct needs a **workspace ID** in the hostname (new domain scheme) and a region-bound API key. A framy direct provider would need that config field.

## 1. Model status

### Alibaba Model Studio TTS family [OK model-list-speech-synthesis.md, tts-model.md]
- Qwen-Audio-TTS: `qwen-audio-3.1-tts-plus`, `qwen-audio-3.1-tts-flash`, `qwen-audio-3.0-tts-plus`, `qwen-audio-3.0-tts-flash`.
- The "Speech synthesis overview" (tts-model) recommends only 3.1-flash (real-time) and 3.1-plus (content production). 3.0 are listed under "supported models" and still documented, with prices.
- Supersession of 3.0 by 3.1 is my reading of the overview page (recommendation only 3.1) and of the model naming. I found **no deprecation notice or EoS date** for 3.0 (checked llms.txt, model-depreciation policy page: generic policy only, stable models get 3 months EoS notice; release-notes page; none names TTS). Verdict wording: "superseded, no retirement announced". [НЕ ПРОВЕРЕНО: launch date of 3.1; OR created 3.0 on 2026-07-23 (epoch 1784817207).]
- Other TTS at Alibaba (not Qwen-Audio): CosyVoice v3.5 plus/flash, v3 plus/flash, v2; `qwen3-tts-flash` and `qwen3-tts-flash-realtime` (17 voices, older Qwen3 line); `qwen-audio-3.1-tts-next` (AudioGen: speech + sound effects + ambience, zh/en only, non-streaming, up to 240 s podcasts, token-billed $0.93 in / $1.87 out per M tokens) [OK qwen-audio-3-1-tts-next.md]; Sambert and MiniMax listed as "other models".
- OpenRouter has three Qwen speech models only [CURL /models?output_modalities=speech]: the two 3.0 and `qwen/qwen3-tts-1.7b`.

### OpenRouter side [CURL]
- `qwen/qwen-audio-3.0-tts-flash` (slug `-20260723`), endpoint "Alibaba" tag `alibaba`, price 0.000015, `context_length` 0, created 2026-07-23. `supported_parameters` listed: `voice` enum [`loongjohn`,`longanhuan_v3.6`], `response_format` [`mp3`,`pcm`], `instructions` type `unknown`.
- `qwen/qwen-audio-3.0-tts-plus`: price 0.00002, voices [`longanlingxin`,`longanlufeng`], same formats, `instructions` `unknown`.
- `qwen/qwen3-tts-1.7b`: provider Together, price 0.00002, `context_length` 4096, max completion 3686, voices [`vivian`,`serena`,`uncle_fu`,`dylan`,`eric`,`ryan`,`aiden`,`ono_anna`,`sohee`], formats [`mp3`,`pcm`], input audio references min 1 max 1, `supports_voice_cloning: true`, `supports_multiple_audio_references: false`, `supports_image_reference: false`. Note `voice.references: "excluded"`: when you send a reference clip you omit `voice`.
- The per-model OR path `GET /api/v1/models/qwen/qwen3-tts-1.7b` returned 404; use `/api/v1/audio/speech/models/qwen/qwen3-tts-1.7b` (works) or `/models/{id}/endpoints`.
- No per-language list for the Qwen-Audio models on OR (OR guide says so, OR TTS guide).
- `provider.options` keys: OR's schema accepts `alibaba: {}` and `together: {}` as free objects with no documented fields [CURL spec in OR create-speech reference]. **What OR forwards is undocumented.** [НЕ ПРОВЕРЕНО] whether `instructions`, `language_hints`, `seed`, `pitch`, `volume` reach Alibaba. OR lists `instructions` for Qwen-Audio as type `unknown`, i.e. OR itself does not publish the semantics. A single throwaway real call is the only way to settle it (not allowed in this research).

## 2. Request fields at Alibaba direct (3.1 and 3.0 share the same HTTP API)

Endpoint (non-real-time) [OK qwen-audio-tts-http-api.md]:
`POST https://{WorkspaceId}.ap-southeast-1.maas.aliyuncs.com/api/v1/services/audio/tts/SpeechSynthesizer` (Singapore) or `{WorkspaceId}.cn-beijing.maas.aliyuncs.com` (Beijing). Old hosts `dashscope-intl.aliyuncs.com` / `dashscope.aliyuncs.com` "continue to work" [OK voice-clone-design-http-api.md]. API keys differ per region. `Authorization: Bearer <key>`. Header `X-DashScope-SSE: enable` for SSE streaming.

Body (all under `input`): 
| field | type | notes |
|---|---|---|
| `model` (top level) | string | e.g. `qwen-audio-3.1-tts-flash` |
| `input.text` | string, required | plain text, or SSML with `enable_ssml`; LaTeX in `$..$` read in Chinese |
| `input.voice` | string, required | system voice id or cloned/designed voice id; must belong to the same model |
| `format` | `mp3` (default), `pcm`, `wav`, `opus` | |
| `sample_rate` | 8000, 12000, 16000, **22050 (default)**, 24000, 44100, 48000 | opus: 8000/12000/16000/24000/48000 |
| `bit_rate` | 6..510 kbps, default 32 | opus only |
| `volume` | int 0..100, default 50 | |
| `rate` | float 0.5..2.0, default 1.0 | speed |
| `pitch` | float 0.5..2.0, default 1.0 | |
| `enable_ssml` | bool | SSML on voices flagged "SSML: Supported"; not on premium English `loong*` 3.0 voices |
| `word_timestamp_enabled` | bool, streaming only | word start/end ms in `output.sentence.words` |
| `seed` | int 0..65535, default 0 | reproducible output |
| `language_hints` | array of 1 | zh en fr de ja ko ru pt th id vi es it ms fil ar `other`; for 3.1-flash multilingual/dialect voices selects language or dialect (e.g. `zh-sh`, `zh-sc`, `zh-cq`, ... 13+ dialect codes) |
| `instruction` | string | natural-language delivery/dialect/emotion. Applies to system, cloned and designed voices of all four Qwen-Audio models [OK non-realtime-tts-user-guide.md]. Recommended to state the language in it ("Speak in Dutch, slowly and clearly."). Max length for Qwen-Audio: **not stated** (CosyVoice limit is 100 chars; do not assume it applies) |
| `enable_aigc_tag`, `aigc_propagator`, `aigc_propagate_id` | | invisible AIGC watermark in WAV/MP3/Opus |
| `hot_fix.pronunciation` / `hot_fix.replace` | arrays | Pinyin pronunciation fixes / text replacement |
| `enable_markdown_filter` | bool | strips Markdown for reading aloud |

Note: the OR parameter name is `instructions` (plural), Alibaba's is `instruction` (singular). Field names differ; rely on OR's adapter mapping only after a real test.

Response (non-streaming): JSON `output.audio.url` (**valid 24 h**, download needed), `output.audio.id`, `expires_at`, `output.finish_reason: "stop"`, `usage`, `request_id`. SSE: events `sentence-begin` / `sentence-synthesis` (base64 chunks in `output.audio.data`) / `sentence-end` with cumulative `usage`; final event has the URL.

Inline tags in `text` (same for 3.1 and 3.0, no extra parameter) [OK non-realtime-tts-user-guide.md]:
- Emotion/style, apply until next control tag: `[sad] [amazed] [deep and loud shouting] [trembling] [angry] [excited] [sarcastic] [curious] [like dracula] [bored] [tired] [scornful] [shouting] [asmr] [panicked] [mischievously] [empathetic] [whispers] [reluctantly] [crying] [serious] [very slowly] [very fast]`
- Nonverbal sounds: `[gasp] [sighing] [clears throat] [giggles] [laughing] [cough] [snorts]`
- The docs section header says it applies to all four Qwen-Audio models. [НЕ ПРОВЕРЕНО] whether these tags work on every voice (e.g. 3.0 premium English voices have no instruction control/SSML, so tags probably do not either).

Limits [OK]:
- Max chars per HTTP request: **not stated** on the HTTP API page ("Max Input Length —" on model pages). WebSocket: 20,000 chars per message, 200,000 cumulative, send interval <= 23 s [OK qwen-audio-tts-client-events.md]. [НЕ ПРОВЕРЕНО] HTTP limit.
- Rate limit: 180 RPM per model, both regions [OK model pages].
- Latency: 3.0-flash "first-packet latency within 200 ms" (real-time use) [OK]. 3.1-flash "designed for low-latency interaction".
- Streaming: yes (SSE over HTTP; WebSocket, AOQ for bidirectional).
- Multi-speaker dialogue: **not found** for the Qwen-Audio TTS models. (`qwen-audio-3.1-tts-next` does podcasts, zh/en only; not researched in depth.)

## 3. Voices

No voice-list **API** for system voices (only docs). The only list API is `list_voice` for the account's own cloned/designed voices. Voices are model-bound ("cannot be mixed across models"; mismatch gives `InvalidParameter` [OK qwen-audio-tts-voice-list.md]). Default voice: none (`voice` required).

### qwen-audio-3.1-tts-plus (4 voices; ids end `_v3.1`)
`longanlingxin_v3.1` F, `xunanchuan_v3.1` M, `longanhuan_v3.1` F, `longanfengyue_v3.1` F. All: SSML, instruction, timestamps supported. Page does not state languages per voice for Plus (Chinese + English implied; [НЕ ПРОВЕРЕНО]). Each has 3 preview WAVs.

### qwen-audio-3.1-tts-flash (153 parsed entries, single-language/gender data per entry)
- Core multilingual+dialect voices (4): `longanhuan_v3.1`, `longanlingxin_v3.1`, `longanfengyue_v3.1`, `xunanchuan_v3.1`. Support dialects (Shanghainese, Cantonese, Northeastern, Chongqing, Shaanxi, Yunnan, Ningbo, Gansu) and ja, ko, fr, de, pt, it, vi, id via `language_hints`.
- ~75 Chinese-oriented voices with descriptions (e.g. `yuxiaoyun_v3.1` F "Energetic, friendly, natural", `longcheng_v3.1` M "Intelligent, magnetic", `longke_v3.1` Children "Innocent"). Most Mandarin only; `Bella_v3.1`/`loongbella_v3.1` Mandarin+English.
- English voices: UK `Emily_v3.1` F, `Luna_v3.1` F, `Eric_v3.1` M, `Luca_v3.1` M; US F `Abby Annie Ava Beth Betty Cally Cindy Donna` (`_v3.1`), US M `Andy Brian David` (`_v3.1`). `andi_v3.1` M "ABC accent".
- **~50 per-language voices** named `qwen-audio-3.1-tts-flash-{name}_{lang}` (note: the full string is the voice id): 
  - Russian `qwen-audio-3.1-tts-flash-veter_ru` (M), Ukrainian `qwen-audio-3.1-tts-flash-zoria_uk` (M), Belarusian `...zorka_be` (F), Polish `zorza_pl` (M), Czech `jitrenka_cs` (M), Bulgarian `zora_bg`, Serbian `jasna_sr`, Croatian `lipa_hr`, Slovenian `zarja_sl`, plus Dutch, Hungarian, Romanian, Danish, Greek, Norwegian, Swedish, Hindi, Slovak, Finnish, Urdu, Turkish, Persian, Hebrew, Mongolian, Azerbaijani, Catalan, Khmer, Lao, Georgian, Afrikaans, Nepali, Malayalam, Luxembourgish, Albanian, Tamil, Sinhala, Telugu, Estonian, Cebuano, Bosnian, Burmese, Armenian, Latin, Icelandic, Maltese, Swahili, Kazakh, Seychellois Creole, Mexican Spanish, Brazilian Portuguese, ja/ko/fr/de/it/es/pt/ar/id/vi/ms/th/fil.
  - Full machine-readable list with gender and preview URLs: `docs/research/voice/data/qwen-voices.json`.
- Regional note: "Multilingual and dialect voices, premium English voices and minor-language voices support Beijing and Singapore; other voice types support only the Beijing region." So for an international (Singapore) key, the ~75 Chinese-only voices are **not available**. [OK]

Russian/Ukrainian summary: 3.1-flash has one Russian male and one Ukrainian male system voice, one Belarusian female. Cloned voices speak Russian (reference language `ru` supported), and `language_hints` accepts `ru`/`other` (Ukrainian listed under "other": "supported by qwen-audio-3.1-tts-flash"). 3.1-plus/3.0 models are Chinese/English (3.0: "Chinese (Mandarin) and English" per voice; 3.0 premium English voices English only). Via OpenRouter, the 3.0 voices are zh/en only; framy can only reach Russian/Ukrainian through `qwen3-tts-1.7b` (Russian yes, Ukrainian no) or Alibaba direct 3.1-flash.

### qwen-audio-3.0-tts-plus (2): `longanlingxin` F 25y "warm and caring", `longanlufeng` M 25y "bright and cheerful"; zh (Mandarin) + en; SSML/instruction/timestamp yes.
### qwen-audio-3.0-tts-flash (11)
`longanfengyue` F, `longanyuanfei` F, `longanlingxi` F, `longanxiaoxin` F, `longanhuan_v3.6` F (zh+en); `longjielidou_v3.6` M boy (5y), `longpaopao_v3.6` F girl (5y), `longhuohuo_v3.6` M, `longchuanshu_v3.6` M (Sichuan accent); English-only with **no** SSML/instruction/timestamp: `loongmary` F UK, `loongeva_v3.6` F US, `loongjohn` M US. OR exposes only `longanhuan_v3.6` and `loongjohn`, so on OR flash the instruction control is likely **ineffective for `loongjohn`** [OK voice list says "Instruction control: Not supported" for it; whether OR passes it anyway is НЕ ПРОВЕРЕНО].
### "Base voices"
3.0 plus and flash each have >500 extra "base voices" (made by cloning), id format `qwen-audio-3.0-tts-{plus|flash}-{suffix}`, listed only in Excel files (links on the voice list page) with a zip of previews [OK]. Not a fit for a catalog.

## 4. Samples (preview audio)

- Published on the **doc web page only**, as `<audio><source src="https://g-adoc.alcasset.com/media/maas_docs/.../*.wav">` (3.1 and 3.0-base) and `help-static-aliyun-doc.aliyuncs.com/.../*.wav` (3.0-system). There is **no API field and no preview-URL endpoint**. [OK qwen-audio-tts-voice-list.md]
- The WAV URLs are public and key-free: HEAD on `https://g-adoc.alcasset.com/media/maas_docs/sfm/common/audios/6a4b3c2d1e0f9070.wav` (the Russian voice) returned HTTP 200, `audio/wav`, 495,404 bytes [CURL].
- 3.1 core voices have 3-5 samples each; most other 3.1-flash voices exactly 1. URL hashes look stable but could be rotated on a docs rebuild [НЕ ПРОВЕРЕНО]. framy options: vendor a one-time mapping voice id -> URL (generated by `tools/parse_qwen.py`), or host copies. License of the sample audio for redistribution: [НЕ ПРОВЕРЕНО].
- OR: no preview field in any Qwen model response [CURL].
- Voice design returns a **preview audio** in the create response (`preview_audio.data`, base64, WAV/PCM/MP3, 16/24/48 kHz) [OK voice-design-user-guide.md].
- Doc mentions a "Voice Plaza" (`creative.cosyvoice.net.cn/voice-plaza`) for listening [OK tts-model.md]. Not fetched.

## 5. Voice cloning (Alibaba direct only)

Stored voice, created by a separate call, **not stateless** [OK voice-cloning-user-guide.md, voice-clone-design-http-api.md]:
1. `POST .../api/v1/services/audio/tts/customization` body `{"model":"voice-enrollment","input":{"action":"create_voice","target_model":"qwen-audio-3.1-tts-plus","prefix":"myvoice","audio":"<public URL or data:audio/wav;base64,...>","language_hints":["ru"],"max_prompt_audio_length":10.0,"enable_preprocess":false,"enable_volume_normalization":"false"}}`. Returns `output.voice_id`.
2. Poll `query_voice` until `status` = `OK` (while `DEPLOYING`); the example loops 30 x 1 s.
3. Use `voice_id` as `voice` with the **same** `model`. A cloned voice is bound to its `target_model`; for each model you want, create a separate voice.
- Other actions: `list_voice` (filter by `prefix`, paging), `query_voice`, `update_voice` (replace audio, keep id), `delete_voice`.
- `prefix`: digits and letters only, max 10 chars. Voice id format `{target_model}-{prefix}-{unique}`.
- Reference audio: WAV (16-bit), MP3, M4A; **10-20 s recommended, max 60 s**; <= 10 MB; >= 16 kHz; mono or stereo (first channel only); at least 5 s of continuous clear speech; no music/noise/other speakers; sensitive content (political, porn, violence) makes cloning fail. `max_prompt_audio_length` 3-30 s (default 10) caps what is used after preprocessing.
- **No transcript required.** No consent attestation field in the API. [OK; the docs say nothing on consent, [НЕ ПРОВЕРЕНО] whether terms require rights to the voice.]
- Reference languages: zh (with ~20 dialects), en, ja, ko, ru, fr, de, pt, th, id, vi, es, it, ms, fil, ar.
- Synthesis language is chosen by the text and `language_hints` (language of the *text*; recording language is set at creation). Dialects of cloned voices via `instruction`.
- Lifetime: "Created voices remain valid by default" [OK]; no TTL stated. Quota: **1,000 custom voices per account**, shared between cloning and design, all models. **Creating a voice is free**; synthesis billed at the target model's price [OK].
- Supported targets: 3.1-plus, 3.1-flash, 3.0-plus, 3.0-flash (TTS) and realtime variants.
- Not reachable via OpenRouter for Qwen-Audio (flag false).

Voice design [OK voice-design-user-guide.md, voice-design-api-references.md]:
- Same `customization` endpoint, `action: create_voice` with `voice_prompt` (max 500 chars, Chinese or English only), `preview_text` (max 200 chars, zh/en), `prefix`, `language_hints` (zh|en only, default zh, must match preview text), `parameters.sample_rate` (16000/24000/48000), `parameters.response_format` (pcm/wav/mp3). Response: `voice_id` (`{target_model}-vd-{prefix}-{id}`) and `preview_audio`.
- **3.0 plus/flash do not support voice design** ("qwen-audio-3.0-tts-plus and qwen-audio-3.0-tts-flash do not support Voice Design"). Supported: 3.1-plus, 3.1-flash, CosyVoice. Designed voices: Mandarin and English only, no dialects. No image-based design.
- NOTE the design API reference page shows only the Beijing endpoint. [НЕ ПРОВЕРЕНО] whether design works in Singapore (the guide's Python example uses `region="cn-beijing"`). Cloning reference shows both regions.

## 6. Pricing

| | Alibaba International/Singapore | Alibaba China (Beijing) USD | OpenRouter |
|---|---|---|---|
| 3.1-plus | $0.30 / 10k chars | $0.20 / 10k chars | n/a |
| 3.1-flash | $0.23 / M in-tokens, $1.87 / M out-tokens (1M-token free quota 90 days, Singapore only) | $0.212 / $1.696 | n/a |
| 3.0-plus | $0.20 / 10k chars | $0.19253 | $0.00002/char = $0.20/10k |
| 3.0-flash | $0.15 / 10k chars | $0.137521 | $0.000015/char = $0.15/10k |
| qwen3-tts-flash | $0.10 / 10k chars (Intl.) | $0.114682 | n/a |
| qwen3-tts-1.7b | n/a | n/a | $0.00002/char = $20 / 1M chars (equal to Together's list price) |

[OK model pages and model-pricing.md; CURL OR]. OR price equals Alibaba International price, so no visible markup in the per-character rate (OR may take a separate card/credit fee: НЕ ПРОВЕРЕНО).
- Character counting: **Chinese characters count 2, everything else (letters, digits, punctuation, space, kana, hangul) counts 1**; SSML tags not counted [OK model-pricing.md]. Cyrillic = 1 per char, so estimates from `len(text)` are right for Russian/Ukrainian.
- Minimum charge: none stated. Free tier: 3.1-flash 1M tokens (Singapore), 3.1-plus 10,000 characters free quota (International) [OK pricing page]; 3.0: none.
- Actual cost after a run: response `usage.characters` (cumulative; in streaming use the last event). 3.1-flash returns `input_tokens`, `output_tokens`, `total_tokens` (and `characters`); 3.1-plus returns characters (billed) plus token stats [OK http-api]. Because 3.1-flash is billed by **output tokens (audio length)**, framy can only estimate it; use `usage` to settle. OR: [НЕ ПРОВЕРЕНО] what usage field its speech response returns.
- Voice creation (clone/design): free.

## 7. OpenRouter-specific
- Voices OR exposes: see section 1. Formats: mp3, pcm only (Alibaba actually offers mp3/pcm/wav/opus and up to 48 kHz; OR narrows it).
- Reachable through OR: `voice`, `response_format`, `input`, probably `instructions`. [НЕ ПРОВЕРЕНО] `speed` (OR guide: unsupported providers ignore it or return 400).
- Not reachable via OR: cloning, voice design, language_hints, pitch/volume/seed, SSML, word timestamps, 3.1 models and the per-language Russian/Ukrainian voices, custom voices, sample rate choice.
- Together `qwen3-tts-1.7b`: `extra_params.instructions` (<= 500 chars), `extra_params.seed`, `extra_params.pronunciation_dict`, `language`, `sample_rate` 24000 default or 8000, formats wav/mp3/raw/mulaw at Together directly [OK docs.together.ai/docs/inference/text-to-speech/overview.md]; OR narrows to mp3/pcm. Whether OR forwards `extra_params` through `provider.options.together`: [НЕ ПРОВЕРЕНО].

## 8. qwen3-tts-1.7b: is it worth offering?

Facts [OK Together docs, HF model card]:
- Open weights Apache-2.0, 10 languages (zh, en, ja, ko, de, fr, ru, pt, es, it), released 2026-01-21 (HF `Qwen/Qwen3-TTS-12Hz-1.7B-{CustomVoice,Base,VoiceDesign}` and 0.6B variants).
- 9 preset voices, each voice has a native language but speaks all 10: `vivian` (bright young F, zh), `serena` (zh), `uncle_fu` (mellow M, zh), `dylan` (Beijing dialect M), `eric` (Sichuan dialect M), `ryan` (en M), `aiden` (en M), `ono_anna` (ja F), `sohee` (ko F) [OK Together; HF card gives descriptions for some].
- Style instructions in natural language (<= 500 chars at Together), seed, pronunciation dict at Together direct.
- Cloning: the **Base** checkpoint does 3-second clone from `ref_audio` + `ref_text` (transcript) [OK HF card]. Together's public docs describe only the 9 preset voices and no reference-audio field; OR nonetheless sets `supports_voice_cloning: true` with 1 clip, `voice` excluded [CURL]. So cloning on OR is plausible but **unverified**, and whether a transcript is needed through OR is unknown (OR guide: `input_references` text transcript optional). Mark as risk.
- Voice design (VoiceDesign checkpoint) is not offered on Together or OR.
- Ukrainian: not supported. No sample audio published for the hosted voices.
- Cost $0.20/10k chars, same as 3.0-plus, cheaper than most OR voices.

Assessment: it is the only Qwen route on OR with **Russian** and cloning-flagged. Worth offering as a cheap, open-weights Russian-capable option, but label cloning as "experimental" until a real call proves the `input_references` path. Weaknesses: no Ukrainian, no samples, only mp3/pcm via OR, English/Chinese/Japanese/Korean native voices only (Russian is spoken with a foreign-native voice).

## 9. Recommendation for framy
1. In the OR catalog, include `qwen/qwen-audio-3.0-tts-flash` and `-plus` only if you want cheap zh/en voices; otherwise skip: they are one generation behind, 2 voices each, no cloning, no ru/uk, `instructions` semantics unpublished by OR. Add `outdated`/"superseded by 3.1 (not on OR)" in the header comment.
2. If framy adds a direct Alibaba provider, target **3.1-flash** (token billing, 150+ voices, ru/uk/be voices, instructions, tags, cloning, design) and **3.1-plus** (char billing, quality, cloning, design). Needs config: workspace ID + region + region-specific key. Cloning is stored-voice (create call, poll to `OK`, then synthesize) so it fits the stored-voice pattern, free to create, 1,000 voice cap, bound to a model.
3. Samples: ship a static voice->WAV URL table generated from the voice list page; the API offers none.
4. `qwen3-tts-1.7b`: offer, cloning marked unverified.

## 10. Left out / unverified (for the catalog header comment)
- 3.1 launch date; any 3.0 end-of-service date (none published that I found).
- HTTP max input length; max instruction length for Qwen-Audio; max audio duration.
- Whether OR forwards `instructions`, `language_hints`, `seed`, `pitch`, `volume`, `speed` to Alibaba and `extra_params` to Together.
- Cloning via Together/OR: working, transcript requirement, clip length.
- Voice design availability in the Singapore region.
- Sample-audio redistribution license; stability of the doc-hosted WAV URLs.
- Multi-speaker dialogue: none found for Qwen-Audio-TTS.
- Not researched: CosyVoice (separate family at Alibaba, own voice lists; sample `cosyvoice-voice-list`), Qwen-Omni voices, Qwen-Audio-Realtime.
