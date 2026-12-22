// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func routeOf(t *testing.T, of Offer, provider string) Route {
	t.Helper()
	for _, r := range of.Routes {
		if r.Provider == provider {
			return r
		}
	}
	t.Fatalf("%s has no route on %s: %+v", of.ID, provider, of.Routes)
	return Route{}
}

func pricesOf(r Route) map[string]Price {
	out := map[string]Price{}
	for _, p := range r.Prices {
		out[p.Billable] = p
	}
	return out
}

// The voices come from /audio/speech/models, their rates from each one's
// /models/{id}/endpoints, in the unit the shape of the rates says: text
// alone by the character, audio alone by the second, both in tokens
// (OpenRouter's lists of 2 December 2026).
func TestFetchReadsTheVoices(t *testing.T) {
	up, err := source(fixtureServer(t, nil)).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		offer, route string
		want         map[string]Price
	}{
		{"openrouter:elevenlabs/eleven-v4", "elevenlabs", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.00008}}},
		// Fish bills bytes; the shape says characters, and the overlay
		// puts it right (TestTheVoiceLineup).
		{"openrouter:fish-audio/s2.1-pro", "fish-audio", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.000015}}},
		{"openrouter:bytedance-seed/seed-audio-1-0", "seed", map[string]Price{OutputAudio: {Billable: OutputAudio, Unit: UnitSecond, CostUSD: 0.0025}}},
		{"openrouter:google/gemini-3.8-flash-tts", "google-ai-studio", map[string]Price{
			InputText:   {Billable: InputText, Unit: UnitToken, CostUSD: 0.0000005},
			OutputAudio: {Billable: OutputAudio, Unit: UnitToken, CostUSD: 0.000009},
		}},
		{"openrouter:google/gemini-3.8-flash-tts", "google-vertex/global", map[string]Price{
			InputText:   {Billable: InputText, Unit: UnitToken, CostUSD: 0.0000005},
			OutputAudio: {Billable: OutputAudio, Unit: UnitToken, CostUSD: 0.000009},
		}},
		// The speech list says mistral/eu where the endpoints say
		// mistral/zdr: the same upstream, at its rate.
		{"openrouter:mistralai/voxtral-mini-tts-3-0", "mistral/eu", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.000013}}},
		{"openrouter:mistralai/voxtral-mini-tts-3-0", "mistral/zdr", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.000013}}},
		{"openrouter:hexgrad/kokoro-82m", "deepinfra/us", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.00000099}}},
		{"openrouter:hexgrad/kokoro-82m", "together", map[string]Price{InputText: {Billable: InputText, Unit: UnitCharacter, CostUSD: 0.000004}}},
	} {
		of := offerByID(t, up.Offers, c.offer)
		if of.Kind != Speech {
			t.Errorf("%s is a %s offer", c.offer, of.Kind)
		}
		got := pricesOf(routeOf(t, of, c.route))
		if len(got) != len(c.want) {
			t.Errorf("%s on %s: prices %v, want %v", c.offer, c.route, got, c.want)
			continue
		}
		for b, w := range c.want {
			if g := got[b]; g.Unit != w.Unit || g.CostUSD != w.CostUSD {
				t.Errorf("%s on %s: %s is %v per %s, want %v per %s", c.offer, c.route, b, g.CostUSD, g.Unit, w.CostUSD, w.Unit)
			}
		}
	}

	kokoro := offerByID(t, up.Offers, "openrouter:hexgrad/kokoro-82m")
	if _, ok := routeOf(t, kokoro, "together").Params["speed"]; ok {
		t.Error("Together's Kokoro takes a speed, which it does not")
	}
	if _, ok := routeOf(t, kokoro, "deepinfra/us").Params["speed"]; !ok {
		t.Error("DeepInfra's Kokoro takes no speed")
	}
	seed := offerByID(t, up.Offers, "openrouter:bytedance-seed/seed-tts-3-0")
	if p := seed.Params["voice"]; p.Type != Enum || len(p.Values) != 502 {
		t.Errorf("Seed-TTS's voice is a %s of %d", p.Type, len(p.Values))
	}
	// A voice OpenRouter types "unknown", Fish's own voice ids, is text.
	if p := offerByID(t, up.Offers, "openrouter:fish-audio/drama-3").Params["voice"]; p.Type != Text {
		t.Errorf("Drama 3's voice is a %s", p.Type)
	}
	// The fixture of 2 December 2026 lists Simba 3.5 at $11.25 a million
	// characters with a discount of 25%: Speechify's $15 with the discount
	// taken off. It is not taken off twice. (On 4 December OpenRouter listed
	// $15 and no discount.)
	if r := routeOf(t, offerByID(t, up.Offers, "openrouter:speechify/simba-3.5"), "speechify"); r.Discount != 0 || pricesOf(r)[InputText].CostUSD != 0.00001125 {
		t.Errorf("Simba 3.5: discount %v, rate %v", r.Discount, pricesOf(r)[InputText].CostUSD)
	}
	if e := offerByID(t, up.Offers, "openrouter:fish-audio/s1").ExpiresOn; e == nil || e.Format(time.DateOnly) != "2026-12-31" {
		t.Errorf("Fish S1 expires on %v", e)
	}

	// HeyGen Voice 1 Turbo has a free id, of words alone.
	turbo := routeOf(t, offerByID(t, up.Offers, "openrouter:heygen/heygen-voice-1-turbo"), "heygen")
	if turbo.Free == nil || turbo.Free.Model != "heygen/heygen-voice-1-turbo:free" || len(turbo.Free.Inputs) != 0 {
		t.Errorf("HeyGen Voice 1 Turbo's free variant: %+v", turbo.Free)
	}
	// MiniMax Speech 2.8 has had a live endpoint since 4 December 2026, at
	// $100 and $60 a million characters, with its 45 English voices.
	for id, rate := range map[string]float64{"minimax/speech-2.8-hd": 0.0001, "minimax/speech-2.8-turbo": 0.00006} {
		of := offerByID(t, up.Offers, "openrouter:"+id)
		if r := routeOf(t, of, "minimax"); pricesOf(r)[InputText].CostUSD != rate || len(of.Params["voice"].Values) != 45 {
			t.Errorf("%s: rate %v, %d voices", id, pricesOf(r)[InputText].CostUSD, len(of.Params["voice"].Values))
		}
	}
	// What /models lists and the speech list does not is no voice: Fish's
	// own free id, which is not a free variant of a listed model (it is a free-only
	// one: TestFetchReadsAFreeOnlyModel).
	for _, id := range []string{"fish-audio/s2.1-pro-free:free", "fish-audio/s2.1-pro-free"} {
		if slices.ContainsFunc(up.Offers, func(of Offer) bool { return of.ProviderModelID == id }) {
			t.Errorf("%s is offered", id)
		}
	}
	if r := routeOf(t, offerByID(t, up.Offers, "openrouter:fish-audio/s2.1-pro"), "fish-audio"); r.Free != nil {
		t.Errorf("Fish S2.1 Pro has a free variant: %+v", r.Free)
	}
}

// A voice whose endpoints do not answer is kept as the store has it: its
// rates come from nowhere else, and a voice with none would run unpriced.
func TestFetchKeepsAVoiceWhoseRatesAreNotRead(t *testing.T) {
	srv := fixtureServer(t, map[string]http.HandlerFunc{
		"/api/v1/models/deepgram/flux-tts/endpoints": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
	})
	up, err := source(srv).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(up.Partial, "openrouter:deepgram/flux-tts") {
		t.Fatalf("partial = %v", up.Partial)
	}
	if slices.ContainsFunc(up.Offers, func(of Offer) bool { return of.ID == "openrouter:deepgram/flux-tts" }) {
		t.Fatal("a voice with no rates read was passed on")
	}
}

// OpenRouter's speech list failing, or coming back empty, does not hold
// the pictures and the clips back: they are refreshed, and every voice is
// left as the store has it (Snapshot.KeepKinds), with no warning that the
// overlay's voices are in no source.
func TestFetchRefreshesTheRestWhenTheVoicesAreNotListed(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"503": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
		"empty": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			up, err := source(fixtureServer(t, map[string]http.HandlerFunc{"/api/v1/audio/speech/models": h})).Fetch(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if up.Unread[Speech] == "" {
				t.Fatalf("unread = %v", up.Unread)
			}
			if slices.ContainsFunc(up.Offers, func(of Offer) bool { return of.Kind == Speech }) {
				t.Error("a voice was passed on")
			}
			for _, kind := range []Kind{Image, Video} {
				if !slices.ContainsFunc(up.Offers, func(of Offer) bool { return of.Kind == kind }) {
					t.Errorf("no %s offer was read", kind)
				}
			}
			offerByID(t, up.Offers, "openrouter:google/gemini-nano-banana-2.1")

			prior := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
			snap := BuildAfter(ShownModels(prior.Models), up, embeddedFiles(t), fixtureDay)
			if !slices.Equal(snap.KeepKinds, []Kind{Speech}) {
				t.Errorf("keep kinds = %v", snap.KeepKinds)
			}
			for _, w := range snap.Warnings {
				if strings.Contains(w, "in no source") && strings.Contains(w, "tts") {
					t.Errorf("warning: %s", w)
				}
			}
			if slices.ContainsFunc(snap.Models, func(m Model) bool { return m.Kind == Speech }) {
				t.Error("the snapshot has a voice it did not read")
			}
		})
	}
}

// The overlay's voice lineup (docs/design.md, Voice): the newest model of a
// family is current, an older one outdated, one its maker deprecated gives
// way to its successor, none is hidden (owner, 4 December 2026: every
// voice OpenRouter carries), and the overlay's units, upstreams and
// left-out voices apply.
func TestTheVoiceLineup(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	for id, by := range map[string]string{
		"elevenlabs/eleven-v4":                "",
		"elevenlabs/eleven-v4-turbo":          "",
		"elevenlabs/eleven-flash-v2.5":        "elevenlabs/eleven-v4-turbo", // owner, 14 December 2026
		"elevenlabs/eleven-flash-v2":          "elevenlabs/eleven-v4-turbo",
		"elevenlabs/eleven-v3":                "elevenlabs/eleven-v4",
		"elevenlabs/eleven-v3-conversational": "elevenlabs/eleven-v4-turbo",
		"elevenlabs/eleven-multilingual-v2":   "elevenlabs/eleven-v4",
		"elevenlabs/eleven-turbo-v2.5":        "elevenlabs/eleven-v4-turbo",
		"elevenlabs/eleven-turbo-v2":          "elevenlabs/eleven-v4-turbo",
		"elevenlabs/voice-changer-v2":         "",
		"elevenlabs/voice-changer":            "elevenlabs/voice-changer-v2",
		"elevenlabs/voice-changer-en":         "elevenlabs/voice-changer-v2",
		"elevenlabs/voice-isolator":           "",
		"elevenlabs/dubbing":                  "",
		"google/gemini-3.8-flash-tts":         "",
		"google/gemini-3.8-flash-lite-tts":    "",
		"google/gemini-2.5-pro-tts":           "google/gemini-3.8-flash-tts",
		"microsoft/mai-voice-2.1":             "",
		"microsoft/mai-voice-2-flash":         "microsoft/mai-voice-2.1-flash",
		"fish-audio/s3-pro":                   "",
		"fish-audio/s2.1-pro":                 "fish-audio/s3-pro",
		"fish-audio/s2-pro":                   "fish-audio/s3-pro",
		"fish-audio/s1":                       "fish-audio/s3-pro",
		"mistralai/voxtral-mini-tts-2603":     "mistralai/voxtral-mini-tts-3-1",
		"mistralai/voxtral-mini-tts-3-0":      "mistralai/voxtral-mini-tts-3-1",
		"mistralai/voxtral-mini-tts-3-1":      "",
		"inworld/inworld-tts-2":               "",
		"inworld/inworld-tts-2-flash":         "",
		"deepgram/flux-tts":                   "",
		"deepgram/aura-2":                     "deepgram/flux-tts",
		"qwen/qwen-audio-3.1-tts-plus":        "",
		"qwen/qwen3-tts-1.7b":                 "qwen/qwen-audio-3.1-tts-flash",
		"qwen/qwen-audio-3.1-tts-flash":       "",
		"qwen/qwen-audio-3.0-tts-plus":        "qwen/qwen-audio-3.1-tts-plus",
		"qwen/qwen-audio-3.0-tts-flash":       "qwen/qwen-audio-3.1-tts-flash",
		"heygen/heygen-voice-1-turbo":         "",
		"bytedance-seed/seed-audio-1-5":       "",
		"bytedance-seed/seed-audio-1-0":       "bytedance-seed/seed-audio-1-5",
		"minimax/speech-2.8-hd":               "",
		"minimax/speech-2.8-turbo":            "",
	} {
		m := modelByID(t, snap, id)
		if m.Kind != Speech || m.Traits.Family == nil {
			t.Errorf("%s: a %s model of family %v", id, m.Kind, m.Traits.Family)
			continue
		}
		if got := m.Traits.Family.OutdatedBy; got != by {
			t.Errorf("%s is outdated by %q, want %q", id, got, by)
		}
	}
	for _, id := range []string{"elevenlabs/eleven-v4", "google/gemini-3.8-flash-tts", "microsoft/mai-voice-2.1", "fish-audio/s3-pro", "mistralai/voxtral-mini-tts-3-1", "inworld/inworld-tts-2", "heygen/heygen-voice-1", "deepgram/flux-tts", "qwen/qwen-audio-3.1-tts-plus", "bytedance-seed/seed-audio-1-5"} {
		if f := modelByID(t, snap, id).Traits.Family; !f.Default {
			t.Errorf("the row %s does not open on %s", f.ID, id)
		}
	}
	for id, shuts := range map[string]string{
		"google/gemini-3.1-flash-tts-preview": "2026-12-18",
		"google/gemini-2.5-flash-tts":         "2026-12-18",
		"microsoft/mai-voice-2":               "2026-12-31",
		"fish-audio/s1":                       "2026-12-31",
		"elevenlabs/eleven-turbo-v2":          "",
		"mistralai/voxtral-mini-tts-2603":     "2027-04-30",
	} {
		if d := modelByID(t, snap, id).Traits.Deprecated; d == nil || d.ShutsDown != shuts {
			t.Errorf("%s: deprecated %+v, want shutting down on %q", id, d, shuts)
		}
	}
	// Shown since 4 December 2026, each with what it speaks; the open
	// models wear Hugging Face's mark.
	for id, want := range map[string]struct {
		langs []string
		from  string
		mark  string
	}{
		"minimax/speech-2.8-hd":        {[]string{"en"}, LanguageVoice, ""},
		"minimax/speech-2.8-turbo":     {[]string{"en"}, LanguageVoice, ""},
		"assemblyai/assemblyai-tts-1":  {[]string{"de", "en", "es", "fr", "it", "pt"}, LanguageSetting, ""},
		"canopylabs/orpheus-3b-0.1-ft": {[]string{"en"}, LanguageText, ""},
		"sesame/csm-1b":                {[]string{"en"}, LanguageText, ""},
	} {
		m := modelByID(t, snap, id)
		if sp := m.Traits.Speaking; m.Hidden != "" || sp == nil || !slices.Equal(sp.Languages, want.langs) || sp.LanguageFrom != want.from || m.Traits.Mark != want.mark {
			t.Errorf("%s: hidden %q, speaking %+v, mark %q", id, m.Hidden, m.Traits.Speaking, m.Traits.Mark)
		}
	}
	// Deepgram Flux speaks ten languages through OpenRouter (4 December
	// 2026), each voice its own.
	if sp := modelByID(t, snap, "deepgram/flux-tts").Traits.Speaking; sp == nil || len(sp.Languages) != 10 || !slices.Contains(sp.Languages, "ru") || sp.LanguageFrom != LanguageVoice {
		t.Errorf("Deepgram Flux speaks %+v", sp)
	}

	// Fish bills UTF-8 bytes.
	for _, id := range []string{"fish-audio/s2.1-pro", "fish-audio/s2-pro", "fish-audio/s1", "fish-audio/drama-3"} {
		of := modelByID(t, snap, id).Offers[0]
		if p := pricesOf(of.Routes[0])[InputText]; p.Unit != UnitByte {
			t.Errorf("%s bills text per %s", id, p.Unit)
		}
	}
	// Kokoro runs on DeepInfra only.
	kokoro := modelByID(t, snap, "hexgrad/kokoro-82m").Offers[0]
	if len(kokoro.Routes) != 1 || kokoro.Routes[0].Provider != "deepinfra/us" {
		t.Errorf("Kokoro's routes: %+v", kokoro.Routes)
	}
	// Seed-TTS offers none of the five voices named after actors and
	// singers.
	seed := modelByID(t, snap, "bytedance-seed/seed-tts-3-0").Offers[0]
	if n := len(seed.Params["voice"].Values); n != 497 {
		t.Errorf("Seed-TTS offers %d voices, want 497", n)
	}
	for _, v := range seed.Params["voice"].Values {
		switch v {
		case "multi_female_zendaya_p1_v3_uranus_bigtts", "multi_male_brad_pitt_p1_v3_uranus_bigtts", "multi_male_tom_hiddleston_p1_v3_uranus_bigtts",
			"multi_female_lana_del_rey_parky_s_p1_v3_uranus_bigtts", "multi_female_lana_del_rey_kelley_d_p1_v3_uranus_bigtts":
			t.Errorf("Seed-TTS offers %s", v)
		}
	}
	// Gemini speaks Ukrainian, though Google's table leaves it out (owner,
	// 2 December 2026).
	for _, id := range []string{"google/gemini-3.8-flash-tts", "google/gemini-3.8-flash-lite-tts"} {
		m := modelByID(t, snap, id)
		if sp := m.Traits.Speaking; sp == nil || !slices.Contains(sp.Languages, "uk") || m.Traits.Price.AudioTokensPerSecond != 25 {
			t.Errorf("%s: speaking %+v, price %+v", id, sp, m.Traits.Price)
		}
	}
}

// Kokoro is kept to DeepInfra by the provider, not by the region of the
// tag: DeepInfra moving it from deepinfra/us keeps the route, and Together
// stays out.
func TestKokoroKeepsDeepInfraUnderAnotherRegion(t *testing.T) {
	up := fixtureUpstream(t)
	for i, of := range up.Offers {
		if of.ID != "openrouter:hexgrad/kokoro-82m" {
			continue
		}
		of.Routes = slices.Clone(of.Routes)
		for j := range of.Routes {
			if of.Routes[j].Provider == "deepinfra/us" {
				of.Routes[j].Provider = "deepinfra/eu"
			}
		}
		up.Offers[i] = of
	}
	snap := Build(up, embeddedFiles(t), fixtureDay)
	kokoro := modelByID(t, snap, "hexgrad/kokoro-82m")
	if of := kokoro.Offers[0]; len(of.Routes) != 1 || of.Routes[0].Provider != "deepinfra/eu" || of.Hidden != "" {
		t.Errorf("Kokoro's routes: %+v, hidden %q", of.Routes, of.Hidden)
	}
	for _, w := range snap.Warnings {
		if strings.Contains(w, "kokoro") {
			t.Errorf("warning: %s", w)
		}
	}
	for _, c := range []struct {
		keep []string
		tag  string
		want bool
	}{
		{[]string{"deepinfra"}, "deepinfra/us", true},
		{[]string{"deepinfra/us"}, "deepinfra/eu", true},
		{[]string{"deepinfra"}, "deepinfra", true},
		{[]string{"deepinfra"}, "together", false},
		{[]string{"deepinfra"}, "deepinfra-fast/us", false},
	} {
		if got := keepsUpstream(c.keep, c.tag); got != c.want {
			t.Errorf("keepsUpstream(%v, %q) = %v", c.keep, c.tag, got)
		}
	}
}

// The five voice ids named after actors and singers are left out of every
// Seed-TTS, a later version too.
func TestEverySeedTTSLeavesOutTheCelebrityVoices(t *testing.T) {
	up := fixtureUpstream(t)
	next := offerByID(t, up.Offers, "openrouter:bytedance-seed/seed-tts-3-0")
	next.ID, next.ProviderModelID = "openrouter:bytedance-seed/seed-tts-3-5", "bytedance-seed/seed-tts-3-5"
	up.Offers = append(up.Offers, next)
	snap := Build(up, embeddedFiles(t), fixtureDay)
	for _, id := range []string{"bytedance-seed/seed-tts-3-0", "bytedance-seed/seed-tts-3-5"} {
		voices := modelByID(t, snap, id).Offers[0].Params["voice"].Values
		if len(voices) != 497 {
			t.Errorf("%s offers %d voices, want 497", id, len(voices))
		}
		for _, v := range voices {
			if s, _ := v.(string); strings.Contains(s, "zendaya") || strings.Contains(s, "brad_pitt") || strings.Contains(s, "hiddleston") || strings.Contains(s, "lana_del_rey") {
				t.Errorf("%s offers %s", id, s)
			}
		}
	}
}

// Seed Audio's voice is free text, so the five ids are not left out of a
// list but refused when a run names one, in any case and with spaces
// around it; any other id goes.
func TestSeedAudioRefusesTheCelebrityVoices(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	of := modelByID(t, snap, "bytedance-seed/seed-audio-1-0").Offers[0]
	if p := of.Params["voice"]; p.Type != Text || len(p.Refused) != 5 {
		t.Fatalf("voice = %+v, want a text refusing five ids", p)
	}
	for _, v := range []string{
		"multi_female_zendaya_p1_v3_uranus_bigtts", "multi_male_brad_pitt_p1_v3_uranus_bigtts",
		"multi_male_tom_hiddleston_p1_v3_uranus_bigtts", "multi_female_lana_del_rey_parky_s_p1_v3_uranus_bigtts",
		" MULTI_FEMALE_LANA_DEL_REY_KELLEY_D_P1_V3_URANUS_BIGTTS ",
	} {
		if name, _ := RefusedText(of, map[string]any{"voice": v}); name != "voice" {
			t.Errorf("%q is taken", v)
		}
	}
	if name, _ := RefusedText(of, map[string]any{"voice": "multi_male_ryan_v3_uranus_bigtts", "instructions": "calm"}); name != "" {
		t.Errorf("an ordinary voice is refused as %s", name)
	}
}

// Fish's own free S2.1 Pro is hidden by name, so it stays hidden if
// OpenRouter's speech list ever carries it (owner, 2 December 2026).
// MiniMax Speech 2.8, hidden so too until 4 December 2026, is not.
func TestTheOwnersLeftOutVoicesAreHidden(t *testing.T) {
	o := embeddedFiles(t).Overlay
	for _, id := range []string{"fish-audio/s2.1-pro-free", "fish-audio/s2.1-pro-free:free"} {
		if why := hiddenBy(id, o); why == "" {
			t.Errorf("%s is not hidden", id)
		}
	}
	for _, id := range []string{"fish-audio/s2.1-pro", "minimax/hailuo-3", "minimax/speech-2.8-hd", "minimax/speech-2.8-turbo"} {
		if why := hiddenBy(id, o); why != "" {
			t.Errorf("%s is hidden: %s", id, why)
		}
	}
}

// Qwen and Seed-TTS bill a Chinese character as two (character_cjk2), and
// Seed Audio's length is the model's to pick.
func TestTheVoicesBilledByTheCharacterOrTheScene(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	for _, id := range []string{"qwen/qwen3-tts-1.7b", "qwen/qwen-audio-3.1-tts-plus", "qwen/qwen-audio-3.0-tts-plus", "qwen/qwen-audio-3.0-tts-flash", "bytedance-seed/seed-tts-3-0"} {
		for _, r := range modelByID(t, snap, id).Offers[0].Routes {
			if p := pricesOf(r)[InputText]; p.Unit != UnitCharacterCJK2 {
				t.Errorf("%s on %s bills text per %s", id, r.Provider, p.Unit)
			}
		}
	}
	if sp := modelByID(t, snap, "bytedance-seed/seed-audio-1-0").Traits.Speaking; sp == nil || !sp.ModelPicksLength || sp.MaxSeconds != 120 {
		t.Errorf("Seed Audio speaking %+v", sp)
	}
}

// Seed Audio 1.5 is one family with 1.0 and bills each second it makes, up
// to ModelArk's 6 minutes, from a text of the 3,000 characters OpenRouter
// documents; it clones from up to 3 clips of 2 to 30 s or designs a voice
// from a picture alone.
func TestSeedAudioOnePointFive(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	m := modelByID(t, snap, "bytedance-seed/seed-audio-1-5")
	if f := m.Traits.Family; f == nil || f.ID != "seed-audio" || f.Label != "1.5" {
		t.Fatalf("Seed Audio 1.5 family %+v", f)
	}
	if p := pricesOf(m.Offers[0].Routes[0])[OutputAudio]; p.Unit != UnitSecond || p.CostUSD != 0.0025 {
		t.Errorf("Seed Audio 1.5 price %+v", p)
	}
	sp := m.Traits.Speaking
	if sp == nil || !sp.ModelPicksLength || sp.MaxSeconds != 360 || sp.MaxChars != 3000 || sp.LanguageFrom != LanguageText {
		t.Fatalf("Seed Audio 1.5 speaking %+v", sp)
	}
	if len(sp.Languages) != 27 || !slices.Contains(sp.Languages, "ru") || slices.Contains(sp.Languages, "sv") {
		t.Errorf("Seed Audio 1.5 languages %v", sp.Languages)
	}
	r := m.Traits.References
	if r == nil || r.Audio != 3 || r.Image != 1 || !r.ImageAlone || r.AudioClip == nil || r.AudioClip.MinSeconds != 2 || r.AudioClip.MaxSeconds != 30 || r.AudioClip.MaxMB != 15 {
		t.Errorf("Seed Audio 1.5 references %+v", r)
	}
	if old := modelByID(t, snap, "bytedance-seed/seed-audio-1-0").Traits.Family; old == nil || old.ID != "seed-audio" || old.Label != "1.0" {
		t.Errorf("Seed Audio 1.0 family %+v", old)
	}
}

// Qwen-Audio 3.1 Flash bills tokens, the audio's at 12.5 a second, and its
// voices of one language speak Russian, Ukrainian and Belarusian among them;
// 3.1 Plus bills characters, a Chinese one twice.
func TestQwenAudioThreePointOne(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	flash := modelByID(t, snap, "qwen/qwen-audio-3.1-tts-flash")
	ps := pricesOf(flash.Offers[0].Routes[0])
	if ps[InputText].Unit != UnitToken || ps[InputText].CostUSD != 0.00000023 || ps[OutputAudio].Unit != UnitToken || ps[OutputAudio].CostUSD != 0.00000187 {
		t.Errorf("3.1 Flash prices %+v", ps)
	}
	if flash.Traits.Price == nil || flash.Traits.Price.AudioTokensPerSecond != 12.5 {
		t.Errorf("3.1 Flash price %+v", flash.Traits.Price)
	}
	sp := flash.Traits.Speaking
	if sp == nil || sp.LanguageFrom != LanguageVoice {
		t.Fatalf("3.1 Flash speaking %+v", sp)
	}
	for _, l := range []string{"ru", "uk", "be", "es", "pt", "en", "zh"} {
		if !slices.Contains(sp.Languages, l) {
			t.Errorf("3.1 Flash does not speak %s", l)
		}
	}
	if n := len(flash.Offers[0].Params["voice"].Values); n != 153 {
		t.Errorf("3.1 Flash has %d voices, want 153", n)
	}
	plus := modelByID(t, snap, "qwen/qwen-audio-3.1-tts-plus")
	if p := pricesOf(plus.Offers[0].Routes[0])[InputText]; p.Unit != UnitCharacterCJK2 || p.CostUSD != 0.00003 {
		t.Errorf("3.1 Plus price %+v", p)
	}
}

// 3.1 Next bills its audio in tokens with no count a second from anyone: it
// stays hidden, and the hide says why instead of a warning every sync.
func TestQwenAudioNextIsHiddenForWantOfItsTokens(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	next := modelByID(t, snap, "qwen/qwen-audio-3.1-tts-next")
	if !strings.Contains(next.Hidden, "tokens a second") {
		t.Errorf("3.1 Next hidden %q", next.Hidden)
	}
	if f := next.Traits.Family; f == nil || f.ID != "qwen-audio-tts" {
		t.Errorf("3.1 Next family %+v", f)
	}
	for _, w := range snap.Warnings {
		if strings.Contains(w, "qwen-audio-3.1-tts-next") {
			t.Errorf("warning %q", w)
		}
	}
}

// AssemblyAI's TTS 1.1 is the next generation of TTS 1 in one family, and
// leaves out the Norwegian framy would send as "nb".
func TestAssemblyAITTSOnePointOne(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	one := modelByID(t, snap, "assemblyai/assemblyai-tts-1")
	next := modelByID(t, snap, "assemblyai/assemblyai-tts-1-1")
	for _, m := range []Model{one, next} {
		if f := m.Traits.Family; f == nil || f.ID != "assemblyai-tts" {
			t.Errorf("%s family %+v", m.ID, f)
		}
	}
	sp := next.Traits.Speaking
	if sp == nil || len(sp.Languages) != 24 || slices.Contains(sp.Languages, "nb") || sp.LanguageFrom != LanguageSetting || sp.MaxChars != 5000 {
		t.Errorf("1.1 speaking %+v", sp)
	}
}

// Every voice the picker shows that reads text says how it takes its language,
// and a list of languages, where it has one, is the maker's.
func TestEveryShownVoiceSaysHowItTakesItsLanguage(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	n := 0
	for _, m := range ShownModels(snap.Models) {
		if m.Kind != Speech {
			continue
		}
		n++
		// A tool that takes a recording and no text (Voice Changer, Voice
		// Isolator, Dubbing) has no text to read a language from.
		if !slices.ContainsFunc(m.Offers, func(of Offer) bool {
			return len(of.InputModalities) == 0 || slices.Contains(of.InputModalities, "text")
		}) {
			continue
		}
		if sp := m.Traits.Speaking; sp == nil || sp.LanguageFrom == "" {
			t.Errorf("%s does not say how it takes its language", m.ID)
		}
	}
	if n < 30 {
		t.Fatalf("%d voices shown", n)
	}
}

// A maker's shutdown day hides its voice 14 days before: Google's older TTS
// models shut down on 18 December 2026 and go from the 5th; MAI-Voice-2 and
// Fish S1 on the 31st, from the 18th.
func TestAVoiceShuttingDownHidesTwoWeeksBefore(t *testing.T) {
	up, files := fixtureUpstream(t), embeddedFiles(t)
	at := func(day string) Snapshot {
		t.Helper()
		d, err := time.Parse(time.DateOnly, day)
		if err != nil {
			t.Fatal(err)
		}
		return Build(up, files, d.Add(12*time.Hour))
	}
	for _, c := range []struct {
		id          string
		shown, gone string
	}{
		{"google/gemini-3.1-flash-tts-preview", "2026-12-04", "2026-12-05"},
		{"google/gemini-2.5-flash-tts", "2026-12-04", "2026-12-05"},
		{"google/gemini-2.5-pro-tts", "2026-12-04", "2026-12-05"},
		{"microsoft/mai-voice-2", "2026-12-17", "2026-12-18"},
		{"microsoft/mai-voice-2-flash", "2026-12-17", "2026-12-18"},
		{"fish-audio/s1", "2026-12-17", "2026-12-18"},
	} {
		if m := modelByID(t, at(c.shown), c.id); !shown(m) {
			t.Errorf("%s is hidden on %s: %q", c.id, c.shown, m.Hidden)
		}
		if m := modelByID(t, at(c.gone), c.id); shown(m) {
			t.Errorf("%s is shown on %s", c.id, c.gone)
		}
	}
	// The successor stays.
	if m := modelByID(t, at("2026-12-20"), "google/gemini-3.8-flash-tts"); !shown(m) || m.Traits.Family.OutdatedBy != "" {
		t.Errorf("Gemini 3.8 Flash TTS on 20 December: hidden %q, outdated by %q", m.Hidden, m.Traits.Family.OutdatedBy)
	}
}

// The bot and the chats run images and videos: OfKinds keeps those, in
// their order.
func TestOfKindsKeepsTheKindsAsked(t *testing.T) {
	models := []Model{{ID: "a", Kind: Image}, {ID: "v", Kind: Speech}, {ID: "b", Kind: Video}, {ID: "c", Kind: Image}}
	var ids []string
	for _, m := range OfKinds(models, Image, Video) {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Errorf("kept %v", ids)
	}
	if got := OfKinds(models, Speech); len(got) != 1 || got[0].ID != "v" {
		t.Errorf("voices %v", got)
	}
}

// Grok Voice TTS is one model of two offers, SpaceXSI's own and OpenRouter's
// (#113): the direct one has the 28 voices, the 20 languages and the text of
// SpaceXSI's tags, OpenRouter's keeps its 5 voices, and both bill $15 a
// million characters.
func TestGrokVoiceIsOneModelOfTwoOffers(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	n := 0
	for _, m := range snap.Models {
		if strings.Contains(m.ID, "grok-voice") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d grok voice models, want 1", n)
	}
	m := modelByID(t, snap, "x-ai/grok-voice-tts-1.0")
	if m.Kind != Speech || m.Hidden != "" || len(m.Offers) != 2 {
		t.Fatalf("%s: kind %s, hidden %q, %d offers", m.ID, m.Kind, m.Hidden, len(m.Offers))
	}
	direct, via := offerByID(t, m.Offers, "xai:grok-voice-tts-1.0"), offerByID(t, m.Offers, "openrouter:x-ai/grok-voice-tts-1.0")
	if direct.Hidden != "" || via.Hidden != "" {
		t.Errorf("hidden: %q, %q", direct.Hidden, via.Hidden)
	}
	values := func(of Offer, name string) []string {
		p, ok := of.Params[name]
		if !ok || p.Type != Enum {
			t.Fatalf("%s has no enum %s", of.ID, name)
		}
		var out []string
		for _, v := range p.Values {
			out = append(out, v.(string))
		}
		return out
	}
	voices := values(direct, "voice")
	if len(voices) != 28 || !slices.Contains(voices, "liora") || !slices.Contains(voices, "eve") {
		t.Errorf("SpaceXSI's voices: %v", voices)
	}
	if got := values(via, "voice"); !slices.Equal(got, []string{"eve", "ara", "rex", "sal", "leo"}) {
		t.Errorf("OpenRouter's voices: %v", got)
	}
	if langs := values(direct, "language"); len(langs) != 21 || langs[0] != "auto" || !slices.Contains(langs, "pt-BR") {
		t.Errorf("SpaceXSI's languages: %v", langs)
	}
	if _, ok := via.Params["language"]; ok {
		t.Error("OpenRouter's offer has a language setting")
	}
	for _, of := range []Offer{direct, via} {
		if len(of.Routes) != 1 {
			t.Fatalf("%s has %d routes", of.ID, len(of.Routes))
		}
		p := pricesOf(of.Routes[0])[InputText]
		if p.Unit != UnitCharacter || p.CostUSD != 0.000015 {
			t.Errorf("%s bills %+v", of.ID, p)
		}
	}
	if sp := m.Traits.Speaking; sp == nil || sp.LanguageFrom != LanguageSetting {
		t.Errorf("speaking = %+v", sp)
	}
}

// Gemini's voice at AI Studio is required (it has none of its own), its
// second voice is not, and a required setting cannot have a default to fall
// back on. The longest text of an offer is the cap or the model's own limit.
func TestGeminiNeedsAVoiceAndTheTextHasALimit(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	for _, id := range []string{"google/gemini-3.8-flash-tts", "google/gemini-3.8-flash-lite-tts"} {
		m := modelByID(t, snap, id)
		var direct Offer
		for _, of := range m.Offers {
			if of.Provider == Gemini {
				direct = of
			}
		}
		if !direct.Params["voice"].Required || direct.Params["second_voice"].Required || len(direct.Params["second_voice"].Values) != 30 {
			t.Errorf("%s: voice %+v, second voice %+v", id, direct.Params["voice"], direct.Params["second_voice"])
		}
		if got := TextLimit(m, direct); got != SpeechTextCap {
			t.Errorf("%s: limit %d", id, got)
		}
	}
	if got := TextLimit(modelByID(t, snap, "speechify/simba-3.5"), modelByID(t, snap, "speechify/simba-3.5").Offers[0]); got != 2000 {
		t.Errorf("Simba's limit %d, want its own 2,000", got)
	}
	img := modelByID(t, snap, "microsoft/mai-image-2.7-flash")
	if got := TextLimit(img, img.Offers[0]); got != 0 {
		t.Errorf("a picture has a text limit %d", got)
	}
	if err := (Param{Type: Enum, Values: []any{"a"}, Default: "a", Required: true}).validate("voice", false); err == nil {
		t.Error("a required setting with a default is taken")
	}
}
