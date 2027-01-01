// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// strengthPlaces are places by field, made for these tests: families whose
// best version is not the one their row opens on (GPT Image, Hailuo, Gemini
// TTS), two models on one place, and an outdated version (Krea 2 Large) first
// in a field where the model that followed it has no place.
var strengthPlaces = map[string]map[string]int{
	"image": {
		"krea/krea-2-large": 1, "openai/gpt-image-2.6-flare": 2, "x-ai/grok-imagine-image-2.0": 3, "bytedance-seed/seedream-5-5": 3,
		"openai/gpt-image-2.6-sunburst": 4, "google/gemini-nano-banana-3": 16,
	},
	"edit":  {"openai/gpt-image-2.6-sunburst": 1, "google/gemini-nano-banana-3": 2, "openai/gpt-image-2.6-flare": 3, "bytedance-seed/seedream-5-5": 5},
	"video": {"meta/muse-video-2": 1, "minimax/hailuo-3": 2, "kling/kling-4.5": 4, "alibaba/wan-3.0": 6},
	"i2v":   {"kling/kling-4.5": 1, "minimax/hailuo-3": 3, "meta/muse-video-2": 7},
	"vedit": {"alibaba/wan-3.0": 1, "meta/muse-video-2": 2, "minimax/hailuo-3": 4},
	"voice": {"google/gemini-3.8-flash-lite-tts": 1, "google/gemini-3.8-flash-tts": 2, "minimax/speech-2.8-hd": 3, "elevenlabs/eleven-v4": 5},
}

// byStrength gives the catalog these places, without the fields left out.
func byStrength(without ...string) func(cat map[string]any) {
	names := map[string]string{"image": "Images", "edit": "Photo editing", "video": "Video", "i2v": "Photo to video", "vedit": "Video editing", "voice": "Voice"}
	return func(cat map[string]any) {
		for _, x := range cat["models"].([]any) {
			m := x.(map[string]any)
			id, places := m["id"].(string), []any{}
			for _, f := range []string{"image", "edit", "video", "i2v", "vedit", "voice"} {
				if n := strengthPlaces[f][id]; n > 0 && !slices.Contains(without, f) {
					places = append(places, map[string]any{"field": f, "name": names[f], "place": n, "of": 24, "url": "https://ranky.asterfield.dev/b/" + f + "-arena"})
				}
			}
			if len(places) > 0 {
				m["ranky"] = map[string]any{"url": "https://ranky.asterfield.dev/m/" + id[strings.Index(id, "/")+1:], "places": places}
			}
		}
	}
}

// strengthHelpers press the third order and read the list it gives.
const strengthHelpers = `
const toKind = async (k) => {
  if (vis(document.querySelector("#kindpick"))) { const s = document.querySelector("#kindsel"); s.value = k; s.dispatchEvent(new Event("change", { bubbles: true })); }
  else document.querySelector("#kind > button[data-v=" + k + "]").click();
  await wait();
};
const attach = async (file) => {
  const n = document.querySelectorAll("#files .thumb").length, dt = new DataTransfer();
  dt.items.add(file);
  document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
  await until(() => document.querySelectorAll("#files .thumb").length > n);
  await wait();
};
const orders = () => [...document.querySelectorAll("#pksort > button")].map((b) => b.dataset.v).join(" ");
const on = () => document.querySelector("#pksort [aria-checked=true]").dataset.v;
const byBest = async () => { const b = document.querySelector("#pksort [data-v=best]"); if (b) b.click(); await drawn(); };
const drawn = async () => { await wait(); await until(() => document.querySelector("#pkrows").getAttribute("aria-busy") !== "true"); await wait(); };
const shut = async () => { document.querySelector("#picker [data-close]").click(); await wait(); };
const plain = (el) => (el?.textContent || "").replace(/[\u2068\u2069]/g, "");
// The groups under their headings: the names in each, a placed row with its place before it.
const lists = () => {
  const out = {};
  let k = "";
  for (const e of document.querySelectorAll("#pkrows > *")) {
    if (e.matches(".ghead")) out[k = e.dataset.k.slice(2)] = [];
    else if (e.matches(".frow")) out[k].push([plain(e.querySelector(".fplace b")), e.querySelector(".nm").textContent].filter(Boolean).join(" "));
  }
  return out;
};
const quiet = () => plain(document.querySelector("#pkrows [data-k=g-none]")?.firstChild);
const over = () => plain(document.querySelector("#pkrows [data-k=g-all] > span:not(.cnt)"));
const pills = (name) => [...famRow(name).querySelectorAll(".pill")].map((p) => [p.querySelector("bdi").textContent, plain(p.querySelector("small"))].filter(Boolean).join(" ") + (p.classList.contains("old") ? " old" : ""));
const chosen = () => [...document.querySelectorAll("#how .mname > span, #dtools .chipbtn .nm > span")].find(vis).textContent;
`

func clipFile() string {
	return `new File([Uint8Array.from(atob(` + jsString(loopWebM) + `), (c) => c.charCodeAt(0))], "loop.webm", { type: "video/webm" })`
}

// TestBrowserStrengthRules reads the rules of the order from their module:
// which field speaks for a kind and a draft, a place, and rows on one place.
func TestBrowserStrengthRules(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, moduleBundle(t, `import * as R from "./ranky.js"; window.__ranky = R;`)+"; return true;")
	got := js[map[string]any](t, ctx, `const R = window.__ranky;
	const fields = (k, d) => R.fieldsOf(k, d).join(" ");
	const rows = (...xs) => R.byPlace(xs.map(([name, place, usd]) => ({ name, p: { place }, usd }))).map((x) => x.name).join(" ");
	const m = { ranky: { url: "https://ranky.asterfield.dev/m/x", places: [{ field: "edit", place: 2 }, { field: "image", place: 9 }] } };
	return {
	  image: fields("image"), "image, photo": fields("image", { photo: true }), "image, clip": fields("image", { clip: true }),
	  video: fields("video", {}), "video, photo": fields("video", { photo: true }), "video, clip": fields("video", { clip: true }), "video, both": fields("video", { photo: true, clip: true }),
	  speech: fields("speech", { photo: true, clip: true }), none: fields("music", {}),
	  place: R.placeIn(m, "image").place, elsewhere: R.placeIn(m, "video"), unknown: R.placeIn({}, "image"), empty: R.placeIn({ ranky: { url: "x" } }, "image"),
	  places: rows(["C", 12, 1], ["B", 2, 9], ["A", 7, 1]),
	  cheaper: rows(["A", 3, 0.2], ["B", 3, 0.1], ["C", 1, 5]),
	  // One price not known yet, or never: the names speak, for that place alone.
	  waiting: rows(["B", 3, 0.1], ["A", 3, undefined], ["D", 5, 0.2], ["C", 5, 0.3]),
	  unpriced: rows(["B", 3, 0.1], ["A", 3, null]), same: rows(["B", 3, 0.1], ["A", 3, 0.1]),
	};`)
	for k, want := range map[string]any{
		"image": "image", "image, photo": "edit image", "image, clip": "image",
		"video": "video", "video, photo": "i2v video", "video, clip": "vedit video", "video, both": "vedit i2v video",
		"speech": "voice", "none": "",
		"place": 9.0, "elsewhere": nil, "unknown": nil, "empty": nil,
		"places": "B A C", "cheaper": "C B A", "waiting": "A B D C", "unpriced": "A B", "same": "A B",
	} {
		if got[k] != want {
			t.Errorf("%s: %v, want %v", k, got[k], want)
		}
	}
}

// TestBrowserStrength opens the list by strength for the three kinds, with a
// photo and with a clip attached, on a wide screen and on a phone: the field
// the draft is of, the ranked rows first, one number for two on one place,
// the rest in the makers' order, the tools last.
func TestBrowserStrength(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, byStrength())
	photo, clip := `await attach(await png(640, 400));`, `await attach(`+clipFile()+`);`
	for _, s := range []struct {
		w, h  int64
		phone bool
	}{{1440, 900, false}, {390, 844, true}} {
		for _, c := range []struct {
			name, kind, files, title, field string
			ranked                          []string
		}{
			{"image", "image", "", "Best in Images, by ranky", "image", []string{"2nd GPT Image 2.6 Flare", "3rd Seedream 5.5", "3rd Grok Imagine Image 2.0", "16th Nano Banana 3"}},
			{"image from a photo", "image", photo, "Best in Photo editing, by ranky", "edit", []string{"1st GPT Image 2.6 Sunburst", "2nd Nano Banana 3", "5th Seedream 5.5"}},
			{"video", "video", "", "Best in Video, by ranky", "video", []string{"1st Muse Video 2", "2nd Hailuo H3", "4th Kling 4.5", "6th Wan 3.0"}},
			{"video from a photo", "video", photo, "Best in Photo to video, by ranky", "i2v", []string{"1st Kling 4.5", "3rd Hailuo H3", "7th Muse Video 2"}},
			{"video from a clip", "video", clip, "Best in Video editing, by ranky", "vedit", []string{"1st Wan 3.0", "2nd Muse Video 2", "4th Hailuo H3"}},
			{"video with a clip as a reference", "video", `await dropOn("ref", [` + clipFile() + `]);`, "Best in Video, by ranky", "video", []string{"1st Muse Video 2", "2nd Hailuo H3", "6th Wan 3.0"}},
			{"speech", "speech", "", "Best in Voice, by ranky", "voice", []string{"1st Gemini TTS 3.8 Flash-Lite", "3rd MiniMax Speech 2.8 HD", "5th Eleven v4"}},
		} {
			t.Run(fmt.Sprintf("%s at %d", c.name, s.w), func(t *testing.T) {
				ctx := browser(t, ts.URL, s.w, s.h, s.phone)
				got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+slotHelpers+strengthHelpers+`
				await toKind("`+c.kind+`");
				`+c.files+`
				await openPicker();
				const offered = orders(), first = on();
				await drawn();
				const makers = [...document.querySelectorAll("#pkrows .frow .nm")].map((x) => x.textContent);
				await byBest();
				const g = lists(), a = document.querySelector("#pkrows [data-k=g-all] a"), sheet = document.querySelector("#picker .body");
				return { offered, first, on: on(), title: over(), href: a.href, target: a.target, rel: a.rel, of: plain(document.querySelector("#pkrows [data-k=g-all] .cnt")),
				  all: g.all, none: g.none, quiet: quiet(), order: Object.keys(g).filter((k) => k !== "rec").join(" "),
				  makers: makers.filter((x) => g.none.includes(x)), rows: g.all.length + g.none.length + (g.tools || []).length === makers.length,
				  priced: [...document.querySelectorAll("#pkrows .frow.placed .fprice b")].every((b) => vis(b) && b.textContent.trim()),
				  wide: sheet.scrollWidth > sheet.clientWidth };`)
				if got["offered"] != "maker price best" || got["first"] != "maker" || got["on"] != "best" {
					t.Errorf("the orders: %v, %v first, then %v", got["offered"], got["first"], got["on"])
				}
				if got["title"] != c.title || got["of"] != "of 24" || got["href"] != "https://ranky.asterfield.dev/b/"+c.field+"-arena" || got["target"] != "_blank" || got["rel"] != "noopener" {
					t.Errorf("the heading: %v", got)
				}
				// Two on one place stand by their prices, known here since the makers' list asked them.
				if fmt.Sprint(got["all"]) != fmt.Sprint(c.ranked) {
					t.Errorf("ranked: %v, want %v", got["all"], c.ranked)
				}
				none := got["none"].([]any)
				if len(none) == 0 || fmt.Sprint(none) != fmt.Sprint(got["makers"]) || got["rows"] != true {
					t.Errorf("after them: %v, in the makers' list %v (every row there: %v)", none, got["makers"], got["rows"])
				}
				field, _, _ := strings.Cut(strings.TrimPrefix(c.title, "Best in "), ",")
				if got["quiet"] != "No place in "+field+" yet" || !strings.HasPrefix(got["order"].(string), "all none") || strings.Count(got["order"].(string), " ") > 2 {
					t.Errorf("the headings: %q, groups %v", got["quiet"], got["order"])
				}
				if got["priced"] != true || got["wide"] != false {
					t.Errorf("a row lost its price (%v) or the list is wider than its sheet (%v)", got["priced"], got["wide"])
				}
				noErrors(t, ctx)
			})
		}
	}
}

// TestBrowserStrengthFamily takes a family by its best placed version: the
// row has that model's name, price and place and picks it, each version shows
// its own place, and an outdated version is shown for its place without
// lending it to the row of the model that followed it.
func TestBrowserStrengthFamily(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, byStrength())
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+strengthHelpers+`
	await openPicker(); await byBest();
	const row = famRow("GPT Image 2.6 Flare"), heard = (id) => { const c = document.getElementById(id).cloneNode(true); c.querySelectorAll("[aria-hidden]").forEach((x) => x.remove()); return plain(c); };
	const says = (el) => el.getAttribute("aria-describedby").split(" ").map(heard).join("; ");
	const out = { pills: pills("GPT Image 2.6 Flare"), krea: pills("Krea 3"), unplaced: pills("Recraft"), label: row.querySelector(".fhit").getAttribute("aria-label"), says: says(row.querySelector(".fhit")) };
	const other = row.querySelectorAll(".pill")[0]; other.focus(); await wait();
	out.pill = says(other);
	out.price = plain(row.querySelector(".fprice b"));
	row.querySelector(".fhit").focus(); await wait();
	out.card = plain(document.querySelector("#pkd .vl[aria-checked=true] b"));
	out.cardPrice = plain(document.querySelector("#pkd .vl[aria-checked=true] .p"));
	row.querySelector(".fhit").click(); await wait();
	out.picked = chosen();
	// Opened again, the row is the same one, and its other version is a press away.
	await openPicker();
	out.again = on() + ", " + lists().all[0];
	famRow("GPT Image 2.6 Flare").querySelectorAll(".pill")[0].click(); await wait();
	out.version = chosen();
	return out;`)
	for k, want := range map[string]string{
		"pills": "[2.6 Sunburst 4th 2.6 Flare 2nd]", "unplaced": "[V4.1 Pro V4.1 V4.1 Flash V2]", "label": "Choose GPT Image 2.6 Flare",
		"card": "2.6 Flare", "picked": "GPT Image 2.6 Flare", "again": "best, 2nd GPT Image 2.6 Flare", "version": "GPT Image 2.6 Sunburst",
	} {
		if fmt.Sprint(got[k]) != want {
			t.Errorf("%s: %v, want %v", k, got[k], want)
		}
	}
	if says := got["says"].(string); !strings.HasPrefix(says, "2nd of 24 in Images; ") {
		t.Errorf("a screen reader hears the row as %q", says)
	}
	if says := got["pill"].(string); !strings.HasPrefix(says, "4th of 24 in Images; ") {
		t.Errorf("a screen reader hears the version as %q", says)
	}
	if got["price"] == "" || got["price"] != got["cardPrice"] {
		t.Errorf("the row is priced %v, its model %v", got["price"], got["cardPrice"])
	}
	if !strings.Contains(fmt.Sprint(got["krea"]), "Krea 2 Large 1st old") {
		t.Errorf("Krea's versions: %v", got["krea"])
	}
	noErrors(t, ctx)
}

// TestBrowserStrengthWithoutPlaces checks the option is there only for a kind
// with enough places: with ranky silent, with a field of two models, and with
// a draft whose own field is too small, which goes by the kind's. A kind
// without them opens by maker without a word, and the choice is kept for the
// kinds that have them.
func TestBrowserStrengthWithoutPlaces(t *testing.T) {
	functional(t)
	silent := browser(t, fakeSite(t, nil).URL, 1440, 900, false)
	got := js[map[string]any](t, silent, pageHelpers+pickerHelpers+strengthHelpers+`
	const out = {};
	for (const k of ["image", "video", "speech"]) { await toKind(k); await openPicker(); out[k] = orders() + ", " + on(); await shut(); }
	return out;`)
	if fmt.Sprint(got) != "map[image:maker price, maker speech:maker price, maker video:maker price, maker]" {
		t.Errorf("with ranky silent: %v", got)
	}
	noErrors(t, silent)

	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, func(cat map[string]any) {
		byStrength("voice")(cat)
		// Two models in Photo editing are no order.
		for _, x := range cat["models"].([]any) {
			m := x.(map[string]any)
			if r, ok := m["ranky"].(map[string]any); ok && m["id"] == "bytedance-seed/seedream-5-5" {
				r["places"] = r["places"].([]any)[:1]
			}
		}
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	got = js[map[string]any](t, ctx, pageHelpers+pickerHelpers+slotHelpers+strengthHelpers+`
	const out = {};
	await openPicker(); await byBest(); out.image = on() + ", " + over(); await shut();
	await toKind("speech"); await openPicker(); out.speech = orders() + ", " + on() + ", " + !!document.querySelector("#pkrows.sided"); await shut();
	await toKind("video"); await openPicker(); out.video = on() + ", " + over(); await shut();
	await toKind("image"); await attach(await png(640, 400)); await openPicker(); out.photo = on() + ", " + over(); await shut();
	return out;`)
	for k, want := range map[string]string{
		"image": "best, Best in Images, by ranky", "speech": "maker price, maker, true", "video": "best, Best in Video, by ranky",
		"photo": "best, Best in Images, by ranky",
	} {
		if got[k] != want {
			t.Errorf("%s: %v, want %v", k, got[k], want)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserStrengthSearch searches the list by strength: the matches keep
// their places and their two groups, and a search of models without a place
// has no heading of ranky's.
func TestBrowserStrengthSearch(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, byStrength())
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+strengthHelpers+`
	const search = async (v) => { const el = document.querySelector("#pksearch"); el.value = v; el.dispatchEvent(new Event("input")); await drawn(); return lists(); };
	await openPicker(); await byBest();
	const out = { gpt: await search("gpt"), recraft: await search("recraft"), nothing: await search("zzz"), empty: vis(document.querySelector(".pkempty")) };
	const all = await search("");
	out.all = all.all.length; out.on = on();
	return out;`)
	gpt, recraft := got["gpt"].(map[string]any), got["recraft"].(map[string]any)
	if fmt.Sprint(gpt["all"]) != "[2nd GPT Image 2.6 Flare]" || recraft["all"] != nil || fmt.Sprint(recraft["none"]) != "[Recraft]" ||
		len(got["nothing"].(map[string]any)) != 0 || got["empty"] != true || got["all"] != 4.0 || got["on"] != "best" {
		t.Errorf("the search: %v", got)
	}
	noErrors(t, ctx)
}

// strengthLook measures the list by strength: a place is a cell at the end of
// its row, all of one width and in one line, with the price at the same
// height beside it and the number of models over the column.
const strengthLook = `
const look = () => {
  const mid = (r) => (r.top + r.bottom) / 2, near = (a, b, d = 1) => Math.abs(a - b) <= d, rtl = document.dir === "rtl", bad = [];
  const box = (el) => el.getBoundingClientRect(), rows = [...document.querySelectorAll("#pkrows .frow.placed")], c0 = box(rows[0].querySelector(".fplace"));
  for (const r of rows) {
    const b = box(r), cell = box(r.querySelector(".fplace")), n = box(r.querySelector(".fplace b")), p = box(r.querySelector(".fprice")), name = r.querySelector(".nm").textContent;
    if (!near(cell.left, c0.left, .5) || !near(cell.width, c0.width, .5)) bad.push(name + ": the cell is not in the column");
    if (rtl ? !near(cell.left, b.left, .5) : !near(cell.right, b.right, .5)) bad.push(name + ": the cell is not at the end of the row");
    if (n.left < cell.left + 1 || n.right > cell.right - 1) bad.push(name + ": the place is wider than its cell");
    if (!near(mid(n), mid(cell)) || !near(mid(p), mid(cell))) bad.push(name + ": the place and the price are not in one line");
    if (rtl ? p.left - cell.right < 8 : cell.left - p.right < 8) bad.push(name + ": the price touches the place");
  }
  const cnt = box(document.querySelector("#pkrows .ghead.placed .cnt"));
  if (cnt.right > box(document.querySelector("#pkrows")).right + 1 || cnt.left < box(document.querySelector("#pkrows")).left - 1) bad.push("the number of models is past the edge");
  return bad;
};
// The orders: every name whole inside its button, the group inside the sheet, and the block over the one chosen.
const fits = () => {
  const g = document.querySelector("#pksort"), q = document.querySelector("#pksearch"), list = document.querySelector("#pkrows").getBoundingClientRect(), r = g.getBoundingClientRect(), bad = [];
  const range = document.createRange();
  for (const b of g.querySelectorAll(":scope > button")) {
    range.selectNodeContents(b);
    const t = range.getBoundingClientRect(), e = b.getBoundingClientRect();
    if (t.left < e.left + 3 || t.right > e.right - 3 || t.height > 24) bad.push(b.textContent + " is wider than its button");
  }
  if (r.left < list.left - 1 || r.right > list.right + 1) bad.push("the orders are past the sheet");
  const ind = g.querySelector(":scope > .ind")?.getBoundingClientRect(), on = g.querySelector("[aria-checked=true]").getBoundingClientRect();
  if (!ind || Math.abs(ind.left - on.left) > 1 || Math.abs(ind.width - on.width) > 1 || Math.abs(ind.top - on.top) > 1) bad.push("the block is not over the order chosen");
  if (q.offsetWidth < 160) bad.push("the search is " + q.offsetWidth + " px");
  const body = document.querySelector("#picker .body");
  if (body.scrollWidth > body.clientWidth) bad.push("the sheet scrolls across");
  return bad;
};
`

// TestBrowserStrengthLanguages reads the order in every language on phones and
// on a wide screen: three names that fit, the heading with ranky's name as its
// link, and the places in their column, in Arabic at the left.
func TestBrowserStrengthLanguages(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, byStrength())
	for lang, want := range map[string][3]string{
		"en": {"Best", "Best in Images, by ranky", "2nd"}, "ru": {"Лучшие", "Картинки: лучшие по версии ranky", "2-е"},
		"uk": {"Найкращі", "", "#2"}, "es": {"Mejores", "", "2.º"}, "fr": {"Meilleurs", "", "2e"}, "de": {"Beste", "", "2."}, "it": {"", "", "2°"}, "pl": {"", "", "2."},
		"cs": {"", "", "2."}, "tr": {"", "", "2."}, "sv": {"Bäst", "", "2:a"}, "be": {"", "", "2-е"}, "ca": {"Millors", "", "2n"}, "zh": {"按排名", "", "第 2"}, "ja": {"評価順", "", "2 位"},
		"ar": {"الأفضل", "", "#2"},
	} {
		t.Run(lang, func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 390, 844, true, inLanguage(lang))
			got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+strengthHelpers+`
			await document.fonts.ready; await openPicker(); await byBest();
			return { label: document.querySelector("#pksort [data-v=best]").textContent, title: over(), link: document.querySelector("#pkrows [data-k=g-all] a")?.textContent,
			  place: plain(document.querySelector("#pkrows .fplace b")), none: quiet() };`)
			title := fmt.Sprint(got["title"])
			if want[0] != "" && got["label"] != want[0] || want[1] != "" && title != want[1] || got["place"] != want[2] || got["link"] != "ranky" || !strings.Contains(title, "ranky") {
				t.Errorf("reads %v, want %q", got, want)
			}
			if lang != "en" && (got["label"] == "Best" || strings.HasPrefix(title, "Best in") || strings.HasPrefix(fmt.Sprint(got["none"]), "No place")) {
				t.Errorf("English is left: %v", got)
			}
			for _, w := range []int64{320, 375, 390, 1440} {
				if err := chromedp.Do(ctx, chromedp.EmulateViewport(w, 844)); err != nil {
					t.Fatal(err)
				}
				if bad := js[[]string](t, ctx, pageHelpers+strengthLook+`await wait(); return [...fits(), ...look()];`); len(bad) > 0 {
					t.Errorf("at %d: %v", w, bad)
				}
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserStrengthInTheSettings chooses the default model of a kind by
// strength: by the kind's own field, whatever is in the composer.
func TestBrowserStrengthInTheSettings(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, byStrength())
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+slotHelpers+strengthHelpers+`
	await attach(await png(640, 400));
	document.querySelector("#meBtn").click();
	const change = await until(() => document.querySelector('#prefsBody [data-k="p-def-image"] button'));
	const about = [...document.querySelectorAll('#prefsBody [data-k="n-about"] a')].map((a) => a.textContent).join(" ");
	change.click();
	await until(() => vis(document.querySelector("#picker")));
	await byBest();
	return { title: over(), first: lists().all[0], about };`)
	if got["title"] != "Best in Images, by ranky" || got["first"] != "2nd GPT Image 2.6 Flare" || got["about"] == "" {
		t.Errorf("the default model by strength: %v", got)
	}
	noErrors(t, ctx)
}

// TestBrowserStrengthBlock follows the ink block of the orders: it leaves the
// order that was on and ends on the one pressed, across all three, as it does
// between two.
func TestBrowserStrengthBlock(t *testing.T) {
	ts := fakeSiteWith(t, nil, byStrength())
	for _, w := range []int64{390, 1440} {
		ctx := browser(t, ts.URL, w, 844, w < 600)
		got := js[[]string](t, ctx, pageHelpers+pickerHelpers+`
		await openPicker();
		const group = document.querySelector("#pksort"), bad = [];
		const left = (el) => el.getBoundingClientRect().left, button = (k) => group.querySelector(":scope > [data-v=" + k + "]");
		for (const k of ["best", "price", "best", "maker"]) {
		  const from = left(group.querySelector(":scope > [aria-checked=true]"));
		  button(k).click();
		  const ind = group.querySelector(":scope > .ind"), a = ind.getAnimations()[0];
		  if (!a) { bad.push(k + ": the block did not travel"); continue; }
		  a.pause(); a.currentTime = 0;
		  if (Math.abs(left(ind) - from) > 1) bad.push(k + ": it starts at " + left(ind) + ", not at " + from);
		  a.finish(); await wait();
		  if (Math.abs(left(group.querySelector(":scope > .ind")) - left(button(k))) > 1) bad.push(k + ": it does not end on the order pressed");
		}
		return bad;`)
		if len(got) > 0 {
			t.Errorf("%d px: %v", w, got)
		}
		noErrors(t, ctx)
	}
}
