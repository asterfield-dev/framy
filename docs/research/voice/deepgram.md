# Deepgram TTS research (read 2026-12-02)

| Model id (maker / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `flux-{voice}-{lang}` on `/v2/speak` / `deepgram/flux-tts` (OR endpoint `deepgram/flux-tts-20260812`) | **Current**, Deepgram's recommended model for all new builds | $0.045 per 1k chars (= $45/1M) at both Deepgram and OR | Maker: 230 voices, 42 languages (36 English). OR: 36, English only on 2 December; 149 in 10 languages on 4 December 2026 | No | Aura-2 only; none published for Flux (see section 4) |
| `aura-2-{voice}-{lang}` on `/v1/speak` / `deepgram/aura-2` (OR endpoint `deepgram/aura-2-20260716`) | **Previous generation, not deprecated.** Parallel line for non-English and for speed/pronunciation; no shutdown date, no successor named | $0.030 per 1k chars (= $30/1M) at both | 90 at maker and OR (identical lists), 7 languages | No | Yes, 88 of 90 as `static.deepgram.com/examples/*.wav` on a docs page, not in the API |
| `aura-*-en` (Aura 1) | Oldest generation, English only, `/v1/speak`; not on OpenRouter | $0.015 per 1k chars | n/a | No | n/a |

## 1. Aura-2: outdated or parallel?

- Deepgram calls Aura-2 "our previous-generation model" and Flux TTS "our latest-generation ... Recommended for all new builds" [OK https://developers.deepgram.com/docs/tts-models-languages-overview.md].
- The migration page says `/v1/speak` "stays available and unchanged, and all Deepgram Aura model strings continue to work on it — there's no aliasing, redirect, or deprecation" [OK https://developers.deepgram.com/docs/flux-tts/migrating.md]. No shutdown date found anywhere in docs or llms.txt.
- Practical verdict: superseded in quality terms, not retired. Not interchangeable: Aura voices only work on `/v1/speak`, Flux voices only on `/v2/speak` (same migrating page).
- Aura-2 still has things Flux lacks on OpenRouter: 7 languages (en, es, de, fr, nl, it, ja). On 2 December Flux on OR was English-only, so Aura-2 was the only Deepgram route there for non-English. As of 4 December 2026 OR's Flux lists 149 voices in 10 languages (en 36, es 19, pt 18, hi 14, nl 13, de 13, fr 12, it 11, ru 9, ja 4) [CURL /audio/speech/models], which covers every Aura-2 language and adds hi, pt, ru; OR's guide says "10: Dutch, English, French, German, Hindi, Italian, Japanese, Portuguese, Russian, Spanish". At Deepgram, Flux covers 41 other languages (see below).
- Flux was added on OR with `created` 1786574888 (2026-08-12 UTC) [CURL openrouter.ai/api/v1/models/deepgram/flux-tts/endpoints]. Aura-2 on OR: 1784237167 (2026-07-16). The Deepgram changelog entry for 2026-08-12 mentions Flux TTS self-hosted Early Access [OK https://developers.deepgram.com/changelog/2026/8/12.md]; a web search result says the Voice Agent API treated it as GA by then [НЕ ПРОВЕРЕНО, search snippet only].
- Russian and Ukrainian (relevant for framy): **no Aura-2 voices; Flux has them** at Deepgram only (ru: 9 voices, uk: 2 voices, both documented; uk is Early Access without text normalization). Russian is reachable via OpenRouter since the 4 December 2026 recheck (9 `flux-*-ru` voices); Ukrainian is not (no `-uk` voice among the 149). On 2 December OpenRouter listed only the 36 `-en` voices.

## 2. Surprises

1. (2 December; superseded on 4 December 2026, see the row above: 149 voices, 10 languages.) OR exposed 36 of Deepgram's 230 Flux voices. OR's own guide said Flux is "English" only, language "Not applicable" [OK OR TTS guide]. Deepgram docs list 41 more languages (ru, uk, de, fr, es, ja, zh, ko, hi and others) [OK https://developers.deepgram.com/docs/flux-tts/voices.md]. The OR voice enum has only `flux-*-en`; this is a catalog restriction on OR's side [CURL the speech models list].
2. OR's `/endpoints` entries show `supports_voice_cloning:false`, `supports_multiple_audio_references:false`, `supports_image_reference:false`, `supports_diarization:false` for both [CURL].
3. Price at OR equals Deepgram list price, no markup visible.
4. Flux has a promotion: "$1 in credits for every $1 spent, up to $500, through Dec. 31, 2026" [OK https://deepgram.com/pricing]. Applies to Deepgram direct, not OR [НЕ ПРОВЕРЕНО for OR].

## 3. Voice cloning / design

- **Deepgram offers none** in the docs. Searched llms.txt for "clon", grepped all fetched TTS pages: no hits except "clone a template app". Pricing page lists only "Custom: Contact sales" for TTS [OK https://deepgram.com/pricing]; what "Custom" means (custom voice?) is [НЕ ПРОВЕРЕНО].
- A trade-press article (AudioXpress, Aug 2026) says voice cloning is on Deepgram's roadmap [НЕ ПРОВЕРЕНО, via web search snippet only].
- No voice design from text or image. No stored voices API.
- OR: no cloning, no reference audio fields for either model (flags above are false).
- Conclusion: for the owner's "cloning ships at once" decision, Deepgram cannot be a cloning provider; it is a stock-voice provider only.

## 4. Voices and samples

### Flux TTS (Deepgram docs, https://developers.deepgram.com/docs/flux-tts/voices.md [OK])
- ID format `flux-{name}-{lang}`. Language comes from the suffix in the model string.
- Default voice: none (`model` is required on every request). OR: the voice list is the OR enum; default not stated [CURL].
- Voice list API: **none found** in Deepgram docs for TTS voices (no GET voices endpoint documented in llms.txt). OR has `GET /audio/speech/models` which lists voice IDs [CURL].
- English (36), with accent, gender, age, character published. OR enum matches these exactly:
  - American F: alexis, bree, brittany, brooke, elise, haley, hannah, heather, kelsey, meghan, paige, sienna
  - American M: bruce, cliff, cole, donovan, drew, marcus, miles, wade, wes
  - British M: colin, conor, jack, kit, rufus, sean, tanner; British F: gemma
  - Irish F: maeve; Australian F: sharon; Singaporean M: kai; Filipino M: marcelo
  - Indian F: meena, priya; Indian M: naveen
  - Featured (strongest all-rounders, 13): hannah, kit, alexis, cliff, sienna, cole, brooke, colin, gemma, haley, heather, miles, sean.
  - Characteristics column (e.g. hannah "Clear, confident, thoughtful, pleasant, nice", cliff "Deep, confident, calm, raspy, clear") is on the docs page; I did not copy all 36 rows. Fetch the page and parse the tables.
- Other languages, Deepgram only (names with gender, only gender published): Dutch 9 + Flemish 4, French 12, German 11 + Swiss 2, Hindi 14, Italian 11, Japanese 4, Portuguese Brazil 12 + Portugal 6, Russian 9 (andrei, kirill, maxim, mikhail, nikolai, vladimir M; natalia, olga, polina F), Spanish 19, Ukrainian 2 (denys M, solomiya F). Early Access (no text normalization): bn, bg, ca, zh (Mandarin 9, Taiwanese 4, Cantonese 1), hr, cs, da, et, fi, el, gu, hu, id, kn, ko, lv, lt, ms, mr, no, pl, ro, sk, sl, sv, tl, ta, te, tr, uk, ur, vi. Changelog says 41 languages and 230 voices as of late October 2026 [OK developers.deepgram.com/changelog.md].
- These 41 languages are not on the Australia endpoint [OK voices.md].
- Text normalization (numbers, dates, abbreviations) only for en, de, nl, fr, hi, it, ja, pt, ru, es [OK models-languages-overview.md]. For uk: write numbers as words.
- **Samples for Flux: no URLs published.** The docs point to the playground https://talk.deepgram.com [OK voices.md]; the voices HTML page has no audio URLs [CURL]. The CLI cannot fetch Flux previews without generating (paid). Not found in API either.

### Aura-2 (90 voices, https://developers.deepgram.com/docs/tts-models.md [OK])
- The 90 IDs in the docs equal OR's 90 (set difference empty [CURL]).
- Counts by language (docs): en 40, es 17, de 7, nl 9, fr 2, it 10, ja 5. Each has gender (expressed), age, locale (en-us, en-gb, en-au, en-ph, es-mx/es/co/ar/419, de-de, fr-fr, nl-nl, it-it, ja-jp), characteristics, use cases on the page.
- Default voice: none on the API (`model` required); OR enum lists `aura-2-thalia-en` first, and docs put thalia first among featured voices; treat as a suggestion only [НЕ ПРОВЕРЕНО as a default].
- **Samples: yes, as direct WAV URLs** embedded in the docs HTML (the "Sample" column is empty in the Markdown version). 88 URLs under `https://static.deepgram.com/examples/`:
  - English: `Aura-2-{name}.wav` (e.g. `Aura-2-thalia.wav`, 200 OK, `audio/x-wav`, ~1 MB) for amalthea, andromeda, apollo, arcas, aries, asteria, athena, atlas, aurora, callista, cora, cordelia, delia, draco, electra, harmonia, helena, hera, hermes, hyperion, iris, janus, juno, jupiter, luna, mars, minerva, neptune, odysseus, ophelia, orion, orpheus, pandora, phoebe, pluto, saturn, selene, thalia, theia, vesta, zeus.
  - Spanish: `Alvaro.wav, Aquila.wav, Carina.wav, Celeste.wav, Diana.wav, Estrella.wav, Javier.wav, Nestor.wav, Selena.wav, Sirio.wav, Spanish_speaker_671_Gloria.wav, ..._695_Luciano, ..._724_Antonia, ..._725_Agustina, ..._737_Silvia, ..._743_Valerio, ..._750_Olivia`.
  - Dutch `Dutch_speaker_{686_Cornelia,699_Leda,706_Sander,708_Roman,731_Rhea,761_Beatrix,769_Daphne,778_Lars,779_Hestia}.wav`; French `French_speaker_{689_Agathe,754_Hector}.wav`; German `German_speaker_{705_Viktoria,723_Julius,742_Elara,751_Fabian,758_Lara,772_Aurelia,773_Kara}.wav`; Italian `Italian_speaker_{709_Flavio,718_Demetra,721_Livia,736_Elio,745_Maia,763_Cinzia,767_Dionisio,770_Cesare,771_Melia}.wav`; Japanese `Japanese_speaker_{693_Ama,727_Fujin,734_Ebisu}.wav`.
  - Not found for: Japanese izanami and uzume. (Fujin URL I guessed as `..._734_Fujin` returned 404; the real Ebisu/Fujin URLs are the ones above, I verified only thalia and zeus with HEAD, the rest are as scraped.)
  - The scraped list had 100 URLs: 88 static.deepgram.com plus 12 older Cloudinary Aura-1 samples; the Aura-2 names above give the file names.
  - They are docs-page assets, not an API field; stable-URL guarantee is [НЕ ПРОВЕРЕНО]. Flux and Aura-2 samples cannot be fetched through OR.

## 5. Request fields

### Flux TTS at Deepgram (`POST https://api.deepgram.com/v2/speak?model=...`, JSON body `{"text": "..."}`) [OK https://developers.deepgram.com/docs/flux-tts/batch.md]
- `model` (required, voice). Auth `Authorization: Token <key>`.
- `encoding`: mp3 (default), opus, flac, aac, linear16, mulaw, alaw.
- `bit_rate`: mp3 8000-48000 (docs table in media-output-settings says 32000 or 48000, default 48000; the batch page lists 8000/16000/24000/32000/40000/48000 — **sources disagree**).
- `container`: wav (linear16/mulaw/alaw default), none, ogg for opus.
- `sample_rate`: linear16 8000/16000/24000/32000/44100/48000 (media-output page omits 44100 for linear16; batch page includes it, **sources disagree**); mulaw/alaw 8000/16000; flac 8000/16000/22050/32000/48000; mp3 fixed 22050; opus fixed 48000; aac fixed 22050 [OK tts-media-output-settings.md].
- `speed` 0.5-1.5 in 0.05 steps, default 1.0. Can return `SPEED_NOT_SUPPORTED` for unsupported model/language combos. Controls docs say Flux controls are available in English only.
- `expressivity`: integer -2 to 2, default 0, **beta**; "only value validated for production" is 0 [OK tts-expressivity.md]. Flux only.
- `normalize_volume` default true (on since 2026-11-08).
- Inline markup: pause `\{pause:1s\}` (batch only, 500-3000 ms in 100 ms steps, max 8, speed capped at 1.15 when present); IPA pronunciation `\{"word":"x","pronounce":"ipa"\}` (Early Access, max 500 per request, cannot combine with speed != 1.0 or pause) [OK tts-voice-controls.md]. SSML/competitor tags are stripped with a warning. No emotion/style tags, no free-text delivery instructions field.
- `callback`, `callback_method`, `priority=Low`, `tag`, `mip_opt_out`.
- Multi-speaker dialogue: none (one voice per request).
- Streaming: WebSocket `/v2/speak` (raw linear16/mulaw/alaw only), turn-based, 1 h session, 60 s idle timeout. REST body also streams chunked. Latency class: designed for real time; no number read from official docs [НЕ ПРОВЕРЕНО].
- Max input characters for Flux: **not found**. Aura-2 and Aura-1: 2000 chars per request (413 otherwise) [OK https://developers.deepgram.com/docs/text-to-speech.md].
- Pricing: per 1k input characters; billed characters are the cleaned text after markup stripping (`billable_character_count`). Real cost after a run: REST returns `dg-char-count` and related response headers; WebSocket `SpeechMetadata` reports billing per turn [OK client-messages.md, text-to-speech.md]. Concurrency limits apply per plan; no minimum charge found.

### Aura-2 at Deepgram (`/v1/speak`)
- Same query style, `model=aura-2-thalia-en`. Default REST output linear16 wav 24000 [OK tts-media-output-settings.md]; mp3 etc. via `encoding`.
- `speed` 0.7-1.5 (Spanish recommended 0.9-1.5); pronunciation IPA GA, English and Spanish; no pause, no expressivity, no volume normalization [OK tts-voice-controls.md].
- Spanish voices aquila, carina, diana, javier, selena can codeswitch en/es.
- Max 2000 chars; same price headers.

### Through OpenRouter
- Fields reachable: `voice` (enum), `response_format` (`mp3` or `pcm` only), `speed` (flux 0.5-1.5; aura-2 0.7-1.5) [CURL the speech models list]. `supported_parameters: []` in `/models` and `/endpoints`.
- Not reachable via documented fields: `expressivity`, `normalize_volume`, other encodings, `bit_rate`, non-English Flux voices. The pause and IPA markup are inline in the text, so they might pass through [НЕ ПРОВЕРЕНО, no paid call].
- `provider.options.deepgram`: schema exists as an empty object (`additionalProperties: {}`) [OK OR create-speech reference] but the OR guide documents no Deepgram keys. Whether any is forwarded is [НЕ ПРОВЕРЕНО].
- OR `instructions` is ignored for these models (guide: only OpenAI, Gemini, Fish Audio) [OK OR TTS guide].
- OR pcm sample rate / mp3 bit rate: not documented for Deepgram on OR [НЕ ПРОВЕРЕНО].
- Max input on OR: not stated; assume Aura-2 2000 chars (Deepgram limit) [НЕ ПРОВЕРЕНО].
- Cost after a run: OR bills pricing.prompt per character ($0.000045 / $0.00003) [CURL]; usage response fields not checked.

## 6. Pricing summary (https://deepgram.com/pricing [OK])

| Product | Pay as you go | Growth | OR |
|---|---|---|---|
| Flux TTS | $0.0450 / 1k chars | $0.0405 | $0.000045 per char |
| Aura-2 | $0.030 / 1k chars | $0.027 | $0.00003 per char |
| Aura-1 | $0.015 / 1k chars | $0.0135 | not on OR |

No free tier on the TTS rows of the pricing page; Deepgram generally gives signup credits [НЕ ПРОВЕРЕНО]. Voice Agent API bundles TTS per minute (not relevant).

## 7. Other

- Voice Agent API accepts Flux and Aura-2 as TTS [OK llms.txt]; not useful for framy.
- Aura-2 also self-hostable; Flux self-hosted in Early Access (2026-08-12 changelog).
- x402 / AWS Marketplace pay-per-request exists for Flux TTS and Aura-2 with no API key [OK https://developers.deepgram.com/docs/aws-marketplace-x402.md, title only].
- Deepgram has no direct "voices" listing endpoint for TTS in the docs index, so a CLI would have to ship a static voice table (scraped from the two docs pages).

## 8. Not verified

- Flux max input length, latency numbers, mp3 bit-rate/sample-rate conflicts between pages.
- Whether OR forwards `expressivity`, `provider.options.deepgram`, inline pause/IPA.
- Aura-2 sample URLs beyond two HEAD checks; Flux sample audio (playground only).
- Any signup credit; "Custom" TTS plan contents (possible custom voices via sales).
