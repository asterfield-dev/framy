// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"fmt"
	"testing"

	"github.com/asterfield-dev/framy/internal/i18n"
)

// siblingsLine reads the line at the foot of the open settings.
const siblingsLine = `
document.querySelector("#meBtn").click();
await wait(400);
const p = document.querySelector("#prefsBody > :last-child"), body = document.querySelector("#prefsBody");
p.scrollIntoView();
await wait();
const r = p.getBoundingClientRect(), up = p.previousElementSibling.getBoundingClientRect(), links = [...p.querySelectorAll("a")];
return { seen: vis(p), text: p.textContent.replace(/[\u2068\u2069]/g, ""), links: links.map((a) => a.textContent + " " + a.href), way: [...new Set(links.map((a) => a.target + " " + a.rel))].join(),
  under: r.top >= up.bottom, out: p.scrollWidth > p.clientWidth || links.some((a) => { const b = a.getBoundingClientRect(); return b.left < r.left || b.right > r.right; }),
  times: document.body.textContent.split("Asterfield").length - 1, lang: document.documentElement.lang };`

// TestBrowserSiblings checks the one line that says whose site framy is: the
// last thing in the settings, in every language, at both widths, with links
// to Asterfield, ranky and maply that open beside the page.
func TestBrowserSiblings(t *testing.T) {
	functional(t)
	for _, code := range i18n.Codes() {
		t.Run(code, func(t *testing.T) {
			f := &fakePrefs{}
			ts := fakeSite(t, f.mount)
			f.language = code
			for _, s := range []struct {
				w, h  int64
				phone bool
			}{{1440, 900, false}, {390, 844, true}} {
				ctx := browser(t, ts.URL, s.w, s.h, s.phone)
				got := js[map[string]any](t, ctx, pageHelpers+siblingsLine)
				want := i18n.T(code, "web.prefs.about", "asterfield", "Asterfield", "ranky", "ranky", "maply", "maply")
				if got["seen"] != true || got["text"] != want || got["lang"] != code || got["under"] != true || got["out"] != false || got["times"] != 1.0 ||
					got["way"] != "_blank noopener" ||
					fmt.Sprint(got["links"]) != "[Asterfield https://asterfield.dev/ ranky https://ranky.asterfield.dev/ maply https://maply.asterfield.dev/]" {
					t.Errorf("%d px: %v, want %q", s.w, got, want)
				}
				noErrors(t, ctx)
			}
		})
	}
}

// TestBrowserMiniSiblings follows the links in the Mini App, where they go
// through Telegram to the browser.
func TestBrowserMiniSiblings(t *testing.T) {
	functional(t)
	f := &fakePrefs{}
	ts := fakeSite(t, f.mount)
	ctx := miniBrowser(t, ts.URL)
	got := js[[]string](t, ctx, pageHelpers+`
	document.querySelector("#meBtn").click();
	await wait(400);
	for (const a of document.querySelectorAll("#prefsBody > :last-child a")) a.click();
	await wait();
	return window.__tg.links;`)
	if fmt.Sprint(got) != "[https://asterfield.dev https://ranky.asterfield.dev https://maply.asterfield.dev]" {
		t.Errorf("links = %v", got)
	}
	noErrors(t, ctx)
}
