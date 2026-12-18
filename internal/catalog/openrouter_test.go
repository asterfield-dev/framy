// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The fixtures are OpenRouter's answers of 1 December 2026: the image and
// video listings, /models with the image, video and voice models only and
// of each just the fields framy reads, the endpoints of every image model,
// and /models/{id}/endpoints for every video model and for the free
// variant. The speech listing (speech.json), and /models/{id}/endpoints of
// every voice model and of the two free voice ids, are of 2 December. The
// entries and endpoints of google/gemini-nano-banana-3 are of 8 December.
const fixtures = "testdata/openrouter"

// fixtureServer serves the fixtures; override replaces a path's answer.
func fixtureServer(t *testing.T, override map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	listing := map[string]string{
		"/api/v1/models":              "models.json",
		"/api/v1/images/models":       "images.json",
		"/api/v1/videos/models":       "videos.json",
		"/api/v1/audio/speech/models": "speech.json",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := override[r.URL.Path]; ok {
			h(w, r)
			return
		}
		if name, ok := listing[r.URL.Path]; ok {
			http.ServeFile(w, r, filepath.Join(fixtures, name))
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/models/"); ok {
			// /models/{id}/endpoints, kept for the video models and the
			// free variant: an image model has no file, so no discount read.
			id, ok := strings.CutSuffix(rest, "/endpoints")
			name := filepath.Join(fixtures, "model-endpoints", strings.NewReplacer("/", "_", ":", "_").Replace(id)+".json")
			if _, err := os.Stat(name); !ok || err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, name)
			return
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/images/models/"), "/endpoints")
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(fixtures, "endpoints", strings.ReplaceAll(id, "/", "_")+".json"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noEndpoints answers an image model's endpoints with an empty list, as
// OpenRouter did for meta/muse-image until November 2026.
func noEndpoints(id string) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{"/api/v1/images/models/" + id + "/endpoints": func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"` + id + `","endpoints":[]}`))
	}}
}

func readJSON(t *testing.T, path string, out any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func source(srv *httptest.Server) *OpenRouterSource {
	return &OpenRouterSource{Base: srv.URL + "/api/v1", HTTP: srv.Client(), Parallel: 4}
}

func offerByID(t *testing.T, offers []Offer, id string) Offer {
	t.Helper()
	for _, of := range offers {
		if of.ID == id {
			return of
		}
	}
	t.Fatalf("offer %s missing", id)
	return Offer{}
}

func TestFetchReadsEveryCatalog(t *testing.T) {
	up, err := source(fixtureServer(t, nil)).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(up.Partial) != 0 {
		t.Fatalf("partial = %v", up.Partial)
	}
	kinds := map[Kind]int{}
	for _, of := range up.Offers {
		kinds[of.Kind]++
	}
	if kinds[Image] != 71 || kinds[Video] != 33 || kinds[Speech] != 48 {
		t.Fatalf("offers by kind = %v, want 71 images, 33 videos and 48 voices", kinds)
	}

	// Two upstreams since November 2026, and only AI Studio takes
	// cachedContent.
	nb := offerByID(t, up.Offers, "openrouter:google/gemini-nano-banana-2.1")
	if nb.Name != "Google: Nano Banana 2.1" || nb.ModelID != "" || len(nb.Routes) != 2 {
		t.Fatalf("nano banana = %+v", nb)
	}
	for _, r := range nb.Routes {
		if len(r.Prices) != 1 || r.Prices[0].CostUSD != 3e-05 || r.accepts("cachedContent") != (r.Provider == "google-ai-studio") {
			t.Fatalf("nano banana route = %+v", r)
		}
	}
	flash := offerByID(t, up.Offers, "openrouter:google/gemini-3.1-flash-image")
	if len(flash.Routes) != 3 {
		t.Fatalf("3.1 flash has %d routes, want one per upstream", len(flash.Routes))
	}

	gpt2 := offerByID(t, up.Offers, "openrouter:openai/gpt-image-2")
	if gpt2.ExpiresOn == nil || gpt2.ExpiresOn.Format(time.DateOnly) != "2027-02-10" {
		t.Fatalf("gpt-image-2 expires %v, want 2027-02-10 from /models", gpt2.ExpiresOn)
	}
	veo := offerByID(t, up.Offers, "openrouter:google/veo-3.1-lite")
	if got := veo.Params["duration"].Values; !sameValue(got, []any{4, 6, 8}) {
		t.Fatalf("veo lite durations = %v, want sorted 4 6 8", got)
	}
	if veo.Params["generate_audio"].Type != Boolean || veo.Params["seed"].Type != Boolean {
		t.Fatalf("veo lite params = %v", veo.Params)
	}
	if !slices.Equal(veo.InputModalities, []string{"text", "image"}) {
		t.Fatalf("veo lite input modalities = %v", veo.InputModalities)
	}
	if !veo.Routes[0].accepts("negativePrompt") || veo.Routes[0].SKUs["duration_seconds_with_audio"] == "" {
		t.Fatalf("veo lite route = %+v", veo.Routes[0])
	}
	grok := offerByID(t, up.Offers, "openrouter:x-ai/grok-imagine-video")
	if _, ok := grok.Params["generate_audio"]; ok {
		t.Fatal("a null generate_audio became a toggle")
	}
	// Sound through OpenRouter since November 2026.
	if lite := offerByID(t, up.Offers, "openrouter:x-ai/grok-imagine-video-1.5-lite"); lite.Params["generate_audio"].Type != Boolean {
		t.Fatalf("grok 1.5 lite params = %v", lite.Params)
	}
	upscale := offerByID(t, up.Offers, "openrouter:black-forest-labs/flux-video-upscale")
	if p := upscale.Params["upscale_factor"]; p.Type != Range || *p.Min != 1.5 || *p.Max != 3 {
		t.Fatalf("upscale factor = %+v", p)
	}
	muse := offerByID(t, up.Offers, "openrouter:meta/muse-image")
	if len(muse.Routes) != 1 || muse.Routes[0].Provider != "meta" {
		t.Fatalf("muse routes = %+v", muse.Routes)
	}

	// An empty endpoint list is an answer, not a failure: the offer comes
	// with no route, as meta/muse-image did until November 2026.
	up, err = source(fixtureServer(t, noEndpoints("meta/muse-image"))).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if muse := offerByID(t, up.Offers, "openrouter:meta/muse-image"); len(muse.Routes) != 0 || len(up.Partial) != 0 {
		t.Fatalf("muse has routes %v, partial %v; an empty endpoint list is an answer", muse.Routes, up.Partial)
	}
}

func TestFetchChangesNothingWhenAListingFails(t *testing.T) {
	for _, path := range []string{"/api/v1/models", "/api/v1/images/models", "/api/v1/videos/models"} {
		t.Run(path, func(t *testing.T) {
			srv := fixtureServer(t, map[string]http.HandlerFunc{path: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "upstream", http.StatusBadGateway)
			}})
			if _, err := source(srv).Fetch(context.Background()); err == nil {
				t.Fatal("a failed listing passed")
			}
		})
	}
	t.Run("empty", func(t *testing.T) {
		srv := fixtureServer(t, map[string]http.HandlerFunc{"/api/v1/videos/models": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		}})
		if _, err := source(srv).Fetch(context.Background()); err == nil {
			t.Fatal("an empty listing passed, which would disable every video model")
		}
	})
}

func TestFetchKeepsAModelWhoseEndpointsFail(t *testing.T) {
	srv := fixtureServer(t, map[string]http.HandlerFunc{
		"/api/v1/images/models/krea/k3-edit/endpoints": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "busy", http.StatusTooManyRequests)
		},
	})
	up, err := source(srv).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(up.Partial, []string{"openrouter:krea/k3-edit"}) {
		t.Fatalf("partial = %v", up.Partial)
	}
	for _, of := range up.Offers {
		if of.ID == "openrouter:krea/k3-edit" {
			t.Fatal("an offer without fresh endpoints was passed on")
		}
	}
}

// edited serves a fixture listing after edit has changed its entries.
func edited(t *testing.T, name string, edit func(entries []map[string]any) []map[string]any) http.HandlerFunc {
	t.Helper()
	var l struct {
		Data []map[string]any `json:"data"`
	}
	readJSON(t, filepath.Join(fixtures, name), &l)
	l.Data = edit(l.Data)
	body, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
}

// set changes one field of the entry with id.
func set(id, field string, value any) func([]map[string]any) []map[string]any {
	return func(entries []map[string]any) []map[string]any {
		for _, e := range entries {
			if e["id"] == id {
				e[field] = value
			}
		}
		return entries
	}
}

// One field OpenRouter changes on one model keeps that model as the store
// has it, and the rest of the catalog is refreshed.
func TestFetchKeepsAModelWhoseEntryDoesNotDecode(t *testing.T) {
	for _, c := range []struct {
		path, file, id, field string
		value                 any
	}{
		{"/api/v1/videos/models", "videos.json", "heygen/heygen-video-1", "supported_durations", "5 to 30"},
		{"/api/v1/images/models", "images.json", "krea/k3-edit", "supported_parameters", []any{"n"}},
		// /models gives a video its input kinds: without them the offer
		// would lose its images.
		{"/api/v1/models", "models.json", "bytedance/seedance-2.0-mini", "expiration_date", 20261111},
	} {
		t.Run(c.id, func(t *testing.T) {
			srv := fixtureServer(t, map[string]http.HandlerFunc{c.path: edited(t, c.file, set(c.id, c.field, c.value))})
			up, err := source(srv).Fetch(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			id := "openrouter:" + c.id
			if !slices.Equal(up.Partial, []string{id}) || !strings.Contains(up.Why[id], c.path[len("/api/v1"):]) {
				t.Fatalf("partial %v, why %q", up.Partial, up.Why)
			}
			for _, of := range up.Offers {
				if of.ID == id {
					t.Fatal("an offer that did not decode was passed on")
				}
			}
			if len(up.Offers) != 151 {
				t.Errorf("%d offers, want the other 151", len(up.Offers))
			}
		})
	}
}

func TestFetchSkipsAnEntryWithNoID(t *testing.T) {
	srv := fixtureServer(t, map[string]http.HandlerFunc{"/api/v1/videos/models": edited(t, "videos.json",
		func(entries []map[string]any) []map[string]any {
			return append(entries, map[string]any{"name": "nameless", "supported_durations": "soon"})
		})})
	up, err := source(srv).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(up.Partial) != 0 || len(up.Unreadable) != 1 || !strings.Contains(up.Unreadable[0], "entry 33") {
		t.Fatalf("partial %v, unreadable %q", up.Partial, up.Unreadable)
	}
}

// A field that changed on most models is OpenRouter's answer changing, not
// its models: the catalog stays as the last good hour left it.
func TestFetchFailsWhenMostEntriesDoNotDecode(t *testing.T) {
	srv := fixtureServer(t, map[string]http.HandlerFunc{"/api/v1/videos/models": edited(t, "videos.json",
		func(entries []map[string]any) []map[string]any {
			for _, e := range entries {
				e["supported_durations"] = "5 to 30"
			}
			return entries
		})})
	if _, err := source(srv).Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "33 of 33 entries") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchFailsWhenMostEndpointsFail(t *testing.T) {
	var calls atomic.Int32
	srv := fixtureServer(t, nil)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/endpoints") {
			calls.Add(1)
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		resp, err := srv.Client().Get(srv.URL + r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		var body json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_, _ = w.Write(body)
	}))
	t.Cleanup(failing.Close)
	_, err := (&OpenRouterSource{Base: failing.URL + "/api/v1", Parallel: 8}).Fetch(context.Background())
	if err == nil || calls.Load() == 0 {
		t.Fatalf("err = %v after %d endpoint calls", err, calls.Load())
	}
}

func TestEscapeIDKeepsTheSlash(t *testing.T) {
	if got := escapeID("black-forest-labs/flux.2-pro"); got != "black-forest-labs/flux.2-pro" {
		t.Fatal(got)
	}
	if got := escapeID("a b/c?d"); got != "a%20b/c%3Fd" {
		t.Fatal(got)
	}
}

func TestFetchReadsDiscounts(t *testing.T) {
	answer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
	}
	srv := fixtureServer(t, map[string]http.HandlerFunc{
		"/api/v1/models/heygen/heygen-video-1/endpoints": answer(
			`{"data":{"endpoints":[{"tag":"heygen","pricing":{"prompt":"0","discount":0.5}}]}}`),
		// Two of three upstreams named; the third takes the smaller discount.
		"/api/v1/models/google/gemini-3.1-flash-image/endpoints": answer(
			`{"data":{"endpoints":[{"tag":"google-vertex/us","pricing":{"discount":0.2}},{"tag":"google-ai-studio","pricing":{"discount":0.1}}]}}`),
		// A discount of 150% is a broken answer, not a free model.
		"/api/v1/models/alibaba/wan-3.0/endpoints": answer(
			`{"data":{"endpoints":[{"tag":"alibaba","pricing":{"discount":1.5}}]}}`),
		"/api/v1/models/google/veo-3.1-fast/endpoints": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
	})
	up, err := source(srv).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	heygen := offerByID(t, up.Offers, "openrouter:heygen/heygen-video-1")
	if heygen.Routes[0].Discount != 0.5 {
		t.Fatalf("heygen discount = %v, want 0.5", heygen.Routes[0].Discount)
	}
	// A video model's one upstream names its route, so its own options can
	// be addressed; one whose upstreams were not read stays unnamed and is
	// named in NoUpstream, and one with no upstream listed (Hailuo, on 1
	// December 2026) stays unnamed but was read.
	if r := heygen.Routes[0]; r.Upstream != "heygen" || r.Provider != "" {
		t.Errorf("heygen's route is %+v", r)
	}
	if u := offerByID(t, up.Offers, "openrouter:google/veo-3.1").Routes[0].Upstream; u != "google-vertex" {
		t.Errorf("veo's route is under %q", u)
	}
	if u := offerByID(t, up.Offers, "openrouter:google/veo-3.1-fast").Routes[0].Upstream; u != "" {
		t.Errorf("veo fast's unread route is under %q", u)
	}
	if u := offerByID(t, up.Offers, "openrouter:minimax/hailuo-3").Routes[0].Upstream; u != "" {
		t.Errorf("hailuo's route is under %q", u)
	}
	if !slices.Equal(up.NoUpstream, []string{"openrouter:google/veo-3.1-fast"}) {
		t.Errorf("no upstream read for %v", up.NoUpstream)
	}
	flash := offerByID(t, up.Offers, "openrouter:google/gemini-3.1-flash-image")
	got := map[string]float64{}
	for _, r := range flash.Routes {
		got[r.Provider] = r.Discount
	}
	want := map[string]float64{"google-vertex/us": 0.2, "google-ai-studio": 0.1, "google-vertex/global": 0.1}
	if !maps.Equal(got, want) {
		t.Fatalf("flash discounts = %v, want %v", got, want)
	}
	if d := offerByID(t, up.Offers, "openrouter:alibaba/wan-3.0").Routes[0].Discount; d != 0 {
		t.Fatalf("wan 3.0 discount = %v from an answer of 1.5, want none", d)
	}
	// The fixtures have /models/{id}/endpoints only for the video and voice
	// models: every image offer but the one answered here is named as
	// unread, and keeps its listed price, as is Veo 3.1 Fast, whose read
	// failed. A voice is never unread: one whose read fails is kept as it
	// was (TestFetchKeepsAVoiceWhoseRatesAreNotRead).
	read := 0
	for _, of := range up.Offers {
		answered := of.Kind == Video || of.Kind == Speech || of.ID == "openrouter:google/gemini-3.1-flash-image"
		if answered {
			read++
		}
		if slices.Contains(up.NoDiscount, of.ID) == answered && of.ID != "openrouter:google/veo-3.1-fast" {
			t.Errorf("%s: read is %v", of.ID, !slices.Contains(up.NoDiscount, of.ID))
		}
	}
	if len(up.NoDiscount) != len(up.Offers)-read+1 {
		t.Fatalf("%d offers unread, want %d", len(up.NoDiscount), len(up.Offers)-read+1)
	}
	// Discounts of 1 December 2026: HeyGen 50%, Wan 3.0 Prime 30%; FLUX
	// 3.1 Video 50% (10 December 2026). A
	// voice's rate has its discount in it already (TestFetchReadsTheVoices).
	discounted := map[string]bool{"openrouter:heygen/heygen-video-1": true, "openrouter:google/gemini-3.1-flash-image": true, "openrouter:alibaba/wan-3.0-prime": true, "openrouter:black-forest-labs/flux-3-1-video": true}
	for _, of := range up.Offers {
		for _, r := range of.Routes {
			if r.Discount != 0 && !discounted[of.ID] {
				t.Fatalf("%s has a discount of %v from nowhere", of.ID, r.Discount)
			}
		}
	}
}

// withFreeVariant puts back the entry of Recraft V4.1 Flash V2's free variant
// in /models, as OpenRouter listed it on 16 November 2026; it left on 28
// November. Its /models/{id}/endpoints answer of that day is in the fixtures.
func withFreeVariant(t *testing.T) map[string]http.HandlerFunc {
	t.Helper()
	return map[string]http.HandlerFunc{"/api/v1/models": edited(t, "models.json", func(entries []map[string]any) []map[string]any {
		return append(entries, map[string]any{
			"id":              "recraft/recraft-v4.1-flash-v2:free",
			"architecture":    map[string]any{"input_modalities": []any{"text"}},
			"expiration_date": "2026-11-28",
			"pricing":         map[string]any{"prompt": "0", "completion": "0"},
		})
	})}
}

// An image model OpenRouter also lists as "<id>:free" at no price gets the
// variant on the route of the upstream that serves it, until the day
// OpenRouter gives. Nothing else gets one but HeyGen Voice 1 Turbo, whose
// free id OpenRouter lists on 2 December (TestFetchReadsTheVoices), and
// Fish's S3 Pro, paid since 16 December.
func TestFetchFindsTheFreeVariant(t *testing.T) {
	src := source(fixtureServer(t, withFreeVariant(t)))
	src.Now = func() time.Time { return time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC) }
	up, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	of := offerByID(t, up.Offers, "openrouter:recraft/recraft-v4.1-flash-v2")
	if len(of.Routes) != 1 || of.Routes[0].Free == nil {
		t.Fatalf("routes = %+v", of.Routes)
	}
	want := FreeVariant{Model: "recraft/recraft-v4.1-flash-v2:free", Until: "2026-11-28"}
	if got := *of.Routes[0].Free; got.Model != want.Model || got.Until != want.Until || len(got.Inputs) != 0 {
		t.Errorf("free variant = %+v, want %+v", got, want)
	}
	for _, o := range up.Offers {
		for _, r := range o.Routes {
			if r.Free != nil && o.ID != of.ID && o.ID != "openrouter:heygen/heygen-voice-1-turbo" && o.ID != "openrouter:fish-audio/s3-pro" {
				t.Errorf("%s has a free variant: %+v", o.ID, r.Free)
			}
		}
	}

	// From its last day on, the variant is gone.
	src.Now = func() time.Time { return time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC) }
	up, err = src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r := offerByID(t, up.Offers, of.ID).Routes[0]; r.Free != nil {
		t.Errorf("an expired free variant is kept: %+v", r.Free)
	}
}

// Since 15 December 2026 the speech list carries a free id beside its paid
// one, as heygen-voice-1-turbo:free: it stays a free route of the paid
// model and is no model of its own.
func TestAFreeIdInTheSpeechListIsNoModel(t *testing.T) {
	src := source(fixtureServer(t, map[string]http.HandlerFunc{
		"/api/v1/audio/speech/models": edited(t, "speech.json", func(entries []map[string]any) []map[string]any {
			for _, e := range entries {
				if e["id"] == "heygen/heygen-voice-1-turbo" {
					free := maps.Clone(e)
					free["id"] = "heygen/heygen-voice-1-turbo:free"
					return append(entries, free)
				}
			}
			t.Fatal("no HeyGen Voice 1 Turbo in speech.json")
			return nil
		}),
	}))
	up, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, of := range up.Offers {
		if strings.HasSuffix(of.ProviderModelID, freeSuffix) {
			t.Errorf("%s is an offer of its own", of.ID)
		}
	}
	of := offerByID(t, up.Offers, "openrouter:heygen/heygen-voice-1-turbo")
	if !slices.ContainsFunc(of.Routes, func(r Route) bool { return r.Free != nil }) {
		t.Errorf("the paid model lost its free route: %+v", of.Routes)
	}
}

func TestAFreeVariantTakesOneImageFromWords(t *testing.T) {
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	of := Offer{Routes: []Route{{Provider: "paid"}, {Provider: "recraft", Free: &FreeVariant{Model: "m:free", Until: "2026-11-28"}}}}
	if r, ok := of.FreeRoute(day, 0, 1); !ok || r.Provider != "recraft" {
		t.Errorf("words: %v %v", r.Provider, ok)
	}
	for _, c := range []struct {
		name           string
		now            time.Time
		images, result int
	}{
		{"two results", day, 0, 2},
		{"a photo it does not take", day, 1, 1},
		{"on its last day", time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC), 0, 1},
	} {
		if _, ok := of.FreeRoute(c.now, c.images, c.result); ok {
			t.Errorf("%s goes to the free variant", c.name)
		}
	}
	of.Routes[1].Free.Inputs = []string{"image"}
	if _, ok := of.FreeRoute(day, 3, 1); !ok {
		t.Error("a variant that takes photos refuses three")
	}
}

func TestSpeechParamsLeaveOutWhatFramyNeverSends(t *testing.T) {
	got := speechParams(nil, []orSpeechModality{{Type: "speech", SupportedParameters: map[string]Param{
		"voice":                   {Type: "unknown"},
		"separate_tracks":         {Type: Boolean},
		"stream_format":           {Type: Enum, Values: []any{"sse"}},
		"timestamp_granularities": {Type: "unknown"},
	}}})
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{"voice"}) {
		t.Errorf("speech settings = %v, want the voice alone", names)
	}
}

// A text input that takes turns (Gemini TTS, Fish other than S1, as of
// 8 December 2026) gives the model and each such route a second voice, with
// the voices of the first; one that does not, none.
func TestATextOfTurnsTakesASecondVoice(t *testing.T) {
	up, err := source(fixtureServer(t, nil)).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gemini := offerByID(t, up.Offers, "openrouter:google/gemini-3.8-flash-tts")
	second, ok := gemini.Params[SecondVoiceParam]
	if !ok || second.Type != Enum || !slices.Equal(second.Values, gemini.Params[VoiceParam].Values) || second.Required {
		t.Errorf("Gemini's second voice = %+v, want the voices of the first, not required", second)
	}
	for _, r := range gemini.Routes {
		if _, ok := r.Params[SecondVoiceParam]; !ok {
			t.Errorf("route %s takes no second voice", r.Provider)
		}
	}
	if fish := offerByID(t, up.Offers, "openrouter:fish-audio/s2.1-pro"); fish.Params[SecondVoiceParam].Type != Text {
		t.Errorf("S2.1 Pro's second voice = %+v, want a text, as its voice", fish.Params[SecondVoiceParam])
	}
	if _, ok := offerByID(t, up.Offers, "openrouter:fish-audio/s1").Params[SecondVoiceParam]; ok {
		t.Error("S1, whose text takes no turns, has a second voice")
	}
}

// supported_tasks becomes the task setting, and required_input_modalities
// joins the kinds of input a video model takes (OpenRouter's video models,
// 8 December 2026).
func TestAVideoModelsTasksAndRequiredInputs(t *testing.T) {
	var listing struct {
		Data []map[string]any `json:"data"`
	}
	raw, err := os.ReadFile(filepath.Join(fixtures, "videos.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &listing); err != nil {
		t.Fatal(err)
	}
	for _, m := range listing.Data {
		switch m["id"] {
		case "x-ai/grok-imagine-video":
			m["supported_tasks"] = []string{"generate", "edit", "extend"}
			m["required_input_modalities"] = []string{}
		case "black-forest-labs/flux-video-edit":
			m["supported_tasks"] = []string{"edit"}
			m["required_input_modalities"] = []string{"text", "video"}
		case "google/veo-3.1":
			m["supported_tasks"] = nil
		}
	}
	videos, err := json.Marshal(listing)
	if err != nil {
		t.Fatal(err)
	}
	// /models leaving the video out, which the video listing still requires.
	var models struct {
		Data []map[string]any `json:"data"`
	}
	if raw, err = os.ReadFile(filepath.Join(fixtures, "models.json")); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &models); err != nil {
		t.Fatal(err)
	}
	for _, m := range models.Data {
		if m["id"] == "black-forest-labs/flux-video-edit" {
			m["architecture"].(map[string]any)["input_modalities"] = []string{"text"}
		}
	}
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	srv := fixtureServer(t, map[string]http.HandlerFunc{
		"/api/v1/videos/models": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(videos) },
		"/api/v1/models":        func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(modelsJSON) },
	})
	up, err := source(srv).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	grok := offerByID(t, up.Offers, "openrouter:x-ai/grok-imagine-video")
	if p := grok.Params["task"]; p.Type != Enum || !slices.Equal(p.Values, []any{"generate", "edit", "extend"}) || p.Default != nil {
		t.Errorf("Grok's task = %+v, want the three tasks with no default", p)
	}
	edit := offerByID(t, up.Offers, "openrouter:black-forest-labs/flux-video-edit")
	if p := edit.Params["task"]; !slices.Equal(p.Values, []any{"edit"}) {
		t.Errorf("FLUX Video Edit's task = %+v, want edit alone", p)
	}
	if !slices.Equal(edit.InputModalities, []string{"text", "video"}) {
		t.Errorf("FLUX Video Edit takes %v, and needs text and a video", edit.InputModalities)
	}
	if _, ok := offerByID(t, up.Offers, "openrouter:google/veo-3.1").Params["task"]; ok {
		t.Error("Veo 3.1, which only generates, has a task")
	}
}
