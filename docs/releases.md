# Release Process

Every Asterfield repository releases the same way. This document is identical in
all of them; only the verification section is specific to framy.

See [`versioning.md`](versioning.md) for what the numbers mean and why
pre-releases are tagged on `dev` and stable versions on `main`.

## The changelog is the release notes

`CHANGELOG.md` is the source of truth for history, and the release workflow reads
it directly — the GitHub Release body is the `## <tag>` section, copied verbatim.
There is no second place to write release notes, and no step where the two can
disagree.

Which means the changelog has to be written for somebody else to read:

- Put unreleased changes under `## Unreleased`, in the section that fits:
  `Added`, `Changed`, `Fixed`, `Removed`, `Security`, `Breaking`,
  `Known Limitations`.
- Record what matters to a user, an operator, or the next person deciding
  whether to upgrade. Not every refactor.
- Say what changed and why it mattered, concretely. "Fixed a bug" tells nobody
  anything.
- Call out anything an operator must act on — a new or renamed environment
  variable, a migration, a changed deployment assumption — explicitly, in its
  own entry. framy's CI fails when a migration added since the last release
  is not named above that release's section, by its file name or as
  "migration 030" (`.github/scripts/changelog-migrations.sh`).
- Exactly one `## Unreleased` section, always at the top. Two of them means the
  next release renames the wrong one.

## Publishing a pre-release

A pre-release is tagged on `dev`. Nothing merges anywhere, except that
framy merges `dev` into `main` for a pre-release its production bot is to
run (versioning.md, framy today).

1. Finish the work on `dev` and run the verification below.
2. Rename `## Unreleased` to the version, and open a fresh empty `## Unreleased`
   above it:

   ```text
   ## Unreleased

   ## v1.2.3-alpha.4 - 2026-09-09
   ```

3. Commit that on `dev` and push it.
4. Tag the pushed commit and push the tag:

   ```sh
   git tag -a v1.2.3-alpha.4 -m "v1.2.3-alpha.4"
   git push origin dev
   git push origin v1.2.3-alpha.4
   ```

The tag push runs `.github/workflows/release.yml`. It runs CI (`ci.yml`) on
the tagged commit first and publishes nothing unless it passed; then it
refuses the tag if it is not on `dev` or has no changelog section, builds the
image and pushes it by its digest alone, runs the media tests in that image,
scans its packages and checks that its site serves the framy CLI of the tag's
version (below). Then it adds the digest to the notes, creates the GitHub
Release as a draft marked as a pre-release with the CLI attached, checks the
Release's `SHA256SUMS` against the image's, publishes it, and only then gives
the image its tag: a version that can be pulled by tag always has its CLI on
GitHub. CI built and tested an image of its own a few minutes before; the one
production pulls is the one tested here.

Then point the test bot at it. A pre-release nobody ran is a pre-release that
proved nothing.

## Publishing a stable release

A stable version is tagged on `main`, on the merge commit.

1. The version being promoted should already have been through at least one
   pre-release that actually ran somewhere. If it has not, say why in the
   changelog.
2. On `dev`, rename `## Unreleased` to the stable version and push.
3. Merge into `main` with a merge commit, so the tag has something to sit on:

   ```sh
   git checkout main
   git merge --no-ff dev
   git push origin main
   ```

4. Tag the merge commit and push the tag:

   ```sh
   git tag -a v1.2.3 -m "v1.2.3"
   git push origin v1.2.3
   ```

5. Deploy it, and check the running version says what it should.

## Publishing without CI

A pushed tag publishes only after CI passed on the tagged commit. When CI could
not run (an Actions outage, a spending limit) or failed for a reason that is not
the code, and the release cannot wait, publish the existing tag by hand:

```sh
gh workflow run release.yml -f tag=v1.2.3 -f reason="why CI is skipped"
```

That run skips CI and puts the reason at the top of the GitHub Release, so the
release itself says it was not checked.

## Running a release again

A release run that failed can be started again. When the image of its tag is
already in GHCR, the run builds nothing: it keeps that image and its digest and
only writes the notes and the GitHub Release, a draft left by a failed run
included, with the same files uploaded over the same names. A new build would
carry that day's packages and move the tag away from the digest production may
already pin. An image that turned out wrong is followed by the next cut, never
rebuilt under its tag. A run that failed in the media tests or the scan of its
image, or before its Release was published, gave that image no tag: it stays in
GHCR by its digest alone, nothing points at it, and the next run builds again.

A run that failed after publishing the Release, in tagging the image, also
builds again. The CLI comes out with the same bytes: its date is the commit's,
not the run's, and the Go image and modules are pinned. A published Release's
files are never replaced, since installs and `framy update` may already check
against them. The run compares the Release's `SHA256SUMS` with the new image's,
uploads nothing when they match, and stops with an error when they differ.

## The CLI on the Release

The image carries the framy CLI for every system of
`internal/agentapi/cli-targets.txt` and their `SHA256SUMS`
(`/usr/share/framy/cli`), and its site serves them (docs/agents.md, Install
and updates). The installers and `framy update` are to compare what a server
serves with the `SHA256SUMS` of the GitHub Release `v<version>`, and to refuse
a released version whose Release has none. So the release workflow:

1. starts the pushed image as a stack does and checks that `/cli/latest.json`
   names the tag's version and every build of the list, that each build
   matches its checksum and was built for its system with that version (`go
   version -m`, `.github/scripts/cli-check-build.sh`), and that the Linux one
   runs and says the version and commit (`.github/scripts/cli-smoke.sh`, as
   CI does with `v0.0.0-ci.1`);
2. takes the files out of the image by its digest and checks them again
   (`.github/scripts/cli-from-image.sh`);
3. creates the Release as a draft with them, compares the Release's
   `SHA256SUMS` and file sizes with the image's, publishes it, and only then
   tags the image. A run started again replaces the files of a draft only;
   those of a published Release must match the image's, or the run stops.

They come from the image, not from a build of their own, so they are the bytes
its site serves.

**Deploy a version only once its Release has the CLI:**

```sh
curl -fsIL -o /dev/null -w '%{http_code}\n' \
  https://github.com/asterfield-dev/framy/releases/download/v1.2.3/SHA256SUMS
```

answers `200`. Before that, the installers and `framy update` would refuse the
version the stack serves.

A release published without the workflow attaches them by hand, from the
image it pushed, before the image gets its tag:

```sh
.github/scripts/cli-from-image.sh ghcr.io/asterfield-dev/framy@sha256:<digest> cli 1.2.3
gh release upload v1.2.3 cli/* --clobber
```

### Cloudflare in front of /cli/

framy.asterfield.dev is behind Cloudflare, which caches by file extension unless a
Cache Rule says otherwise. Of the builds only `framy-windows-amd64.exe` has an
extension it caches; `framy-linux-amd64`, `framy-darwin-*` and `SHA256SUMS`
reach the server every time, about 7 MB from the home uplink per install, with
the `cli` rate class (30 a minute per address) as the only guard. The server's
headers already say what may be kept, so a rule that follows them is enough.
The owner adds it in the zone (Caching, Cache Rules, Create rule):

- **When incoming requests match** (custom filter expression):
  `(http.host eq "framy.asterfield.dev" and starts_with(http.request.uri.path, "/cli/") and http.request.uri.path ne "/cli/latest.json")`,
  with the test site's host added the same way.
- **Cache eligibility:** Eligible for cache.
- **Edge TTL:** Use cache-control header if present, bypass cache if not.
- **Browser TTL:** Respect origin TTL.

A released version's files then stay at the edge (`public, max-age=31536000,
immutable`; they never change under their URL), a development build's are
asked again each time (`no-cache`, with the checksum as ETag), and
`/cli/latest.json`, which names the version, always reaches the server. The
second of two requests for the same build then shows `cf-cache-status: HIT`:

```sh
curl -sI https://framy.asterfield.dev/cli/1.2.3/framy-linux-amd64 | grep -i cf-cache-status
```

## Rolling back

Do not retag and do not delete a published release. Roll back by deploying the
previous version — the images are pinned by digest, so the previous digest is
the whole rollback — and then publish a new patch that fixes what went wrong.

A version that was published is a fact about what existed. Rewriting it makes
every other record of it wrong.

## When the image scan fails

CI scans the image with Grype for packages of its Alpine, ffmpeg and the
libraries that decode what people upload among them, that have a known
vulnerability of high or critical severity with a fix. framy's Go modules are
left to `govulncheck` (`.grype.yaml`). The log of the step lists what it
found and the version that fixes it.

- **The image built in this run**, in CI or in the release, which scans the
  image it is about to tag. The base images are pinned by digest
  (Dependabot proposes newer ones weekly), and the build upgrades every
  package of the base and adds ffmpeg and the rest at the newest versions
  Alpine has published. So a fix the build lacks is not in Alpine's
  repository yet: wait for it, or, when the finding cannot touch framy, say
  so in `.grype.yaml` with the reason.
- **The published image** (job `Published image`, weekly and by hand): the
  newest release on `main`, which production runs, has one. Its tag is never built
  again, so the fix reaches production with the next cut: publish it as
  usual and deploy it. The scan of the fresh build in the same run says
  whether a new build carries the fix.

GitHub mails a failed weekly run to whoever last changed the workflow's
schedule. The weekly run is the workflow on `main`, so a change to it starts
working there once it is merged.

## Deploying

The host is WS04. Every stack lives in `/opt/stacks/<stack>` and is driven by the
`ws04` CLI, which exists on the operator's machine and reaches the host over the
LAN. Nothing here is built on the host any more: a stack pulls the image the
release workflow published and runs that. If you find a `build:` section in a
production manifest, that is a bug, not a shortcut.

### One deploy

```sh
ws04 deploy framy --dry-run --yes    # prints what it would do, changes nothing
ws04 deploy framy --yes
```

`deploy` snapshots the stack's compose, env and image ids into
`/opt/stacks/.ws04/deploy-snapshots/framy/<timestamp>`, pulls, brings the stack
up, waits up to ninety seconds for the container to report healthy, and **rolls
back on its own** if it does not. The snapshot is kept either way.

### Pointing the stack at a version

The image is chosen by one variable in the stack's env file on the host, not by
anything in this repository:

```sh
FRAMY_IMAGE=ghcr.io/asterfield-dev/framy@sha256:<digest>
```

Pin the **digest**, not the tag. A tag can be moved; a digest names one build
that was tested, so a rollback is one line with nothing to rebuild, and
`docker inspect` on the running container answers which commit it came from. The
digest of a release is in its GitHub Release notes. To read it off the host that
will run it, pull the tag once and ask the daemon:

```sh
docker pull ghcr.io/asterfield-dev/framy:<tag>
docker inspect --format '{{index .RepoDigests 0}}' ghcr.io/asterfield-dev/framy:<tag>
```

The package `ghcr.io/asterfield-dev/framy` is public, so any account on the
host pulls a digest without logging in, and `ws04 deploy` pulls the one
`FRAMY_IMAGE` names; pulling the tag first only warms the layers. Should the
package ever be private again, a deploy straight to a digest answers `403` on
a blob when the account doing it (root, for `ws04 deploy`) cannot read the
package: an access problem that looks like a missing blob, fixed with
`sudo docker login ghcr.io`.

Without a shell on the host, the API answers the same question:

```sh
gh api /orgs/asterfield-dev/packages/container/framy/versions \
  --jq '.[] | select(.metadata.container.tags[]? == "<tag>") | .name'
```

The variable has no default. An unset one stops the stack with a message naming
it, rather than quietly starting something else.

### Rolling back

Set `FRAMY_IMAGE` to the previous digest and deploy again. That is the whole
rollback — the images are still on the host, and nothing is rebuilt. Then publish
a patch that fixes what went wrong; never retag or delete the bad release.

Migrations stay applied. The release notes say when one keeps the previous
release from working: v0.1.0-alpha.2 changed the album cache's key, and
v0.1.0-alpha.1 on top of it cannot write that cache.

The manifest is part of a rollback when a release changed it. An image of
v0.1.0-alpha.4 or older does not link the bot's Bot API directory
(`BOT_API_BOT_DIR`), so with a newer manifest it finds no files directory and
stops at start. Rolling back to one of them takes its own manifest too:
`git show v0.1.0-alpha.4:deploy/ws04/compose.yaml`, copied to the host before
the deploy. That manifest builds the database URL from `FRAMY_CORE_PASSWORD`
in `.env`, where the newer one reads `secrets/database-url`, so the line
stays in `.env` while a rollback to it may be wanted.

### What this stack needs to exist

| | |
|:--|:--|
| Stack | `framy` — `/opt/stacks/framy` |
| Manifest | `deploy/ws04/compose.yaml` in this repository, copied to the host; its header lists the `.env` variables and the files in `secrets/` |
| Env file | `.env` on the host, never in git; file secrets beside it, owned by uid 101 |
| Networks | `core_net` (core-postgres), `management` (the Cloudflare Tunnel for `framy.asterfield.dev`), `telegram_bot_api_net` (the self-hosted `telegram-bot-api`) |
| Storage | R2 buckets `framy` (inputs and results), and the clips' own bucket when `R2_INCOMING_BUCKET` names one (docs/design.md, Storage); `work/` and `anim/` beside the manifest; the bot's own media directory of `telegram-bot-api`, as the volume `framy_bot-api` |
| Backups | The host's daily `ws04-backup`: `pg_dumpall` of `core-postgres`, which holds the `framy` schema, and a copy of `/opt/stacks`, both in restic on Google Drive. The KEK must stay out of it: the copy of `/opt/stacks` has to leave out `secrets/kek` of `framy` and `framy-test` and any copy of it beside them, and the KEK's own copy is kept apart (docs/design.md, Backups). Since 6 November `/opt/ws04-backup/backup.py` leaves out `opt/stacks/framy*/secrets/kek*` and `opt/stacks/framy*/kek*`, and the KEK's copy is age-encrypted in the operator's `ws04-stacks` (`framy/secrets/kek.age`, with the stack's other secrets; `refresh.sh` there takes them). A restore was tried on 2 December: a `pg_dump` of the schemas `core` and `framy` together went into an empty database with every row (#28). The `framy` schema alone does not restore into an empty database, since its tables refer to `core.person`; `pg_dumpall` has both |
| Database | core migration `019_framy.sql` applied; `secrets/database-url` holds framy_core's URL, with the password `FRAMY_CORE_PASSWORD` of core's `.env`. It is a file, not a variable, so `docker inspect` does not show it |
| Test bot | `framy-test` (`deploy/ws04-test/compose.yaml`) on the same schema with `FRAMY_STACK=test`, the same KEK, the same R2 bucket and the same local `telegram-bot-api` (its own token and directory, as production's; below); it applies the migrations of `dev` before production does, so they are additive (docs/design.md, Stacks) |
| Ports | `8080` for the tunnel, never published to the host; `9090` for `/metrics` on `127.0.0.1` inside the container, never on a network |
| Proxies | `TRUSTED_PROXIES` in `.env`: the address of `cloudflared-ws04-management` on `management`, fixed in the tunnel's own stack (`ipv4_address`; Docker 29.0.4 and newer give one on a network whose subnet was never set, as `management`'s was not), the same in both stacks' `.env`. Not the network's range: every site of the host is on it, and any of them could name a visitor's address. Without it the rate limits see cloudflared's address instead of the visitor, and the log says so once |
| Outbound | HTTPS to `openrouter.ai` for the hourly catalog sync, which needs no key, and to `ranky.asterfield.dev` for the places of the models, once an hour as well (`RANKY_PLACES_URL`; empty turns it off). With `ASTERFIELD_ISSUER`, HTTPS to the Asterfield account, for a sign-in and for the keys its events are checked with |
| Asterfield account | Only with `ASTERFIELD_ISSUER` in `.env`: a client of the account for each stack (`framy`, `framy-test`), with `<SITE_URL>/auth/asterfield/callback` and `<SITE_URL>/auth/asterfield/events`, and its secret in `secrets/asterfield-client-secret`. The Telegram Login client stays. Taking the variable out of `.env` and starting the stack again brings Telegram Login back and signs nobody out (docs/design.md, Accounts), also not whoever signs out in the account from then on: below |

**Going back from the Asterfield account.** Without `ASTERFIELD_ISSUER` framy
has no `/auth/asterfield/events`, and the account's events get a 404. So
whoever presses "Sign out everywhere" in the account meanwhile, or takes a way
to sign in off it because somebody else has it, stays signed in to framy on
every device, and so does that somebody, with every `framy login`. The account
says nothing of it to the person. What to do:

- **It is for hours or days.** Put the variable back within 7 days. The account
  repeats an event for that long, every 6 hours at the end, and framy then ends
  what began before the moment it happened, and not who signed in since.
- **It is for longer, or for good.** After 7 days the account gives an event up,
  and nothing ends those sessions but their 30 days without a visit (90 for a
  CLI). Right after going back, end every session that could be one of them, and
  the people sign in again with Telegram:

  ```sql
  -- whoever has an account, all of their sessions and CLIs
  DELETE FROM framy.session s USING framy.asterfield_person p
   WHERE s.user_id = p.user_id OR s.user_id = ANY (p.telegram_ids);
  ```

- **Somebody asks now.** Sign out everywhere in framy's own settings works
  without the account and ends every session and CLI of the person.

**When the account's signing key was stolen.** Whoever has it signs in to framy
as anybody, and can let a CLI in for months. The whole order, with the new key,
is in the account's `docs/run.md` (Keys); framy's part is this:

1. Stop `framy` and `framy-test` before the account gets its new key. A running
   framy takes the stolen one until it is stopped, and both stacks have one
   database.
2. While they are stopped, end everything that came through the account: the
   sessions of the site, the CLIs let in from them, and those let in that have
   not collected their token. Telegram Login from before the account, the Mini
   App and the CLIs let in from there did not need the key and stay.

   ```sql
   -- everything that came through the account
   DELETE FROM framy.session WHERE token_hash IN (SELECT token_hash FROM framy.asterfield_session);
   DELETE FROM framy.device_login WHERE device_hash IN (SELECT device_hash FROM framy.asterfield_device);
   ```

3. Start them when the account runs with the new key. framy reads it at the
   first sign-in, and everybody signs in once more. Works, settings and
   connected keys are where they were. Runs made meanwhile, and a model key
   connected meanwhile, may be the thief's: framy cannot tell.

framy talks to the family's own `telegram-bot-api` in `--local` mode. The cloud
Bot API downloads files only up to 20 MB and uploads up to 50 MB; photos sent
as files and finished videos go past that.

Such a server answers `getFile` with a path on its own disk, so framy needs
`BOT_API_FILES_DIR`, the server's path, and the bot's media directory, and
checks at start that it can write in it. That directory is named after the
token, so the manifest mounts it as a volume under a neutral name
(`BOT_API_BOT_DIR`) and framy links the server's path to it: no mount of the
container shows the token. A token is logged in on one server at a time, so
the bot moves onto the server once, before its first start there:

```sh
# the cloud server lets the token go; it takes it back only after 10 minutes
curl -s "https://api.telegram.org/bot$(cat secrets/bot-token)/logOut"
# the media directory, which the volume needs before the first start
install -d -o 101 -g 101 "/opt/stacks/telegram-bot-api-next/files/$(cat secrets/bot-token)"
```

The test bot goes through the same server, so the path production relies on is
walked first on the test bot. Its manifest is production's in everything but
the token: it runs as uid 101 too (the files in its `secrets/` and the
directories `work/` and `anim/` beside the manifest belong to 101, where named
volumes belonged to the image's uid 10001), and `BOT_API_TOKEN` in its `.env`
is the test bot's token. An image from before `BOT_API_BOT_DIR` (v0.1.0-alpha.4
and older) does not run with it. The move, once, from the stack's directory
`/opt/stacks/framy-test`, with the stack down:

```sh
# the cloud server lets the token go; it takes it back only after 10 minutes
curl -s "https://api.telegram.org/bot$(cat secrets/bot-token)/logOut"
chown -R 101:101 secrets
install -d -o 101 -g 101 work anim "/opt/stacks/telegram-bot-api-next/files/$(cat secrets/bot-token)"
# BOT_API_TOKEN=<the same token> in .env, then
ws04 deploy framy-test --yes
```

The volumes `framy-test_work` and `framy-test_anim` hold nothing but working
files and can go afterwards. To move the test bot back to the cloud server,
log it out of the local one first (the same `logOut`, sent to the local
server instead of `api.telegram.org`), wait ten minutes, give `secrets/` back
to uid 10001 (`chown -R 10001:10001 secrets`, since the old manifest runs as the
image's user and cannot read files of 101 at mode 0400), and use the manifest
of the release from before this.

Files live in R2, not on the host, and the bucket `framy` is itself their copy
off the home server. The database is in core-postgres, which the home server's
daily backup dumps to Google Drive; that backup must not hold the KEK too
(docs/design.md, Backups).

### Moving to asterfield.dev

The site leaves `framy.ws04.cc` for `framy.asterfield.dev`, and the test site
`framy-test.ws04.cc` for `framy-test.asterfield.dev`, in the release that
brings the sign-in with the Asterfield account: a cookie belongs to one
address, so people sign in again, once for both. The code knows its address
from `SITE_URL` alone. The old names stay on the same container until nobody
uses them: programs, webhooks and the command lines already installed call
them and follow no redirect. Take the steps in this order, each for the test
site first.

1. **The new names.** The tunnel `ws04-management` has the public hostnames
   `framy.asterfield.dev` (`http://framy-bot:8080`) and
   `framy-test.asterfield.dev` (`http://framy-test-bot:8080`) since 1 January
   2027, beside the old two, which stay. `TRUSTED_PROXIES` stays, since the
   tunnel's container is the same. Until the deploy a temporary redirect rule
   (302) in the zone `asterfield.dev` leads `framy.asterfield.dev` to
   `framy.ws04.cc`; `framy-test` is not in it. In the new zone Bot Fight Mode
   is off (docs/design.md, Rate limits), IP geolocation is on and nothing adds
   a script to a page.
   *Check:* `curl -s https://framy-test.asterfield.dev/healthz` answers as the
   old name does, before the deploy too. A price asked there without a sign-in
   comes in the currency of your country. `curl -sI https://framy.asterfield.dev/`
   is a 302 to the old name.
   *Back:* nothing uses the new names yet, they can stay.
2. **The buckets.** Add `https://framy.asterfield.dev` and
   `https://framy-test.asterfield.dev` to the CORS rule of `framy`, and of
   the clips' bucket when `R2_INCOMING_BUCKET` is set. Keep the old origins:
   a Mini App opened by an old button still sends clips from there.
   *Check:* `go test -tags r2live -run 'LivePresigned|LiveIncoming' ./internal/r2`,
   which asks with the new origin.
   *Back:* nothing to undo, an origin more does no harm.
3. **BotFather**, for @framytest_bot and @framyin_bot. In the Login Widget's
   Allowed URLs add the new site and its `/auth/callback` beside the old ones.
   With the Asterfield account on it is needed only for going back to Telegram
   Login. If the bot has a Main Mini App, its URL becomes the new one. The
   menu button and the buttons of `/start` are framy's own work: it sets them
   from `SITE_URL`.
   *Check:* without `ASTERFIELD_ISSUER`, Sign in comes back to the new name
   signed in. `getMe` says `has_main_web_app`.
   *Back:* the old URLs are still there.
4. **The Asterfield account.** The clients `framy` and `framy-test` have
   `<SITE_URL>/auth/asterfield/callback` and `<SITE_URL>/auth/asterfield/events`
   with the new names, and `ASTERFIELD_ISSUER` in `.env` is
   `https://account.asterfield.dev`.
   *Check:* before the deploy,
   `curl 'https://account.asterfield.dev/oauth/authorize?client_id=framy'` says
   "This is not an address of the service." when the account has framy's
   secret. "No service of ours is called this." means that it does not, and
   Sign in would lead to that line. The same with `framy-test`. After the
   deploy, sign in, then sign out everywhere in the account: framy is signed
   out too. On the test site do that last: both stacks have one database, so it
   signs you out of production and of `framy login` as well.
   *Back:* above, Going back from the Asterfield account.
5. **The temporary rule.** For `framy` only, right before its deploy: take
   `framy.asterfield.dev` out of the temporary rule in the zone
   `asterfield.dev`. **Never deploy the new `SITE_URL` while it is in there**:
   the page at the old name sends a browser to the new one (`boot.js`), the
   rule sends it back, and it goes round without end. Until the deploy the new
   name then shows the old release, where a sign-in does not end, so leave no
   time between the two.
   *Check:* `curl -sI https://framy.asterfield.dev/healthz` is a 200 and not a
   302.
   *Back:* put the name back into the rule, but only while the old `SITE_URL`
   runs.
6. **The deploy.** Copy the manifest of the release to the host with the new
   image, since `SITE_URL` is in it. ranky's new name has to answer by then
   (`RANKY_PLACES_URL`, also if `.env` sets it), or the picker shows no places
   until it does.
   *Check:* `curl -s https://framy.asterfield.dev/install.sh | grep asterfield.dev`
   names the new site, and so does the same under the old name. After a video
   made with an OpenRouter key `framy_openrouter_hooks_total{result="woken"}`
   in `/metrics` is one more. After `framy update` from the release before,
   `framy status` says who is signed in.
   A `framy login` of v0.1.0-alpha.41 or older prints the link and does not
   open the browser any more, since it opens only the address it knows.
   *Back:* the previous digest with its own manifest (Rolling back). People
   are then on the old name again, with the cookies they had. The temporary
   rule comes back after the old `SITE_URL`, not before, and for pages alone:
   a command line already updated asks `/api/` and `/auth/` at the new name and
   follows no redirect. Once the redirect of step 7 was a 301 it never comes
   back: a browser that kept the 301 would go round without end.
7. **The redirect**, in the zone `ws04.cc` (Rules, Redirect Rules), one rule
   for each site. Custom filter expression:

   ```
   (http.host eq "framy.ws04.cc" and http.request.uri.path in {"/agents" "/auth/login" "/oauth/openrouter/start"})
   ```

   Then: Dynamic,
   `concat("https://framy.asterfield.dev", http.request.uri.path)`, 302,
   Preserve query string on. Make it 301 once nobody means to go back: a
   browser keeps a 301 after the rule is gone.
   *Check:* `curl -sI 'https://framy.ws04.cc/auth/login?return_to=/library'` names
   the new site with the query, and `/`, `/healthz`, `/cli/latest.json` and
   `/api/catalog` answer 200 under the old name. In Telegram, open framy by a
   button of a message from before the deploy, on a phone: the button under
   the page is there, and a run starts.
   *Back:* switch the rule off, **before the old `SITE_URL` comes back**. Left
   on, it starts each sign-in at the new name and the old `SITE_URL` ends it at
   the old one, so every try says that it ran out.
8. **The Cache Rule** for `/cli/` (above) in the new zone. The one in
   `ws04.cc`, if it is there, stays as long as the old name.
   *Check:* the `curl` above, twice.
   *Back:* switch it off, the builds then come from the server.

**Why the rule names three paths and not every page.** Since 20 July 2026
Telegram takes the methods of a Mini App only from the origin it was opened at
(Bot API 10.2, read on 1 January 2027). A Mini App that a redirect moved would
have no main button, no back button and no link out. The edge cannot tell it
from a browser: what makes it one is in the fragment, which is never sent. So
the page decides (`boot.js`): a browser goes on to the new name with its path,
query and fragment, and a Mini App stays and works where it is.

What framy answers under the old name, by `TestEveryRouteAnswersUnderAnotherHost`,
`TestBrowserMoved` and `TestBrowserMovedMini`, and for the sign-ins under way by
a trial with a made-up provider on 1 January 2027:

| Path | Under the old name |
|:--|:--|
| `/`, `/library`, `/link`, `/r/<id>` | The page, which takes a browser to the new name and leaves a Mini App. Not for the rule |
| `/auth/login`, `/oauth/openrouter/start` | The rule. Without it the cookie is the old name's and the answer comes to the new one, so the first try says that it ran out |
| `/agents` | The rule. Without it the page shows, with the new address in its text |
| `/oauth/openrouter/callback` | A connection begun before the deploy ends. Not for the rule: its cookie is the old name's |
| `/auth/callback` | A sign-in begun before the deploy fails, and the next press works. 10 minutes at most |
| `/hooks/or/*`, `/hooks/fal/*` | The same. A run started before the deploy names the old address for as long as it lasts |
| `/api/*`, `/auth/device`, `/auth/device/token`, `/auth/miniapp`, `/auth/logout` | The same, with a token or a cookie of the old name |
| `/cli/*`, `/install.sh`, `/install.ps1`, `/llms.txt` | The same. An installed `framy update` asks for `/cli/` here |
| `/healthz`, `/assets/*`, `/share/*`, `/csp-report` | The same |

Nothing to change: OpenRouter's sign-in has no list of addresses, OpenRouter
and fal get the webhook's address with each run, the GitHub repository links
to the bot, and the watch from outside asks `ws04.cc/healthz`.

**When the old names go**, the hostnames, the redirect rules, the Cache Rule in
`ws04.cc` and the old origins of the buckets go together, and `formerURL` in
`internal/cli/session.go` and the line in `boot.js` after them. Buttons under
messages from before the move and command lines never updated stop working
that day.

### Keeping the host clean

The host's disk is shared by every service on it, and the nightly backup
copies `/opt/stacks` whole (Backups, above), so what is left beside a stack
costs space twice and keeps secrets and people's data with no use.

- **No copies beside a stack.** `ws04 deploy` keeps the manifest and `.env`
  of every deploy in `/opt/stacks/.ws04/deploy-snapshots/`, which is what a
  rollback takes. A copy made by hand (`.env.bak-…`, `compose.yaml.bak-…`)
  is one more copy of the stack's settings in every backup; when a change by
  hand needs one, it is deleted once the change has held. A copy of
  `secrets/kek` is never kept there.
- **Images.** Nothing is built on the host, so the images there are the ones
  pulled by digest. Keep the ones production and the test bot run and the
  previous release's for a rollback, and remove the rest. The
  `framy:test-<commit>` images were built on the host before the release
  workflow, and nothing mounts the Go caches `framy-live-gocache` and
  `framy-live-gomod`.
- **Volumes.** A volume nothing mounts is removed once whatever it held has
  a home. `framy-test_pgdata` is the test bot's own database from before it
  moved onto production's schema on 2 November; its rows were carried over,
  so it holds people's data of that time and nothing else needs it.

```sh
ws04 docker -- images --format '{{.Repository}}:{{.Tag}} {{.Size}}' | grep framy
ws04 docker -- volume ls --filter dangling=true --format '{{.Name}}' | grep framy
```

### Checking what is running

```sh
ws04 container list                    # health of everything
ws04 logs framy-bot --since 1h
ws04 docker inspect -f '{{.Config.Image}} {{index .Config.Labels "org.opencontainers.image.version"}} {{index .Config.Labels "org.opencontainers.image.revision"}}' framy-bot
```

The last line prints the digest the container runs, its version and its
commit, and nothing else: a whole `inspect` prints the environment and the
mounts too, which is more than a terminal or a transcript should hold.

The metrics and the service's own account of its health answer inside the
container only. The public `https://framy.asterfield.dev/healthz` says just
`{"ok":true}` or `{"ok":false}`; the one beside the metrics gives each part,
the version and the commit, which should agree with the labels above. If they
do not, something was deployed by hand.

```sh
ws04 container exec framy-bot -- wget -qO- http://127.0.0.1:9090/healthz
ws04 container exec framy-bot -- wget -qO- http://127.0.0.1:9090/metrics
```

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

CI additionally runs `go mod verify`, `govulncheck`, the Docker build and a
scan of the image's packages (below).

For `beta`, `rc`, and stable, on the test bot: an image on the site, in the
Mini App and by `/img` on an album in a group; a run on a pasted key and one on
an OpenRouter connection; a person without a key led to connect one; the estimate shown before each run compared with the
cost the provider reported after it.
