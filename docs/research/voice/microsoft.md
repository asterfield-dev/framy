# Microsoft MAI-Voice: research for framy TTS (read 2026-12-02)

Legend: [OK] official page read today (URL given); [CURL] public key-free endpoint queried today; [НЕ ПРОВЕРЕНО] inference or third-party only.

| Model id (Azure / OpenRouter) | Verdict | Price | Voices | Cloning | Samples |
|---|---|---|---|---|---|
| `MAI-Voice-2.1` / `microsoft/mai-voice-2.1` | current (Azure lifecycle "Preview", released 2026-10-01) | $22 / 1M chars, same at Azure and OR | 97 prebuilt (28 locales, 23 languages) | Azure: yes, gated, stored voice (Personal Voice). OR: no | No per-voice audio URL; only web player in Foundry/Speech Studio playground |
| `MAI-Voice-2.1-Flash` / `microsoft/mai-voice-2.1-flash` | current (Preview, 2026-10-01) | $15 / 1M chars, same at both | same 97 | same as above | same |
| `MAI-Voice-2` / `microsoft/mai-voice-2` | outdated: superseded by 2.1 (2026-10-01). OR sets `expiration_date` 2026-12-31. No Microsoft retirement notice found | $22 / 1M chars (OR); Azure catalog says "not available" | OR exposes 4 (Azure language-support page lists ~47) | Azure: yes, 10-120 s clip. OR: no | no |
| `MAI-Voice-2-Flash` / `microsoft/mai-voice-2-flash` | outdated: superseded by 2.1-Flash. OR `expiration_date` 2026-12-31. No Microsoft retirement notice found | $15 / 1M chars | OR 4 (Azure page lists ~52) | Azure: yes, 5-60 s. OR: no | no |

Maker = Microsoft AI (microsoft.ai), served by Azure Speech / Microsoft Foundry. OpenRouter's only provider for all four is "Azure", no markup stated.

## 1. Models and lifecycle

- MAI-Voice-2 announced 2026-06-02; Foundry catalog version 2026-06-02, lifecycle Preview [OK https://microsoft.ai/news/mai-voice-2/ , https://ai.azure.com/catalog/models/MAI-Voice-2]. Azure Updates entry AZ563217, 2026-06-03, "Public Preview: MAI-Voice-2 in Microsoft Foundry" [OK https://mc.merill.net/message/AZ563217].
- MAI-Voice-2-Flash: Foundry catalog version 2026-07-22; OR created 2026-07-23 [OK https://ai.azure.com/catalog/models/MAI-Voice-2-Flash; CURL OR catalog].
- MAI-Voice-2.1 and 2.1-Flash: Foundry catalog version 2026-09-19; Learn page last updated 2026-10-01; OR canonical slugs end in `-20261001` [OK https://ai.azure.com/catalog/models/MAI-Voice-2.1 , https://learn.microsoft.com/en-us/azure/ai-services/speech-service/mai-voices ; CURL OR].
- The Learn page MAI-Voice in Azure Speech now documents only 2.1 and 2.1-Flash; it marks the whole family "public preview, no SLA, not recommended for production" [OK Learn mai-voices].
- Deprecation of MAI-Voice-2: the only dated source is OpenRouter `expiration_date: 2026-12-31` on `mai-voice-2` and `mai-voice-2-flash` [CURL https://openrouter.ai/api/v1/models?output_modalities=speech]. I found no Microsoft retirement notice: the Foundry catalog pages for MAI-Voice-2 and 2-Flash show no retirement/deprecation date field values, microsoft.ai says nothing, and the Foundry model-lifecycle page has no MAI-Voice row [OK pages above; https://learn.microsoft.com/en-us/azure/foundry/concepts/model-lifecycle-retirement has no MAI-Voice text]. Treat 2026-12-31 as OpenRouter's date only. The Learn Personal Voice page still lists `MAI-Voice-2` as a base model (latency 1600 ms) [OK https://learn.microsoft.com/en-us/azure/ai-services/speech-service/personal-voice-how-to-use], so 2 is not gone at Azure.
- Successor mapping (my inference from naming and catalog versions, [НЕ ПРОВЕРЕНО] as a stated replacement): 2 -> 2.1, 2-Flash -> 2.1-Flash. MAI-Voice-1 also exists in the Foundry catalog (not on OR) [НЕ ПРОВЕРЕНО: seen only in search results, https://ai.azure.com/catalog/models/MAI-Voice-1].
- Azure has no MAI model OR lacks, except MAI-Voice-1 (older). OR has no model Azure lacks.
- Source inconsistencies: Foundry catalog summary line for MAI-Voice-2.1 still says "10+ languages" and for 2.1-Flash "15 languages", while the body says 23. Learn says 23 languages; the voice table has 28 locales (en has US/GB/AU/IN, es ES/MX, pt BR/PT). The microsoft.ai blog for 2 says "15 languages" but lists 18 locales.

## 2. Request fields

### 2.1 Azure direct (MAI-Voice-2.1 and 2.1-Flash)

API: standard Azure Speech TTS, SSML over REST or the Speech SDK. `POST https://{region}.tts.speech.microsoft.com/cognitiveservices/v1` with headers `Content-Type: application/ssml+xml`, `X-Microsoft-OutputFormat`, `Ocp-Apim-Subscription-Key` (or Bearer). The voice is chosen with `<voice name="en-US-Harper:MAI-Voice-2.1">` [OK Learn mai-voices]. Also available through Voice Live [OK same page] and the Foundry playground.

- Voices: 97, same IDs for both models with suffix `:MAI-Voice-2.1` or `:MAI-Voice-2.1-Flash`. 50 male, 47 female, 28 locales. Full table in section 5 [OK Learn mai-voices table, parsed]. OR's 97 IDs match the Learn table exactly [CURL].
- Default voice: none (voice name required in SSML). OR: voice optional in API text, default not documented [НЕ ПРОВЕРЕНО]; OR llms.txt example uses `en-US-Harper:MAI-Voice-2.1`.
- Voice list API: `GET https://{region}.tts.speech.microsoft.com/cognitiveservices/voices/list` or `https://{resource}.cognitiveservices.azure.com/tts/cognitiveservices/voices/list`; needs a key (returned 401 without) [CURL 401; OK https://learn.microsoft.com/en-us/azure/ai-services/speech-service/rest-text-to-speech]. Fields: Name, DisplayName, LocalName, ShortName, Gender, Locale, LocaleName, SecondaryLocaleList, StyleList, SampleRateHertz, VoiceType, Status, WordsPerMinute [OK same page]. No sample-audio field in the documented response. Whether MAI voices are in that list: [НЕ ПРОВЕРЕНО] (needs key). OR has its own list: `/api/v1/audio/speech/models/microsoft/mai-voice-2.1` [CURL].
- Voice samples: Learn says to try voices in the Foundry portal playground (Text to speech -> Open in playground -> pick voice -> Play) [OK Learn mai-voices]. No sample URLs published on that page, in the REST voice list docs, or in OR's API. microsoft.ai page has demo samples (Harper, Mei, Luca, Haena) only behind a sign-in, 800-char cap, "personal non-commercial use only" [OK https://microsoft.ai/models/mai-voice-2/ via fetch summary]. Speech Studio voice gallery page returns a 6.5 KB JS shell with no audio links [CURL https://speech.microsoft.com/portal/voicegallery]. Conclusion: no key-free per-voice preview; framy would have to synthesize its own samples (cost: 97 voices x 100 chars x $22/M is about $0.21 per full set at 2.1 rates).
- Languages: 23 languages; chosen by voice (locale in the ID) plus `xml:lang`. Same voice identity can speak all languages: put a different `<voice name='hu-HU-Harper:MAI-Voice-2.1'>` for another locale (Harper and Grant exist in every language) [OK https://ai.azure.com/catalog/models/MAI-Voice-2.1 technical specs]. Code-switching (Hindi-English, Spanish-English) claimed for MAI-Voice-2 on microsoft.ai [OK https://microsoft.ai/news/mai-voice-2/]; for 2.1 [НЕ ПРОВЕРЕНО].
- Output formats: any Azure `X-Microsoft-OutputFormat` / `SpeechSynthesisOutputFormat` (catalog: "Users can specify the desired output format", link to the .NET enum); the Learn example uses `audio-24khz-160kbitrate-mono-mp3` [OK Learn; catalog tech specs]. Native model rate: 24 kHz mono stated for MAI-Voice-2 and 2-Flash [OK catalog]; for 2.1 not stated [НЕ ПРОВЕРЕНО]. Whether MAI voices accept 48 kHz or Opus/ogg formats: [НЕ ПРОВЕРЕНО].
- Speed/pitch/volume: the MAI Learn page documents only `mstts:express-as style=...`; it does not list `<prosody rate/pitch/volume>` for MAI. For personal voice, generic Azure docs say only `rate` works for Phoenix/Dragon [OK personal-voice-how-to-use]. So MAI prosody support: [НЕ ПРОВЕРЕНО]. OR exposes `speed` 0.5-2 (presumably mapped to SSML rate) [CURL].
- Delivery instructions: no free-text style prompt. Control is `mstts:express-as style="..."`, per voice, from the styles column in section 5 (up to 19 emotions + `neutral`; other voices expose role presets such as agent, audiobook, customer_call_center, educational, narrator). Example styles in docs: `happiness`, `excited` [OK Learn; catalog]. Note the Learn example uses `style="happiness"`, which is not in the voice table's style list (table has `happy`, `joyful`); the Flash catalog example uses `excited`. Sources are inconsistent, use the table values.
- Inline tags: MAI-Voice-2 (original) took bracket annotations like `[pause]`, `[laughs]` and `[joyful]` in text [OK https://ai.azure.com/catalog/models/MAI-Voice-2 and 2-Flash]. For 2.1 the catalog says "optional emotion tags like 'joyful' or 'relieved' via SSML" and mentions "non-verbal annotations" as a mitigation in limitations; no bracket tag list is published for 2.1 [OK/НЕ ПРОВЕРЕНО]. The generic Azure DragonHDOmni model supports `[laughter]`, `[Sad]` [OK personal-voice-how-to-use]; not shown to apply to MAI.
- Multi-speaker dialogue: "Multi-speaker support for dialogue and conversational scenarios" on all four catalog pages; no speaker count, no syntax documented [OK catalog]. In SSML you can put several `<voice>` elements in one `<speak>` (the multilingual Harper example does this) [OK catalog 2.1]; whether they share context: [НЕ ПРОВЕРЕНО].
- Cloning: see section 3.
- Limits: "Up to ~45 secs per generation, with longer outputs supported via chunking" for 2.1, 2-Flash; ~1 minute for MAI-Voice-2 [OK catalog technical specs]. 2.1-Flash spec does not state it (assume same as Flash) [НЕ ПРОВЕРЕНО]. Generic Azure REST: audio over 10 minutes is truncated to 10 minutes [OK rest-text-to-speech]. Max input characters: not stated for MAI [НЕ ПРОВЕРЕНО]. microsoft.ai demo caps at 800 characters (demo only). Chunking with context carryover is mentioned for long-form [OK catalog]; it is unclear whether Azure does it server-side or the client must [НЕ ПРОВЕРЕНО].
- Pricing: $22 per 1M characters (2.1) and $15 per 1M characters (2.1-Flash) [OK catalog "Pricing" sections and https://microsoft.ai/models/mai-voice-2/]. The Azure pricing page lists "MAI-Voice: $- per 1M characters" but the numbers are JS-rendered and not readable by curl [OK https://azure.microsoft.com/en-us/pricing/details/speech/]. Azure Retail Prices API had no MAI-Voice meter yet (queried contains 'MAI-Voice' and 'MAI Voice': 0 rows) [CURL https://prices.azure.com/api/retail/prices]. Same query shows neighbour meters: Neural HD $22 / 1M chars (since 2026-03-01), Personal Voice $24 / 1M chars, Personal Voice storage $600 per 1K profiles per month; also a meter "Emb Neural Text to Speech" at $15 / 1M chars from 2026-11-01, meaning unclear [CURL, НЕ ПРОВЕРЕНО]. Billing unit is characters; minimum charge, free tier for MAI: [НЕ ПРОВЕРЕНО]. Usage is billed to the Speech resource; actual cost known from your own character count (SSML tags probably counted, [НЕ ПРОВЕРЕНО]).
- Streaming: Flash catalog lists "Streaming output, enabling barge-in and interruption handling"; non-Flash does not [OK catalog 2.1-Flash]. Latency (model inference): 2.1 about 550 ms, 2.1-Flash about 45 ms [OK https://microsoft.ai/models/mai-voice-2/ via fetch]; personal-voice page lists MAI-Voice-2 at 1600 ms [OK].
- Regions: 14 (eastus, eastus2, westus, westus2, westus3, centralindia, canadacentral, westeurope, northeurope, francecentral, swedencentral, eastasia, southeastasia, japaneast), global routing [OK Learn].
- Auth/setup for a user key in framy: needs an Azure Speech/Foundry resource key plus region; this is a different key type from OpenRouter.

### 2.2 Through OpenRouter

`POST https://openrouter.ai/api/v1/audio/speech` [CURL].

| Field | 2.1 / 2.1-Flash | 2 / 2-Flash |
|---|---|---|
| voice | enum of 97 (`xx-XX-Name:MAI-Voice-2.1[-Flash]`) | enum of 4: en-US-Harper, es-MX-Valeria, fr-FR-Soleil, de-DE-Klaus, all with suffix `:MAI-Voice-2` (even for the Flash model) |
| response_format | enum `mp3`, `pcm` (API-wide list also names wav, but not accepted here) | `mp3`, `pcm` |
| speed | range 0.5 to 2 (default not published; use 1) | same |
| pricing | prompt $0.000022/char (2.1), $0.000015/char (Flash); completion 0 | same rates |

[CURL https://openrouter.ai/api/v1/audio/speech/models/microsoft/mai-voice-2.1 and the endpoints API]. Endpoint flags for all four: `supports_voice_cloning: false`, `supports_multiple_audio_references: false`, `supports_image_reference: false`, `supports_diarization: false`, provider Azure, uptime about 100% [CURL .../endpoints]. OR llms.txt says the default `response_format` is pcm [OK https://openrouter.ai/microsoft/mai-voice-2.1/llms.txt].

Not reachable through OpenRouter: SSML (no `mstts:express-as` styles, so no emotion control), voice cloning/Personal Voice, voice list with locale/gender, multi-speaker SSML, other output formats/sample rates, streaming (OR docs not checked for stream flag, [НЕ ПРОВЕРЕНО]), 2.1-Flash `provider.options`. I did not find any `provider.options` keys for Azure on OR; the speech API reference has none for this provider [НЕ ПРОВЕРЕНО: re-check OR create-speech reference]. Notably, whether OR lets raw SSML pass in `input` is unknown [НЕ ПРОВЕРЕНО]; no POST was made.

## 3. Voice cloning and custom voice

- Azure: both 2.1 models "support instant voice cloning (gated)": reference clip 5-60 seconds, recommended; no training [OK Learn mai-voices; catalog]. Reference formats for Flash: WAV, MP3 or FLAC [OK catalog 2.1-Flash]. MAI-Voice-2 original: 10-120 s clip [OK catalog MAI-Voice-2].
- It is a stored voice made by a separate call (Personal Voice flow), not a stateless clip in the synth request: create project -> upload consent audio (Consents_Post or Consents_Create from a public URL) -> create personal voice from consent + 5-90 s prompt (mp3 16/24/44.1/48 kHz, 128-320 kbps; or wav 16-48 kHz, 16/24/32 bit) -> get `speakerProfileId` -> synthesize with `<voice name='MAI-Voice-2.1'><mstts:ttsembedding speakerProfileId='...'>text</mstts:ttsembedding></voice>` (note: voice name is the bare model name, no `en-US-Harper:` prefix) [OK Learn mai-voices; https://learn.microsoft.com/en-us/azure/ai-services/speech-service/personal-voice-create-voice ; personal-voice-create-consent]. Learn's wording "5-60 s recommended" for MAI vs "5-90 s" for generic Personal Voice: inconsistent, the Personal Voice limit is looser.
- Consent: mandatory. The voice talent records a verbal consent statement naming the talent and the company (the Azure resource owner); talent name and company name cannot be changed afterwards; consent language/locale must match the recording [OK personal-voice-create-consent, personal-voice-overview]. Access is gated: apply through the "Azure AI Custom Neural Voice and Custom Avatar Limited Access Review" (aka.ms/customneural); "no unlicensed voice cloning is possible", only approved use cases [OK Learn; catalog "Voice Cloning safeguards"; personal-voice-overview]. Microsoft's own wording: "Access requires Microsoft approval".
- Price: Personal Voice synthesis $24 / 1M chars, voice creation free, storage $600 per 1,000 profiles per month (Azure Retail Prices meters, effective 2024-02-01) [CURL]; the MAI-specific rate for cloned voices is [НЕ ПРОВЕРЕНО]. Lifetime of a stored voice, quota: not stated [НЕ ПРОВЕРЕНО]; stored profile is billed monthly, so it persists until deleted (inference).
- Voice design from text description or image: none found. Prompting the style is only through SSML styles.
- For framy: "cloning ships at once" is not satisfiable for MAI on a self-serve key. It needs an approved Azure resource and a consent recording per voice; OpenRouter does not support it for MAI (`supports_voice_cloning: false`). Recommend flagging MAI as `cloning: false` for the OR route and not offering it for Azure until a user key with approved access is available.

## 4. Other things in the Azure speech API framy might want
- Same endpoint accepts older Neural/Neural HD voices (Dragon HD Omni etc.), which have `[laughter]`-style tags and a published voice list; outside this brief.
- SSML extras for MAI documented: only `mstts:express-as`, `<lang>`/multiple `<voice>` elements, `mstts:ttsembedding`. Everything else (`prosody pitch/volume`, `break`, `phoneme`, `say-as`, `mstts:silence`) is generic Azure SSML and its support on MAI [НЕ ПРОВЕРЕНО].
- Azure word-level events and viseme (SDK) are generic [НЕ ПРОВЕРЕНО] for MAI.
- Responsible-AI note in catalog: recommends watermarking, consent management, usage monitoring; not for high-stakes use [OK catalog notes].

## 5. Pricing comparison

| | Azure direct | OpenRouter |
|---|---|---|
| MAI-Voice-2.1 | $22 / 1M chars (catalog; portal price JS-rendered) | $22 / 1M chars (`0.000022` per char) |
| MAI-Voice-2.1-Flash | $15 / 1M chars | $15 / 1M chars |
| MAI-Voice-2 | "not available" in catalog | $22 / 1M chars |
| MAI-Voice-2-Flash | $15 / 1M chars (catalog) | $15 / 1M chars |

OR states "pay-as-you-go with no markup on the provider's price" [OK openrouter llms.txt]; credit purchase fees are separate [НЕ ПРОВЕРЕНО]. Real cost after a run: OR gives `X-Generation-Id` for lookup; for Azure, compute chars x rate (no usage field in the REST response) [НЕ ПРОВЕРЕНО for MAI-specific billing counting rules].

## 6. Full voice list (MAI-Voice-2.1 and 2.1-Flash, identical)

Source: https://learn.microsoft.com/en-us/azure/ai-services/speech-service/mai-voices (last updated 2026-10-01), 97 rows, 50 Male / 47 Female. Rows named Grant (male) and Harper (female) exist in every language and have only 1-6 role/emotion styles; the "named" voices (Klaus, Mia, Isla, Ethan, Olivia, Marc, Soleil, Dhruv, Kavya, Priya, Alejo, Valeria, Luca, Rosa, Caio, Luana, Bo, Mei and others) carry the large emotion set. OR serves the same IDs with the suffix.

| Voice ID | Locale | Language | Gender | Styles |
|---|---|---|---|---|
| cs-CZ-Grant | cs-CZ | Czech | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| cs-CZ-Harper | cs-CZ | Czech | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| da-DK-Grant | da-DK | Danish | Male | agent, customer_call_center, educational, narrator, neutral |
| da-DK-Harper | da-DK | Danish | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| de-DE-Grant | de-DE | German | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| de-DE-Harper | de-DE | German | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| de-DE-Klaus | de-DE | German (Germany) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| de-DE-Mia | de-DE | German (Germany) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| en-AU-Isla | en-AU | English (Australia) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| en-GB-Emily | en-GB | English (United Kingdom) | Female | agent, angry, audiobook, confused, customer_call_center, disgusted, educational, embarrassed, excited, fearful, happy, jealous, joyful, narrator, neutral, sad, surprised |
| en-GB-Harry | en-GB | English (United Kingdom) | Male | agent, angry, audiobook, customer_call_center, disgusted, educational, fearful, joyful, narrator, neutral, sad, surprised |
| en-IN-Dhruv | en-IN | English (India) | Male | neutral |
| en-IN-Priya | en-IN | English (India) | Female | neutral |
| en-US-Ethan | en-US | English (United States) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| en-US-Grant | en-US | English (United States) | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| en-US-Harper | en-US | English (United States) | Female | agent, angry, audiobook, confused, customer_call_center, determined, educational, embarrassed, excited, happy, hopeful, joyful, narrator, neutral, regretful, relieved, sad, shouting, softvoice, whispering |
| en-US-Iris | en-US | English (United States) | Female | neutral |
| en-US-Jasper | en-US | English (United States) | Male | neutral |
| en-US-Olivia | en-US | English (United States) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| en-US-Sage | en-US | English (United States) | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| es-ES-Marta | es-ES | Spanish (Spain) | Female | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| es-MX-Alejo | es-MX | Spanish (Mexico) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| es-MX-Grant | es-MX | Spanish (Mexico) | Male | neutral |
| es-MX-Harper | es-MX | Spanish (Mexico) | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| es-MX-Valeria | es-MX | Spanish (Mexico) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| fi-FI-Grant | fi-FI | Finnish | Male | neutral |
| fi-FI-Harper | fi-FI | Finnish | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| fr-FR-Grant | fr-FR | French | Male | neutral |
| fr-FR-Harper | fr-FR | French | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| fr-FR-Marc | fr-FR | French (France) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| fr-FR-Soleil | fr-FR | French (France) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| hi-IN-Arjun | hi-IN | Hindi (India) | Male | angry, confused, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, sad, surprised |
| hi-IN-Dhruv | hi-IN | Hindi (India) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| hi-IN-Grant | hi-IN | Hindi | Male | audiobook, neutral |
| hi-IN-Harper | hi-IN | Hindi | Female | agent, customer_call_center, educational, narrator, neutral |
| hi-IN-Kavya | hi-IN | Hindi (India) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| hi-IN-Priya | hi-IN | Hindi (India) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| hu-HU-Bence | hu-HU | Hungarian (Hungary) | Male | neutral |
| hu-HU-Grant | hu-HU | Hungarian | Male | neutral |
| hu-HU-Harper | hu-HU | Hungarian | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| hu-HU-Levente | hu-HU | Hungarian (Hungary) | Male | neutral |
| hu-HU-Lilla | hu-HU | Hungarian (Hungary) | Female | neutral |
| hu-HU-Reka | hu-HU | Hungarian (Hungary) | Female | neutral |
| id-ID-Grant | id-ID | Indonesian | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| id-ID-Harper | id-ID | Indonesian | Female | neutral |
| it-IT-Grant | it-IT | Italian | Male | audiobook, educational, neutral |
| it-IT-Harper | it-IT | Italian | Female | agent, customer_call_center, narrator, neutral |
| it-IT-Luca | it-IT | Italian (Italy) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| it-IT-Rosa | it-IT | Italian (Italy) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| ko-KR-Grant | ko-KR | Korean | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| ko-KR-Haena | ko-KR | Korean (Korea) | Female | angry, confused, determined, embarrassed, excited, happy, hopeful, joyful, neutral, regretful, relieved, sad, softvoice, surprised |
| ko-KR-Harper | ko-KR | Korean | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| ko-KR-Junho | ko-KR | Korean (Korea) | Male | angry, confused, determined, embarrassed, excited, happy, hopeful, joyful, neutral, relieved, sad, softvoice |
| nb-NO-Grant | nb-NO | Norwegian (Bokmål) | Male | educational, neutral |
| nb-NO-Harper | nb-NO | Norwegian (Bokmål) | Female | agent, audiobook, customer_call_center, narrator, neutral |
| nl-NL-Grant | nl-NL | Dutch | Male | agent, customer_call_center, educational, narrator, neutral |
| nl-NL-Harper | nl-NL | Dutch | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| nl-NL-Sander | nl-NL | Dutch (Netherlands) | Male | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| pl-PL-Grant | pl-PL | Polish | Male | neutral |
| pl-PL-Harper | pl-PL | Polish | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| pt-BR-Caio | pt-BR | Portuguese (Brazil) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| pt-BR-Grant | pt-BR | Portuguese (Brazil) | Male | agent, customer_call_center, educational, neutral |
| pt-BR-Harper | pt-BR | Portuguese (Brazil) | Female | audiobook, narrator, neutral |
| pt-BR-Luana | pt-BR | Portuguese (Brazil) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| pt-BR-Pedro | pt-BR | Portuguese (Brazil) | Male | confused, determined, embarrassed, excited, happy, hopeful, joyful, neutral, regretful, relieved, sad, softvoice, surprised |
| pt-BR-Rafael | pt-BR | Portuguese (Brazil) | Male | angry, confused, determined, embarrassed, excited, happy, hopeful, joyful, neutral, regretful, relieved, sad, softvoice, surprised |
| pt-PT-Grant | pt-PT | Portuguese (Portugal) | Male | neutral |
| pt-PT-Harper | pt-PT | Portuguese (Portugal) | Female | neutral |
| pt-PT-Rui | pt-PT | Portuguese (Portugal) | Male | angry, confused, determined, embarrassed, excited, happy, hopeful, joyful, neutral, regretful, relieved, sad, softvoice, surprised |
| ro-RO-Andrei | ro-RO | Romanian (Romania) | Male | neutral |
| ro-RO-Elena | ro-RO | Romanian (Romania) | Female | neutral |
| ro-RO-Grant | ro-RO | Romanian | Male | agent, customer_call_center, educational, narrator, neutral |
| ro-RO-Harper | ro-RO | Romanian | Female | audiobook, neutral |
| ro-RO-Ioana | ro-RO | Romanian (Romania) | Female | neutral |
| ro-RO-Radu | ro-RO | Romanian (Romania) | Male | neutral |
| ru-RU-Grant | ru-RU | Russian | Male | agent, customer_call_center, neutral |
| ru-RU-Harper | ru-RU | Russian | Female | audiobook, educational, narrator, neutral |
| ru-RU-Lev | ru-RU | Russian (Russia) | Male | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| ru-RU-Masha | ru-RU | Russian (Russia) | Female | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| sv-SE-Grant | sv-SE | Swedish | Male | neutral |
| sv-SE-Harper | sv-SE | Swedish | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| th-TH-Grant | th-TH | Thai | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| th-TH-Harper | th-TH | Thai | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| th-TH-Krit | th-TH | Thai | Female | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| th-TH-Nattapong | th-TH | Thai | Male | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| tr-TR-Aydin | tr-TR | Turkish (Türkiye) | Male | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| tr-TR-Elif | tr-TR | Turkish (Türkiye) | Female | adventurous, caringempathy, curious, encouraging, excited, friendlycheerful, neutral, nostalgic, reflective, saddisappointed, serious |
| tr-TR-Grant | tr-TR | Turkish | Male | educational, narrator, neutral |
| tr-TR-Harper | tr-TR | Turkish | Female | agent, audiobook, customer_call_center, neutral |
| vi-VN-Grant | vi-VN | Vietnamese | Male | agent, customer_call_center, educational, narrator, neutral |
| vi-VN-Harper | vi-VN | Vietnamese | Female | audiobook, neutral |
| zh-CN-Bo | zh-CN | Chinese (Simplified) | Male | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| zh-CN-Grant | zh-CN | Chinese (Simplified) | Male | agent, audiobook, customer_call_center, educational, narrator, neutral |
| zh-CN-Harper | zh-CN | Chinese (Simplified) | Female | agent, audiobook, customer_call_center, educational, narrator, neutral |
| zh-CN-Lan | zh-CN | Chinese (Simplified) | Female | angry, confused, disgusted, embarrassed, excited, fearful, happy, joyful, neutral, sad, surprised |
| zh-CN-Mei | zh-CN | Chinese (Simplified) | Female | 19-style set (angry, confused, determined, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, relieved, sad, shouting, softvoice, surprised, whispering) |
| zh-CN-Wei | zh-CN | Chinese (Simplified) | Male | angry, confused, disgusted, embarrassed, excited, fearful, happy, hopeful, jealous, joyful, neutral, regretful, sad, surprised |


## 7. Open points for framy
1. Samples: no key-free preview audio exists. Either generate once with a framy key and cache, or skip samples for MAI.
2. Emotion control needs SSML, so only the Azure-direct route (not OR) can use styles; OR route is voice + speed + mp3/pcm only.
3. Retirement: only OR gives 2026-12-31; do not mark MAI-Voice-2/-2-Flash "deprecated by Microsoft", mark them "outdated, OR expires 2026-12-31, successor 2.1 / 2.1-Flash".
4. Unverified without a key: voices/list contents for MAI, max input size, default speed, output sample rates beyond 24 kHz, SSML prosody support, bracket tags in 2.1.
