// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// Sample the real sheet animation at both frame intervals. Seek rather than
// sleep so the host display and the load on CI do not change the samples.
func TestBrowserSheetMotion(t *testing.T) {
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 375, 812, true)
	result := js[map[string]any](t, ctx, pageHelpers+`
	await wait();
	const sheet = document.querySelector("#picker"), show = () => document.querySelector("#mchip").click();
	const top = () => sheet.getBoundingClientRect().top;
	show();
	const animation = sheet.getAnimations()[0];
	animation.pause();
	await animation.ready;
	const duration = animation.effect.getTiming().duration;
	const monotone = hz => {
	  let last = Infinity;
	  for (let i=0; i*1000/hz<duration; i++) {
	    animation.currentTime = i*1000/hz;
	    const y = top();
	    if (y > last + .5) return false;
	    last = y;
	  }
	  return true;
	};
	const smooth = monotone(60) && monotone(120);
	animation.currentTime = duration / 4;
	const before = top();
	sheet.querySelector("[data-close]").click();
	const jump = Math.abs(before - top());
	show();
	const back = Math.abs(before - top());
	await wait();
	return {smooth, duration, jump, back, open: !sheet.hidden && !sheet.inert && !document.querySelector("#scrim").hidden};`)
	if result["smooth"] != true || result["duration"].(float64) > 300 || result["jump"].(float64) > 1 || result["back"].(float64) > 1 || result["open"] != true {
		t.Fatalf("interrupted sheet: %v", result)
	}
	for _, end := range []input.DispatchTouchEventType{input.DispatchTouchEventTypeTouchCancel, input.DispatchTouchEventTypeTouchEnd} {
		y := js[float64](t, ctx, `return document.querySelector("#picker header").getBoundingClientRect().top + 24;`)
		touch := func(kind input.DispatchTouchEventType, dy float64) {
			p := input.DispatchTouchEventParams{Type: kind, TouchPoints: []*input.TouchPoint{}}
			if kind != end {
				p.TouchPoints = []*input.TouchPoint{{X: 72, Y: y + dy}}
			}
			if _, err := chromedp.Call(ctx, input.DispatchTouchEvent, p); err != nil {
				t.Fatal(err)
			}
		}
		touch(input.DispatchTouchEventTypeTouchStart, 0)
		touch(input.DispatchTouchEventTypeTouchMove, 60)
		touch(input.DispatchTouchEventTypeTouchMove, 155)
		dragged := js[float64](t, ctx, `await new Promise(requestAnimationFrame); return document.querySelector("#picker header").getBoundingClientRect().top + 24;`)
		if dragged-y < 120 {
			t.Fatalf("sheet did not follow the finger: %v to %v", y, dragged)
		}
		touch(end, 0)
		closed := end == input.DispatchTouchEventTypeTouchEnd
		ok := js[bool](t, ctx, pageHelpers+`
		await wait();
		const panel = document.querySelector("#picker");
		return panel.hidden === `+strconv.FormatBool(closed)+` && panel.hidden === document.querySelector("#scrim").hidden &&
		  (panel.hidden ? !document.querySelector("#create").inert : getComputedStyle(panel).transform === "none");`)
		if !ok {
			t.Errorf("sheet after %v", end)
		}
	}
	noErrors(t, ctx)
}

// Exercise the same widths with and without Telegram. Several inputs in a
// single frame must only draw the final query, even on a cold picker.
func TestBrowserPickerFlow(t *testing.T) {
	functional(t)
	for _, size := range [][2]int64{{320, 568}, {375, 812}, {1440, 900}} {
		for _, mini := range []bool{false, true} {
			w, h := size[0], size[1]
			t.Run(fmt.Sprintf("%dx%d/mini=%t", w, h, mini), func(t *testing.T) {
				f := newFakeLibrary()
				ts := fakeSite(t, f.mount)
				var ctx context.Context
				if mini {
					ctx = miniAt(t, ts.URL, w, h, "9.0")
				} else {
					ctx = browser(t, ts.URL, w, h, w < 600)
				}
				bad := js[[]string](t, ctx, pageHelpers+`
				const bad=[], q=s=>document.querySelector(s), check=where=>{
				  if (document.documentElement.scrollWidth>innerWidth) bad.push(where+" overflow");
				};
				await wait();
				check("home");
				const show=()=>[...document.querySelectorAll("#mchip, #how .mhead")].find(vis).click();
				show();
				const search=v=>{ const el=q("#pksearch"); el.value=v; el.dispatchEvent(new Event("input")); };
				for (const value of ["g","gp","gpt","zzzzxxyy"]) search(value);
				await wait();
				if (!vis(q("#pkrows .pkempty")) || q("#pkrows .frow")) bad.push("stale search");
				search("");
				await wait();
				if (!vis(q("#pkrows .frow"))) bad.push("no models");
				check("picker");
				q("#picker [data-close]").click();
				await wait();
				if (q("#pkrows").childElementCount || !q("#picker").hidden) bad.push("picker retained rows");
				q("#meBtn").click(); await wait(); check("preferences");
				if (!vis(q("#prefs"))) bad.push("preferences missing");
				return bad;`)
				if len(bad) != 0 {
					t.Error(bad)
				}
				noErrors(t, ctx)
			})
		}
	}
}
