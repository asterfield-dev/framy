// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"fmt"
	"testing"
)

// waitingHelpers pick a model by its row and pill, and read the settings that
// wait for another (owner, 10 December 2026): a setting or a value that
// cannot go now stays in sight, not to be pressed, saying why.
const waitingHelpers = `
window.__quotes = [];
const fetch0 = window.fetch;
window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
const own = () => { for (let i = __quotes.length - 1; i >= 0; i--) { const it = __quotes[i].items.find((x) => x.pay); if (it) return it; } return null; };
const model = () => document.querySelector("#how .mname").textContent;
async function toKind(v) { document.querySelector("#kind > button[data-v=" + v + "]").click(); await wait(); }
async function pick(fam, pill) {
  document.querySelector("#how .mhead").click();
  await wait();
  const row = [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === fam);
  (pill ? [...row.querySelectorAll("button")].find((b) => b.textContent.trim() === pill) : row.querySelector(".fhit")).click();
  await until(() => document.querySelector("#picker").hidden);
  await wait();
}
async function payWith(p) { document.querySelector('#bar [data-seg="pay"] [data-v="' + p + '"]').click(); await wait(); }
async function choose(name, v) { document.querySelector('#how [data-seg="set-' + name + '"] [data-v="' + v + '"]').click(); await wait(); }
const row = (name) => document.querySelector('#how [data-k="h-f-' + name + '"]');
const waits = (name) => row(name)?.querySelector(".waits")?.textContent ?? null;
const note = (name) => [...document.querySelectorAll('#how [data-k^="h-off-' + name + '-"]')].map((x) => x.textContent).join(" / ");
// Every quote asked since mark, the composer's and the prices beside a choice alike.
const since = (mark, name) => __quotes.slice(mark).flatMap((q) => q.items).filter((it) => it.offer && name in (it.settings || {})).map((it) => String(it.settings[name]));
`

// TestBrowserWaitingSetting checks the settings a GIF of GPT Image 2.6 and a
// picture keep to themselves (owner, 14 December 2026): the background goes
// only with a picture's format, so a GIF has no row of it, sends none and asks
// no price of one, and a picture does not show the GIF's frames: the GIF's
// switch opens them.
func TestBrowserWaitingSetting(t *testing.T) {
	functional(t)
	runs := &fakeRuns{openai: true}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+waitingHelpers+`
	await pick("GPT Image", "2.6 Flare");
	await payWith("openai");
	const picture = { bg: !!row("background")?.querySelector(".tog"), frames: !!row("frame_count") };
	document.querySelector('#how .swrow[data-k="sw-gif"]').click();
	await wait();
	const mark = __quotes.length;
	await wait(600);
	return { model: model(), picture: picture.bg + " " + picture.frames, frames: !!row("frame_count"), background: !!row("background"), sent: own()?.settings?.background ?? "none",
	  quoted: since(0, "output_format").length > 0 && since(mark, "background").length === 0 };`)
	want := map[string]any{"model": "GPT Image 2.6 Flare", "picture": "true false", "frames": true, "background": false,
		"sent": "none", "quoted": true}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserQualityNames checks the five qualities of GPT Image 2.6 under
// their slider (owner, 14 December 2026): whichever is chosen, at any width,
// each is there by its name, none a dot, none over the next, and the row keeps
// its height as the thumb moves.
func TestBrowserQualityNames(t *testing.T) {
	functional(t)
	ts := fakeSite(t, (&fakeRuns{openai: true}).mount)
	for _, tc := range []struct {
		w    int64
		lang string
	}{{1440, "ru"}, {390, "de"}, {320, "ru"}, {320, "be"}} {
		w, lang := tc.w, tc.lang
		t.Run(fmt.Sprint(w, "/", lang), func(t *testing.T) {
			ctx := browserInit(t, ts.URL, w, 900, w < 960, "localStorage.setItem('framy.language', '"+lang+"');")
			got := js[map[string]any](t, ctx, pageHelpers+`
				const seen = (s) => [...document.querySelectorAll(s)].find((e) => e.offsetParent);
				seen("#how .mhead, #dtools .chipbtn:not(.set)").click();
				await wait();
				[...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "GPT Image").querySelector(".fhit").click();
				await wait();
				const go = seen("#picker .det .choose");
				if (go && !go.disabled) go.click();
				await until(() => document.querySelector("#picker").hidden);
				await wait();
				seen("#dtools .chipbtn.set")?.click();
				await wait();
				const row = () => document.querySelector('[data-k="h-f-quality"] .ticks');
				const bad = [], heights = new Set();
				for (let i = 0; i < 5; i++) {
				  row().children[i].click();
				  await wait();
				  const bs = [...row().children], at = bs.map((b) => b.firstElementChild.getBoundingClientRect());
				  heights.add(row().getBoundingClientRect().height);
				  bs.forEach((b, k) => {
				    if (b.classList.contains("hush") || !at[k].width) bad.push(i + ": no name at " + k);
				    if (k && at[k].left < at[k - 1].right + 2) bad.push(i + ": " + b.textContent + " runs into the one before");
				  });
				}
				return { bad: bad.join("; "), heights: heights.size, names: row().children.length };`)
			if got["bad"] != "" || got["heights"] != float64(1) || got["names"] != float64(5) {
				t.Errorf("%v", got)
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserWaitingValues checks values with Param.Needs: past 10 s LTX 2.5
// Fast needs 1080p or less, so at 4K the lengths from 12 s stay on the
// slider, the line under it says why, the slider passes over them, and none
// of them is quoted.
func TestBrowserWaitingValues(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+waitingHelpers+`
	await toKind("video");
	await pick("LTX", "2.5 Fast");
	[...row("resolution").querySelectorAll(".ticks button")].find((b) => b.querySelector("span").textContent === "4K").click();
	await wait();
	const mark = __quotes.length;
	const r = row("duration").querySelector("input[type=range]");
	const ends = [...row("duration").querySelectorAll(".rends span")].map((x) => x.textContent).join(" ");
	r.value = r.max; r.dispatchEvent(new Event("input", { bubbles: true })); r.dispatchEvent(new Event("change", { bubbles: true }));
	await wait();
	const now = row("duration").querySelector("input[type=range]");
	return { model: model(), ends, note: note("duration"), at: row("duration").querySelector(".rline b").textContent,
	  sent: own()?.settings?.resolution + " " + own()?.settings?.duration, over: since(mark, "duration").filter((x) => +x > 10).join(",") };`)
	want := map[string]any{"model": "LTX 2.5 Fast", "ends": "6 s 20 s", "note": "12 s, 14 s, 16 s, 18 s, and 20 s only with 720p and 1080p",
		"at": "10 s", "sent": "4K 10", "over": ""}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserWaitingLengths checks the lengths a start photo takes away from
// Gemini Omni 1.2: they stay on the slider, not to be had, and the line
// under it says the photo is why.
func TestBrowserWaitingLengths(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	document.querySelector("#kind > button[data-v=video]").click();
	await wait();
	document.querySelector("#how .mhead").click();
	await wait();
	[...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "Gemini Omni").querySelector(".fhit").click();
	await until(() => document.querySelector("#picker").hidden);
	await wait();
	(await until(() => document.querySelector('#bar [data-seg="pay"] [data-v="openrouter"]')))?.click();
	await wait();
	const before = [...document.querySelectorAll('#how [data-k="h-f-duration"] .rends span')].map((x) => x.textContent).join(" ");
	await dropOn("start", [await png(64, 36)]);
	await wait();
	const d = document.querySelector('#how [data-k="h-f-duration"]'), r = d.querySelector("input[type=range]");
	r.value = r.max; r.dispatchEvent(new Event("input", { bubbles: true })); r.dispatchEvent(new Event("change", { bubbles: true }));
	await wait();
	return { model: model(), before, after: [...document.querySelectorAll('#how [data-k="h-f-duration"] .rends span')].map((x) => x.textContent).join(" "),
	  note: [...document.querySelectorAll('#how [data-k^="h-off-duration-"]')].map((x) => x.textContent).join(" / "),
	  at: document.querySelector('#how [data-k="h-f-duration"] .rline b').textContent, sent: String(own()?.settings?.duration) };`)
	want := map[string]any{"model": "Gemini Omni 1.2 Flash", "before": "3 s 15 s", "after": "3 s 15 s",
		"note": "11 s, 12 s, 13 s, 14 s, and 15 s not with a start or end photo", "at": "10 s", "sent": "10"}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserWaitingByHand checks the cases the composer knows by hand:
// Ideogram 4.6's precise edit keeps the photo's shape and background, and
// HappyWan's fast mode is fal.ai's only.
func TestBrowserWaitingByHand(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+waitingHelpers+`
	await pick("Ideogram 4.6");
	const cv = document.createElement("canvas"); cv.width = 64; cv.height = 64;
	const dt = new DataTransfer();
	dt.items.add(new File([await new Promise((r) => cv.toBlob(r, "image/png"))], "p.png", { type: "image/png" }));
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	await wait();
	await choose("edit_precision", "high");
	const ideogram = [model(), waits("aspect_ratio"), waits("background")].join(" | ");
	await toKind("video");
	await pick("HappyWan");
	await payWith("alibaba");
	const fast = document.querySelector('#how .tog[aria-label="Fast mode"]');
	return { ideogram, fast: !!fast, off: !!fast?.disabled, says: fast?.querySelector("small")?.textContent ?? "", sent: String(own()?.settings?.fast ?? "none") };`)
	want := map[string]any{"ideogram": "Ideogram 4.6 | Ratio only with a regular edit | Background only with a regular edit",
		"fast": true, "off": true, "says": "Fast mode only with fal.ai", "sent": "none"}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserWaitingVoice checks the voice composer: Eleven v4's reverb goes
// only with a space, so it stays in sight saying so, and a space brings its
// slider.
func TestBrowserWaitingVoice(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+waitingHelpers+`
	await toKind("speech");
	await pick("Eleven", "v4");
	await payWith("elevenlabs");
	const before = waits("audio_reverb"), sent = own()?.settings?.audio_reverb ?? "none";
	const sel = row("audio_space").querySelector("select");
	sel.value = "hall"; sel.dispatchEvent(new Event("change", { bubbles: true }));
	await wait();
	return { model: model(), before, sent: String(sent), after: !!row("audio_reverb")?.querySelector("input[type=range]"), now: String(own()?.settings?.audio_reverb) };`)
	want := map[string]any{"model": "Eleven v4", "before": "Reverb only when Space is set", "sent": "none", "after": true, "now": "1"}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserClearBackgroundIsASwitch checks the background as a switch
// (owner, 10 December 2026): "Transparent background", off at first with the
// model's own background sent, on sends transparent.
func TestBrowserClearBackgroundIsASwitch(t *testing.T) {
	functional(t)
	runs := &fakeRuns{openai: true}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+waitingHelpers+`
	await pick("GPT Image", "2.6 Flare");
	await payWith("openai");
	const tog = () => row("background")?.querySelector(".tog");
	const out = { label: row("background")?.querySelector(".lt")?.textContent, segs: !!row("background")?.querySelector("[data-seg]"),
	  on0: tog()?.getAttribute("aria-checked"), sent0: own()?.settings?.background ?? "none" };
	tog().click();
	await wait();
	out.on1 = tog()?.getAttribute("aria-checked"); out.sent1 = own()?.settings?.background ?? "none";
	return out;`)
	want := map[string]any{"label": "Transparent background", "segs": false, "on0": "false", "sent0": "auto",
		"on1": "true", "sent1": "transparent"}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}
