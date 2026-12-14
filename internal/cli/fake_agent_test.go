// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// fakeCatalog is the fake server's side of discovery: the vocabulary, the
// cards, the list made from them, and the quote. It follows the contract
// and the server of #67 (internal/agent) as far as the CLI can tell.
type fakeCatalog struct {
	fields agentapi.Fields
	// cards by id; the list is made from them in this order.
	order []string
	cards map[string]*agentapi.Card
	// payable is what the list and the cards say of each model for a
	// signed-in person.
	payable map[string]bool
	// lenient quotes a field the model lacks instead of refusing it.
	lenient bool
	// nulls answers every list as null, as a careless server might.
	nulls bool
	// quoteDown answers every quote 503 unavailable.
	quoteDown bool

	// What the CLI sent.
	modelQueries []string
	cardAsks     []string
	quotes       []agentapi.QuoteRequest
	fieldsAsks   int
}

func f64(v float64) *float64 { return &v }

func newFakeCatalog() *fakeCatalog {
	c := &fakeCatalog{
		fields: agentapi.Fields{
			Fields: []agentapi.FieldDef{
				{Name: "aspect", Flag: "--aspect", Kinds: []string{"image", "video"}, Type: "enum", Meaning: "The shape of the result."},
				{Name: "res", Flag: "--res", Kinds: []string{"image", "video"}, Type: "enum", Meaning: "The level of detail."},
				{Name: "duration", Flag: "--duration", Kinds: []string{"video"}, Type: "enum", Unit: "seconds", Meaning: "The length of the video, or auto."},
				{Name: "effort", Flag: "--effort", Kinds: []string{"image"}, Type: "enum", Values: []any{"minimal", "low", "medium", "high", "xhigh", "max", "auto"}, Meaning: "How hard the model works."},
				{Name: "input_detail", Flag: "--input-detail", Kinds: []string{"image"}, Type: "enum", Values: []any{"low", "medium", "high", "max"}, Meaning: "How closely the model reads the inputs."},
				{Name: "count", Flag: "--count", Kinds: []string{"image", "video"}, Type: "integer", Unit: "results", Meaning: "How many results one run makes."},
				{Name: "format", Flag: "--format", Kinds: []string{"image"}, Type: "enum", Values: []any{"png", "jpeg", "webp", "svg", "gif"}, Meaning: "The file type."},
				{Name: "compression", Flag: "--compression", Kinds: []string{"image"}, Type: "integer", Meaning: "How much a jpeg or webp is compressed."},
				{Name: "sound", Flag: "--sound", Kinds: []string{"video"}, Type: "boolean", Meaning: "Make sound with the video."},
				{Name: "seed", Flag: "--seed", Kinds: []string{"image", "video"}, Type: "integer", Min: f64(0), Max: f64(agentapi.MaxSeed), Meaning: "A whole number that makes a run repeatable."},
				{Name: "avoid", Flag: "--avoid", Kinds: []string{"video"}, Type: "text", Meaning: "What must not appear."},
				{Name: "upscale", Flag: "--upscale", Kinds: []string{"video"}, Type: "range", Unit: "times", Meaning: "How many times larger."},
				{Name: "fast", Flag: "--fast", Kinds: []string{"image", "video"}, Type: "boolean", Meaning: "The model's faster mode."},
			},
			Roles: []agentapi.RoleDef{
				{Name: "ref", Flag: "--ref", Media: []string{"image", "video", "audio"}, Meaning: "A reference the model follows."},
				{Name: "start", Flag: "--start", Media: []string{"image"}, Meaning: "The first frame of a video."},
				{Name: "end", Flag: "--end", Media: []string{"image"}, Meaning: "The last frame of a video."},
				{Name: "source", Flag: "--source", Media: []string{"video"}, Meaning: "The video the model edits."},
			},
		},
		cards:   map[string]*agentapi.Card{},
		payable: map[string]bool{},
	}
	est := func(kind string, usd float64, label string) *agentapi.Estimate {
		return &agentapi.Estimate{Kind: kind, USD: usd, MaxUSD: usd, Shown: usd, Label: label}
	}
	c.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{
			ID: "openai/gpt-image-2.6-flare", ShortID: "gpt-image-2.6-flare", Kind: "image", Name: "GPT Image 2.6 Flare", Maker: "OpenAI",
			Price: est("about", 0.04355, "about $0.044"), TypicalSeconds: 40, Does: []string{"create", "edit", "gif"}, Weight: "medium", Family: "GPT Image", CardVersion: "flare-1",
		},
		Pay: []agentapi.PaySource{
			{Source: "openai", Offer: "openai:gpt-image-2.6-flare", Only: []string{"res", "planning"}},
			{Source: "openrouter", Offer: "openrouter:openai/gpt-image-2.6-flare", Connected: true, Last4: "x7Qk", Status: "valid"},
		},
		Inputs: []agentapi.CardInput{{Role: "ref", Media: "image", Max: 16}},
		Fields: []agentapi.CardField{
			{Name: "aspect", Type: "enum", Values: []any{"1:1", "3:2", "16:9"}, Default: "1:1", DefaultFrom: "input", Pricing: true,
				Prices: map[string]agentapi.Estimate{"1:1": *est("about", 0.04355, "about $0.044"), "16:9": *est("about", 0.05, "about $0.05")}},
			{Name: "res", Type: "enum", Values: []any{"1K", "2K"}, Default: "1K", DefaultFrom: "default", Sources: []string{"openai"}},
			{Name: "count", Type: "integer", Min: f64(1), Max: f64(6), Default: float64(1), DefaultFrom: "default", Pricing: true},
			{Name: "format", Type: "enum", Values: []any{"png", "jpeg", "gif"}, Default: "png", DefaultFrom: "default"},
			{Name: "compression", Type: "integer", Min: f64(0), Max: f64(100), DefaultFrom: "provider"},
			{Name: "background", Type: "enum", Values: []any{"transparent", "opaque", "auto"}, Default: "auto", DefaultFrom: "default",
				Only: map[string][]any{"format": {"png", "jpeg"}}},
		},
		Combos:  []map[string]any{{"aspect": "1:1", "res": "1K"}, {"aspect": "16:9", "res": "2K"}},
		Rules:   []string{"With --pay openai, only the pairs of --aspect and --res under combos exist."},
		Example: `framy image "a red fox in fresh snow at dawn" --model gpt-image-2.6-flare`,
	}, true)
	c.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{
			ID: "google/gemini-nano-banana-2.1", ShortID: "gemini-nano-banana-2.1", Kind: "image", Name: "Nano Banana 2.1", Maker: "Google",
			Price: est("about", 0.033624, "about $0.034"), CardVersion: "banana-1",
		},
		Pay: []agentapi.PaySource{
			{Source: "gemini", Offer: "gemini:gemini-nano-banana-2.1"},
		},
		Inputs: []agentapi.CardInput{{Role: "ref", Media: "image", Max: 14}, {Role: "ref", Media: "video", Max: 1, MaxSecs: 60, MaxBytes: 50_000_000, Note: "only with --pay gemini"}},
		Fields: []agentapi.CardField{
			{Name: "aspect", Type: "enum", Values: []any{"1:1", "16:9"}, Default: "1:1", DefaultFrom: "input"},
			{Name: "input_detail", Type: "enum", Values: []any{"low", "max"}, DefaultFrom: "provider", Sources: []string{"gemini"}},
		},
		Unmapped: []string{"tool_choice"},
		Example:  `framy image "a red fox" --model gemini-nano-banana-2.1`,
	}, true)
	c.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{
			ID: "alibaba/wan-3.0", ShortID: "wan-3.0", Kind: "video", Name: "Wan 3.0", Maker: "Alibaba",
			Price: est("exact", 0.5, "$0.50"), TypicalSeconds: 95, CardVersion: "wan-1",
		},
		Pay: []agentapi.PaySource{{Source: "openrouter", Offer: "openrouter:alibaba/wan-3.0", Connected: true, Last4: "x7Qk", Status: "valid"}},
		Inputs: []agentapi.CardInput{
			{Role: "start", Media: "image", Max: 1}, {Role: "end", Media: "image", Max: 1},
			{Role: "ref", Media: "video", Max: 5, MinSecs: 1, MaxSecs: 15, TotalSecs: 15, MaxBytes: 100_000_000},
		},
		Fields: []agentapi.CardField{
			{Name: "duration", Type: "enum", Values: []any{float64(2), float64(5), float64(10)}, Default: float64(5), DefaultFrom: "default", Pricing: true,
				Prices: map[string]agentapi.Estimate{"2": *est("exact", 0.2, "$0.20"), "5": *est("exact", 0.5, "$0.50"), "10": *est("exact", 1, "$1.00")}},
			{Name: "count", Type: "integer", Min: f64(1), Max: f64(4), Default: float64(1), DefaultFrom: "default", Pricing: true},
			{Name: "sound", Type: "boolean", Values: []any{false, true}, Default: true, DefaultFrom: "default"},
			{Name: "seed", Type: "integer", Min: f64(0), Max: f64(agentapi.MaxSeed), DefaultFrom: "provider"},
			{Name: "avoid", Type: "text", DefaultFrom: "provider"},
			{Name: "fast", Type: "boolean", Values: []any{false, true}, Default: false, DefaultFrom: "default", Pricing: true},
		},
		Rules:   []string{"--end needs --start."},
		Example: `framy video "a fox trots" --model wan-3.0`,
	}, true)
	c.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{
			ID: "bytedance/seedance-2.5", ShortID: "seedance-2.5", Kind: "video", Name: "Seedance 2.5", Maker: "ByteDance",
			Price: est("exact", 1.16523, "$1.17"), TypicalSeconds: 60, Does: []string{"create", "animate"}, Weight: "heavy", PriceFor: "5 s at 720p", UpTo: &agentapi.Reach{Res: "4K", Seconds: 30, Refs: 30}, CardVersion: "seed-1",
		},
		Pay:     []agentapi.PaySource{{Source: "openrouter", Offer: "openrouter:bytedance/seedance-2.5"}},
		Inputs:  []agentapi.CardInput{{Role: "start", Media: "image", Max: 1}, {Role: "end", Media: "image", Max: 1}},
		Fields:  []agentapi.CardField{{Name: "duration", Type: "enum", Values: []any{"auto", float64(5)}, Default: float64(5), DefaultFrom: "default"}},
		Example: `framy video "a fox" --model seedance-2.5`,
	}, false)
	c.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{
			ID: "old/veo-2", ShortID: "veo-2", Kind: "video", Name: "Veo 2", Maker: "Google",
			Price: &agentapi.Estimate{Kind: "unknown", Label: "price unknown"}, Outdated: "google/veo-3.1", Deprecated: true, ShutsDown: "2026-12-20", CardVersion: "veo2-1",
		},
		Pay:     []agentapi.PaySource{},
		Inputs:  []agentapi.CardInput{{Role: "start", Media: "image", Max: 1}},
		Fields:  []agentapi.CardField{},
		Example: `framy video "a fox" --model veo-2`,
	}, true)
	return c
}

func (c *fakeCatalog) add(card *agentapi.Card, payable bool) {
	c.order = append(c.order, card.ID)
	c.cards[card.ID] = card
	c.payable[card.ID] = payable
}

func (c *fakeCatalog) lookup(id string) *agentapi.Card {
	if card, ok := c.cards[id]; ok {
		return card
	}
	for _, card := range c.cards {
		if card.ShortID == id {
			return card
		}
	}
	return nil
}

// signedIn says the request carries a token the fake knows, which makes
// payable and connected mean something.
func (f *fake) signedIn(r *http.Request) bool {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return tok != "" && f.tokens[tok]
}

func (f *fake) handleFields(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cat.fieldsAsks++
	if f.cat.nulls {
		out := f.cat.fields
		out.Roles = nil
		out.Fields = slices.Clone(out.Fields)
		for i := range out.Fields {
			out.Fields[i].Kinds = nil
		}
		reply(w, http.StatusOK, out)
		return
	}
	reply(w, http.StatusOK, f.cat.fields)
}

func (f *fake) handleModels(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	f.cat.modelQueries = append(f.cat.modelQueries, q.Encode())
	if k := q.Get("kind"); k != "" && k != "image" && k != "video" {
		reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadValue, Field: "kind", Message: "kind is image or video"})
		return
	}
	var can []string
	for _, n := range strings.Split(q.Get("can"), ",") {
		if n != "" {
			can = append(can, n)
		}
	}
	maxUSD := -1.0
	if s := q.Get("max_usd"); s != "" {
		maxUSD, _ = strconv.ParseFloat(s, 64)
	}
	out := agentapi.Models{Models: []agentapi.ModelSummary{}}
	for _, id := range f.cat.order {
		card := f.cat.cards[id]
		s := summaryOf(card)
		if f.signedIn(r) {
			s.Payable = ptr(f.cat.payable[id])
		}
		if f.cat.nulls {
			s.Roles, s.FieldNames = nil, nil
		}
		keep := (q.Get("kind") == "" || s.Kind == q.Get("kind"))
		if maxUSD >= 0 && (s.Price == nil || s.Price.Kind == "unknown" || s.Price.MaxUSD > maxUSD) {
			keep = false
		}
		for _, n := range can {
			if !slices.Contains(s.Roles, n) && !slices.Contains(s.FieldNames, n) && !slices.Contains(s.Does, n) {
				keep = false
			}
		}
		if keep {
			out.Models = append(out.Models, s)
		}
	}
	if q.Get("sort") == "name" {
		slices.SortFunc(out.Models, func(a, b agentapi.ModelSummary) int { return strings.Compare(a.Name, b.Name) })
	}
	reply(w, http.StatusOK, out)
}

func summaryOf(card *agentapi.Card) agentapi.ModelSummary {
	s := agentapi.ModelSummary{ModelInfo: card.ModelInfo, Roles: []string{}, FieldNames: []string{}}
	for _, in := range card.Inputs {
		if !slices.Contains(s.Roles, in.Role) {
			s.Roles = append(s.Roles, in.Role)
		}
	}
	for _, fd := range card.Fields {
		s.FieldNames = append(s.FieldNames, fd.Name)
	}
	return s
}

func (f *fake) handleCard(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := r.PathValue("id")
	f.cat.cardAsks = append(f.cat.cardAsks, id)
	card := f.cat.lookup(id)
	if card == nil {
		reply(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrUnknownModel, Message: "no model has the id or short id " + id})
		return
	}
	out := *card
	if f.signedIn(r) {
		out.Payable = ptr(f.cat.payable[card.ID])
	}
	if f.cat.nulls {
		out.Pay, out.Inputs, out.Fields = nil, nil, nil
	}
	reply(w, http.StatusOK, out)
}

// handleQuote answers a plan made from the request: each field as set by
// the agent, the payer openrouter, and a plan per model to compare.
func (f *fake) handleQuote(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cat
	if !f.signedIn(r) {
		reply(w, http.StatusUnauthorized, map[string]string{"error": agentapi.ErrSignIn})
		return
	}
	if c.quoteDown {
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": agentapi.ErrUnavailable})
		return
	}
	var req agentapi.QuoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": agentapi.ErrBadRequest, "message": err.Error()})
		return
	}
	f.cat.quotes = append(f.cat.quotes, req)
	plan := func(model string) (agentapi.Plan, *agentapi.Error) { return f.planOf(req.RunRequest, model) }
	main, refusal := plan(req.Model)
	if refusal != nil {
		status := http.StatusBadRequest
		if refusal.Code == agentapi.ErrUnknownModel {
			status = http.StatusNotFound
		}
		reply(w, status, refusal)
		return
	}
	out := agentapi.Quote{Plan: main}
	for _, m := range req.Compare {
		p, refusal := plan(m)
		if refusal != nil {
			p.Model, p.Refusal, p.Fields = m, refusal, nil
		}
		out.Compare = append(out.Compare, p)
	}
	if c.nulls {
		out.Plan.Fields = nil
		for i := range out.Compare {
			out.Compare[i].Fields = nil
		}
	}
	reply(w, http.StatusOK, out)
}

// planOf is the plan of req on model, as the quote and POST runs make
// it: each field given as set by the agent, the rest from the card, the
// payer openrouter, and the price from the card; fakeRuns.adjust changes
// the payer and the price where a test asks. The fake's lock is held.
func (f *fake) planOf(req agentapi.RunRequest, model string) (agentapi.Plan, *agentapi.Error) {
	c := f.cat
	card := c.lookup(model)
	if card == nil {
		return agentapi.Plan{}, &agentapi.Error{Code: agentapi.ErrUnknownModel, Message: "no model " + model}
	}
	kind := req.Kind
	if kind == "" {
		kind = card.Kind
	}
	p := agentapi.Plan{
		Model: card.ID, Kind: kind, Inputs: req.Inputs, Count: 1, Jobs: 1, CardVersion: card.CardVersion,
		Payer:    agentapi.Payer{Source: "openrouter", Offer: "openrouter:" + card.ID, Last4: "x7Qk", Why: "the cheapest of your keys with every field this run asks for"},
		Estimate: *card.Price, Fields: []agentapi.ResolvedField{},
	}
	if kind == agentapi.KindSpeech && (req.CustomVoice != 0 || slices.ContainsFunc(req.Inputs, func(in agentapi.Input) bool {
		if in.Meta != nil {
			return strings.HasPrefix(in.Meta.ContentType, "audio/")
		}
		return strings.HasPrefix(f.runs.files[in.File].contentType, "audio/")
	})) {
		p.Consent = &agentapi.ConsentWording{ConsentVersion: consentVersion, ConsentText: consentText}
	}
	for _, cf := range card.Fields {
		v, ok := req.Fields[cf.Name]
		switch {
		case ok:
			p.Fields = append(p.Fields, agentapi.ResolvedField{Name: cf.Name, Value: v, SetBy: "you"})
		case cf.DefaultFrom == "provider":
			p.Unused = append(p.Unused, cf.Name)
		default:
			p.Fields = append(p.Fields, agentapi.ResolvedField{Name: cf.Name, Value: cf.Default, SetBy: cf.DefaultFrom})
		}
	}
	for name := range req.Fields {
		if !c.lenient && !slices.ContainsFunc(card.Fields, func(cf agentapi.CardField) bool { return cf.Name == name }) {
			return p, &agentapi.Error{Code: agentapi.ErrUnsupportedField, Field: name, Message: card.ID + " has no field " + name}
		}
	}
	if n, ok := req.Fields[agentapi.FieldCount].(float64); ok && n >= 1 {
		p.Count = int(n)
		for _, cf := range card.Fields {
			if cf.Name == agentapi.FieldCount && cf.Max != nil && n > *cf.Max {
				return p, &agentapi.Error{Code: agentapi.ErrBadValue, Field: cf.Name, Min: cf.Min, Max: cf.Max, Message: "count is out of the model's range"}
			}
		}
	}
	f.runs.adjust(&p, req)
	return p, nil
}
