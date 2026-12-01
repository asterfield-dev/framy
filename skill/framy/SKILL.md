---
name: framy
description: Make or edit images and videos with framy, a command line program that runs many AI models and states the price before every run. Use it when the person asks you to generate, draw, render, restyle or edit a picture, photo, logo or illustration, to make a GIF, or to make, edit, extend or animate a video clip. Not for charts, diagrams or SVG that code can draw.
metadata:
  framy-version: "{{version}}"
---

# framy

`framy` makes images and videos with many AI models. It tells you the price and the payer before a run and keeps the results as files. `framy --help` lists the commands and `framy <command> --help` the flags and an example. Run it only for what the person asked for: past the free allowance a run spends their money.

## Sign in

1. `framy status`. Exit 3 with `sign_in` means nobody is signed in.
2. `framy login --json` returns at once with exit 3 (`authorization_pending`); `error.extra` has `verification_uri_complete` and `user_code`. Give the person both. They open the link, check that the page shows the same code, and confirm.
3. Run `framy login` again: it waits up to 100 s for them. Exit 3 again means not yet, run it again (the code lasts 10 minutes). Exit 0 means signed in. `access_denied` or `expired_token` means start over at step 2.
4. Never ask for, print or copy the token.

## The pipeline

1. `framy status`: free runs left and when the next one frees, the connected keys and their spending.
2. Choose a model, never from memory: models come and go every hour. `framy pick --kind image` (or `video`; also `--can start,end,sound`, `--max-usd 0.10`, `--fast`) lists fitting models best first, each with a reason. `framy models` lists everything.
3. `framy model <id>`: the card with every input, field, value, default and price. Read it before you set a field. Its `example` is a command that runs the model.
4. `framy image "a red fox" --model <id> --dry-run`: the plan, with the payer, every field resolved and the price. Nothing is made or charged. Use `framy video` for a clip. `framy quote --models a,b,c` prices one run on several models.
5. The same command without `--dry-run` makes it. Add `--no-wait` for a video or anything slow, then `framy wait <run>`.
6. Look at the contact sheet first (`sheet` in the result, one picture of every result, its cells numbered like the files), then open only the files you need.
7. Change one thing at a time: `framy again <run>`, `framy vary <run> --count 4` (new seeds), `framy video --continue <run>` to go on from a clip, or the same command with one field changed.
8. Tell the person what was made, where the files are, what it cost and who paid (`charge` of the run). `url` of the run is its page on the site.

## Inputs and fields

- Inputs are roles, each a flag that takes a file (a path, or `@123` for a file framy has): `--ref` (a picture, clip or sound the model follows), `--start`, `--end` (first and last frame of a video), `--source` (the video to edit). Editing a picture is `framy image --ref`, editing a video is `framy video --source`, going on from a video is `--continue <run>`. There is no edit command.
- Settings are one vocabulary on every model: `--aspect`, `--res`, `--duration`, `--sound`, `--count`, `--seed`, `--format` and more. `framy fields` lists them with their meanings, and the card says which the model has. Use only these names, never a provider's (`aspect_ratio`, `size`). A field the model lacks is refused (`unsupported_field`) and so is a value it does not take (`bad_value`); both name what is allowed.
- A dry run reads local files and uploads nothing. Only the real run uploads.

## The first run of a model

A run on a model whose current card this machine has not shown is refused with `inspect_first` (exit 8), and the error carries the card. Read it and run the same command again. A dry run prints the card too. This happens once per model, and again when the model's fields change.

## Money

- The plan names the payer: the free allowance, or one of the person's own keys. `--pay free|openrouter|openai|gemini` names one; the default `auto` takes the free allowance first, then the cheapest key.
- Before a paid run of more than a few cents, say the price and the payer, and go on once the person has agreed. Say when the price is an estimate (`about`, `up_to`, `from`, `unknown`). A video costs more than an image: dry-run every one. `--count` and `vary` multiply the price.
- Never loop on a refusal, and never repeat a refused command unchanged.
- Never switch `--pay` to get past a refusal or to spend a key the person did not expect. `payer_changed` and `price_changed` (exit 4) come with the new plan: show it to the person and wait for their answer.

## Waiting

`framy wait <run>...` follows runs and gives up waiting (not the runs) after `--timeout`, 100 s by default, because a shell tool stops a command at about 120 s. Exit 7 (`wait_timeout`) means the runs go on: run `framy wait` again, it is safe to repeat. For a longer `--timeout`, first raise your shell tool's own timeout above it. A run without `--no-wait` waits the same way. `framy jobs --running` lists runs in progress, `framy cancel <run>` stops the queued ones.

## Exit codes

| Exit | Meaning | What you do |
|:--|:--|:--|
| 0 | Done | Go on |
| 1 | framy or the provider failed | Tell the person. Trying again may cost money |
| 2 | The command was wrong, or an id does not exist | Fix the command (`framy <command> --help`) |
| 3 | The person must act: sign in, `cli_too_old` (run `framy update`), or use the site | Tell them what to do and wait for them |
| 4 | Paying: no free slot, no connection, a key that cannot pay, price or payer changed | Show the plan or `framy status`. Never switch the payer yourself |
| 5 | Refused: a field, a value, an input, moderation, the provider | Change what was refused. Never repeat it unchanged |
| 6 | framy or the provider is busy or down, or the network failed | Follow the `hint`: the same command when it is safe to repeat, `framy jobs --running` when a run may have started. Never just retry |
| 7 | `wait_timeout` | `framy wait` again |
| 8 | `inspect_first` | Read the card in the error, then run again |

## Output

From a tool, a command prints one JSON object: `{"ok": true, "data": ...}` or `{"ok": false, "error": {"code", "message", "hint", ...}}`; `--json` forces it. Commands that wait print one JSON line per change and a `heartbeat` every 30 s, and the last line is the `result`. Act on `code`, not on the words of `message`. `hint` is the next command to run (follow it, do not guess), unless the table above says to ask the person. `field`, `allowed`, `min`, `max` and `plan` say what to change.

Results are downloaded into `./framy-out` (`--out`) as `<run>-<n>.<ext>`, each with a `<run>-<n>.framy.json` of the run, model, prompt, seed, every field, cost and payer. When something is off, `framy doctor` checks the install, the token, the server, the version and this skill.
