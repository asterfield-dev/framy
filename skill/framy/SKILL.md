---
name: framy
description: Make or edit images, videos and speech with AI models through framy, a command line program that states the price before every run. Use it when the person asks you to generate, draw, restyle or change the content of a picture, photo, logo or illustration, to generate a GIF, to make, edit, extend or animate a video clip with AI, or to read a text aloud as a voiceover or narration. Not for charts, diagrams, icons or SVG that code can draw, and not for cropping, resizing, converting, compressing or trimming files or screen recordings, which local tools do.
metadata:
  framy-version: "{{version}}"
---

# framy

`framy` makes images, videos and speech with many AI models. It tells you the price and the payer before a run and keeps the results as files. `framy --help` lists the commands and `framy <command> --help` the flags and an example. Run it only for what the person asked for: every run spends their money, on one of their own keys.

## Sign in

1. `framy status`. Exit 3 with `sign_in` means nobody is signed in.
2. `framy login --json` ends at once with exit 3 (`authorization_pending`); `error.extra` has `verification_uri_complete`, `user_code` and `resumed`. Give the person the link and the code. They open the link, check that the page shows the same code, and confirm. If the person sees your words only when your turn ends, give them in your reply, end the turn, and do step 3 in the next one.
3. `framy login --json` again waits up to 100 s on the same code. Exit 0 means signed in. Exit 3 with `resumed: true` means not confirmed yet: run it again, and remind the person of the link after a few rounds. Exit 3 with `resumed: false` is a new code, because the old one expired after 10 minutes: give the person the new link and code. `access_denied` means the person refused: ask them before you start again.
4. Never ask for, print or copy the token.

## The pipeline

1. `framy status`: the connected keys and their spending. With no key connected nothing can run: ask the person to connect one in the settings on the site.
2. Choose a model, never from memory or by a famous name: models come and go every hour. `framy pick --kind image` (or `video`, `speech`) gives a few that fit, spread from the cheapest to the dearest, each with a reason. See Choosing a model.
3. `framy model <id>`: the card with every input, field, value, default and price. Read it before you set a field. Its `example` is a command that runs the model.
4. `framy image "a red fox" --model <id> --dry-run`: the plan, with the payer, every field resolved and the price. Nothing is made or charged. If `plan.refusal` is set the run would be refused: fix that first. `plan.estimate` is the price of the whole run, every `--count` result included. Use `framy video` for a clip, `framy speech` for a voice (Voices below), and `framy quote --models a,b,c` to price one run on several models.
5. The same command without `--dry-run` makes it. Add `--no-wait` for a video or anything slow: `data.run.id` is then what `framy wait` takes.
6. Look at the contact sheet first (`sheet` in the result, one picture of every result; `sheet_cells` says which result each numbered cell shows), then open only the files you need. `framy sheet <run> --frames 16 --density high` makes another one later, and `framy open <run>` shows the run's page to the person.
7. For another result or a change, one thing at a time: `framy again <run>` (the same request, the same seed), `framy vary <run> --count 4` (4 runs, each with a new seed; the model needs a `seed` field), either also from the `<run>-<n>.framy.json` beside a result, `framy video --continue <run>` to go on from a clip, or the same command with one field changed. Dry-run these too (`framy vary <run> --count 4 --dry-run`) and apply the money rule as for a new run. A command that got an answer, run again, starts a new run and costs again: for another result of the same request use `again` or `vary`. A command whose outcome is unknown (exit 6, interrupted) can be run again as it is, when its hint is that command: within 10 minutes it returns the same run, not a second charge. `vary` is the exception: its hint is `framy jobs --running`, which also lists a run of it whose answer was lost.
8. Tell the person what was made, where the files are, and what it cost and who paid: `charge.label` of the run says it the way they read it. `url` of the run is its page on the site.

## Choosing a model

- Say what the job is: `--can` takes an ability (`edit`, `animate`, `transparent`, `svg`, `upscale`, `cutout`, `layers`, `depth`, `reframe`, `relight`, `avatar`, `dub`, `stems`, `isolate` and more; `framy fields` has them all under `does`), a role or a field (`--can start,end,sound`). `framy models --search "lip sync"` looks by words. Many jobs have a tool made for them: look before you ask a general model in words.
- Read the facts of each: `does`, `up_to` (the most it gives), `takes`, `price` with `price_for` (`usd_per_second` for a video), and `weight`: `light`, `medium` or `heavy` is its price beside the others of its kind, not its quality. framy recommends no model, so neither a price nor a place in the list says which is better.
- Match the weight to the job: a light model with a low `--res` for drafts, tries and many variants; a heavier one for a final picture, small text, many references, a long or exact clip. When you are not sure, dry-run two or three with `framy quote --models a,b,c` and tell the person the choice and the prices.

## Inputs and fields

- Inputs are roles, each a flag that takes a file (a path, `812-1` for the first result of run 812, or `@123` for a file framy has): `--ref` (a picture, clip or sound the model follows), `--start`, `--end` (first and last frame of a video), `--source` (the video or sound to edit or transform). Editing a picture is `framy image --ref`, editing a video is `framy video --source`, going on from a video is `--continue <run>`. There is no edit command.
- Settings are one vocabulary on every model: `--aspect`, `--res`, `--duration`, `--sound`, `--count`, `--seed`, `--format` and more. `framy fields` lists them with their meanings, and the card says which the model has. Use only these names, never a provider's (`aspect_ratio`, `size`). A field the model lacks is refused (`unsupported_field`) and so is a value it does not take (`bad_value`); both name what is allowed.
- Nano Banana 3 also takes a picture apart, each a model of its own that needs one `--ref` and no words: `gemini-nano-banana-3-maps` (`--map-kind depth`, `normals` or `objects`), `gemini-nano-banana-3-cutout` and `gemini-nano-banana-3-layers`.
- A depth map comes as a rainbow. `framy depth 812-1 --at 640,360` (or a file) turns it into meters, free and on this machine: the nearest, median and farthest distance, a grid, any pixel, and grey maps as files. They are the model's estimate.
- Where results are unlike (layers, tracks), each has a `name` (`background`, `red car`, `voice`), and a layer a `box`.
- A dry run reads local files and uploads nothing. Only the real run uploads.

## Several runs at once

`framy image --prompts shots.txt --model <id> --dry-run` (`video` and `speech` too) prices up to 20 runs in one answer: a line is a prompt, or a JSON object with its own fields, as `{"prompt": "a fox", "aspect": "16:9", "ref": "812-1"}`. Tell the person the one total, then run it without `--dry-run`: it starts them all and waits for them. If it stops midway (`error.runs` lists what started), never run it again as it is, which would charge those again: give it only the lines from `extra.line` on. For one request in several variants use `--count` or `framy vary`.

## Voices

`framy speech "<text>" --model <id> --voice <voice>` reads a text aloud into a sound file; a long text comes from `--prompt-file <path>` (`-` reads stdin). Voice tools (such as Voice Changer, Voice Isolator and Dubbing) take `--source <file>` and no text prompt (a prompt is refused); Dubbing needs `--language`, the language it dubs into, and makes dubbed audio even from a video clip. They hear the speakers in the recording, so they need the person's word like a clone does (below). The same pipeline applies: pick (`--kind speech --language <tag>` for the language of the text, as `uk` or `pt-BR`), card, `--dry-run`, run. Never invent a voice: `framy voices <model>` lists them (`--search "female warm"` narrows a long list by what a voice is like), and `framy voices <model> --sample <voice>` saves a free recording the person can hear before paying, and the output names the file. `--language`, `--speed`, `--direction` (how to read) and `--second-voice` work where the card has them; with a second voice the text is a dialogue, each turn a line `Name: words`. One run takes at most the card's `speaking.max_chars` characters: split a longer text and say how many runs it makes and their total price. A free voice (S3 Pro) past OpenRouter's daily limit on free models fails with `free_daily`: nothing was charged, and the hint is the same command on its paid twin as a dry run; show the person that price before running it. A sound has no contact sheet and is not sent to Telegram. `again` makes it once more, and `vary` works on a voice whose card has a `seed` field (ElevenLabs text to speech does).

To speak with someone's own voice, on a model whose card says it takes one, give a recording with `--clone <file>` and no `--voice`. Run it with `--dry-run` first (any run that has a `consent` in its plan, a Voice Changer, Voice Isolator or Dubbing run on a recording included, goes the same way): the plan's `consent.consent_text` is what the person must confirm, that the voice is theirs or that they may use it. Show them that text with the price, and only after they say yes add `--voice-consent <consent_version>`. Never add it on your own, and ask again for another recording or a run made again.

## The first run of a model

A run on a model whose current card this machine has not shown is refused with `inspect_first` (exit 8), with the card in `error.card`. Read it, fix any field or input it does not take, then dry-run the command (step 4) before you run it: the gate does not check the price. A dry run prints the card too, so the pipeline never meets the gate.

## Money

- The plan names the payer: one of the person's own keys; framy pays for no run. `--pay openrouter|openai|gemini|xai|alibaba|elevenlabs|fal` names one (`xai` is SpaceXSI, `alibaba` is Alibaba Token Plan, `elevenlabs` is ElevenLabs, `fal` is fal.ai; ElevenLabs image and video models need an ElevenLabs Pro+ key with Image & Video permission); the default `auto` takes the cheapest key. `--pay free` is refused with `free_gone`: framy had a free allowance until 10 December 2026.
- Before a paid run (`again`, `vary` and `--continue` included) whose `plan.estimate.shown` is over 0.25 USD, or whose estimate is `from` or `unknown`, tell the person the price, the payer and that it is an estimate if it is one, and wait for their yes, unless they already agreed to a budget in this conversation. A video costs more than an image: dry-run every one.
- `--max-usd 0.20` on a run, `again`, `vary` or `--prompts` refuses it before any charge (`over_cap`, exit 4) when all of it could cost more. Give it when the person named a budget.
- Never loop on a refusal, and never repeat a refused command unchanged, with one exception: after `payer_changed` or `price_changed` (exit 4), show the person the new plan in `error.plan`, and once they agree under the rule above, run the `hint`, which is the same command with `--dry-run`, then the command without it. A run sends what its dry run showed, so a payer or a price that changed since is refused again, never charged.
- Never switch `--pay` to get past a refusal or to spend a key the person did not expect.

## Waiting

`framy wait <run>...` follows runs and gives up waiting (not the runs) after `--timeout`, 100 s by default, because a shell tool may stop a command after about two minutes. Keep `--timeout` under your shell tool's own limit; to wait longer, raise that limit first. Exit 7 (`wait_timeout`) means the runs go on, or their files did not all come, listed in `error.runs`: run `framy wait` on them again, it is safe to repeat and goes on from where a file stopped. A run without `--no-wait` waits the same way. `framy jobs --running` lists runs in progress (a line each; `framy get <run>` gives one whole), `framy cancel <run>` stops the queued ones. A run that made some results and lost others ends with the code of the failed job, and `data` of its result line holds the results that came: `framy get <run>` brings the files, and its `charge` says what they cost.

## Exit codes

| Exit | Meaning | What you do |
|:--|:--|:--|
| 0 | Done | Go on |
| 1 | framy or the provider failed | Tell the person. Trying again may cost money |
| 2 | The command was wrong, or an id does not exist | Fix the command (`framy <command> --help`) |
| 3 | The person must act: sign in (see Sign in), `cli_too_old` (run `framy update`), or use the site | Tell them what to do and wait for them |
| 4 | Paying: nothing to pay with (`no_payer`), a key that cannot pay, `--pay free` (`free_gone`), the price or the payer changed, over `--max-usd` (`over_cap`) | Tell the person what `message` says and their choices: connect or replace a key on the site, or tell you which payer to use. Never switch the payer yourself |
| 5 | Refused: a field, a value, an input, or the provider | Change what was refused, as `field`, `allowed`, `min` and `max` say. For `moderation`, `faces` or `region`, tell the person what was refused and change the prompt or inputs only as they say. Never reword a prompt to get it past a filter |
| 6 | framy or the provider is busy or down, or the network failed | Run the `hint` once, after `extra.retry_after` seconds when it is there: the same command only when the hint is that command, `framy jobs --running` when a run may have started. If it exits 6 again, stop and tell the person |
| 7 | `wait_timeout` | `framy wait` on `error.runs` again |
| 8 | `inspect_first` | Read `error.card`, dry-run, then run |

## Output

framy prints one JSON object when it sees it runs under an agent or without a terminal: `{"ok": true, "data": ...}` or `{"ok": false, "error": {"code", "message", "hint", ...}}`. If you get text, add `--json` to every command or set `FRAMY_OUTPUT=json`. Commands that wait print one JSON line per change and a `heartbeat` every 30 s, and the last line is the `result`. Act on `code`, not on the words of `message`. `hint` is the next command to run (follow it, do not guess), unless the table above says to ask the person. `field`, `allowed`, `min`, `max` and `plan` say what to change.

Results are downloaded into `./framy-out` (`--out`) as `<run>-<n>.<ext>`. When something is off, `framy doctor` checks the install, the token, the server, the version and this skill.
