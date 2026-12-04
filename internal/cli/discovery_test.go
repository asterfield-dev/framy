// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func TestFields(t *testing.T) {
	h := newHarness(t)
	var v agentapi.Fields
	h.run("fields").data(t, &v)
	if len(v.Fields) != len(h.f.cat.fields.Fields) || len(v.Roles) != 4 || v.Fields[0].Name != "aspect" {
		t.Errorf("fields %+v", v)
	}
	if len(h.f.agents) == 0 {
		t.Error("nothing was asked")
	}

	h.term = true
	r := h.run("fields")
	for _, want := range []string{
		"field         flag            values or range",
		"aspect        --aspect        per model",
		"duration      --duration      per model (seconds)",
		"effort        --effort        minimal, low, medium, high, xhigh, max, auto",
		"input_detail  --input-detail  low, medium, high, max",
		"seed          --seed          0 to 2147483647",
		"sound         --sound         true or false",
		"upscale       --upscale       a number, per model (times)",
		"avoid         --avoid         text",
		"role    flag      takes",
		"ref     --ref     image, video, audio  A reference the model follows.",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestModels(t *testing.T) {
	h := newHarness(t)
	var ms agentapi.Models
	h.run("models").data(t, &ms)
	if len(ms.Models) != 5 || ms.Models[0].ID != "openai/gpt-image-2.6-flare" || ms.Models[0].Payable != nil {
		t.Fatalf("models %+v", ms)
	}
	if ms.Models[0].CardVersion != "flare-1" || !sameSet(ms.Models[2].Roles, "start", "end", "ref") {
		t.Errorf("a line lacks the card version or the roles: %+v", ms.Models[2])
	}

	// Signed in, each line says whether the person can pay.
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.run("models", "--kind", "video", "--can", "start, end", "--max-usd", "$1", "--free=false", "--sort", "name").data(t, &ms)
	last := h.f.cat.modelQueries[len(h.f.cat.modelQueries)-1]
	if last != "can=start%2Cend&kind=video&max_usd=1&sort=name" {
		t.Errorf("query %q", last)
	}
	if len(ms.Models) != 1 || ms.Models[0].ShortID != "wan-3.0" || ms.Models[0].Payable == nil || !*ms.Models[0].Payable {
		t.Errorf("filtered %+v", ms.Models)
	}
	h.run("models", "--free").data(t, &ms)
	if len(ms.Models) != 1 || !ms.Models[0].Free {
		t.Errorf("free %+v", ms.Models)
	}
	// The language goes to the server as it is given; the server reads it.
	h.run("pick", "--kind", "video", "--language", "pt-BR").data(t, &pickOut{})
	if last := h.f.cat.modelQueries[len(h.f.cat.modelQueries)-1]; last != "kind=video&language=pt-BR" {
		t.Errorf("query %q", last)
	}
	h.run("models", "--can", "start,format").data(t, &ms)
	if len(ms.Models) != 0 {
		t.Errorf("no model has both: %+v", ms.Models)
	}

	for _, args := range [][]string{
		{"models", "--kind", "audio"},
		{"models", "--sort", "cost"},
		{"models", "--max-usd", "-1"},
		{"models", "--max-usd", "cheap"},
		{"models", "extra"},
	} {
		e := h.run(args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if e["hint"] != "framy models --help" {
			t.Errorf("%v: hint %v", args, e["hint"])
		}
	}
	e := h.run("models", "--kind", "audio").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["field"] != "kind" || len(e["allowed"].([]any)) != 3 {
		t.Errorf("error %v", e)
	}

	h.term = true
	r := h.run("models")
	row := func(cells ...string) string {
		return strings.TrimRight(fmt.Sprintf("%-22s  %-5s  %-13s  %-6s  %s", cells[0], cells[1], cells[2], cells[3], cells[4]), " ")
	}
	for _, want := range []string{
		row("gpt-image-2.6-flare", "image", "about $0.044", "~40 s", "payable now, suggested"),
		row("gemini-nano-banana-2.1", "image", "about $0.034", "-", "on the free allowance, payable now"),
		row("wan-3.0", "video", "$0.50", "~2 min", "payable now"),
		row("seedance-2.5", "video", "$1.17", "~60 s", "not payable now, suggested"),
		row("veo-2", "video", "price unknown", "-", "payable now, outdated by google/veo-3.1, deprecated, shuts down 2026-12-20"),
		"framy model <id>",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	h.run("models", "--can", "start,format")
	if r := h.run("models", "--can", "start,format"); !strings.Contains(r.stdout, "No model fits") {
		t.Errorf("empty text %q", r.stdout)
	}
}

// sameSet says list holds exactly want, in any order.
func sameSet(list []string, want ...string) bool {
	if len(list) != len(want) {
		return false
	}
	for _, w := range want {
		found := false
		for _, l := range list {
			found = found || l == w
		}
		if !found {
			return false
		}
	}
	return true
}

func TestModelCard(t *testing.T) {
	h := newHarness(t)
	var card agentapi.Card
	h.run("model", "gpt-image-2.6-flare").data(t, &card)
	if card.ID != "openai/gpt-image-2.6-flare" || len(card.Fields) != 6 || len(card.Combos) != 2 || card.CardVersion != "flare-1" {
		t.Errorf("card %+v", card)
	}
	// The full id works too, its slash kept in the path.
	h.run("model", "alibaba/wan-3.0").data(t, &card)
	if card.ShortID != "wan-3.0" || h.f.cat.cardAsks[len(h.f.cat.cardAsks)-1] != "alibaba/wan-3.0" {
		t.Errorf("by id: %+v, asked %v", card, h.f.cat.cardAsks)
	}

	e := h.run("model", "nope").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)
	if e["hint"] != "framy models" {
		t.Errorf("hint %v", e["hint"])
	}
	for _, bad := range []string{"../auth/logout", "a//b", "a b", "", "x?y=1"} {
		h.run("model", bad).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}
	h.run("model").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	h.term = true
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	r := h.run("model", "gpt-image-2.6-flare")
	for _, want := range []string{
		"GPT Image 2.6 Flare (openai/gpt-image-2.6-flare, short id gpt-image-2.6-flare)",
		"image by OpenAI",
		"at the defaults: about $0.044; typically ~40 s",
		"payable now; suggested",
		"card version flare-1",
		"  openai      not connected; offer openai:gpt-image-2.6-flare; only this way has --res, --planning",
		"  openrouter  key ...x7Qk (valid); offer openrouter:openai/gpt-image-2.6-flare",
		"  openrouter  key ...x7Qk (valid)",
		"  --ref  image  up to 16",
		"  --aspect  1:1, 3:2, 16:9\n      default from the first input, else 1:1; changes the price\n      prices: 1:1 about $0.044, 16:9 about $0.05",
		"  --res  1K, 2K\n      default 1K; only with --pay openai",
		"  --count  1 to 6, whole\n      default 1; changes the price",
		"  --compression  0 to 100, whole\n      when not set, framy sends nothing and the provider decides",
		"  --background  transparent, opaque, auto\n      default auto; only with --format png or jpeg",
		"combos: only these combinations of their values exist\n  --aspect 1:1 --res 1K\n  --aspect 16:9 --res 2K",
		"rules\n  With --pay openai",
		"example\n  framy image \"a red fox in fresh snow at dawn\" --model gpt-image-2.6-flare",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	r = h.run("model", "gemini-nano-banana-2.1")
	for _, want := range []string{
		"  free    the free allowance; locks --res 1K",
		"  gemini  not connected",
		"  --ref  video  up to 1; up to 60 s each; up to 50 MB each; only with --pay gemini",
		"  --input-detail  low, max\n      when not set, framy sends nothing and the provider decides; only with --pay gemini",
		"not mapped yet, so a run cannot set them\n  tool_choice",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	// A price that is only a floor says why, and a discounted one its
	// listed price.
	h.f.cat.cards["alibaba/wan-3.0"].Price = &agentapi.Estimate{Kind: "from", USD: 0.5, MaxUSD: 0.5, Shown: 0.5, Label: "from $0.50",
		Note: "each second of a ref clip adds to it", Discount: 0.4, ListUSD: 0.8333}
	r = h.run("model", "wan-3.0")
	for _, want := range []string{
		"at the defaults: from $0.50; typically ~2 min\n  listed at $0.833, 40% off; each second of a ref clip adds to it\n",
		"  --ref    video  up to 5; 1 to 15 s each; 15 s in all; up to 100 MB each",
		"  --duration  2, 5, 10\n      default 5; changes the price\n      prices: 2 $0.20, 5 $0.50, 10 $1.00",
		"  --sound  true or false\n      default true",
		"  --seed  0 to 2147483647, whole",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestPick(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	var p pickOut
	h.run("pick", "--kind", "video").data(t, &p)
	// wan-3.0 is payable, seedance-2.5 suggested but not payable, veo-2
	// deprecated.
	if p.Fit != 3 || len(p.Picks) != 3 || p.Picks[0].ShortID != "wan-3.0" || p.Picks[1].ShortID != "seedance-2.5" || p.Picks[2].ShortID != "veo-2" {
		t.Fatalf("picks %+v", p)
	}
	if p.Picks[0].Reason != "cheapest that fits; payable now" {
		t.Errorf("reason %q", p.Picks[0].Reason)
	}
	if p.Picks[1].Reason != "suggested by framy; fastest that fits; not payable now" {
		t.Errorf("reason %q", p.Picks[1].Reason)
	}
	if !strings.Contains(p.Picks[2].Reason, "deprecated, shuts down 2026-12-20") || p.Next != "framy model wan-3.0" {
		t.Errorf("pick %+v", p)
	}

	// With --fast the time comes first, before what can be paid for now,
	// and each reason starts with it; an unknown time goes last.
	h.run("pick", "--kind", "video", "--fast").data(t, &p)
	if p.Fit != 3 || len(p.Picks) != 3 || p.Picks[0].ShortID != "seedance-2.5" || p.Picks[1].ShortID != "wan-3.0" || p.Picks[2].ShortID != "veo-2" {
		t.Fatalf("fast: %+v", p)
	}
	if p.Picks[0].Reason != "typically ~60 s; fastest that fits; suggested by framy; not payable now" ||
		!strings.HasPrefix(p.Picks[1].Reason, "typically ~2 min; cheapest that fits") || !strings.HasPrefix(p.Picks[2].Reason, "typical time unknown; ") ||
		p.Next != "framy model seedance-2.5" {
		t.Errorf("fast reasons: %q, %q, %q", p.Picks[0].Reason, p.Picks[1].Reason, p.Picks[2].Reason)
	}
	// Among equal times what can be paid for now comes first.
	h.f.cat.cards["alibaba/wan-3.0"].TypicalSeconds = 60
	h.run("pick", "--kind", "video", "--fast", "--limit", "1").data(t, &p)
	if p.Picks[0].ShortID != "wan-3.0" {
		t.Errorf("a tie: %+v", p.Picks)
	}
	h.f.cat.cards["alibaba/wan-3.0"].TypicalSeconds = 95

	// A stray false after a flag that is true or false names the fix.
	e := h.run("pick", "--fast", "false").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if !strings.Contains(e["message"].(string), "write --fast=false") || e["field"] != "fast" {
		t.Errorf("stray false: %v", e)
	}
	e = h.run("models", "--free", "false").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if !strings.Contains(e["message"].(string), "write --free=false") || e["field"] != "free" {
		t.Errorf("stray false: %v", e)
	}
	// Among the payable images the suggested one leads; the free one next.
	h.run("pick", "--kind", "image").data(t, &p)
	if p.Picks[0].ShortID != "gpt-image-2.6-flare" || p.Picks[1].ShortID != "gemini-nano-banana-2.1" ||
		!strings.Contains(p.Picks[1].Reason, "cheapest that fits; on the free allowance") {
		t.Errorf("images: %+v", p.Picks)
	}
	h.run("pick", "--can", "start", "--max-usd", "0.6").data(t, &p)
	if len(p.Picks) != 1 || p.Picks[0].ShortID != "wan-3.0" {
		t.Errorf("max-usd: %+v", p.Picks)
	}
	var none pickOut
	h.run("pick", "--can", "source").data(t, &none)
	if len(none.Picks) != 0 || none.Picks == nil || none.Next != "" {
		t.Errorf("none: %+v", none)
	}
	h.run("pick", "--limit", "0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	h.term = true
	r := h.run("pick", "--kind", "video", "--limit", "2")
	for _, want := range []string{
		"1.  wan-3.0       video  $0.50  ~2 min  cheapest that fits",
		"2.  seedance-2.5  video  $1.17  ~60 s   suggested by framy",
		"1 more fit; --limit 3 shows them all.",
		"next: framy model wan-3.0",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	if r := h.run("pick", "--can", "source"); !strings.Contains(r.stdout, "No model fits the need") {
		t.Errorf("empty text %q", r.stdout)
	}
}

// The cheapest model a key pays for keeps a place among the picks, the
// last one, even behind more suggestions and free models than --limit
// shows; a model of the free allowance says what keeps a run on it.
func TestPickKeepsTheCheapestOnAKey(t *testing.T) {
	yes := true
	line := func(id string, usd float64, free, suggested bool, fields, freeFields []string) agentapi.ModelSummary {
		e := &agentapi.Estimate{Kind: agentapi.EstimateExact, USD: usd, MaxUSD: usd, Shown: usd, Label: fmt.Sprintf("$%.2f", usd)}
		if free {
			e = &agentapi.Estimate{Kind: agentapi.EstimateExact, Label: "free"}
		}
		return agentapi.ModelSummary{
			ModelInfo: agentapi.ModelInfo{ID: "m/" + id, ShortID: id, Kind: "video", Price: e, Free: free, Payable: &yes, Suggested: suggested},
			Roles:     []string{"start"}, FieldNames: fields, FreeFields: freeFields,
		}
	}
	models := []agentapi.ModelSummary{
		line("a", 0.30, false, true, nil, nil),
		line("b", 0.39, false, true, nil, nil),
		line("free", 0, true, false, []string{"aspect", "res"}, nil),
		line("open", 0, true, false, []string{"aspect", "res", "seed"}, []string{"aspect"}),
		line("all", 0, true, false, []string{"aspect"}, []string{"aspect"}),
		line("cheap", 0.05, false, false, nil, nil),
	}
	p := pick(models, false, 5)
	if len(p.Picks) != 5 || p.Fit != 6 || p.Picks[4].ShortID != "cheap" {
		t.Fatalf("picks %+v", p.Picks)
	}
	if p.Picks[4].Reason != "cheapest that fits on a key; payable now" {
		t.Errorf("cheap: %q", p.Picks[4].Reason)
	}
	reasons := map[string]string{}
	for _, l := range pick(models, false, 6).Picks {
		reasons[l.ShortID] = l.Reason
	}
	for id, want := range map[string]string{
		"free": "on the free allowance if no field is set",
		"open": "on the free allowance unless --res or --seed is set",
		"all":  "on the free allowance; payable now",
	} {
		if !strings.Contains(reasons[id], want) {
			t.Errorf("%s: %q lacks %q", id, reasons[id], want)
		}
	}
	// An outdated model, cheaper still, does not take the place.
	old := line("old", 0.01, false, false, nil, nil)
	old.Outdated = "m/cheap"
	if p := pick(append(slices.Clone(models), old), false, 5); p.Picks[4].ShortID != "cheap" {
		t.Errorf("outdated: %+v", p.Picks)
	}
	// Shown anyway, it keeps its place; with --limit 1 the first stays.
	if p := pick(models, false, 6); p.Picks[5].ShortID != "cheap" {
		t.Errorf("all shown: %+v", p.Picks)
	}
	if p := pick(models, false, 1); len(p.Picks) != 1 || p.Picks[0].ShortID != "a" {
		t.Errorf("limit 1: %+v", p.Picks)
	}
}
