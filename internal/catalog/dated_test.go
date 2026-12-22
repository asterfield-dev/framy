// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// rise is the day Google doubles Gemini 3.8 TTS, at midnight UTC.
var rise = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// rate is the cost of a line of the offer's first route, 0 when it has none.
func rate(of Offer, billable string) float64 {
	for _, p := range of.Routes[0].Prices {
		if p.Billable == billable {
			return p.CostUSD
		}
	}
	return 0
}

func ttsOffer(t *testing.T, f Files, model string) Offer {
	t.Helper()
	i := slices.IndexFunc(f.Offers, func(of Offer) bool { return of.ID == OfferID(Gemini, model) })
	if i < 0 {
		t.Fatalf("catalog/gemini.yaml has no %s", model)
	}
	return f.Offers[i]
}

// TestGeminiTTSRatesDoubleOnTheFirstOfJanuary reads catalog/gemini.yaml:
// today's rates up to the last instant of 2026, Google's of 1 January 2027
// from its first.
func TestGeminiTTSRatesDoubleOnTheFirstOfJanuary(t *testing.T) {
	f := embeddedFiles(t)
	for _, c := range []struct {
		model                      string
		in, out, inAfter, outAfter float64
	}{
		{"gemini-3.8-flash-tts", 0.50e-6, 9e-6, 1.00e-6, 18e-6},
		{"gemini-3.8-flash-lite-tts", 0.50e-6, 6e-6, 1.00e-6, 12e-6},
	} {
		of := ttsOffer(t, f, c.model)
		if len(of.Routes[0].Schedule) == 0 {
			t.Fatalf("%s has no dated rates", c.model)
		}
		before, after := of.PricedAt(rise.Add(-time.Nanosecond)), of.PricedAt(rise)
		if !near(rate(before, InputText), c.in) || !near(rate(before, OutputAudio), c.out) {
			t.Errorf("%s on 31 December: %+v", c.model, before.Routes[0].Prices)
		}
		if !near(rate(after, InputText), c.inAfter) || !near(rate(after, OutputAudio), c.outAfter) {
			t.Errorf("%s on 1 January: %+v", c.model, after.Routes[0].Prices)
		}
		// The offer as loaded is priced as before any dated rate.
		if !near(rate(of, OutputAudio), c.out) {
			t.Errorf("%s as loaded: %+v", c.model, of.Routes[0].Prices)
		}
	}
}

// TestPricedDuringTakesTheDearest: a run made on 31 December whose request
// reaches Google on 1 January is costed at the new rate, the one Google
// may bill; a run whose whole span lies on one side of the day at that
// side's rate.
func TestPricedDuringTakesTheDearest(t *testing.T) {
	of := ttsOffer(t, embeddedFiles(t), "gemini-3.8-flash-tts")
	made := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		a, b time.Time
		out  float64
	}{
		{"made and sent on 31 December", made, made.Add(30 * time.Second), 9e-6},
		{"made on 31 December, sent on 1 January", made, rise.Add(30 * time.Second), 18e-6},
		{"the span backwards", rise.Add(30 * time.Second), made, 18e-6},
		{"made and sent on 1 January", rise, rise.Add(time.Hour), 18e-6},
	} {
		got := of.PricedDuring(c.a, c.b)
		if !near(rate(got, OutputAudio), c.out) {
			t.Errorf("%s: output_audio at %v, want %v", c.name, rate(got, OutputAudio), c.out)
		}
	}
	// A rate that falls is not taken before its day.
	falling := Offer{Routes: []Route{{Schedule: []DatedPrice{
		{Price: Price{Billable: OutputAudio, Unit: UnitToken, CostUSD: 2}},
		{From: "2027-01-01", Price: Price{Billable: OutputAudio, Unit: UnitToken, CostUSD: 1}},
	}}}}
	if got := rate(falling.PricedDuring(made, rise.Add(time.Minute)), OutputAudio); got != 2 {
		t.Errorf("a falling rate across its day: %v, want the dearer 2", got)
	}
	if got := rate(falling.PricedAt(rise), OutputAudio); got != 1 {
		t.Errorf("a falling rate on its day: %v, want 1", got)
	}
	// A day that does not parse (a row saved by hand) still counts toward
	// the dearest, wherever it stands in the list.
	garbled := Offer{Routes: []Route{{Schedule: []DatedPrice{
		{Price: Price{Billable: OutputAudio, Unit: UnitToken, CostUSD: 1}},
		{From: "someday", Price: Price{Billable: OutputAudio, Unit: UnitToken, CostUSD: 5}},
		{From: "2027-01-01", Price: Price{Billable: OutputAudio, Unit: UnitToken, CostUSD: 2}},
	}}}}
	if got := rate(garbled.PricedDuring(made, made.Add(time.Second)), OutputAudio); got != 5 {
		t.Errorf("a day that does not parse: %v, want the dearer 5", got)
	}
	// An offer without a schedule is left as it is.
	plain := Offer{Routes: []Route{{Prices: []Price{{Billable: outputImage, Unit: UnitToken, CostUSD: 3}}}}}
	if got := plain.PricedAt(rise); rate(got, outputImage) != 3 {
		t.Errorf("an offer without dated rates: %+v", got.Routes)
	}
}

// TestTheSnapshotSwitchesAtTheFirstSyncOfTheDay: the hourly sync builds
// the snapshot at its own time, so the first one after midnight shows the
// new rate; the schedule stays in the snapshot, so a run between midnight
// and that sync is priced from it (Offer.PricedAt), and it survives the
// database's JSON.
func TestTheSnapshotSwitchesAtTheFirstSyncOfTheDay(t *testing.T) {
	f := embeddedFiles(t)
	shown := func(at time.Time) Offer {
		t.Helper()
		snap := Build(Upstream{}, f, at)
		i := slices.IndexFunc(snap.Offers(), func(of Offer) bool { return of.ID == OfferID(Gemini, "gemini-3.8-flash-tts") })
		if i < 0 {
			t.Fatal("the snapshot has no direct Gemini 3.8 Flash TTS")
		}
		return snap.Offers()[i]
	}
	lastSync := shown(rise.Add(-20 * time.Minute))
	if got := rate(lastSync, OutputAudio); !near(got, 9e-6) {
		t.Errorf("the last sync of 2026 shows %v", got)
	}
	if got := rate(shown(rise.Add(40*time.Minute)), OutputAudio); !near(got, 18e-6) {
		t.Errorf("the first sync of 2027 shows %v", got)
	}
	raw, err := json.Marshal(lastSync.Routes)
	if err != nil {
		t.Fatal(err)
	}
	var saved Offer
	if err := json.Unmarshal(raw, &saved.Routes); err != nil {
		t.Fatal(err)
	}
	if got := rate(saved.PricedAt(rise.Add(10*time.Minute)), OutputAudio); !near(got, 18e-6) {
		t.Errorf("a run at 00:10 on the snapshot of 23:40 is priced at %v", got)
	}
}

// TestTheHourlySyncSwitchesTheRate: the Syncer builds at the moment it
// starts, so the sync at 23:40 saves today's rate and the one at 00:40 the
// new one, with no restart between them.
func TestTheHourlySyncSwitchesTheRate(t *testing.T) {
	store := &fakeStore{}
	now := rise.Add(-20 * time.Minute)
	s := &Syncer{Source: &fakeSource{}, Files: embeddedFiles(t), Store: store, Log: quiet(), Now: func() time.Time { return now }}
	for _, at := range []time.Time{rise.Add(-20 * time.Minute), rise.Add(40 * time.Minute)} {
		now = at
		if err := s.SyncOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []float64{9e-6, 18e-6} {
		offers := store.saves[i].Offers()
		j := slices.IndexFunc(offers, func(of Offer) bool { return of.ID == OfferID(Gemini, "gemini-3.8-flash-tts") })
		if j < 0 {
			t.Fatalf("sync %d saved no direct Gemini 3.8 Flash TTS", i)
		}
		if got := rate(offers[j], OutputAudio); !near(got, want) {
			t.Errorf("sync %d at %v saved %v, want %v", i, store.saveAt[i], got, want)
		}
	}
}

// TestAVoiceUnitIsWrittenOnTheSchedule: the overlay's price.units rewrites
// a dated line as it does today's, or a run after the day would read a unit
// the estimate does not.
func TestAVoiceUnitIsWrittenOnTheSchedule(t *testing.T) {
	of := Offer{Kind: Speech, Routes: []Route{{
		Prices: []Price{{Billable: InputText, Unit: UnitCharacter, CostUSD: 1}},
		Schedule: []DatedPrice{
			{Price: Price{Billable: InputText, Unit: UnitCharacter, CostUSD: 1}},
			{From: "2027-01-01", Price: Price{Billable: InputText, Unit: UnitCharacter, CostUSD: 2}},
		},
	}}}
	got := applyOverlay(of, ModelOverlay{Price: &PriceHints{Units: map[string]string{InputText: UnitByte}}})
	for _, p := range got.PricedAt(rise).Routes[0].Prices {
		if p.Unit != UnitByte || p.CostUSD != 2 {
			t.Errorf("after the day: %+v", p)
		}
	}
}

func TestDatedRatesAreChecked(t *testing.T) {
	overlay := "models:\n  google/x:\n    offers: [gemini:gemini-x]\n"
	descriptor := func(pricing string) string {
		return strings.Replace(gemini, "      - {billable: output_image, unit: token, cost_usd: 0.00003}\n", pricing, 1)
	}
	for _, c := range []struct {
		name, pricing, want string
	}{
		{"out of order", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 2027-02-01, cost_usd: 0.00004}, {from: 2027-01-01, cost_usd: 0.00005}]}\n", "not after the rate before it"},
		{"a day twice", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 2027-01-01, cost_usd: 0.00004}, {from: 2027-01-01, cost_usd: 0.00005}]}\n", "not after the rate before it"},
		{"not a day", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 1 January, cost_usd: 0.00004}]}\n", "is not a day"},
		{"no day", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{cost_usd: 0.00004}]}\n", "is not a day"},
		{"no cost", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 2027-01-01}]}\n", "positive cost_usd"},
		{"an unknown field", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{since: 2027-01-01, cost_usd: 0.00004}]}\n", "since"},
		{"a line twice", "      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 2027-01-01, cost_usd: 0.00004}]}\n      - {billable: output_image, unit: token, cost_usd: 0.00002}\n", "listed twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := LoadFiles(fstest.MapFS{
				"overlay.yaml": {Data: []byte(overlay)},
				"gemini.yaml":  {Data: []byte(descriptor(c.pricing))},
			})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
	f, err := LoadFiles(fstest.MapFS{
		"overlay.yaml": {Data: []byte(overlay)},
		"gemini.yaml":  {Data: []byte(descriptor("      - {billable: output_image, unit: token, cost_usd: 0.00003, dated: [{from: 2027-01-01, cost_usd: 0.00004}, {from: 2027-07-01, cost_usd: 0.00005}]}\n"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []DatedPrice{
		{Price: Price{Billable: outputImage, Unit: UnitToken, CostUSD: 0.00003}},
		{From: "2027-01-01", Price: Price{Billable: outputImage, Unit: UnitToken, CostUSD: 0.00004}},
		{From: "2027-07-01", Price: Price{Billable: outputImage, Unit: UnitToken, CostUSD: 0.00005}},
	}
	if got := f.Offers[0].Routes[0].Schedule; !slices.Equal(got, want) {
		t.Errorf("schedule = %+v", got)
	}
	if got := rate(f.Offers[0].PricedAt(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)), outputImage); got != 0.00004 {
		t.Errorf("in March: %v", got)
	}
}

const outputImage = "output_image"

// TestFalsDiscountsEndOnTheirDay: fal.ai's cuts, 50% off every Muse Video 2
// run up to the last instant of 2026, 25% off FLUX 3.1 Video to 6 January
// and 50% off Happy Wan and Recast Pro to 14 January, hold to the last
// instant before the day and are gone from its first; a run that may reach
// fal.ai on that day is estimated without the cut, so its estimate never
// comes out low.
func TestFalsDiscountsEndOnTheirDay(t *testing.T) {
	f := embeddedFiles(t)
	for id, want := range map[string]struct {
		share float64
		until string
	}{
		"meta/muse-video-2":                {0.5, "2027-01-01"},
		"meta/muse-video-2/video-to-video": {0.5, "2027-01-01"},
		"meta/muse-video-2/continue-video": {0.5, "2027-01-01"},
		"blackforestlabs/flux-3.1/video":   {0.25, "2027-01-06"},
		"alibaba/happy-wan":                {0.5, "2027-01-14"},
		"alibaba/happy-wan-prime":          {0.5, "2027-01-14"},
		"alibaba/happy-wan-edit":           {0.5, "2027-01-14"},
		"alibaba/happy-wan-edit-prime":     {0.5, "2027-01-14"},
		"alibaba/happy-wan-extend":         {0.5, "2027-01-14"},
		"alibaba/happy-wan-extend-prime":   {0.5, "2027-01-14"},
		"fal-ai/recast-pro":                {0.5, "2027-01-14"},
	} {
		i := slices.IndexFunc(f.Offers, func(of Offer) bool { return of.ID == OfferID(Fal, id) })
		if i < 0 {
			t.Fatalf("catalog/fal.yaml has no %s", id)
		}
		of := f.Offers[i]
		if r := of.Routes[0]; r.Discount != want.share || r.DiscountUntil != want.until {
			t.Fatalf("%s: discount %v until %q", id, r.Discount, r.DiscountUntil)
		}
		end, err := time.Parse(time.DateOnly, want.until)
		if err != nil {
			t.Fatal(err)
		}
		if got := of.PricedAt(end.Add(-time.Nanosecond)).Routes[0].Discount; got != want.share {
			t.Errorf("%s the day before: discount %v, want %v", id, got, want.share)
		}
		if got := of.PricedAt(end).Routes[0].Discount; got != 0 {
			t.Errorf("%s on %s: discount %v, want none", id, want.until, got)
		}
		if got := of.PricedDuring(end.Add(-time.Minute), end.Add(time.Minute)).Routes[0].Discount; got != 0 {
			t.Errorf("%s made the day before and sent on %s: discount %v, want none", id, want.until, got)
		}
		// The loaded offer is left as it is.
		if of.Routes[0].Discount != want.share {
			t.Errorf("%s: PricedAt changed the offer it was called on", id)
		}
	}
	// A day that does not parse (a row saved by hand) ends the discount.
	garbled := Offer{Routes: []Route{{Discount: 0.5, DiscountUntil: "someday"}}}
	if got := garbled.PricedAt(rise.Add(-time.Hour)).Routes[0].Discount; got != 0 {
		t.Errorf("a discount whose end does not parse: %v, want none", got)
	}
}

func TestADescriptorDiscountNeedsItsEnd(t *testing.T) {
	overlay := "models:\n  google/x:\n    offers: [gemini:gemini-x]\n"
	for _, c := range []struct{ name, line, want string }{
		{"no end", "    discount: {share: 0.5}\n", "the day it ends"},
		{"not a day", "    discount: {share: 0.5, until: 1 January}\n", "the day it ends"},
		{"all of it", "    discount: {share: 1, until: 2027-01-01}\n", "above 0 and below 1"},
		{"no share", "    discount: {until: 2027-01-01}\n", "above 0 and below 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := LoadFiles(fstest.MapFS{
				"overlay.yaml": {Data: []byte(overlay)},
				"gemini.yaml":  {Data: []byte(strings.Replace(gemini, "    pricing:\n", c.line+"    pricing:\n", 1))},
			})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}
