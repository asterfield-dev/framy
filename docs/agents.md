# framy for agents

Written on 1 December 2026, when the owner turned framy toward AI agents. framy becomes a tool an agent uses to make images and videos: a command line program made for agents, `framy`, a skill that teaches it, and an API under both. The site stays the place where a person signs in, connects keys and watches; the bot is a secondary surface.

This is the contract every piece of the work builds on (milestone Agents, issues #63 to #77). The wire types are `internal/agentapi`; the server and the CLI both use them, so a change to the contract is a change there and here together. Marks: **(owner)** is a decision of the owner of 1 December 2026; **Proposal** is open to change in review.

## Why agents

An agent that needs a picture or a clip today has to know a dozen providers, each with its own fields, prices and limits, and OpenRouter alone gives different names to the same idea from model to model. framy already knows the models, their prices before a run, the free allowance and the person's keys. For an agent that knowledge is the product:

| Need of an agent | framy |
|:--|:--|
| Know what exists and what it can do | `framy models` and the model card: every input, field, value, default and price, from data synced every hour |
| One way to say one thing | One vocabulary of fields, the same name for the same idea on every model |
| Not waste the person's money | A price before every run, a dry run, the payer named before and after |
| Long runs | Runs that go on without the agent, one wait for many, a heartbeat under command limits |
| See results without spending context | A contact sheet with every result |

## Decisions of the owner

- The CLI and the skill live in this repository and are released with the server, under the same version **(owner)**.
- The CLI, the skill and everything they print are in English **(owner)**. The prompt the site gives a person to paste into an agent is in the site's sixteen languages.
- Sign-in is `framy login`, confirmed in the browser; sessions are managed in the settings **(owner)**.
- An agent's runs follow the same rules as the person's own: the same free allowance and no separate spending limit **(owner)**.
- The payer is `auto` by default and can be named exactly (`free`, `openrouter`, `openai`, `gemini`); every run says where it was charged and how much **(owner)**.
- Results of the CLI are not delivered to Telegram unless the run asks **(owner)**.
- A contact sheet comes with every result, its frames and density are chosen at the run, and a sheet can be asked for later by hand **(owner)**.
- The agent must know every field of a model before it runs it: the CLI gives the card before the first run **(owner)**; how, below under Inspect before a run.
- Out of scope now **(owner)**: montage in the CLI or the skill, a remote MCP server, audio generation, and the second wave of ideas (named sets of references, a mask, presets, prompt tips, a frame from any moment, projects, public links). A storyboard of shots with dependencies comes later, after a plan of its own.

## Pieces

| Piece | Where | Issue |
|:--|:--|:--|
| This contract | `docs/agents.md`, `internal/agentapi` | #63 |
| Sign-in for devices | `internal/auth`, `internal/web/ratelimit.go`, migration `037` | #65 |
| The site's side of sign-in, sessions in the settings | `internal/web/app` | #66 |
| Fields and model cards | `catalog/fields.yaml`, `internal/catalog`, `internal/agent` | #67 |
| Quote and runs in fields, the payer, one event stream | `internal/agent`, migration `038` | #68 |
| Contact sheets | `internal/media`, `internal/api/sheets.go` | #69 |
| The CLI | `cmd/framy-cli`, `internal/cli` | #70 to #73 |
| The skill | `skill/framy`, embedded in the CLI | #74 |
| Install and updates | `Dockerfile`, `.github/workflows/release.yml`, `internal/web` | #75 |
| Give to your agent, `/agents`, `/llms.txt` | `internal/web/app` | #76 |
| Scenario checks with real agents | `docs/agents-evals.md` | #77 |

Package names are a proposal: `internal/agent` holds the server's agent API (routes, the mapping of fields, cards, the payer), `internal/cli` the CLI's code, and `cmd/framy-cli` builds the binary named `framy`. The CLI may import `internal/agentapi`, the skill it carries (`skill/framy`, which imports nothing) and nothing else of the server.

## Sign-in

A device code flow, so it works where the agent runs: a laptop, a container, a server over SSH, a cloud sandbox. A redirect to `localhost` would fail in all but the first.

1. `framy login` calls `POST /auth/device` with `{client, label}`: the client's name and version (`framy-cli/0.1.0-alpha.12`) and a label the CLI makes from the host and the agent it runs under, if it can tell (`Claude Code on MacBook-Pro`). framy answers `{device_code, user_code, verification_uri, verification_uri_complete, expires_in, interval}`. `device_code` is 32 random bytes in base64url. `user_code` is 8 letters of `agentapi.UserCodeAlphabet` (`BCDFGHJKLMNPQRSTVWXZ`: consonants, so no words and no look-alikes), shown as `KXWP-RTMB`; `verification_uri_complete` is `<SITE_URL>/link?c=KXWP-RTMB`.
2. The CLI prints the link and the code, opens the browser when there is one (not over SSH, and on Linux only with a display; only a page of the server itself), and polls `POST /auth/device/token` with `{device_code}` every `interval` seconds. Until the person answers: 400 `authorization_pending`; polling faster: 400 `slow_down` with the new `interval`, and the CLI waits that long (5 s more when it names none); refused: `access_denied`; past 10 minutes: `expired_token`. These four codes follow RFC 8628 on purpose, and they are always JSON, never the limiter's plain-text 429.

   An agent sees a command's output only when it ends, its command may last two minutes, and the person takes longer, so the CLI keeps the started flow (`login.json` in the cache folder, mode 0600, for the device code is as good as the token once approved) and waits only on a code the person can have seen. With JSON output, a new code ends `framy login` at once: `authorization_pending`, exit 3, `framy login` as the hint, and in `extra` (keys `agentapi.Extra*`) `user_code`, `verification_uri`, `verification_uri_complete`, `expires_at`, `browser` (the CLI opened the link here) and `resumed`. With `resumed: false` the code is new: the agent gives the person the link and the code, then runs `framy login`. With `resumed: true` the person was given it before: the agent runs `framy login` again, and reminds the person when it has run a few times. `framy login` on a kept code waits on it, the whole command within `--timeout` (seconds, 100 by default), and ends the same way when nobody has confirmed it by then. In text on a terminal, the CLI prints the code and waits until it expires. `--no-wait` ends at once in both, and on a kept code first asks the server once, so it signs in when the person has confirmed. The interval counts from the last poll of any `framy login`, and a `slow_down`'s new interval is kept in `login.json` with it. The label names the agent from what each sets in its commands' environment: `CLAUDECODE` (Claude Code), `CODEX_THREAD_ID` or `CODEX_SANDBOX` (Codex), `GEMINI_CLI` (Gemini CLI), `CURSOR_AGENT` (Cursor), else `AI_AGENT`; with none it is `framy CLI on <host>`. A new token replaces the server's old one in the file, and the old one's session is ended.
3. On `/link`, a person signed in sees what the device says of itself (its label and client, plainly marked as the device's own words), the country the request came from beside the country of their own browser (both as `CF-IPCountry` says, with a plain warning when they differ), and the code, and connects it with one press; a person not signed in signs in with Telegram first and comes back to the same page. The page asks the person to check that the code matches the one in their terminal. `GET /api/device/{user_code}` gives the page what to show (`agentapi.DeviceRequest`) and `POST /api/device/{user_code}/approve` or `/deny` answers. A code that is unknown, expired or answered by someone else is 404 to all three, and `GET` is 404 once the code is answered. While the flow waits for the CLI, the same answer sent again by the person who gave it is 204, so a second press is not an error; once the CLI's next poll has taken the token or the refusal, the code is gone and is 404 like any other, so the page reads a 404 after its own answer as done.
4. The next poll returns `{token, token_type: "Bearer", expires_in, user_id}` once. The token is `fy_` and 43 characters of base64url (32 random bytes); a bearer that starts with `fy_` and is 46 characters long (`agentapi.TokenLen`) is a `cli` session, since a site or Mini App token of 43 characters can start with `fy_` too; framy keeps only the SHA-256 of the whole string, prefix included, as for every session.

Rules:

- A device code is good for 10 minutes and one approval. Neither code is stored, only its HMAC-SHA256 under a key the server derives from its Telegram Login client secret, and each is looked up by it. A plain hash of the user code would protect nothing: 20^8 codes are tried in seconds, and whoever read the table could approve someone's pending sign-in into their own account.
- Stacks: the device code's row keeps the stack of the server that made it; approving and polling find it only on the same stack, and the session it makes belongs to that stack, as every session has since migration `032`.
- A session of kind `cli` lasts 90 days from its last use, renewed at most once a day as the site's is (**Proposal**); `expires_in` counts from now. Sign out everywhere and deleting the account end it with the rest.
- Every session gets a public id (a `uuid` with the database's default `gen_random_uuid()`, so a released binary that inserts sessions without it keeps working), a label, the client, and the time of its last use, written at most once an hour per session, so the settings can list and end them one by one.
- Migration `037` widens the CHECK of `session.kind` as AGENTS.md says for a table with rows: `NOT VALID`, and the `-- not additive:` line the migration test asks for.
- The label and the client are each kept to `agentapi.MaxLabel` (64) characters after control and format characters and line and paragraph separators are removed (Unicode Cc, Cf, Zl, Zp: the marks that turn the direction of text, zero-width and tag characters, the soft hyphen, the byte order mark, U+2028 and U+2029), so a label can neither read as another string, carry hidden text nor start a line of its own. The device writes them, so the page never shows them as framy's words.
- Rate limits (`internal/web/ratelimit.go`): starting a flow is a class of its own, 6 a minute by address with a burst of 3, since it is the one route that writes a row for nobody signed in; a start also deletes its stack's sign-ins that expired, and every stack sweeps the rest. Polling is a class of its own keyed by the device code, one request per `interval` with a burst of 2, so logins behind one shared address do not starve each other; polling faster answers `slow_down`. The three `/api/device/{user_code}` routes are a class of their own, 20 a minute by address and 10 a minute by person, so `ClassAuth` and its other routes stay as they are; with 20^8 codes alive for 10 minutes, guessing one stays out of reach.
- `framy logout` calls `POST /auth/logout` with its token (and with `FRAMY_TOKEN`'s), which deletes that session (a test proves it), and deletes the token file whatever the answer; a session the server did not end is a failure that says to end it on the site.
- Nothing of the flow is logged: no code, no token, no label beyond its length.

The token sits in `~/.config/framy/credentials.json` (`%APPDATA%\framy\credentials.json` on Windows, `$XDG_CONFIG_HOME/framy` when that is set, and `~/.config` on macOS too rather than `~/Library`) with mode 0600, or in `FRAMY_TOKEN` for a machine with no home, such as CI, with the spaces and line breaks around it dropped. A token not of framy's form (`fy_` and 43 characters of base64url) is `sign_in` before anything is sent, with `unset FRAMY_TOKEN` as the hint for the variable and `framy login` for the file. The file holds one token per server address (`FRAMY_URL`, `https://framy.ws04.cc` by default), so a token goes only to the server that gave it; the address must be https unless it is this machine. The CLI refuses a token file that others can read, as the server refuses a loose KEK (`credentials_unsafe`, exit 3, with `chmod 600 <file>` as the hint). The OS keychain is not used: an agent's sandbox often has none, and a keychain prompt would stop an agent. What the CLI may lose (the inspect gate's record of the cards shown, a sign-in in progress) sits in `~/.cache/framy` (`%LOCALAPPDATA%\framy`).

### What a token reaches

An agent's token sits in a file that any process of the agent can read, and an agent reads text written by strangers. So a `cli` session reaches only what the CLI needs, the routes of `agentapi.CLIRoutes`:

- the agent API, everything under `/api/agent/v1/`;
- uploads: `POST /api/uploads`, `POST /api/videos/uploads`, `POST /api/videos`, `GET /api/videos/{task}`, `POST /api/files/{id}/last-frame`;
- `POST /auth/logout`.

The CLI sends `Authorization` only on these routes. It never sends it on `POST /auth/device`, `POST /auth/device/token`, `/cli/` or the install scripts (`/install.sh`, `/install.ps1`), which read no person: a token left on disk must not stop `framy login` or `framy update`, and the gate below would refuse it there.

Every other route answers a `cli` token 403 `not_for_agents`: the account and its deletion, the keys, sharing, signing out everywhere, the sessions, and approving a device, which would let one token make more. Those stay with the site's and the Mini App's sessions. The list is data in `internal/agentapi`, checked where the session is read. Every route of the public listener is registered in `mountSite` (`cmd/framy/site.go`), and a test sends a `cli` token to each one through the server and expects `not_for_agents` outside the list; a request without a token is let by on every route.

So the CLI's client never sends its token by default. Every request says whether it is authenticated (`client.Bearer`) or anonymous (`client.Anonymous`), and one that says neither is the CLI's bug, `local_error`, before anything is sent. `framy login`'s start and polls, `GET meta`, the downloads of `framy update` and any other public route go anonymous, even with a token on disk; `Bearer` is for `agentapi.CLIRoutes` only, and reaches the server's own origin only. The CLI's tests run against a fake server with this gate.

## Sessions in the settings

The settings gain "Devices and agents": every session of the person on this stack, browsers, the Mini App and agents alike, with its label, the client, when it was made and last used, and an End button; the session the page itself runs on is marked and has Sign out instead. Sign out everywhere stays where it is. `GET /api/sessions` lists them, the last used first (`agentapi.Sessions`: `{"sessions": [...]}` of `agentapi.Session`, as `GET /api/jobs` wraps its list), `DELETE /api/sessions/{id}` ends one of the person's own (anyone else's is 404). Both, like the `/api/device` routes, are for the site's and the Mini App's sessions only.

## The agent API

Under `/api/agent/v1/`, registered on the `web.Server` as every route is. A request is the person's by `Authorization: Bearer` (a `cli` token) or the site's cookie; every route but `meta`, `fields`, `models` and a model's card needs a person. The CLI sends `User-Agent: framy-cli/<version> (<os>/<arch>)`.

| Route | What | Rate class |
|:--|:--|:--|
| `GET meta` | API version, the oldest CLI the server still serves, its own version, when the catalog was synced | default |
| `GET fields` | The vocabulary of fields, with meanings | default |
| `GET models` | The model list, filtered (`kind`, `can`, `free`, `max_usd`, `sort`) | default |
| `GET models/{id}` | A model's card | default |
| `GET status` | The person, the free meters, the connections with spending, storage | default |
| `POST quote` | A plan: the model, the payer, every field resolved, the price; for one model or up to 20 more to compare (`compare`, not with `continue`) | default |
| `POST runs` | Start a run (one model, `count` results); `Idempotency-Key` required | job |
| `GET runs?ids=` | Many runs at once, at most 50 (more is `bad_request`) | default |
| `GET runs?status=&limit=&before=` | The person's recent runs from every surface, newest first, a page at a time; drafts of the chat are not runs | default |
| `GET runs/{id}` | One run with its jobs, results, cost and payer | default |
| `POST runs/{id}/cancel` | Cancel the run's jobs that are still queued | default |
| `GET events?ids=` | One SSE stream for many runs, at most 50 | default |
| `POST sheets` | A contact sheet of a run or of files | upload |

The limiter's per-address buckets apply before the per-person ones, so several agents behind one sandbox's address share them; the CLI waits on a 429 as `Retry-After` says.

The CLI's client sends a request at most four times, all within one deadline: a minute for a request with its retries and waits, and 90 seconds for a whole command that does not wait, so it ends inside the 120 seconds an agent's shell gives it; `framy login` and `framy wait` keep to their `--timeout`. The limiter's plain-text 429 (`rate_limited`) is sent again after its `Retry-After` whatever the method, since the limiter refused it before anything happened; framy's own 429s (`free_limit`, `too_many_streams`) are answers and come back at once. An answer coded `unavailable` and a lost connection are sent again only for a request that is safe to repeat: a GET, a poll, or a POST with an `Idempotency-Key`. A `Retry-After` that does not fit in the time left, or is longer than a minute, is not waited out: the error comes back with it in `extra.retry_after`.

Uploads stay on the existing routes: `POST /api/uploads` for a picture (raw body, at most 50 MB), `POST /api/videos/uploads`, a presigned PUT and `POST /api/videos` for a clip or a sound (at most 100 MB through Cloudflare), `POST /api/files/{id}/last-frame` for the last frame of a clip. The CLI uses them as the site does.

Errors keep the form of the site's API: a status, `{"error": "<code>", "message": "…"}` and fields the code names. `agentapi.Error` keeps every key it does not name in `Extra`, so the site's own (`setting`, `limit`, `until`, `provider`, `max_bytes` and more) reach the agent. An error never asks the agent to guess: `unsupported_field` names the field and the models that have it, `bad_value` the values allowed or the range (`min`, `max`), `price_changed` and `payer_changed` the new plan. A response that is not a JSON error gets its code on the CLI from its status: the limiter's plain-text 429 is `rate_limited`, a 5xx (Cloudflare's HTML 502, 504 or 524 included) is `unavailable`, and no answer, a reset or a timeout is `network`; all three are exit 6. Trying again is safe: every route but `POST runs` and the uploads only reads, and `POST runs` with the same `Idempotency-Key` starts nothing twice.

Lists in the agent API's JSON are never `null`: an empty list is `[]`.

`meta.min_cli` lets the server stop an old CLI that would misread it: the CLI asks `GET meta` once per process, before its first request, and then refuses to run with `cli_too_old` (exit 3), with `extra.cli`, `extra.min_cli` and `extra.server`, and says to run `framy update`. A development build does not ask, and a server without `GET meta` is not checked; `logout` and `doctor` go on regardless, so an old CLI can still sign out and say what is wrong. `meta.server` and `meta.min_cli` are written alike, without the tag's `v` (`0.1.0-alpha.12`), and the CLI compares them as semantic versions.

## Fields

One vocabulary for every model **(owner)**: one name means one thing everywhere, its meaning is written once, in English, in `catalog/fields.yaml`, and the server maps it to each offer's own parameters. The vocabulary is what `framy fields` prints and what the card lists; an agent never sees OpenRouter's or a maker's own names.

| Field | Flag | Meaning | Today in the catalog |
|:--|:--|:--|:--|
| `aspect` | `--aspect` | The shape of the result, `16:9`, or `auto` to keep the shape of the first input | `aspect_ratio`, or part of `size` |
| `res` | `--res` | The level of detail: `512`, `768`, `1K`, `1.5K`, `2K`, `4K` for a picture, `360p` to `4K` for a video | `resolution`, or part of `size` |
| `duration` | `--duration` | Length of the video in seconds, or `auto` where the model picks the length | `duration`; `auto` is Seedance 2.5's `-1` |
| `effort` | `--effort` | How hard the model works on the result: `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, each model a part of the ladder, and `auto` where the model decides | the parameter `traits.effort` names (`quality` of GPT Image 2.5 and 2.6, `thinking_level` of Gemini); otherwise a `quality` on the ladder (GPT Image 2, Grok Imagine Image 2.0); `thinking_mode` of Krea once #64 adds it |
| `planning` | `--planning` | How much the model plans the layout before it draws: `low` for a small edit, `high` for dense text | `complexity` (GPT Image 2.6) |
| `input_detail` | `--input-detail` | How closely the model reads the input pictures, `low`, `medium`, `high`, `max`; lower costs less | `media_resolution` (Gemini; `ultra_high` is `max`) |
| `count` | `--count` | How many results from one run, at most 6 pictures or 4 videos | `n`, or several jobs |
| `format` | `--format` | The file type: `png`, `jpeg`, `webp`, `svg`, `gif` | `output_format` |
| `compression` | `--compression` | Compression of a `jpeg` or `webp`, 0 to 100 | `output_compression` |
| `background` | `--background` | `transparent`, `opaque` or `auto` | `background` |
| `gif_frames` | `--gif-frames` | Frames of a GIF | `frame_count` |
| `gif_frame_ms` | `--gif-frame-ms` | How long each frame of a GIF shows | `frame_duration_ms` |
| `sound` | `--sound` | Make sound with the video | `generate_audio` |
| `seed` | `--seed` | A whole number from 0 to 2147483647 that makes a run repeatable; none means a new result each time | `seed`, which the catalog types boolean: it only says the route takes one |
| `avoid` | `--avoid` | What must not appear in the result | `negativePrompt` |
| `search` | `--search` | Ground the picture in Google web search | `google_search` |
| `image_search` | `--image-search` | Ground it in Google image search | `image_search` |
| `upscale` | `--upscale` | How many times larger a video becomes | `upscale_factor` |
| `creativity` | `--creativity` | `precise` keeps the source; `creative` may invent detail | `creativity` 0 and 1 |
| `fast` | `--fast` | The model's faster, dearer mode where it has one | a model of its own, such as Wan 3.0 Prime |

Inputs are not fields but roles, each a flag that takes a file (a local path, or a framy file id `@123`):

| Role | Flag | Meaning | Today |
|:--|:--|:--|:--|
| `ref` | `--ref` | A reference the model follows: a picture, a clip or a sound, told apart by the file | `input_references`, reference clips and sounds |
| `start` | `--start` | The first frame of a video | `frame_images: first_frame` |
| `end` | `--end` | The last frame of a video | `frame_images: last_frame` |
| `source` | `--source` | The video a model edits or upscales | a clip in the role `source` |

Going on from a video is not a role: `--continue <run>` names a run of the person's (`812`, or `812-2` for its second result), not a file. A file or a run that is not the person's is `not_found`, word for word the answer to an id that does not exist, so nobody learns that another person's exists. The run goes on with the model that made that video; see Paying for who pays it.

A value in `RunRequest.fields` has its field's JSON type: a number for an integer or a range field (`"duration": 8`, `"count": 2`, `"seed": 42`), a string for an enum or a text field (`"aspect": "16:9"`, `"res": "2K"`, `"avoid": "people"`), `true` or `false` for a boolean. `"auto"` is the one string `duration` takes. Any other type is `bad_value` with the values allowed or the range of every offer of the model together, so `"8"` is never read as 8; a field no offer of the model has is `unsupported_field` with `supported_by`, whatever the type of its value. `kind` may be left out: the server takes it from the model, and a kind the model does not make is `bad_value` on `kind`.

The CLI reads every field's flag as text and converts it by the field's type in `GET fields`, before anything is sent: an `integer` or a `range` becomes a number within the vocabulary's `min` and `max`; a `boolean` becomes `true` or `false`; an `enum` becomes the vocabulary's own value when it lists them (a number stays a number: `8` and `8.0` are the `8` it lists), else a number when the field counts a `unit` and the text is one (`--duration 8` sends `8`, `--duration auto` sends `"auto"`), else the text; `text` is sent as written. Text that is not of the type is `usage` (exit 2) naming the field; whether the model takes the value is the server's to answer (`bad_value`). Only the fields given are sent.

The grammar of a run, the same for `framy quote`, `framy image` and `framy video`:

- Each field has its flag, and `--field <name>=<value>` sets any field of `GET fields`, one the CLI has no flag for included. A field given twice, by its flag or by `--field`, is `usage` naming it.
- A field that is true or false has three states: not given, `--sound` for true, `--sound=false` for false. `--sound false`, and the same after any flag that is true or false (`framy models --free false`), is `usage` that says to write `--free=false`.
- A role's flag takes a local path or `@<file id>` (a local file named with `@` is `./@name`), `--ref` again for each file, and the inputs keep the order of the flags. A local file that is not a picture, a clip or a sound is refused before anything is sent, with the server's own code for it, `bad_request` (exit 2).
- The prompt is the one argument, or `--prompt-file <path>` (`-` reads stdin), never both. `--prompt-file` reads anything but a folder or a terminal, a pipe such as `<(...)` or `/dev/stdin` included, up to 128,000 bytes; `/dev/null` is an empty prompt, which is refused. `--` ends the flags, so a prompt that starts with `-` goes after it: `framy quote --model veo-3.1 -- "-1 degrees outside"`. Without it the prompt is an unknown flag, and the error says so.

Rules of the mapping:

- **One name, one meaning.** A parameter of the catalog maps to exactly one field or role, and a field means the same on every model. Where a model has both (Veo through OpenRouter lists `size` beside `aspect_ratio` and `resolution`, and OpenRouter refuses them together), the duplicate is not shown.
- **Sizes.** A model that takes only `size` gets `aspect` and `res` from its sizes: `res` names a picture by its long side (1024 is `1K`, 1536 `1.5K`, 2048 `2K`, 3840 `4K`) and a video by its short side (720 is `720p`). When not every pair of values exists (GPT Image's own API has 16:9 only at 2K and 4K, 3:2 only at 1.5K), the card lists the pairs that do under `combos`, and any other pair is `bad_value`.
- **Nothing silent.** A field the model does not have is refused (`unsupported_field`), never dropped; when no offer of the model has it, `supported_by` lists the models of the same kind that do. A value it does not take is refused (`bad_value`) with the values it takes or its range. Every plan and every run reports each field the run sends as set by the agent (`you`), filled by the default the card names (`default`), taken from an input (`input`: `aspect` from the start frame, Veo's 8 s `duration` from a picture as `--ref`), chosen to go with another field the agent set (`derived`: `aspect` 16:9 for `--res 4K`, which does not come at 1:1) or locked by the free plan (`free_plan`), and lists under `unused` the offer's other fields: framy sends nothing for them, and the provider decides them (a card names such a field's default `provider`). `catalog.Vocabulary.Resolve` decides both, for the quote, the run and the card alike.
- **Defaults are the composer's.** `catalog.Defaults` and `catalog.Fill` decide what a field nobody set becomes, on the site, in chat and here alike, so the same choices cost the same and send the same. A setting the composer does not draw is sent as nothing, and the card says the provider decides.
- **New parameters.** The hourly sync logs a parameter of a shown offer that the vocabulary does not map (`catalog field not mapped`), as it logs a price it cannot read. Until it is mapped, the model's card shows the parameter under `unmapped` with OpenRouter's name and the run cannot set it. A mapped parameter the offer cannot send yet is shown there too and logged as `catalog field cannot be sent`: a video's own setting on OpenRouter (Veo's `negativePrompt`) goes under its one upstream's tag, and while the catalog does not know that tag the adapter refuses it, so `--avoid` is not offered. Only an answer that names no single upstream does that: when the hourly read of the tag fails, the sync keeps the tag of the catalog before, so one bad answer changes no card.

## Model cards

`GET /api/agent/v1/models/{id}` and `framy model <id>`: everything an agent needs to use one model, and nothing it has to look up elsewhere.

- **Name and id.** A model's id is its catalog id (`google/veo-3.1`); its short id is the part after the slash (`veo-3.1`) unless the overlay names another, and either works everywhere. When two shown models would share a short id, the one the overlay names keeps it; else the one that held it in the catalog saved before (the database's, else the last sync's); else, with no catalog before or when neither held it, the older by OpenRouter's `created`. The other goes without one, and the sync logs the clash. So a new model on OpenRouter never stops the hourly catalog and never takes a short id that scripts and skills already use, and neither does a model shown again after a while: the one agents used meanwhile keeps it. Two short ids written in the overlay that clash fail a test.
- **What it is.** Kind, maker, the note in English, whether it is free, deprecated or outdated and by what.
- **Pay with.** Each source the person could pay with for this model: the free allowance (with what it locks; connected for anyone signed in, since it is everyone's), and each connected key (provider, last four characters, status), the other providers shown as not connected.
- **Inputs.** One entry per role and medium (a `ref` that takes pictures, clips and sounds is three), each with how many and its limits (seconds of each file and of all together, bytes), and the rules between them, written as sentences: "not with `--start` or `--end`", "with `--ref`, `--duration` is 8".
- **Fields.** Each field the model has: its values or range, its default and where the default comes from (`default`, `input`, `free_plan`, `provider`), whether it changes the price, the price of each value where the server can price it, and the conditions under which it or one of its values applies ("only with `--format gif`", "`--background transparent` only with `--format png` or `webp`"). A value's price is taken at the card's defaults where the model has them. Where it does not, the price is taken at the nearest value of the other field, and `at` lists the fields it was taken at that are not the card's defaults: `res` `4K` has `"at": {"aspect": "16:9"}`, because 4K does not come at 1:1, and `note` says the same in words. A value that goes only with another (`--gif-frames` with `--format gif`) has it in `at` too. A model that cannot run without files is priced with the fewest it takes, as samples (a 1024x1024 picture, a 5 s clip at 720p within the model's lengths, a 5 s sound), and every price on its card, the one at the defaults included, names them in `at` by role with a count: `"at": {"ref": 1}` for an edit model that needs one picture. A rule on the card says the same in words. A value's price also names the offer it is priced on. Compare prices only when `at` is the same, and `offer` too: a value only another offer takes is priced there, at that offer's own defaults. `combos`, where not every pair of values exists.
- **Price.** The estimate at the defaults with its kind (`exact`, `about`, `up_to`, `from`, `unknown`), and the typical time of a run when framy has measured it. The amounts of an `unknown` estimate mean nothing; `sort=price` puts it last and `max_usd` leaves it out, as it leaves out a `from` estimate, whose figure is only a floor.
- **Example.** One command that runs the model with its most used inputs.
- **Version.** A hash of the inputs, fields, values, defaults, combinations and rules, not of prices: it changes when what an agent must know changes.

Every sentence of a card comes from the catalog's data (`references.image_durations`, `only`, `source_video`, the inputs, the price hints), not from text written by hand, so a card is right the hour the catalog changes. The price of each value is computed by the quote's code on the server, in USD.

`GET /api/agent/v1/models` gives one line per model: id, short id, kind, maker, the names of the roles and fields it takes, the price at the defaults, the typical time, whether it is free, and whether the person can pay for it now. Filters: `kind`, `can` (roles and fields it must have: `start,end,sound`), `free`, `max_usd` (the most a run at the defaults can cost; a model whose price is `unknown` or only a floor, `from`, is left out), `sort` (`price`, `time`, `name`), and the catalog's suggestions first when no sort is asked. A card and a line share `agentapi.ModelInfo`; the card has the full `inputs` and `fields` where the line has `roles` and `field_names`.

## Inspect before a run

The owner wants an agent to know every field of a model before it uses it **(owner)**. The CLI makes that a step it cannot skip, and makes the step cheap:

- The CLI keeps, per machine, the version of every card it has printed: one file per server address and model in `~/.cache/framy/seen/`, named by hashes of the two, so CLIs that run at once lose no record. Records are kept by the model's full id; a short id is resolved by its card first. A card counts as seen only when the CLI printed it whole and the output was written: `framy model <id>` (as JSON, or as text, which holds everything the JSON card does: every input, field, rule, price note and discount, and each way to pay with its offer), a dry run on a model whose current card was not seen yet (the dry run then prints the card with the plan, as `data.card`), and the refusal below, once stdout took it: a refusal that could not be written records nothing. A card without a `card_version` is `bad_response`, and an empty version never passes.
- A run on a model whose current card was not printed is refused with `inspect_first` (exit code 8), and the refusal carries the whole card. The agent reads it, dry-runs the command (the gate does not look at the price) and runs it. It costs one call the first time a model is used, and again when the model's fields change. The gate compares the plan's `card_version` with the one printed, and when they differ asks the card: a card printed since the plan was made counts.
- The record is the CLI's to lose: a missing or corrupt file is no record, which costs one more refusal and nothing else. When the cache folder cannot be written (or there is none, with no `$HOME` in a sandbox), the record goes to `framy-<uid>` in the temp folder (`$TMPDIR`, `%TEMP%` on Windows), made 0700 and refused when it is a symlink or another user's; records are read from both. Only when neither can be written does the gate give the card with `local_error` (exit 1) and say which folder to fix, rather than refusing with `inspect_first` again and again.
- Every run's output repeats what the run resolved: each field and where its value came from, and the fields left alone.

## Paying

`--pay auto` by default, or exactly one source: `free`, `openrouter`, `openai`, `gemini` **(owner)**. The source decides the offer: `openai` runs the model at OpenAI itself, with the fields only OpenAI's own API has; `openrouter` runs it through OpenRouter.

`auto` chooses in this order:

1. the free allowance, when the whole run fits a free plan (its model, its locked fields, the inputs it takes) and the person has a slot left for every result of it;
2. otherwise the cheapest source among the person's connected keys whose offer has every field and input the run asks for. A key marked `invalid` is skipped. A key marked `no_credits`, `needs_billing` or `needs_verification` comes after the keys without a problem, but is still used when it is the only one, as the site does, since a run is how such a status gets fixed; the plan then says so in `payer.why`. A source named exactly on an `invalid` key is refused with `connection_invalid`;
3. at an equal price, the maker's own API before OpenRouter, which takes about 5.5% when credits are bought.

A continuation is paid by the provider that made the video it goes on from, on the person's key, never free, as the site's continuation is: `auto` resolves to that source, and any other source is `bad_value`.

A quote whose run nobody can pay now still answers with a plan: the payer it would have been, the price, and `refusal` with the code (exit 4). `auto` with no source that can pay answers `no_payer` with `sources`, the sources whose offer takes the run once connected (or replaced, for an `invalid` key), and the message says for each what to do ("replace your OpenAI key (invalid), or connect OpenRouter"); when the free plan fits but its slots do not, the plan is the free one with `free_limit`, which a run asking more results than are left gets too (each result takes a slot). Both carry `keys`: the person's keys that could pay the run as asked but cannot now, each `{source, last4, status}`, so an agent can tell a person who has a key why it does not pay. `pay: free` on a run the allowance does not take (a model of no free plan, or a field the plan locks) is planned as it would run on a key: its real fields and jobs, the key's price, and `not_free`; it never looks free, and `free_left` comes only with an offer that has a plan. A source named that cannot pay gets the site's own answer: `no_connection`, `connection_invalid`, `not_free`, `free_limit`. A source the model has no offer at is `bad_value` on `pay`. A refusal of a field, a value or an input answers the quote itself, as it would the run.

The plan names the payer before a run ("will charge OpenAI, key …x7Qk, about $0.04"); the run says it after ("charged OpenAI, key …x7Qk, $0.041 by OpenAI's bill", or "free, 3 of 5 left, the next frees at 14:20 UTC"). When the provider reports no cost, the charge says so (`kind: estimate`, the estimate labelled as one, or `unknown`); a run of which some jobs have a cost and some failed without one is `at_least`, the known part labelled "at least $X" with the jobs whose cost is not known. The key a charge names is the one the job was sent with (written on the job when it goes out, migration `038`), not the one connected now. A free run's charge carries the slots left and when the next frees. `framy config set pay openrouter` changes the default on one machine.

A run carries what the agent was shown, as the site's does: the CLI quotes first and sends the plan's payer and `estimate.shown` as `shown` (`agentapi.Shown`). The server refuses with the new plan, which the CLI shows and does not run:

- `payer_changed` when the run would now be paid by another source, offer or key (a key turned `invalid` in between, a free slot was used up), and when a run that resolves to a key comes without `shown` and framy cannot price it: the payer is still to be shown;
- `price_changed` when the price now shows higher than `shown.usd`, compared in USD as the label shows it, so a change too small to change the label is none. A run that resolves to a key without `shown` is answered `price_changed` with the price. The price compared is the one the jobs are queued with, which the site's job path works out apart from the quote, so a catalog sync between the two cannot slip a dearer run past the guard.

A `shown.usd` below 0 is `bad_request`.

OpenRouter alone tells what is left on a key; `framy status` shows it. OpenAI and AI Studio tell nobody, and `status` says so instead of a number.

## Runs

A run is one `POST runs` in the vocabulary (`agentapi.RunRequest`): the kind (optional, the model's own when left out), the model, the prompt, the payer, the fields, the inputs by role and file id, `count`, `continue` and what the agent was shown. The server turns it into the composer's own request (offer, settings, inputs) and from there it is the same job, the same queue, the same free allowance and the same price checks.

- **Count.** At most 6 pictures or 4 videos. A plan's `estimate` is the price of the whole run, every result of `count` included. Where the model makes several results in one call (`n`), one job makes them, or as few jobs of `n`'s maximum as it takes; where it makes one, each result is a job of the run, as the site's frames are. On the free allowance every result takes a slot, and a run asking more than are left is not free.
- **Handle.** The jobs of one `POST runs` share a batch and are surface `cli`; only such a batch is one run. Any other job (site, Mini App, chat; a site press of several models included, though it has a batch) is a run of its own, its request written in the vocabulary as far as it maps. The run's id is its first job's, and stays so when that job is deleted; any of its jobs' ids finds it (`internal/agent`, `runJobs`; `GET runs/{id}`, `--continue` and the sheets all find a run this way), the deleted one's too while a job of the run is left. A deleted job is left out of the run's jobs and results but still counts in its `seq`, so `seq` never goes back. A run every job of which was deleted is `not_found`. Its status sums up its jobs' (`queued`, `running`, `done`, `partial`, `failed`, `cancelled`), and its charge is the sum of theirs. Its results are numbered from 1 by the frame each job was queued for, so a number never changes as jobs end out of order: the second job's result is 2 even while the first is going. A job that failed, or made fewer results than it asked, leaves a gap; one that made more numbers the extra after every frame. A run of another surface is one job, which numbers its results in order. `wait`, `get`, `again`, `vary`, the sheet and `--continue` all take the run.
- **Surface.** Runs from the API are surface `cli` (migration `038`), counted and shown in the library as any other. Migration `038` widens the surface's CHECK as AGENTS.md says (`NOT VALID`, the `not additive` line) and keeps on the job `deliver`, since the sender of DMs reads only the site's runs today, `request_digest` for the `Idempotency-Key`, and `key_last4` for the charge.
- **Telegram.** Not delivered to the person's DM unless the run asks (`deliver: true`) **(owner)**; the person's own switch for those messages wins over the run's ask.
- **Waiting.** `POST runs` answers at once. `framy wait` follows many runs on one stream (`GET events?ids=`, an `event: run` with the whole run as its data on every change, and a comment as a heartbeat every 30 s). It gives up waiting (not the runs) at `--timeout`, 100 seconds by default, under the 120 seconds Claude Code's shell gives a command unless asked for more; it then exits 7, names the runs still going, and the agent waits again: `wait` is safe to repeat. One person holds at most 3 streams, the site's tabs included; on `too_many_streams` the CLI asks `GET runs?ids=` every few seconds instead.
- **Results.** Downloaded at once into `--out` (default `./framy-out`), named `<run>-<n>.<ext>`, with a sidecar `<run>-<n>.framy.json`: the run, the model, the prompt, the seed, every field, the cost, the payer and the files it came from. The joined clip of a continuation comes as `<run>-joined.mp4` beside the run's own.
- **The answer.** `POST runs` answers 202 with the run as `GET runs/{id}` shows it, and the plan it went with in `plan`; a repeat with the same `Idempotency-Key` answers the same run without `plan`, with `Idempotent-Replayed: true`, and starts nothing, whether it comes after the first was answered or while the first is still being started (two at once start one run; a repeat is never refused for a free slot the first took). A key is one request's: the run keeps the SHA-256 of its request, `shown` left out, on its jobs (migration `038`), so the same request with a `shown` from a later quote is a repeat, and the same key with another request is 422 `idempotency_key_reused` naming the run the key started (exit 2), and starts nothing. A run that ended without a result has `error`: its first job's (`cancelled`, `expired`, the provider's class), or `no_results` when every job was done and none made a file. Its `charge` comes once every job has ended: `billed` where the provider sent the bill, `estimate` where it did not and the job was done or expired (an expired job went out and is counted as spent, as the free allowance counts it), `unknown` where it failed or was cancelled without one, `at_least` for a run of known and unknown parts; a free run's says the slots left.
- **Again and vary.** `framy again <run>` sends the same request; `framy vary <run> --count 4` the same with a new seed each. Both read the run's request from the server, or from a sidecar.

## Sheets

A contact sheet is one picture an agent looks at instead of many **(owner)**: a grid of a clip's frames taken evenly from start to end, or of the pictures of a run, each cell numbered in its corner so the agent can say "the third".

- With every run, unless `--sheet none`: `--sheet-frames` (frames of a clip, 9 by default, 4 to 36) and `--sheet-density` (`low`, `mid`, `high`: cells of 192, 320 and 512 px on the long side, `mid` by default). The output names the sheet first: `sheet: ./framy-out/812.sheet.jpg`.
- A sheet covers the whole run: a picture is a cell, a clip gives its frames, at most 36 cells in all, so a run of 4 clips gives 9 frames of each. Each cell says which result it shows (`result`, the `<n>` of the files) and, for a clip, the time of the frame.
- By hand, later: `framy sheet <run or file> --frames 16 --density high`, on any result or upload of the person's.
- Made by the server with the media pipeline's own limits (threads, timeouts, pixel caps), kept as the person's file, and served by a presigned link as results are. `POST /api/agent/v1/sheets` with a run or files, the frames and the density answers the file and the cells: 201 when it drew the sheet now, 200 when it found it ready. A run with a job still going is 409 `job_active`; one that ended without a file is 422 `no_results`. The answer comes within 90 s: a sheet still being drawn then is 503 `busy` with `Retry-After`, which means "repeat the same request, it is free": the drawing goes on, and the repeat joins it or gets the sheet (200). A sheet that runs out of its own time (a minute and 2 s for each MiB of its files, at most 10 minutes) is `busy` too, and the repeat draws it again.
- A sheet is a copy for the CLI to download at once: it lives 24 hours after it was last asked for, and the same request later draws it again. It also goes with any file it shows, so its link and id answer 404 once that file is gone: a sheet of an upload no run took goes with the upload after an hour.

Density is the trade the agent makes: a `high` sheet shows more and costs more of its context.

## Commands

| Command | What |
|:--|:--|
| `framy login`, `logout` | Sign in through the browser, sign out |
| `framy status` | Who, free left and when it frees, connected keys with spending, what OpenRouter says is left |
| `framy fields` | The vocabulary with meanings |
| `framy models` | The model list with filters |
| `framy model <id>` | A model's card |
| `framy pick` | Models that fit a need (`--kind`, `--can`, `--max-usd`, `--free`), best first, at most `--limit` (5), each with a reason the CLI writes from the list's data (`agentapi.Picks`): those that are current and that the person can pay for now first; with `--fast` the shortest typical time first, before the rest, and each reason starts with the time |
| `framy quote` | A plan without running, in the grammar of a run; `--models a,b,c` prices the same run on several, each model once by its full id; the kind is the model's own unless `--kind` says. A clip or a sound whose length the CLI cannot read (WebM, MP3, other sounds) goes without `seconds`, never with 0, and the text says the length is unknown |
| `framy image`, `framy video` | Make one; one grammar of flags: the prompt, `--model`, the roles, the fields, `--pay`, `--count`, `--continue`, `--dry-run`, `--no-wait`, `--out`, the sheet flags |
| `framy wait <run>…` | Wait for runs, with a heartbeat and a timeout |
| `framy get <run>` | A run's state, and its files into `--out` |
| `framy jobs` | The person's recent runs (`--running`), from `GET runs?status=` |
| `framy cancel <run>` | Cancel a run's queued jobs |
| `framy again`, `framy vary` | Repeat a run, or with new seeds; `--dry-run` gives the plan and its price first, as for a run |
| `framy sheet` | A sheet on demand |
| `framy open <run>` | Open the run's page on the site, and print its link |
| `framy skill install`, `framy skill show`, `framy skill path` | Install or update the skill, print it, say where it is installed |
| `framy update` | Replace the binary and the skill with the server's version |
| `framy doctor` | Check the install, the token, the server, the version, the skill |
| `framy config` | `get`, `set`, `list`: the default payer, the output folder, the sheet |
| `framy version` | The version |

An edit of a picture is `framy image` with `--ref`; an edit of a video is `framy video --source`; a continuation is `framy video --continue <run>`. There is no separate edit command. A dry run or a quote of a local file reads the file's type, size and length (`agentapi.FileMeta`) and uploads nothing. A clip whose length the CLI cannot read (WebM, MP3) goes without `seconds`: the quote prices it as the shortest clip the model takes (`references.video_clip.min_seconds`, or `source_video.min_seconds` for `--source`), never as no clip, and the estimate is `from` with a note naming each such input and the length it is priced at (`inputs[0] (2 s)`). Once the file is uploaded, the server measures it and the run's price is exact. A clip longer than that floor costs more, so the CLI quotes the run again after the upload and shows that price: a run sent with the floor as `shown` would meet `price_changed`.

## Output

The CLI is read by agents first:

- It prints short text for a person: on a terminal that no known agent runs (the markers the sign-in's label reads: `CLAUDECODE`, `CODEX_THREAD_ID`, `CODEX_SANDBOX`, `GEMINI_CLI`, `CURSOR_AGENT`, `CURSOR_EXTENSION_HOST_ROLE=agent-exec`, and `AI_AGENT` with any value in any case; Cursor's `CURSOR_TRACE_ID` is in a person's terminal too and does not count), since Cursor's, Gemini CLI's and Codex's agents may run commands in a terminal. `FRAMY_OUTPUT=json` or `text` decides over that, and `--json` or `--text` over both. Anywhere else it prints one JSON object on stdout, `agentapi.Envelope`: `{"ok": true, "data": …}` or `{"ok": false, "error": {"code", "message", "hint", …}}` (`agentapi.CLIError`). `hint` is the next command to run, when there is one. The CLI's error carries its code under `code`; the server's carries it under `error`.
- A dry run's `data` is `agentapi.DryRun`: the plan, and the card when it was not printed on this machine before. A finished run's is `agentapi.RunResult`: the run and the local paths of its files, its joined clip and its sheet.
- Commands that wait (`wait`, and a run without `--no-wait`) print NDJSON, each line an `agentapi.Line`: `run` on every change, `heartbeat` every 30 s with the runs still going, and `result` last, with `ok` and `data` when every run is done, or `ok: false` and an error: `wait_timeout` with the runs still going, or the code of the first job that failed. A `partial` run's `result` line is `ok: false` with that error and `data` as well: the runs and the files that were made, which the agent keeps and reports. With `--no-wait` a run's `data` is the `agentapi.Run`, and its `id` is what `framy wait` takes.
- Nothing goes to stderr but what a person debugging would need; nothing interactive happens without a terminal. A crash of the CLI is `local_error`, exit 1, with its envelope, never the runtime's exit 2.
- A time flag (`--timeout`) takes seconds, `100`, or `90s` and `2m`, above 0 and up to a day; zero, a negative time, `nan` or an infinity is `usage`.

Exit codes: `agentapi.ExitCode` maps every code to one. Every code the agent API, the device flow or the CLI answers is declared in `internal/agentapi`, and a test reads the codes of `internal/api`, `internal/agent`, `internal/auth`, the job error classes and `agentapi` from their sources, so a code without an exit code fails it. A run that ended without every result exits with the code of its first failed job: a job's error class, or `cancelled` or `expired`.

| Exit | Meaning | What the agent does |
|:--|:--|:--|
| 0 | Done | Go on |
| 1 | framy or the provider failed | Tell the person; trying again may cost money |
| 2 | The command was wrong: a flag or an argument (`usage`), an id that does not exist | Fix the command |
| 3 | The person must act: sign in, update the CLI, or use the site | Ask the person |
| 4 | Paying: no slot, no connection, a key that cannot pay, the price or the payer changed | Show the person the plan; never switch payer on its own |
| 5 | Refused: a field, a value, an input, moderation, the provider's refusal | Change what was refused, as `field`, `allowed`, `min` and `max` say; never repeat it unchanged. For a refusal of content (`moderation`, `faces`, `region`) tell the person what was refused and change the request only as they say, never reword a prompt to get past a filter |
| 6 | framy or the provider is busy or down, or the network failed | Run the `hint` once, after `extra.retry_after` seconds when it is there; a second exit 6 stops, and the agent tells the person |
| 7 | `wait_timeout`: the wait ended and runs go on | `framy wait` again |
| 8 | `inspect_first` | Read the card that came with it, dry-run, then run |

Beside `usage`, `network`, `rate_limited` and `wait_timeout`, the CLI has these codes of its own, in the same table: `credentials_unsafe` and `config_unreadable` (3, a file of the person's to fix), `server_too_old` (1, a 404 or 405 that is not framy's JSON: the server predates the route), `bad_response` (1, a 2xx it cannot read), `http_error` (1, any other status with no code of framy's), `local_error` (1, a file the CLI could not write) and `interrupted` (1, the command was stopped); `framy update` adds `dev_build` (3), `checksum_mismatch` (1) and the site's `no_cli_build` (1), under Install and updates. Beside the 429 and 5xx rule above, an answer that is not framy's JSON with 401 is `sign_in` and with 413 `too_large`. Every code the CLI writes or keys a hint on is a constant of `internal/agentapi`, and a test of `internal/cli` refuses a literal; the keys of `extra` the CLI writes are the `agentapi.Extra*` constants, doctor's checks are `agentapi.Check`. They are `user_code`, `verification_uri`, `verification_uri_complete`, `expires_at`, `browser` and `resumed` of a sign-in (Sign-in, step 2); `retry_after`, the seconds of a `Retry-After` not waited out; `checks`, doctor's every check; `removed`, the token file logout cleared when the server could not end the session; `path`, the file of `credentials_unsafe`; `cli`, `min_cli` and `server` of `cli_too_old`, this CLI's version, the oldest the server serves (update to it at least) and the server's version; `keys`, the settings `framy config` takes, with its `usage` error for a setting it does not know; and `update`, `latest` and `source` of `framy update` (Install and updates).

Running a command again is safe when it does nothing twice: it reads, it waits, or it starts its run with a kept key. A command that starts something sends an `Idempotency-Key`. The key is kept for 10 minutes (`agentapi.IdempotencyKeyLife`) when the outcome is unknown: no answer, a reset, a timeout, an interrupted command, a 5xx, or a 2xx whose body could not be read. Any read 2xx or 4xx forgets it. A kept key is in `~/.cache/framy/keys`, under a hash of the server, the token, the route and the body, so the same command within that time sends the same key, and the server answers with the run the first one started instead of starting another. After a read 2xx the agent has the run, after a 4xx nothing started, so the same command run again on purpose starts a new run. An error before anything is sent (`cli_too_old`, say) leaves a kept key as it is. When the key of an unknown outcome cannot be kept (no cache folder, or one the CLI cannot write), the message says so and names the folder, and the hint is `framy jobs --running`, not the command. `framy again` sends a new key each time and is not safe to repeat.

`hint` is a command: `framy login` for `sign_in` and the device codes, `framy update` for `cli_too_old`, `framy status` for a refusal about paying, `framy models` or `framy fields` for an unknown model or field, `framy doctor` when the server is not what the CLI expects (but not from doctor itself), `framy config unset <key>` for a value of `config.json` the CLI does not take, `framy <command> --help` for `usage`. After exit 6 or 7 it is the same command again when that is safe, and `framy jobs --running` when it is not, or when its key could not be kept, to see what started. The same command again (after exit 6, 7 or 8) carries a prompt read from stdin inline after `--`, since running the hint has no stdin to read it from; a prompt file stays `--prompt-file <path>`. A command in a hint is quoted for the shell of the system it runs on: POSIX quoting on macOS and Linux, PowerShell's on Windows, where the end of the flags is written `'--'` so that every version of PowerShell passes it on. `doctor` fails with the code of its first failed check and puts every check in `extra.checks`.

## The skill

`skill/framy/SKILL.md`, in English, embedded in the binary (the package `skill/framy`, which the CLI imports); `framy update` keeps it in step with the binary. It follows the Agent Skills format that Claude Code and Codex both read: a folder `framy` with a `SKILL.md` whose frontmatter has `name: framy`, a `description` that says when to use it (at most 1024 characters, no angle brackets) and a `metadata` map with the stamp. It is short, since an agent reads it whole each time, and says:

- when to use framy, and that `framy login` needs the person's confirmation in the browser;
- the pipeline: `framy status` → `framy pick` or `framy models` → `framy model <id>` → `--dry-run` → the run (`--no-wait` for a long video) → `framy wait` → look at the sheet first, then the files → `again`, `vary`, `--continue` or one field changed → tell the person what was made, where it is, what it cost and who paid;
- that the vocabulary is the only names to use, and `framy fields` and the card are the truth, not memory;
- money: before a paid run whose `plan.estimate.shown` is over 0.25 USD, or whose estimate is `from` or `unknown`, say the price and wait for the person's yes, unless they already agreed to a budget in the conversation; a free run never asks; never loop on a refusal; never switch the payer to spend money the person did not expect; and when the provider refuses content (`moderation`, `faces`, `region`), tell the person what was refused and change the request only as they say, never reword a prompt to get past a filter. The skill writes no dollar sign before a digit, which Claude Code would take for an argument of the skill (a test checks);
- waiting: a shell tool may stop a command after about two minutes, so `framy wait` defaults to 100 s; a longer `--timeout` needs a longer limit of the agent's own shell tool;
- what each exit code asks of the agent.

The scenario checks of #77 test it on Claude Code and Codex, on dry runs and the free allowance only.

A test reads this document, `internal/agentapi` and the commands' own flags, and fails when the skill names a command that is not in the table of Commands, a verb or a flag the command does not have (its flags where the command is built, else the contract's), a code that is in neither the document nor the wire types, a code with an exit code other than the one the skill gives it, or a number (the 100 s of a wait) that the code does not use; and when its table lacks an exit code. So the skill cannot drift from the contract.

### Install

`framy skill install [--agent claude|codex|agents]... [--dir <skills folder>] [--force]` writes `SKILL.md`, stamped with the binary's version in `metadata.framy-version`, into:

| Agent | Folder | By default |
|:--|:--|:--|
| `claude` | `~/.claude/skills/framy` (`$CLAUDE_CONFIG_DIR/skills/framy` when that is set) | where `~/.claude` exists |
| `agents` | `~/.agents/skills/framy` | always: the folder Codex and any other agent of the Agent Skills format read |
| `codex` | `~/.codex/skills/framy` (`$CODEX_HOME/skills/framy` when that is set) | never: Codex reads `~/.agents/skills` too, and would list the skill twice |

`--agent` names the places to write and may be repeated (`--agent claude --agent codex`); it writes a place even where the agent's folder does not exist yet. `--dir` names a skills folder (a project's `.claude/skills` or `.agents/skills`) and writes `<dir>/framy/SKILL.md`, so the skill's folder always has its name; it goes with no `--agent`. On Windows the home folder is `%USERPROFILE%`. Two places that are one folder on the disk (`~/.claude/skills` a link to `~/.agents/skills`) are written once, and the second is `skipped`.

What it does in each place, and says in the output (`places`, each with `agent`, `path`, `action`, `version`, `was` and a `reason`):

- `installed`: nothing was there (an empty file is nothing).
- `updated`: a skill with framy's stamp was there and differs from this binary's, whether older or the same version edited (or, with `--force`, any other `SKILL.md`). The file is flushed and replaced at once, so an agent never reads half of it.
- `up_to_date`: the same file (line ends do not count).
- `skipped`: the place is not one of the defaults (Codex, or Claude Code where `~/.claude` does not exist); a `SKILL.md` is there that framy did not write, which is the person's own; a `SKILL.md` that is a symbolic link (to a file kept in dotfiles or a store, which a plain file would take the place of); or a newer skill (an older binary does not turn it back). `--force` replaces any of these, a link included. A skipped place is not a failure: the exit is 0.
- `failed`: the file could not be written. Any failed place ends the command with `local_error` (exit 1), the places in `extra.places`.

`framy skill show` prints the skill as this binary writes it, for an agent that has no skill folder. It is a document to read, an exception to the envelope: it writes the Markdown as it is, in text and in JSON mode alike, and only an explicit `--json` gives the envelope (`content`). `framy skill path` lists the places where a skill is installed, once for each folder, with its version and whether framy wrote it (one path a line in text); `warning` says when Codex would list the skill twice, as when both `~/.codex/skills/framy` and `~/.agents/skills/framy` hold framy's. `framy doctor` reports each installed copy against the binary's version and warns in that case too (`framy skill install` is its hint when one is older or missing; a `SKILL.md` framy did not write is the person's and is no problem).

## Install and updates

framy serves its own CLI **(owner)**, from the server itself:

- **The image carries it.** The Dockerfile builds `framy` for each of `agentapi.CLITargets`, macOS (arm64, amd64), Linux (amd64, arm64) and Windows (amd64), which it and the CI scripts read from `internal/agentapi/cli-targets.txt` (`go generate ./internal/agentapi`; a test keeps it in step), from the same source and with the same version ldflags as the server, in a stage of its own that BuildKit runs beside the server's and that copies only the packages the CLI imports, and writes their `SHA256SUMS`, into `/usr/share/framy/cli` (`CLI_DIR`). A build is named `framy-<os>-<arch>` (`agentapi.CLIFileName`), with `.exe` for Windows. A stack serves the CLI of its own build, so the CLI and the API it talks to are always one release, a test image from a `dev` commit included, and no bucket or token holds them. The service checks every file against `SHA256SUMS` when it starts; a folder that is empty, lacks a build or holds one that differs from its checksum serves none and logs an error, and no folder at all (a laptop's `go run`) logs it at info.
- **The site serves it.** `GET /cli/latest.json` is `agentapi.CLIRelease`: `{version, files: [{os, arch, name, url, sha256, bytes}], sums_url}`, with the version without its `v` (`0.1.0-alpha.12`, or `dev` for a development build) and the links on `SITE_URL`, asked again each time (`no-cache`). `GET /cli/<version>/<name>` and `GET /cli/<version>/SHA256SUMS` serve the files of the server's own version only; any other version or name is 404 `not_found`. A released version's files never change under their URL (`public, max-age=31536000, immutable`, the checksum as the ETag); a development build's are `no-cache`. `latest.json` and the files are a rate class of their own (`cli`, 30 a minute by address, a burst of 20), and the files have ten minutes to download. Without builds `/cli/latest.json` answers 404 `no_cli_build`, and so does a file gone from the folder after the start.
- **The GitHub Release has the same files.** The release workflow checks that the pushed image's site serves the CLI of the tag's version (`.github/scripts/cli-smoke.sh`), takes the files out of the image by its digest (`.github/scripts/cli-from-image.sh`), checks each against `SHA256SUMS` and for its system and version, attaches them to the Release `v<version>` while it is a draft, checks the Release's `SHA256SUMS` against the image's, publishes it, and only then tags the image (docs/releases.md).
- **The site serves the installers.** `GET /install.sh` (`agentapi.InstallShPath`) and `GET /install.ps1` (`agentapi.InstallPS1Path`) are text with the site's `SITE_URL`, its version, whether that version is a release's and whether it has builds written in, asked again each time (`no-cache`). The address stands inside the scripts' quotes, so it must match a list of what is allowed: `https://<host>[:<port>]` with a host of `a-z`, `0-9`, dots and hyphens (an IDN as punycode), or `http://localhost` or `http://127.0.0.1` with a port, and no path. Without `SITE_URL`, or with one off that list, both answer 503 and the service logs one line when it starts: a script that downloaded from a guessed address would install from wherever the request said it came from. `curl -fsSL <site>/install.sh | sh` (`agentapi.InstallShCommand`) is for macOS and Linux (any POSIX sh, curl or wget, and sha256sum, shasum or openssl). For Windows (Windows PowerShell 5.1 and PowerShell 7) the line is `agentapi.InstallPS1Command`, `[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm <site>/install.ps1 | iex`: its first half adds TLS 1.2 to what Windows PowerShell 5.1 may use, which the script cannot do for the `irm` that fetches it. Every place that gives the Windows line, `framy doctor` and `framy update` included, gives this one.
- **A release's version** is semantic versioning without build metadata, at most 64 characters (`agentapi.IsReleaseVersion`): `0.1.0-alpha.12`. It is the one definition the server, both installers (the server writes it into them) and `framy update` share; any other version is a development build, which has no GitHub Release.
- **The installer** finds the system (macOS arm64 and amd64, the arm64 build for a shell under Rosetta; Linux amd64 and arm64; Windows x64, which Windows on Arm runs from Windows 11, build 22000; it refuses Windows 10 on Arm, which emulates x86 only) and refuses any other. It downloads the build and `SHA256SUMS` and checks one against the other, then runs the new build (`framy.new.exe` on Windows), which must say it is that version, and only then puts it in place: `framy` in `~/.local/bin` (`FRAMY_INSTALL_DIR` replaces the folder) in one rename, or `framy.exe` in `%LOCALAPPDATA%\Programs\framy` with a running one renamed aside to `framy.exe.old`, and put back if the new one cannot take its place. It never uses sudo or administrator rights. It says how to add the folder to `PATH` when it is not there, word for word what `framy doctor` says (`internal/cli/pathenv`: a line in the shell's profile, `fish_add_path` for fish). On Windows it adds the folder to the user's own Path itself, as the registry keeps it: it reads `HKCU\Environment` `Path` without expanding it, appends the folder once, writes it back as `REG_EXPAND_SZ`, and tells running programs the environment changed (`WM_SETTINGCHANGE`). It never uses `setx`, which cuts the Path at 1024 characters, or PowerShell's `[Environment]` round trip, which expands `%VAR%` entries and writes the Path back as `REG_SZ`. Then it runs `framy skill install` with the new binary (an older framy without that command is no failure) and names the next step, `framy login`.
- **The GitHub Release checks the build.** The checksums the server serves guard the download, not the server: they come from the same place as the files. For a released version the installers and `framy update` also compare the build with the `SHA256SUMS` of the GitHub Release `v<version>` (`agentapi.CLIReleases`). They refuse on a mismatch, when the Release has no `SHA256SUMS` (404, 410) or does not list the build, and when GitHub refuses the request (any other 4xx but 408 and 429): a server could otherwise name a version GitHub never had, or one GitHub cannot answer for. Only GitHub not answering lets them go on, and they say so: no answer within 20 s, a cut answer, 408, 429 or 5xx. A status seen before the answer failed is no answer either: GitHub's 302 to where it keeps the file, when that address does not answer, or a 200 whose body stops. The installers ask GitHub once, within 20 s (curl `--connect-timeout 10 --max-time 20`, wget `-T 20 -t 1`, `Invoke-WebRequest -TimeoutSec 20`), and take curl's or wget's failure, an exception that carries a 2xx or 3xx, or a file shorter than the answer's `Content-Length` (Windows PowerShell 5.1 keeps a body that stops short without an error) as no answer; wget's own failure on a 4xx or 5xx keeps that status. A development build has no Release and is checked against the server alone. `FRAMY_RELEASES_URL` replaces GitHub's address for the installers, in tests.
- **What that check proves.** For `framy update`, whose code is already on the machine, it checks the server: a server whose files differ from the Release cannot update a CLI. For the installers it cannot: they come from the same server as the builds, and a server that serves other builds can serve a script without the check as well. There it catches a build that differs from its Release while the script is intact, such as a stale file in a cache under its `immutable` URL or an image rebuilt without a matching Release. To check a server before installing from it, read the script before running it, or download the build and compare it by hand with the Release's own list: `curl -fsSL https://github.com/asterfield-dev/framy/releases/download/v<version>/SHA256SUMS`, then `sha256sum framy-<os>-<arch>` (`Get-FileHash` on Windows).
- **`framy update`** asks its server's `/cli/latest.json` with no token and no `GET meta`, so a CLI the server refuses as too old still updates, and answers `agentapi.Update`. A version in `latest.json` that is no release's and not a development build's name either (a NUL byte, a space, more than 64 characters) is `bad_response`, before anything is downloaded. When the server's version is newer, it downloads the build for its own system into a file beside the binary, checks its size and checksum against `latest.json`, checks it with the GitHub Release, runs it (it must start and say it is that version, else `bad_response`), and only then replaces the binary in one rename, with the old binary's mode and the owner's execute bit. Windows does not let a running exe be replaced, so the old one is renamed aside to `framy.exe.old` (or `framy.exe.old-<n>` while an older one still runs), and every start of framy removes those it can. Then the new binary runs `framy skill install`: its data goes in `skill`; a version without the command is a note; a failure fails the update with its code, the hint `framy skill install`, and the `Update` in `extra.update`, since the binary is already new. `--check` only says whether the server's version is `newer`. `notes` says when GitHub could not be reached, when the binary's folder is not in `PATH` (with doctor's hint), or when another framy comes first in `PATH`.
- **Its codes:** `dev_build` (exit 3) for a development build of the CLI, whose hint is the installer's line, or of the server (`extra.latest`); `bad_response` (exit 1) for a version in `latest.json` that is neither, or a new build that does not run or names another version; `checksum_mismatch` (exit 1) for a download that differs, with `extra.source` `server` (not what `latest.json` says) or `github` (not the Release's, no Release, or GitHub refusing); `no_cli_build` (exit 1) for a server with no build for this system or none at all; `local_error` with the installer's line as the hint for a folder framy cannot write in, never sudo; `server_too_old` for a server without `/cli/latest.json`.
- **Its time:** `--timeout`, 90 s by default, bounds the whole update, the download of about 7 MB included, as a command that does not wait is bounded; a slow line gives it more. The GitHub check gets at most 20 s of it, and each run of the new binary 30 s. When the update's own time runs out, in the download, the GitHub check or a run of the new build, it is `network` with the hint `framy update --timeout 300`; a stop (Ctrl-C) is `interrupted`; a download cut off is `network`. In each case nothing is replaced and nothing is left beside the binary; neither ever passes for GitHub being unreachable.

## The site

- **Give to your agent.** A button in the header opens a panel with a short prompt in the page's language and a Copy button: install with one line, `framy skill install`, `framy login` and give the person the link and the code. The prompt names the commands exactly as above. In the sixteen languages.
- **`/agents`.** A page in English on what framy gives an agent, the prompt, the commands and the pipeline. Its tables and the text of `/llms.txt` are in `internal/web/agents.go` and follow this document: a command added here is added there.
- **`/llms.txt`.** Plain text for an agent that was given only the site's address: what framy is, how to install it, where the commands are.
- **`/link`** and **Devices and agents**, above.

## Metrics

`framy_agent_requests_total{route}`, `framy_device_logins_total{result}` (`started`, `approved`, `denied`, `issued`, `expired`, `slow_down`, `error`), `framy_agent_runs_total{kind,payer}` and the CLI's major version on requests as `framy_agent_clients_total{version}` with only the versions the server serves, so a label never grows without bound.

## Order of the work

The contract first; then two stacks that meet at the end:

```text
#63 contract
 ├─ #65 sign-in ── #66 site: /link and sessions
 ├─ #67 fields and cards ── #68 quote and runs
 ├─ #69 sheets
 ├─ #70 CLI core ─┬─ #71 discovery and the gate ── #72 runs ── #73 follow-ups
 │                ├─ #74 skill
 │                └─ #75 install and updates
 └─ #76 Give to your agent, /agents, /llms.txt
#77 scenario checks, once the stacks are in dev
```

Each issue is one pull request, or a stack of them when it splits into parts that are reviewable alone, and each is reviewed by an agent that did not write it before it is merged.
