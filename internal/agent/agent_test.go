// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/web"
)

var update = flag.Bool("update", false, "write the golden cards anew")

// fixture is the catalog built from OpenRouter's answers of 27 October
// 2026 and the embedded files, as the sync builds it (catalogtest.Built).
func fixture(t *testing.T) (catalog.Snapshot, catalog.Vocabulary) {
	t.Helper()
	snap, files := catalogtest.Built(t)
	return snap, files.Vocabulary
}

func cloneParams(p map[string]catalog.Param) map[string]catalog.Param {
	out := make(map[string]catalog.Param, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

// shownOnly is the catalog as the database gives it: shown models with
// their shown offers.
func shownOnly(models []catalog.Model) []catalog.Model { return catalogtest.Shown(models) }

type fakeStore struct {
	models  []catalog.Model
	synced  time.Time
	typical map[string]int
	reads   int
}

func (s *fakeStore) Catalog(context.Context) ([]catalog.Model, error) {
	s.reads++
	return s.models, nil
}
func (s *fakeStore) CatalogSyncedAt(context.Context) (time.Time, error) { return s.synced, nil }
func (s *fakeStore) TypicalSeconds(context.Context) (map[string]int, error) {
	return s.typical, nil
}

type fakeKeys []keys.Connection

func (k fakeKeys) List(context.Context, int64) ([]keys.Connection, error) { return k, nil }

// person signs in the request that has the header X-Person.
func person(r *http.Request) (int64, bool, error) {
	if r.Header.Get("X-Person") == "" {
		return 0, false, nil
	}
	return 7, true, nil
}

type harness struct {
	t     *testing.T
	site  *web.Server
	store *fakeStore
}

func newHarness(t *testing.T, cfg Config) *harness {
	t.Helper()
	snap, v := fixture(t)
	store := &fakeStore{models: shownOnly(snap.Models), synced: time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC), typical: map[string]int{}}
	cfg.Store, cfg.Vocabulary, cfg.Person = store, v, person
	if cfg.Version == "" {
		cfg.Version = "v0.1.0-alpha.12"
	}
	site, err := web.New(web.Config{Limits: web.Limits{web.ClassDefault: {}}})
	if err != nil {
		t.Fatal(err)
	}
	New(cfg).Register(site)
	return &harness{t: t, site: site, store: store}
}

func (h *harness) get(path string, signedIn bool) (int, []byte) {
	h.t.Helper()
	r := httptest.NewRequest(http.MethodGet, agentapi.PathPrefix+path, nil)
	if signedIn {
		r.Header.Set("X-Person", "1")
	}
	w := httptest.NewRecorder()
	h.site.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func (h *harness) decode(path string, signedIn bool, v any) {
	h.t.Helper()
	code, body := h.get(path, signedIn)
	if code != http.StatusOK {
		h.t.Fatalf("GET %s = %d %s", path, code, body)
	}
	if err := json.Unmarshal(body, v); err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
}

// The golden cards: every sentence, value, default and price a card says
// of the models #67 names, for nobody signed in; and as a person sees GPT
// Image with their OpenAI key.
func TestGoldenCards(t *testing.T) {
	h := newHarness(t, Config{})
	for _, id := range []string{
		"google/veo-3.1", "openai/gpt-image-2.6-flare", "google/gemini-nano-banana-2.1",
		"bytedance/seedance-2.5", "black-forest-labs/flux-video-upscale", "alibaba/wan-3.0", "alibaba/wan-3.0-prime",
	} {
		golden(t, h, id, false, strings.ReplaceAll(id, "/", "_"))
	}
	conn := keys.Connection{Provider: catalog.OpenAI, Last4: "x7Qk", Status: keys.Valid}
	person := newHarness(t, Config{Keys: fakeKeys{conn}})
	golden(t, person, "openai/gpt-image-2.6-flare", true, "person-with-openai-key_openai_gpt-image-2.6-flare")
}

// golden compares the card of a model with testdata/golden/<name>.json, or
// writes it there with -update.
func golden(t *testing.T, h *harness, id string, signedIn bool, name string) {
	t.Helper()
	code, body := h.get("models/"+id, signedIn)
	if code != http.StatusOK {
		t.Fatalf("%s: %d %s", id, code, body)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, body, "", "  "); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "golden", name+".json")
	if *update {
		if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run go test ./internal/agent -run TestGoldenCards -update", err)
	}
	if !bytes.Equal(pretty.Bytes(), want) {
		t.Errorf("the card %s changed; check it and run with -update:\n%s", name, pretty.String())
	}
}

var hexVersion = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Every shown model has a card an agent can act on: its defaults among its
// values, a provider's default where framy sends nothing, sentences without
// an em dash, a version, an example.
func TestEveryCard(t *testing.T) {
	snap, v := fixture(t)
	cv := build(shownOnly(snap.Models), v)
	if len(cv.views) < 60 {
		t.Fatalf("%d cards", len(cv.views))
	}
	pro := payer{conns: map[string]keys.Connection{
		catalog.ElevenLabs: {Provider: catalog.ElevenLabs, Status: keys.Valid, Capabilities: &keys.Capabilities{Tier: "pro", ImageVideo: true, IVC: boolp(true)}},
	}}
	checkView := func(vw *view, p payer) {
		c := vw.cardFor(p, nil)
		if !hexVersion.MatchString(c.CardVersion) || !strings.HasPrefix(c.Example, "framy "+c.Kind+" ") || len(c.Pay) == 0 {
			t.Errorf("%s: version %q, example %q, pay %v", c.ID, c.CardVersion, c.Example, c.Pay)
		}
		for _, r := range append(slices.Clone(c.Rules), c.Example) {
			if strings.ContainsRune(r, '\u2014') || strings.Contains(r, "%!") {
				t.Errorf("%s: %q", c.ID, r)
			}
		}
		// What the fixtures leave unsendable (no upstream named) is listed,
		// and nothing else.
		unmapped := slices.Clone(c.Unmapped)
		for _, o := range vw.offers {
			unmapped = slices.DeleteFunc(unmapped, func(p string) bool { return slices.Contains(o.om.Unsendable, p) })
		}
		if len(unmapped) > 0 {
			t.Errorf("%s: unmapped %v", c.ID, unmapped)
		}
		for _, f := range c.Fields {
			switch {
			case (f.Default == nil) != (f.DefaultFrom == agentapi.SetByProvider):
				t.Errorf("%s: %s defaults to %v from %q", c.ID, f.Name, f.Default, f.DefaultFrom)
			case f.Default != nil && len(f.Values) > 0 && !slices.ContainsFunc(f.Values, func(x any) bool { return sameJSON(x, f.Default) }):
				t.Errorf("%s: %s defaults to %v, not one of %v", c.ID, f.Name, f.Default, f.Values)
			case f.Pricing && len(f.Prices) < 2:
				t.Errorf("%s: %s changes the price with %d prices", c.ID, f.Name, len(f.Prices))
			}
		}
		// A card is a line of the list as well, and has no null list.
		b, _ := json.Marshal(c)
		if bytes.Contains(b, []byte("null")) {
			t.Errorf("%s: null in %s", c.ID, b)
		}
		var s agentapi.ModelSummary
		if err := json.Unmarshal(b, &s); err != nil || s.ID != c.ID {
			t.Errorf("%s: the card does not read as a summary: %v", c.ID, err)
		}
	}
	for _, vw := range cv.views {
		p := payer{conns: map[string]keys.Connection{}}
		if vw.gatedOnly {
			p = pro
		}
		checkView(vw, p)
		if vw.gated != nil {
			checkView(vw.gated, pro)
		}
	}
}

func TestIDsAndShortIDs(t *testing.T) {
	h := newHarness(t, Config{})
	var byID, byShort agentapi.Card
	h.decode("models/google/veo-3.1", false, &byID)
	h.decode("models/veo-3.1", false, &byShort)
	if byID.ID != "google/veo-3.1" || byID.ShortID != "veo-3.1" || !sameJSON(byID, byShort) {
		t.Fatalf("by id %s (%s), by short id %s", byID.ID, byID.ShortID, byShort.ID)
	}
	for _, id := range []string{"veo-9", "google/veo-9", "", "google/"} {
		code, body := h.get("models/"+id, false)
		var e agentapi.Error
		_ = json.Unmarshal(body, &e)
		if id == "" {
			// GET models/ is no route of a card.
			continue
		}
		if code != http.StatusNotFound || e.Code != agentapi.ErrUnknownModel {
			t.Errorf("%q: %d %s", id, code, body)
		}
	}
}

// TestASharedShortIDFindsNeither: Build gives a short id to one model only,
// but a catalog saved otherwise may have two with one; the name then finds
// neither rather than the one read last.
func TestASharedShortIDFindsNeither(t *testing.T) {
	snap, v := fixture(t)
	var models []catalog.Model
	for _, m := range snap.Models {
		if m.ID == "google/veo-3.1" || m.ID == "openai/gpt-image-2.6-flare" {
			models = append(models, m)
		}
	}
	if len(models) != 2 {
		t.Fatalf("%d models", len(models))
	}
	models[1].Traits.ShortID = catalog.ShortIDOf(models[0])
	c := build(models, v)
	if vw := c.lookup(catalog.ShortIDOf(models[0])); vw != nil {
		t.Fatalf("the shared short id found %s", vw.m.ID)
	}
	for _, m := range models {
		if vw := c.lookup(m.ID); vw == nil || vw.m.ID != m.ID {
			t.Fatalf("%s is not found by its id", m.ID)
		}
	}
}

func TestTheList(t *testing.T) {
	h := newHarness(t, Config{})
	h.store.typical = map[string]int{"openrouter:google/veo-3.1-fast": 40, "openrouter:google/veo-3.1": 90}
	var all agentapi.Models
	h.decode("models", false, &all)
	if len(all.Models) < 50 {
		t.Fatalf("%d models", len(all.Models))
	}
	if _, body := h.get("models", true); bytes.Contains(body, []byte("null")) {
		t.Fatal("a null list in the model list")
	}
	ids := map[string]agentapi.ModelSummary{}
	kinds, tools := []string{}, map[string]bool{}
	for _, s := range all.Models {
		ids[s.ID] = s
		if len(kinds) == 0 || kinds[len(kinds)-1] != s.Kind {
			kinds = append(kinds, s.Kind)
		}
		// What creates comes before the tools of its kind.
		if tooled(s.Does) {
			tools[s.Kind] = true
		} else if tools[s.Kind] {
			t.Errorf("%s creates, after a tool", s.ID)
		}
		if len(s.Does) == 0 {
			t.Errorf("%s does nothing framy can name", s.ID)
		}
		if s.Payable != nil || s.CardVersion == "" || s.FieldNames == nil || s.Roles == nil {
			t.Errorf("%s: payable %v, version %q", s.ID, s.Payable, s.CardVersion)
		}
	}
	if !slices.Equal(kinds, []string{agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech}) {
		t.Fatalf("the list goes %v", kinds)
	}
	if _, body := h.get("models", false); bytes.Contains(body, []byte("suggest")) {
		t.Fatal("the list puts a model forward")
	}
	if _, ok := ids["alibaba/wan-3.0-prime"]; ok {
		t.Fatal("a fast mode is a line of its own")
	}
	if w := ids["alibaba/wan-3.0"]; !slices.Contains(w.FieldNames, agentapi.FieldFast) {
		t.Fatalf("wan 3.0 fields %v", w.FieldNames)
	}

	check := func(query string, keep func(agentapi.ModelSummary) bool) []agentapi.ModelSummary {
		t.Helper()
		var got agentapi.Models
		h.decode("models?"+query, false, &got)
		if len(got.Models) == 0 {
			t.Fatalf("%s: no model", query)
		}
		for _, s := range got.Models {
			if !keep(s) {
				t.Errorf("%s: %s", query, s.ID)
			}
		}
		return got.Models
	}
	check("kind=video", func(s agentapi.ModelSummary) bool { return s.Kind == agentapi.KindVideo })
	check("can=start,end,sound", func(s agentapi.ModelSummary) bool {
		return slices.Contains(s.Roles, agentapi.RoleEnd) && slices.Contains(s.FieldNames, agentapi.FieldSound)
	})
	check("kind=image&max_usd=0.02", func(s agentapi.ModelSummary) bool {
		return s.Kind == agentapi.KindImage && s.Price != nil && s.Price.Kind != agentapi.EstimateUnknown && s.Price.MaxUSD <= 0.02
	})
	byPrice := check("sort=price", func(agentapi.ModelSummary) bool { return true })
	for i := 1; i < len(byPrice); i++ {
		a, b := byPrice[i-1].Price, byPrice[i].Price
		if b.Kind != agentapi.EstimateUnknown && (a.Kind == agentapi.EstimateUnknown || a.Shown > b.Shown) {
			t.Fatalf("sort=price: %s (%s) before %s (%s)", byPrice[i-1].ID, a.Label, byPrice[i].ID, b.Label)
		}
	}
	byTime := check("sort=time&kind=video", func(agentapi.ModelSummary) bool { return true })
	if byTime[0].ID != "google/veo-3.1-fast" || byTime[1].ID != "google/veo-3.1" || byTime[1].TypicalSeconds != 90 {
		t.Fatalf("sort=time: %s, %s", byTime[0].ID, byTime[1].ID)
	}
	byName := check("sort=name", func(agentapi.ModelSummary) bool { return true })
	if !slices.IsSortedFunc(byName, func(a, b agentapi.ModelSummary) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	}) {
		t.Fatal("sort=name is not by name")
	}

	// What a model does, by --can and by a search of what is said of it.
	for query, want := range map[string]string{
		"can=depth": "google/gemini-nano-banana-3-maps", "can=layers": "bytedance-seed/seedream-5-5-layerize",
		"can=svg&kind=image": "recraft/recraft-vectorize-pro", "can=voice-change": "elevenlabs/voice-changer-v2",
		"search=depth": "google/gemini-nano-banana-3-maps", "search=Remove+background": "bria/rmbg-3", "search=google+layers": "google/gemini-nano-banana-3-layers",
	} {
		got := check(query, func(agentapi.ModelSummary) bool { return true })
		if !slices.ContainsFunc(got, func(s agentapi.ModelSummary) bool { return s.ID == want }) {
			t.Errorf("%s does not find %s", query, want)
		}
	}
	check("can=upscale", func(s agentapi.ModelSummary) bool { return slices.Contains(s.Does, agentapi.DoesUpscale) })
	var none agentapi.Models
	if h.decode("models?search=zeppelin", false, &none); none.Models == nil || len(none.Models) != 0 {
		t.Errorf("a search of nothing gave %v", none.Models)
	}

	// Every weight is in use in every kind, and a tool has none.
	weights := map[string]int{}
	for _, s := range all.Models {
		if s.Weight != "" {
			weights[s.Kind+" "+s.Weight]++
			if tooled(s.Does) {
				t.Errorf("the tool %s weighs %s", s.ID, s.Weight)
			}
		}
	}
	for _, k := range kinds {
		for _, w := range []string{agentapi.WeightLight, agentapi.WeightMedium, agentapi.WeightHeavy} {
			if weights[k+" "+w] < 3 {
				t.Errorf("%s %s: %d models", k, w, weights[k+" "+w])
			}
		}
	}

	// A language keeps the voices that speak it: S3 Pro speaks Ukrainian and
	// no Belarusian; a voice whose maker lists no languages stays.
	for _, lang := range []string{"uk", "be", "pt-BR"} {
		got := check("language="+lang, func(s agentapi.ModelSummary) bool { return s.Kind == agentapi.KindSpeech })
		has := func(id string) bool {
			return slices.ContainsFunc(got, func(s agentapi.ModelSummary) bool { return s.ID == id })
		}
		if !has("fish-audio/s2.1-pro") || has("elevenlabs/eleven-flash-v2") || (lang == "be") == has("fish-audio/s3-pro") {
			t.Errorf("language=%s keeps S2.1 Pro %v, Flash v2 (English only) %v, S3 Pro %v", lang, has("fish-audio/s2.1-pro"), has("elevenlabs/eleven-flash-v2"), has("fish-audio/s3-pro"))
		}
	}

	for query, field := range map[string]string{
		"kind=audio": "kind", "sort=cheapest": "sort", "free=maybe": "free", "max_usd=-1": "max_usd", "can=start,wings": "can",
		"language=Ukrainian": "language",
	} {
		code, body := h.get("models?"+query, false)
		var e agentapi.Error
		if err := json.Unmarshal(body, &e); err != nil || code != http.StatusBadRequest || e.Code != agentapi.ErrBadValue || e.Field != field {
			t.Errorf("%s: %d %s", query, code, body)
		}
	}
}

// The person's card names their keys, whether they can pay, and the price
// on the source they would pay with.
func TestThePersonsCard(t *testing.T) {
	conn := keys.Connection{Provider: catalog.OpenAI, Last4: "x7Qk", Status: keys.Valid}
	h := newHarness(t, Config{Keys: fakeKeys{conn}})
	var c agentapi.Card
	h.decode("models/gpt-image-2.6-flare", true, &c)
	var openai, openrouter agentapi.PaySource
	for _, s := range c.Pay {
		switch s.Source {
		case agentapi.PayOpenAI:
			openai = s
		case agentapi.PayOpenRouter:
			openrouter = s
		}
	}
	if !openai.Connected || openai.Last4 != "x7Qk" || openai.Status != "valid" || openrouter.Connected || c.Payable == nil || !*c.Payable {
		t.Fatalf("pay %+v, payable %v", c.Pay, c.Payable)
	}
	var nobody agentapi.Card
	h.decode("models/gpt-image-2.6-flare", false, &nobody)
	if nobody.Payable != nil || nobody.CardVersion != c.CardVersion {
		t.Fatalf("nobody: payable %v, version %s and %s", nobody.Payable, nobody.CardVersion, c.CardVersion)
	}

	// No key for MAI or HeyGen: neither is payable now, and nothing pays
	// for them but a key (framy pays for no run).
	var mai, heygen agentapi.Card
	h.decode("models/microsoft/mai-image-2.7-flash", true, &mai)
	h.decode("models/heygen/heygen-video-1", true, &heygen)
	if mai.Payable == nil || *mai.Payable || heygen.Payable == nil || *heygen.Payable || heygen.Price == nil || heygen.Price.Label == "free" {
		t.Fatalf("mai payable %v; heygen payable %v at %+v", mai.Payable, heygen.Payable, heygen.Price)
	}
	for _, s := range heygen.Pay {
		if s.Source == agentapi.PayFreeGone || s.Connected {
			t.Fatalf("heygen pay %+v", heygen.Pay)
		}
	}
}

// The version follows what an agent must know of a model, not its price.
func TestCardVersion(t *testing.T) {
	snap, v := fixture(t)
	models := shownOnly(snap.Models)
	find := func(models []catalog.Model) (int, *view) {
		cv := build(models, v)
		i := slices.IndexFunc(models, func(m catalog.Model) bool { return m.ID == "google/veo-3.1" })
		return i, cv.byID["google/veo-3.1"]
	}
	i, before := find(models)
	if again := build(models, v).byID["google/veo-3.1"]; again.card.CardVersion != before.card.CardVersion {
		t.Fatal("the same catalog gave another version")
	}

	dearer := slices.Clone(models)
	veo := dearer[i]
	veo.Offers = slices.Clone(veo.Offers)
	veo.Offers[0].Routes = slices.Clone(veo.Offers[0].Routes)
	r := &veo.Offers[0].Routes[0]
	r.SKUs, r.Prices = map[string]string{}, slices.Clone(r.Prices)
	for k, val := range models[i].Offers[0].Routes[0].SKUs {
		x, _ := strconv.ParseFloat(val, 64)
		r.SKUs[k] = strconv.FormatFloat(2*x, 'f', -1, 64)
	}
	for j := range r.Prices {
		r.Prices[j].CostUSD *= 2
	}
	dearer[i] = veo
	_, after := find(dearer)
	if after.card.CardVersion != before.card.CardVersion || sameJSON(after.offers[0].est, before.offers[0].est) {
		t.Fatalf("a new price changed the version (%s, %s) or not the price", after.card.CardVersion, before.card.CardVersion)
	}

	narrower := slices.Clone(models)
	veo = narrower[i]
	veo.Offers = slices.Clone(veo.Offers)
	veo.Offers[0].Params = cloneParams(veo.Offers[0].Params)
	a := veo.Offers[0].Params["aspect_ratio"]
	a.Values = a.Values[:1]
	veo.Offers[0].Params["aspect_ratio"] = a
	narrower[i] = veo
	if _, after := find(narrower); after.card.CardVersion == before.card.CardVersion {
		t.Fatal("fewer aspects kept the version")
	}
}

func TestMetaAndFields(t *testing.T) {
	h := newHarness(t, Config{Version: "v0.1.0-alpha.12"})
	var m agentapi.Meta
	h.decode("meta", false, &m)
	if m.API != agentapi.Version || m.Server != "0.1.0-alpha.12" || m.MinCLI != MinCLI || m.CatalogSyncedAt == nil {
		t.Fatalf("meta %+v", m)
	}
	var f agentapi.Fields
	h.decode("fields", false, &f)
	if len(f.Fields) != 75 || len(f.Roles) != 4 {
		t.Fatalf("%d fields, %d roles", len(f.Fields), len(f.Roles))
	}
	for _, d := range f.Fields {
		if d.Flag != flagOf(d.Name) || d.Meaning == "" || len(d.Kinds) == 0 {
			t.Errorf("field %+v", d)
		}
	}
	if seed := f.Fields[slices.IndexFunc(f.Fields, func(d agentapi.FieldDef) bool { return d.Name == agentapi.FieldSeed })]; seed.Min == nil || *seed.Max != agentapi.MaxSeed {
		t.Fatalf("seed %+v", seed)
	}
	if h.store.reads != 1 {
		t.Fatalf("the catalog was read %d times", h.store.reads)
	}
}

// The vocabulary of catalog/fields.yaml is the contract's.
func TestTheVocabularyIsTheContracts(t *testing.T) {
	_, v := fixture(t)
	var fields, roles []string
	for _, f := range v.Fields {
		fields = append(fields, f.Name)
	}
	for _, r := range v.Roles {
		roles = append(roles, r.Name)
	}
	want := []string{
		agentapi.FieldAspect, agentapi.FieldRes, agentapi.FieldDuration, agentapi.FieldEffort, agentapi.FieldPlanning,
		agentapi.FieldInputDetail, agentapi.FieldCount, agentapi.FieldFormat, agentapi.FieldCompression, agentapi.FieldBackground,
		agentapi.FieldGIFFrames, agentapi.FieldGIFFrameMS, agentapi.FieldSound, agentapi.FieldSeed, agentapi.FieldAvoid,
		agentapi.FieldSearch, agentapi.FieldImageSearch, agentapi.FieldUpscale, agentapi.FieldCreativity, agentapi.FieldFast,
		agentapi.FieldVoice, agentapi.FieldSecondVoice, agentapi.FieldLanguage, agentapi.FieldSpeed, agentapi.FieldDirection,
		agentapi.FieldStability, agentapi.FieldSimilarity, agentapi.FieldStyle, agentapi.FieldSpeakerBoost, agentapi.FieldTextNorm,
		agentapi.FieldAudioFilter, agentapi.FieldAudioSpace, agentapi.FieldAudioBG, agentapi.FieldAudioDistance,
		agentapi.FieldAudioReverb, agentapi.FieldAudioPan, agentapi.FieldRemoveNoise,
		agentapi.FieldVoiceMode, agentapi.FieldAccent, agentapi.FieldAccentStrength, agentapi.FieldMelodyStrength,
		agentapi.FieldCadenceStrength, agentapi.FieldSourceLanguage,
		agentapi.FieldCloneStrength, agentapi.FieldKeyterms, agentapi.FieldVisualGuidance, agentapi.FieldAudioGuidance,
		agentapi.FieldHDR, agentapi.FieldFPS, agentapi.FieldCameraMotion, agentapi.FieldEnableThinking,
		agentapi.FieldAutoFix, agentapi.FieldCodec, agentapi.FieldBitrateMode,
		agentapi.FieldKeepAudio, agentapi.FieldEditPrecision, agentapi.FieldEffectStrength, agentapi.FieldSystemPrompt,
		agentapi.FieldArtStyle, agentapi.FieldMultiClip,
		agentapi.FieldExtendOutput, agentapi.FieldSteps, agentapi.FieldImageCreativity,
		agentapi.FieldShapeStacking, agentapi.FieldPreserveAlpha, agentapi.FieldInputSharpness, agentapi.FieldMaxLayers,
		agentapi.FieldMapKind, agentapi.FieldKeepOutfit, agentapi.FieldEnhanceModel, agentapi.FieldFaceEnhancement, agentapi.FieldSubjectDetection,
		agentapi.FieldPitch, agentapi.FieldVolume, agentapi.FieldExpressiveness,
	}
	if !slices.Equal(fields, want) {
		t.Fatalf("fields %v, the contract's %v", fields, want)
	}
	if !slices.Equal(roles, []string{agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource}) {
		t.Fatalf("roles %v", roles)
	}
	effort, _ := v.Field(agentapi.FieldEffort)
	if !slices.Equal(effort.Values, append(slices.Clone(agentapi.EffortLadder), agentapi.Auto)) {
		t.Fatalf("effort %v", effort.Values)
	}
	seed, _ := v.Field(agentapi.FieldSeed)
	count, _ := v.Field(agentapi.FieldCount)
	if *seed.Min != 0 || *seed.Max != agentapi.MaxSeed || count.Several[catalog.Image] != agentapi.MaxCountImages || count.Several[catalog.Video] != agentapi.MaxCountVideos {
		t.Fatalf("seed %v..%v, count %v", *seed.Min, *seed.Max, count.Several)
	}
	if catalog.CodeUnsupportedField != agentapi.ErrUnsupportedField || catalog.CodeBadValue != agentapi.ErrBadValue ||
		agentapi.ExitCode(catalog.CodeWrongInputs) != agentapi.ExitRefused ||
		agentapi.ExitCode(catalog.CodeCannotContinue) != agentapi.ExitRefused {
		t.Fatal("the mapping's error codes are not the contract's")
	}
	if catalog.SetByYou != agentapi.SetByYou || catalog.SetByDerived != agentapi.SetByDerived || catalog.DefaultFromFramy != agentapi.SetByDefault ||
		catalog.DefaultFromInput != agentapi.SetByInput || catalog.DefaultFromProvider != agentapi.SetByProvider {
		t.Fatal("where a value came from is not in the contract's words")
	}
	for _, from := range []string{catalog.DefaultFromFramy, catalog.DefaultFromInput, catalog.DefaultFromProvider} {
		if !slices.Contains([]string{agentapi.SetByDefault, agentapi.SetByInput, agentapi.SetByProvider}, from) {
			t.Fatalf("default from %s", from)
		}
	}
}

// max_usd keeps a model only when the most a run at the defaults can cost
// is known and within it: an unknown price has no figure, and a from price
// only a floor.
func TestABudgetNeedsACeiling(t *testing.T) {
	for _, tc := range []struct {
		e    *agentapi.Estimate
		want bool
	}{
		{nil, false},
		{&agentapi.Estimate{Kind: agentapi.EstimateUnknown}, false},
		{&agentapi.Estimate{Kind: agentapi.EstimateFrom, USD: 0.1, MaxUSD: 0.1}, false},
		{&agentapi.Estimate{Kind: agentapi.EstimateAbout, USD: 0.1, MaxUSD: 0.1}, true},
		{&agentapi.Estimate{Kind: agentapi.EstimateUpTo, USD: 0.1, MaxUSD: 0.6}, false},
		{&agentapi.Estimate{Kind: agentapi.EstimateExact, USD: 0.5, MaxUSD: 0.5}, true},
	} {
		if got := withinBudget(tc.e, 0.5); got != tc.want {
			t.Errorf("%+v within $0.50 = %v", tc.e, got)
		}
	}
}

// The version covers the ways to pay as every agent sees them, and not who
// is connected with which key.
func TestCardVersionCoversThePay(t *testing.T) {
	snap, v := fixture(t)
	c := build(shownOnly(snap.Models), v).byID["heygen/heygen-video-1"].card
	if len(c.Pay) == 0 {
		t.Fatalf("pay %+v", c.Pay)
	}
	version := func(edit func(*agentapi.Card)) string {
		x := c
		x.Pay = slices.Clone(c.Pay)
		edit(&x)
		return versionOf(x)
	}
	if version(func(*agentapi.Card) {}) != c.CardVersion {
		t.Fatal("the same card gave another version")
	}
	if version(func(x *agentapi.Card) { x.Pay[0].Offer = "openrouter:another" }) == c.CardVersion {
		t.Fatal("another offer kept the version")
	}
	if version(func(x *agentapi.Card) { x.Pay[0].Only = []string{"seed"} }) == c.CardVersion {
		t.Fatal("another only kept the version")
	}
	if version(func(x *agentapi.Card) { x.Pay[0].Connected, x.Pay[0].Last4, x.Pay[0].Status = true, "x7Qk", "valid" }) != c.CardVersion {
		t.Fatal("a connection changed the version")
	}
}

// A price of one value is taken at the card's defaults where the model
// has them, and says in at what else it was taken at where it does not:
// GPT Image's 4K does not come at the default 1:1, 2K does.
func TestAPriceSaysWhatItIsAt(t *testing.T) {
	snap, v := fixture(t)
	c := build(shownOnly(snap.Models), v).byID["openai/gpt-image-2.6-flare"].card
	i := slices.IndexFunc(c.Fields, func(f agentapi.CardField) bool { return f.Name == agentapi.FieldRes })
	if i < 0 {
		t.Fatal("no res on the card")
	}
	prices := c.Fields[i].Prices
	if e := prices["2K"]; e.At != nil || e.Note != "" {
		t.Errorf("2K at the default aspect: at %v, note %q", e.At, e.Note)
	}
	if e := prices["4K"]; e.At[agentapi.FieldAspect] != "16:9" || len(e.At) != 1 {
		t.Errorf("4K: at %v, note %q", e.At, e.Note)
	}
	if e := prices["4K"]; e.Offer != prices["2K"].Offer {
		t.Errorf("4K on %s, 2K on %s", e.Offer, prices["2K"].Offer)
	}
}

// A model that cannot run without files keeps its price: the card prices it
// with the fewest it takes and says so in at, and every shown offer
// resolves at its defaults. The five here need a picture as --ref; their
// prices were exact on ef364304, and these fields changed the price.
func TestAModelThatNeedsFilesKeepsItsPrice(t *testing.T) {
	snap, v := fixture(t)
	models := shownOnly(snap.Models)
	cv := build(models, v)
	for id, pricing := range map[string][]string{
		"krea/k3-edit":                         {"res", "effort", "count"}, // effort: thinking_mode high costs $0.02 more
		"recraft/recraft-v4-styles":            {"count"},
		"recraft/recraft-v4-styles-pro":        {"count"},
		"recraft/recraft-v4-styles-vector":     {"count"},
		"recraft/recraft-v4-styles-pro-vector": {"count"},
	} {
		vw := cv.byID[id]
		if vw == nil {
			t.Fatalf("%s is not shown", id)
		}
		e := vw.infoFor(payer{}, nil).Price
		if e == nil || e.Kind != agentapi.EstimateExact || !maps.Equal(e.At, map[string]any{agentapi.RoleRef: 1}) {
			t.Errorf("%s: price %+v", id, e)
		}
		var got []string
		for _, f := range vw.card.Fields {
			if f.Pricing {
				got = append(got, f.Name)
				for value, p := range f.Prices {
					if p.At[agentapi.RoleRef] != 1 {
						t.Errorf("%s: %s %s is at %v", id, f.Name, value, p.At)
					}
				}
			}
		}
		if !slices.Equal(got, pricing) {
			t.Errorf("%s: pricing fields %v, want %v", id, got, pricing)
		}
		if !slices.Contains(vw.card.Rules, "The prices on this card are for a 1024x1024 picture as --ref.") {
			t.Errorf("%s: rules %q", id, vw.card.Rules)
		}
	}
	b := builder{v: v, models: models}
	for _, m := range models {
		for _, of := range m.Offers {
			if _, _, _, ok := b.estimate(m, of, nil, nil); !ok {
				t.Errorf("%s does not resolve at its defaults", of.ID)
			}
		}
	}
}

// One failed read of a video's endpoints changes nothing an agent sees: the
// build carries Veo's upstream over from the catalog before, so OpenRouter
// keeps --avoid on its card and card_version stays. With no catalog before,
// OpenRouter's offer loses the field, as it would on a first sync; fal.ai's
// own offer of Veo keeps it.
func TestAFailedEndpointsReadKeepsTheCard(t *testing.T) {
	_, v := fixture(t)
	const veo, failing = "google/veo-3.1", "/api/v1/models/google/veo-3.1/endpoints"
	cardOf := func(snap catalog.Snapshot) agentapi.Card {
		t.Helper()
		vw := build(shownOnly(snap.Models), v).byID[veo]
		if vw == nil {
			t.Fatalf("%s is not shown", veo)
		}
		return vw.card
	}
	// avoids: OpenRouter's offer has --avoid. A field every offer has
	// lists no sources.
	avoids := func(c agentapi.Card) bool {
		return slices.ContainsFunc(c.Fields, func(f agentapi.CardField) bool {
			return f.Name == agentapi.FieldAvoid && (len(f.Sources) == 0 || slices.Contains(f.Sources, agentapi.PayOpenRouter))
		})
	}
	before := catalogtest.Build(t, nil)
	want := cardOf(before)
	if !avoids(want) {
		t.Fatal("Veo has no --avoid with its upstream read")
	}
	after := cardOf(catalogtest.Build(t, catalogtest.Shown(before.Models), failing))
	if after.CardVersion != want.CardVersion || !avoids(after) {
		t.Errorf("after a failed read: version %s, want %s; --avoid %v", after.CardVersion, want.CardVersion, avoids(after))
	}
	if first := cardOf(catalogtest.Build(t, nil, failing)); avoids(first) || first.CardVersion == want.CardVersion {
		t.Errorf("a first sync with the read failed keeps --avoid")
	}
}

// ElevenLabs image and video offers require a Pro+ key with Image & Video
// permission: gated-only models (Creatify Aurora) are hidden from the list and
// return 404 on GET models without it, and shared models (Veo 3.1) omit the
// ElevenLabs offer until the person connects a qualifying key.
func TestElevenLabsImageVideoGating(t *testing.T) {
	freeEL := keys.Connection{
		Provider:     catalog.ElevenLabs,
		Last4:        "fr11",
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "free", ImageVideo: false, IVC: boolp(false)},
	}
	proEL := keys.Connection{
		Provider:     catalog.ElevenLabs,
		Last4:        "pr11",
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "pro", ImageVideo: true, IVC: boolp(true), CreditsUsed: 5000, CreditsLimit: 500000},
	}
	has := func(list []agentapi.ModelSummary, id string) bool {
		return slices.ContainsFunc(list, func(s agentapi.ModelSummary) bool { return s.ID == id })
	}
	hasSource := func(pay []agentapi.PaySource, src string) bool {
		return slices.ContainsFunc(pay, func(s agentapi.PaySource) bool { return s.Source == src })
	}

	for _, tc := range []struct {
		name     string
		conns    fakeKeys
		signedIn bool
		wantGate bool
	}{
		{"unauthenticated", nil, false, false},
		{"free elevenlabs key", fakeKeys{freeEL}, true, false},
		{"pro elevenlabs key", fakeKeys{proEL}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{Keys: tc.conns})
			var all agentapi.Models
			h.decode("models", tc.signedIn, &all)
			// ElevenLabs speech models are always visible.
			for _, id := range []string{"elevenlabs/eleven-v4", "elevenlabs/voice-changer", "elevenlabs/voice-isolator", "elevenlabs/dubbing"} {
				if !has(all.Models, id) {
					t.Errorf("list missing speech model %s", id)
				}
			}
			// Gated-only video models appear only for Pro+ Image & Video.
			for _, id := range []string{"creatify/aurora", "creatify/aurora-2"} {
				if has(all.Models, id) != tc.wantGate {
					t.Errorf("list has %s = %v, want %v", id, has(all.Models, id), tc.wantGate)
				}
			}
			// GET models/creatify/aurora-2 returns 404 without Pro+, 200 with Pro+.
			code, body := h.get("models/creatify/aurora-2", tc.signedIn)
			if tc.wantGate {
				if code != http.StatusOK {
					t.Fatalf("GET creatify/aurora-2 = %d %s", code, body)
				}
				var c agentapi.Card
				if err := json.Unmarshal(body, &c); err != nil || c.Payable == nil || !*c.Payable {
					t.Fatalf("aurora-2 card: %v %+v", err, c.Payable)
				}
			} else {
				var e agentapi.Error
				if code != http.StatusNotFound || json.Unmarshal(body, &e) != nil || e.Code != agentapi.ErrUnknownModel || !strings.Contains(e.Message, "Pro") {
					t.Fatalf("GET creatify/aurora-2 without Pro = %d %s", code, body)
				}
			}
			// Shared model Veo 3.1 includes elevenlabs pay source only for Pro+.
			var veo agentapi.Card
			h.decode("models/google/veo-3.1", tc.signedIn, &veo)
			if hasSource(veo.Pay, agentapi.PayElevenLabs) != tc.wantGate {
				t.Errorf("veo pay sources has elevenlabs = %v, want %v: %+v", hasSource(veo.Pay, agentapi.PayElevenLabs), tc.wantGate, veo.Pay)
			}
		})
	}
}

func boolp(b bool) *bool { return &b }
