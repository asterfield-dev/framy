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
	var whole agentapi.Models
	h.run("models", "--all", "--full").data(t, &whole)
	if len(whole.Models) != 5 || whole.Models[0].ID != "openai/gpt-image-2.6-flare" || whole.Models[0].Payable != nil {
		t.Fatalf("models %+v", whole)
	}
	if whole.Models[0].CardVersion != "flare-1" || !sameSet(whole.Models[2].Roles, "start", "end", "ref") {
		t.Errorf("a line lacks the card version or the roles: %+v", whole.Models[2])
	}
	// The short line is what a choice needs, and the older model is left
	// out and counted.
	var ms agentapi.ModelsBrief
	short := h.run("models")
	short.data(t, &ms)
	if len(ms.Models) != 4 || ms.Older != 1 || ms.Models[0].ID != "gpt-image-2.6-flare" || ms.Models[0].Weight != "medium" {
		t.Fatalf("short %+v", ms)
	}
	for _, m := range ms.Models {
		if m.ID == "seedance-2.5" && (m.Price != "$1.17 for 5 s at 720p" || m.UpTo != "4K, 30 s, 30 refs" || !sameSet(m.Does, "create", "animate")) {
			t.Errorf("seedance %+v", m)
		}
	}
	if strings.Contains(short.stdout, "field_names") || strings.Contains(short.stdout, "card_version") {
		t.Errorf("the short list carries what only --full should: %s", short.stdout)
	}
	// Only an older model fits: it is the answer.
	h.run("models", "--kind", "video", "--search", "veo").data(t, &ms)
	if last := h.f.cat.modelQueries[len(h.f.cat.modelQueries)-1]; last != "kind=video&search=veo" {
		t.Errorf("query %q", last)
	}

	// Signed in, each line says whether the person can pay.
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.run("models", "--kind", "video", "--can", "start, end", "--max-usd", "$1", "--sort", "name").data(t, &ms)
	last := h.f.cat.modelQueries[len(h.f.cat.modelQueries)-1]
	if last != "can=start%2Cend&kind=video&max_usd=1&sort=name" {
		t.Errorf("query %q", last)
	}
	if len(ms.Models) != 1 || ms.Models[0].ID != "wan-3.0" || ms.Models[0].Payable == nil || !*ms.Models[0].Payable {
		t.Errorf("filtered %+v", ms.Models)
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
		return strings.TrimRight(fmt.Sprintf("%-22s  %-5s  %-6s  %-21s  %-6s  %-15s  %s", cells[0], cells[1], cells[2], cells[3], cells[4], cells[5], cells[6]), " ")
	}
	for _, want := range []string{
		row("gpt-image-2.6-flare", "image", "medium", "about $0.044", "~40 s", "create edit gif", "payable now"),
		row("gemini-nano-banana-2.1", "image", "-", "about $0.034", "-", "", "payable now"),
		row("wan-3.0", "video", "-", "$0.50", "~2 min", "", "payable now"),
		row("seedance-2.5", "video", "heavy", "$1.17 for 5 s at 720p", "~60 s", "create animate", "up to 4K, 30 s, 30 refs, not payable now"),
		"1 older model left out; --all lists them too.",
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
		"at the defaults: about $0.044 (medium for its kind); typically ~40 s",
		"payable now",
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
	// wan-3.0 is payable, seedance-2.5 not, veo-2 deprecated.
	if p.Fit != 3 || len(p.Picks) != 3 || p.Picks[0].ID != "wan-3.0" || p.Picks[1].ID != "seedance-2.5" || p.Picks[2].ID != "veo-2" {
		t.Fatalf("picks %+v", p)
	}
	if p.Picks[0].Reason != "cheapest that fits" {
		t.Errorf("reason %q", p.Picks[0].Reason)
	}
	if p.Picks[1].Reason != "fastest that fits; 2.3x the cheapest; not payable now" {
		t.Errorf("reason %q", p.Picks[1].Reason)
	}
	if !strings.Contains(p.Picks[2].Reason, "price not known before the run") || !strings.Contains(p.Picks[2].Reason, "deprecated, shuts down 2026-12-20") ||
		p.Next != "framy models --kind video" || p.Picks[0].Model != nil {
		t.Errorf("pick %+v", p)
	}
	h.run("pick", "--kind", "video", "--full").data(t, &p)
	if p.Picks[0].Model == nil || p.Picks[0].Model.CardVersion == "" {
		t.Errorf("--full: %+v", p.Picks[0])
	}

	// With --fast the time comes first, before what can be paid for now,
	// and each reason starts with it; an unknown time goes last.
	h.run("pick", "--kind", "video", "--fast").data(t, &p)
	if p.Fit != 3 || len(p.Picks) != 3 || p.Picks[0].ID != "seedance-2.5" || p.Picks[1].ID != "wan-3.0" || p.Picks[2].ID != "veo-2" {
		t.Fatalf("fast: %+v", p)
	}
	if p.Picks[0].Reason != "typically ~60 s; fastest that fits; 2.3x the cheapest; not payable now" ||
		!strings.HasPrefix(p.Picks[1].Reason, "typically ~2 min; cheapest that fits") || !strings.HasPrefix(p.Picks[2].Reason, "typical time unknown; ") {
		t.Errorf("fast reasons: %q, %q, %q", p.Picks[0].Reason, p.Picks[1].Reason, p.Picks[2].Reason)
	}
	// Among equal times what can be paid for now comes first.
	h.f.cat.cards["alibaba/wan-3.0"].TypicalSeconds = 60
	h.run("pick", "--kind", "video", "--fast", "--limit", "1").data(t, &p)
	if p.Picks[0].ID != "wan-3.0" {
		t.Errorf("a tie: %+v", p.Picks)
	}
	h.f.cat.cards["alibaba/wan-3.0"].TypicalSeconds = 95

	// A stray false after a flag that is true or false names the fix.
	e := h.run("pick", "--fast", "false").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if !strings.Contains(e["message"].(string), "write --fast=false") || e["field"] != "fast" {
		t.Errorf("stray false: %v", e)
	}
	// A flag framy no longer has is a usage error: --free asked for the
	// models of the free allowance framy had until 10 December 2026.
	h.run("models", "--free").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	// From the cheapest to the dearest, with no model put forward.
	h.run("pick", "--kind", "image").data(t, &p)
	if p.Picks[0].ID != "gemini-nano-banana-2.1" || p.Picks[1].ID != "gpt-image-2.6-flare" ||
		!strings.Contains(p.Picks[0].Reason, "cheapest that fits") || p.Picks[1].Reason != "fastest that fits; 1.3x the cheapest" {
		t.Errorf("images: %+v", p.Picks)
	}
	h.run("pick", "--can", "start", "--max-usd", "0.6").data(t, &p)
	if len(p.Picks) != 1 || p.Picks[0].ID != "wan-3.0" {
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
		"wan-3.0       video  -      $0.50                  ~2 min                  cheapest that fits",
		"seedance-2.5  video  heavy  $1.17 for 5 s at 720p  ~60 s   create animate  fastest that fits; 2.3x the cheapest",
		"1 more fit. These are spread over the prices; none is framy's favourite.",
		"all of them: framy models --kind video",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	if r := h.run("pick", "--can", "source"); !strings.Contains(r.stdout, "No model fits the need") {
		t.Errorf("empty text %q", r.stdout)
	}
}

// The picks are spread from the cheapest to the dearest, a family once
// while there is another, and an outdated model comes only when nothing
// current is left.
func TestPickSpreadsOverThePrices(t *testing.T) {
	yes, no := true, false
	line := func(id, family string, usd float64, does ...string) agentapi.ModelSummary {
		e := &agentapi.Estimate{Kind: agentapi.EstimateExact, USD: usd, MaxUSD: usd, Shown: usd, Label: fmt.Sprintf("$%.2f", usd)}
		return agentapi.ModelSummary{
			ModelInfo: agentapi.ModelInfo{ID: "m/" + id, ShortID: id, Kind: "image", Price: e, Payable: &yes, Family: family, Does: does},
			Roles:     []string{"ref"},
		}
	}
	models := []agentapi.ModelSummary{
		line("a", "A", 0.01, "create"), line("a-big", "A", 0.02, "create"), line("b", "B", 0.03, "create"),
		line("c", "C", 0.04, "create"), line("c-wide", "C", 0.05, "create", "edit", "transparent"),
		line("d", "D", 0.20, "create"), line("d-pro", "D", 0.40, "create"),
	}
	ids := func(p pickOut) (out []string) {
		for _, l := range p.Picks {
			out = append(out, l.ID)
		}
		return out
	}
	p := pick(models, false, 4)
	if got := ids(p); !slices.Equal(got, []string{"a", "b", "c-wide", "d"}) || p.Fit != 7 {
		t.Fatalf("picks %v of %d", got, p.Fit)
	}
	if p.Picks[0].Reason != "cheapest that fits" || p.Picks[3].Reason != "20.0x the cheapest" {
		t.Errorf("reasons %q, %q", p.Picks[0].Reason, p.Picks[3].Reason)
	}
	old := line("old", "A", 0.001, "create")
	old.Outdated = "m/a"
	dear := line("dear", "E", 0.005, "create")
	dear.Payable = &no
	if got := ids(pick(append(slices.Clone(models), old, dear), false, 4)); !slices.Equal(got, []string{"a", "b", "c-wide", "d"}) {
		t.Errorf("with what is old or not payable: %v", got)
	}
	last := pick([]agentapi.ModelSummary{old, dear, models[0]}, false, 5)
	if got := ids(last); !slices.Equal(got, []string{"a", "dear", "old"}) || last.Picks[1].Reason != "cheaper still; not payable now" {
		t.Errorf("the rest: %v, %q", got, last.Picks[1].Reason)
	}
	if got := ids(pick(models, false, 1)); !slices.Equal(got, []string{"a"}) {
		t.Errorf("limit 1: %v", got)
	}

	// A tool is no answer to "a picture"; it is to what it does.
	tool := line("enlarger", "", 0.02, "upscale")
	all := append(slices.Clone(models), tool)
	if got := forNeed(all, []string{""}); len(got) != 7 {
		t.Errorf("no need named: %d", len(got))
	}
	if got := forNeed(all, []string{"ref", " Upscale"}); len(got) != 8 {
		t.Errorf("upscale named: %d", len(got))
	}
}
