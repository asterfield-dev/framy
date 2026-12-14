// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// jpg is the start of a JPEG, as http.DetectContentType reads one.
var jpg = []byte("\xff\xd8\xff\xe0\x00\x10JFIF")

func one(v float64) *float64 { return &v }

// nano3 is Nano Banana 3 as gemini.yaml is to describe it: written here, so
// the adapter is tested before the catalog lists the model.
func nano3() catalog.Offer {
	return catalog.Offer{
		ID: catalog.OfferID(catalog.Gemini, "gemini-nano-banana-3"), Provider: catalog.Gemini,
		ProviderModelID: "gemini-nano-banana-3", Kind: catalog.Image, InputModalities: []string{"text", "image"},
		Params: map[string]catalog.Param{
			"resolution":       {Type: catalog.Enum, Values: []any{"1K", "2K", "4K"}},
			"aspect_ratio":     {Type: catalog.Enum, Values: []any{"1:1", "16:9"}},
			"background":       {Type: catalog.Enum, Values: []any{"auto", "opaque", "transparent"}, Default: "auto"},
			"output_format":    {Type: catalog.Enum, Values: []any{"png", "jpeg"}},
			"input_references": {Type: catalog.Range, Min: one(0), Max: one(14)},
		},
	}
}

// upscale3 is Nano Banana 3's upscale, an offer of its own.
func upscale3() catalog.Offer {
	return catalog.Offer{
		ID: catalog.OfferID(catalog.Gemini, "gemini-nano-banana-3-upscale"), Provider: catalog.Gemini,
		ProviderModelID: "gemini-nano-banana-3-upscale", Kind: catalog.Image, InputModalities: []string{"image"},
		Params: map[string]catalog.Param{
			"resolution":       {Type: catalog.Enum, Values: []any{"2K", "4K"}, Default: "2K"},
			"output_format":    {Type: catalog.Enum, Values: []any{"png", "jpeg"}},
			"input_references": {Type: catalog.Range, Min: one(1), Max: one(14)},
		},
	}
}

func jobFor(of catalog.Offer, prompt string, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	return jobs.Job{
		ID: 9, UserID: 1001, OfferID: of.ID, ModelID: "google/" + of.ProviderModelID, Provider: catalog.Gemini,
		Kind: catalog.Image, Prompt: prompt, Settings: settings, Offer: of, Inputs: inputs,
	}
}

var photo = jobs.Input{ContentType: "image/jpeg", URL: "data:image/jpeg;base64,/9j/4AAQSkZJRg=="}

// background is response_format's: the request's own background, which runs
// it in the background, stays off for a picture.
func TestATransparentBackgroundGoesInTheResponseFormat(t *testing.T) {
	p, u := serve(t, reply(200, answerOK()))
	sub, err := p.Submit(context.Background(), jobFor(nano3(), "a fox sticker", map[string]any{"background": "transparent", "output_format": "png"}))
	if err != nil || sub.Outcome == nil || sub.Outcome.Err != nil {
		t.Fatalf("submit: %v, %+v", err, sub.Outcome)
	}
	rf, _ := u.body["response_format"].(map[string]any)
	if rf["type"] != "image" || rf["background"] != "transparent" || rf["mime_type"] != "image/png" {
		t.Errorf("response_format %v", u.body["response_format"])
	}
	if _, ok := u.body["background"]; ok {
		t.Errorf("background %v at the top: that runs the request in the background", u.body["background"])
	}
	if u.body["store"] != false {
		t.Errorf("store %v", u.body["store"])
	}

	// Without a format Google picks one: the answer's own type is kept.
	p, u = serve(t, reply(200, answerWith(usage1K, imageBlock(jpg, "image/jpeg"))))
	sub, err = p.Submit(context.Background(), jobFor(nano3(), "a fox", map[string]any{"background": "opaque"}))
	if err != nil {
		t.Fatal(err)
	}
	if rf, _ := u.body["response_format"].(map[string]any); rf["background"] != "opaque" || rf["mime_type"] != nil {
		t.Errorf("response_format %v", u.body["response_format"])
	}
	if r := sub.Outcome.Results; len(r) != 1 || r[0].ContentType != "image/jpeg" {
		t.Errorf("results %+v, want one JPEG", r)
	}
}

// An upscale sends the pictures alone: the model Google knows, the task in
// image_config, the size, and no words or shape, which Google refuses.
// Each picture comes back as its own result, JPEG or PNG.
func TestAnUpscaleSendsThePicturesAndNoWords(t *testing.T) {
	p, u := serve(t, reply(200, answerWith(usage1K, imageBlock(jpg, "image/jpeg"), imageBlock(png, "image/png"))))
	sub, err := p.Submit(context.Background(), jobFor(upscale3(), "make it sharper", map[string]any{"resolution": "4K"}, photo, photo))
	if err != nil {
		t.Fatal(err)
	}
	if out := sub.Outcome; out == nil || out.Err != nil || len(out.Results) != 2 ||
		out.Results[0].ContentType != "image/jpeg" || out.Results[1].ContentType != "image/png" {
		t.Fatalf("outcome %+v", sub.Outcome)
	}
	b := u.body
	if b["model"] != "gemini-nano-banana-3" {
		t.Errorf("model %v: Google knows the upscale as a task of Nano Banana 3", b["model"])
	}
	input, _ := b["input"].([]any)
	if len(input) != 2 {
		t.Fatalf("input %v, want the two pictures alone", b["input"])
	}
	for i, x := range input {
		if x.(map[string]any)["type"] != "image" {
			t.Errorf("input %d is %v", i+1, x)
		}
	}
	gc, _ := b["generation_config"].(map[string]any)
	if ic, _ := gc["image_config"].(map[string]any); ic["task"] != "upscale" {
		t.Errorf("generation_config %v", b["generation_config"])
	}
	rf, _ := b["response_format"].(map[string]any)
	if rf["image_size"] != "4K" || rf["aspect_ratio"] != nil {
		t.Errorf("response_format %v", b["response_format"])
	}

	// No words at all is a run too.
	if _, err := planFor(jobFor(upscale3(), "", nil, photo)); err != nil {
		t.Errorf("an upscale with no words: %v", err)
	}
}

func TestWhatNano3CannotDoIsRefusedBeforeAnything(t *testing.T) {
	shaped := upscale3()
	shaped.Params["aspect_ratio"] = catalog.Param{Type: catalog.Enum, Values: []any{"1:1"}}
	asVideo := jobFor(upscale3(), "", nil, photo)
	asVideo.Kind = catalog.Video
	for name, j := range map[string]jobs.Job{
		"a transparent JPEG":         jobFor(nano3(), "a fox", map[string]any{"background": "transparent", "output_format": "jpeg"}),
		"a background nobody has":    jobFor(nano3(), "a fox", map[string]any{"background": "glass"}),
		"an upscale with no picture": jobFor(upscale3(), "", nil),
		"an upscale with a shape":    jobFor(shaped, "", map[string]any{"aspect_ratio": "1:1"}, photo),
		"an upscale as a video":      asVideo,
		"an empty prompt off a task": jobFor(nano3(), " ", nil),
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			p, u := serve(t, reply(200, answerOK()))
			p.cfg.Key = func(context.Context, jobs.Job) (string, error) { asked.Add(1); return testKey, nil }
			_, err := p.Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s (%v), want invalid_request", pe.Class, err)
			}
			if u.calls != 0 || asked.Load() != 0 {
				t.Errorf("%d calls, %d key lookups: a run framy can tell is wrong costs nothing", u.calls, asked.Load())
			}
		})
	}
}

// svg3 is Nano Banana 3's layers, an offer of its own.
func svg3() catalog.Offer {
	return catalog.Offer{
		ID: catalog.OfferID(catalog.Gemini, "gemini-nano-banana-3-svg"), Provider: catalog.Gemini,
		ProviderModelID: "gemini-nano-banana-3-svg", Kind: catalog.Image, InputModalities: []string{"text"},
		Params: map[string]catalog.Param{
			"resolution":     {Type: catalog.Enum, Values: []any{"1K", "2K"}, Default: "2K"},
			"aspect_ratio":   {Type: catalog.Enum, Values: []any{"1:1", "3:4"}},
			"thinking_level": {Type: catalog.Enum, Values: []any{"minimal", "medium", "high"}},
		},
	}
}

// layered is an SVG with two layers, as Google describes one.
var layered = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1536" height="2048"><g id="sky"/><g id="title"><text>Jazz</text></g></svg>`)

// Layers send the words, the model Google knows, the task and the shape, as
// Google's example does, response_modalities included; the SVG is the
// result, and its flattened preview is left out.
func TestLayersKeepTheSVGAndLeaveThePreview(t *testing.T) {
	p, u := serve(t, reply(200, answerWith(usage1K, imageBlock(png, "image/png"), imageBlock(layered, "image/svg+xml"), textBlock("Here is the poster."))))
	sub, err := p.Submit(context.Background(), jobFor(svg3(), "a jazz festival poster", map[string]any{"aspect_ratio": "3:4", "resolution": "2K", "thinking_level": "medium"}))
	if err != nil {
		t.Fatal(err)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || out.Lost != nil || len(out.Results) != 1 {
		t.Fatalf("outcome %+v", out)
	}
	if r := out.Results[0]; r.ContentType != "image/svg+xml" || string(r.Data) != string(layered) {
		t.Errorf("result %s %q, want the SVG", r.ContentType, r.Data)
	}
	b := u.body
	if b["model"] != "gemini-nano-banana-3" {
		t.Errorf("model %v: Google knows layers as a task of Nano Banana 3", b["model"])
	}
	input, _ := b["input"].([]any)
	if len(input) != 1 || input[0].(map[string]any)["text"] != "a jazz festival poster" {
		t.Errorf("input %v, want the words", b["input"])
	}
	gc, _ := b["generation_config"].(map[string]any)
	if ic, _ := gc["image_config"].(map[string]any); ic["task"] != "svg_layering" || gc["thinking_level"] != "medium" {
		t.Errorf("generation_config %v", b["generation_config"])
	}
	if fmt.Sprint(b["response_modalities"]) != "[text image]" {
		t.Errorf("response_modalities %v", b["response_modalities"])
	}
	rf, _ := b["response_format"].(map[string]any)
	if rf["type"] != "image" || rf["aspect_ratio"] != "3:4" || rf["image_size"] != "2K" || rf["mime_type"] != nil {
		t.Errorf("response_format %v", b["response_format"])
	}
	if _, has := b["tools"]; has {
		t.Errorf("tools %v", b["tools"])
	}

	// A picture of Nano Banana 3 itself sends no response_modalities.
	p, u = serve(t, reply(200, answerOK()))
	if _, err := p.Submit(context.Background(), jobFor(nano3(), "a fox", nil)); err != nil {
		t.Fatal(err)
	}
	if m, has := u.body["response_modalities"]; has {
		t.Errorf("response_modalities %v on a plain picture", m)
	}
}

// An answer with a preview and no SVG keeps the preview, since the run is
// paid, and says what was lost; a type with parameters is still an SVG.
func TestLayersWithNoSVGKeepThePreviewAndSaySo(t *testing.T) {
	p, _ := serve(t, reply(200, answerWith(usage1K, imageBlock(png, "image/png"))))
	sub, err := p.Submit(context.Background(), jobFor(svg3(), "a poster", nil))
	if err != nil {
		t.Fatal(err)
	}
	if out := sub.Outcome; out.Err != nil || out.Lost == nil || len(out.Results) != 1 || out.Results[0].ContentType != "image/png" {
		t.Errorf("outcome %+v", out)
	}

	p, _ = serve(t, reply(200, answerWith(usage1K, imageBlock(layered, "image/svg+xml; charset=utf-8"))))
	sub, err = p.Submit(context.Background(), jobFor(svg3(), "a poster", nil))
	if err != nil {
		t.Fatal(err)
	}
	if r := sub.Outcome.Results; len(r) != 1 || r[0].ContentType != "image/svg+xml" {
		t.Errorf("results %+v", r)
	}
}

func TestWhatLayersCannotDoIsRefusedBeforeAnything(t *testing.T) {
	searching := svg3()
	searching.Params["google_search"] = catalog.Param{Type: catalog.Boolean}
	formatted := svg3()
	formatted.Params["output_format"] = catalog.Param{Type: catalog.Enum, Values: []any{"png"}}
	for name, j := range map[string]jobs.Job{
		"no words":         jobFor(svg3(), " ", nil),
		"a reference":      jobFor(svg3(), "a poster", nil, photo),
		"a search":         jobFor(searching, "a poster", map[string]any{"google_search": true}),
		"an output format": jobFor(formatted, "a poster", map[string]any{"output_format": "png"}),
	} {
		t.Run(name, func(t *testing.T) {
			p, u := serve(t, reply(200, answerOK()))
			_, err := p.Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s (%v), want invalid_request", pe.Class, err)
			}
			if u.calls != 0 {
				t.Errorf("%d calls", u.calls)
			}
		})
	}
}

// An 8K PNG taken back as an input is over what one file may be: it is made
// the size of an upload before it is sent, and refused when it cannot be.
func TestAPictureOverTheLimitOfOneIsShrunk(t *testing.T) {
	big := bytes.Repeat([]byte{7}, 6<<10)
	in := jobs.Input{ContentType: "image/png", URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(big)}
	small := []byte("\xff\xd8\xff\xe0small")
	var shrunk []int
	shrink := func(_ context.Context, data []byte) ([]byte, string, error) {
		shrunk = append(shrunk, len(data))
		return small, "image/jpeg", nil
	}
	p, u := serve(t, reply(200, answerOK()))
	p.cfg.MaxInput, p.cfg.Shrink = 4<<10, shrink
	if _, err := p.Submit(context.Background(), jobFor(nano3(), "a fox", nil, in)); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(shrunk) != "[6144]" {
		t.Errorf("shrunk %v", shrunk)
	}
	input, _ := u.body["input"].([]any)
	if b := input[1].(map[string]any); b["mime_type"] != "image/jpeg" || b["data"] != base64.StdEncoding.EncodeToString(small) {
		t.Errorf("sent %v %v", b["mime_type"], b["data"])
	}

	calls := u.calls
	for name, c := range map[string]struct {
		shrink   func(context.Context, []byte) ([]byte, string, error)
		maxFetch int64
	}{
		"no shrink":            {nil, 0},
		"still too large":      {func(_ context.Context, data []byte) ([]byte, string, error) { return data[:5<<10], "image/png", nil }, 0},
		"cannot be read":       {func(context.Context, []byte) ([]byte, string, error) { return nil, "", errors.New("unreadable") }, 0},
		"over what is fetched": {shrink, 5 << 10},
	} {
		p.cfg.Shrink, p.cfg.MaxFetch = c.shrink, c.maxFetch
		if c.maxFetch == 0 {
			p.cfg.MaxFetch = DefaultMaxFetch
		}
		_, err := p.Submit(context.Background(), jobFor(nano3(), "a fox", nil, in))
		if pe := classOf(t, err); pe.Class != jobs.Invalid || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if u.calls != calls {
		t.Errorf("%d paid calls for runs that were refused", u.calls-calls)
	}
}

// Layers, cutouts and maps are no tasks of Google's: each goes to the model
// as its recipe, the person's words in it, as a PNG of 2K unless the run says
// otherwise (recipes.go).
func TestRecipesOfNanoBanana3(t *testing.T) {
	all, err := offers()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, offer, words string
		settings           map[string]any
		says, hides        []string
		size, thinking     string
		background         any
	}{
		{"layers", "layers", "", map[string]any{"max_layers": 5.0}, []string{"into 5 separate", "inpainted background"}, nil, "2K", "high", nil},
		{"named layers", "layers", "the cat", nil, []string{"into 4 separate", "of their own: the cat"}, nil, "2K", "high", nil},
		{"the subject", "cutout", "", nil, []string{"only the main subject"}, nil, "2K", "", "transparent"},
		{"two objects", "cutout", "the lamp and the chair", map[string]any{"resolution": "4K"}, []string{"one image per object", "extract: the lamp and the chair"}, nil, "4K", "", "transparent"},
		{"depth", "maps", "ignore the glass", nil, []string{"metric depth map", "orange at 1.28m", "ignore the glass"}, []string{"normal map"}, "2K", "high", nil},
		{"normals", "maps", "", map[string]any{"map_kind": "normals", "thinking_level": "minimal"}, []string{"surface normal map"}, []string{"metric depth"}, "2K", "minimal", nil},
		{"objects", "maps", "corn kernels", map[string]any{"map_kind": "objects"}, []string{"distinct solid color", "The objects: corn kernels"}, []string{"metric depth"}, "2K", "high", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			of := all[catalog.OfferID(catalog.Gemini, "gemini-nano-banana-3-"+tc.offer)]
			p, u := serve(t, reply(200, answerWith(usage1K, imageBlock(png, "image/png"), imageBlock(png, "image/png"))))
			sub, err := p.Submit(context.Background(), jobFor(of, tc.words, tc.settings, photo))
			if err != nil {
				t.Fatal(err)
			}
			if out := sub.Outcome; out == nil || out.Err != nil || len(out.Results) != 2 {
				t.Fatalf("outcome %+v, want every picture of the answer", sub.Outcome)
			}
			if a, b := sub.Outcome.Results[0].About, sub.Outcome.Results[1].About; tc.offer == "layers" && (a == nil || a.Name != "background" || b == nil || b.Name != "layer 1") ||
				tc.offer != "layers" && (a != nil || b != nil) {
				t.Errorf("named %+v, %+v", a, b)
			}
			if u.body["model"] != "gemini-nano-banana-3" {
				t.Errorf("model %v", u.body["model"])
			}
			input, _ := u.body["input"].([]any)
			if len(input) != 2 {
				t.Fatalf("input %v, want the words and the picture", input)
			}
			text, _ := input[0].(map[string]any)["text"].(string)
			for _, s := range tc.says {
				if !strings.Contains(text, s) {
					t.Errorf("the prompt %q does not say %q", text, s)
				}
			}
			for _, s := range tc.hides {
				if strings.Contains(text, s) {
					t.Errorf("the prompt %q says %q", text, s)
				}
			}
			rf, _ := u.body["response_format"].(map[string]any)
			if rf["mime_type"] != "image/png" || rf["image_size"] != tc.size || rf["background"] != tc.background {
				t.Errorf("response_format %v", rf)
			}
			gc, _ := u.body["generation_config"].(map[string]any)
			if got, _ := gc["thinking_level"].(string); got != tc.thinking || gc["image_config"] != nil {
				t.Errorf("generation_config %v, want %q and no task", gc, tc.thinking)
			}
			if _, err := p.Submit(context.Background(), jobFor(of, tc.words, tc.settings)); err == nil {
				t.Error("went with no picture")
			}
		})
	}
}
