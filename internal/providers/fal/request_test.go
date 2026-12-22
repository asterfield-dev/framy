// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

func TestTheTableHasEveryOfferAndEndpoint(t *testing.T) {
	endpoints := map[string]string{}
	for id, s := range specs {
		if len(s.Modes) == 0 {
			t.Errorf("%s has no endpoint", id)
		}
		for m, ms := range s.Modes {
			if !validEndpoint(ms.Endpoint) {
				t.Errorf("%s (%s): %q is not an endpoint id", id, m, ms.Endpoint)
			}
			if ms.UnitPrice <= 0 {
				t.Errorf("%s (%s) has no price per unit", id, m)
			}
			// Seedance 2.6 and 2.6 Flash edit and extend at their
			// reference-to-video, as the task in the body says.
			shared := ms.Endpoint == "bytedance/seedance-2.6/reference-to-video" || ms.Endpoint == "bytedance/seedance-2.6/flash/reference-to-video"
			if other, ok := endpoints[ms.Endpoint]; ok && !shared && !strings.HasPrefix(other, id+" ") {
				t.Errorf("%s is the endpoint of %s and of %s (%s)", ms.Endpoint, other, id, m)
			}
			endpoints[ms.Endpoint] = id + " " + string(m)
			if u, ok := s.unitPrice(ms.Endpoint); !ok || u != ms.UnitPrice {
				t.Errorf("%s: the price of %s reads %v", id, ms.Endpoint, u)
			}
		}
		for ep, p := range s.ExtraPrices {
			if !validEndpoint(ep) {
				t.Errorf("%s (extra): %q is not an endpoint id", id, ep)
			}
			if p <= 0 {
				t.Errorf("%s (extra): %s has no price per unit", id, ep)
			}
			endpoints[ep] = id + " extra"
			if u, ok := s.unitPrice(ep); !ok || u != p {
				t.Errorf("%s: the price of %s reads %v", id, ep, u)
			}
		}
	}
	// As of 22 December 2026: 113 offers on 189 endpoints.
	if len(specs) != 113 || len(endpoints) != 189 {
		t.Errorf("%d offers on %d endpoints, want 113 on 189", len(specs), len(endpoints))
	}
}

// absent is a field that must not be in the body.
type absentField struct{}

var absent absentField

// tcase is one run of an offer whose params take exactly its settings.
type tcase struct {
	name     string
	pmid     string
	kind     catalog.Kind
	prompt   *string
	settings map[string]any
	inputs   []jobs.Input
	endpoint string
	want     map[string]any
}

func str(s string) *string { return &s }

// permissive is an offer whose params take every setting of the run at
// the value it has: the translations are what is tested here, and the
// catalog's own values are tested by TestEveryRunOfACardIsSent.
func permissive(c tcase) jobs.Job {
	params := map[string]catalog.Param{}
	for name, v := range c.settings {
		switch v.(type) {
		case bool:
			params[name] = catalog.Param{Type: catalog.Boolean}
		case []any:
			params[name] = enum("first_frame", "last_frame")
		default:
			if name == "system_prompt" || name == "instructions" || name == "negative_prompt" {
				params[name] = catalog.Param{Type: catalog.Text}
				continue
			}
			params[name] = enum(v)
		}
	}
	j := job(c.pmid, c.kind, params, c.settings, c.inputs...)
	if c.prompt != nil {
		j.Prompt = *c.prompt
	}
	if c.kind == catalog.Speech && jobs.Clones(j.Inputs) {
		j.Consent = &jobs.Consent{Version: "1", By: 7}
	}
	return j
}

func norm(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func frames(f ...any) []any { return f }

var (
	picture3 = jobs.Input{ContentType: "image/webp", URL: "https://r2.example/in3.webp"}
	clip2    = jobs.Input{ContentType: "video/mp4", URL: "https://r2.example/in2.mp4"}
)

func TestEachOfferWritesItsFieldsAsFalNamesThem(t *testing.T) {
	for _, c := range []tcase{
		// Pictures.
		{name: "FLUX 3.1 high quality lowers its resolution", pmid: "blackforestlabs/flux-3.1", kind: catalog.Image,
			settings: map[string]any{"resolution": "2K", "quality": "high", "aspect_ratio": "16:9", "output_format": "png"},
			endpoint: "blackforestlabs/flux-3.1/text-to-image",
			want:     map[string]any{"resolution": "2k", "aspect_ratio": "16:9", "output_format": "png", "quality": absent}},
		{name: "FLUX 3.1 low quality routes to Fast and edits a list of pictures", pmid: "blackforestlabs/flux-3.1", kind: catalog.Image,
			settings: map[string]any{"quality": "low"},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "blackforestlabs/flux-3.1/fast/edit-image",
			want: map[string]any{"image_urls": []string{picture.URL, picture2.URL}, "quality": absent}},
		{name: "FLUX 3.1 Video low quality goes to Fast and writes 4K as 2160p", pmid: "blackforestlabs/flux-3.1/video", kind: catalog.Video,
			settings: map[string]any{"quality": "low", "resolution": "4K", "duration": float64(8)},
			endpoint: "blackforestlabs/flux-3.1/fast/text-to-video",
			want:     map[string]any{"resolution": "2160p", "duration": 8, "quality": absent}},
		{name: "FLUX 3.1 Video high quality stays on its own endpoints", pmid: "blackforestlabs/flux-3.1/video", kind: catalog.Video,
			settings: map[string]any{"quality": "high", "resolution": "2K"}, inputs: []jobs.Input{picture, clip, sound},
			endpoint: "blackforestlabs/flux-3.1/reference-to-video",
			want: map[string]any{"resolution": "1440p", "image_urls": []string{picture.URL}, "video_urls": []string{clip.URL},
				"audio_urls": []string{sound.URL}, "quality": absent}},
		{name: "FLUX 3.1 Video animates a start frame", pmid: "blackforestlabs/flux-3.1/video", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "blackforestlabs/flux-3.1/fast/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "frame_images": absent}},
		{name: "Magi 2 takes start and end frames", pmid: "sand-ai/magi-2", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame", "last_frame"), "generate_audio": false},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "sand-ai/magi-2/image-to-video",
			want: map[string]any{"image_url": picture.URL, "end_image_url": picture2.URL, "generate_audio": false}},
		{name: "Muse Image 2 writes 2.35:1 in whole numbers and edits a list", pmid: "meta/muse-image-2", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "2.35:1", "n": float64(3)}, inputs: []jobs.Input{picture, picture2},
			endpoint: "meta/muse-image-2/edit",
			want:     map[string]any{"aspect_ratio": "47:20", "num_images": 3, "image_urls": []string{picture.URL, picture2.URL}}},
		{name: "Muse Image 2 leaves an auto ratio to the model", pmid: "meta/muse-image-2", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "auto"}, endpoint: "meta/muse-image-2",
			want: map[string]any{"aspect_ratio": absent}},
		{name: "Muse Image goes to its text-to-image endpoint and takes 1:8", pmid: "meta/muse-image", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "1:8"}, endpoint: "meta/muse-image/text-to-image",
			want: map[string]any{"aspect_ratio": "1:8"}},
		{name: "Muse Video 2 from words alone is 16:9 when auto", pmid: "meta/muse-video-2", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "duration": float64(12)}, endpoint: "meta/muse-video-2/text-to-video",
			want: map[string]any{"aspect_ratio": "16:9", "duration": 12}},
		{name: "Muse Video 2 follows its start frame", pmid: "meta/muse-video-2", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame"), "aspect_ratio": "auto"}, inputs: []jobs.Input{picture},
			endpoint: "meta/muse-video-2/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "aspect_ratio": absent, "frame_images": absent}},
		{name: "Muse Video 2 takes pictures and sounds as references", pmid: "meta/muse-video-2", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "9:16"}, inputs: []jobs.Input{picture, sound},
			endpoint: "meta/muse-video-2/reference-to-video",
			want:     map[string]any{"reference_image_urls": []string{picture.URL}, "reference_audio_urls": []string{sound.URL}, "aspect_ratio": "9:16"}},
		{name: "Muse Video 2 Edit sends the clip as the first of video_urls", pmid: "meta/muse-video-2/video-to-video", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto"}, inputs: []jobs.Input{clip, picture},
			endpoint: "meta/muse-video-2/video-to-video",
			want:     map[string]any{"video_urls": []string{clip.URL}, "reference_image_urls": []string{picture.URL}, "aspect_ratio": absent}},
		{name: "Muse Video 2 Extend continues a clip", pmid: "meta/muse-video-2/continue-video", kind: catalog.Video,
			settings: map[string]any{"duration": float64(8)}, inputs: []jobs.Input{clip, sound},
			endpoint: "meta/muse-video-2/continue-video",
			want:     map[string]any{"video_url": clip.URL, "reference_audio_urls": []string{sound.URL}, "duration": 8}},
		{name: "VEED Reframe sends the clip alone", pmid: "veed/reframe", kind: catalog.Video,
			inputs: []jobs.Input{clip}, endpoint: "veed/reframe",
			want: map[string]any{"video_url": clip.URL, "prompt": absent}},
		{name: "FLUX 3 writes 768 as 768sq", pmid: "blackforestlabs/flux-3", kind: catalog.Image,
			settings: map[string]any{"resolution": "768"}, endpoint: "blackforestlabs/flux-3/text-to-image",
			want: map[string]any{"resolution": "768sq"}},
		{name: "FLUX 3 writes 1.5K as 1.5k", pmid: "blackforestlabs/flux-3", kind: catalog.Image,
			settings: map[string]any{"resolution": "1.5K"}, endpoint: "blackforestlabs/flux-3/text-to-image",
			want: map[string]any{"resolution": "1.5k"}},
		{name: "Krea 3 writes its size and calls fast medium", pmid: "krea/v3/text-to-image", kind: catalog.Image,
			settings: map[string]any{"resolution": "2K", "aspect_ratio": "3:2", "thinking_mode": "fast"},
			endpoint: "krea/v3/text-to-image",
			want:     map[string]any{"image_size": map[string]any{"width": 2496, "height": 1664}, "reasoning_level": "medium", "resolution": absent, "aspect_ratio": absent}},
		{name: "K3 Edit with no size set is one megapixel", pmid: "krea/v3/edit", kind: catalog.Image,
			settings: map[string]any{"thinking_mode": "high"}, inputs: []jobs.Input{picture3}, endpoint: "krea/v3/edit",
			want: map[string]any{"image_size": map[string]any{"width": 1024, "height": 1024}, "reasoning_level": "high", "image_urls": []string{picture3.URL}}},
		{name: "a Qwen voice of one language names it", pmid: "alibaba/qwen-audio-3.1-tts/flash", kind: catalog.Speech,
			settings: map[string]any{"voice": "qwen-audio-3.1-tts-flash-brisa_es_mx", "instructions": "slowly"},
			endpoint: "alibaba/qwen-audio-3.1-tts/flash",
			want:     map[string]any{"language": "Spanish", "instruction": "slowly", "voice": "qwen-audio-3.1-tts-flash-brisa_es_mx"}},
		{name: "a Qwen voice fal names no language for is Other", pmid: "alibaba/qwen-audio-3.1-tts/flash", kind: catalog.Speech,
			settings: map[string]any{"voice": "qwen-audio-3.1-tts-flash-zoria_uk"},
			endpoint: "alibaba/qwen-audio-3.1-tts/flash",
			want:     map[string]any{"language": "Other"}},
		{name: "a Qwen voice of Mandarin and English names none", pmid: "alibaba/qwen-audio-3.1-tts/plus", kind: catalog.Speech,
			settings: map[string]any{"voice": "longanhuan_v3.1"}, endpoint: "alibaba/qwen-audio-3.1-tts/plus",
			want: map[string]any{"language": absent, "voice": "longanhuan_v3.1"}},
		{name: "MAI-Voice takes a voice without the model's name", pmid: "microsoft/mai-voice-2.1/text-to-speech", kind: catalog.Speech,
			settings: map[string]any{"voice": "de-DE-Klaus:MAI-Voice-2.1", "response_format": "opus"},
			endpoint: "microsoft/mai-voice-2.1/text-to-speech",
			want:     map[string]any{"voice": "de-DE-Klaus", "output_format": "ogg_opus", "response_format": absent}},
		{name: "MAI-Voice Flash", pmid: "microsoft/mai-voice-2.1/flash/text-to-speech", kind: catalog.Speech,
			settings: map[string]any{"voice": "ru-RU-Masha:MAI-Voice-2.1-Flash"},
			endpoint: "microsoft/mai-voice-2.1/flash/text-to-speech",
			want:     map[string]any{"voice": "ru-RU-Masha"}},
		{name: "Seed Audio dubbing takes the clip, the words and the voices", pmid: "bytedance/seed-audio-1.5/video-dubbing", kind: catalog.Speech,
			settings: map[string]any{"response_format": "opus", "speed": 1.5, "pitch": float64(-2)},
			inputs:   []jobs.Input{clip2, {ContentType: "audio/wav", URL: "https://r2.example/voice.wav"}},
			endpoint: "bytedance/seed-audio-1.5/video-dubbing",
			want: map[string]any{"video_url": clip2.URL, "audio_urls": []string{"https://r2.example/voice.wav"},
				"output_format": "ogg_opus", "speed": 1.5, "pitch": -2, "response_format": absent}},
		{name: "Nano Banana renames search and count and leaves out a blank system prompt", pmid: "google/nano-banana-2.1", kind: catalog.Image,
			settings: map[string]any{"google_search": true, "n": float64(3), "system_prompt": " ", "resolution": "4K", "thinking_level": "high"},
			endpoint: "google/nano-banana-2.1",
			want:     map[string]any{"enable_web_search": true, "num_images": 3, "system_prompt": absent, "resolution": "4K", "thinking_level": "high"}},
		{name: "Nano Banana edits with a clip", pmid: "google/nano-banana-2.1", kind: catalog.Image,
			settings: map[string]any{"system_prompt": "be terse"}, inputs: []jobs.Input{picture, clip}, endpoint: "google/nano-banana-2.1/edit",
			want: map[string]any{"image_urls": []string{picture.URL}, "video_url": clip.URL, "system_prompt": "be terse"}},
		{name: "GPT Image writes its size as width and height", pmid: "openai/gpt-image-2.6/flare", kind: catalog.Image,
			settings: map[string]any{"size": "1536x1024", "complexity": "low", "n": float64(2), "quality": "xhigh", "background": "transparent", "output_format": "png"},
			endpoint: "openai/gpt-image-2.6/flare/text-to-image",
			want: map[string]any{"image_size": map[string]any{"width": 1536, "height": 1024}, "reasoning_effort": "low", "num_images": 2,
				"quality": "xhigh", "background": "transparent", "size": absent, "complexity": absent}},
		{name: "GPT Image leaves the background of a GIF out", pmid: "openai/gpt-image-2.6/sunburst", kind: catalog.Image,
			settings: map[string]any{"output_format": "gif", "background": "auto", "frame_count": float64(9), "frame_duration_ms": float64(200)},
			inputs:   []jobs.Input{picture}, endpoint: "openai/gpt-image-2.6/sunburst/edit",
			want: map[string]any{"output_format": "gif", "background": absent, "frame_count": 9, "frame_duration_ms": 200}},
		{name: "Seedream sizes auto by its resolution", pmid: "bytedance/seedream/v5.5", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "auto", "resolution": "1.5K", "n": float64(2)},
			endpoint: "bytedance/seedream/v5.5/text-to-image",
			want:     map[string]any{"image_size": "auto_1.5K", "aspect_ratio": absent, "resolution": absent, "watermark": false, "num_images": 2}},
		{name: "Seedream sizes an aspect ratio in pixels", pmid: "bytedance/seedream/v5.5", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "16:9", "resolution": "2K"}, inputs: []jobs.Input{picture},
			endpoint: "bytedance/seedream/v5.5/edit",
			want:     map[string]any{"image_size": map[string]any{"width": 2736, "height": 1536}, "image_urls": []string{picture.URL}}},
		{name: "Seedream's square 1K is 1024", pmid: "bytedance/seedream/v5.5", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "1:1", "resolution": "1K"}, endpoint: "bytedance/seedream/v5.5/text-to-image",
			want: map[string]any{"image_size": map[string]any{"width": 1024, "height": 1024}}},
		{name: "MAI sends square_hd for auto from words", pmid: "microsoft/mai-image-2.7/flash", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "auto", "resolution": "2K"}, endpoint: "microsoft/mai-image-2.7/flash/text-to-image",
			want: map[string]any{"image_size": "square_hd", "aspect_ratio": absent, "resolution": "2K"}},
		{name: "MAI leaves auto out of an edit", pmid: "microsoft/mai-image-2.7/flash", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "auto"}, inputs: []jobs.Input{picture}, endpoint: "microsoft/mai-image-2.7/flash/edit",
			want: map[string]any{"image_size": absent, "aspect_ratio": absent}},
		{name: "MAI writes a preset", pmid: "microsoft/mai-image-2.7/flash", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "16:9"}, endpoint: "microsoft/mai-image-2.7/flash/text-to-image",
			want: map[string]any{"image_size": "landscape_16_9"}},
		{name: "Grok Imagine Image lowers its resolution", pmid: "xai/grok-imagine-image/v2.0", kind: catalog.Image,
			settings: map[string]any{"resolution": "1.5K", "n": float64(4)}, endpoint: "xai/grok-imagine-image/v2.0/text-to-image",
			want: map[string]any{"resolution": "1.5k", "num_images": 4}},
		{name: "Recraft writes a preset", pmid: "recraft/v4.1/flash/v2", kind: catalog.Image,
			settings: map[string]any{"aspect_ratio": "9:16"}, endpoint: "recraft/v4.1/flash/v2/text-to-image",
			want: map[string]any{"image_size": "portrait_16_9"}},
		{name: "Ideogram calls minimal very_low and leaves edit precision out of a new picture", pmid: "ideogram/v4.6", kind: catalog.Image,
			settings: map[string]any{"quality": "minimal", "edit_precision": "regular", "aspect_ratio": "auto", "n": float64(8), "seed": float64(4)},
			endpoint: "ideogram/v4.6",
			want:     map[string]any{"quality": "very_low", "edit_precision": absent, "image_size": "auto", "num_images": 8, "seed": 4}},
		{name: "Ideogram edits its first picture with the rest as references", pmid: "ideogram/v4.6", kind: catalog.Image,
			settings: map[string]any{"edit_precision": "regular", "aspect_ratio": "4:3", "background": "transparent"},
			inputs:   []jobs.Input{picture, picture2, picture3}, endpoint: "ideogram/v4.6/edit",
			want: map[string]any{"image_url": picture.URL, "reference_image_urls": []string{picture2.URL, picture3.URL}, "edit_precision": "regular",
				"image_size": "landscape_4_3", "background": "transparent"}},
		{name: "Ideogram's high precision keeps the source's size and background", pmid: "ideogram/v4.6", kind: catalog.Image,
			settings: map[string]any{"edit_precision": "high", "aspect_ratio": "4:3", "background": "transparent", "quality": "high"},
			inputs:   []jobs.Input{picture}, endpoint: "ideogram/v4.6/edit",
			want: map[string]any{"image_url": picture.URL, "reference_image_urls": absent, "edit_precision": "high", "image_size": absent, "background": absent, "quality": "high"}},
		{name: "Ideogram Vector vectorizes one picture with no words", pmid: "ideogram/vector", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"quality": "high", "aspect_ratio": "1:1", "seed": float64(3)}, inputs: []jobs.Input{picture},
			endpoint: "ideogram/vector/image-to-vector",
			want:     map[string]any{"image_url": picture.URL, "mode": "default", "prompt": absent, "quality": absent, "aspect_ratio": absent, "seed": absent}},
		{name: "Ideogram Vector draws from words and references", pmid: "ideogram/vector", kind: catalog.Image,
			settings: map[string]any{"quality": "low", "aspect_ratio": "16:10", "n": float64(2)}, inputs: []jobs.Input{picture},
			endpoint: "ideogram/vector/text-to-vector",
			want:     map[string]any{"image_urls": []string{picture.URL}, "prompt": "a fox in snow", "quality": "low", "aspect_ratio": "16:10", "num_images": 2, "mode": absent}},
		{name: "Kling Image makes single pictures", pmid: "kling/v4/image", kind: catalog.Image,
			settings: map[string]any{"resolution": "8K", "n": float64(9)}, inputs: []jobs.Input{picture}, endpoint: "kling/v4/image-to-image",
			want: map[string]any{"resolution": "8K", "num_images": 9, "result_type": "single", "image_urls": []string{picture.URL}}},
		{name: "FIBO writes its style by name", pmid: "bria/fibo-2", kind: catalog.Image,
			settings: map[string]any{"art_style": "kodak_film", "resolution": "2K", "seed": float64(1)}, endpoint: "bria/fibo-2/generate",
			want: map[string]any{"style": "Kodak Film", "resolution": "2K", "prompt": "a fox in snow", "art_style": absent}},
		{name: "FIBO edits by instruction without style or resolution", pmid: "bria/fibo-2", kind: catalog.Image,
			settings: map[string]any{"art_style": "hard_flash", "resolution": "2K", "aspect_ratio": "1:1"}, inputs: []jobs.Input{picture},
			endpoint: "bria/fibo-2/edit",
			want:     map[string]any{"instruction": "a fox in snow", "prompt": absent, "style": absent, "resolution": absent, "aspect_ratio": "1:1", "image_urls": []string{picture.URL}}},
		{name: "Nano Banana 3 searches pictures under fal's name", pmid: "google/nano-banana-3", kind: catalog.Image,
			settings: map[string]any{"resolution": "8K", "image_search": true, "google_search": true, "background": "transparent", "n": float64(2)},
			endpoint: "google/nano-banana-3",
			want: map[string]any{"resolution": "8K", "enable_image_search": true, "enable_web_search": true, "background": "transparent", "num_images": 2,
				"image_search": absent, "google_search": absent}},
		{name: "Nano Banana 3 reads a clip on its edit endpoint", pmid: "google/nano-banana-3", kind: catalog.Image,
			inputs: []jobs.Input{clip}, endpoint: "google/nano-banana-3/edit",
			want: map[string]any{"video_url": clip.URL, "prompt": "a fox in snow"}},
		{name: "Nano Banana 3 Upscale sends no words", pmid: "google/nano-banana-3/upsample", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"resolution": "4K"}, inputs: []jobs.Input{picture}, endpoint: "google/nano-banana-3/upsample",
			want: map[string]any{"image_urls": []string{picture.URL}, "resolution": "4K", "prompt": absent}},
		{name: "Nano Banana 3 SVG draws from words", pmid: "google/nano-banana-3/svg-layering", kind: catalog.Image,
			settings: map[string]any{"resolution": "2K", "aspect_ratio": "3:4"}, endpoint: "google/nano-banana-3/svg-layering",
			want: map[string]any{"prompt": "a fox in snow", "resolution": "2K", "aspect_ratio": "3:4"}},
		{name: "Seedream 5.0 Pro keeps its own shape at a resolution", pmid: "bytedance/seedream/v5/pro/us", kind: catalog.Image,
			settings: map[string]any{"resolution": "1.5K", "aspect_ratio": "auto", "n": float64(2)}, endpoint: "bytedance/seedream/v5/pro/us/text-to-image",
			want: map[string]any{"image_size": "auto_1.5K", "num_images": 2, "watermark": false, "resolution": absent, "aspect_ratio": absent}},
		{name: "Seedream 5.0 Pro never goes over the area priced", pmid: "bytedance/seedream/v5/pro/us", kind: catalog.Image,
			settings: map[string]any{"resolution": "2K", "aspect_ratio": "16:9"}, inputs: []jobs.Input{picture}, endpoint: "bytedance/seedream/v5/pro/us/edit",
			want: map[string]any{"image_size": map[string]any{"width": 2720, "height": 1536}, "image_urls": []string{picture.URL}}},
		{name: "H3 Image writes the size of the ratio at the resolution", pmid: "minimax/h3-image", kind: catalog.Image,
			settings: map[string]any{"resolution": "4K", "aspect_ratio": "3:1", "n": float64(3)}, endpoint: "minimax/h3-image/text-to-image",
			want: map[string]any{"image_size": map[string]any{"width": 7088, "height": 2352}, "num_images": 3, "resolution": absent, "aspect_ratio": absent}},
		{name: "H3 Image Highspeed edits at 1K", pmid: "minimax/h3-image/highspeed", kind: catalog.Image,
			settings: map[string]any{"resolution": "1K", "aspect_ratio": "1:1"}, inputs: []jobs.Input{picture}, endpoint: "minimax/h3-image/highspeed/edit",
			want: map[string]any{"image_size": map[string]any{"width": 1024, "height": 1024}, "image_urls": []string{picture.URL}}},
		{name: "Recraft Remove Background takes a picture without words", pmid: "recraft/remove-background", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"output_format": "png"}, inputs: []jobs.Input{picture}, endpoint: "recraft/remove-background",
			want: map[string]any{"image_url": picture.URL, "output_format": "png", "prompt": absent}},
		{name: "RMBG takes a picture without words", pmid: "bria/rmbg-3", kind: catalog.Image, prompt: str(""),
			inputs: []jobs.Input{picture}, endpoint: "bria/rmbg-3",
			want: map[string]any{"image_url": picture.URL, "prompt": absent}},
		{name: "Bria Upscale sends no words", pmid: "bria/upscale/image/exact", kind: catalog.Image,
			settings: map[string]any{"upscale_factor": float64(4), "input_sharpness": 0.5, "preserve_alpha": true},
			inputs:   []jobs.Input{picture}, endpoint: "bria/upscale/image/exact",
			want: map[string]any{"image_url": picture.URL, "prompt": absent, "upscale_factor": 4, "input_sharpness": 0.5, "preserve_alpha": true}},
		{name: "Kandinsky SR calls its detail creativity", pmid: "kandinsky/image-sr/v2", kind: catalog.Image,
			settings: map[string]any{"image_creativity": float64(8), "upscale_factor": float64(2)}, inputs: []jobs.Input{picture},
			endpoint: "kandinsky/image-sr/v2",
			want:     map[string]any{"creativity": 8, "upscale_factor": 2, "image_creativity": absent}},
		{name: "Recraft Vectorize stacks shapes", pmid: "recraft/vectorize/pro", kind: catalog.Image,
			settings: map[string]any{"shape_stacking": "cut_out"}, inputs: []jobs.Input{picture}, endpoint: "recraft/vectorize/pro",
			want: map[string]any{"shape_stacking": "cut_out", "image_url": picture.URL}},
		{name: "Topaz Image names its model and subject as fal does", pmid: "topaz/upscale/image/precision", kind: catalog.Image,
			settings: map[string]any{"enhance_model": "high_fidelity_v3", "subject_detection": "foreground", "face_enhancement": false},
			inputs:   []jobs.Input{picture}, endpoint: "topaz/upscale/image/precision",
			want: map[string]any{"model": "High Fidelity V3", "subject_detection": "Foreground", "face_enhancement": false, "enhance_model": absent}},
		{name: "Nano Banana 3 takes a picture apart into four layers", pmid: "google/nano-banana-3/layer-decomposition", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"resolution": "2K", "max_layers": float64(4)},
			inputs:   []jobs.Input{picture}, endpoint: "google/nano-banana-3/layer-decomposition",
			want: map[string]any{"image_url": picture.URL, "num_layers": 4, "prompt": absent, "max_layers": absent}},
		{name: "Nano Banana 3 cuts out what the words name", pmid: "google/nano-banana-3/segment", kind: catalog.Image, prompt: str("the red cup"),
			inputs: []jobs.Input{picture}, endpoint: "google/nano-banana-3/segment",
			want: map[string]any{"image_url": picture.URL, "prompt": "the red cup"}},
		{name: "Nano Banana 3 cuts out the main subject without words", pmid: "google/nano-banana-3/segment", kind: catalog.Image, prompt: str(""),
			inputs: []jobs.Input{picture}, endpoint: "google/nano-banana-3/segment",
			want: map[string]any{"prompt": "Extract the main subject of the image."}},
		{name: "Nano Banana 3 maps the depth, the words a hint", pmid: "google/nano-banana-3/dense-perception", kind: catalog.Image, prompt: str("the glass is opaque"),
			settings: map[string]any{"map_kind": "depth"}, inputs: []jobs.Input{picture}, endpoint: "google/nano-banana-3/dense-perception",
			want: map[string]any{"task": "metric_depth", "prompt": "the glass is opaque", "target": absent, "map_kind": absent}},
		{name: "Nano Banana 3 maps the objects the words name", pmid: "google/nano-banana-3/dense-perception", kind: catalog.Image, prompt: str("car"),
			settings: map[string]any{"map_kind": "objects"}, inputs: []jobs.Input{picture}, endpoint: "google/nano-banana-3/dense-perception",
			want: map[string]any{"task": "instance_segmentation", "target": "car", "prompt": absent}},
		{name: "Unlimited SVG takes a picture and no words", pmid: "baidu/unlimited-svg", kind: catalog.Image, prompt: str("ignored"),
			inputs: []jobs.Input{picture}, endpoint: "baidu/unlimited-svg",
			want: map[string]any{"image_url": picture.URL, "prompt": absent}},
		{name: "Kling 4.5 Preview from words", pmid: "kling/v4.5-preview", kind: catalog.Video,
			settings: map[string]any{"resolution": "480p", "aspect_ratio": "auto", "duration": float64(45)}, endpoint: "kling/v4.5-preview/text-to-video",
			want: map[string]any{"resolution": "480p", "aspect_ratio": "auto", "duration": 45}},
		{name: "Kling 4.5 Preview from a start and an end frame keeps their shape", pmid: "kling/v4.5-preview", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "16:9", "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "kling/v4.5-preview/image-to-video",
			want: map[string]any{"aspect_ratio": absent, "start_image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Recast Pro puts the photos' person in the clip without words", pmid: "fal-ai/recast-pro", kind: catalog.Video, prompt: str(""),
			settings: map[string]any{"keep_outfit": true, "resolution": "480p"}, inputs: []jobs.Input{clip, picture, picture2}, endpoint: "fal-ai/recast-pro",
			want: map[string]any{"video_url": clip.URL, "reference_image_urls": []string{picture.URL, picture2.URL}, "keep_original_outfit": true, "prompt": absent}},
		{name: "a clip dubbed into Russian", pmid: "bytedance/seed-audio-1.5/video-translation", kind: catalog.Video, prompt: str(""),
			settings: map[string]any{"language": "ru"}, inputs: []jobs.Input{clip}, endpoint: "bytedance/seed-audio-1.5/video-translation",
			want: map[string]any{"video_url": clip.URL, "target_language": "ru", "prompt": absent}},
		{name: "a layout rendered in the look of a picture", pmid: "lightricks/ltx-2.5/layout-to-render", kind: catalog.Video,
			inputs: []jobs.Input{clip, picture}, endpoint: "lightricks/ltx-2.5/layout-to-render",
			want: map[string]any{"video_url": clip.URL, "reference_image_url": picture.URL, "prompt": "a fox in snow"}},
		{name: "lips made to follow a sound as long as it", pmid: "descript/lipsync/v2.5", kind: catalog.Video, prompt: str(""),
			inputs: []jobs.Input{clip, sound}, endpoint: "descript/lipsync/v2.5",
			want: map[string]any{"video_url": clip.URL, "audio_url": sound.URL, "sync_mode": "bounce", "prompt": absent}},
		{name: "a rough composite of a clip", pmid: "lightricks/ltx-2.5/compositing", kind: catalog.Video, prompt: str(""),
			inputs: []jobs.Input{clip}, endpoint: "lightricks/ltx-2.5/compositing", want: map[string]any{"video_url": clip.URL, "prompt": absent}},
		{name: "a recording taken apart", pmid: "bytedance/seed-audio-1.5/stem-separation", kind: catalog.Speech, prompt: str(""),
			settings: map[string]any{"response_format": "opus"}, inputs: []jobs.Input{sound}, endpoint: "bytedance/seed-audio-1.5/stem-separation",
			want: map[string]any{"audio_url": sound.URL, "output_format": "ogg_opus", "prompt": absent}},
		{name: "Layerize sizes by resolution and counts its layers", pmid: "bytedance/seedream/v5.5/layerize", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"resolution": "1.5K", "max_layers": float64(30)},
			inputs:   []jobs.Input{picture}, endpoint: "bytedance/seedream/v5.5/layerize",
			want: map[string]any{"image_size": "auto_1.5K", "max_images": 30, "watermark": false, "image_url": picture.URL, "prompt": absent}},

		// Videos.
		{name: "Happy Wan calls auto adaptive and audio audio", pmid: "alibaba/happy-wan", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "generate_audio": false, "duration": float64(45), "resolution": "1080p"},
			endpoint: "alibaba/happy-wan/text-to-video",
			want:     map[string]any{"aspect_ratio": "adaptive", "audio": false, "duration": 45, "resolution": "1080p", "generate_audio": absent}},
		{name: "Happy Wan Prime makes a video from references of every kind", pmid: "alibaba/happy-wan-prime", kind: catalog.Video,
			inputs: []jobs.Input{picture, clip, sound}, endpoint: "alibaba/happy-wan/prime/reference-to-video",
			want: map[string]any{"reference_image_urls": []string{picture.URL}, "reference_video_urls": []string{clip.URL}, "reference_audio_urls": []string{sound.URL}}},
		{name: "Happy Wan Edit takes the clip and references beside it", pmid: "alibaba/happy-wan-edit", kind: catalog.Video,
			settings: map[string]any{"generate_audio": true}, inputs: []jobs.Input{clip, picture, sound}, endpoint: "alibaba/happy-wan/edit-video",
			want: map[string]any{"video_url": clip.URL, "reference_image_urls": []string{picture.URL}, "reference_audio_urls": []string{sound.URL}, "audio": true}},
		{name: "Happy Wan Extend Prime carries a clip on", pmid: "alibaba/happy-wan-extend-prime", kind: catalog.Video,
			settings: map[string]any{"duration": float64(2)}, inputs: []jobs.Input{clip}, endpoint: "alibaba/happy-wan/prime/extend-video",
			want: map[string]any{"video_url": clip.URL, "duration": 2}},
		{name: "Happy Wan Prime makes 4K in HDR", pmid: "alibaba/happy-wan-prime", kind: catalog.Video,
			settings: map[string]any{"resolution": "4K", "hdr": true}, endpoint: "alibaba/happy-wan/prime/text-to-video",
			want: map[string]any{"resolution": "4k", "hdr": true}},
		{name: "mischief 2 from words", pmid: "tbc/mischief/mischief-2", kind: catalog.Video,
			settings: map[string]any{"duration": float64(10), "resolution": "768p", "aspect_ratio": "9:16", "generate_audio": false},
			endpoint: "tbc/mischief/mischief-2/image-to-video",
			want:     map[string]any{"duration": 10, "resolution": absent, "aspect_ratio": "9:16", "audio": false, "image_url": absent}},
		{name: "mischief 2 between two frames", pmid: "tbc/mischief/mischief-2", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame", "last_frame")}, inputs: []jobs.Input{picture, picture2},
			endpoint: "tbc/mischief/mischief-2/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Wan 3.0 Prime thinks and sends start and end frames", pmid: "alibaba/wan-3.0-prime", kind: catalog.Video,
			settings: map[string]any{"enable_thinking": true, "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "alibaba/wan-3.0-prime/image-to-video",
			want: map[string]any{"enable_thinking": true, "start_image_url": picture.URL, "end_image_url": picture2.URL, "frame_images": absent}},
		{name: "Kling 4.0 leaves the aspect ratio out of frames and lowers 4K", pmid: "kling/v4", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "21:9", "resolution": "4K", "hdr": true, "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "kling/v4/image-to-video",
			want: map[string]any{"aspect_ratio": absent, "resolution": "4k", "hdr": true, "start_image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Kling 4.0 from words keeps its aspect ratio", pmid: "kling/v4", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "21:9", "duration": float64(30)}, endpoint: "kling/v4/text-to-video",
			want: map[string]any{"aspect_ratio": "21:9", "duration": 30}},
		{name: "Kling Flash from words leaves auto and kept audio out", pmid: "kling/v4/flash", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "keep_audio": true, "resolution": "720p"}, endpoint: "kling/v4/flash/text-to-video",
			want: map[string]any{"aspect_ratio": absent, "keep_audio": absent, "resolution": "720p"}},
		{name: "Kling Flash from references keeps audio and its aspect ratio", pmid: "kling/v4/flash", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "keep_audio": true}, inputs: []jobs.Input{picture, clip},
			endpoint: "kling/v4/flash/reference-to-video",
			want:     map[string]any{"aspect_ratio": "auto", "keep_audio": true, "image_urls": []string{picture.URL}, "video_urls": []string{clip.URL}}},
		{name: "Kling Flash from a frame", pmid: "kling/v4/flash", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "16:9", "keep_audio": false, "frame_images": frames("first_frame")},
			inputs:   []jobs.Input{picture}, endpoint: "kling/v4/flash/image-to-video",
			want: map[string]any{"aspect_ratio": absent, "keep_audio": absent, "start_image_url": picture.URL}},
		{name: "Kling O3 4K writes its length as text", pmid: "fal-ai/kling-video/o3/4k", kind: catalog.Video,
			settings: map[string]any{"duration": float64(5), "generate_audio": true}, endpoint: "fal-ai/kling-video/o3/4k/text-to-video",
			want: map[string]any{"duration": "5", "generate_audio": true}},
		{name: "Kling O3 4K frames go in image_url", pmid: "fal-ai/kling-video/o3/4k", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "1:1", "frame_images": frames("first_frame", "last_frame")}, inputs: []jobs.Input{picture, picture2},
			endpoint: "fal-ai/kling-video/o3/4k/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "end_image_url": picture2.URL, "aspect_ratio": absent}},
		{name: "Kling Video Edit takes the clip, references and HDR", pmid: "kling/v4/video-to-video/edit", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p", "hdr": true, "keep_audio": true, "duration": float64(10)},
			inputs:   []jobs.Input{clip, picture}, endpoint: "kling/v4/video-to-video/edit",
			want: map[string]any{"video_url": clip.URL, "image_urls": []string{picture.URL}, "hdr": true, "keep_audio": true, "duration": 10}},
		{name: "Kling Flash Video Edit", pmid: "kling/v4/flash/video-to-video", kind: catalog.Video,
			settings: map[string]any{"keep_audio": false}, inputs: []jobs.Input{clip}, endpoint: "kling/v4/flash/video-to-video",
			want: map[string]any{"video_url": clip.URL, "keep_audio": false}},
		{name: "LTX Pro from words sends 16:9 for auto and fps as a number", pmid: "lightricks/ltx-2.5/pro", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "fps": float64(50), "camera_motion": "jib_up", "duration": float64(10)},
			endpoint: "lightricks/ltx-2.5/text-to-video/pro",
			want:     map[string]any{"aspect_ratio": "16:9", "fps": 50, "camera_motion": "jib_up", "duration": 10}},
		{name: "LTX Pro from a frame keeps auto", pmid: "lightricks/ltx-2.5/pro", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "frame_images": frames("first_frame", "last_frame")}, inputs: []jobs.Input{picture, picture2},
			endpoint: "lightricks/ltx-2.5/image-to-video/pro",
			want:     map[string]any{"aspect_ratio": "auto", "image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "LTX Fast writes 4K as 2160p", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"resolution": "4K", "duration": float64(10)}, endpoint: "lightricks/ltx-2.5/text-to-video/fast",
			want: map[string]any{"resolution": "2160p", "duration": 10}},
		{name: "LTX Fast writes 2K as 1440p", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"resolution": "2K"}, endpoint: "lightricks/ltx-2.5/text-to-video/fast",
			want: map[string]any{"resolution": "1440p"}},
		{name: "LTX Fast makes 20 s at 1080p and 25 fps", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p", "fps": float64(25), "duration": float64(20)}, endpoint: "lightricks/ltx-2.5/text-to-video/fast",
			want: map[string]any{"resolution": "1080p", "fps": 25, "duration": 20}},
		{name: "LTX Shot Edit writes its stills as keyframes", pmid: "lightricks/ltx-2.5/shot-edit", kind: catalog.Video,
			settings: map[string]any{"effect_strength": 1.5}, inputs: []jobs.Input{clip, picture, picture2, picture3}, endpoint: "lightricks/ltx-2.5/shot-edit",
			want: map[string]any{"video_url": clip.URL, "effect_strength": 1.5, "keyframes": []map[string]any{
				{"time": 0, "image_url": picture.URL}, {"time": 0.5, "image_url": picture2.URL}, {"time": 1, "image_url": picture3.URL},
			}}},
		{name: "LTX Upscale lowers 8K and sends no words", pmid: "lightricks/ltx-2.5/upscale", kind: catalog.Video,
			settings: map[string]any{"resolution": "8K"}, inputs: []jobs.Input{clip}, endpoint: "lightricks/ltx-2.5/upscale",
			want: map[string]any{"resolution": "8k", "video_url": clip.URL, "prompt": absent}},
		{name: "LTX Reframe", pmid: "lightricks/ltx-2.5/reframe", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "4:5", "resolution": "720p"}, inputs: []jobs.Input{clip}, endpoint: "lightricks/ltx-2.5/reframe",
			want: map[string]any{"aspect_ratio": "4:5", "resolution": "720p", "prompt": absent}},
		{name: "FLUX 3 Max Video spreads keyframes over the clip", pmid: "blackforestlabs/flux-3-max/video", kind: catalog.Video,
			settings: map[string]any{"duration": float64(5), "reasoning_level": "low", "resolution": "2K"}, inputs: []jobs.Input{picture, picture2, picture3},
			endpoint: "blackforestlabs/flux-3-max/keyframes-to-video",
			want: map[string]any{"keyframes": []map[string]any{
				{"frame_index": 0, "image_url": picture.URL}, {"frame_index": 60, "image_url": picture2.URL}, {"frame_index": 119, "image_url": picture3.URL},
			}, "reasoning_level": "low", "resolution": "2K", "image_urls": absent}},
		{name: "FLUX 3 Max Video from frames", pmid: "blackforestlabs/flux-3-max/video", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame", "last_frame")}, inputs: []jobs.Input{picture, picture2},
			endpoint: "blackforestlabs/flux-3-max/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "end_image_url": picture2.URL, "keyframes": absent}},
		{name: "PixVerse names its switches", pmid: "pixverse/v6/max", kind: catalog.Video,
			settings: map[string]any{"generate_audio": true, "multi_clip": true, "art_style": "clay", "negative_prompt": "blur", "resolution": "360p"},
			endpoint: "pixverse/v6/max/text-to-video",
			want:     map[string]any{"generate_audio_switch": true, "generate_multi_clip_switch": true, "style": "clay", "negative_prompt": "blur", "resolution": "360p"}},
		{name: "PixVerse from a frame leaves its aspect ratio out", pmid: "pixverse/v6/max", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "16:9", "frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "pixverse/v6/max/image-to-video",
			want:     map[string]any{"aspect_ratio": absent, "image_url": picture.URL}},
		{name: "PixVerse V7 from words writes 2K small and leaves auto out", pmid: "pixverse/v7", kind: catalog.Video,
			settings: map[string]any{"generate_audio": true, "aspect_ratio": "auto", "resolution": "2K", "duration": float64(60)},
			endpoint: "pixverse/v7/text-to-video",
			want:     map[string]any{"generate_audio_switch": true, "resolution": "2k", "duration": 60, "aspect_ratio": absent}},
		{name: "PixVerse V7 from a frame", pmid: "pixverse/v7", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "9:16", "frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "pixverse/v7/image-to-video",
			want:     map[string]any{"image_url": picture.URL, "aspect_ratio": absent}},
		{name: "PixVerse V7 names its references in the order given", pmid: "pixverse/v7", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto"}, inputs: []jobs.Input{picture, clip, picture2, sound},
			endpoint: "pixverse/v7/reference-to-video",
			want: map[string]any{
				"aspect_ratio":     "auto",
				"image_references": []map[string]any{{"image_url": picture.URL, "ref_name": "Image1"}, {"image_url": picture2.URL, "ref_name": "Image2"}},
				"video_references": []map[string]any{{"video_url": clip.URL, "ref_name": "Video1"}},
				"audio_references": []map[string]any{{"audio_url": sound.URL, "ref_name": "Audio1"}},
			}},
		{name: "Vidu from words goes to its reference endpoint", pmid: "fal-ai/vidu/q4", kind: catalog.Video,
			settings: map[string]any{"generate_audio": true, "aspect_ratio": "4:3", "resolution": "2K"}, endpoint: "fal-ai/vidu/q4/reference-to-video",
			want: map[string]any{"audio": true, "aspect_ratio": "4:3", "resolution": "2K"}},
		{name: "Vidu from references and voices", pmid: "fal-ai/vidu/q4", kind: catalog.Video,
			inputs: []jobs.Input{picture, picture2, sound}, endpoint: "fal-ai/vidu/q4/reference-to-video",
			want: map[string]any{"reference_image_urls": []string{picture.URL, picture2.URL}, "reference_audio_urls": []string{sound.URL}}},
		{name: "Vidu from a frame leaves aspect and audio out", pmid: "fal-ai/vidu/q4", kind: catalog.Video,
			settings: map[string]any{"generate_audio": true, "aspect_ratio": "4:3", "frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "fal-ai/vidu/q4/image-to-video",
			want:     map[string]any{"audio": absent, "aspect_ratio": absent, "image_url": picture.URL}},
		{name: "Kandinsky 6 from words sends 16:9 for auto and counts its steps", pmid: "fal-ai/kandinsky6-pro", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "num_inference_steps": float64(8), "guidance_scale": float64(10)},
			endpoint: "fal-ai/kandinsky6-pro/text-to-video",
			want:     map[string]any{"aspect_ratio": "16:9", "num_inference_steps": 8, "guidance_scale": 10}},
		{name: "OmniHuman makes a portrait speak a sound, words or none", pmid: "bytedance/omnihuman/v2", kind: catalog.Video, prompt: str(""),
			inputs: []jobs.Input{picture, sound}, endpoint: "bytedance/omnihuman/v2",
			want: map[string]any{"image_url": picture.URL, "audio_url": sound.URL, "prompt": absent}},
		{name: "Hailuo from words sends 16:9 for auto, upper resolution and balanced expansion", pmid: "minimax/h3-max", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "resolution": "768p", "duration": float64(15)}, endpoint: "minimax/h3-max/text-to-video",
			want: map[string]any{"aspect_ratio": "16:9", "resolution": "768P", "prompt_expansion_mode": "balanced", "duration": 15}},
		{name: "Hailuo from references calls auto adaptive", pmid: "minimax/h3-max", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto"}, inputs: []jobs.Input{picture, clip, sound},
			endpoint: "minimax/h3-max/reference-to-video",
			want: map[string]any{"aspect_ratio": "adaptive", "prompt_expansion_mode": "balanced", "reference_image_urls": []string{picture.URL},
				"reference_video_urls": []string{clip.URL}, "reference_audio_urls": []string{sound.URL}}},
		{name: "Hailuo Turbo from frames leaves its aspect ratio out", pmid: "minimax/h3-max-turbo", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "9:16", "resolution": "1080p", "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "minimax/h3-max-turbo/image-to-video",
			want: map[string]any{"aspect_ratio": absent, "resolution": "1080P", "image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Hailuo Camera moves by preset", pmid: "minimax/h3-max/camera-controls", kind: catalog.Video, prompt: str(""),
			settings: map[string]any{"camera_motion": "s_curve_forward", "frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "minimax/h3-max/camera-controls",
			want:     map[string]any{"free_camera_preset": "s_curve_forward", "image_url": picture.URL, "prompt": absent, "prompt_expansion_mode": "balanced"}},
		{name: "Hailuo Relight lights a clip by a sphere", pmid: "minimax/h3-max/relight", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "resolution": "2K"}, inputs: []jobs.Input{clip, picture}, endpoint: "minimax/h3-max/relight",
			want: map[string]any{"video_url": clip.URL, "reference_image_url": picture.URL, "aspect_ratio": "adaptive", "resolution": "2K", "prompt": absent}},
		{name: "Hailuo Extend names its output", pmid: "minimax/h3-max/extend-video", kind: catalog.Video,
			settings: map[string]any{"extend_output": "continuation", "aspect_ratio": "auto"},
			inputs:   []jobs.Input{clip, sound}, endpoint: "minimax/h3-max/extend-video",
			want: map[string]any{"output": "continuation", "aspect_ratio": "auto", "video_url": clip.URL, "reference_audio_urls": []string{sound.URL}}},
		{name: "Kandinsky Video SR upscales by 2.25", pmid: "kandinsky/video-sr/v2", kind: catalog.Video,
			settings: map[string]any{"upscale_factor": 2.25}, inputs: []jobs.Input{clip}, endpoint: "kandinsky/video-sr/v2",
			want: map[string]any{"upscale_factor": 2.25, "video_url": clip.URL}},
		{name: "Topaz Video writes its codec as a flag", pmid: "topaz/upscale/video/precision", kind: catalog.Video,
			settings: map[string]any{"codec": "h264", "fps": float64(60), "enhance_model": "artemis_aliasing_moire"}, inputs: []jobs.Input{clip},
			endpoint: "topaz/upscale/video/precision",
			want:     map[string]any{"H264_output": true, "target_fps": 60, "model": "Artemis Aliasing & Moire", "codec": absent, "fps": absent}},
		{name: "Topaz Video's h265 is no H264 flag", pmid: "topaz/upscale/video/precision", kind: catalog.Video,
			settings: map[string]any{"codec": "h265"}, inputs: []jobs.Input{clip}, endpoint: "topaz/upscale/video/precision",
			want: map[string]any{"H264_output": false}},
		{name: "Topaz Bit Depth sends the clip alone", pmid: "topaz/bit-depth/video", kind: catalog.Video, prompt: str(""),
			inputs: []jobs.Input{clip}, endpoint: "topaz/bit-depth/video",
			want: map[string]any{"video_url": clip.URL, "prompt": absent, "output_format": absent}},
		{name: "Seedance from words writes length as text", pmid: "bytedance/seedance-2.5/us", kind: catalog.Video,
			settings: map[string]any{"duration": float64(8), "resolution": "4K", "codec": "h265", "bitrate_mode": "high",
				"output_format": "mov"},
			endpoint: "bytedance/seedance-2.5/us/text-to-video",
			want: map[string]any{"duration": "8", "resolution": "4k", "codec": "H265", "bitrate_mode": "high",
				"output_format": "mov", "task": absent}},
		{name: "Seedance from frames takes the frame's shape", pmid: "bytedance/seedance-2.5/flash", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "16:9", "codec": "auto", "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "bytedance/seedance-2.5/flash/image-to-video",
			want: map[string]any{"aspect_ratio": "auto", "codec": "auto", "image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Seedance 2.6 at 4K from words", pmid: "bytedance/seedance-2.6", kind: catalog.Video,
			settings: map[string]any{"resolution": "4K", "duration": float64(30), "aspect_ratio": "21:9"},
			endpoint: "bytedance/seedance-2.6/text-to-video",
			want:     map[string]any{"resolution": "4k", "duration": "30", "aspect_ratio": "21:9", "task": absent}},
		{name: "Seedance 2.6 takes a clip as a reference", pmid: "bytedance/seedance-2.6", kind: catalog.Video,
			settings: map[string]any{"duration": float64(6)}, inputs: []jobs.Input{clip, picture},
			endpoint: "bytedance/seedance-2.6/reference-to-video",
			want:     map[string]any{"task": "reference", "video_urls": []string{clip.URL}, "image_urls": []string{picture.URL}}},
		{name: "Seedance 2.6 Edit names its task", pmid: "bytedance/seedance-2.6/edit", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p", "codec": "h264"}, inputs: []jobs.Input{clip, picture, sound},
			endpoint: "bytedance/seedance-2.6/reference-to-video",
			want: map[string]any{"task": "editing", "video_urls": []string{clip.URL}, "image_urls": []string{picture.URL},
				"audio_urls": []string{sound.URL}, "codec": "H264", "duration": absent, "aspect_ratio": absent}},
		{name: "Seedance 2.6 Extend adds its length", pmid: "bytedance/seedance-2.6/extend", kind: catalog.Video,
			settings: map[string]any{"duration": float64(8)}, inputs: []jobs.Input{clip},
			endpoint: "bytedance/seedance-2.6/reference-to-video",
			want:     map[string]any{"task": "extension", "video_urls": []string{clip.URL}, "duration": "8", "aspect_ratio": absent}},
		{name: "Seedance 2.6 Flash from words", pmid: "bytedance/seedance-2.6/flash", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p", "duration": float64(4), "output_format": "mov"},
			endpoint: "bytedance/seedance-2.6/flash/text-to-video",
			want:     map[string]any{"resolution": "1080p", "duration": "4", "output_format": "mov", "task": absent}},
		{name: "Seedance 2.6 Flash Edit names its task", pmid: "bytedance/seedance-2.6/flash/edit", kind: catalog.Video,
			settings: map[string]any{"resolution": "720p"}, inputs: []jobs.Input{clip, picture},
			endpoint: "bytedance/seedance-2.6/flash/reference-to-video",
			want:     map[string]any{"task": "editing", "video_urls": []string{clip.URL}, "image_urls": []string{picture.URL}, "duration": absent}},
		{name: "Seedance 2.6 Flash Extend adds its length", pmid: "bytedance/seedance-2.6/flash/extend", kind: catalog.Video,
			settings: map[string]any{"duration": float64(5)}, inputs: []jobs.Input{clip},
			endpoint: "bytedance/seedance-2.6/flash/reference-to-video",
			want:     map[string]any{"task": "extension", "video_urls": []string{clip.URL}, "duration": "5"}},
		{name: "Seedance from references", pmid: "bytedance/seedance-2.5/flash", kind: catalog.Video,
			settings: map[string]any{"codec": "h264"}, inputs: []jobs.Input{picture},
			endpoint: "bytedance/seedance-2.5/flash/reference-to-video",
			want:     map[string]any{"task": "reference", "codec": "H264", "image_urls": []string{picture.URL}}},
		{name: "Veo writes its length in seconds and 16:9 for auto", pmid: "fal-ai/veo3.1", kind: catalog.Video,
			settings: map[string]any{"duration": float64(4), "aspect_ratio": "auto", "resolution": "4K", "auto_fix": false, "negative_prompt": "rain"},
			endpoint: "fal-ai/veo3.1",
			want:     map[string]any{"duration": "4s", "aspect_ratio": "16:9", "resolution": "4k", "auto_fix": false, "negative_prompt": "rain"}},
		{name: "Veo Fast from a frame keeps auto", pmid: "fal-ai/veo3.1/fast", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "auto", "duration": float64(6), "frame_images": frames("first_frame")}, inputs: []jobs.Input{picture},
			endpoint: "fal-ai/veo3.1/fast/image-to-video",
			want:     map[string]any{"aspect_ratio": "auto", "duration": "6s", "image_url": picture.URL}},
		{name: "Veo Lite", pmid: "fal-ai/veo3.1/lite", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p", "generate_audio": false}, endpoint: "fal-ai/veo3.1/lite",
			want: map[string]any{"resolution": "1080p", "generate_audio": false}},
		{name: "Grok Imagine Video from references", pmid: "xai/grok-imagine-video/v1.5", kind: catalog.Video,
			settings: map[string]any{"resolution": "720p", "aspect_ratio": "5:2"}, inputs: []jobs.Input{picture, picture2},
			endpoint: "xai/grok-imagine-video/v1.5/reference-to-video",
			want:     map[string]any{"reference_image_urls": []string{picture.URL, picture2.URL}, "resolution": "720p", "aspect_ratio": "5:2"}},
		{name: "Grok Imagine Video from frames leaves its aspect ratio out", pmid: "xai/grok-imagine-video/v1.5", kind: catalog.Video,
			settings: map[string]any{"aspect_ratio": "5:2", "resolution": "1080p", "frame_images": frames("first_frame", "last_frame")},
			inputs:   []jobs.Input{picture, picture2}, endpoint: "xai/grok-imagine-video/v1.5/image-to-video",
			want: map[string]any{"aspect_ratio": absent, "resolution": "1080p", "image_url": picture.URL, "end_image_url": picture2.URL}},
		{name: "Grok Imagine Video Lite", pmid: "xai/grok-imagine-video/v1.5/lite", kind: catalog.Video,
			settings: map[string]any{"duration": float64(15)}, endpoint: "xai/grok-imagine-video/v1.5/lite/text-to-video",
			want: map[string]any{"duration": 15}},
		{name: "Gemini Omni from references and clips", pmid: "google/gemini-omni-flash/v1.2", kind: catalog.Video,
			settings: map[string]any{"resolution": "4K"}, inputs: []jobs.Input{picture, clip, clip2},
			endpoint: "google/gemini-omni-flash/v1.2/reference-to-video",
			want:     map[string]any{"image_urls": []string{picture.URL}, "reference_video_urls": []string{clip.URL, clip2.URL}, "resolution": "4k"}},
		{name: "HeyGen Video lowers 2K", pmid: "heygen/heygen-video", kind: catalog.Video,
			settings: map[string]any{"resolution": "2K", "aspect_ratio": "21:9"},
			endpoint: "heygen/heygen-video/text-to-video",
			want:     map[string]any{"resolution": "2k", "aspect_ratio": "21:9"}},

		// Speech.
		{name: "Seed-TTS reads text and writes nb as no", pmid: "bytedance/seed-tts/v3", kind: catalog.Speech,
			settings: map[string]any{"voice": "stokie_en", "language": "nb", "response_format": "opus", "pitch": float64(-12), "volume": float64(2), "speed": 0.5, "instructions": "warm"},
			endpoint: "bytedance/seed-tts/v3",
			want: map[string]any{"text": "a fox in snow", "prompt": absent, "voice": "stokie_en", "language": "no", "output_format": "opus",
				"pitch": -12, "volume": 2, "speed": 0.5, "voice_instruction": "warm"}},
		{name: "Seed-TTS writes or as ory", pmid: "bytedance/seed-tts/v3", kind: catalog.Speech,
			settings: map[string]any{"language": "or"}, endpoint: "bytedance/seed-tts/v3",
			want: map[string]any{"language": "ory"}},
		{name: "Seed Audio writes opus as ogg_opus and takes a picture and sounds", pmid: "bytedance/seed-audio-1.5/text-to-audio", kind: catalog.Speech,
			settings: map[string]any{"response_format": "opus"}, inputs: []jobs.Input{picture, sound},
			endpoint: "bytedance/seed-audio-1.5/text-to-audio",
			want:     map[string]any{"output_format": "ogg_opus", "prompt": "a fox in snow", "image_url": picture.URL, "audio_urls": []string{sound.URL}}},
		{name: "Eleven v4 Turbo names its language code and format", pmid: "elevenlabs/tts/eleven-v4-turbo", kind: catalog.Speech,
			settings: map[string]any{"voice": "Rachel", "language": "de", "response_format": "mp3", "apply_text_normalization": "off", "stability": 0.2},
			endpoint: "elevenlabs/tts/eleven-v4-turbo",
			want:     map[string]any{"text": "a fox in snow", "voice": "Rachel", "language_code": "de", "output_format": "mp3_44100_128", "apply_text_normalization": "off", "stability": 0.2}},
		{name: "Eleven v4 Turbo's opus", pmid: "elevenlabs/tts/eleven-v4-turbo", kind: catalog.Speech,
			settings: map[string]any{"response_format": "opus"}, endpoint: "elevenlabs/tts/eleven-v4-turbo",
			want: map[string]any{"output_format": "opus_48000_128"}},
		{name: "Gemini TTS calls instructions style instructions", pmid: "google/gemini-3.8-flash-tts", kind: catalog.Speech,
			settings: map[string]any{"voice": "Kore", "instructions": "cheerful"}, endpoint: "google/gemini-3.8-flash-tts",
			want: map[string]any{"prompt": "a fox in snow", "voice": "Kore", "style_instructions": "cheerful"}},
		{name: "Gemini Lite TTS", pmid: "google/gemini-3.8-flash-lite-tts", kind: catalog.Speech,
			settings: map[string]any{"voice": "Puck"}, endpoint: "google/gemini-3.8-flash-lite-tts",
			want: map[string]any{"voice": "Puck"}},
		{name: "HeyGen Voice writes fil as tl", pmid: "heygen/heygen-voice", kind: catalog.Speech,
			settings: map[string]any{"voice": "Jonah", "language": "fil", "expressiveness_boost": 0.5}, endpoint: "heygen/heygen-voice",
			want: map[string]any{"text": "a fox in snow", "voice": "Jonah", "language": "tl", "expressiveness_boost": 0.5}},
		{name: "HeyGen Voice Turbo reads with a recording in place of its voice", pmid: "heygen/heygen-voice/turbo", kind: catalog.Speech,
			settings: map[string]any{"voice": "Jonah"}, inputs: []jobs.Input{sound}, endpoint: "heygen/heygen-voice/turbo",
			want: map[string]any{"reference_audio_url": sound.URL, "voice": absent}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := requestFor(permissive(c))
			if err != nil {
				t.Fatal(err)
			}
			if got.endpoint != c.endpoint {
				t.Errorf("endpoint %s, want %s", got.endpoint, c.endpoint)
			}
			for _, p := range schemaProblems(t, got) {
				t.Errorf("fal's schema: %s", p)
			}
			for _, k := range slices.Sorted(maps.Keys(c.want)) {
				w := c.want[k]
				v, has := got.body[k]
				switch {
				case w == absent && has:
					t.Errorf("%s = %v, want it left out", k, v)
				case w != absent && !has:
					t.Errorf("%s is missing", k)
				case w != absent && norm(v) != norm(w):
					t.Errorf("%s = %s, want %s", k, norm(v), norm(w))
				}
			}
			if t.Failed() {
				t.Logf("body %s", norm(got.body))
			}
		})
	}
}

func TestRunsFalWouldRefuseAreRefusedFirst(t *testing.T) {
	for _, c := range []tcase{
		{name: "LTX Fast over 10 s at 4K", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"resolution": "4K", "duration": float64(12)}},
		{name: "LTX Fast over 10 s at 2K", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"resolution": "2K", "duration": float64(20)}},
		{name: "LTX Fast over 10 s at 50 fps", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"fps": float64(50), "duration": float64(12)}},
		{name: "LTX Fast over 10 s at 48 fps", pmid: "lightricks/ltx-2.5/fast", kind: catalog.Video,
			settings: map[string]any{"fps": float64(48), "duration": float64(14)}},
		{name: "Grok Imagine Video from references at 1080p", pmid: "xai/grok-imagine-video/v1.5", kind: catalog.Video,
			settings: map[string]any{"resolution": "1080p"}, inputs: []jobs.Input{picture}},
		{name: "LTX Shot Edit without a still", pmid: "lightricks/ltx-2.5/shot-edit", kind: catalog.Video,
			inputs: []jobs.Input{clip}},
		{name: "an edit without its clip", pmid: "alibaba/happy-wan-edit", kind: catalog.Video,
			inputs: []jobs.Input{picture}},
		{name: "a picture beside the clip of an extension", pmid: "alibaba/happy-wan-extend", kind: catalog.Video,
			inputs: []jobs.Input{clip, picture}},
		{name: "a frame beside references", pmid: "alibaba/happy-wan", kind: catalog.Video,
			settings: map[string]any{"frame_images": frames("first_frame")}, inputs: []jobs.Input{picture, picture2}},
		{name: "OmniHuman without a sound", pmid: "bytedance/omnihuman/v2", kind: catalog.Video,
			inputs: []jobs.Input{picture}},
		{name: "a vector of one picture asked for four", pmid: "ideogram/vector", kind: catalog.Image, prompt: str(""),
			settings: map[string]any{"n": float64(4)}, inputs: []jobs.Input{picture}},
		{name: "Ideogram Vector from two pictures and no words", pmid: "ideogram/vector", kind: catalog.Image, prompt: str(""),
			inputs: []jobs.Input{picture, picture2}},
		{name: "Recraft Flash from a picture", pmid: "recraft/v4.1/flash/v2", kind: catalog.Image,
			inputs: []jobs.Input{picture}},
		{name: "an upscaler with no picture", pmid: "topaz/upscale/image/precision", kind: catalog.Image},
		{name: "a fraction of a pitch", pmid: "bytedance/seed-tts/v3", kind: catalog.Speech,
			settings: map[string]any{"pitch": 1.5}},
		{name: "Seed-TTS with a recording", pmid: "bytedance/seed-tts/v3", kind: catalog.Speech,
			inputs: []jobs.Input{sound}},
		{name: "two portraits to OmniHuman", pmid: "bytedance/omnihuman/v2", kind: catalog.Video,
			inputs: []jobs.Input{picture, picture2, sound}},
		{name: "PixVerse V7 from sounds alone", pmid: "pixverse/v7", kind: catalog.Video,
			inputs: []jobs.Input{sound}},
		{name: "a lip sync without a sound", pmid: "descript/lipsync/v2.5", kind: catalog.Video, prompt: str(""),
			inputs: []jobs.Input{clip}},
		{name: "a layout with no look", pmid: "lightricks/ltx-2.5/layout-to-render", kind: catalog.Video,
			inputs: []jobs.Input{clip}},
	} {
		t.Run(c.name, func(t *testing.T) {
			j := permissive(c)
			if c.name == "a fraction of a pitch" {
				j.Offer.Params["pitch"] = catalog.Param{Type: catalog.Range, Min: ptr(-12), Max: ptr(12)}
			}
			if _, err := requestFor(j); !isClass(err, jobs.Invalid) {
				t.Errorf("error %v, want a refusal", err)
			}
		})
	}
}

func TestALayeredPictureIsItsBaseAndItsLayers(t *testing.T) {
	spec := specs["bytedance/seedream/v5.5/layerize"]
	for name, data := range map[string]string{
		"layers as files": `{"images":[{"url":"https://v3.fal.media/base.png"}],"layers":[{"url":"https://v3.fal.media/l1.png"},{"url":"https://v3.fal.media/l2.png"}]}`,
		"layers as pictures": `{"image":{"url":"https://v3.fal.media/base.png"},"layers":[{"image":{"url":"https://v3.fal.media/l1.png","content_type":"image/png"}},` +
			`{"image":{"url":"https://v3.fal.media/l2.png"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			out := outcomeOf([]byte(data), spec, catalog.Image)
			if out.Err != nil || len(out.Results) != 3 || out.Results[0].URL != "https://v3.fal.media/base.png" ||
				out.Results[2].URL != "https://v3.fal.media/l2.png" || out.Results[1].ContentType != "image/png" {
				t.Fatalf("outcome %+v", out)
			}
			for i, want := range []string{"background", "layer 1", "layer 2"} {
				if a := out.Results[i].About; a == nil || a.Name != want {
					t.Errorf("result %d is %+v, want %q", i, a, want)
				}
			}
		})
	}
	// Seedream's own answer: images are the layers again, the base first
	// and without a name, and a box it writes oddly loses nothing but itself.
	named := outcomeOf([]byte(`{"images":[{"url":"https://v3.fal.media/b.png"},{"url":"https://v3.fal.media/c.png"},{"url":"https://v3.fal.media/d.png"}],
		"layers":[{"image":{"url":"https://v3.fal.media/b.png"},"name":null},
		{"image":{"url":"https://v3.fal.media/c.png"},"name":"red car","description":"A red\ncar","bounding_box":{"absolute":[10,20.4,110,220]}},
		{"image":{"url":"https://v3.fal.media/d.png"},"name":"sign","bounding_box":{"absolute":"none"}}]}`), spec, catalog.Image)
	if named.Err != nil || len(named.Results) != 3 {
		t.Fatalf("outcome %+v", named)
	}
	if a := named.Results[0].About; a == nil || a.Name != "background" {
		t.Errorf("base %+v", a)
	}
	if a := named.Results[1].About; a == nil || a.Name != "red car" || a.Description != "A red car" || !slices.Equal(a.Box, []int{10, 20, 110, 220}) {
		t.Errorf("car %+v", a)
	}
	if a := named.Results[2].About; a == nil || a.Name != "sign" || a.Box != nil {
		t.Errorf("sign %+v", a)
	}
	// A picture model that is not layered takes layers only where nothing
	// else came.
	out := outcomeOf([]byte(`{"layers":[{"url":"https://v3.fal.media/l1.png"}]}`), specs["google/nano-banana-2.1"], catalog.Image)
	if out.Err != nil || len(out.Results) != 1 {
		t.Errorf("outcome %+v", out)
	}
	out = outcomeOf([]byte(`{"images":[{"url":"https://v3.fal.media/a.png"}],"layers":[{"url":"https://v3.fal.media/l1.png"}]}`), specs["google/nano-banana-2.1"], catalog.Image)
	if out.Err != nil || len(out.Results) != 1 {
		t.Errorf("outcome %+v", out)
	}
}

func TestARecordingTakenApartIsItsTracks(t *testing.T) {
	out := outcomeOf([]byte(`{"stems":[{"audio":{"url":"https://v3.fal.media/v.mp3"},"type":"speaker"},{"audio":{"url":"https://v3.fal.media/m.mp3"},"type":"bgm"}]}`),
		specs["bytedance/seed-audio-1.5/stem-separation"], catalog.Speech)
	if out.Err != nil || len(out.Results) != 2 || out.Results[1].URL != "https://v3.fal.media/m.mp3" || out.Results[1].ContentType != "audio/mpeg" {
		t.Fatalf("outcome %+v", out)
	}
	if a, b := out.Results[0].About, out.Results[1].About; a == nil || a.Name != "voice" || b == nil || b.Name != "music" {
		t.Errorf("tracks %+v, %+v", a, b)
	}
}

func TestAVoiceIsReadFromEveryShapeFalWritesIt(t *testing.T) {
	for name, data := range map[string]string{
		"audio":            `{"audio":{"url":"https://v3.fal.media/s.mp3"}}`,
		"audio_file":       `{"audio_file":{"url":"https://v3.fal.media/s.mp3"}}`,
		"audio_url":        `{"audio_url":"https://v3.fal.media/s.mp3"}`,
		"audio_url object": `{"audio_url":{"url":"https://v3.fal.media/s.mp3"}}`,
	} {
		out := outcomeOf([]byte(data), specs["bytedance/seed-tts/v3"], catalog.Speech)
		if out.Err != nil || len(out.Results) != 1 || out.Results[0].ContentType != "audio/mpeg" {
			t.Errorf("%s: outcome %+v", name, out)
		}
	}
}
