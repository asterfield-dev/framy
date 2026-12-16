// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

// catalogInit opens the page in a language with the catalog changed by
// shape, a page function of the catalog's JSON.
func catalogInit(lang, shape string) string {
	return `
try { localStorage.setItem("framy.language", ` + jsString(lang) + `); } catch (e) {}
{
  const shape = ` + shape + `, fetch0 = window.fetch;
  window.fetch = async (u, o) => {
    const r = await fetch0(u, o);
    if (!String(u).endsWith("/api/catalog")) return r;
    const b = shape(await r.json());
    return new Response(JSON.stringify(b), { status: r.status, headers: { "Content-Type": "application/json" } });
  };
}
`
}

// pickerHelpers choose a family in the picker by its name.
const pickerHelpers = `
const openPicker = async () => {
  [...document.querySelectorAll("#how .mhead, #dtools .chipbtn:not(.set)")].find(vis).click();
  await wait();
};
const famRow = (name) => [...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === name);
const chooseFam = async (name) => {
  await openPicker();
  famRow(name).querySelector(".fhit").click();
  await wait();
  const choose = [...document.querySelectorAll("#picker .det .choose")].find(vis);
  if (choose && !choose.disabled) choose.click();
  await wait();
};
const toVideo = async () => { document.querySelectorAll("#kind > button")[1].click(); await wait(); };
`

// veoOwnRow puts Veo 3.1 back in a row of its own, as before Gemini Omni
// 1.2 Flash outdated it (10 December 2026), for the checks that need a
// model the picker shows with lengths of its own: 8 s from references, and
// fewer from frames.
func veoOwnRow(cat map[string]any) {
	labels := map[string]string{"Veo 3.1": "3.1", "Veo 3.1 Fast": "3.1 Fast", "Veo 3.1 Lite": "3.1 Lite"}
	for _, m := range cat["models"].([]any) {
		if m := m.(map[string]any); strings.HasPrefix(m["id"].(string), "google/veo-3.1") {
			f := m["family"].(map[string]any)
			f["id"], f["name"], f["gen"], f["label"] = "veo", "Veo", "3.1", labels[f["label"].(string)]
			delete(f, "outdated_by")
			if m["id"] == "google/veo-3.1" {
				f["default"] = true
			}
		}
	}
}

// klingCurrent puts Kling 4.0 and 4.0 Flash back beside 4.5 in their row,
// as before 4.5 outdated them (16 December 2026), for the checks of the
// edits of a clip and HDR, which only 4.0 makes.
func klingCurrent(cat map[string]any) {
	for _, m := range cat["models"].([]any) {
		if m := m.(map[string]any); m["id"] == "kling/kling-4.0" || m["id"] == "kling/kling-4.0-flash" {
			delete(m["family"].(map[string]any), "outdated_by")
		}
	}
}

// closeVeo has Google close Veo 3.1, in a row of its own, with Gemini Omni
// 1.2 in its place, for the checks of a model its maker is closing: in the
// catalog of 1 December 2026 only older variants are (GPT Image 2, Nano
// Banana 2), which the picker folds away.
func closeVeo(cat map[string]any) {
	veoOwnRow(cat)
	for _, m := range cat["models"].([]any) {
		if m := m.(map[string]any); strings.HasPrefix(m["id"].(string), "google/veo-3.1") {
			m["deprecated"], m["successor"] = true, "google/gemini-omni-1.2-flash"
		}
	}
}

// TestBrowserShutDownDay checks the day a model shuts down reads as the
// maker wrote it in every time zone: in New York, midnight UTC of the 11th
// is still the 10th, and the composer said the 10th. A day of another year
// says its year.
func TestBrowserShutDownDay(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, closeVeo)
	for _, tc := range []struct {
		name, day, want string
	}{
		{"this year", `Y + "-11-11"`, "Shuts down on November 11"},
		{"next year", `(Y + 1) + "-02-01"`, "Shuts down on February 1, {Y+1}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 1440, 900, false, catalogInit("en", `(c) => {
			  const Y = new Date().getUTCFullYear();
			  for (const m of c.models) if (m.deprecated) m.shuts_down = `+tc.day+`;
			  return c;
			}`))
			err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, err := cdp.Call(ctx, tg, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: "America/New_York"})
				return err
			}))
			if err != nil {
				t.Fatal(err)
			}
			got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
			await toVideo();
			await chooseFam("Veo");
			return { note: document.querySelector("#how .mnote")?.textContent || "", year: new Date().getUTCFullYear() };`)
			want := strings.ReplaceAll(tc.want, "{Y+1}", strconv.Itoa(int(got["year"].(float64))+1))
			if note, _ := got["note"].(string); !strings.HasPrefix(note, want) {
				t.Errorf("the composer says %q, want it to start with %q", note, want)
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserShutDownSentence checks the line of a model the maker closes
// ends as its language ends a sentence: Chinese and Japanese with "。", which
// the code once followed with a Latin full stop, and Russian with one full
// stop when the date ends in its own ("2027 г."). In the composer it is the
// sentence and the button to the successor, with no space after "。"; in the
// picker the successor is named in it.
func TestBrowserShutDownSentence(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, closeVeo)
	for _, tc := range []struct {
		lang, day                  string
		composer, picker, stranger string
	}{
		{"en", `new Date().getUTCFullYear() + "-11-11"`, `^Shuts down on November 11\.$`, `^Shuts down on November 11\. Gemini Omni 1\.2 Flash replaces it\.$`, ``},
		{"en", `undefined`, `^Google is closing this model\.$`, `^Google is closing this model\. Gemini Omni 1\.2 Flash replaces it\.$`, ``},
		{"zh", `new Date().getUTCFullYear() + "-11-11"`, `^将于 11月11日 停用。$`, `^将于 11月11日 停用，由 Gemini Omni 1\.2 Flash 取代。$`, `停用\.`},
		{"ja", `undefined`, `^Google はこのモデルを終了します。$`, `^Google はこのモデルを終了します。Gemini Omni 1\.2 Flash に置き換わります。$`, `す\.`},
		{"ru", `(new Date().getUTCFullYear() + 1) + "-02-01"`, `^Отключат 1 февраля \d{4} г\.$`, `^Отключат 1 февраля \d{4} г\., замена: Gemini Omni 1\.2 Flash\.$`, `\.\.`},
	} {
		t.Run(tc.lang+" "+map[bool]string{true: "day", false: "no day"}[tc.day != "undefined"], func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 1440, 900, false, catalogInit(tc.lang, `(c) => {
			  for (const m of c.models) if (m.deprecated) m.shuts_down = `+tc.day+`;
			  return c;
			}`))
			got := js[map[string]string](t, ctx, pageHelpers+pickerHelpers+`
			await toVideo();
			await chooseFam("Veo");
			const note = document.querySelector("#how .mnote > span");
			const raw = [...note.childNodes].filter((n) => n.nodeType === 3).map((n) => n.data).join(""), composer = raw.trim();
			await openPicker();
			return { raw, composer, button: note.querySelector("button")?.textContent || "", picker: document.querySelector("#pkd .dwarn")?.textContent || "" };`)
			if strings.HasSuffix(got["raw"], "。 ") {
				t.Errorf("the composer puts a space after %q, before the button", got["composer"])
			}
			for _, c := range []struct{ name, got, want string }{{"composer", got["composer"], tc.composer}, {"picker", got["picker"], tc.picker}} {
				if !regexp.MustCompile(c.want).MatchString(c.got) {
					t.Errorf("%s says %q, want %s", c.name, c.got, c.want)
				}
				if tc.stranger != "" && regexp.MustCompile(tc.stranger).MatchString(c.got) {
					t.Errorf("%s ends a sentence with a stray full stop: %q", c.name, c.got)
				}
			}
			if got["button"] == "" {
				t.Errorf("the composer has no button to the successor")
			}
			noErrors(t, ctx)
		})
	}
}

// quoteByOffer changes the estimates the quote answers with: shape is a page
// function of an estimate and the offer it is for.
func quoteByOffer(lang, shape string) string {
	return `
try { localStorage.setItem("framy.language", ` + jsString(lang) + `); } catch (e) {}
{
  const shape = ` + shape + `, fetch0 = window.fetch;
  window.fetch = async (u, o) => {
    const r = await fetch0(u, o);
    if (!String(u).endsWith("/api/quote")) return r;
    const b = await r.json();
    for (const it of b.items || []) it.estimate = shape(it.estimate, it.offer);
    return new Response(JSON.stringify(b), { status: r.status, headers: { "Content-Type": "application/json" } });
  };
}
`
}

// logoURL is the value of --m the site gives a mark: its file, inline.
func logoURL(t *testing.T, mark string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("app", "logos", mark+".svg"))
	if err != nil {
		t.Fatal(err)
	}
	return `url("data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString(b) + `")`
}

// TestBrowserPickerMarks checks the marks of the picker: a model has the one
// the overlay's `mark` gives it, and a maker's name beside its models has none:
// most often it would be the same mark twice.
func TestBrowserPickerMarks(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	// Every model is given the Hugging Face mark, as an open-weight model
	// whose maker has none is.
	ctx := browserInit(t, ts.URL, 1440, 900, false, catalogInit("en", `(c) => { for (const m of c.models) m.mark = "huggingface"; return c; }`))
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	await openPicker();
	const mark = (el) => el?.querySelector(".lg > i")?.style.getPropertyValue("--m") || "";
	const heads = [...document.querySelectorAll("#pkrows .ghead.side")];
	return { heads: heads.length, marks: heads.filter((x) => x.querySelector(".lg, .ic")).length, flux: mark(famRow("FLUX")) };`)
	if got["heads"].(float64) < 5 || got["marks"] != float64(0) || got["flux"] != logoURL(t, "huggingface") {
		t.Errorf("%v of %v makers have a mark, want none; FLUX shows %v, want Hugging Face's", got["marks"], got["heads"], got["flux"])
	}
	noErrors(t, ctx)

	// Muse Image's own mark comes from the overlay, through the catalog.
	ctx = browserInit(t, ts.URL, 1440, 900, false, catalogInit("en", `(c) => c`))
	got = js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	await openPicker();
	const mark = (el) => el?.querySelector(".lg > i")?.style.getPropertyValue("--m") || "";
	const muse = [...document.querySelectorAll("#pkrows .frow")].find((r) => /muse/i.test(r.querySelector(".nm").textContent));
	return { muse: mark(muse) };`)
	if got["muse"] != logoURL(t, "muse") {
		t.Errorf("Muse Image shows %v, want Muse's mark", got["muse"])
	}
	noErrors(t, ctx)
}

// TestBrowserPickerFromUpTo checks a family whose cheapest variant is priced
// "up to": its row says "from" the least that variant costs, not the most,
// in dollars and in the person's currency alike.
func TestBrowserPickerFromUpTo(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, tc := range []struct {
		lang, shape, want string
	}{
		{"en", `(e, offer) => !offer.includes("qwen/") ? e : offer.endsWith("/qwen-image-3")
		  ? { kind: "up_to", usd: 0.09, max_usd: 0.19, currency: "USD", amount: 0.09, max_amount: 0.19, label: "$0.19" }
		  : { kind: "about", usd: 0.30, max_usd: 0.30, currency: "USD", amount: 0.30, max_amount: 0.30, label: "$0.30" }`, "from $0.09"},
		{"uk", `(e, offer) => !offer.includes("qwen/") ? e : offer.endsWith("/qwen-image-3")
		  ? { kind: "up_to", usd: 0.09, max_usd: 0.19, currency: "UAH", amount: 3.735, max_amount: 7.885, label: "7,89 ₴" }
		  : { kind: "about", usd: 0.30, max_usd: 0.30, currency: "UAH", amount: 12.45, max_amount: 12.45, label: "12,45 ₴" }`, "від 3,74 ₴"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 1440, 900, false, quoteByOffer(tc.lang, tc.shape))
			got := js[map[string]string](t, ctx, pageHelpers+pickerHelpers+`
			await openPicker();
			const row = famRow("Qwen Image"), b = row.querySelector(".fprice b > .q");
			for (let i = 0; i < 40 && b.classList.contains("wait"); i++) await wait(100);
			return { price: b.textContent, hint: b.title || "" };`)
			if got["price"] != tc.want {
				t.Errorf("the row says %q, want %q", got["price"], tc.want)
			}
			if tc.lang == "uk" && got["hint"] != "$0.09" {
				t.Errorf("the dollars behind it are %q, want $0.09", got["hint"])
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserPickerKeyboard checks the picker from the keyboard: it opens
// with the search in focus; the card on the right follows the row and the
// variant in focus, as it follows the mouse; a screen reader hears a row
// with its facts and price and a variant by its whole name with its price;
// and a model chosen gives the focus back to the model in the composer.
func TestBrowserPickerKeyboard(t *testing.T) {
	t.Parallel()
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, pageHelpers+`document.querySelector("#how .mhead").focus(); return true;`)
	enter(t, ctx)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	await wait();
	const at = document.activeElement.id;
	const row = famRow("GPT Image"), hit = row.querySelector(".fhit");
	hit.focus();
	await wait(100);
	const card = document.querySelector("#pkd h4")?.textContent || "";
	for (let i = 0; i < 40 && row.querySelector(".q.wait"); i++) await wait(100);
	// A badge is read by its label.
	const words = (el) => { const caps = [...(el?.querySelectorAll(".cap") || [])]; return caps.length ? caps.map((c) => c.getAttribute("aria-label")).join(", ") : el?.textContent.trim(); };
	const said = (el) => (el.getAttribute("aria-describedby") || "").split(" ").filter(Boolean).map((id) => words(document.getElementById(id)) || "?" + id).join(" | ");
	const pill = [...row.querySelectorAll(".pill")].find((p) => p.getAttribute("aria-pressed") !== "true" && p.textContent.trim() !== "3");
	pill.focus();
	await wait(100);
	const chosen = document.querySelector("#pkd .vlist [aria-checked=true] b")?.textContent || "";
	return { at, card, hit: said(hit), pill: pill.textContent, pillName: pill.getAttribute("aria-label") || "", pillSaid: said(pill), chosen };`)
	if got["at"] != "pksearch" {
		t.Errorf("the picker opens with the focus on %q, want the search", got["at"])
	}
	if got["card"] != "GPT Image" {
		t.Errorf("with the focus on GPT Image's row the card shows %q", got["card"])
	}
	if s, _ := got["hit"].(string); !regexp.MustCompile(`photos, .*\|.*\$\d`).MatchString(s) {
		t.Errorf("GPT Image's row is described as %q, want its facts and its price", s)
	}
	if got["pillName"] != "GPT Image "+got["pill"].(string) {
		t.Errorf("the variant %q is named %q, want its whole name", got["pill"], got["pillName"])
	}
	if s, _ := got["pillSaid"].(string); !regexp.MustCompile(`\$\d`).MatchString(s) {
		t.Errorf("the variant %q is described as %q, want its price", got["pill"], s)
	}
	if got["chosen"] != got["pill"] {
		t.Errorf("with the focus on the variant %q the card shows %q", got["pill"], got["chosen"])
	}
	// An outdated variant, shown when the list goes by price, says so to a
	// screen reader as its title says to the mouse, and its price.
	old := js[map[string]any](t, ctx, pageHelpers+`
	document.querySelector("#pksort [data-v=price]").click();
	await wait();
	const p = document.querySelector("#pkrows .pill.old");
	if (!p) return { none: true };
	p.focus();
	await wait(100);
	for (let i = 0; i < 40 && document.querySelector("#pkrows .q.wait"); i++) await wait(100);
	const said = (p.getAttribute("aria-describedby") || "").split(" ").map((id) => document.getElementById(id)?.textContent.trim() || "?" + id).join(" | ");
	const out = { title: p.title, said };
	document.querySelector("#pksort [data-v=maker]").click();
	await wait();
	return out;`)
	if old["none"] == true {
		t.Fatal("no outdated variant in the list by price")
	}
	if s, _ := old["said"].(string); !strings.HasPrefix(s, old["title"].(string)+" | ") || !regexp.MustCompile(`\$\d`).MatchString(s) {
		t.Errorf("an outdated variant is described as %q, want %q and its price", s, old["title"])
	}
	js[bool](t, ctx, pageHelpers+pickerHelpers+`famRow("FLUX").querySelector(".fhit").focus(); return true;`)
	enter(t, ctx)
	back := js[map[string]any](t, ctx, pageHelpers+`
	await wait();
	const a = document.activeElement;
	return { open: !document.querySelector("#picker").hidden, mhead: a.matches("#how .mhead") && a.isConnected, name: document.querySelector("#how .mname")?.textContent || "" };`)
	if back["open"].(bool) || !strings.HasPrefix(back["name"].(string), "FLUX") {
		t.Fatalf("Enter on FLUX's row did not choose it: %v", back)
	}
	if !back["mhead"].(bool) {
		t.Errorf("after a model is chosen the focus is not on the model in the composer")
	}
	noErrors(t, ctx)
}

// TestBrowserPickerPhoneNoKeyboard checks the picker on a touch screen does
// not open with the search in focus, which would bring up the keyboard over
// the list.
func TestBrowserPickerPhoneNoKeyboard(t *testing.T) {
	t.Parallel()
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 390, 844, true)
	got := js[string](t, ctx, pageHelpers+pickerHelpers+`await openPicker(); await wait(); return document.activeElement.tagName;`)
	if got == "INPUT" {
		t.Errorf("the picker opens on a phone with a field in focus")
	}
	noErrors(t, ctx)
}

// TestBrowserPickerDescriptionInEnglishOnly checks the provider's
// description of a model, which is English, is shown in the English page
// and not in a page in another language.
func TestBrowserPickerDescriptionInEnglishOnly(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, tc := range []struct {
		lang string
		want bool
	}{{"en", true}, {"ru", false}, {"ja", false}} {
		t.Run(tc.lang, func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 1440, 900, false, catalogInit(tc.lang, `(c) => c`))
			got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
			await openPicker();
			famRow("FLUX").querySelector(".fhit").focus();
			await wait(100);
			return { card: document.querySelector("#pkd h4")?.textContent || "", desc: !!document.querySelector("#pkd .ddesc") };`)
			if got["card"] != "FLUX" {
				t.Fatalf("the card shows %v, not FLUX", got["card"])
			}
			if got["desc"].(bool) != tc.want {
				t.Errorf("the card has the provider's description: %v, want %v", got["desc"], tc.want)
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserPickerPhoneRows checks the picker's rows on a phone: what a
// family can do is not cut short by the price beside it ("Up to 10 photos ·
// Up t…" beside "or from $0.095 with a key"), and the suggestions are set
// in the same type as the families under them.
func TestBrowserPickerPhoneRows(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, lang := range []string{"en", "de", "ru", "ar"} {
		t.Run(lang, func(t *testing.T) {
			ctx := browserInit(t, ts.URL, 390, 844, true, catalogInit(lang, `(c) => c`))
			got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
			await openPicker();
			for (let i = 0; i < 40 && document.querySelector("#pkrows .q.wait"); i++) await wait(100);
			const cut = [...document.querySelectorAll("#pkrows .fsub, #pkrows .cap, #pkrows .caps, #pkrows .rcard .why")].filter(vis)
			  .filter((el) => el.scrollWidth > el.clientWidth + 1).map((el) => el.textContent);
			const type = (sel) => { const s = getComputedStyle(document.querySelector(sel)); return [s.fontFamily, s.fontSize, s.fontWeight].join(" "); };
			return { cut, rec: [type("#pkrows .rcard .nm"), type("#pkrows .rcard .cap"), type("#pkrows .rcard .fprice b")],
			  fam: [type("#pkrows .frow .nm"), type("#pkrows .frow .cap"), type("#pkrows .frow .fprice b")] };`)
			if cut, _ := got["cut"].([]any); len(cut) > 0 {
				t.Errorf("cut short on a phone: %v", cut)
			}
			rec, fam := got["rec"].([]any), got["fam"].([]any)
			for i, what := range []string{"name", "badges", "price"} {
				if rec[i] != fam[i] {
					t.Errorf("a suggestion's %s is set in %v, a family's in %v", what, rec[i], fam[i])
				}
			}
			noErrors(t, ctx)
		})
	}
	// The composer's card has the same badges, on the line of the name.
	t.Run("composer", func(t *testing.T) {
		ctx := browser(t, ts.URL, 1440, 900, false)
		got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
		await chooseFam("FLUX");
		const name = document.querySelector("#how .mname").getBoundingClientRect(), caps = [...document.querySelectorAll("#how .mhead .cap")].map((b) => b.getBoundingClientRect());
		return { n: caps.length, lines: new Set(caps.map((r) => Math.round(r.top))).size, beside: caps[0].left >= name.right && caps[0].top < name.bottom, head: document.querySelector("#how .mhead").offsetHeight };`)
		if got["n"].(float64) < 2 || got["lines"] != float64(1) || got["beside"] != true || got["head"].(float64) > 52 {
			t.Errorf("the composer's badges = %v, want one line of them beside the model's name", got)
		}
		noErrors(t, ctx)
	})
}

// TestBrowserAbilities checks what the site says a model takes and gives: it
// is of the provider in "Pay with", an icon or a word to a badge in the list,
// with its whole words under the mouse, and in words in the composer's card.
func TestBrowserAbilities(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	const caps = (r) => [...r.querySelectorAll(".caps > span")].map((g) => [...g.children].map((b) => b.textContent.replace("\u200e", "") || b.dataset.tip).join(",")).join(" > ");
	const row = (name) => [...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === name);
	const card = () => [...document.querySelectorAll("#how .mhead .caps > span")].map((g) => [...g.children].map((b) => b.getAttribute("aria-label")).join(", ")).join(" > ");
	const pay = async (p) => { document.querySelector('#bar [data-seg="pay"] [data-v="' + p + '"]').click(); await wait(); };
	const open = async () => { document.querySelector("#how .mhead").click(); await wait(); };
	const out = {};
	await open();
	// Pressing a badge is pressing its row.
	const nano = row("Nano Banana"), tip = nano.querySelector(".cap"), last = [...nano.querySelectorAll(".cap")].at(-1);
	out.both = [...document.querySelectorAll("#pkrows .cap")].filter((b) => b.querySelector(".ic") && b.textContent).length;
	out.unsaid = [...document.querySelectorAll("#pkrows .cap")].filter((b) => !b.dataset.tip || b.getAttribute("aria-label") !== b.dataset.tip).length;
	out.said = !!document.getElementById(nano.querySelector(".fhit").getAttribute("aria-describedby").split(" ").find((x) => x.endsWith("-caps")));
	last.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" })); await sleep(400);
	out.tip = document.querySelector(".tip:not([hidden])")?.textContent ?? "";
	tip.click(); await wait();
	out.picked = document.querySelector("#how .mname").textContent;
	await pay("gemini"); out.gemini = card();
	await open(); out.geminiRow = caps(row("Nano Banana")); document.querySelector("#picker [data-close]").click(); await wait();
	await pay("openrouter"); out.openrouter = card();
	await open(); out.openrouterRow = caps(row("Nano Banana"));
	return out;`)
	want := map[string]any{
		"both": float64(0), "unsaid": float64(0), "said": true, "picked": "Nano Banana 3",
		"gemini":        "Up to 14 photos, A clip > Up to 8K, Transparent background",
		"openrouter":    "Up to 14 photos > Up to 4K",
		"openrouterRow": "Up to 14 photos > 4K,+5",
		"geminiRow":     "Up to 14 photos,A clip > 8K,Transparent background,+6",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if tip, _ := got["tip"].(string); !strings.Contains(tip, "Upscale") {
		t.Errorf("the hint over the last badge says %q, want the model's tools", tip)
	}
	noErrors(t, ctx)
}

// Recraft's card is a row of versions with its ways to draw under it: a switch
// stays on from one version to the next, and one that cannot go says why.
func TestBrowserRecraftCard(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	const out = {}, say = (b, sel) => b.querySelector(sel)?.textContent ?? "";
	const name = () => document.querySelector("#how .mname").textContent;
	const ver = (x) => [...document.querySelectorAll('#how [data-seg="var"] > button')].find((b) => b.querySelector("bdi").textContent === x);
	const sw = (k) => document.querySelector('#how [data-k="sw-' + k + '"]');
	const press = async (b) => { b.click(); await wait(); };
	const state = () => [...document.querySelectorAll("#how .swrow")].map((b) => say(b, "b") + " " + (b.getAttribute("aria-checked") === "true" ? "on" : b.disabled ? "off: " + say(b, "small") : "ready")).join("; ");
	document.querySelector("#how .mhead").click(); await wait();
	const rows = [...document.querySelectorAll("#pkrows .frow")], row = (n) => rows.find((r) => r.querySelector(".nm").textContent === n);
	out.rows = rows.map((r) => r.querySelector(".nm").textContent).filter((n) => /Recraft/.test(n)).join(", ");
	await press(row("Recraft").querySelector(".fhit"));
	out.versions = [...document.querySelectorAll('#how [data-seg="var"] > button bdi')].map((b) => b.textContent).join(", ");
	out.start = name() + " | " + state();
	await press(sw("vector")); out.svg = name() + " | " + state();
	out.flash = ver("V4.1 Flash V2").disabled + " " + say(ver("V4.1 Flash V2"), "small");
	await press(ver("V4.1 Pro")); out.pro = name() + " | " + state();
	await press(sw("vector")); out.off = name();
	await press(sw("utility")); out.utility = name() + " | " + state();
	await press(sw("utility"));
	// A style is drawn as SVG too: both switches on, from version to version.
	await press(sw("styles")); out.styles = name() + " | " + state();
	await press(sw("vector")); out.both = name() + " | " + state();
	await press(ver("V4.1")); out.bothStd = name();
	await press(sw("styles")); out.svgLeft = name();
	await press(sw("vector")); await press(ver("V4.1 Flash V2")); out.onFlash = name() + " | " + state();
	return out;`)
	for k, v := range map[string]string{
		"rows":     "Recraft, Recraft Remove Background, Recraft Vectorize Pro",
		"versions": "V4.1 Pro, V4.1, V4.1 Flash V2",
		"start":    "Recraft V4.1 | SVG ready; Utility ready; Style from photos ready",
		"svg":      "Recraft V4.1 Vector | SVG on; Utility off: Not together with SVG; Style from photos ready",
		"flash":    "true No SVG",
		"pro":      "Recraft V4.1 Pro Vector | SVG on; Utility off: Not together with SVG; Style from photos ready",
		"off":      "Recraft V4.1 Pro",
		"utility":  "Recraft V4.1 Utility Pro | SVG off: Not together with Utility; Utility on; Style from photos off: Not together with Utility",
		"onFlash":  "Recraft V4.1 Flash V2 | SVG off: SVG only in V4.1 Pro and V4.1; Utility off: Utility only in V4.1 Pro and V4.1; Style from photos off: Style from photos only in V4.1 Pro and V4.1",
		"styles":   "Recraft V4 Styles Pro | SVG ready; Utility off: Not together with Style from photos; Style from photos on",
		"both":     "Recraft V4 Styles Pro Vector | SVG on; Utility off: Not together with SVG; Style from photos on",
		"bothStd":  "Recraft V4 Styles Vector",
		"svgLeft":  "Recraft V4.1 Vector",
	} {
		if got[k] != v {
			t.Errorf("%s = %v, want %s", k, got[k], v)
		}
	}
	noErrors(t, ctx)
}

// The payment stands under the price: the providers by their marks, the chosen
// one by name, what another would cost in its hint. The settings' switches
// come after everything else.
func TestBrowserPayUnderThePrice(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, w := range []int64{320, 1440} {
		ctx := browser(t, ts.URL, w, 900, w < 800)
		got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
		await document.fonts.ready; await wait();
		const row = () => document.querySelector('#pay [data-seg="pay"]'), opts = () => [...row().querySelectorAll(":scope > button")], on = () => row().querySelector('[aria-checked="true"]');
		const shown = (b) => [...b.querySelectorAll(":scope > span:not(.sr)")].map((x) => x.textContent).join("");
		const off = () => Math.round(Math.abs(row().querySelector(":scope > .ind").getBoundingClientRect().width - on().getBoundingClientRect().width));
		const out = { n: opts().length, names: opts().map(shown).join("|"), block: off(), page: document.documentElement.scrollWidth - innerWidth };
		const at = (q) => document.querySelector(q).getBoundingClientRect();
		out.foot = innerWidth < 960 ? 0 : Math.abs(at("#go").bottom - at("#pay").bottom);
		const other = opts().find((b) => b !== on());
		other.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
		out.tip = other.dataset.tip;
		other.click(); await wait();
		out.then = opts().map(shown).join("|"); out.block2 = off();
		return out;`)
		names, _ := got["names"].(string)
		if got["n"].(float64) < 2 || len(strings.Trim(names, "|")) == 0 || got["then"] == names || got["block"].(float64) > 1 || got["block2"].(float64) > 1 || got["foot"].(float64) > 1 || got["page"].(float64) > 0 {
			t.Errorf("at %d px the payment = %v", w, got)
		}
		if tip, _ := got["tip"].(string); !strings.Contains(tip, "$") || !strings.Contains(tip, "On your own key") {
			t.Errorf("at %d px the hint of another provider = %q, want its name, price and whose key", w, tip)
		}
		noErrors(t, ctx)
	}
	ctx := browser(t, ts.URL, 1440, 900, false)
	order := js[string](t, ctx, pageHelpers+pickerHelpers+`
	document.querySelectorAll("#kind > button")[1].click(); await wait();
	document.querySelector("#how .mhead").click(); await wait();
	[...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === "PixVerse V7").querySelector(".fhit").click(); await wait();
	return [...document.querySelectorAll("#how .sets > .sec")].map((x) => (x.querySelector(".tog") ? "switch" : "field")).join(" ");`)
	if i := strings.Index(order, "switch"); i < 0 || strings.Contains(order[i:], "field") {
		t.Errorf("PixVerse's settings = %q, want the switches last", order)
	}
	noErrors(t, ctx)
}

// TestBrowserTopazSettings checks an upscaler's two sliders. Upscale goes by steps with a price under each,
// and "per second" said once beside its name; the frame rate starts at the clip's own, which sends none. An
// enhancement model that only doubles waits for x2, and while it is on the other steps wait for another.
func TestBrowserTopazSettings(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browserInit(t, ts.URL, 1440, 900, false, `
	window.__sets = [];
	const quoteFetch = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __sets.push(...JSON.parse(o.body).items.filter((x) => x.offer.includes("topaz/upscale/video")).map((x) => x.settings)); return quoteFetch(u, o); };`)
	s := js[map[string]any](t, ctx, pageHelpers+`
	const sec = (n) => document.querySelector('#how [data-k="h-f-' + n + '"]');
	const ticks = (n) => [...sec(n).querySelectorAll(".ticks button")].map((b) => b.querySelector("span").textContent + (b.classList.contains("on") ? "*" : "") + (b.disabled ? "!" : "")).join(" ");
	const slide = async (n, i) => { const r = sec(n).querySelector("input"); r.value = i; r.dispatchEvent(new Event("input", { bubbles: true })); r.dispatchEvent(new Event("change", { bubbles: true })); await sleep(900); };
	const model = async (v) => { const q = sec("enhance_model").querySelector("select"); q.value = v; q.dispatchEvent(new Event("change", { bubbles: true })); await sleep(900); };
	const waits = () => [...sec("enhance_model").querySelectorAll("option")].filter((x) => x.disabled).map((x) => x.textContent).join(", ");
	document.querySelectorAll("#kind > button")[1].click();
	await sleep(900);
	document.querySelector("#how .mhead").click();
	await sleep(900);
	[...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === "Topaz Upscale Video").querySelector(".fhit").click();
	await sleep(1500);
	const out = { up: ticks("upscale_factor"), fps: ticks("fps"), free: waits() };
	const prices = [...sec("upscale_factor").querySelectorAll(".ticks small")].map((x) => x.textContent);
	out.prices = prices.length + (prices.every((x) => /^≈ \$[\d.]+$/.test(x)) ? " prices" : " " + prices.join());
	out.once = sec("upscale_factor").querySelector(".labr").textContent;
	out.none = String(__sets.some((x) => "fps" in x));
	await slide("fps", 5);
	out.fast = [ticks("fps"), sec("fps").querySelector("input").getAttribute("aria-valuetext"), __sets.at(-1).fps].join(" | ");
	await slide("fps", 0);
	out.slow = ticks("fps");
	await model("gaia_2");
	out.gaia = [ticks("upscale_factor"), document.querySelector('#how [data-k="h-off-upscale_factor-0"]').textContent].join(" | ");
	await model("proteus");
	await slide("upscale_factor", 3);
	out.three = [ticks("upscale_factor"), waits(), document.querySelector('#how [data-k="h-off-enhance_model-0"]').textContent].join(" | ");
	return out;`)
	for k, want := range map[string]string{
		"up":     "×1 ×1.5 ×2* ×3 ×4",
		"fps":    "Original* 24 25 30 50 60",
		"free":   "",
		"prices": "5 prices",
		"once":   "price per second",
		"none":   "false",
		"fast":   "Original 24 25 30 50 60* | 60 fps | 60",
		"slow":   "Original* 24 25 30 50 60",
		"gaia":   "×1! ×1.5! ×2* ×3! ×4! | Gaia 2 only with ×2",
		"three":  "×1 ×1.5 ×2 ×3* ×4 | Gaia 2, Proteus Natural | Proteus Natural and Gaia 2 only with ×2",
	} {
		if s[k] != want {
			t.Errorf("%s = %q, want %q", k, s[k], want)
		}
	}
	noErrors(t, ctx)
}
