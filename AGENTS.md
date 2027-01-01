# AGENTS.md

This file is for coding agents working on framy. Keep it honest about money,
careful with people's keys, and production-minded.

## Project Shape

- framy makes images, videos and speech with the models of OpenRouter, OpenAI,
  Google, SpaceXSI, Alibaba Token Plan, ElevenLabs and fal.ai. Since 1 December 2026 it is built around a CLI for AI agents
  ([`docs/agents.md`](docs/agents.md)); the website is the person's main
  interface, and almost everything it does also works in the Mini App and in
  an ordinary Telegram chat. The product is in
  [`docs/design.md`](docs/design.md), the research behind it (in Russian, with
  sources) in [`docs/research/`](docs/research/README.md). Read the design
  before changing behavior.
- The Go service so far: configuration from the environment and file
  secrets (`NAME_FILE`), PostgreSQL with embedded migrations, Telegram long
  polling that records people and chats in `core`, `Preflight`, `/healthz`,
  `/metrics` on its own listener, the family's panels on `/start`, the hourly
  model catalog sync, the price estimate, the currency rates, the job queue
  on River, the encrypted store of people's keys, the
  adapters of OpenRouter (images, and video with its webhook), OpenAI
  (images), Gemini (images, and Omni's video), SpaceXSI (`xai`: images,
  video and speech), Alibaba Token Plan (`alibaba`: images, video and speech),
  ElevenLabs (`elevenlabs`: speech, dialogue, voice changer, voice isolator,
  dubbing, and Pro+ image/video Flows) and fal.ai (`fal`: images, video and
  speech of other makers' models through fal.ai's queue, with its Ed25519-signed
  webhook), connecting OpenRouter with
  OAuth PKCE (`internal/oauth`),
  storage in R2 with the ffmpeg photo pipeline, the renderer of the album
  preview, the generating loop and the error card (`internal/anim`), the
  public HTTP server's foundation (`internal/web`: security headers, CSRF,
  cache rules, rate limits), sign-in (`internal/auth`: Telegram Login or the
  Asterfield account on the site, `initData` in the Mini App, sessions of
  which the database keeps only a hash), the job API with progress over SSE (`internal/api`), the
  watch that tells the operator chat about the disk and jobs nothing takes
  (`internal/watch`), a clean stop on SIGTERM, and the first three stages
  of the site and the Mini App (`internal/web/app`): sign-in, the API
  client with its event stream, the composer and the model picker, the
  result on the stage, the reasons a run failed or was refused with what
  helps, retries, cancelling, clips with the editor of their part,
  Continue, the settings with the keys of each provider, the default models
  and the DM switch, and the library with the viewer of a run at `/r/<id>`.
  The editor of a result is still to come.
- Since 1 December 2026 framy is built first as a tool for AI agents: the
  `framy` CLI (`cmd/framy-cli`), its skill (`skill/framy`) and the agent API
  under `/api/agent/v1/`. Their contract is [`docs/agents.md`](docs/agents.md)
  and the wire types `internal/agentapi`; change both together, and read the
  contract before touching any of them.
- The service is one Go binary (module `github.com/asterfield-dev/framy`):
  the HTTP server (site, Mini App, API, SSE, OAuth callbacks, provider
  webhooks), the bot, the job workers, the hourly catalog sync and the
  renderer of loops and cards, all from one process behind a Cloudflare Tunnel
  at `framy.asterfield.dev`.
- PostgreSQL holds all state. Domain tables live in a `framy` schema on the
  shared `core-postgres`, reached as `framy_core`. Telegram identity, presence
  and language are delegated to `core` through `core.touch` and
  `core.effective_language`, never by writing `core.*` tables directly.
- Files, inputs and results alike, live in the private R2 bucket `framy` and
  are served through presigned links. The host keeps only working files.
- Telegram goes through `github.com/asterfield-dev/tg` against the family's own
  `telegram-bot-api` in `--local` mode. What `tg` lacks is listed in the
  design under "Changes to tg" and tracked as `tg` issues; call it through
  `Client.Call` until typed methods land. A `tg` release needs separate
  permission. Long polling only.
- `Preflight` runs before the bot starts and names the methods framy cannot
  work without.

## One Of The Family

framy is a sibling of vido, searchy, quoto, branchy, makeitMD, voicy and maply,
and a person who knows one of them should recognise framy. Before adding a
screen, a command or a table, check how the siblings do it.

- **One database.** framy's tables live in the `framy` schema of the shared
  `core-postgres`. Core migration `019_framy.sql` creates the schema and the
  `framy_core` role framy reaches it as; framy's own migrations create the
  tables (docs/design.md, Architecture). Identity, presence and language are
  core's: call `core.touch` for every update with a sender, read the language
  with `core.effective_language`, write it with `core.set_language` and
  `core.clear_language`. framy holds `REFERENCES` on `core.person` and
  `core.chat` and no `SELECT`: it learns who a person is from the update or
  the Telegram Login claims. A new grant is a core migration that revokes
  `PUBLIC` in the same file.
- **Panels.** Every screen follows `core/docs/panels.md` (R1 to R9): title,
  hint and quote from one helper; "Back" to go up; Close only in a group, as
  Danger; at most one Primary; Success only on the chosen option; `◉`/`◎` and
  `■`/`□` marks; the sixteen languages in the family's order; no emoji; the
  About card exactly as written there; Follow Telegram on the language screen.
  Callbacks are `m:<owner>:<action>`, and only the owner's press acts.
- **Groups.** `/start` there is an ephemeral command and the panel an
  ephemeral reply; an ordinary `/start` in a group stays unanswered, and only
  an ephemeral panel is addressable by a callback. Admin rights are asked of
  Telegram on every use, never cached.
- **Profile.** The command menu, the description and the short description
  are published per language at start, a description only when it changed.
  The direct chat's menu has `/start` only; the other tabs answer when typed.
- **Version and metrics.** The About card shows the version from the build's
  ldflags, never a commit or a date. Metrics are in the Prometheus text
  format on `METRICS_ADDR`, never on the public listener: counters
  `framy_*_total`, gauges and histograms `framy_*` named for what they hold,
  beside the process's and the Go runtime's own under Prometheus's standard
  `process_*` and `go_*` names.
- **ranky** **(owner, 23 December 2026)**. ranky, the board of AI benchmarks,
  links its models here by `/?model=<id of the catalog>`: the address is a
  contract with it, and a link never runs anything. framy's server reads
  ranky's `GET /api/places` (`internal/ranky`), the browser never does, and
  nothing waits for it. A place is ranky's word: it stands only with the link
  to ranky, on a model's card and in the picker's order by strength, whose
  heading has the link. A model ranky says nothing of has no line, and in that
  order it comes after the ranked ones, never hidden. Which field speaks for
  which draft is said once, in `fieldsOf` of `ranky.js`.
- **Writing.** No em dash anywhere a person reads; the i18n tests check the
  translations and the strings in Go code.

## Money And Keys

- A run is paid by one of the person's own connections, and the person sees
  which before it starts. Never run one person's job on another person's key.
  framy has no key of its own that pays for a run.
- framy adds nothing to the provider's price. The estimate before a run and the
  cost after it come from the provider's pricing and its reported usage. Never
  round in framy's favour, and always label an estimate as one.
- framy pays for nothing **(owner, 10 December 2026)**: every run, on every
  surface, goes on a key the person connected, and a person without one is
  led to connect one. There is no free allowance, no budget and no key of
  framy's that pays. An OpenRouter `:free` route on the person's own key
  stays: it costs them nothing, and OpenRouter's daily limit on it ends a
  run as `free_daily`. Past jobs with `job.free` (the allowance framy had
  until 10 December 2026) still render, and the column stays. A request
  that names the old allowance (`pay: free`) is refused with `free_gone`.
- People's keys are encrypted at rest with AES-GCM under a KEK read from a file.
  Only the last four characters are ever shown. A key never appears in a log
  line, an error, a metric label, a job row or a message.
- A message in a DM that looks like a key is deleted at once and nothing from
  it is saved.
- An adapter gets its key from `keys.Service.JobKey` and runs behind
  `Service.Track`, which writes what a run showed about the key as the
  connection's status. An adapter's error can say more than its class by
  having `KeyStatus() string` (`invalid`, `needs_billing`,
  `needs_verification`, `no_credits`); without it only a Money error moves a
  status, to `no_credits`.

## Product Boundaries

- One account per Telegram user id: `from.id` in an update,
  `initData.user.id` in the Mini App, the `id` claim of Telegram Login or the
  `telegram_id` of the Asterfield account on the site. Nothing of a person
  moves to another number by itself.
- `/img` in a group: without a reply it makes an image from scratch; in reply
  to a photo it edits that photo; in reply to a photo of an album it takes
  every photo of the album with one instruction. `/edit` does the same for a
  video. In a DM a plain message is enough: framy asks whether it is for an
  image or a video. Allowed on anyone's photo **(owner)**. Nothing is generated until the requester presses Create, and
  only the requester can press the buttons of a preview.
- The catalog is data: synced from OpenRouter every hour, plus hand-written
  descriptors for OpenAI and Gemini in `catalog/`, joined and annotated by
  `catalog/overlay.yaml`. A new model must not need a code change. A model's
  id is its OpenRouter id, every hand-written offer is listed under a model in
  the overlay, and catalog rows are disabled, never deleted.
- Interface text lives in `i18n`, never inline. framy speaks the family's
  sixteen languages, and they ship together; a key missing in one language is
  a bug.
- Bot names are written in lowercase everywhere, including headings and
  images.

## Site Look

- The site and the Mini App follow the Asterfield design system **(owner)**:
  one field colour and white, DIN Condensed for figures and DIN Alternate for
  labels with Sofia Sans standing in on the web, stripes and gaps in the 7 : 4
  proportion, square corners, no shadows, gradients or rounded panels. The
  owner wants it original, not the usual generator layout of a chat box over a
  grid of pictures.
- Plain HTML, CSS and JavaScript modules, with no framework. `go generate
  ./internal/web` bundles them with esbuild, which runs as a Go library (no
  Node anywhere), into `internal/web/dist`: one minified script with the
  makers' marks inside it (a CSS mask whose file is still loading paints
  nothing), one stylesheet, the fonts and the lines of each language, every
  file named by its content and cached for a year. `dist/` is
  committed, and CI fails when it differs from what the sources give. The
  page inlines only its skeleton style and boot script, which the CSP allows
  by their hashes (`web.App.CSP`); the boot script asks for the catalog and
  the person while the skeleton paints. The site's lines are the `web.*` keys
  of `internal/i18n/translations.json`. Motion is transform and opacity only,
  with the Web Animations API, in four durations (`DUR`) and four curves (`EASE`,
  `OUT`, `SPRING`, `SNAP`) of the motion kit below (`motion_test.go` refuses
  any other number), and `go test -tags=browser ./internal/web/` checks
  the layout at 390 and 1440 px and that no task holds the main thread
  over 50 ms on a CPU four times slower than an M-series laptop: the test
  measures the machine on DOM work like the steps', slows it to that speed,
  and brings a machine already slower than that down to the laptop's times
  (`cpuRef` in `browser_test.go`). The composer walk uses the median
  of three fresh page loads for each step. The other walks log both runs
  and check the better of the two. With reduced motion asked, nothing
  may move on the same walk: no `animate()`, no CSS animation, no transition
  of a place or a size, no smooth scroll. Fonts and libraries are served by
  the service itself; only `telegram-web-app.js` comes from outside, and only
  the Mini App loads it.
- How a thing moves is not in this repository **(owner, 23 December 2026)**: it
  is `github.com/asterfield-dev/kit`, which framy shares with ranky. The sources
  import `kit:motion.js` and `kit:dom.js` (`$`, `$$` and `h`, passed on by
  `src/dom.js`), and `app.css` imports `kit:tokens.css` (`--dur-*`, `--spring`);
  the plugin of its package `bundle` brings them into every bundle made here,
  those of the tests too. What moves on which change of the page stays in
  `src/`. A change of the rhythm, or of how a thing moves, is a change of the
  kit: it is made there, looked at on both sites, released, and taken here by
  its version in `go.mod`, never patched around in `src/`. As with `tg`, a
  release of the kit needs separate permission.

## Data And Security

- Every route of the public listener is registered on the `web.Server`
  (`site.Handle`), never on a bare mux: it gives the route the CSP, the cache
  rules, the CSRF check and the rate limits. A new class of route is a rate
  class in `internal/web/ratelimit.go`; a route that must take a cross-site
  POST is a deliberate entry in `csrfBypass`. `CF-Connecting-IP` is believed
  only from `TRUSTED_PROXIES`.
- Never log the bot token, provider keys, the KEK, R2 credentials, OAuth codes
  and verifiers, session ids and bearer tokens, `initData`, a database URL with
  its password, or full Bot API URLs.
- Who is asking comes from `auth.Person` (or `Require` around a handler),
  never from a header or a body the client wrote. A session id is stored as its
  SHA-256 only; the account is the `id` claim, never `sub`.
- Connect with `search_path=framy` and call `core.touch` before domain writes
  that reference `core.person`.
- Secrets live in `.env` and in file secrets, both outside git.
- Outgoing requests to URLs that a provider or a person gave go through the
  dialer that refuses private addresses.
- Results are private by default. A presigned link goes only to the owner of a
  result and lives minutes, not days.
- `callback_data` and the `startapp` payload are a contract with messages
  already sent. Do not change either without keeping the old form working.

## Code Style

- Prefer small packages and simple interfaces.
- Use the standard library unless a dependency materially reduces complexity.
- Keep SQL explicit and close to the store method that uses it.
- Avoid broad refactors while changing behavior.
- Add comments only when they explain non-obvious money, key handling,
  concurrency, or protocol behavior.

## Migrations

- Add new SQL migrations under `migrations/` with the next numeric prefix,
  and name each in `## Unreleased` (`030_batch.sql` or "migration 030"): CI
  fails on one the changelog does not name.
- Migrations must be safe to run once and tracked by `schema_migrations`.
- Do not edit a migration after it may have been applied.
- The test bot shares production's schema and runs `dev`, so a migration
  reaches production before its code does (docs/design.md, Stacks). Keep it
  additive: new tables, columns that are NULL or have a default, indexes. No
  rename, drop, changed type or key, or NOT NULL without a default while the
  released binary still uses the old form. `TestMigrationsAreAdditive`
  refuses one unless it says why in a line `-- not additive: …`, and
  `TestRiverBringsNoMigrationProductionLacks` stops an upgrade of River that
  brings a migration of its own.
- The runner applies each file in one transaction under `lock_timeout` 5 s
  and `statement_timeout` 1 min, tries a file again a few times when it
  waited too long for a lock, and keeps each file's SHA-256 in
  `schema_migrations`: a file that differs from the one applied stops the
  start. A file that needs longer raises the limits with its own `SET LOCAL`.
- A new CHECK or foreign key on a table that has rows goes in `NOT VALID`,
  and a later migration validates it (`VALIDATE CONSTRAINT` does not block
  writes). The runner has no migration outside a transaction yet, so an
  index is a plain `CREATE INDEX`, which blocks writes to its table while it
  builds: fine at thousands of rows. Before a table holds millions, the
  runner needs a file that runs alone outside a transaction, for
  `CREATE INDEX CONCURRENTLY`.
- A foreign key comes with an index that starts with its column, unless
  framy never deletes the rows it points at: a delete looks for the rows
  pointing at it. `TestEveryForeignKeyHasAnIndex` checks it.
- Anything only one bot can act on (a chat, a message id, a `file_id`, a
  River queue, the getUpdates offset) carries the stack and is read by it.
  Upkeep of shared tables runs on production only (`config.Config.Primary`).
- Grants for `framy_core` belong to the `core` repository, in the same
  migration that revokes `PUBLIC`.

## Versioning

- Work on `dev`. Pre-releases (`-alpha.N`, `-beta.N`, `-rc.N`) are tagged on
  `dev`; stable versions are tagged on `main`, on the merge commit from `dev`.
  The test bot runs `dev`, the production bot runs `main`.
- Follow `docs/versioning.md`. The first line starts at `v0.1.0-alpha.1`.
- Treat the surface listed in `docs/versioning.md` under "Breaking-sensitive
  surface" as breaking before `v1.0.0` too.

## Changelog And Releases

- Keep notable changes under `## Unreleased` in `CHANGELOG.md`, in the same
  work that makes them. Exactly one `## Unreleased`, always at the top.
- Follow `docs/releases.md` for changelog sections and the release workflow.
- Mark `alpha`, `beta`, and `rc` GitHub Releases as pre-releases.
- Do not tag or publish a release without explicit permission, even when the
  work is done and everything builds.

## Planning

- Tasks and their status live in GitHub issues of this repository, not in
  files. The family's [Asterfield board](https://github.com/orgs/asterfield-dev/projects/4)
  gathers them, with framy on its
  [framy tab](https://github.com/orgs/asterfield-dev/projects/4/views/3); the
  framy board (projects/3) is closed. An issue opened from a template by someone
  who can write to the board lands on it, and any other is added with
  `gh project item-add 4 --owner asterfield-dev --url <issue>`. On the board it
  gets Status, Area (which part of the service it touches) and Size.
- The stage of a task is its milestone, and the milestones follow the stages
  of the design (`docs/design.md`, Stages): MVP is Images, Video is Video, and
  After MVP is Telegram in depth and what is deliberately deferred. Give every
  issue a milestone, Area and Size: the board still shows one without them,
  but a filter by any of them misses it. Repository labels stay the GitHub
  defaults, as in every family repository. When the plan changes, change the
  issues in the same step.
- A new issue says what to do in its title, and its body ends with
  "Done when …": the check that closes it.
- Everything public is written in English: issues, the board, docs, code
  comments, commit messages. The research notes in `docs/research/` are the
  exception, kept in Russian as they were written. The interface is in the
  family's sixteen languages.

## Claims About The Outside World

- Every claim about the outside world carries the date it was checked and its
  source: a model is or is not on OpenRouter, a price, a discount, a shutdown
  date, "the newest is X". Write "as of 4 December 2026, OpenRouter's
  `/models` lists …", not "OpenRouter does not carry …".
- A claim older than a week is checked again before it is copied into a new
  doc, an overlay comment or a decision. The date on the old claim is a reason
  to look, not a proof.
- A snapshot of an API is one moment, not a fact. On 2 December 2026 the voice
  research read OpenRouter once, at 11:43 UTC; Fish S3 Pro appeared after it,
  and "not on OpenRouter" was copied into docs and overlay comments for two
  days.

## Working In This Checkout

- Other agents may work in the same checkout. Stage files by name; never
  `git add -A` or `git add .`.
- Do not commit or push unless asked.
- Commit messages and pull request descriptions carry only a
  `Co-Authored-By` line for attribution. No session links.

## Verification

```sh
gofmt -l .
go vet ./...
go test -race ./...
```

The database tests need a real PostgreSQL and a disposable database whose name
contains `test`; they refuse to run anywhere else:

```sh
FRAMY_TEST_DATABASE_URL=postgres://framy:framy@localhost:5432/framy_test?sslmode=disable \
  go test -tags=integration -p 1 ./...
```

The media tests need FFmpeg 8.0 or newer with the libx264 and libwebp
encoders, as the image has, and skip a test whose encoder is missing:
Homebrew's ffmpeg has no libwebp, so on a Mac the thumbnail tests skip and say
so. CI runs them inside the image with `FRAMY_MEDIA_TESTS=1`, which makes a
skip a failure. They are those of `internal/media`, `internal/storage`,
`internal/anim` and `internal/api` (a photo brought over HTTP); a new package
with one goes into that loop of `ci.yml`.
`internal/media/testdata/make.swift` regenerates the iPhone fixtures on macOS.

CI's image job also starts the image as a stack starts it, with a stand-in
for the Bot API and a database of its own (`.github/scripts/cli-smoke.sh`),
and checks the framy CLI it serves under `/cli/`. It needs Docker, Go and a
PostgreSQL on the host's network, as the media tests do; it takes free ports
and removes its database and files on any exit. It runs on Linux only, as in
CI: the containers use `--network host`, which on a Mac is Docker's virtual
machine and not the Mac, and the script runs the image's `framy-linux-<arch>`
on the host.
On a Mac, push and let CI run it. On a Linux machine:

```sh
docker build --build-arg VERSION=v0.0.0-ci.1 -t framy:ci .
FRAMY_TEST_DATABASE_URL=postgres://framy:framy@localhost:5432/framy_test?sslmode=disable \
  .github/scripts/cli-smoke.sh framy:ci 0.0.0-ci.1
```

After a change of how framy signs in or out through the Asterfield account,
run both together (`.github/scripts/account-e2e.py`): framy, and `account dev`
built from a clone of `asterfield-dev/account`. CI cannot, as it does not see
that repository. It needs PostgreSQL 17 with `psql` and no Docker, and takes
about four minutes:

```sh
go build -o /tmp/framy ./cmd/framy
(cd ../account && go build -o /tmp/account ./cmd/account)
FRAMY_TEST_DATABASE_URL=postgres://framy:framy@localhost:5432/framy_test?sslmode=disable \
  .github/scripts/account-e2e.py /tmp/framy /tmp/account
```

Set `CHROME_PATH` to Chrome if it is not on PATH. On Apple silicon the script
also finds Chrome for Testing unpacked under `~/Library/Caches/framy/chrome-mac-arm64/`.
After changing the site
build the assets first. The smoke suite covers the composer, picker, prices,
sheets, library and reduced motion. Run the full suite before handing off.

```sh
go generate ./internal/web
.github/scripts/web-tests.sh smoke
.github/scripts/web-tests.sh all
```

The browser process is shared. Each page has an isolated browser context.
Only tests marked `functional(t)` speed up finite Web Animations. Timing,
focus and motion checks use the real timeline. The CPU benchmarks run
serially. CI runs two weighted shards, reproducible locally with
`.github/scripts/web-tests.sh shard 0 2` and `shard 1 2`. Set `WEB_PARALLEL`
to change the number of simultaneous functional cases (default 5).
Refresh weights from the verbose test times when a shard pulls ahead.

In a pull request CI runs them only when it changes what they build on: a
package the browser tests of `internal/web` import, `go.mod`, `go.sum` or
CI itself (`.github/scripts/web-scope.sh`, which says which file decided).
A change of the CLI alone skips them, and its job is green. A push to `dev`
or `main` and a release run them always, so a merge still meets them.

The browser tests run on `internal/web/testdata/catalog.json`, `GET
/api/catalog` over the OpenRouter fixture of `internal/catalog` and the
overlay. After a change to either, write it again and run the browser tests:

```sh
FRAMY_WRITE_SITE_CATALOG=1 go test -run TestWriteTheSiteCatalog ./internal/api/
```

`TestTheSiteCatalogIsTheServers` fails when the file is not what the server
gives.

The live R2 check runs by hand against the real buckets, where the token is:
`go test -tags r2live -run Live ./internal/r2` with `R2_ACCOUNT_ID`,
`R2_ACCESS_KEY_ID_FILE` and `R2_SECRET_ACCESS_KEY_FILE`. It writes a few bytes
under `incoming/` and removes them, checks that a presigned PUT takes only
the length it was signed for, and asks whether one can be turned into a copy
of another file. Set `R2_FOREIGN_BUCKET` to a throwaway
bucket of the same account to check the token is refused there, and
`R2_INCOMING_BUCKET` with `R2_INCOMING_ACCESS_KEY_ID_FILE` and
`R2_INCOMING_SECRET_ACCESS_KEY_FILE` to check the clips' bucket and its own
token. It prints no credential and no presigned URL; keep it that way.

The few amounts the site writes itself (the dollars of a price hint, the sum of
several runs in `price.js`) are checked against `fx.Format` string for string
by `browser_money_test.go`, which bundles `price.js` on its own; change the
rule in `internal/fx` and in `price.js` together, or that test fails.

Verify the site and the Mini App in a browser at phone width (375×812 and
320×568) and on a wide screen, with and without the Telegram emulation hash
(`#tgWebAppData=…&tgWebAppVersion=9.0&tgWebAppPlatform=ios`), and check the
console has no errors.

## License

Apache-2.0. Preserve `LICENSE` and `NOTICE`. Every `.go`, `.sql`, YAML file,
`go.mod` and the `Dockerfile` starts with `SPDX-License-Identifier: Apache-2.0`.

## Deploying

Do not invent a deploy. [`docs/releases.md`](docs/releases.md) has a
**Deploying** section describing this stack: which host directory it lives in,
which env file names the image, which networks it needs, and how to roll back.
Read it before touching anything on the host. Deploy only with explicit
permission.

Two rules that hold everywhere and are easy to get wrong:

- **Nothing is built on the host.** A production stack pulls the image the
  release workflow published. A `build:` section in a production manifest is a
  bug.
- **Pin the digest, not the tag.** A tag moves; a digest names one build that
  was tested, and a rollback becomes one line with nothing to rebuild.
