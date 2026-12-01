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
| Sign-in for devices | `internal/auth`, migration `037` | #65 |
| The site's side of sign-in, sessions in the settings | `internal/web/app` | #66 |
| Fields and model cards | `catalog/fields.yaml`, `internal/catalog`, `internal/agent` | #67 |
| Quote and runs in fields, the payer, one event stream | `internal/agent`, migration `038` | #68 |
| Contact sheets | `internal/media`, `internal/agent` | #69 |
| The CLI | `cmd/framy-cli`, `internal/cli` | #70 to #73 |
| The skill | `skill/framy`, embedded in the CLI | #74 |
| Install and updates | `.github/workflows/release.yml`, `internal/web` | #75 |
| Give to your agent, `/agents`, `/llms.txt` | `internal/web/app` | #76 |
| Scenario checks with real agents | `docs/agents-evals.md` | #77 |

Package names are a proposal: `internal/agent` holds the server's agent API (routes, the mapping of fields, cards, the payer), `internal/cli` the CLI's code, and `cmd/framy-cli` builds the binary named `framy`. The CLI may import `internal/agentapi` and nothing of the server.

## Sign-in

A device code flow, so it works where the agent runs: a laptop, a container, a server over SSH, a cloud sandbox. A redirect to `localhost` would fail in all but the first.

1. `framy login` calls `POST /auth/device` with `{client, label}`: the client's name and version (`framy-cli/0.1.0-alpha.12`) and a label the CLI makes from the host and the agent it runs under, if it can tell (`Claude Code on MacBook-Pro`). framy answers `{device_code, user_code, verification_uri, verification_uri_complete, expires_in, interval}`. `user_code` is 8 letters from an alphabet without look-alikes, shown as `KXWP-4RTM`; `verification_uri_complete` is `<SITE_URL>/link?c=KXWP-4RTM`.
2. The CLI prints the link and the code, opens the browser when there is one, and polls `POST /auth/device/token` with `{device_code}` every `interval` seconds. Until the person answers: 400 `authorization_pending`; polling faster: `slow_down`, and the CLI adds 5 s to its interval; refused: `access_denied`; past 10 minutes: `expired_token`. These four codes follow RFC 8628 on purpose.
3. On `/link`, a person signed in sees the label, the client, where the request came from (the country of its address, as `CF-IPCountry` says) and the code, and connects it with one press; a person not signed in signs in with Telegram first and comes back to the same page. The page asks the person to check that the code matches the one in the terminal. `GET /api/device/{user_code}` gives the page what to show and `POST /api/device/{user_code}/approve` or `/deny` answers, for the signed-in person only.
4. The next poll returns `{token, token_type: "Bearer", expires_in}` once. The token is `fy_` and 43 characters of base64url (32 random bytes); framy keeps only its SHA-256, as for every session.

Rules:

- A device code is good for 10 minutes and one approval. Its hash is stored, not the code; the user code is stored as a hash too, and looked up by it.
- A session of kind `cli` lasts 90 days from its last use, renewed at most once a day as the site's is (**Proposal**). Sign out everywhere ends it with the rest.
- Every session gets a public id (a random 16-byte value in base64url), a label, the client, and the time of its last use, written at most once an hour per session, so the settings can list and end them one by one.
- Rate limits: starting a flow is `ClassAuth` by address; polling is cheap but limited per device code by `interval`.
- `framy logout` calls `POST /auth/logout` with its token and deletes the token file.
- Nothing of the flow is logged: no code, no token, no label beyond its length.

The token sits in `~/.config/framy/credentials.json` (`%APPDATA%\framy\credentials.json` on Windows) with mode 0600, or in `FRAMY_TOKEN` for a machine with no home, such as CI. The OS keychain is not used: an agent's sandbox often has none, and a keychain prompt would stop an agent.

## Sessions in the settings

The settings gain "Devices and agents": every session of the person, browsers, the Mini App and agents alike, with its label, the client, when it was made and last used, and an End button; the session the page itself runs on is marked and has Sign out instead. Sign out everywhere stays where it is. `GET /api/sessions` lists them, `DELETE /api/sessions/{id}` ends one.

## The agent API

Under `/api/agent/v1/`, registered on the `web.Server` as every route is. A request is the person's by `Authorization: Bearer` (a `cli` token) or the site's cookie; every route but `meta`, `fields`, `models` and a model's card needs a person. The CLI sends `User-Agent: framy-cli/<version> (<os>/<arch>)`.

| Route | What |
|:--|:--|
| `GET meta` | API version, the oldest CLI the server still serves, the newest one, when the catalog was synced |
| `GET fields` | The vocabulary of fields, with meanings |
| `GET models` | The model list, filtered (`kind`, `can`, `free`, `max_usd`, `sort`) |
| `GET models/{id}` | A model's card |
| `GET status` | The person, the free meters, the connections with spending, storage |
| `POST quote` | A plan: the model, the payer, every field resolved, the price; for one model or several to compare |
| `POST runs` | Start a run (one model, `count` results); `Idempotency-Key` required |
| `GET runs?ids=` | Many runs at once |
| `GET runs/{id}` | One run with its request, results, cost and payer |
| `POST runs/{id}/cancel` | Cancel a queued run |
| `GET events?ids=` | One SSE stream for many runs |
| `POST sheets` | A contact sheet of a run or of files |

Uploads stay on the existing routes: `POST /api/uploads` for a picture (raw body, at most 100 MB through Cloudflare), `POST /api/videos/uploads`, a presigned PUT and `POST /api/videos` for a clip or a sound, `POST /api/files/{id}/last-frame` for the last frame of a clip. The CLI uses them as the site does.

Errors keep the form of the site's API: a status, `{"error": "<code>", "message": "…"}` and fields the code names. The codes are the site's 45 and the agent API's own, listed in `internal/agentapi`. An error never asks the agent to guess: `unsupported_field` names the field and the models that have it, `bad_value` names the values allowed, `price_changed` gives the new plan.

`meta.min_cli` lets the server stop an old CLI that would misread it: the CLI then refuses to run and says to run `framy update`.

## Fields

One vocabulary for every model **(owner)**: one name means one thing everywhere, its meaning is written once, in English, in `catalog/fields.yaml`, and the server maps it to each offer's own parameters. The vocabulary is what `framy fields` prints and what the card lists; an agent never sees OpenRouter's or a maker's own names.

| Field | Flag | Meaning | Today in the catalog |
|:--|:--|:--|:--|
| `aspect` | `--aspect` | The shape of the result, `16:9`, or `auto` to keep the shape of the first input | `aspect_ratio`, or part of `size` |
| `res` | `--res` | The level of detail: `512`, `768`, `1K`, `1.5K`, `2K`, `4K` for a picture, `360p` to `4K` for a video | `resolution`, or part of `size` |
| `duration` | `--duration` | Length of the video in seconds | `duration` |
| `effort` | `--effort` | How hard the model works on the result: `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, each model a part of the ladder | `quality` (GPT Image), `thinking_level` (Gemini), `thinking_mode` (Krea) |
| `planning` | `--planning` | How much the model plans the layout before it draws: `low` for a small edit, `high` for dense text | `complexity` (GPT Image 2.6) |
| `input_detail` | `--input-detail` | How closely the model reads the input pictures; lower costs less | `media_resolution` (Gemini) |
| `count` | `--count` | How many results from one run | `n`, or several jobs |
| `format` | `--format` | The file type: `png`, `jpeg`, `webp`, `svg`, `gif` | `output_format` |
| `compression` | `--compression` | Compression of a `jpeg` or `webp`, 0 to 100 | `output_compression` |
| `background` | `--background` | `transparent`, `opaque` or `auto` | `background` |
| `gif_frames` | `--gif-frames` | Frames of a GIF | `frame_count` |
| `gif_frame_ms` | `--gif-frame-ms` | How long each frame of a GIF shows | `frame_duration_ms` |
| `sound` | `--sound` | Make sound with the video | `generate_audio` |
| `seed` | `--seed` | A whole number that makes a run repeatable; none means a new result each time | `seed` |
| `avoid` | `--avoid` | What must not appear in the result | `negativePrompt` |
| `search` | `--search` | Ground the picture in Google web search | `google_search` |
| `image_search` | `--image-search` | Ground it in Google image search | `image_search` |
| `upscale` | `--upscale` | How many times larger a video becomes | `upscale_factor` |
| `creativity` | `--creativity` | `precise` keeps the source; `creative` may invent detail | `creativity` 0 and 1 |
| `fast` | `--fast` | The model's faster, dearer mode where it has one | a model of its own, such as Wan 3.0 Prime |

Inputs are not fields but roles, each a flag that takes a file (a local path or a framy file id `@123`):

| Role | Flag | Meaning | Today |
|:--|:--|:--|:--|
| `ref` | `--ref` | A reference the model follows: a picture, a clip or a sound, told apart by the file | `input_references`, reference clips and sounds |
| `start` | `--start` | The first frame of a video | `frame_images: first_frame` |
| `end` | `--end` | The last frame of a video | `frame_images: last_frame` |
| `source` | `--source` | The video a model edits or upscales | a clip in the role `source` |
| `continue` | `--continue` | A video of a framy run to go on from; the result comes joined | `continues` |

Rules of the mapping:

- **One name, one meaning.** A parameter of the catalog maps to exactly one field or role, and a field means the same on every model. A model that takes `size` gets `aspect` and `res`, and its sizes are the combinations it lists: the card names them. Where a model has both (Veo through OpenRouter lists `size` beside `aspect_ratio` and `resolution`, and OpenRouter refuses them together), the duplicate is not shown.
- **Nothing silent.** A field the model does not have is refused (`unsupported_field`), never dropped. A value it does not take is refused (`bad_value`) with the values it takes. Every plan and every run reports each field as set by the agent, filled by a default, or taken from an input (`aspect` from the start frame), and lists the fields the model has that the run left alone.
- **Defaults are the composer's.** `catalog.Defaults` and `catalog.Fill` decide what a field nobody set becomes, on the site, in chat and here alike, so the same choices cost the same and send the same.
- **New parameters.** The hourly sync logs a parameter of a shown offer that the vocabulary does not map (`catalog field not mapped`), as it logs a price it cannot read. Until it is mapped, the model's card shows the parameter under `unmapped` with OpenRouter's name and the run cannot set it.

## Model cards

`GET /api/agent/v1/models/{id}` and `framy model <id>`: everything an agent needs to use one model, and nothing it has to look up elsewhere.

- **Name and id.** A model's id is its catalog id (`google/veo-3.1`); its short id is the part after the slash (`veo-3.1`) unless the overlay names another, and either works everywhere. A short id two models would share is an error of the catalog build.
- **What it is.** Kind, maker, the note in English, whether it is free, deprecated or outdated and by what.
- **Pay with.** Each source the person could pay with for this model: the free allowance (with what it locks), and each connected key (provider, last four characters, status), the other providers shown as not connected.
- **Inputs.** Each role with its media, how many, and its limits (seconds, bytes, total), and the rules between them, written as sentences: "not with `--start` or `--end`", "with `--ref`, `--duration` is 8".
- **Fields.** Each field the model has: its values or range, its default and where the default comes from, whether it changes the price, the price of each value where the server can price it, and the conditions under which it applies ("only with `--format gif`").
- **Price.** The estimate at the defaults with its kind (`exact`, `about`, `up_to`, `from`, `unknown`), and the typical time of a run when framy has measured it.
- **Example.** One command that runs the model with its most used inputs.
- **Version.** A hash of the inputs, fields, values, defaults and rules, not of prices: it changes when what an agent must know changes.

Every sentence of a card comes from the catalog's data (`references.image_durations`, `only`, `source_video`, the inputs, the price hints), not from text written by hand, so a card is right the hour the catalog changes. The price of each value is computed by the quote's code on the server, in USD.

`GET /api/agent/v1/models` gives one line per model: id, short id, kind, maker, the roles it takes, the price at the defaults, the typical time, whether it is free, and whether the person can pay for it now. Filters: `kind`, `can` (roles and fields it must have: `start,end,sound`), `free`, `max_usd` (at the defaults), `sort` (`price`, `time`, `name`), and the catalog's suggestions first when no sort is asked.

## Inspect before a run

The owner wants an agent to know every field of a model before it uses it **(owner)**. The CLI makes that a step it cannot skip, and makes the step cheap:

- The CLI keeps, per machine, the version of every card it has shown (`~/.cache/framy/seen.json`). `framy model <id>`, a dry run and a refusal below mark a card as seen.
- A run on a model whose current card was not shown is refused with `inspect_first` (exit code 8), and the refusal carries the whole card. The agent reads it and runs again. It costs one call the first time a model is used, and again when the model's fields change.
- Every run's output repeats what the run resolved: each field and where its value came from, and the fields left alone.

## Paying

`--pay auto` by default, or exactly one source: `free`, `openrouter`, `openai`, `gemini` **(owner)**. The source decides the offer: `openai` runs the model at OpenAI itself, with the fields only OpenAI's own API has; `openrouter` runs it through OpenRouter.

`auto` chooses in this order:

1. the free allowance, when the run fits a free plan (its model, its locked fields, the inputs it takes) and the person has a slot left;
2. otherwise the cheapest source among the person's connected keys whose offer has every field and input the run asks for, with a key not marked `invalid`;
3. at an equal price, the maker's own API before OpenRouter, which takes about 5.5% when credits are bought.

The plan names the payer before a run ("will charge OpenAI, key …x7Qk, about $0.04"); the run says it after ("charged OpenAI, key …x7Qk, $0.041 by OpenAI's bill", or "free, 3 of 5 left, the next frees at 14:20 UTC"). `framy config set pay openrouter` changes the default on one machine. A run on a key needs the price the agent saw, as the site's does: the CLI sends the plan's `usd` as `shown_usd`, and a run whose price rose since answers `price_changed` with the new plan, which the CLI shows and does not run.

OpenRouter alone tells what is left on a key; `framy status` shows it. OpenAI and AI Studio tell nobody, and `status` says so instead of a number.

## Runs

A run in the vocabulary (`agentapi.RunRequest`): the kind, the model, the prompt, the payer, the fields, the inputs by role and file id, `count`, and `continue`. The server turns it into the composer's own request (offer, settings, inputs) and from there it is the same job, the same queue, the same free allowance and the same price checks. `count` above one is `n` where the model has it and several jobs of one batch where it does not, as the site's frames are.

- **Surface.** Runs from the API are surface `cli` (migration `038`), counted and shown in the library as any other.
- **Telegram.** Not delivered to the person's DM unless the run asks (`deliver: true`) **(owner)**.
- **Waiting.** `POST runs` answers at once. `framy wait` follows many runs on one stream (`GET events?ids=`), since one person may hold at most 3 streams; it prints a line per change and a heartbeat every 30 s, and gives up waiting (not the run) at `--timeout`, 9 minutes by default, under the 10 minutes an agent's command may last. It then says which runs are still going; the agent waits again.
- **Results.** Downloaded at once into `--out` (default `./framy-out`), named `<run>-<n>.<ext>`, with a sidecar `<run>-<n>.framy.json`: the run, the model, the prompt, the seed, every field, the cost, the payer and the files it came from. A joined clip of `continue` comes as `<run>-joined.mp4` beside the run's own.
- **Again and vary.** `framy again <run>` sends the same request; `framy vary <run> --count 4` the same with a new seed each. Both read the run's request from the server, or from a sidecar.

## Sheets

A contact sheet is one picture an agent looks at instead of many **(owner)**: a grid of a clip's frames taken evenly from start to end, or of the pictures of a run, each cell numbered in its corner so the agent can say "the third".

- With every run, unless `--sheet none`: `--sheet-frames` (frames of a clip, 9 by default, 4 to 36) and `--sheet-density` (`low`, `mid`, `high`: cells of 192, 320 and 512 px on the long side, `mid` by default). The output names the sheet first: `sheet: ./framy-out/812.sheet.jpg`.
- By hand, later: `framy sheet <run or file> --frames 16 --density high`, on any result or upload of the person's.
- Made by the server with the media pipeline's own limits (threads, timeouts, pixel caps), kept as the person's file, and served by a presigned link as results are. `POST /api/agent/v1/sheets` with a run or files, the frames and the density answers the file and the time of each cell.

Density is the trade the agent makes: a `high` sheet shows more and costs more of its context.

## Commands

| Command | What |
|:--|:--|
| `framy login`, `logout` | Sign in through the browser, sign out |
| `framy status` | Who, free left and when it frees, connected keys with spending, what OpenRouter says is left |
| `framy fields` | The vocabulary with meanings |
| `framy models` | The model list with filters |
| `framy model <id>` | A model's card |
| `framy pick` | Models that fit a need (`--kind`, `--can`, `--max-usd`, `--fast`), best first, with why |
| `framy quote` | A plan without running; `--models a,b,c` prices the same run on several |
| `framy image`, `framy video` | Make one; one grammar of flags: the prompt, `--model`, the roles, the fields, `--pay`, `--count`, `--dry-run`, `--no-wait`, `--out`, the sheet flags |
| `framy wait <run>…` | Wait for runs, with a heartbeat and a timeout |
| `framy get <run>` | A run's state, and its files into `--out` |
| `framy jobs` | The person's recent runs (`--running`) |
| `framy cancel <run>` | Cancel a queued run |
| `framy again`, `framy vary` | Repeat a run, or with new seeds |
| `framy sheet` | A sheet on demand |
| `framy open <run>` | Open the run's page on the site, and print its link |
| `framy skill install` | Install or update the skill |
| `framy update` | Replace the binary and the skill with the server's version |
| `framy doctor` | Check the install, the token, the server, the version, the skill |
| `framy config` | `get`, `set`, `list`: the default payer, the output folder, the sheet |
| `framy version` | The version |

An edit of a picture is `framy image` with `--ref`; an edit of a video is `framy video --source`; a continuation is `framy video --continue`. There is no separate edit command.

## Output

The CLI is read by agents first:

- On a terminal it prints short text. Anywhere else, or with `--json`, it prints one JSON object on stdout: `{"ok": true, "data": …}` or `{"ok": false, "error": {"code", "message", "hint", …}}`. `hint` is the next command to run, when there is one.
- Commands that wait (`wait`, and a run without `--no-wait`) print NDJSON: one object per change and per heartbeat, and the result as the last line.
- Nothing goes to stderr but what a person debugging would need; nothing interactive happens without a terminal.

Exit codes: 0 done; 1 framy failed; 2 the command was wrong; 3 not signed in or the token was refused; 4 money (no slot left, no connection, the price rose); 5 refused (a field, a value, an input, moderation, the provider's refusal); 6 the provider or framy is unavailable, try again; 7 the wait timed out and runs go on; 8 `inspect_first`.

## The skill

`skill/framy/SKILL.md`, in English, embedded in the binary; `framy skill install` writes it for Claude Code (`~/.claude/skills/framy`), Codex (`~/.codex/skills/framy`) and any other agent (`~/.agents/skills/framy`, or `--dir`), and `framy update` keeps it in step with the binary. It is short and says:

- when to use framy, and that `framy login` needs the person's confirmation in the browser;
- the pipeline: `framy status` → `framy pick` or `framy models` → `framy model <id>` → `--dry-run` → the run (`--no-wait` for a long video) → `framy wait` → look at the sheet first, then the files → `again`, `vary`, `--continue` or one field changed → tell the person what was made, where it is, what it cost and who paid;
- that the vocabulary is the only names to use, and `framy fields` and the card are the truth, not memory;
- money: say the price before a paid run of more than a few cents, never loop on a refusal, never switch the payer to spend money the person did not expect;
- what each exit code asks of the agent.

The scenario checks of #77 test it on Claude Code and Codex, on dry runs and the free allowance only.

## Install and updates

framy serves its own CLI **(owner)**:

- The release workflow builds `framy` for macOS (arm64, amd64), Linux (amd64, arm64) and Windows (amd64) with the release's version, writes `SHA256SUMS`, attaches them to the GitHub Release and uploads them to R2 under `cli/<version>/`.
- The site serves `/install.sh`, `/install.ps1`, `/cli/latest.json` (the version the server runs, its files and checksums) and the files. A stack serves the CLI of its own version, so the CLI and the API it talks to are always one release.
- The installer puts `framy` in `~/.local/bin` (`%LOCALAPPDATA%\Programs\framy` on Windows) with no sudo, checks the checksum, says how to add the folder to `PATH` when it is not there, and runs `framy skill install`.
- `framy update` does the same from inside the binary.

## The site

- **Give to your agent.** A button in the header copies a short prompt in the page's language: install with one line, `framy skill install`, `framy login` and give the person the link. The prompt names the commands exactly as above. In the sixteen languages.
- **`/agents`.** A page in English on what framy gives an agent, the prompt, the commands and the pipeline.
- **`/llms.txt`.** Plain text for an agent that was given only the site's address: what framy is, how to install it, where the commands are.
- **`/link`** and **Devices and agents**, above.

## Metrics

`framy_agent_requests_total{route}`, `framy_device_logins_total{result}`, `framy_agent_runs_total{kind,payer}` and the CLI's major version on requests as `framy_agent_clients_total{version}` with only the versions the server serves, so a label never grows without bound.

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
