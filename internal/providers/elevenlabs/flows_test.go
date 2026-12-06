// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

var png = dataInput("image/png", []byte("\x89PNGimage"))

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func startFlow(t *testing.T, j jobs.Job, answer reply) (seen, jobs.Submission) {
	t.Helper()
	f := serve(t, func(s seen) reply {
		if s.Path == "/v1/assets" {
			return jsonReply(200, `{"asset_id":"asset1","name":"x","mime_type":"image/png","created_at_unix":1,"content_url":null}`)
		}
		return answer
	})
	sub, err := submit(t, f.provider(""), j)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	calls := f.requests()
	return calls[len(calls)-1], sub
}

func TestImageBodies(t *testing.T) {
	gpt := map[string]any{"quality": "high", "aspect_ratio": "16:9", "resolution": "2K", "background": "transparent"}
	cases := []struct {
		model    string
		settings map[string]any
		keys     []string
	}{
		{"gpt-image-2.6-sunburst", gpt, []string{"aspect_ratio", "background", "model_id", "prompt", "quality", "resolution"}},
		{"gpt-image-2.6-flare", gpt, []string{"aspect_ratio", "background", "model_id", "prompt", "quality", "resolution"}},
		{"gpt-image-2.5-sunburst", gpt, []string{"aspect_ratio", "background", "model_id", "prompt", "quality", "resolution"}},
		{"gpt-image-2.5-flare", gpt, []string{"aspect_ratio", "background", "model_id", "prompt", "quality", "resolution"}},
		{"gpt-image-2", map[string]any{"quality": "low", "aspect_ratio": "1:1", "resolution": "4K"}, []string{"aspect_ratio", "model_id", "prompt", "quality", "resolution"}},
		{"gemini-3-pro-image", map[string]any{"aspect_ratio": "auto", "resolution": "2K"}, []string{"aspect_ratio", "model_id", "prompt", "resolution"}},
		{"gemini-3.1-flash-image", map[string]any{"aspect_ratio": "1:8", "resolution": "512"}, []string{"aspect_ratio", "model_id", "prompt", "resolution"}},
		{"gemini-3.1-flash-lite-image", map[string]any{"aspect_ratio": "4:5", "resolution": "1K"}, []string{"aspect_ratio", "model_id", "prompt", "resolution"}},
		{"bytedance-seedream-5-pro", map[string]any{"aspect_ratio": "3:4", "resolution": "1K", "seed": 5.0}, []string{"aspect_ratio", "model_id", "prompt", "resolution", "seed"}},
		{"bytedance-seedream-5-lite", map[string]any{"aspect_ratio": "9:16", "resolution": "3K", "seed": 0.0}, []string{"aspect_ratio", "model_id", "prompt", "resolution", "seed"}},
	}
	for _, c := range cases {
		s, sub := startFlow(t, jobOf(t, c.model, catalog.Image, "a red fox", c.settings), jsonReply(200, `{"id":"gen1","status":"pending"}`))
		if s.Method != "POST" || s.Path != "/v1/flows/image" {
			t.Errorf("%s: request = %s %s", c.model, s.Method, s.Path)
		}
		b := s.json(t)
		if got := keysOf(b); !slices.Equal(got, c.keys) {
			t.Errorf("%s: fields %v, want %v", c.model, got, c.keys)
		}
		if b["model_id"] != c.model || b["prompt"] != "a red fox" {
			t.Errorf("%s: body = %v", c.model, b)
		}
		for name, v := range c.settings {
			if n, ok := v.(float64); ok {
				v = n
			}
			if b[name] != v {
				t.Errorf("%s: %s = %v, want %v", c.model, name, b[name], v)
			}
		}
		if sub.ProviderJobID != "img:gen1" || sub.Outcome != nil {
			t.Errorf("%s: submission = %+v", c.model, sub)
		}
	}
}

func TestImageWithReferences(t *testing.T) {
	var inputs []jobs.Input
	for i := 0; i < 3; i++ {
		inputs = append(inputs, dataInput("image/png", []byte{byte(i), 1, 2}))
	}
	s, _ := startFlow(t, jobOf(t, "gemini-3-pro-image", catalog.Image, "blend them", nil, inputs...), jsonReply(200, `{"id":"gen1","status":"pending"}`))
	b := s.json(t)
	imgs, _ := b["images"].([]any)
	if len(imgs) != 3 {
		t.Fatalf("images = %v", b["images"])
	}
	for i, im := range imgs {
		ref := im.(map[string]any)
		want := base64.StdEncoding.EncodeToString([]byte{byte(i), 1, 2})
		if ref["type"] != "inline_base64" || ref["content_base64"] != want || ref["mime_type"] != "image/png" || len(ref) != 3 {
			t.Errorf("image %d = %v", i, ref)
		}
	}
	if _, ok := b["mask"]; ok {
		t.Error("a mask was sent")
	}
}

func TestImageRefusals(t *testing.T) {
	many := make([]jobs.Input, 11)
	for i := range many {
		many[i] = png
	}
	for name, j := range map[string]jobs.Job{
		"no prompt":                 jobOf(t, "gpt-image-2", catalog.Image, " ", nil),
		"too many pictures":         jobOf(t, "gpt-image-2", catalog.Image, "x", nil, many...),
		"a video":                   jobOf(t, "gpt-image-2", catalog.Image, "x", nil, dataInput("video/mp4", []byte("v"))),
		"background on gpt-image-2": jobOf(t, "gpt-image-2", catalog.Image, "x", map[string]any{"background": "opaque"}),
		"a seed on gemini":          jobOf(t, "gemini-3-pro-image", catalog.Image, "x", map[string]any{"seed": 1.0}),
		"a quality on gemini":       jobOf(t, "gemini-3-pro-image", catalog.Image, "x", map[string]any{"quality": "high"}),
		"a size the card lacks":     jobOf(t, "gemini-3.1-flash-lite-image", catalog.Image, "x", map[string]any{"resolution": "4K"}),
		"frames":                    jobOf(t, "gpt-image-2", catalog.Image, "x", map[string]any{"frame_images": []any{"first_frame"}}, png),
	} {
		if _, err := imagePlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	unknown := jobOf(t, "gpt-image-2", catalog.Image, "x", nil)
	unknown.Offer.ProviderModelID = "gpt-image-9"
	if _, err := imagePlan(unknown); err == nil {
		t.Error("an unknown model was taken")
	}
}

func TestFilesAreSentInlineOrAsAssets(t *testing.T) {
	big := bytes.Repeat([]byte{7}, inlineMax+1)
	f := serve(t, func(s seen) reply {
		if s.Path == "/v1/assets" {
			return jsonReply(200, `{"asset_id":"asset`+string(rune('0'+len(s.Body)%7))+`","name":"x","mime_type":"image/png","created_at_unix":1,"content_url":null}`)
		}
		return jsonReply(200, `{"id":"gen1","status":"pending"}`)
	})
	j := jobOf(t, "gemini-3.1-flash-image", catalog.Image, "x", nil,
		dataInput("image/png", []byte("small")),
		dataInput("image/png", big),
		dataInput("image/bmp", []byte("bitmap")),
		dataInput("image/heic", []byte("heic")),
	)
	if _, err := submit(t, f.provider(""), j); err != nil {
		t.Fatal(err)
	}
	calls := f.requests()
	var uploads []seen
	for _, c := range calls[:len(calls)-1] {
		if c.Path != "/v1/assets" || c.Method != "POST" {
			t.Fatalf("call = %s %s", c.Method, c.Path)
		}
		uploads = append(uploads, c)
	}
	if len(uploads) != 2 {
		t.Fatalf("%d uploads, want the big one and the bitmap", len(uploads))
	}
	fields, field, name, ct, file := uploads[0].form(t)
	if field != "asset" || ct != "image/png" || !bytes.Equal(file, big) || fields["name"][0] != "framy-2.png" || name != "framy-2.png" {
		t.Errorf("upload = %v %s %s %s", fields, field, name, ct)
	}
	if _, _, _, ct, file := uploads[1].form(t); ct != "image/bmp" || string(file) != "bitmap" {
		t.Errorf("second upload = %s %q", ct, file)
	}
	imgs := calls[len(calls)-1].json(t)["images"].([]any)
	if len(imgs) != 4 {
		t.Fatalf("images = %v", imgs)
	}
	for i, kind := range []string{"inline_base64", "asset", "asset", "inline_base64"} {
		ref := imgs[i].(map[string]any)
		if ref["type"] != kind {
			t.Errorf("image %d is %v, want %s", i, ref, kind)
		}
	}
	if ref := imgs[1].(map[string]any); ref["asset_id"] == "" || len(ref) != 2 {
		t.Errorf("asset ref = %v", ref)
	}
	if ref := imgs[3].(map[string]any); ref["mime_type"] != "image/heic" {
		t.Errorf("heic = %v", ref)
	}
}

func TestManySmallFilesStayUnderTheInlineBudget(t *testing.T) {
	part := bytes.Repeat([]byte{1}, 12<<20)
	var inputs []jobs.Input
	for i := 0; i < 4; i++ {
		inputs = append(inputs, dataInput("image/png", part))
	}
	uploads := 0
	f := serve(t, func(s seen) reply {
		if s.Path == "/v1/assets" {
			uploads++
			return jsonReply(200, `{"asset_id":"a`+string(rune('a'+uploads))+`","name":"x","mime_type":"image/png","created_at_unix":1,"content_url":null}`)
		}
		return jsonReply(200, `{"id":"gen1","status":"pending"}`)
	})
	if _, err := submit(t, f.provider(""), jobOf(t, "gpt-image-2", catalog.Image, "x", nil, inputs...)); err != nil {
		t.Fatal(err)
	}
	// 36 MiB of budget holds three of 12 MiB; the fourth goes up.
	if uploads != 1 {
		t.Errorf("%d uploads, want 1", uploads)
	}
}

func TestAssetUploadFailures(t *testing.T) {
	big := dataInput("image/png", bytes.Repeat([]byte{7}, inlineMax+1))
	f := serve(t, func(s seen) reply { return jsonReply(200, `{"name":"x"}`) })
	_, err := submit(t, f.provider(""), jobOf(t, "gpt-image-2", catalog.Image, "x", nil, big))
	if pe := asJobError(t, err); pe.Class != jobs.ProviderFailed {
		t.Errorf("an asset with no id: %v", err)
	}
	f = serve(t, func(s seen) reply { return jsonReply(413, `{"detail":{"message":"too large"}}`) })
	_, err = submit(t, f.provider(""), jobOf(t, "gpt-image-2", catalog.Image, "x", nil, big))
	if pe := asJobError(t, err); pe.Class != jobs.Refused {
		t.Errorf("a refused upload: %v", err)
	}
	for _, c := range f.requests() {
		if c.Path == "/v1/flows/image" {
			t.Error("the generation was sent after the upload failed")
		}
	}
}

func TestVeoBody(t *testing.T) {
	settings := map[string]any{
		"duration": 6.0, "resolution": "4K", "aspect_ratio": "9:16", "generate_audio": false, "enhance_prompt": false,
		"negative_prompt": "blur", "seed": 3.0,
	}
	for _, model := range []string{"veo-3.1-generate-001", "veo-3.1-fast-generate-001"} {
		s, sub := startFlow(t, jobOf(t, model, catalog.Video, "a fox", settings), jsonReply(200, `{"id":"vid1","status":"pending"}`))
		if s.Path != "/v1/flows/video" || sub.ProviderJobID != "vid:vid1" {
			t.Errorf("%s: %s, %q", model, s.Path, sub.ProviderJobID)
		}
		b := s.json(t)
		want := []string{"aspect_ratio", "duration_secs", "enhance_prompt", "generate_audio", "model_id", "negative_prompt", "prompt", "resolution", "seed"}
		if got := keysOf(b); !slices.Equal(got, want) {
			t.Errorf("%s: fields %v", model, got)
		}
		if b["resolution"] != "4K" || b["duration_secs"] != 6.0 || b["generate_audio"] != false || b["negative_prompt"] != "blur" {
			t.Errorf("%s: body = %v", model, b)
		}
		if !strings.Contains(string(s.Body), `"duration_secs":6,`) && !strings.Contains(string(s.Body), `"duration_secs":6}`) {
			t.Errorf("%s: duration is not a whole number: %s", model, s.Body)
		}
	}
}

func TestVeoFramesAndReferences(t *testing.T) {
	two := []jobs.Input{dataInput("image/png", []byte("first")), dataInput("image/jpeg", []byte("last"))}
	s, _ := startFlow(t, jobOf(t, "veo-3.1-generate-001", catalog.Video, "a fox", map[string]any{"frame_images": []any{"first_frame", "last_frame"}}, two...), jsonReply(200, `{"id":"v","status":"pending"}`))
	b := s.json(t)
	start, _ := b["start_frame"].(map[string]any)
	end, _ := b["end_frame"].(map[string]any)
	if start["content_base64"] != base64.StdEncoding.EncodeToString([]byte("first")) || end["mime_type"] != "image/jpeg" {
		t.Errorf("frames = %v / %v", start, end)
	}
	if _, ok := b["images"]; ok {
		t.Error("frames and images together")
	}
	// Reference pictures are wrapped with their role.
	s, _ = startFlow(t, jobOf(t, "veo-3.1-fast-generate-001", catalog.Video, "a fox", nil, two...), jsonReply(200, `{"id":"v","status":"pending"}`))
	b = s.json(t)
	imgs, _ := b["images"].([]any)
	if len(imgs) != 2 {
		t.Fatalf("images = %v", b["images"])
	}
	for _, im := range imgs {
		w := im.(map[string]any)
		ref, _ := w["image"].(map[string]any)
		if w["role"] != "subject" || len(w) != 2 || ref["type"] != "inline_base64" {
			t.Errorf("reference = %v", w)
		}
	}
	if _, ok := b["start_frame"]; ok {
		t.Error("a frame without a role")
	}
	// A frame and a reference picture together are refused before anything is sent.
	three := append(slices.Clone(two), png)
	if _, err := videoPlan(jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", map[string]any{"frame_images": []any{"first_frame"}}, three...)); err == nil {
		t.Error("frames and references were mixed")
	}
}

func TestSeedanceBodies(t *testing.T) {
	settings := map[string]any{"duration": 12.0, "resolution": "4K", "aspect_ratio": "auto", "generate_audio": true, "seed": 11.0}
	for _, model := range []string{"bytedance-seedance-v2", "bytedance-seedance-v2-fast", "bytedance-seedance-v2-mini", "bytedance-seedance-v2.5"} {
		set := map[string]any{}
		for k, v := range settings {
			set[k] = v
		}
		if model != "bytedance-seedance-v2" && model != "bytedance-seedance-v2.5" {
			set["resolution"] = "720p"
		}
		if model == "bytedance-seedance-v2.5" {
			delete(set, "seed")
			set["duration"] = 30.0
		}
		s, _ := startFlow(t, jobOf(t, model, catalog.Video, "a fox", set), jsonReply(200, `{"id":"s1","status":"pending"}`))
		b := s.json(t)
		want := []string{"aspect_ratio", "duration_secs", "generate_audio", "model_id", "prompt", "resolution", "seed"}
		if model == "bytedance-seedance-v2.5" {
			want = slices.DeleteFunc(slices.Clone(want), func(k string) bool { return k == "seed" })
		}
		if got := keysOf(b); !slices.Equal(got, want) {
			t.Errorf("%s: fields %v, want %v", model, got, want)
		}
		wantRes := "720p"
		if model == "bytedance-seedance-v2" || model == "bytedance-seedance-v2.5" {
			wantRes = "4k"
		}
		if b["resolution"] != wantRes {
			t.Errorf("%s: resolution = %v, want %s", model, b["resolution"], wantRes)
		}
	}
	// Seedance 2.5 takes no seed at all.
	if _, err := videoPlan(jobOf(t, "bytedance-seedance-v2.5", catalog.Video, "x", map[string]any{"seed": 1.0})); err == nil {
		t.Error("a seed was taken by 2.5")
	}
}

func TestSeedanceReferences(t *testing.T) {
	clip := dataInput("video/mp4", []byte("clip"))
	sound := dataInput("audio/mpeg", []byte("sound"))
	j := jobOf(t, "bytedance-seedance-v2", catalog.Video, "a fox", map[string]any{"frame_images": []any{"first_frame"}},
		png, png, clip, sound, dataInput("audio/x-wav", []byte("wav")))
	s, _ := startFlow(t, j, jsonReply(200, `{"id":"s","status":"pending"}`))
	b := s.json(t)
	for key, n := range map[string]int{"images": 1, "videos": 1, "audios": 2} {
		if l, _ := b[key].([]any); len(l) != n {
			t.Errorf("%s = %v, want %d", key, b[key], n)
		}
	}
	if _, ok := b["start_frame"].(map[string]any); !ok {
		t.Errorf("start_frame = %v", b["start_frame"])
	}
	if _, ok := b["end_frame"]; ok {
		t.Error("an end frame was made up")
	}
	if a := b["audios"].([]any)[1].(map[string]any); a["mime_type"] != "audio/wav" {
		t.Errorf("wav = %v", a)
	}
	if v := b["videos"].([]any)[0].(map[string]any); v["mime_type"] != "video/mp4" {
		t.Errorf("video = %v", v)
	}
	// Veo takes no clips or sounds.
	if _, err := videoPlan(jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", nil, clip)); err == nil {
		t.Error("Veo took a clip")
	}
	// Counts.
	var tenImages []jobs.Input
	for i := 0; i < 10; i++ {
		tenImages = append(tenImages, png)
	}
	if _, err := videoPlan(jobOf(t, "bytedance-seedance-v2-mini", catalog.Video, "x", nil, tenImages...)); err == nil {
		t.Error("ten pictures were taken by a model of nine")
	}
	if _, err := videoPlan(jobOf(t, "bytedance-seedance-v2.5", catalog.Video, "x", nil, tenImages...)); err != nil {
		t.Errorf("2.5 takes thirty: %v", err)
	}
}

func TestAuroraBodies(t *testing.T) {
	portrait := dataInput("image/jpeg", []byte("face"))
	speech := dataInput("audio/mpeg", []byte("voice"))
	s, _ := startFlow(t, jobOf(t, "creatify-aurora-2", catalog.Video, "ignored", map[string]any{"resolution": "2K"}, speech, portrait), jsonReply(200, `{"id":"a","status":"pending"}`))
	b := s.json(t)
	if got, want := keysOf(b), []string{"audio", "image", "model_id", "resolution"}; !slices.Equal(got, want) {
		t.Errorf("fields %v, want %v", got, want)
	}
	if b["resolution"] != "2K" || b["image"].(map[string]any)["mime_type"] != "image/jpeg" || b["audio"].(map[string]any)["mime_type"] != "audio/mpeg" {
		t.Errorf("body = %v", b)
	}
	s, _ = startFlow(t, jobOf(t, "creatify-aurora", catalog.Video, "", map[string]any{"resolution": "480p", "guidance_scale": 1.5, "audio_guidance_scale": 4.0}, portrait, speech), jsonReply(200, `{"id":"a","status":"pending"}`))
	b = s.json(t)
	if got, want := keysOf(b), []string{"audio", "audio_guidance_scale", "guidance_scale", "image", "model_id", "resolution"}; !slices.Equal(got, want) {
		t.Errorf("fields %v, want %v", got, want)
	}
	if b["guidance_scale"] != 1.5 || b["audio_guidance_scale"] != 4.0 {
		t.Errorf("body = %v", b)
	}
	for name, j := range map[string]jobs.Job{
		"no sound":      jobOf(t, "creatify-aurora", catalog.Video, "", nil, portrait),
		"two portraits": jobOf(t, "creatify-aurora", catalog.Video, "", nil, portrait, portrait),
		"a clip":        jobOf(t, "creatify-aurora", catalog.Video, "", nil, portrait, dataInput("video/mp4", []byte("v"))),
		"guidance on 2": jobOf(t, "creatify-aurora-2", catalog.Video, "", map[string]any{"guidance_scale": 1.0}, portrait, speech),
		"2K on 1":       jobOf(t, "creatify-aurora", catalog.Video, "", map[string]any{"resolution": "2K"}, portrait, speech),
		"frames":        jobOf(t, "creatify-aurora", catalog.Video, "", map[string]any{"frame_images": []any{"first_frame"}}, portrait, speech),
	} {
		if _, err := videoPlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestVideoRefusals(t *testing.T) {
	for name, j := range map[string]jobs.Job{
		"veo with no prompt":            jobOf(t, "veo-3.1-generate-001", catalog.Video, "", nil),
		"seedance with nothing":         jobOf(t, "bytedance-seedance-v2", catalog.Video, "  ", nil),
		"a negative prompt on seedance": jobOf(t, "bytedance-seedance-v2", catalog.Video, "x", map[string]any{"negative_prompt": "b"}),
		"enhance on seedance":           jobOf(t, "bytedance-seedance-v2", catalog.Video, "x", map[string]any{"enhance_prompt": true}),
		"a duration the card lacks":     jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", map[string]any{"duration": 5.0}),
		"more frames than files":        jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", map[string]any{"frame_images": []any{"first_frame", "last_frame"}}, png),
		"a last frame alone":            jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", map[string]any{"frame_images": []any{"last_frame"}}, png),
		"a clip as a frame":             jobOf(t, "bytedance-seedance-v2", catalog.Video, "x", map[string]any{"frame_images": []any{"first_frame"}}, dataInput("video/mp4", []byte("v"))),
		"a text file":                   jobOf(t, "bytedance-seedance-v2", catalog.Video, "x", nil, dataInput("text/plain", []byte("v"))),
	} {
		if _, err := videoPlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	// Seedance makes a video from a picture and no words.
	if _, err := videoPlan(jobOf(t, "bytedance-seedance-v2", catalog.Video, "", nil, png)); err != nil {
		t.Errorf("a picture and no prompt: %v", err)
	}
	unknown := jobOf(t, "veo-3.1-generate-001", catalog.Video, "x", nil)
	unknown.Offer.ProviderModelID = "veo-9"
	if _, err := videoPlan(unknown); err == nil {
		t.Error("an unknown model was taken")
	}
}

func TestFlowSubmitErrors(t *testing.T) {
	cases := []struct {
		name  string
		reply reply
		class jobs.Class
		key   string
	}{
		{"plan", jsonReply(402, `{"detail":{"code":"paid_plan_required","message":"Flows need Pro."}}`), jobs.Refused, ""},
		{"credits", jsonReply(402, `{"detail":{"code":"insufficient_credits","message":"No credits."}}`), jobs.Money, "no_credits"},
		{"key", jsonReply(401, `{"detail":{"type":"authentication_error","message":"bad"}}`), jobs.Key, "invalid"},
		{"permission", jsonReply(403, `{"detail":{"code":"missing_permissions","message":"no flows"}}`), jobs.Refused, ""},
		{"approval", jsonReply(403, `{"detail":{"message":"ByteDance approval is required"}}`), jobs.Refused, ""},
		{"rate", jsonReply(429, `{"detail":{"code":"concurrent_limit_exceeded","message":"busy"}}`), jobs.RateLimited, ""},
		{"setting", jsonReply(422, `{"detail":[{"loc":["body","images"],"msg":"too many"}]}`), jobs.Refused, ""},
		{"no id", jsonReply(200, `{"status":"pending"}`), jobs.ProviderFailed, ""},
		{"a bad id", jsonReply(200, `{"id":"../x","status":"pending"}`), jobs.ProviderFailed, ""},
	}
	for _, c := range cases {
		f := serve(t, func(seen) reply { return c.reply })
		_, err := submit(t, f.provider(""), jobOf(t, "gpt-image-2", catalog.Image, "x", nil))
		pe := asJobError(t, err)
		if pe.Class != c.class {
			t.Errorf("%s: class %s, want %s (%v)", c.name, pe.Class, c.class, err)
		}
		var ks interface{ KeyStatus() string }
		if errors.As(err, &ks) && ks.KeyStatus() != c.key {
			t.Errorf("%s: KeyStatus %q, want %q", c.name, ks.KeyStatus(), c.key)
		}
	}
}

func TestPollFlows(t *testing.T) {
	poll := func(id string, r reply) (jobs.Outcome, error, seen) {
		f := serve(t, func(seen) reply { return r })
		out, err := f.provider("").Poll(context.Background(), jobs.Job{ProviderJobID: id, Kind: catalog.Image})
		calls := f.requests()
		return out, err, calls[0]
	}
	for _, st := range []string{"pending", "generating", "unknown"} {
		out, err, s := poll("img:gen1", jsonReply(200, `{"id":"gen1","status":"`+st+`"}`))
		if err != nil || !out.Running || out.Err != nil || s.Method != "GET" || s.Path != "/v1/flows/image/gen1" {
			t.Errorf("%s: %+v, %v, %s %s", st, out, err, s.Method, s.Path)
		}
	}
	out, err, s := poll("vid:gen2", jsonReply(200, `{"id":"gen2","status":"completed","content_url":"https://storage.example/v.mp4?sig=1","content_mime_type":"video/mp4"}`))
	if err != nil || out.Err != nil || out.Running || len(out.Results) != 1 || s.Path != "/v1/flows/video/gen2" {
		t.Fatalf("completed: %+v, %v", out, err)
	}
	if r := out.Results[0]; r.ContentType != "video/mp4" || r.URL != "https://storage.example/v.mp4?sig=1" || r.Data != nil {
		t.Errorf("result = %+v", r)
	}
	if out.CostUSD != nil {
		t.Errorf("a cost nobody reported: %v", *out.CostUSD)
	}
	// A type of the wrong kind or none falls back to the kind's own.
	out, _, _ = poll("img:g", jsonReply(200, `{"id":"g","status":"completed","content_url":"https://storage.example/i","content_mime_type":"video/mp4"}`))
	if out.Results[0].ContentType != "image/png" {
		t.Errorf("type = %s", out.Results[0].ContentType)
	}
	for _, link := range []string{"", "http://storage.example/i", "javascript:alert(1)"} {
		out, err, _ := poll("img:g", jsonReply(200, `{"id":"g","status":"completed","content_url":"`+link+`","content_mime_type":"image/png"}`))
		if err != nil || out.Err == nil || out.Err.Class != jobs.ProviderFailed || len(out.Results) != 0 {
			t.Errorf("link %q: %+v, %v", link, out, err)
		}
	}
	for reason, class := range map[string]jobs.Class{
		"moderated": jobs.Moderation, "invalid_parameters": jobs.Refused, "charging_failed": jobs.Money,
		"timeout": jobs.Unavailable, "internal_error": jobs.ProviderFailed, "model_error": jobs.ProviderFailed, "dependency_failed": jobs.ProviderFailed,
	} {
		out, err, _ := poll("img:g", jsonReply(200, `{"id":"g","status":"failed","failure_reason":"`+reason+`","error_message":"It said `+reason+`."}`))
		if err != nil || out.Err == nil || out.Err.Class != class || out.Err.Said() != "It said "+reason+"." || out.Running {
			t.Errorf("%s: %+v, %v", reason, out, err)
		}
	}
	// A refused or missing generation is only said, and asked about again.
	_, err, _ = poll("img:g", jsonReply(404, `{"detail":{"message":"no such generation"}}`))
	if err == nil {
		t.Fatal("no error")
	}
	if _, ok := err.(*jobs.Error); ok {
		t.Errorf("a 404 ended the run: %v", err)
	}
	// A key problem is the queue's to see.
	_, err, _ = poll("img:g", jsonReply(401, `{"detail":{"message":"bad"}}`))
	if pe := asJobError(t, err); pe.Class != jobs.Key {
		t.Errorf("class %s", pe.Class)
	}
}

// Assets kept for a request that then fails are only clutter in the person's
// account, so they are deleted; those of a request that went through are the
// generation's to use and stay.
func TestAssetsOfAFailedFlowAreDeleted(t *testing.T) {
	big := dataInput("image/png", bytes.Repeat([]byte{7}, inlineMax+1))
	uploads := 0
	run := func(flow reply) *fake {
		uploads = 0
		f := serve(t, func(s seen) reply {
			switch {
			case s.Path == "/v1/assets" && s.Method == "POST":
				uploads++
				return jsonReply(200, `{"asset_id":"asset`+string(rune('a'+uploads))+`","name":"x"}`)
			case strings.HasPrefix(s.Path, "/v1/assets/") && s.Method == "DELETE":
				return jsonReply(200, `{"status":"ok"}`)
			}
			return flow
		})
		_, _ = submit(t, f.provider(""), jobOf(t, "gemini-3.1-flash-image", catalog.Image, "x", nil, big, big))
		return f
	}
	deleted := func(f *fake) []string {
		var out []string
		for _, c := range f.requests() {
			if c.Method == "DELETE" {
				out = append(out, c.Path)
			}
		}
		return out
	}
	if got := deleted(run(jsonReply(422, `{"detail":[{"loc":["body","images"],"msg":"too many"}]}`))); strings.Join(got, ",") != "/v1/assets/assetb,/v1/assets/assetc" {
		t.Errorf("deleted after a refusal = %v", got)
	}
	if got := deleted(run(jsonReply(402, `{"detail":{"code":"paid_plan_required","message":"Pro."}}`))); len(got) != 2 {
		t.Errorf("deleted after a 402 = %v", got)
	}
	if got := deleted(run(jsonReply(200, `{"id":"gen1","status":"pending"}`))); len(got) != 0 {
		t.Errorf("deleted after a success = %v", got)
	}

	// A second upload that fails leaves the first one behind: it goes too.
	n := 0
	f := serve(t, func(s seen) reply {
		switch {
		case s.Path == "/v1/assets" && s.Method == "POST":
			n++
			if n == 2 {
				return jsonReply(413, `{"detail":{"message":"too big"}}`)
			}
			return jsonReply(200, `{"asset_id":"first","name":"x"}`)
		case s.Method == "DELETE":
			return jsonReply(200, `{"status":"ok"}`)
		}
		return jsonReply(200, `{"id":"gen1","status":"pending"}`)
	})
	if _, err := submit(t, f.provider(""), jobOf(t, "gemini-3.1-flash-image", catalog.Image, "x", nil, big, big)); err == nil {
		t.Fatal("a failed upload did not fail the run")
	}
	if got := deleted(f); len(got) != 1 || got[0] != "/v1/assets/first" {
		t.Errorf("deleted after a failed upload = %v", got)
	}
}

// The key goes to the host a call went to, and to none a redirect leads to.
func TestTheKeyIsNotSentOnToAnotherHost(t *testing.T) {
	elsewhere := serve(t, func(seen) reply { return jsonReply(200, `{"id":"gen1","status":"pending"}`) })
	f := serve(t, func(s seen) reply {
		return reply{status: 307, header: map[string]string{"Location": elsewhere.URL + s.Path}}
	})
	// The two test servers are different hosts (their ports differ).
	if _, err := submit(t, f.provider(""), jobOf(t, "gpt-image-2", catalog.Image, "x", nil)); err != nil {
		t.Logf("the run ended with %v", err)
	}
	if got := len(f.requests()); got != 1 || f.requests()[0].Header.Get("xi-api-key") != testKey {
		t.Fatalf("the first host got %d requests, key %q", got, f.requests()[0].Header.Get("xi-api-key"))
	}
	hits := elsewhere.requests()
	if len(hits) == 0 {
		t.Fatal("the redirect was not followed, so the test shows nothing")
	}
	for _, h := range hits {
		if k := h.Header.Get("xi-api-key"); k != "" {
			t.Errorf("the key went to the other host: %q", k)
		}
	}
}
