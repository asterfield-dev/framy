# Open-weight small TTS on OpenRouter (Kokoro, Orpheus, CSM): research for framy

Owner decision of 4 December 2026: framy supports every model OpenRouter carries, so Orpheus 3B 0.1 and Sesame CSM 1B are no longer hidden; the "hide" recommendations below are the 2 December research view, and Orpheus is marked outdated. On 4 December 2026 all three still have live endpoints at DeepInfra (and Together for Orpheus) [CURL].

Read 2026-12-02. Tags: [OK] page read today, [CURL] public endpoint queried today, [НЕ ПРОВЕРЕНО] inference or third-party only.

| Model id (maker / OpenRouter) | Verdict | Price (OpenRouter headline = cheapest host) | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| hexgrad/Kokoro-82M / `hexgrad/kokoro-82m` | Current open weights (v1.0, Jan 2025). Sibling v1.1-zh (Feb 2025) is not a successor. No maker API. | $0.99/1M chars (DeepInfra); Together $4 | 54 | No | Yes, but only on HF (SAMPLES.md, wav files); one voice (af_heart) |
| canopylabs/orpheus-3b-0.1-ft / `canopylabs/orpheus-3b-0.1-ft` | Outdated: successor Orpheus v1 exists (proprietary, not on OpenRouter, date unknown). Open 0.1-ft frozen since May 2025. | $7/1M chars (DeepInfra); Together $15 | 8 on Together, 7 on DeepInfra (no `zoe`) | No via OpenRouter | No |
| sesame/csm-1b / `sesame/csm-1b` | Current open weights, but a base model with no named voices; no successor found. | $7/1M chars (DeepInfra, only host) | 7 listed on OpenRouter (incl. `none`) | No via OpenRouter (DeepInfra's own API accepts a reference clip) | No |

Recommendation summary:
- Kokoro: offer as the cheapest option.
- Orpheus: hide (or at most advanced, English only).
- CSM: hide.

## 0. Facts common to all three

- All three are served only through the OpenRouter `/audio/speech` endpoint's hosts Together and DeepInfra. Endpoint flags from [CURL] `https://openrouter.ai/api/v1/models/{id}/endpoints`: `supports_voice_cloning=false`, `supports_multiple_audio_references=false`, `supports_image_reference=false`, `supports_diarization=false` on every endpoint of every model.
- OpenRouter `supported_parameters` (model level, [CURL] `/api/v1/audio/speech/models`): `voice` (enum), `response_format` (`mp3`, `pcm`), `speed` (range 0.25 to 4). Per-endpoint it differs: **Together endpoints expose only `voice` and `response_format` (no `speed`)**; DeepInfra endpoints expose `speed` too. So speed works only if the request is routed to DeepInfra.
- Default `response_format` is `pcm` [OK OR TTS guide]. No sample rate or bitrate is documented on OpenRouter for these models. Kokoro/Orpheus native rate is 24 kHz [OK Orpheus README: `setframerate(24000)`]; OpenRouter pass-through rate [НЕ ПРОВЕРЕНО].
- Language is not a parameter for any of them (OpenRouter guide table, OR TTS guide [OK]): Kokoro picks the language by the voice's first letter, Orpheus/CSM English only.
- Context limit per [CURL] `/models?output_modalities=speech`: `context_length 4096`, `max_completion_tokens 3686`. A per-model max in characters is not published for these three [НЕ ПРОВЕРЕНО]. OpenRouter `instructions` / `input_references` fields exist in the API but none of these models use them.
- Pricing: OpenRouter has no markup, price equals the host price [OK https://openrouter.ai/hexgrad/kokoro-82m]. Pricing is per input character; failed generations are not billed. The model-level `pricing.prompt` in the catalog is the cheapest endpoint ($0.00000099, $0.000007, $0.000007 per char). A request routed to Together costs 4x (Kokoro) or about 2.1x (Orpheus) more. Unless framy pins `provider.only: ["deepinfra/us"]` (or sorts by price), a request can land on the pricier host [НЕ ПРОВЕРЕНО which default OpenRouter picks; it normally load-balances by price].
- Real cost after a run: characters x rate; no usage field was verified for the speech endpoint for these models [НЕ ПРОВЕРЕНО].
- `provider.options` keys: slugs `deepinfra` and `together` accept free-form objects (`additionalProperties: {}`) in the schema [OK OR create-speech reference]. What each host forwards is not documented for these models [НЕ ПРОВЕРЕНО]. DeepInfra's native API has `service_tier` (priority/flex), `sample_rate`, `temperature`, etc. (see below), so candidate keys exist but are unverified.
- Per-voice preview audio: none through OpenRouter's voice list (plain string enums, no URL). Only Kokoro has maker-published audio.

## 1. Kokoro 82M (`hexgrad/kokoro-82m`)

**Maker and dates.** hexgrad (an individual developer, not a company). HF repo created 2024-12-26 [CURL HF API]; model card: v1.0 published 2025-01-27, v0.19 on 2024-12-25 [OK https://huggingface.co/hexgrad/Kokoro-82M]. OpenRouter lists it with created timestamp 1776983167 (about 2026-04-23) [CURL], i.e. added to the catalog then.

**Newer versions.** Only `hexgrad/Kokoro-82M-v1.1-zh` (2025-02-27, Chinese, added 100 Chinese speakers, "not a strict upgrade since it drops many voices", Apache-2.0) [OK HF README]. No v1.x English successor on HF [CURL `api/models?author=hexgrad`]. Neither OpenRouter nor Together/DeepInfra lists v1.1-zh [CURL catalog; Together docs list "Kokoro" only]. Verdict: current, but the project looks dormant (last HF commit 2025-04-10).

**Languages.** 8 per card: American and British English, Spanish, French, Hindi, Italian, Japanese, Brazilian Portuguese, Mandarin (the 54 voices cover 9 variants) [OK card + VOICES.md]. **Russian and Ukrainian are not supported** (VOICES.md lists none). Language comes from the voice id prefix: a US, b UK, e Spanish, f French, h Hindi, i Italian, j Japanese, p Portuguese, z Chinese.

**Voices (54, identical list on both hosts [CURL]).** Second letter = gender (f/m). Quality grade from VOICES.md (A best, D worst) in brackets where published:
- American English F (11): af_alloy B, af_aoede B, af_bella A, af_heart (overall A), af_jessica C, af_kore B, af_nicole B, af_nova B, af_river C, af_sarah B, af_sky B
- American English M (9): am_adam D, am_echo C, am_eric C, am_fenrir B, am_liam C, am_michael B, am_onyx C, am_puck B, am_santa C
- British English F (4): bf_alice C, bf_emma B, bf_isabella B, bf_lily C; M (4): bm_daniel C, bm_fable B, bm_george B, bm_lewis C
- Spanish: ef_dora, em_alex, em_santa (no grades)
- French: ff_siwis B (one voice)
- Hindi: hf_alpha B, hf_beta B, hm_omega B, hm_psi B
- Italian: if_sara B, im_nicola B
- Japanese: jf_alpha B, jf_gongitsune B, jf_nezumi B, jf_tebukuro B, jm_kumo B
- Portuguese (Brazil): pf_dora, pm_alex, pm_santa (no grades)
- Mandarin: zf_xiaobei, zf_xiaoni, zf_xiaoxiao, zf_xiaoyi (C), zm_yunjian, zm_yunxi, zm_yunxia, zm_yunyang (C)
Source: [OK https://huggingface.co/hexgrad/Kokoro-82M/raw/main/VOICES.md]; ids [CURL OpenRouter]. Practical takeaway: only English voices and a few Japanese/Hindi/Italian are good; the grade is thin training data per voice. Gender and language are derivable from the id, no human description is published. Default voice: none on OpenRouter ([НЕ ПРОВЕРЕНО]); DeepInfra's example uses `af_heart`/`af_bella`. Voice-list API: the OpenRouter `/audio/speech/models/{id}` is the list; Together has `GET /v1/voices?model=` [OK Together docs].

**Samples.** Published by the maker on HF: `https://huggingface.co/hexgrad/Kokoro-82M/resolve/main/samples/af_heart_0.wav` (…_1 to _5) and `HEARME.wav`, listed in SAMPLES.md [OK, file list from HF API]. Only af_heart and a promo clip; no per-voice samples for the other 53. Voice style tensors exist at `voices/<id>.pt`, not audio. So framy would have to generate its own previews (cost about 0.0001 USD per short sample at $0.99/1M chars) [НЕ ПРОВЕРЕНО as a plan].

**Prosody and tags.** DeepInfra native API: `speed` 0.25-4 (default unset), `stream`, `sample_rate`, `return timestamps`, target/absolute token limits, `service_tier` priority/flex, `fail_fast` [OK https://deepinfra.com/hexgrad/Kokoro-82M]. No pitch, no instructions, no emotion tags, no multi-speaker. Voice mixing: Together supports blending with `+` and weights, "Kokoro only" [OK https://docs.together.ai/docs/text-to-speech]; DeepInfra lets you "select multiple voices to combine and mix". Whether OpenRouter forwards a `af_heart+af_bella` voice string is [НЕ ПРОВЕРЕНО] (the OpenRouter voice param is an enum, so likely rejected).

**Output.** DeepInfra native: mp3, opus, flac, wav (default), pcm. Together: wav (default), mp3, raw PCM, mulaw; streaming only raw/mulaw [OK]. OpenRouter exposes only mp3 and pcm.

**Cloning.** None (fixed voice tensors, no reference-audio input). **License.** Apache-2.0 weights [OK card]. Training data: permissive/public-domain/synthetic from closed TTS models; two CC BY sources (Koniwa tnc, SIWIS) named on the card.

**Quality vs commercial.** Maker claims "comparable quality to larger models" [OK card]; EVAL.md has only Feb 2025 arena screenshots, no numbers [OK]. My judgement [НЕ ПРОВЕРЕНО by listening]: clear, clean, flat narration in English; no emotion control; non-English voices are noticeably weaker. It cannot match ElevenLabs/Gemini/Grok on expressiveness. Its value is price: $0.99/1M chars is a fraction of the other OpenRouter models (Qwen3 TTS $20, Voxtral $13-16, Qwen audio 3.0 flash $15, per [CURL catalog]).

**Host pricing.** DeepInfra $0.99, Together $4 per 1M chars [OK openrouter model page, DeepInfra page, Together docs]. OpenRouter equals the host.

**Recommendation: offer as the cheapest option**, English and a few other languages, labelled as basic/no emotion, with `provider.only: deepinfra/us` to keep the price (and enable `speed`). Hide non-English voices that are grade C or ungraded unless the owner wants breadth. State clearly in the UI that it does not do Russian or Ukrainian.

## 2. Orpheus 3B (`canopylabs/orpheus-3b-0.1-ft`)

**Maker and dates.** Canopy Labs. HF repo created 2025-03-17; card says release 2025-03-18 [OK https://huggingface.co/canopylabs/orpheus-3b-0.1-ft]. Last HF update 2025-05-06 [CURL]. Base: Llama-3.2-3B-Instruct, fine-tuned from `orpheus-3b-0.1-pretrained` (100k+ hours English). License on HF: Apache-2.0 (card shows no Llama notes; a Llama community licence on the base may still apply [НЕ ПРОВЕРЕНО]). Weights gated on HF (contact-info form).

**Newer versions.**
- Multilingual research preview (April 2025): `canopylabs/3b-{de,es_it,fr,ko,zh,hi}-{pretrain,ft}-research_release` [CURL HF API], no Russian/Ukrainian in that set; the README says "7 pairs" but HF shows 6 repo pairs [OK README, CURL]. These are research releases; neither OpenRouter nor Together/DeepInfra carry them [CURL catalog].
- **Orpheus v1**: Baseten calls it "the successor to Orpheus TTS", 11 languages including **Russian** (English, French, German, Hindi, Italian, Japanese, Korean, Mandarin, Portuguese, Russian, Spanish), 6 voices, bracketed directions (cheerful, whisper, dramatic), 200 chars recommended per request, up to 30 s audio, **license proprietary**, no release date on the page [OK https://www.baseten.co/library/orpheus-v1/]. Groq also hosts `orpheus-v1-english` (search snippet only, the Groq page I fetched had no details) [НЕ ПРОВЕРЕНО]. Not on OpenRouter, Together or DeepInfra (catalog has only `orpheus-3b-0.1-ft`) [CURL]. So the OpenRouter model is outdated by the maker's own successor, though no deprecation notice or shutdown date was found.

**Languages.** English only for the OpenRouter model [OK OR TTS guide].

**Voices.** README lists, "in order of conversational realism (subjective)": tara, leah, jess, leo, dan, mia, zac, zoe [OK https://raw.githubusercontent.com/canopyai/Orpheus-TTS/main/README.md]. OpenRouter: Together has all 8, **DeepInfra has 7 (no `zoe`)** [CURL]; the model-level list shows 8, so a `zoe` request must route to Together (at $15). Genders and descriptions are not published (tara/leah/jess/mia/zoe are female names and leo/dan/zac male; inference [НЕ ПРОВЕРЕНО]). Default voice: `tara` [OK DeepInfra page and README]. Maker engine code also lists `julia` and omits tara/dan in its allow-list, which is inconsistent with the README [CURL engine_class.py], ignore.

**Emotion tags.** `<laugh>`, `<chuckle>`, `<sigh>`, `<cough>`, `<sniffle>`, `<groan>`, `<yawn>`, `<gasp>` inserted inline in the text [OK README]. Whether Together/DeepInfra pass them through unchanged is [НЕ ПРOВЕРЕНО]; the DeepInfra page does not mention them. No instructions field, no multi-speaker (a `name: text` prompt format only).

**Native parameters (DeepInfra page [OK]).** temperature default 0.4 (0-2), top_p 0.9, max_tokens default 2000 (up to 4096), repetition_penalty default 1.1, voice default tara, formats mp3/opus/flac/wav(default)/pcm, stream, service_tier, fail_fast. Maker says repetition_penalty >= 1.1 is needed and higher temperature/penalty makes speech faster [OK README]. Via OpenRouter only voice, response_format (and speed on DeepInfra) are typed [CURL].

**Cloning.** Pretrained model supports few-shot prompting with text-speech pairs; README advertises "zero-shot voice cloning" but the `-ft` model is not trained for it [OK README]. Not available through OpenRouter or the hosts' speech APIs (flag false) [CURL].

**Samples.** None on the HF card; README links a blog post and a demo video, no per-voice audio [OK]. No API URLs.

**Quality.** Maker claims "superior to SOTA closed source models" [OK README, marketing, not verified]. Third-party indices exist (Vapi Humanness Index page found by search; not read) [НЕ ПРОВЕРЕНО]. Latency: ~200 ms streaming claimed [OK card]. My expectation: more natural and expressive than Kokoro in English, occasional hallucinated words or looping on long text [НЕ ПРОВЕРЕНО by listening].

**Host pricing.** DeepInfra $7, Together $15 per 1M chars [CURL endpoints, OK DeepInfra page, OK Together docs]. OpenRouter equals the host; headline $7 is DeepInfra.

**Recommendation: hide.** English only, outdated by Canopy's own v1 (which is not offered where framy can reach it), 7x Kokoro's price, hosts disagree on voices and params, and at $7/1M it competes with Qwen3 TTS ($20, 10 languages incl. Russian, cloning?) and other models that are better. If the owner wants one "expressive English at low price" slot it could stay as secondary, with tag support warning; I would not.

## 3. Sesame CSM 1B (`sesame/csm-1b`)

**Maker and dates.** Sesame (AI Labs). HF repo created 2025-03-06 (private until) and open release announced 2025-03-13; HF Transformers support 2025-05-20 [OK https://huggingface.co/sesame/csm-1b, CURL HF API; HF `lastModified` 2025-12-01]. License Apache-2.0. Gated on HF.

**Newer versions.** None found: HF `author=sesame` has only csm-1b [CURL]; a search found no CSM-2 or successor [WebSearch, negative]. Sesame said in 2025 it planned more languages (over 20) [per search snippet, НЕ ПРОВЕРЕНО]. Sesame's product voices (Maya, Miles) use a fine-tuned closed variant [OK card]. Current as the open release; stale.

**Nature of the model.** A base conversational model: "has not been fine-tuned on any specific voice", generates audio from text plus conversation context (speaker ids `[0]` in text, previous audio turns as context), no text output [OK HF card]. Without context it gives inconsistent voices. This is why OpenRouter's voice list is odd: `conversational_a`, `conversational_b`, `read_speech_a`..`read_speech_d`, `none` [CURL]. These are presumably prompt-context presets built by the host (an inference, [НЕ ПРОВЕРЕНО]); DeepInfra's own page shows voice default `none` and no named voices [OK https://deepinfra.com/sesame/csm-1b].

**Languages.** English; the card says "some capacity for non-English" but quality is poor [OK card]. OpenRouter: English only.

**Native parameters (DeepInfra [OK]).** voice (default none, mixable), temperature default 0.9, **speaker audio upload + speaker transcript (this is context-based voice cloning)**, max audio length ms default 10000 (10 s per request unless raised), formats mp3/opus/flac/wav/pcm, stream, service_tier, fail_fast. **Through OpenRouter these cloning fields are not reachable** (flag `supports_voice_cloning=false`, no `input_references` support listed). Note the 10-second default cap: long text may be cut off if OpenRouter does not raise `max_audio_length_ms` [НЕ ПРОВЕРЕНО how OpenRouter sets it]. Hosts: DeepInfra only.

**Emotion/tags/multi-speaker.** No tags; the card's speaker ids give multi-speaker conversation in the native API, not exposed through OpenRouter.

**Samples.** None in the card; blog post and a demo (sesame.com/voicedemo, a closed fine-tune) and an HF Space exist [OK]. No per-voice audio for the OpenRouter voice names.

**Quality.** Strong conversational prosody when given context (blog claims near human on isolated speech); as a context-less TTS it is unpredictable [НЕ ПРОВЕРЕНО by listening]. Ethics note: research use; no impersonation without consent [OK card].

**Host pricing.** DeepInfra $7 per 1M chars [CURL, OK DeepInfra page]; OpenRouter same.

**Recommendation: hide.** Base model without proper voices, English only, short default audio cap, 7x Kokoro's price, and the cloning that makes it interesting is not reachable via OpenRouter. If cloning from a stored clip is wanted, use models with real support flags (check `supports_voice_cloning` in endpoints) instead.

## 4. What I could not verify

- Any actual audio (nothing listened to); quality statements are maker claims or my expectation.
- OpenRouter's pass-through rate/bitrate, character limit, `provider.options` keys for `deepinfra` / `together`, and whether Orpheus tags or Kokoro voice mixing survive OpenRouter.
- Which host OpenRouter picks by default (affects cost and whether `speed` and `zoe` work).
- Orpheus v1 release date, price and whether any OpenRouter host will add it; Groq's orpheus-v1 details.
- Together's own per-model pages (docs page gave prices only, no max input or speed).
- Kokoro Spanish/Portuguese voice grades (not published).

Source: OpenRouter endpoint JSON per model, queried 2026-12-02 (not copied).
