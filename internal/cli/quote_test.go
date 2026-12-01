// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func pngFile(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "frame.png")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (h *harness) lastQuote(t *testing.T) agentapi.QuoteRequest {
	t.Helper()
	if len(h.f.cat.quotes) == 0 {
		t.Fatal("no quote was asked")
	}
	return h.f.cat.quotes[len(h.f.cat.quotes)-1]
}

func TestQuote(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	frame := pngFile(t, 6, 4)
	var q agentapi.Quote
	h.run("quote", "a fox trots", "--model", "wan-3.0", "--duration", "10", "--sound=false", "--seed", "7",
		"--avoid", "rain", "--start", frame, "--end", "@812", "--continue", "800-2").data(t, &q)
	req := h.lastQuote(t)
	if req.Kind != "video" || req.Model != "wan-3.0" || req.Prompt != "a fox trots" || req.Pay != "auto" || len(req.Compare) != 0 {
		t.Errorf("request %+v", req)
	}
	// Numbers arrive as JSON numbers, the boolean as a boolean.
	want := map[string]any{"duration": float64(10), "sound": false, "seed": float64(7), "avoid": "rain"}
	if len(req.Fields) != len(want) {
		t.Errorf("fields %v", req.Fields)
	}
	for k, v := range want {
		if req.Fields[k] != v {
			t.Errorf("%s = %#v, want %#v", k, req.Fields[k], v)
		}
	}
	if len(req.Inputs) != 2 || req.Inputs[0].Role != "start" || req.Inputs[0].Meta == nil ||
		req.Inputs[0].Meta.ContentType != "image/png" || req.Inputs[0].Meta.Width != 6 || req.Inputs[0].Meta.Height != 4 ||
		req.Inputs[1].Role != "end" || req.Inputs[1].File != 812 || req.Inputs[1].Meta != nil {
		t.Errorf("inputs %+v", req.Inputs)
	}
	if req.Continue == nil || req.Continue.Run != 800 || req.Continue.Result != 2 {
		t.Errorf("continue %+v", req.Continue)
	}
	if q.Plan.Model != "alibaba/wan-3.0" || q.Plan.CardVersion != "wan-1" || q.Plan.Payer.Source != "openrouter" {
		t.Errorf("plan %+v", q.Plan)
	}
	// Nothing was uploaded: the fake has no upload route, and the quote
	// was the only POST.
	for _, a := range h.f.cat.cardAsks {
		if a != "wan-3.0" {
			t.Errorf("asked the card of %s", a)
		}
	}

	// The kind is the model's own unless --kind says; --kind asks no card.
	asks := len(h.f.cat.cardAsks)
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare", "--kind", "image", "--aspect", "16:9").data(t, &q)
	if h.lastQuote(t).Kind != "image" || len(h.f.cat.cardAsks) != asks {
		t.Errorf("kind %q, cards asked %v", h.lastQuote(t).Kind, h.f.cat.cardAsks[asks:])
	}

	// Fields left alone are not sent.
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare").data(t, &q)
	if req := h.lastQuote(t); req.Fields != nil {
		t.Errorf("fields sent unasked: %v", req.Fields)
	}
	if h.f.cat.fieldsAsks != 2 {
		t.Errorf("GET fields asked %d times; once per quote with fields", h.f.cat.fieldsAsks)
	}

	// The payer comes from framy config unless --pay names one.
	h.run("config", "set", "pay", "openai")
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare").data(t, &q)
	if h.lastQuote(t).Pay != "openai" {
		t.Errorf("pay %q", h.lastQuote(t).Pay)
	}
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare", "--pay", "Free").data(t, &q)
	if h.lastQuote(t).Pay != "free" {
		t.Errorf("pay %q", h.lastQuote(t).Pay)
	}
}

func TestQuoteCompare(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	var q agentapi.Quote
	h.run("quote", "a fox", "--models", "gpt-image-2.6-flare, gemini-nano-banana-2.1,gpt-image-2.6-flare,nope", "--kind", "image").data(t, &q)
	req := h.lastQuote(t)
	if req.Model != "gpt-image-2.6-flare" || strings.Join(req.Compare, ",") != "gemini-nano-banana-2.1,nope" {
		t.Errorf("request %+v", req)
	}
	if len(q.Compare) != 2 || q.Compare[0].Model != "google/gemini-nano-banana-2.1" || q.Compare[1].Refusal == nil {
		t.Errorf("compare %+v", q.Compare)
	}
	h.run("quote", "a fox", "--model", "wan-3.0", "--models", "seedance-2.5,wan-3.0").data(t, &q)
	if req := h.lastQuote(t); req.Model != "wan-3.0" || strings.Join(req.Compare, ",") != "seedance-2.5" {
		t.Errorf("request %+v", req)
	}

	h.term = true
	r := h.run("quote", "a fox", "--models", "gpt-image-2.6-flare,gemini-nano-banana-2.1,nope", "--kind", "image", "--aspect", "16:9")
	for _, want := range []string{
		"openai/gpt-image-2.6-flare, image: about $0.044 for 1 result in 1 job",
		"payer: openrouter, key ...x7Qk\n  why: the cheapest of your keys with every field this run asks for",
		"fields\n  aspect      16:9  set by you\n  res         1K    default\n",
		"  background  auto  default",
		"left alone: compression",
		"card version flare-1",
		"compared\n  openai/gpt-image-2.6-flare     about $0.044  openrouter, key ...x7Qk",
		"  google/gemini-nano-banana-2.1  about $0.034  openrouter, key ...x7Qk",
		"  nope                           refused       no model nope (unknown_model)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestQuoteRefusals(t *testing.T) {
	h := newHarness(t)
	// A quote needs a person; the card and the fields do not.
	h.run("quote", "a fox", "--model", "wan-3.0", "--seed", "1").failed(t, agentapi.ExitPerson, "sign_in")
	if len(h.f.cat.cardAsks) != 0 || h.f.cat.fieldsAsks != 0 {
		t.Errorf("asked the card %v and the fields %d times before the sign-in", h.f.cat.cardAsks, h.f.cat.fieldsAsks)
	}

	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.run("quote", "a fox").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("quote", "a fox", "--model", "nope").failed(t, agentapi.ExitUsage, agentapi.ErrUnknownModel)

	// A field the model lacks is the server's refusal, with the card as the
	// next step.
	e := h.run("quote", "a fox", "--model", "wan-3.0", "--upscale", "2").failed(t, agentapi.ExitRefused, agentapi.ErrUnsupportedField)
	if e["hint"] != "framy model wan-3.0" || e["field"] != "upscale" {
		t.Errorf("error %v", e)
	}
}

func TestRunFlagsGrammar(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	// Whether wan-3.0 takes a field is the server's to say; here only the
	// grammar is checked.
	h.f.cat.lenient = true
	frame := pngFile(t, 2, 2)
	q := func(args ...string) result {
		return h.run(append([]string{"quote", "a fox", "--model", "wan-3.0", "--kind", "video"}, args...)...)
	}
	ok := func(args ...string) agentapi.QuoteRequest {
		t.Helper()
		var out agentapi.Quote
		q(args...).data(t, &out)
		return h.lastQuote(t)
	}

	// Conversions by the field's type in GET fields.
	for _, tc := range []struct {
		args  []string
		field string
		want  any
	}{
		{[]string{"--duration", "auto"}, "duration", "auto"},
		{[]string{"--duration", " 8 "}, "duration", float64(8)},
		{[]string{"--duration", "7.5"}, "duration", 7.5},
		{[]string{"--effort", "HIGH"}, "effort", "high"},
		{[]string{"--input-detail", "max"}, "input_detail", "max"},
		{[]string{"--aspect", "16:9"}, "aspect", "16:9"},
		{[]string{"--res", "720p"}, "res", "720p"},
		{[]string{"--count", "4"}, "count", float64(4)},
		{[]string{"--seed", "0"}, "seed", float64(0)},
		{[]string{"--upscale", "1.5"}, "upscale", 1.5},
		{[]string{"--sound"}, "sound", true},
		{[]string{"--sound=false"}, "sound", false},
		{[]string{"--sound=No"}, "sound", false},
		{[]string{"--fast"}, "fast", true},
		{[]string{"--avoid", "  rain "}, "avoid", "  rain "},
	} {
		req := ok(tc.args...)
		if len(req.Fields) != 1 || req.Fields[tc.field] != tc.want {
			t.Errorf("%v: fields %#v, want %s=%#v", tc.args, req.Fields, tc.field, tc.want)
		}
	}

	// Several --ref in the order given, between the other roles.
	req := ok("--ref", frame, "--start", "@5", "--ref", "@6", "--ref", frame)
	var roles []string
	for _, in := range req.Inputs {
		roles = append(roles, in.Role)
	}
	if strings.Join(roles, " ") != "ref start ref ref" || req.Inputs[1].File != 5 || req.Inputs[2].File != 6 || req.Inputs[3].Meta == nil {
		t.Errorf("inputs %+v", req.Inputs)
	}

	// What the grammar refuses before anything is sent.
	before := len(h.f.cat.quotes)
	for _, tc := range []struct {
		args  []string
		field string
		says  string
	}{
		{[]string{"--seed", "x"}, "seed", "takes a whole number"},
		{[]string{"--seed", "-1"}, "seed", "from 0 to 2147483647"},
		{[]string{"--seed", "1.5"}, "seed", "whole number"},
		{[]string{"--count", "two"}, "count", "whole number"},
		{[]string{"--upscale", "big"}, "upscale", "takes a number"},
		{[]string{"--upscale", "Inf"}, "upscale", "takes a number"},
		{[]string{"--effort", "ultra"}, "effort", "minimal, low, medium, high, xhigh, max, auto"},
		{[]string{"--sound=maybe"}, "sound", "true or false"},
		{[]string{"--avoid", " "}, "avoid", "takes text"},
		{[]string{"--aspect", ""}, "aspect", "takes a value"},
		{[]string{"--sound", "false"}, "sound", "--sound=false"},
		{[]string{"--fast", "true"}, "fast", "--fast=true"},
		{[]string{"--aspect", "1:1", "--aspect", "16:9"}, "", "given twice"},
		{[]string{"--start", frame, "--start", "@2"}, "", "given twice"},
		{[]string{"--model", "x"}, "", "given twice"},
		{[]string{"--ref", "@"}, "", "not a file id"},
		{[]string{"--ref", "@abc"}, "", "not a file id"},
		{[]string{"--ref", "@0"}, "", "not a file id"},
		{[]string{"--ref", filepath.Join(t.TempDir(), "none.png")}, "", "no such file"},
		{[]string{"--ref", t.TempDir()}, "", "not a file"},
		{[]string{"--continue", "x"}, "continue", "such as 812-2"},
		{[]string{"--continue", "812-0"}, "continue", "such as 812-2"},
		{[]string{"--continue", "-2"}, "continue", "such as 812-2"},
		{[]string{"--pay", "paypal"}, "pay", "auto, free, openrouter, openai or gemini"},
		{[]string{"more", "words"}, "", "the prompt is one argument"},
	} {
		e := q(tc.args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		msg, _ := e["message"].(string)
		if !strings.Contains(msg, tc.says) {
			t.Errorf("%v: message %q lacks %q", tc.args, msg, tc.says)
		}
		if tc.field != "" && e["field"] != tc.field {
			t.Errorf("%v: field %v", tc.args, e["field"])
		}
	}
	if len(h.f.cat.quotes) != before {
		t.Errorf("%d refused quotes reached the server", len(h.f.cat.quotes)-before)
	}

	e := q("--seed", "-1").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["min"] != float64(0) || e["max"] != float64(agentapi.MaxSeed) {
		t.Errorf("range %v", e)
	}
	e = q("--effort", "ultra").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if allowed, _ := e["allowed"].([]any); len(allowed) != 7 || e["hint"] != "framy fields" {
		t.Errorf("allowed %v", e)
	}
	e = q("--pay", "paypal").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if allowed, _ := e["allowed"].([]any); len(allowed) != 5 {
		t.Errorf("allowed %v", e)
	}

	// A field the server's vocabulary lacks cannot be sent.
	h.f.cat.fields.Fields = h.f.cat.fields.Fields[:3]
	e = q("--seed", "3").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy fields" || !strings.Contains(e["message"].(string), "the server has no field seed") {
		t.Errorf("error %v", e)
	}

	// After --, a word that looks like a flag is the prompt.
	var out agentapi.Quote
	h.run("quote", "--model", "wan-3.0", "--kind", "video", "--", "--sound false").data(t, &out)
	if h.lastQuote(t).Prompt != "--sound false" {
		t.Errorf("prompt %q", h.lastQuote(t).Prompt)
	}
}

func TestStrayBoolValue(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"quote", "p", "--sound", "false"}, true},
		{[]string{"quote", "p", "-image-search", "TRUE"}, true},
		{[]string{"quote", "p", "--sound=false"}, false},
		{[]string{"quote", "p", "--sound", "a fox"}, false},
		{[]string{"quote", "--", "--sound", "false"}, false},
		{[]string{"quote", "p", "--avoid", "false"}, false},
		{[]string{"quote", "p", "--sound"}, false},
	} {
		if _, _, ok := strayBoolValue(tc.args); ok != tc.ok {
			t.Errorf("%q: %v", tc.args, ok)
		}
	}
}
