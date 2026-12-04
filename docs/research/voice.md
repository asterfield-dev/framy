# framy: голос (text to speech) и голос SpaceXSI

Дата исследования: 2026-12-02. Исследовали по одной компании за раз; отчёты с источниками лежат в [voice/](voice/): по файлу на компанию и на платформу OpenRouter. Здесь сводка, механика OpenRouter, AI Studio и SpaceXSI, короткий блок на производителя, согласованный состав каталога и то, что осталось непроверенным. Решения владельца взяты из его заметки от того же дня; где факт исходит от владельца, а не от документации, это сказано.

**Перепроверка 4 декабря 2026.** Исследование ниже снято 2 декабря. Через два дня шесть утверждений о внешнем мире оказались устаревшими. Поправки внесены на месте и помечены «на 4 декабря 2026»; причина в заметке после находок (раздел 0). Всё, что в этом файле сказано про «есть ли модель в OpenRouter», цену, скидку или дату закрытия, верно на дату в тексте, а не сегодня: перед тем как переносить такое утверждение в решение или overlay, его нужно проверить заново.

Пометки к фактам (как в отчётах):
- [OK] проверено по официальной странице, URL в отчёте
- [CURL] проверено запросом к публичному эндпоинту без ключа
- [НЕ ПРОВЕРЕНО] вывод, предположение или то, что без ключа или платного вызова не проверить

Ключей и платных вызовов в исследовании не было. Поведение платных эндпоинтов описано по документации и по JSON каталога OpenRouter. Ни одного звука не прослушано: оценки качества в отчётах это слова производителей.

| Отчёт | О чём |
|:--|:--|
| [voice/openrouter-platform.md](voice/openrouter-platform.md) | механика `/audio/speech` OpenRouter: цена запуска, флаги клонирования, языки, лимиты, ZDR, образцы |
| [voice/spacexsi.md](voice/spacexsi.md) | SpaceXSI напрямую: картинки, видео, голос |
| [voice/google.md](voice/google.md) | Gemini TTS в AI Studio и через OpenRouter |
| [voice/elevenlabs.md](voice/elevenlabs.md), [microsoft.md](voice/microsoft.md), [fish-audio.md](voice/fish-audio.md), [mistral.md](voice/mistral.md), [heygen.md](voice/heygen.md), [bytedance.md](voice/bytedance.md), [deepgram.md](voice/deepgram.md), [alibaba-qwen.md](voice/alibaba-qwen.md), [speechify.md](voice/speechify.md), [assemblyai.md](voice/assemblyai.md), [minimax.md](voice/minimax.md), [open-weight.md](voice/open-weight.md) | по производителю: модели и статус, поля запроса у производителя и через OpenRouter, голоса, клонирование, образцы, цены |
| [voice/data/seed-tts-3-0-voices.csv](voice/data/seed-tts-3-0-voices.csv) | 512 голосов Seed TTS 3.0 с именами, языком, полом и ссылкой на образец (со страницы документации) |
| [voice/data/qwen-voices.json](voice/data/qwen-voices.json) | голоса Qwen-Audio 3.1 (flash и plus) с языком, полом и ссылками на образцы; голосов 3.0 в файле нет |

---

## 0. Главные находки

1. **Стоимость запуска в ответе OpenRouter не приходит.** Ответ `/audio/speech` это сырое аудио с заголовками `Content-Type` и `X-Generation-Id`. Деньги только через `GET /api/v1/generation?id=gen-tts-...` (нужен ключ), и поля с числом символов или секунд там нет, есть `total_cost`. У картинок и видео framy берёт `usage.cost` из тела; здесь нужен второй запрос и оценка по каталогу на случай, если он не ответил [OK] [НЕ ПРОВЕРЕНО вживую].
2. **Поле `languages` у OpenRouter описано, но живой API его не отдаёт.** Ноль вхождений во всех моделях `/audio/speech/models` (39 на 2 декабря, 44 на 4 декабря 2026) [CURL]. Языки берутся из прозы руководства OpenRouter и документации производителей и живут в overlay.
3. **Клонирование через OpenRouter есть у моделей четырёх производителей, все без хранения голоса:** HeyGen Voice 1 и 1 Turbo (+ `:free`), Fish `s2.1-pro` и `drama-3`, Seed Audio 1.0 (до трёх клипов, можно одну картинку вместо клипа), Qwen3-TTS 1.7B (флаг есть, на практике не проверен). У ElevenLabs, Gemini, Mistral, MAI, Speechify, Grok, Deepgram через OpenRouter клонирования нет ни у одной модели [CURL]. *На 4 декабря 2026:* флаг `supports_voice_cloning: true` теперь и у Fish `s2-pro`, `s1`, `s2.1-pro-free:free`, `s3-pro:free` и у Seed Audio 1.5; 2 декабря у `s2-pro` и `s1` он был `false`. Работает ли клон на `s2-pro` и `s1` вживую, не проверено; `references` для них в overlay нет, решение за владельцем (`s1` закрывается 31 декабря).
4. **ElevenLabs: 21 голос в OpenRouter это «Default voices», и ElevenLabs пишет, что они перестают работать 31 декабря 2026** (их заменяют голоса «Infinity»). Реакции OpenRouter нет. Список голосов нельзя зашивать, читать его надо из `/audio/speech/models/{id}` в рантайме [OK] [CURL].
5. **Цены, которые меняются в ближайшие недели.** Gemini 3.8 удваивается с 1 января 2027 на всех тарифах. Fish `drama-3`: $10 за 1M до 14 декабря 2026 08:00 UTC, потом $50. Fish считает UTF-8 байты, поэтому кириллица стоит вдвое дороже за символ. OpenAI Speech API закрывается 6 января 2027 (дата из заметки владельца, в отчётах её нет).
6. **Закрытия.** Gemini 2.5 Flash и Pro TTS и 3.1 Flash preview: 18 декабря 2026. `mai-voice-2`, `mai-voice-2-flash`, Fish `s1`: 31 декабря 2026 (`expiration_date` у OpenRouter). `voxtral-mini-tts-2603`: deprecated с 31 октября 2026, закрывается 30 апреля 2027 (список моделей Mistral, docs.mistral.ai/models, 4 декабря 2026; 2 декабря здесь стояло «дата не опубликована», это было неверно). ElevenLabs Turbo v2 и v2.5: в списке deprecated без даты [CURL] [OK].
7. **Не все самые новые модели доступны через OpenRouter (на 4 декабря 2026):** нет Speechify Simba 3.2, 3.0 и диалоговой `simba-dialogue-1.0` (в OpenRouter только `simba-3.5`) и украинских голосов Deepgram Flux. Появились после снимка 2 декабря: Qwen-Audio 3.1 Plus и Flash (2 декабря), Seed Audio 1.5 (2 декабря), Fish S3 Pro (`fish-audio/s3-pro:free`, 30 ноября по OpenRouter, только бесплатный id; платный `fish-audio/s3-pro` без endpoint'ов) и Deepgram Flux на 10 языках, 149 голосов (en 36, es 19, pt 18, hi 14, nl 13, de 13, fr 12, it 11, ru 9, ja 4; украинского нет). Потолок каталога задаёт OpenRouter, и он двигается за дни.
8. **Украинский.** Владелец проверил: Gemini TTS говорит по-украински хорошо, хотя в таблице языков Google украинского нет ни в Flash, ни в Flash-Lite (белорусский есть). Для Gemini предлагаем украинский. У остальных производителей по ru/uk/be см. блоки ниже.
9. **Образцы голосов.** У OpenRouter образцов нет вообще, только имена голосов. Публичные файлы есть у ElevenLabs, Fish, SpaceXSI, Mistral, Deepgram (Aura-2), Seed-TTS, Qwen; остальное синтезируется один раз (раздел 8).
10. **Seed TTS 3.0: пять голосов с именами реальных людей** (`zendaya_p1`, `brad_pitt_p1`, `tom_hiddleston_p1`, два `lana_del_rey_*`) есть в списке OpenRouter и убраны со страницы самого производителя. Решение владельца: скрыть. Отчёт советует заодно проверить голоса с суффиксом `_p1_` и именами персонажей (`peiqi`, `gollum`, `joker`, `godfather`).
11. **Две «речевые» модели MiniMax 2 декабря не имели живых провайдеров** (`endpoints: []`), `/audio/speech/models/minimax/...` отдавал 404. На 4 декабря 2026 у `minimax/speech-2.8-hd` и `-turbo` есть живой endpoint (Minimax, status 0), они в `/audio/speech/models` (45 английских голосов, принимается произвольный id голоса MiniMax), маршрут отдаёт 200 [CURL]. Решение владельца 4 декабря: framy предлагает все модели, которые есть в OpenRouter, MiniMax больше не скрыт. Модели `:free` (HeyGen Turbo, Fish s2.1-pro-free и s3-pro-free) работают, но в списке речевых моделей не видны.

**Почему 7 и 11 устарели за два дня (заметка 4 декабря 2026).** Исследование 2 декабря сняло один снимок списка OpenRouter в 11:43 UTC. Fish S3 Pro появилась в OpenRouter как `:free` после снимка (у модели `created` 30 ноября, endpoint `s3-pro-20261202` датирован 2 декабря), платный id пуст, а список `/audio/speech/models` её не показывает вовсе; Qwen-Audio 3.1 и Seed Audio 1.5 появились в тот же день после снимка. Утверждение «в OpenRouter её нет» было записано без даты и источника, перекочевало в решение владельца и в комментарии overlay, и никто его не перепроверил. Вторая причина: синхронизация молча отбрасывала id, у которых нет платного брата в `/audio/speech/models` (правило free-only), поэтому в каталоге модель не появилась и расхождение не бросалось в глаза. Снимок API это один момент времени, а не факт; правило записано в AGENTS.md.

---

## 1. Механика OpenRouter speech

Источник: [voice/openrouter-platform.md](voice/openrouter-platform.md), руководство https://openrouter.ai/docs/guides/overview/multimodal/tts.md.

### 1.1 Эндпоинты [CURL]

| Эндпоинт | Что отдаёт |
|:--|:--|
| `GET /api/v1/models?output_modalities=speech` | 43 модели (47 на 4 декабря 2026, включая три `:free`) с ценой за единицу в `pricing.prompt` / `.completion`, `expiration_date`, `created` |
| `GET /api/v1/audio/speech/models` | 39 моделей (44 на 4 декабря 2026): `voice` (список), `response_format`, `speed`, `instructions`, входные модальности (сколько клипов-референсов). `:free` здесь нет никогда |
| `GET /api/v1/audio/speech/models/{author}/{slug}` | то же по одной модели; для `:free` 404 (у MiniMax 404 был 2 декабря, на 4 декабря 200) |
| `GET /api/v1/models/{author}/{slug}/endpoints` | по провайдеру: флаги клонирования, цена, `status`, `uptime_last_*`; без языков, голосов и полей запроса |
| `POST /api/v1/audio/speech` | синтез |
| `GET /api/v1/generation?id=gen-tts-...` | `total_cost`, `usage` (USD), `provider_name`, `api_type: tts`; нужен ключ, без него 401 |

Для `:free` параметры берутся у базовой модели (`heygen-voice-1-turbo`, `fish-audio/s2.1-pro`).

### 1.2 Поля запроса `POST /audio/speech`

- `model`, `input` (строка или список реплик `{text, voice?, instructions?}`), `voice`, `instructions`, `response_format`, `speed`.
- `response_format`: `mp3` и `pcm` почти везде; `wav` только у Gemini (24 кГц, моно, до 32 MiB); `pcm` по умолчанию. HeyGen отдаёт только `pcm`; `mp3` и `speed != 1` дают 400.
- `output_delivery`: `stream` или `url` (подписанная ссылка на 24 часа, копия удаляется в течение следующих суток). При сбое хранилища аудио до 10 MiB возвращается сырыми байтами, больше даёт 502; при ZDR или без рабочего пространства всегда идут сырые байты, так что тип ответа надо смотреть в `Content-Type` до разбора JSON.
- `provider`: `options.<slug>.<ключ>` (документированы `google-ai-studio` с `speech_metadata.*` и `temperature`, `elevenlabs.language_code`, `xai.language`, `speechify.language`, `heygen.language`, `assemblyai.language`), `zdr`, `data_collection`, `only`. Ключи у прочих провайдеров схема принимает как свободный объект, что из них пересылается, не документировано.
- `input_references`: до трёх `input_audio` (каждый можно с `text`-расшифровкой до 10 000 символов) и не больше одного `image_url`. Инлайн base64 до 20 MiB (15 MiB после декодирования), иначе 400; удалённый URL до 15 MiB, иначе 413, публичный http(s), до 2048 символов; скачивает его OpenRouter, провайдер ссылки не видит. Форматы и длина клипа задаёт провайдер.
- `instructions` честно читают только OpenAI, Gemini и Fish (Fish дописывает их в скобках в начало текста и берёт за них деньги); остальные игнорируют. Теги внутри `input` пересылаются как текст и оплачиваются как символы.

### 1.3 Несколько голосов в одном запросе

`input` списком реплик принимают Gemini (до двух говорящих, только готовые голоса), Fish (`s2.1-pro`, `s2-pro`, `drama-3`; у `s1` 400; с референсным клипом вместе нельзя) и, по тексту руководства, «диалоговые модели Speechify». Живой список Speechify ничего такого не показывает: считать, что диалога у Speechify через OpenRouter нет. У ElevenLabs диалог (`/v1/text-to-dialogue`) через OpenRouter недостижим. У Seed Audio несколько голосов задаются метками `@Audio1..3` в тексте, это не реплики.

### 1.4 Флаги клонирования (`/endpoints`) [CURL]

| Модель | `supports_voice_cloning` | клипов | картинка |
|:--|:--|:--|:--|
| `heygen/heygen-voice-1`, `-turbo`, `-turbo:free` | да | 1 | да (только вместе с клипом) |
| `fish-audio/s2.1-pro`, `s2.1-pro-free:free`, `s3-pro:free`, `drama-3` | да | 1 | нет |
| `fish-audio/s2-pro`, `s1` | 2 декабря нет, на 4 декабря 2026 да (в `/audio/speech/models` один клип; у `s1` нет `turns`) | 1 | нет |
| `bytedance-seed/seed-audio-1-0` | да | 1–3 (`@Audio1..3`) | да, только одна картинка без клипа (голос по картинке) |
| `qwen/qwen3-tts-1.7b` (Together) | да (у Together в публичных доках только 9 готовых голосов, клон не подтверждён) | 1 | нет |
| все остальные | нет | | |

`supports_diarization` везде `false`. Голос по умолчанию не указан у большинства; у моделей с клонированием `voice` с клипом не сочетается (HeyGen, Qwen: «excluded»; Seed: либо `voice`, либо референсы).

### 1.5 Стоимость и пробел `languages`

- Единица цены: за символ у большинства (Fish считает UTF-8 байты), за токен у Gemini (вход: текстовые, выход: аудио, 25 токенов на секунду), за секунду готового аудио у Seed Audio 1.0 (`pricing.completion` $0.0025/с).
- Реальная цена после запуска: `X-Generation-Id` → `GET /generation`. Задержка появления записи не документирована; руководство по учёту называет поиск «после завершения» и «асинхронным». Практика: повторять с задержкой при 404 [НЕ ПРОВЕРЕНО].
- Оценка до запуска: символы × цена по каталогу; для Gemini токены текста плюс 25 × секунды речи (длину речи заранее не знаем).
- Языки из прозы руководства: HeyGen 39; Fish s2.1-pro 83, s2-pro 80+, s1 13, drama-3 списка нет; Qwen3-TTS 10 (zh, en, fr, de, it, ja, ko, pt, ru, es); Gemini 3.8 Flash 130+, Flash-Lite 100+, 2.5 и 3.1 по 24 GA + 60+ preview; Voxtral 3.0 35 (готовые голоса в 22); ElevenLabs v4 90+, v3 70+, multilingual-v2 29, flash/turbo v2.5 32, flash/turbo v2 английский; MAI 2.1 23 (язык по префиксу голоса); Grok 20; Speechify 48; AssemblyAI 6; Deepgram Aura-2 7 (по суффиксу голоса); Kokoro 8; CSM, Orpheus, Flux только английский. Seed-TTS, Seed Audio и Qwen-Audio 3.0: списка нет, «проверить коротким запросом».

### 1.6 Бесплатные варианты и лимиты

- `heygen-voice-1-turbo:free`, `fish-audio/s2.1-pro-free:free` и `fish-audio/s3-pro:free` имеют живые endpoint'ы с ценой 0 [CURL]. Правила общие для любого id с `:free` (openrouter.ai/docs/api/reference/limits.md, перечитано 4 декабря 2026): 20 запросов в минуту; 50 запросов в сутки, если когда-либо куплено меньше $10 кредитов, и 1000, если $10 и больше. Остаток виден в `GET /api/v1/key` (`free_model_daily_requests`); у 429 есть `X-RateLimit-*`. Отрицательный баланс даёт 402 даже на бесплатных. Массив `models` в запросе может молча уйти на платную модель, когда бесплатная упёрлась в лимит [OK].
- Fish `s2.1-pro-free`: по данным Fish на 4 декабря 2026 (deprecations.md, changelog 2 декабря) заменён на `s3-pro-free`; запросы с `model: s2.1-pro-free` перенаправляются на `s3-pro-free` и остаются бесплатными. (2 декабря здесь стояло «выключен с 30 ноября, обслуживается как модель по умолчанию, без кредита 402»: этот текст со страницы Fish исчез.) OpenRouter на 4 декабря показывает оба id, `fish-audio/s2.1-pro-free:free` и `fish-audio/s3-pro:free`, с ценой 0 и живыми endpoint'ами. Что отвечает за `s2.1-pro-free:free` на стороне OpenRouter, проверено только косвенно: бесплатный запуск `s2.1-pro-free:free` 4 декабря ответил, Fish направляет его на S3 Pro free.
- HeyGen Turbo free: у HeyGen напрямую 3 генерации на рабочее пространство за всё время (после них 402 `insufficient_credit`); как это выглядит через OpenRouter, не проверено.
- Платные модели: платформенного лимита запросов нет, 429 бывает от OpenRouter или от провайдера; в успешных ответах `X-RateLimit-*` нет.
- Длина входа задаётся моделью: Seed Audio 3000 символов и 120 с; HeyGen 10 000 (страницы Turbo пишут 5000, безопасно 5000); Gemini 8192 токена входа и 16 384 выхода; Speechify диалог около 2 мин `pcm` / 6 мин `mp3`; MiniMax `pcm` свыше ~2,5 мин даёт 502. У ElevenLabs v4 OpenRouter пока пишет 10 000 символов, у производителя с 1 декабря 100 000.
- Коды из справочника: 400, 401, 402, 403, 404, 413, 429, 500, 502, 503, 524 (таймаут у провайдера), 529 (перегрузка). Значения таймаута нет; чаще других 524 следует ждать у моделей без потока (Seed Audio) [НЕ ПРОВЕРЕНО].
- Пакетный режим: справочник `POST /batches` перечисляет `/v1/audio/speech`, руководство пакетов пишет, что аудио в пакете нет. Источники спорят; пакет не использовать (вдобавок пакет хранит данные 30 дней, это не вяжется с клонированием).
- ZDR: `provider.zdr: true` оставляет только ZDR-endpoint'ы; у Mistral ZDR есть, у HeyGen, Fish, ByteDance и Together/Qwen статус ZDR в ответе endpoints не указан. Запросы с референсами идут только на endpoint'ы с флагом клонирования, так что аккаунт с принудительным ZDR может остаться без маршрута. Клип голоса считать персональными данными. Хранит ли клип производитель, не сказано нигде.

### 1.7 Образцы и изменения

Образцов нет ни в одном поле API. На страницах моделей OpenRouter встроены 11–22 примера (WAV/MP3 на `model-assets.openrouter.ai`), но это примеры одного голоса на модель, достать их можно только разбором страницы. Для голосов образцы берутся у производителей (раздел 8).

Что менялось (по `created`; страницы изменений у речевого API нет): апрель 2026 первая волна (Voxtral 2603, Gemini 3.1 preview, Kokoro, CSM, Orpheus); июль Fish, Qwen-Audio 3.0, Deepgram Aura-2, MAI-Voice-2-Flash; 23 сентября Gemini 3.8; 25 сентября Seed Audio 1.0; 1 октября MAI-Voice-2.1; 7 октября ElevenLabs v4/v3; 13–26 октября Drama 3, HeyGen Voice, Voxtral 3.0; 28 октября AssemblyAI; 11 ноября Speechify Simba 3.5; 20–25 ноября Gemini 2.5 (поздно добавлен), Qwen3-TTS, Seed TTS 3.0.

---

## 2. AI Studio: Gemini TTS напрямую

Источник: [voice/google.md](voice/google.md).

- **Эндпоинт.** `POST https://generativelanguage.googleapis.com/v1beta/interactions` (`v1beta` обязателен), заголовок `x-goog-api-key`. Тело: `input` с `user_input`, внутри `text` и необязательные `annotations` (`speech_metadata`: `style`, `speaker`), `response_format: {type: audio}`, `generation_config.speech_config`. Для одного голоса `speech_config` это массив `[{voice, language?, speaker?}]`, для нескольких объект `{speakers: [{speaker, voice}]}`. Ответ синхронный: `steps[].content[]` с блоком `audio` и base64; брать последний аудио-блок. Рекомендуется `store: false`. Поток: `stream: true`.
- **Формат.** `audio/wav` (24 кГц, моно, 16 бит), `audio/l16` (сырой PCM, для потока), `audio/mulaw`, `audio/alaw`. Справочник API ещё называет `audio/mp3` и `audio/ogg_opus`, руководство нет [НЕ ПРОВЕРЕНО]: планировать конвертацию из WAV/PCM в framy.
- **Модели.** `gemini-3.8-flash-tts` и `gemini-3.8-flash-lite-tts`: актуальные (GA с 22 сентября 2026), даты закрытия нет. Входной лимит 8192 токена, выходной 16 384 (около 655 с речи). Прежние `gemini-3.1-flash-tts-preview`, `gemini-2.5-flash-preview-tts`, `gemini-2.5-pro-preview-tts` закрываются 18 декабря 2026; 2.5 с 18 сентября доступна только проектам, которые её уже использовали.
- **Цена за 1M токенов (Standard, платный).** До 31 декабря 2026: Flash $0,50 вход / $9,00 выход; Flash-Lite $0,50 / $6,00. С 1 января 2027: $1,00 / $18,00 и $1,00 / $12,00. Выход считается из 25 токенов на секунду (10 секунд Flash в 2026 году: $0,00225). Batch и Flex вдвое дешевле, Priority в 1,8 раза дороже. OpenRouter ставит тот же тариф за токен без наценки; поднимет ли он цену 1 января, неизвестно.
- **Стоимость после запуска.** В ответе `usage` (`total_input_tokens`, `output_tokens_by_modality[]` с модальностью `audio`): секунды = аудиотокены / 25. У framy для картинок и видео такой же разбор уже есть. Примера `usage` именно для TTS в документации нет.
- **Голоса.** 30 готовых (Zephyr, Puck, Charon, Kore, Fenrir, Leda, Orus, Aoede, Callirrhoe, Autonoe, Enceladus, Iapetus, Umbriel, Algieba, Despina, Erinome, Algenib, Rasalgethi, Laomedeia, Achernar, Alnilam, Schedar, Gacrux, Pulcherrima, Achird, Zubenelgenubi, Vindemiatrix, Sadachbia, Sadaltager, Sulafat) с описанием в одно слово. Расширенная библиотека (`GET /v1beta/voices` с фильтрами `language_code`, `gender`, `accent`, `pitch`, `type`, `search`) по данным справочника доступна по ключу; число голосов: «сотни» по руководству, «150+» по журналу изменений.
- **Языки.** Определяются по тексту; 130+ у Flash, 100+ у Flash-Lite. Украинского в таблице нет; владелец проверил, что он работает (см. находку 8).
- **Теги и стиль.** Свободный `style` на реплику («whispered urgently»); английские теги в угловых скобках (`<laugh>`, `<sigh>`, `<short pause>`, `<long pause>` и др.); `|oh really?|` как реплика слушателя. Поля скорости, высоты, seed нет: темп через `style`. `text_normalization`: `auto` / `enabled` / `disabled`.
- **Несколько говорящих.** До двух, только готовые голоса. Свои голоса склеивать из отдельных запросов (просить `audio/l16`, чтобы не тащить 44-байтные заголовки WAV).
- **Клонирование (AI Studio, платный уровень).** Нужны два клипа одного взрослого человека: `source_audio` 10–30 с чистой речи и `consent_audio`, где он дословно читает фразу согласия на одном из 30 языков (русская есть; украинской и белорусской нет). Синтетическое аудио и аудио с водяными знаками SynthID/C2PA отклоняются. Два режима: хранимый (`store: true`, `voice_...`, до 200 на проект, жизнь год от последнего использования) и без хранения (`store: false`, `voicekey_...` на 7 дней, потом создаётся заново теми же клипами). Справочник говорит «по умолчанию false», руководство «по умолчанию хранится»: всегда передавать `store` явно. Цена создания не опубликована. Весь звук с водяным знаком SynthID.
- **Дизайн и ремикс голоса.** `type: prompted` по описанию (1–2 предложения; по картинке нельзя); ремикс (с 4 ноября 2026) правит готовый голос текстом. Создание возвращает `sample_audio` (WAV).
- **Образцы.** Для готовых и библиотечных голосов в API образца нет: поле `sample_audio` заполняется только для голосов, созданных по описанию. Прослушивание есть в веб-интерфейсе AI Studio.
- **Через OpenRouter недоступно:** дизайн, клонирование, ремикс, библиотека (только 30 имён), формат с частотой, `mulaw`/`alaw`, потоковые тарифы.
- Сопоставление с кодом framy: тот же `x-goog-api-key` и тот же объект `usage`, но вход обёрнут в `user_input`, а в `generationConfig` нужен `speech_config`; `responseFormat` не знает `sample_rate`; разбор ответа знает только картинки и видео.

---

## 3. SpaceXSI: голос

Подробно: [voice/spacexsi.md](voice/spacexsi.md) (там же картинки и видео).

- `POST https://api.x.ai/v1/tts`, без поля `model` (тариф `grok-tts`). Тело: `text` до 60 000 символов, `voice_id` (по умолчанию `eve`), `language` (обязателен: `auto` или тег из 20: en ar-EG ar-SA ar-AE bn zh fr de hi id it ja ko pt-BR pt-PT ru es-MX es-ES tr vi), `output_format` (`mp3`, `wav`, `pcm`, `mulaw`, `alaw`; частоты 8000–48000; mp3 32–192 кбит/с), `speed` 0,7–1,5, `text_normalization`, `with_timestamps`, `replace` (словарь произношений). Любой голос говорит на любом языке. Ответ: сырые байты, при `with_timestamps` JSON.
- Теги: 14 вставных (`[pause]`, `[laugh]`, `[sigh]` и др.) и 12 парных (`<soft>`, `<whisper>`, `<slow>`, `<singing>` и др.). Полей стиля, высоты, seed нет.
- **Цена:** $15 за 1M символов ($0,000015 за символ), ровно как `x-ai/grok-voice-tts-1.0` в OpenRouter. `usage.cost_in_usd_ticks` у TTS нет: считать символы × цена как оценку; учитываются ли теги и руны или байты, не сказано. Ключ проверяется без трат: `GET /v1/api-key` (права `acls`) и `GET /v1/me`.
- **Голоса:** 28 на странице документации (26 в примере справочника: нет `aurora` и `liora`), пятёрка исходных (`ara`, `eve`, `leo`, `rex`, `sal`, переучены в июле 2026) и 23 новых, описание в строку, пола в API нет. `GET /v1/tts/voices` отдаёт только `voice_id`, `name`, `language`; живой запрос без ключа дал 504, список с сервера не подтверждён. Через OpenRouter у Grok 5 голосов (eve, ara, rex, sal, leo), `speed` 0,7–1,5, `mp3` или `pcm`, язык через `provider.options.xai.language` (те же 20), клонирования нет.
- **Образцы:** статические файлы `https://docs.grok.com/assets/audio/voice_<id>.mp3` для всех 28 голосов (5 проверены, 200 `audio/mpeg`); файлы страницы документации, не контракт API. Образцы тегов: `https://data.x.ai/audio-samples/tts-tag-<name>.mp3`.
- **Клонирование:** создание голоса по API только у Enterprise-команд (403 иначе). Обычному человеку остаётся создать голос в консоли (бесплатно, до 30 на команду, клип до 120 с, рекомендуется 90–120 с, только США кроме Иллинойса), скопировать `voice_id` (8 строчных букв и цифр) и вставить в framy; проверка `GET /v1/custom-voices/{id}`. Расшифровки нет. Требования согласия в API-документации не найдено; в условиях [НЕ ПРОВЕРЕНО].
- Лимиты: таймаут запроса 15 минут, 50 запросов в секунду и 100 одновременных сессий на уровне 0. Есть потоковый WebSocket, framy он не нужен. Звук с неслышным водяным знаком AudioSeal. Запросы хранятся 30 дней для проверки злоупотреблений; ZDR отключает Files.
- Вебхуков нет, ждать только опросом (для картинок и видео). Для TTS ответ синхронный.

---

## 4. По производителям

Для каждого: модели и статус, цена, голоса, языки (ru/uk/be), клонирование, образцы. Подробности, источники и поля запроса в отчёте файла, указанного в заголовке.

### 4.1 ElevenLabs ([voice/elevenlabs.md](voice/elevenlabs.md))

- **Модели (все девять есть в OpenRouter):** `eleven_v4`, `eleven_v4_turbo` актуальные; `eleven_flash_v2_5`, `eleven_flash_v2` (только английский) актуальные дешёвые; `eleven_v3`, `eleven_v3_conversational`, `eleven_multilingual_v2` «предыдущее поколение» (v4 назван преемником, дат нет); `eleven_turbo_v2_5` и `eleven_turbo_v2` в списке deprecated, замена Flash, дат закрытия нет.
- **Цена за 1M символов, одинакова у производителя и в OpenRouter:** $80 (v4, v3, multilingual v2); $40 (v4 Turbo, v3 Conversational, Flash, Turbo).
- **Голоса:** 21 (george, sarah, adam, alice, bella, bill, brian, callum, charlie, chris, daniel, eric, harry, jessica, laura, liam, lily, matilda, river, roger, will), все premade «Default voices». **Они исчезают 31 декабря 2026.** Ключ без авторизации у `GET https://api.elevenlabs.io/v1/voices` отдаёт ровно эти 21 с `labels` (пол, возраст, акцент, назначение) и описанием. У производителя ещё 10 000+ голосов библиотеки; через OpenRouter они недоступны (принимает ли он сырые id, [НЕ ПРОВЕРЕНО]).
- **Языки:** v4 90+, v3 70+, multilingual v2 29, flash v2.5 32. Есть ли украинский и белорусский в этих списках, в отчёте не выписано [НЕ ПРОВЕРЕНО]; русский входит в большие списки. Язык по тексту или `provider.options.elevenlabs.language_code`.
- **Поля:** через OpenRouter `voice`, `response_format` (`mp3`, `pcm`), `speed` 0,7–1,2 (у v4 и v4 Turbo поля нет: у v4 нет и ползунков, и SSML). Теги `[laughs]`, `[whispers]` и свободные в квадратных скобках работают у v4, v3, v3 Conversational.
- **Клонирование:** через OpenRouter нет (флаг `false` у всех, проверено четыре из девяти, остальные по форме). У производителя Instant Voice Clone (`POST /v1/voices/add`, хранимый голос, платный план) и Voice Design; для framy нужен был бы четвёртый провайдер.
- **Образцы:** да, `preview_url` в ответе того же ключа-свободного `/v1/voices` (7 проверены, 200). Два вида ссылок: статические на `storage.googleapis.com` (отдаются как `text/plain`, тип выставлять самим) и подписанные `api.us.elevenlabs.io/.../previews/audio?payload=...` (могут устареть).
- Расхождение: v4 лимит 10 000 символов (OpenRouter) против 100 000 (производитель с 1 декабря, страница цен ещё пишет 10 000).

### 4.2 Google (Gemini TTS): раздел 2 выше, [voice/google.md](voice/google.md)

В OpenRouter: `google/gemini-3.8-flash-tts`, `gemini-3.8-flash-lite-tts` (endpoint'ы google-ai-studio и google-vertex/global, версия `-20260922`), старые `gemini-3.1-flash-tts-preview`, `gemini-2.5-flash-tts`, `gemini-2.5-pro-tts` (только Vertex, `expiration_date` пуст, но закроются 18 декабря). Цены за токен: 3.8 Flash $0,50 / $9; Flash-Lite $0,50 / $6; 3.1 preview и 2.5 Pro $1 / $20; 2.5 Flash $0,50 / $10.

### 4.3 Microsoft MAI-Voice ([voice/microsoft.md](voice/microsoft.md))

- **Модели:** `mai-voice-2.1` и `mai-voice-2.1-flash` актуальные (в Azure статус Preview, SLA нет, релиз 1 октября 2026); `mai-voice-2` и `-2-flash` устарели, у OpenRouter `expiration_date` 2026-12-31, уведомления Microsoft о закрытии не найдено.
- **Цена:** 2.1 $22 за 1M символов, 2.1-Flash $15; в Azure так же.
- **Голоса:** 97 в 28 локалях, 23 языка (50 мужских, 47 женских); в 2 и 2-Flash через OpenRouter только 4. Голоса `Grant` и `Harper` есть на каждом языке; именные (Klaus, Mia, Isla, Ethan, Olivia, Marc, Soleil, Dhruv, Kavya, Priya, Alejo, Valeria, Luca, Rosa и др.) несут большой набор эмоций (через SSML `mstts:express-as`, из OpenRouter не достать).
- **Языки:** русские четыре голоса (`ru-RU-Grant`, `Harper`, `Lev`, `Masha`). Украинского и белорусского нет.
- **Поля через OpenRouter:** `voice`, `response_format` (`mp3`, `pcm`), `speed` 0,5–2. SSML, стили и выбор формата недоступны. Лимит около 45 с речи на генерацию с разбиением длинного текста.
- **Клонирование:** у Azure Personal Voice с Limited Access и записью согласия (мгновенный клон 5–60 с, хранимый голос); через OpenRouter нет. Для самообслуживания недостижимо.
- **Образцов нет** без ключа (песочница Foundry, страница microsoft.ai только после входа); полный набор из 97 по 100 символов стоит около $0,21.

### 4.4 Fish Audio ([voice/fish-audio.md](voice/fish-audio.md))

- **Модели:** `s3-pro` самая новая у Fish (преемник S2.1-Pro; релиз 2 декабря 2026 по changelog Fish, 30 ноября по `created` в OpenRouter). В OpenRouter на 4 декабря 2026 есть только `fish-audio/s3-pro:free` (в `/models`, не в `/audio/speech/models`, без схемы параметров); платный `fish-audio/s3-pro` без endpoint'ов (2 декабря здесь стояло «в OpenRouter её нет»). `drama-3` актуальная (выразительная ветка, не замена); `s2.1-pro` у Fish legacy, обслуживается и остаётся моделью по умолчанию для запросов без заголовка `model`; `s2-pro` legacy; `s1` deprecated, закрывается 31 декабря 2026; `s2.1-pro-free` заменён у Fish на `s3-pro-free` и остаётся бесплатным псевдонимом.
- **Цена:** $15 за 1M UTF-8 байт (s2.1-pro, s2-pro, s1, s3-pro у Fish; через OpenRouter S3 Pro бесплатна, `s3-pro-free` $0 при fair use и без `latency: low`); `drama-3`: $50 за 1M, промо $10 до 14 декабря 2026 08:00 UTC (OpenRouter показывает $10). Кириллица занимает два байта, русский дороже вдвое за символ; теги в скобках и метки говорящих тоже считаются.
- **Голоса:** списка нет, `voice` в OpenRouter «unknown». Голоса берутся из библиотеки Fish `GET https://api.fish.audio/model` (без ключа), в OpenRouter id голоса идёт в `voice`; что OpenRouter пересылает его как `reference_id`, не проверено. В окне запроса видно максимум 1000 голосов; с `licensed=true` 455. Библиотека пользовательская, бывают и грубые голоса.
- **Языки:** s2.1-pro 83, s2-pro 80+, s1 13, S3 Pro 68; у `drama-3` «80+». Русский Tier 1, украинский Tier 3, белорусского в списке S3 Pro нет (в списке S2 Tier 3 он есть). Румынский, венгерский, финский, норвежский, болгарский у S3 Pro Tier 4 (на 4 декабря 2026).
- **Поля:** через OpenRouter `mp3`/`pcm`, `speed` 0,5–2, `instructions` как `[скобки]`, реплики несколькими голосами. Теги `[whisper]`, `<soft>` и т. п.
- **Клонирование:** через OpenRouter `s2.1-pro`, `drama-3` и `s3-pro:free`, один клип; у `s2-pro` и `s1` флаг был `false`, на 4 декабря 2026 стал `true`. Бесплатный запуск `s3-pro:free` 4 декабря принял один клон-клип. Транскрипт клипа можно прислать. Fish напрямую: хранимый голос (`POST /model`, бесплатно) и мгновенный по `references` (msgpack, нужна расшифровка). Согласие только политикой, поля нет.
- **Образцы:** да, MP3 в ответе библиотеки (`samples[].audio` на `platform.r2.fish.audio`), без ключа.

### 4.5 Mistral Voxtral ([voice/mistral.md](voice/mistral.md))

- **Модели:** `voxtral-mini-tts-3-0` актуальная (статус Public Preview; в OpenRouter один endpoint `mistral/zdr` на 4 декабря 2026); `voxtral-mini-tts-2603` deprecated с 31 октября 2026, преемник 3.0, закрывается 30 апреля 2027 (список моделей Mistral, 4 декабря 2026). Более крупной модели нет.
- **Цена:** $13 за 1M символов (3.0), 2603 $16 в OpenRouter.
- **Голоса:** 66 в 3.0: 36 новых (`voice_NNNN`) и 30 прежних (Paul, Jane, Oliver, Marie с эмоциями), 2603 принимает те же 30.
- **Языки:** 35 по тексту руководства, готовые голоса в 22; язык задаётся голосом. Русский: Tatiana (`voice_3132`), украинский: Taras (`voice_3140`). Белорусского голоса нет.
- **Поля через OpenRouter:** `voice`, `response_format` (`mp3`, `pcm`); скорости нет, инструкций нет. Теги в тексте `[emotion=happy]`, `[pace=slow]` (34 эмоции) пересылаются как текст. Напрямую ещё `expressiveness` 1–5, `phoneme_hints`, форматы flac/opus/wav.
- **Клонирование:** у Mistral есть (`ref_audio` без хранения или сохранённый голос), через OpenRouter нет (`supports_voice_cloning: false`).
- **Образцы:** 37 статических файлов на docs.mistral.ai для 36 голосов (у Mei два), для 30 прежних образцов нет. Список в [voice/mistral.md](voice/mistral.md).

### 4.6 HeyGen ([voice/heygen.md](voice/heygen.md))

- **Модели:** `heygen-voice-1`, `heygen-voice-1-turbo`, `heygen-voice-1-turbo:free` (у HeyGen `-turbo-free`) актуальные, уведомлений о закрытии нет. Речь в речь `heygen-voice-sts-0` есть только у HeyGen.
- **Цена:** в OpenRouter $15 за 1M символов (Voice 1) и $4 (Turbo), у HeyGen $30 и $15.
- **Голоса:** в OpenRouter 10 имён (nadine, tabitha, bram, gareth, noelle, meredith, sabrina, lucian, weston, vincent) без пола и языка. У HeyGen публичная библиотека с фильтрами по языку, полу, возрасту (по ключу).
- **Языки:** 39 кодов, среди них ru, uk, be. Теги в тексте: 201 тег в списке производителя (эмоции, звуки, паузы).
- **Поля через OpenRouter:** только `pcm` (44,1 кГц моно), `provider.options.heygen.language` (базовый ISO 639-1), без `speed`, `seed`, `expressiveness_boost`.
- **Клонирование:** через OpenRouter, один клип WAV или MP3 (используются первые 3 минуты), можно одну картинку сцены: голос принимает акустику места. Без клипа картинка не принимается (400). Расшифровка не нужна. У HeyGen напрямую ещё хранимые голоса и дизайн по тексту. Согласия в API нет: framy просит подтверждение сам.
- **Образцы:** `preview_audio_url` по ключу HeyGen (WAV, около 15 с); публичные образцы на страницах для четырёх голосов, из них nadine и vincent есть в OpenRouter.

### 4.7 ByteDance Seed ([voice/bytedance.md](voice/bytedance.md))

- **Модели:** `bytedance-seed/seed-tts-3-0` актуальная (BytePlus `dola-seed-tts-3.0`); `bytedance-seed/seed-audio-1-0` у производителя устарела ради Seed Audio 1.5 (`dola-seed-audio-1-5-261128`); Seed Audio 1.5 есть в OpenRouter с 2 декабря 2026 (`bytedance-seed/seed-audio-1-5`, $0,0025 за секунду, клонирование и референсы как у 1.0, видео-вход). 1.0 «остаётся доступна», дата закрытия не опубликована.
- **Цена:** Seed TTS 3.0 $20 за 1M символов; Seed Audio 1.0 $0,15 в минуту, то есть $0,0025 за секунду готового аудио (в OpenRouter так же).
- **Голоса Seed TTS 3.0:** у производителя 512, в OpenRouter 502 (18 с производителя нет в OpenRouter, 8 из OpenRouter нет у производителя; среди них пять с именами реальных людей). Id вида `multi_<пол>_<имя>_v3_uranus_bigtts`, имён и описаний через OpenRouter нет: брать из [voice/data/seed-tts-3-0-voices.csv](voice/data/seed-tts-3-0-voices.csv) (совпадает по id в 494 случаях). Русских голосов 17, украинских и белорусских нет.
- **Языки:** 100+ языков и диалектов, в том числе ru, uk, be; любой голос говорит на всех, но в документации есть противоречие («при неподдерживаемом языке синтез может упасть»), домашний язык безопаснее. Теги в квадратных скобках (82, на английском).
- **Seed Audio 1.0:** до 3 клипов по 30 с или одна картинка (голос по картинке), метки `@Audio1..3` в тексте, до 3000 символов и 120 с, звуки и окружение по описанию; языков в списке производителя около 20, русский есть.
- **Клонирование:** Seed Audio 1.0 через OpenRouter (клипы без хранения). Seed TTS 3.0 у производителя через хранимый голос (`voice_clone`, 10–60 с), через OpenRouter нет.
- **Образцы:** на странице списка голосов у каждого из 512 один файл WAV; 222 по статическим ссылкам, 290 по подписанным (срок до 2029 года). В `.csv` ссылки уже собраны.
- Политика: приложение должно подтвердить права на вход (commitment statement); голоса с именами реальных людей и персонажей скрыть.

### 4.8 Deepgram ([voice/deepgram.md](voice/deepgram.md))

- **Модели:** `flux-tts` актуальная («рекомендована для всех новых сборок»), `aura-2` прежнее поколение без даты закрытия и без преемника; Aura-1 есть только у Deepgram.
- **Цена за 1M символов:** Flux $45, Aura-2 $30 (в OpenRouter так же). Акция Deepgram «$1 на $1» до 31 декабря 2026 действует только у них самих [НЕ ПРОВЕРЕНО для OpenRouter].
- **Голоса:** у Deepgram Flux 230 в 42 языках; в OpenRouter на 2 декабря было 36 английских, на 4 декабря 2026 149 в 10 языках (en 36, es 19, pt 18, hi 14, nl 13, de 13, fr 12, it 11, ru 9, ja 4; английские: alexis, bree, brittany, brooke, elise, haley, hannah, heather, kelsey, meghan, paige, sienna, bruce, cliff, cole, donovan, drew, marcus, miles, wade, wes, colin, conor, jack, kit, rufus, sean, tanner, gemma, maeve, sharon, kai, marcelo, meena, priya, naveen). Aura-2: 90 в обоих местах, 7 языков.
- **Языки:** русский (9 голосов) и украинский (2, ранний доступ без нормализации текста) есть у Flux напрямую; Aura-2 русского нет; белорусского нет. Через OpenRouter на 4 декабря 2026 русский доступен (9 голосов `flux-*-ru`), украинского нет (ни одного `-uk` среди 149 голосов); на 2 декабря было недоступно оба.
- **Поля через OpenRouter:** `voice`, `response_format` (`mp3`, `pcm`), `speed` (Flux 0,5–1,5; Aura-2 0,7–1,5). Эмоциональных тегов и инструкций нет.
- **Клонирование:** нет ни у Deepgram, ни в OpenRouter.
- **Образцы:** Aura-2 88 из 90 голосов в виде WAV на `static.deepgram.com/examples/`, ссылки со страницы документации (английские `Aura-2-<имя>.wav`, остальные с префиксом языка). Для Flux образцов нет (только онлайн-песочница).

### 4.9 Alibaba Qwen ([voice/alibaba-qwen.md](voice/alibaba-qwen.md))

- **Модели:** `qwen-audio-3.1-tts-plus` и `-flash` самые новые; в OpenRouter есть с 2 декабря 2026 (16:19 UTC; Plus 4 голоса, Flash 153, как у производителя). `qwen/qwen-audio-3.0-tts-plus` и `-flash` у производителя устарели (3.0 заменена 3.1, объявления о закрытии нет по списку моделей Alibaba на 4 декабря 2026). `qwen/qwen3-tts-1.7b` (Together): открытые веса Apache-2.0 от января 2026.
- **Цена:** 3.0 flash $15 за 1M символов, 3.0 plus $20, `qwen3-tts-1.7b` $20 (в OpenRouter как у производителя). 3.1-plus $0,30 за 10 000 символов; 3.1-flash считается токенами ($0,23 за 1M входных, $1,87 за 1M выходных).
- **Голоса:** в OpenRouter у 3.0 flash 2 из 11 (`loongjohn`, `longanhuan_v3.6`), у plus 2 (`longanlingxin`, `longanlufeng`), у `qwen3-tts-1.7b` 9 (vivian, serena, uncle_fu, dylan, eric, ryan, aiden, ono_anna, sohee). У 3.1-flash около 153 голосов, из них русский (`qwen-audio-3.1-tts-flash-veter_ru`), украинский (`...-zoria_uk`) и белорусский (`...-zorka_be`) системные голоса.
- **Языки:** 3.0 только китайский и английский; `qwen3-tts-1.7b` 10 языков, русский есть, украинского нет. Украинский и белорусский только у 3.1-flash.
- **Клонирование:** у Alibaba хранимый голос на 10–60 с клипа (бесплатно, 1000 на аккаунт, привязан к модели), плюс голос по описанию (3.1); через OpenRouter у Qwen-Audio флаг `false`. `qwen3-tts-1.7b`: флаг `true`, один клип, но у Together в публичных доках клонирования нет: помечать «экспериментально».
- **Образцы:** WAV на страницах документации Alibaba (публичные, без ключа). Голоса 3.1 собраны в [voice/data/qwen-voices.json](voice/data/qwen-voices.json); образцы голосов 3.0 из OpenRouter (`loongjohn`, `longanhuan_v3.6`, `longanlingxin`, `longanlufeng`) лежат на `help-static-aliyun-doc.aliyuncs.com` и ещё не собраны (задача образцов, #115). У `qwen3-tts-1.7b` образцов нет. Права на раздачу копий [НЕ ПРОВЕРЕНО].
- Прямой доступ требует `WorkspaceId` в хосте и региональный ключ.

### 4.10 Speechify ([voice/speechify.md](voice/speechify.md))

- **Модели:** `simba-3.5` актуальная, в OpenRouter одна `speechify/simba-3.5` (с 11 ноября). Напрямую ещё `simba-3.2` (английский, дешевле), `simba-3.0` (по умолчанию), диалоговая `simba-dialogue-1.0` (документации нет). Simba 1.6 снята 2026-09-21; с 21 ноября её id обслуживаются и тарифицируются как 3.5.
- **Цена:** OpenRouter на 4 декабря 2026 $15 за 1M символов (`0.000015`, скидки нет; 2 декабря было $11,25 со скидкой 25%), у Speechify 3.5 $15/12/10 по тарифам.
- **Голоса:** в OpenRouter 20 (geffen_32, alec, alfonso, alicia, alton, amon, ankit, anthony, archie, arun, beatrice_32, belinda, benjamin, bertha, beth, beverly, brenda, bridget, bwyneth, byronagent), пол и язык известны только у двух. Родных русских и украинских голосов (tikhon, savva, vasilisa, zoriana, ostapp, yarema, lesia) в OpenRouter нет: русский там это английский голос с акцентом при `provider.options.speechify.language`.
- **Языки:** 48, среди них ru, uk, be (отдельных белорусских голосов нет).
- **Поля через OpenRouter:** `voice`, `mp3`/`pcm`, `speed` 0,5–2, `language`. Эмоций, тегов, диалога нет.
- **Клонирование:** только у Speechify напрямую: клип 10–30 с плюс запись живой фразы согласия и платный план, отказ по региону серверного IP. Через OpenRouter нет.
- **Образцы:** поле `preview_audio` в `GET /v1/voices` (по ключу).

### 4.11 AssemblyAI ([voice/assemblyai.md](voice/assemblyai.md))

`assemblyai-tts-1` (запуск 27 октября 2026), единственная модель, $15 за 1M символов, 20 голосов в OpenRouter, 6 языков (английский, испанский, немецкий, итальянский, португальский, французский), без ru/uk/be, без клонирования, без образцов в API. Решение владельца 2 декабря: скрыть. Решение 4 декабря: framy предлагает все модели OpenRouter, модель больше не скрыта.

### 4.12 MiniMax ([voice/minimax.md](voice/minimax.md))

`speech-2.8-hd` ($100 за 1M символов) и `speech-2.8-turbo` ($60) актуальные у производителя (с 23 января 2026). В OpenRouter 2 декабря без живых endpoint'ов (404); на 4 декабря 2026 endpoint живой (Minimax, status 0, 45 английских голосов, принимается произвольный id голоса MiniMax; как OpenRouter передаёт язык и эмоции, не проверено). У производителя 332 системных голоса и русский, украинский в списке 40 языков `language_boost`; клонирование по хранимому голосу с проверкой личности. Решение владельца 2 декабря: скрыть. Решение 4 декабря: показывать, как все модели OpenRouter; цена в 2–6 раз выше Gemini 3.8, Voxtral 3 и MAI 2.1.

### 4.13 Открытые веса: Kokoro, Orpheus, CSM ([voice/open-weight.md](voice/open-weight.md))

- `hexgrad/kokoro-82m`: открытые веса (Apache-2.0, v1.0 январь 2025), 54 голоса в 8 языках, **русского и украинского нет**. $0,99 за 1M символов у DeepInfra, $4 у Together; без закрепления хоста запрос может уйти на Together (в 4 раза дороже), и `speed` у Together не принимается. Образец у производителя один (`af_heart`). Клонирования нет. Вывод: самый дешёвый, закрепить на DeepInfra.
- `canopylabs/orpheus-3b-0.1-ft`: устарела (преемник Orpheus v1 проприетарный и не в OpenRouter), английский, $7 (DeepInfra) / $15 (Together), 8 голосов (у DeepInfra 7, нет `zoe`). С 4 декабря 2026 не скрыта (решение владельца), помечена как устаревшая.
- `sesame/csm-1b`: базовая модель без именных голосов, английский, $7, в OpenRouter клонирование недоступно. С 4 декабря 2026 не скрыта (решение владельца).

---

## 5. Согласованный состав (решение владельца от 2 декабря 2026)

Правило: предлагаем самую новую модель, до которой дотягиваемся. Старые доступны как устаревшие (в семействе поле `outdated` считается само) или как отмирающие (overlay `deprecated` с `shuts_down` и `successor`, если производитель назвал дату); закрытие в пределах 14 дней скрывает модель сама.

**Где и у кого.** Голос есть на сайте, в Mini App и в CLI; бот и чаты Telegram его не предлагают. Провайдеры голоса: OpenRouter, AI Studio и SpaceXSI. SpaceXSI (бывший xAI, API `api.x.ai`) становится четвёртым прямым провайдером рядом с OpenRouter, OpenAI и AI Studio, для картинок, видео и голоса; в интерфейсе он называется SpaceXSI, знак `internal/web/app/logos/xai.svg`. У каждого производителя свой знак; у открытой модели без знака производителя знак Hugging Face; у Meta Muse Image (`meta/muse-image`) знака пока нет, его нужно поставить.

**Голос через OpenRouter:**

| Производитель | Актуальные модели | Примечание |
|:--|:--|:--|
| ElevenLabs | `eleven-v4`, `eleven-v4-turbo`, `eleven-flash-v2.5`, `eleven-flash-v2` | `flash-v2` только английский |
| Google | `gemini-3.8-flash-tts`, `gemini-3.8-flash-lite-tts` | то же напрямую в AI Studio; цены вырастут 1 января 2027 |
| Microsoft | `mai-voice-2.1`, `mai-voice-2.1-flash` | |
| Fish Audio | `drama-3`, `s2.1-pro`, `s3-pro:free` (только бесплатный) | S3 Pro через OpenRouter только как `fish-audio/s3-pro:free`, на 4 декабря 2026. Fish считает UTF-8 байты: кириллица вдвое дороже; `drama-3` $10 до 14 декабря, потом $50 |
| Mistral | `voxtral-mini-tts-3-0` | |
| HeyGen | `heygen-voice-1`, `heygen-voice-1-turbo`, `heygen-voice-1-turbo:free` | |
| ByteDance Seed | `seed-tts-3-0`, `seed-audio-1-0` | в `seed-tts-3-0` скрыть пять голосов с именами реальных людей; Seed Audio 1.5 с 2 декабря 2026 есть и в OpenRouter (на 4 декабря в списке framy её нет, если overlay не обновлён) |
| Deepgram | `flux-tts` | в OpenRouter 149 голосов на 10 языках, русский есть (4 декабря 2026) |
| Alibaba | `qwen3-tts-1.7b`, `qwen-audio-3.0-tts-flash`, `qwen-audio-3.0-tts-plus` | 3.1 Plus и Flash есть в OpenRouter с 2 декабря 2026 |
| Speechify | `simba-3.5` | |
| SpaceXSI | `x-ai/grok-voice-tts-1.0` и прямое предложение | одна модель, два предложения, склеиваются в overlay |
| Открытые веса | `hexgrad/kokoro-82m` | закрепить на DeepInfra (Together берёт вчетверо больше) |

**Устарели, но доступны:** ElevenLabs `v3`, `v3-conversational`, `multilingual-v2` (прежнее поколение); Deepgram `aura-2`; Fish `s2-pro`.

**Отмирают (`deprecated`):** ElevenLabs `turbo-v2` и `turbo-v2.5` (преемники flash-v2.5 / flash-v2); `gemini-3.1-flash-tts-preview`, `gemini-2.5-flash-tts`, `gemini-2.5-pro-tts` (18 декабря 2026, преемник 3.8); `mai-voice-2` и `-2-flash` (31 декабря 2026, преемник 2.1); Fish `s1` (31 декабря 2026; Fish после этой даты обслуживает запросы `s1` как `s3-pro`, на 4 декабря 2026; преемник в overlay s2.1-pro); `voxtral-mini-tts-2603` (deprecated с 31 октября, закрывается 30 апреля 2027, преемник 3.0).

**Скрыты (на 4 декабря 2026):** только `fish-audio/s2.1-pro-free:free`: у Fish это псевдоним `s3-pro-free`, дубликат S3 Pro free. Решением владельца от 4 декабря framy поддерживает все модели OpenRouter, поэтому MiniMax Speech 2.8, AssemblyAI TTS 1, Orpheus 3B 0.1 и Sesame CSM 1B больше не скрыты. До этого (2 декабря) были скрыты ещё они: `assemblyai-tts-1` (6 языков), `minimax speech-2.8` (тогда без живого endpoint'а), `canopylabs/orpheus-3b-0.1-ft`, `sesame/csm-1b`.

**Не OpenAI:** `tts-1`, `tts-1-hd` и `gpt-4o-mini-tts` (все версии) закрываются 6 января 2027, замена `gpt-realtime-2.1-mini` (developers.openai.com/api/docs/deprecations, 4 декабря 2026).

**Остальные прямые API** (ElevenLabs, Fish, Mistral, MiniMax, Speechify, Alibaba, BytePlus, Deepgram) сейчас не добавляются: позже. Условие «когда модель появится в OpenRouter» выполнено для MiniMax, Qwen-Audio 3.1, Seed Audio 1.5 и бесплатной S3 Pro; проверено 4 декабря 2026.

---

## 6. Где достижимо клонирование

Решение владельца: клонирование выходит сразу, на сайте и в CLI; везде человек подтверждает, что голос его или у него есть разрешение (галочка), сверх того, что требует провайдер.

| Путь | Что нужно | Хранение |
|:--|:--|:--|
| OpenRouter `input_references` | HeyGen Voice 1 и 1 Turbo: один клип, по желанию картинка сцены; Fish S2.1 Pro и Drama 3: один клип; Seed Audio 1.0: до трёх клипов (`@Audio1..3`) или одна картинка; Qwen3-TTS 1.7B: один клип (экспериментально) | нет, клип уходит в каждом запросе |
| AI Studio (Gemini 3.8) | клип 10–30 с и запись согласия фиксированной фразы; платный уровень | хранимый `voice_...` (год от последнего использования, 200 на проект) или `voicekey_...` на 7 дней |
| SpaceXSI | человек сам создаёт голос в консоли (бесплатно, до 30, только США без Иллинойса) и вставляет `voice_id`; создание по API только у Enterprise | хранится у SpaceXSI |

Через OpenRouter клонирования нет у ElevenLabs, Mistral, MAI, Speechify, Grok, Deepgram, Gemini, Alibaba Qwen-Audio и Seed TTS 3.0. Напрямую оно есть у ElevenLabs, Mistral, Speechify, Alibaba, BytePlus, Fish и Microsoft (последний с одобрением доступа), но эти прямые API сейчас не подключаются.

---

## 7. Языки русский, украинский, белорусский

| Модель | ru | uk | be |
|:--|:--|:--|:--|
| Gemini 3.8 (по тексту) | да | работает (владелец), в таблице Google нет | в таблице есть |
| HeyGen Voice 1 | да | да | да |
| Fish s2.1-pro / drama-3 (S3 Pro через OpenRouter только `:free`) | да (S3 Pro: Tier 1) | S3 Pro: Tier 3 | в списке S2 Tier 3; в S3 Pro нет |
| ByteDance Seed TTS 3.0 | да (17 голосов) | в списке языков, своих голосов нет | в списке языков, своих голосов нет |
| Seed Audio 1.0 | да | в списке API нет | нет |
| Mistral Voxtral 3.0 | да (Tatiana) | да (Taras) | нет |
| Microsoft MAI 2.1 | да (4 голоса) | нет | нет |
| ElevenLabs v4 | да | не выписано в отчёте | не выписано |
| Qwen3-TTS 1.7B | да | нет | нет |
| Qwen-Audio 3.0 (OpenRouter) | нет | нет | нет |
| Speechify Simba 3.5 | да, английский голос с акцентом | да, так же | да, так же |
| SpaceXSI Grok | да | не в списке (работает «с разной точностью») | не в списке |
| Deepgram Flux (у OpenRouter, 4 декабря 2026) | да (9 голосов) | нет | нет |
| Kokoro | нет | нет | нет |

Правило из документации Seed и Speechify: голос с родным языком звучит лучше, чужой оставляет акцент.

---

## 8. Откуда берутся образцы голосов

Образцы показываются в выборе голоса и выдаются CLI. framy держит их в R2 и отдаёт сам (решение владельца). OpenRouter образцов не даёт.

| Источник | Что публично |
|:--|:--|
| ElevenLabs | `preview_url` в `GET /v1/voices` без ключа, 21 голос |
| Fish | `samples[].audio` в `GET /model` без ключа |
| SpaceXSI | `docs.grok.com/assets/audio/voice_<id>.mp3` (28 голосов); теги `data.x.ai/audio-samples/tts-tag-<name>.mp3` |
| Mistral | 37 файлов `docs.mistral.ai/audio/voxtral-3/voices/...` (для 30 прежних голосов нет) |
| Seed TTS 3.0 | WAV на странице голосов, все 512 (в `data/seed-tts-3-0-voices.csv`) |
| Qwen-Audio | WAV на страницах документации: 3.1 в `data/qwen-voices.json`, 3.0 ещё собрать |
| Deepgram | `static.deepgram.com/examples/*.wav`, 88 из 90 голосов Aura-2 |
| HeyGen | у API `preview_audio_url` по ключу HeyGen; публичные файлы на странице модели для 4 голосов |
| Speechify | `preview_audio` в `GET /v1/voices` по ключу Speechify |

Все эти адреса это ресурсы страниц документации, а не контракт API: список закреплять в каталоге, 404 считать «образца нет», копии держать в R2. Остальное синтезируется один раз на ключе владельца и только после его «поехали» (по оценке меньше $1 на всё): Google (в API образцов нет), Microsoft (97 голосов около $0,21), Deepgram Flux, Kokoro (около $0,0001 за короткий образец), голоса OpenRouter у HeyGen (кроме четырёх с публичных страниц) и Speechify, Seed Audio, Qwen3-TTS.

---

## 9. Что не проверено

- Реальная стоимость запуска: запись `GET /generation` для речи не наблюдалась (401), задержка и поля неизвестны.
- Какие `provider.options.<слаг>` OpenRouter реально пересылает (кроме `language` у шести провайдеров), пересылается ли `voice` как `reference_id` у Fish, берёт ли он сырые id голосов ElevenLabs, и что `instructions` у Qwen-Audio вообще делает.
- Как OpenRouter поступит с голосами ElevenLabs после 31 декабря и поднимет ли цены Gemini 3.8 1 января.
- Работает ли клонирование в Qwen3-TTS через OpenRouter и нужна ли ему расшифровка.
- Живой список `GET /v1/tts/voices` у SpaceXSI, согласие и условия клонирования у SpaceXSI, стабильность путей к образцам у всех производителей.
- Содержание ключевых списков: `GET /v1beta/voices` у Google (число, пол, язык), `GET /v1/voices` у Speechify, у HeyGen.
- Принимает ли Gemini TTS `audio/mp3` и `audio/ogg_opus`, поле `language` у AI Studio, цена создания голоса.
- Лимиты длины входа и аудио у Mistral, Deepgram Flux, Fish, Qwen-Audio; учёт тегов в оплате у SpaceXSI, Mistral, Fish.
- Работают ли пять голосов с именами реальных людей в Seed TTS 3.0 и по какой лицензии они появились.
- Список языков ElevenLabs v4 на uk и be.
- Качество звука: ничего не прослушано.
