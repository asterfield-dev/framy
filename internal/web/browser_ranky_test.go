// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"fmt"
	"strings"
	"testing"
)

// onRanky gives models of the catalog places on ranky, as GET /api/catalog
// does; the rest have none, which is how the recorded catalog is.
func onRanky(cat map[string]any) {
	type p struct {
		field, name string
		place, of   int
	}
	for id, ps := range map[string][]p{
		"google/gemini-nano-banana-3":   {{"edit", "Photo editing", 2, 24}, {"image", "Images", 23, 31}},
		"bytedance/seedance-2.6":        {{"i2v", "Photo to video", 1, 22}, {"video", "Video", 3, 27}},
		"microsoft/mai-image-2.7-flash": {{"image", "Images", 11, 31}},
		"elevenlabs/eleven-v4":          {{"voice", "Voice", 4, 19}},
		"krea/krea-3":                   {{"posters", "Posters", 21, 40}}, // a field framy has no words for
	} {
		for _, x := range cat["models"].([]any) {
			m := x.(map[string]any)
			if m["id"] != id {
				continue
			}
			places := []any{}
			for _, x := range ps {
				places = append(places, map[string]any{"field": x.field, "name": x.name, "place": x.place, "of": x.of})
			}
			m["ranky"] = map[string]any{"url": "https://ranky.asterfield.dev/m/" + id[strings.Index(id, "/")+1:], "places": places}
		}
	}
}

// inLanguage opens the page in a language of the browser's.
func inLanguage(lang string) string {
	return `Object.defineProperty(navigator, "languages", { get: () => [` + jsString(lang) + `] });
Object.defineProperty(navigator, "language", { get: () => ` + jsString(lang) + ` });`
}

// rankyLines finds the line in the picker's card (#pkd) or the composer's
// (#how): what is seen of it, and how it stands.
const rankyLines = `
const line = (root) => {
  const a = [...document.querySelectorAll(root + " .dl a")].find(vis);
  if (!a) return null;
  const row = a.closest(".dl > div"), says = [...row.lastChild.children], r = row.getBoundingClientRect();
  return { name: a.textContent, href: a.href, target: a.target, rel: a.rel, title: a.title, says: says.map((s) => s.textContent.replace(/[\u2068\u2069]/g, "")),
    out: says.some((s) => { const b = s.getBoundingClientRect(); return b.left < r.left || b.right > r.right; }) || row.scrollWidth > row.clientWidth,
    last: !row.nextElementSibling, start: document.dir === "rtl" ? a.getBoundingClientRect().left > says[0].getBoundingClientRect().left : a.getBoundingClientRect().left < says[0].getBoundingClientRect().left };
};
// Whether a finger 21 px off the middle of the link, any way, still presses it.
const reaches = (root) => {
  const a = [...document.querySelectorAll(root + " .dl a")].find(vis);
  a.scrollIntoView({ block: "center" });
  const r = a.getBoundingClientRect(), x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2;
  return [[0, -21], [0, 21], [-21, 0], [21, 0]].every(([dx, dy]) => document.elementFromPoint(x + dx, y + dy) === a);
};
const anyRanky = () => [...document.querySelectorAll("a[href*=ranky]")].filter(vis).length;
`

// TestBrowserPlaceOnRanky checks the line that says a model's place on ranky:
// in the picker's card on a wide screen, in the composer's card of the run
// settings on a phone, whose picker has no card; the last of the facts, with
// ranky's name as the link. A model ranky says nothing of has no line, and no
// row of the list has a word of it.
func TestBrowserPlaceOnRanky(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, onRanky)
	wrong := func(got map[string]any, href string, says []string) string {
		if got == nil {
			return "no line"
		}
		if got["name"] != "ranky" || got["href"] != "https://ranky.asterfield.dev/m/"+href || got["target"] != "_blank" || got["rel"] != "noopener" ||
			got["title"] != "Which AI model is best at what" || got["out"] != false || got["last"] != true || got["start"] != true || fmt.Sprint(got["says"]) != fmt.Sprint(says) {
			return fmt.Sprint(got)
		}
		return ""
	}
	wide := browser(t, ts.URL, 1440, 900, false)
	for _, c := range []struct {
		id, href string
		says     []string
	}{
		{"google/gemini-nano-banana-3", "gemini-nano-banana-3", []string{"2nd of 24 in Photo editing", "23rd of 31 in Images"}},
		{"bytedance/seedance-2.6", "seedance-2.6", []string{"1st of 22 in Photo to video", "3rd of 27 in Video"}},
		{"microsoft/mai-image-2.7-flash", "mai-image-2.7-flash", []string{"11th of 31 in Images"}},
		{"elevenlabs/eleven-v4", "eleven-v4", []string{"4th of 19 in Voice"}},
		{"krea/krea-3", "krea-3", []string{"21st of 40 in Posters"}},
	} {
		openAt(t, wide, ts.URL+modelLink(c.id))
		got := js[map[string]any](t, wide, pageHelpers+pickerHelpers+rankyLines+`
		const how = line("#how");
		await openPicker();
		return { how, card: line("#pkd"), all: anyRanky(), rows: document.querySelector("#pkrows").textContent.includes("ranky") };`)
		card, _ := got["card"].(map[string]any)
		if bad := wrong(card, c.href, c.says); bad != "" || got["how"] != nil || got["all"] != 1.0 || got["rows"] != false {
			t.Errorf("%s at 1440: %s; %v", c.id, bad, got)
		}
		noErrors(t, wide)
	}
	// Another version of the family and a model ranky does not name: nothing.
	for _, id := range []string{"google/gemini-nano-banana-2.1", "bytedance/seedance-2.6-flash", "openai/gpt-image-2.6-flare", "topaz/upscale-image"} {
		openAt(t, wide, ts.URL+modelLink(id))
		if got := js[float64](t, wide, pageHelpers+pickerHelpers+rankyLines+`await openPicker(); if (!vis(document.querySelector("#pkd .dl"))) return -1; return anyRanky();`); got != 0 {
			t.Errorf("%s has no place, and the card has %v lines of one", id, got)
		}
	}

	phone := browser(t, ts.URL, 390, 844, true)
	const tune = `document.querySelector("#dtools .chipbtn.set").click(); await wait(400);`
	openAt(t, phone, ts.URL+modelLink("google/gemini-nano-banana-3"))
	got := js[map[string]any](t, phone, pageHelpers+rankyLines+tune+`return { ...line("#how"), finger: reaches("#how") };`)
	if got["finger"] != true {
		t.Errorf("at 390 the link is smaller than a finger: %v", got)
	}
	if bad := wrong(got, "gemini-nano-banana-3", []string{"2nd of 24 in Photo editing", "23rd of 31 in Images"}); bad != "" {
		t.Errorf("at 390: %s", bad)
	}
	noErrors(t, phone)
	// A tool of the model is another run: the place is the model's alone.
	for _, id := range []string{"google/gemini-nano-banana-3-upscale", "google/gemini-nano-banana-2.1", "openai/gpt-image-2.6-flare"} {
		openAt(t, phone, ts.URL+modelLink(id))
		if got := js[float64](t, phone, pageHelpers+rankyLines+tune+`if (!vis(document.querySelector("#how .mhead"))) return -1; return anyRanky();`); got != 0 {
			t.Errorf("%s at 390 has no place, and the card has %v lines of one", id, got)
		}
	}
	noErrors(t, phone)
}

// TestBrowserPlaceOnRankyLanguages reads the line in every language, in the
// picker's card and on a phone: whole sentences with the ordinals of the
// language, no English left, nothing past the cell's edges, and in Arabic the
// link at the right.
func TestBrowserPlaceOnRankyLanguages(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, onRanky)
	for lang, says := range map[string]string{
		"en": "2nd of 24 in Photo editing", "ru": "Редактирование фото: 2-е место из 24", "uk": "Редагування фото: місце 2 з 24",
		"es": "Edición de fotos: puesto 2 de 24", "fr": "Retouche photo\u00a0: 2e sur 24", "de": "Fotobearbeitung: Platz 2 von 24",
		"it": "Modifica foto: 2° posto su 24", "pl": "Edycja zdjęć: 2. miejsce na 24", "cs": "Úpravy fotek: 2. místo z 24",
		"tr": "Fotoğraf düzenleme: 24 model arasında 2. sırada", "sv": "Fotoredigering: plats 2 av 24", "be": "Рэдагаванне фота: 2-е месца з 24",
		"ca": "Edició de fotos: posició 2 de 24", "zh": "照片编辑：24 个模型中排第 2", "ja": "写真編集：24 モデル中 2 位", "ar": "تعديل الصور: المركز 2 من 24",
	} {
		t.Run(lang, func(t *testing.T) {
			for _, s := range []struct {
				w, h  int64
				phone bool
				open  string
			}{{1440, 900, false, `await openPicker(); return line("#pkd");`}, {390, 844, true, `document.querySelector("#dtools .chipbtn.set").click(); await wait(400); return line("#how");`}} {
				ctx := browserInit(t, ts.URL+modelLink("google/gemini-nano-banana-3"), s.w, s.h, s.phone, inLanguage(lang))
				got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+rankyLines+s.open)
				if got == nil {
					t.Fatalf("%d px: no line", s.w)
				}
				list, _ := got["says"].([]any)
				if len(list) != 2 || list[0] != says || (lang != "en" && strings.Contains(fmt.Sprint(list), "Images")) != (lang == "fr") ||
					got["name"] != "ranky" || got["out"] != false || got["start"] != true {
					t.Errorf("%d px: %v, want %q", s.w, got, says)
				}
				noErrors(t, ctx)
			}
		})
	}
	// The first in French has an ending of its own.
	ctx := browserInit(t, ts.URL+modelLink("bytedance/seedance-2.6"), 1440, 900, false, inLanguage("fr"))
	if got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+rankyLines+`await openPicker(); return line("#pkd");`); fmt.Sprint(got["says"]) != "[De la photo à la vidéo\u00a0: 1er sur 22 Vidéo\u00a0: 3e sur 27]" {
		t.Errorf("French: %v", got)
	}
}

// TestBrowserMiniPlaceOnRanky follows the link in the Mini App, where it goes
// through Telegram to the browser.
func TestBrowserMiniPlaceOnRanky(t *testing.T) {
	functional(t)
	f := &fakeRuns{}
	ts := fakeSiteWith(t, f.mount, onRanky)
	ctx := miniPage(t, ts.URL+modelLink("google/gemini-nano-banana-3"), 390, 844, "8.0")
	got := js[map[string]any](t, ctx, pageHelpers+rankyLines+`
	document.querySelector("#dtools .chipbtn.set").click(); await wait(400);
	[...document.querySelectorAll("#how .dl a")].find(vis).click();
	await wait();
	return { links: window.__tg.links, path: location.pathname };`)
	if fmt.Sprint(got["links"]) != "[https://ranky.asterfield.dev/m/gemini-nano-banana-3]" || got["path"] != "/" {
		t.Errorf("the link in the Mini App: %v", got)
	}
	noErrors(t, ctx)
}
