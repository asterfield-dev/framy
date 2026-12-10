// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"flag"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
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
	// Without --kind the kind is left out: the server takes the model's.
	if req.Kind != "" || req.Model != "wan-3.0" || req.Prompt != "a fox trots" || req.Pay != "auto" || len(req.Compare) != 0 {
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
	if q.Plan.Model != "alibaba/wan-3.0" || q.Plan.Kind != "video" || q.Plan.CardVersion != "wan-1" || q.Plan.Payer.Source != "openrouter" {
		t.Errorf("plan %+v", q.Plan)
	}
	// A quote asks no card, and uploads nothing: the fake has no upload
	// route, and the quote was the only POST.
	if len(h.f.cat.cardAsks) != 0 {
		t.Errorf("asked the cards of %v", h.f.cat.cardAsks)
	}
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare", "--kind", "image", "--aspect", "16:9").data(t, &q)
	if h.lastQuote(t).Kind != "image" {
		t.Errorf("kind %q", h.lastQuote(t).Kind)
	}

	// A real fragmented MP4 goes with its length; a WebM's is unknown,
	// left out rather than 0, and the text says so.
	h.run("quote", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/frag.mp4", "--ref", "filemeta/testdata/clip.webm").data(t, &q)
	ins := h.lastQuote(t).Inputs
	if len(ins) != 2 || ins[0].Meta.ContentType != "video/mp4" || ins[0].Meta.Seconds != 2.128 || ins[0].Meta.Width != 64 ||
		ins[1].Meta.ContentType != "video/webm" || ins[1].Meta.Seconds != 0 {
		t.Errorf("inputs %+v %+v", ins[0].Meta, ins[1].Meta)
	}
	h.term = true
	r := h.run("quote", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/frag.mp4", "--ref", "filemeta/testdata/clip.webm")
	if !strings.Contains(r.stdout, "--ref  a local file, video/mp4, 11.5 KB, 64x48, 2.128 s, 9.398 fps") ||
		!strings.Contains(r.stdout, "--ref  a local file, video/webm, 3.4 KB, length unknown") {
		t.Errorf("inputs in text:\n%s", r.stdout)
	}
	h.term = false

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
	h.run("quote", "a fox", "--model", "gpt-image-2.6-flare", "--pay", "OpenRouter").data(t, &q)
	if h.lastQuote(t).Pay != "openrouter" {
		t.Errorf("pay %q", h.lastQuote(t).Pay)
	}
	// --pay free named the free allowance framy had until 10 December
	// 2026: it is free_gone, and nothing is quoted.
	n := len(h.f.cat.quotes)
	e := h.run("quote", "a fox", "--model", "gpt-image-2.6-flare", "--pay", "free").failed(t, agentapi.ExitMoney, agentapi.ErrFreeGone)
	if e["field"] != "pay" || e["hint"] != "framy status" || len(h.f.cat.quotes) != n {
		t.Errorf("error %v", e)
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
	// The same model by its id and its short id is priced once: the plan
	// names its full id.
	var once agentapi.Quote
	h.run("quote", "a fox", "--model", "wan-3.0", "--models", "alibaba/wan-3.0,seedance-2.5,bytedance/seedance-2.5").data(t, &once)
	if len(once.Compare) != 1 || once.Compare[0].Model != "bytedance/seedance-2.5" {
		t.Errorf("compare %+v", once.Compare)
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
	h.run("quote", "a fox", "--model", "wan-3.0", "--seed", "1").failed(t, agentapi.ExitPerson, agentapi.ErrSignIn)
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
		{[]string{"--field", "aspect=16:9"}, "aspect", "16:9"},
		{[]string{"--field", "input-detail=max"}, "input_detail", "max"},
		{[]string{"--field", "duration=8"}, "duration", float64(8)},
		{[]string{"--field", "avoid=a=b"}, "avoid", "a=b"},
		{[]string{"--field", "sound=false"}, "sound", false},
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
		{[]string{"--aspect", "1:1", "--aspect", "16:9"}, "aspect", "given twice"},
		{[]string{"--aspect", "16:9", "--field", "aspect=1:1"}, "aspect", "the field aspect is given twice, as --aspect and as --field aspect=1:1"},
		{[]string{"--field", "input_detail=low", "--input-detail", "max"}, "input_detail", "given twice"},
		{[]string{"--field", "aspect"}, "", "takes name=value"},
		{[]string{"--field", "=1"}, "", "takes name=value"},
		{[]string{"--field", "bogus=1"}, "bogus", "the server has no field bogus"},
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
		{[]string{"--pay", "paypal"}, "pay", "auto, openrouter, openai, gemini, xai, alibaba, elevenlabs or fal"},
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
	if allowed, _ := e["allowed"].([]any); len(allowed) != 8 {
		t.Errorf("allowed %v", e)
	}

	// A field the server's vocabulary lacks cannot be sent.
	h.f.cat.fields.Fields = h.f.cat.fields.Fields[:3]
	e = q("--seed", "3").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy fields" || !strings.Contains(e["message"].(string), "the server has no field seed") {
		t.Errorf("error %v", e)
	}

	// After --, a word that looks like a flag is the prompt: -h asks no
	// help there.
	var out agentapi.Quote
	for _, p := range []string{"--sound false", "-x", "-h", "-1 degrees below"} {
		h.run("quote", "--model", "wan-3.0", "--", p).data(t, &out)
		if h.lastQuote(t).Prompt != p {
			t.Errorf("prompt %q, want %q", h.lastQuote(t).Prompt, p)
		}
	}
	// Without --, such a prompt is an unknown flag, and the error says
	// what to do; for one with a space the hint is the command that works.
	e = h.run("quote", "-1 degrees below", "--model", "wan-3.0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if !strings.Contains(e["message"].(string), "put -- before a prompt that starts with -") || e["hint"] != "framy quote --model wan-3.0 -- '-1 degrees below'" {
		t.Errorf("error %v", e)
	}
	// PowerShell is given '--', which reaches the command as -- in every
	// version.
	h.goos = "windows"
	e = h.run("quote", "-1 degrees below", "--model", "wan-3.0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy quote --model wan-3.0 '--' '-1 degrees below'" {
		t.Errorf("windows hint %v", e["hint"])
	}
	h.goos = "linux"
	e = h.run("quote", "-x", "--model", "wan-3.0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if !strings.Contains(e["message"].(string), "put -- before a prompt") || e["hint"] != "framy quote --help" {
		t.Errorf("error %v", e)
	}
	// A command without a prompt says nothing of it.
	e = h.run("models", "-x").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if strings.Contains(e["message"].(string), "prompt") {
		t.Errorf("error %v", e)
	}

	// --prompt-file reads a file, or stdin with -, without the line
	// breaks at its end.
	pf := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(pf, []byte("-a fox says \"hi\"\nand leaves\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.run("quote", "--model", "wan-3.0", "--prompt-file", pf).data(t, &out)
	if h.lastQuote(t).Prompt != "-a fox says \"hi\"\nand leaves" {
		t.Errorf("prompt %q", h.lastQuote(t).Prompt)
	}
	h.stdin = "a fox from stdin\n"
	h.run("quote", "--model", "wan-3.0", "--prompt-file", "-").data(t, &out)
	if h.lastQuote(t).Prompt != "a fox from stdin" {
		t.Errorf("prompt %q", h.lastQuote(t).Prompt)
	}
	before = len(h.f.cat.quotes)
	for _, tc := range []struct {
		args []string
		says string
	}{
		{[]string{"quote", "a fox", "--model", "wan-3.0", "--prompt-file", pf}, "given twice"},
		{[]string{"quote", "--model", "wan-3.0", "--prompt-file", filepath.Join(t.TempDir(), "none")}, "no such file"},
		{[]string{"quote", "--model", "wan-3.0", "--prompt-file", t.TempDir()}, "is a folder"},
		{[]string{"quote", "-", "--model", "wan-3.0"}, "--prompt-file -"},
	} {
		e := h.run(tc.args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if !strings.Contains(e["message"].(string), tc.says) {
			t.Errorf("%v: %v", tc.args, e)
		}
	}
	h.stdin = "  \n"
	h.run("quote", "--model", "wan-3.0", "--prompt-file", "-").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.stdin = strings.Repeat("я", maxPromptBytes/2+1)
	h.run("quote", "--model", "wan-3.0", "--prompt-file", "-").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.stdin = ""
	if len(h.f.cat.quotes) != before {
		t.Errorf("%d refused prompts reached the server", len(h.f.cat.quotes)-before)
	}

	// A local file named with @ is ./@name.
	dir := t.TempDir()
	at := filepath.Join(dir, "@x")
	if err := os.WriteFile(at, mustRead(t, frame), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	t.Chdir(dir)
	h.run("quote", "a fox", "--model", "wan-3.0", "--ref", "./@x").data(t, &out)
	if in := h.lastQuote(t).Inputs; len(in) != 1 || in[0].Meta == nil || in[0].Meta.ContentType != "image/png" {
		t.Errorf("./@x: %+v", in)
	}
	h.run("quote", "a fox", "--model", "wan-3.0", "--ref", "@x").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	t.Chdir(wd)

	// A file the server would refuse for its type is refused here, with
	// the server's code, before anything is sent.
	notes := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notes, []byte("a red fox\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before = len(h.f.cat.quotes)
	e = h.run("quote", "a fox", "--model", "wan-3.0", "--ref", notes).failed(t, agentapi.ExitUsage, agentapi.ErrBadRequest)
	if !strings.Contains(e["message"].(string), "is text/plain, which framy does not take") || e["field"] != "ref" || len(h.f.cat.quotes) != before {
		t.Errorf("error %v", e)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStrayBoolValue(t *testing.T) {
	fs := flag.NewFlagSet("quote", flag.ContinueOnError)
	addRunFlags(fs)
	fs.Bool("json", false, "")
	for _, tc := range []struct {
		args  []string
		name  string
		value string
	}{
		{[]string{"p", "--sound", "false"}, "sound", "false"},
		{[]string{"p", "-image-search", "TRUE"}, "image-search", "true"},
		{[]string{"p", "--fast", "no"}, "fast", "false"},
		{[]string{"p", "--json", "0"}, "json", "false"},
		{[]string{"p", "--sound=false"}, "", ""},
		{[]string{"p", "--sound", "a fox"}, "", ""},
		{[]string{"--", "--sound", "false"}, "", ""},
		{[]string{"p", "--avoid", "false"}, "", ""},
		{[]string{"p", "--sound"}, "", ""},
		{[]string{"p", "--nothing", "false"}, "", ""},
	} {
		name, value, ok := strayBoolValue(fs, tc.args)
		if ok != (tc.name != "") || name != tc.name || value != tc.value {
			t.Errorf("%q: %s %s %v", tc.args, name, value, ok)
		}
	}
}

func TestReplayArgs(t *testing.T) {
	p := "a fox"
	for _, tc := range []struct{ in, want []string }{
		{[]string{"quote", "--model", "m", "--prompt-file", "-"}, []string{"quote", "--model", "m", "--", p}},
		{[]string{"quote", "--prompt-file=-", "--model", "m"}, []string{"quote", "--model", "m", "--", p}},
		{[]string{"quote", "-prompt-file", "-", "--json"}, []string{"quote", "--json", "--", p}},
		{[]string{"quote", "-prompt-file=-", "--model", "m", "--"}, []string{"quote", "--model", "m", "--", p}},
	} {
		if got := replayArgs(tc.in, &p); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.in, got, tc.want)
		}
	}
	in := []string{"quote", "--prompt-file", "prompt.txt"}
	if got := replayArgs(in, nil); !slices.Equal(got, in) {
		t.Errorf("a prompt file: %q", got)
	}
}

// TestAHintGivesAStdinPromptInline: the same command again after exit 6
// or 8 cannot read stdin again, so it carries the prompt read there after
// --, quoted for its shell; it runs with the same prompt. A prompt file
// stays a prompt file.
func TestAHintGivesAStdinPromptInline(t *testing.T) {
	withProbe(t)
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	prompt := "it's -1 degrees\nsays \"fox\""
	h.stdin = prompt + "\n"

	h.f.cat.quoteDown = true
	e := h.run("quote", "--model", "wan-3.0", "--prompt-file", "-").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	want := "framy quote --model wan-3.0 -- 'it'\\''s -1 degrees\nsays \"fox\"'"
	if e["hint"] != want {
		t.Errorf("hint %q, want %q", e["hint"], want)
	}
	h.goos = "windows"
	e = h.run("quote", "--prompt-file=-", "--model", "wan-3.0").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	if want := "framy quote --model wan-3.0 '--' 'it''s -1 degrees\nsays \"fox\"'"; e["hint"] != want {
		t.Errorf("windows hint %q, want %q", e["hint"], want)
	}
	h.goos = "linux"

	// A prompt file is read again by the hint.
	pf := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(pf, []byte(prompt), 0o600); err != nil {
		t.Fatal(err)
	}
	e = h.run("quote", "--model", "wan-3.0", "--prompt-file", pf).failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	if e["hint"] != "framy quote --model wan-3.0 --prompt-file "+pf {
		t.Errorf("a prompt file's hint %q", e["hint"])
	}

	// The hint, run with no stdin, sends the same prompt.
	h.f.cat.quoteDown = false
	h.stdin = ""
	var q agentapi.Quote
	h.run(replayArgs([]string{"quote", "--model", "wan-3.0", "--prompt-file", "-"}, &prompt)...).data(t, &q)
	if got := h.lastQuote(t).Prompt; got != prompt {
		t.Errorf("the hint sent %q", got)
	}

	// Exit 8 of a run: the gate's hint is the same command, prompt inline.
	h.stdin = "a fox\n"
	e = h.run("run-probe", "--model", "wan-3.0", "--prompt-file", "-").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if e["hint"] != "framy run-probe --model wan-3.0 -- 'a fox'" {
		t.Errorf("the gate's hint %q", e["hint"])
	}
	h.stdin = ""
	var out map[string]string
	h.run("run-probe", "--model", "wan-3.0", "--", "a fox").data(t, &out)
	if out["prompt"] != "a fox" {
		t.Errorf("ran %v", out)
	}
}
