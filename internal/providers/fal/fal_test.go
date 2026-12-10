// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const testKey = "0123abcd-0000-4000-8000-000000000001:00112233445566778899aabbccddeeff"

// fakeFal is fal's queue and pricing API in one server.
type fakeFal struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// calls are "METHOD path?query" in order.
	calls []string
	// bodies are the JSON bodies of submits, by endpoint.
	bodies map[string]map[string]any
	auth   []string
	// submit answers a submit; nil answers request_id req-1.
	submit func(w http.ResponseWriter)
	// statuses are answered in turn, the last one again and again.
	statuses []string
	// result answers GET of the result.
	result func(w http.ResponseWriter)
	// price is the unit price the pricing API gives, none when zero.
	price  float64
	cancel func(w http.ResponseWriter)
}

func newFake(t *testing.T) *fakeFal {
	f := &fakeFal{t: t, bodies: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFal) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	if r.URL.RawQuery != "" {
		call += "?" + r.URL.RawQuery
	}
	f.calls = append(f.calls, call)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/models/pricing":
		if f.price == 0 {
			http.Error(w, `{"detail":"not found"}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"prices": []map[string]any{{
			"endpoint_id": r.URL.Query().Get("endpoint_id"), "unit_price": f.price, "unit": "image", "currency": "USD",
		}}})
	case r.Method == http.MethodPost:
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			f.t.Errorf("submit body: %v", err)
		}
		f.bodies[strings.TrimPrefix(r.URL.Path, "/")] = body
		if f.submit != nil {
			f.submit(w)
			return
		}
		w.Write([]byte(`{"request_id":"req-1","status":"IN_QUEUE","queue_position":0}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/cancel"):
		if f.cancel != nil {
			f.cancel(w)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"status":"CANCELLATION_REQUESTED"}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status"):
		s := `{"status":"COMPLETED"}`
		if len(f.statuses) > 0 {
			s = f.statuses[0]
			if len(f.statuses) > 1 {
				f.statuses = f.statuses[1:]
			}
		}
		w.Write([]byte(s))
	case r.Method == http.MethodGet:
		if f.result == nil {
			f.t.Errorf("unexpected result fetch %s", call)
			http.NotFound(w, r)
			return
		}
		f.result(w)
	default:
		f.t.Errorf("unexpected call %s", call)
		http.NotFound(w, r)
	}
}

func (f *fakeFal) provider(cb Callbacks) *Provider {
	return New(Config{
		QueueBase: f.srv.URL,
		APIBase:   f.srv.URL,
		HTTP:      f.srv.Client(),
		Key:       func(context.Context, jobs.Job) (string, error) { return testKey, nil },
		Callbacks: cb,
	})
}

func (f *fakeFal) body(endpoint string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bodies[endpoint]
	if !ok {
		f.t.Fatalf("nothing was sent to %s; calls %v", endpoint, f.calls)
	}
	return b
}

func ptr(f float64) *float64 { return &f }

func enum(values ...any) catalog.Param { return catalog.Param{Type: catalog.Enum, Values: values} }

func job(pmid string, kind catalog.Kind, params map[string]catalog.Param, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	return jobs.Job{
		ID: 42, UserID: 7, Kind: kind, Provider: catalog.Fal, OfferID: "fal:" + pmid, Prompt: "a fox in snow",
		Settings: settings, Inputs: inputs,
		Offer: catalog.Offer{ID: "fal:" + pmid, Provider: catalog.Fal, ProviderModelID: pmid, Kind: kind, Params: params},
	}
}

var (
	picture  = jobs.Input{ContentType: "image/png", URL: "https://r2.example/in.png?X-Amz-Signature=x"}
	picture2 = jobs.Input{ContentType: "image/jpeg", URL: "https://r2.example/in2.jpg"}
	clip     = jobs.Input{ContentType: "video/mp4", URL: "https://r2.example/in.mp4"}
	sound    = jobs.Input{ContentType: "audio/mpeg", URL: "https://r2.example/in.mp3"}
)

func fluxJob(settings map[string]any, inputs ...jobs.Input) jobs.Job {
	return job("google/nano-banana-2.1", catalog.Image, map[string]catalog.Param{
		"n":            {Type: catalog.Range, Min: ptr(1), Max: ptr(4)},
		"aspect_ratio": enum("1:1", "16:9", "9:16"),
		"seed":         {Type: catalog.Range, Min: ptr(0), Max: ptr(1 << 31)},
	}, settings, inputs...)
}

func imagesResult(w http.ResponseWriter) {
	w.Header().Set("X-Fal-Billable-Units", "2")
	w.Write([]byte(`{"images":[
		{"url":"https://v3.fal.media/files/a.jpeg","content_type":"image/jpeg","width":1024},
		{"url":"https://v3.fal.media/files/b.png"}],"seed":1}`))
}

func TestAPictureGoesThroughTheQueueAndIsCostedByItsUnits(t *testing.T) {
	f := newFake(t)
	f.price = 0.035
	f.statuses = []string{`{"status":"IN_QUEUE","queue_position":3}`, `{"status":"IN_PROGRESS"}`, `{"status":"COMPLETED"}`}
	f.result = imagesResult
	cb := Callbacks{PublicURL: "https://framy.example", Secret: []byte("0123456789abcdef0123456789abcdef")}
	p := f.provider(cb)
	j := fluxJob(map[string]any{"n": float64(2), "aspect_ratio": "16:9", "seed": float64(5)})

	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ProviderJobID != "google/nano-banana-2.1|req-1" || sub.Outcome != nil {
		t.Fatalf("submission %+v", sub)
	}
	body := f.body("google/nano-banana-2.1")
	want := map[string]any{"prompt": "a fox in snow", "num_images": float64(2), "aspect_ratio": "16:9", "seed": float64(5)}
	if len(body) != len(want) {
		t.Errorf("body %v", body)
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}
	u, _ := url.Parse("http://x/" + strings.SplitN(f.calls[0], " ", 2)[1])
	if hook := u.Query().Get("fal_webhook"); hook != cb.URL(42) {
		t.Errorf("fal_webhook %q, want %q", hook, cb.URL(42))
	}

	j.ProviderJobID = sub.ProviderJobID
	for range 2 {
		out, err := p.Poll(context.Background(), j)
		if err != nil || !out.Running {
			t.Fatalf("poll %+v, %v", out, err)
		}
	}
	out, err := p.Poll(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 2 || out.Results[0].ContentType != "image/jpeg" || out.Results[1].ContentType != "image/png" ||
		out.Results[0].URL != "https://v3.fal.media/files/a.jpeg" || out.Err != nil {
		t.Errorf("outcome %+v", out)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.07 {
		t.Errorf("cost %v, want 2 units at $0.035", out.CostUSD)
	}
	for i, c := range f.calls[1:] {
		if strings.Contains(c, "/requests/") && !strings.HasPrefix(strings.SplitN(c, " ", 2)[1], "/google/nano-banana-2.1/requests/req-1") {
			t.Errorf("call %d %q is not under the app", i+1, c)
		}
	}
	for i, a := range f.auth {
		if a != "Key "+testKey {
			t.Errorf("call %d authorization %q", i, a)
		}
	}
}

func TestACostFallsBackToTheTablesPriceAndOtherwiseStaysAnEstimate(t *testing.T) {
	spec := specs["google/nano-banana-2.1"]
	spec.Modes = map[mode]modeSpec{T2I: {Endpoint: "google/nano-banana-2.1"}}
	specs["unpriced"] = spec
	t.Cleanup(func() { delete(specs, "unpriced") })

	f := newFake(t)
	f.result = imagesResult
	p := f.provider(Callbacks{})
	j := fluxJob(nil)
	j.ProviderJobID = "google/nano-banana-2.1|req-1"
	out, err := p.Poll(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if out.CostUSD == nil || *out.CostUSD != 2 {
		t.Errorf("cost %v, want 2 units at the table's $1", out.CostUSD)
	}

	j.Offer.ProviderModelID = "unpriced"
	out, err = p.Poll(context.Background(), j)
	if err != nil || out.CostUSD != nil {
		t.Errorf("cost %v, %v: no price anywhere leaves the estimate", out.CostUSD, err)
	}

	f.result = func(w http.ResponseWriter) { w.Write([]byte(`{"images":[{"url":"https://v3.fal.media/a.png"}]}`)) }
	f.price = 0.03
	out, err = p.Poll(context.Background(), j)
	if err != nil || out.CostUSD != nil {
		t.Errorf("cost %v, %v: no billable units leaves the estimate", out.CostUSD, err)
	}
}

func TestAnEditSendsItsPicturesAsAList(t *testing.T) {
	f := newFake(t)
	p := f.provider(Callbacks{})
	if _, err := p.Submit(context.Background(), fluxJob(nil, picture, picture2)); err != nil {
		t.Fatal(err)
	}
	urls, _ := f.body("google/nano-banana-2.1/edit")["image_urls"].([]any)
	if len(urls) != 2 || urls[0] != picture.URL || urls[1] != picture2.URL {
		t.Errorf("image_urls %v", urls)
	}
	if !strings.HasPrefix(f.calls[0], "POST /google/nano-banana-2.1/edit") || strings.Contains(f.calls[0], "fal_webhook") {
		t.Errorf("call %q", f.calls[0])
	}
}

func wanJob(settings map[string]any, inputs ...jobs.Input) jobs.Job {
	return job("alibaba/happy-wan", catalog.Video, map[string]catalog.Param{
		"frame_images":   enum("first_frame", "last_frame"),
		"resolution":     enum("480p", "720p"),
		"generate_audio": {Type: catalog.Boolean},
		"duration":       {Type: catalog.Range, Min: ptr(2), Max: ptr(10)},
	}, settings, inputs...)
}

func TestAVideoFromFramesGoesToItsEndpointAndIsAskedAboutUnderTheApp(t *testing.T) {
	f := newFake(t)
	f.result = func(w http.ResponseWriter) {
		w.Write([]byte(`{"video":{"url":"https://v3.fal.media/files/v.mp4","content_type":"application/octet-stream"}}`))
	}
	p := f.provider(Callbacks{})
	j := wanJob(map[string]any{
		"frame_images": []any{"first_frame", "last_frame"}, "resolution": "480p", "generate_audio": true, "duration": float64(5),
	}, picture, picture2)
	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	body := f.body("alibaba/happy-wan/image-to-video")
	if body["start_image_url"] != picture.URL || body["end_image_url"] != picture2.URL || body["resolution"] != "480p" ||
		body["audio"] != true || body["duration"] != float64(5) || body["generate_audio"] != nil || body["frame_images"] != nil {
		t.Errorf("body %v", body)
	}
	j.ProviderJobID = sub.ProviderJobID
	out, err := p.Poll(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 1 || out.Results[0].ContentType != "video/mp4" {
		t.Errorf("outcome %+v", out)
	}
	if got := f.calls[1]; got != "GET /alibaba/happy-wan/requests/req-1/status?logs=0" {
		t.Errorf("status call %q", got)
	}
	if got := f.calls[2]; got != "GET /alibaba/happy-wan/requests/req-1" {
		t.Errorf("result call %q", got)
	}
}

func TestReferencesGoToTheReferenceEndpointAndDurationAsText(t *testing.T) {
	f := newFake(t)
	p := f.provider(Callbacks{})
	j := job("bytedance/seedance-2.5/us", catalog.Video, map[string]catalog.Param{
		"duration": enum(5, 10),
	}, map[string]any{"duration": float64(10)}, picture, picture2, clip, sound)
	if _, err := p.Submit(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	body := f.body("bytedance/seedance-2.5/us/reference-to-video")
	refs, _ := body["image_urls"].([]any)
	clips, _ := body["video_urls"].([]any)
	sounds, _ := body["audio_urls"].([]any)
	if len(refs) != 2 || len(clips) != 1 || len(sounds) != 1 || body["duration"] != "10" || body["task"] != "reference" {
		t.Errorf("body %v", body)
	}
}

func TestAVoiceSendsItsTextAndReadsItsSound(t *testing.T) {
	f := newFake(t)
	f.result = func(w http.ResponseWriter) {
		w.Write([]byte(`{"audio":{"url":"https://v3.fal.media/files/s.wav"}}`))
	}
	p := f.provider(Callbacks{})
	j := job("bytedance/seed-tts/v3", catalog.Speech, map[string]catalog.Param{
		"instructions": {Type: catalog.Text},
	}, map[string]any{"instructions": "warm"})
	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	body := f.body("bytedance/seed-tts/v3")
	if body["text"] != "a fox in snow" || body["voice_instruction"] != "warm" || body["prompt"] != nil {
		t.Errorf("body %v", body)
	}
	j.ProviderJobID = sub.ProviderJobID
	out, err := p.Poll(context.Background(), j)
	if err != nil || len(out.Results) != 1 || out.Results[0].ContentType != "audio/wav" {
		t.Errorf("outcome %+v, %v", out, err)
	}

	clone := job("heygen/heygen-voice", catalog.Speech, nil, nil, sound)
	if _, err := requestFor(clone); !isClass(err, jobs.Invalid) || !errors.Is(err, jobs.ErrNoConsent) {
		t.Errorf("a clone without consent: %v", err)
	}
	clone.Consent = &jobs.Consent{Version: "1", By: 7}
	c, err := requestFor(clone)
	if err != nil || c.body["reference_audio_url"] != sound.URL {
		t.Errorf("a clone with consent: %+v, %v", c, err)
	}
}

func isClass(err error, c jobs.Class) bool {
	var pe *jobs.Error
	return errors.As(err, &pe) && pe.Class == c
}

func TestARunFalCannotTakeIsRefusedBeforeTheKeyIsAskedFor(t *testing.T) {
	asked := false
	p := New(Config{QueueBase: "https://queue.invalid", Key: func(context.Context, jobs.Job) (string, error) {
		asked = true
		return testKey, nil
	}})
	for name, j := range map[string]jobs.Job{
		"a model framy has no spec for": job("nope", catalog.Image, nil, nil),
		"a setting the offer lacks":     fluxJob(map[string]any{"style": "x"}),
		"a value the offer lacks":       fluxJob(map[string]any{"aspect_ratio": "21:9"}),
		"a clip to a picture model":     job("blackforestlabs/flux-3.1", catalog.Image, nil, nil, clip),
		"an empty prompt":               func() jobs.Job { j := fluxJob(nil); j.Prompt = " "; return j }(),
		"a picture to a voice":          job("bytedance/seed-tts/v3", catalog.Speech, nil, nil, picture),
		"a link that is not https":      fluxJob(nil, jobs.Input{ContentType: "image/png", URL: "http://r2.example/a.png"}),
		"a stored voice": func() jobs.Job {
			j := job("bytedance/seed-tts/v3", catalog.Speech, nil, nil)
			j.Voice = &jobs.Voice{ID: 1}
			j.Consent = &jobs.Consent{Version: "1", By: 7}
			return j
		}(),
		"a last frame alone":           wanJob(map[string]any{"frame_images": []any{"last_frame"}}, picture),
		"more frames than files":       wanJob(map[string]any{"frame_images": []any{"first_frame", "last_frame"}}, picture),
		"references to a frames model": job("lightricks/ltx-2.5/pro", catalog.Video, nil, nil, picture),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := p.Submit(context.Background(), j)
			var pe *jobs.Error
			if !errors.As(err, &pe) || (pe.Class != jobs.Invalid && pe.Class != jobs.Storage) {
				t.Errorf("error %v", err)
			}
		})
	}
	if asked {
		t.Error("the key was asked for a run that was never sent")
	}
}

func TestARunIdCannotLeaveItsApp(t *testing.T) {
	for _, id := range []string{
		"", "req-1", "fal-ai|req-1", "fal-ai/flux|", "../x/y|req-1", "fal-ai/../x|req-1", "fal-ai/flux|../../x",
		"fal-ai/flux|req/1", "fal-ai/flux|req-1?x=1", "fal-ai//flux|req-1", "/fal-ai/flux|req-1", "fal-ai/flux|req 1",
	} {
		if _, _, err := parseRunID(id); err == nil {
			t.Errorf("%q was taken", id)
		}
	}
	endpoint, req, err := parseRunID("fal-ai/kling-video/o3/4k/text-to-video|0193f6a1-7c2e-7d4b-9a4e-1f2a3b4c5d6e")
	if err != nil || baseApp(endpoint) != "fal-ai/kling-video" || req != "0193f6a1-7c2e-7d4b-9a4e-1f2a3b4c5d6e" {
		t.Errorf("%q %q %v", endpoint, req, err)
	}
}

func TestAFailedRunEndsWithItsReason(t *testing.T) {
	for name, tc := range map[string]struct {
		status string
		result func(w http.ResponseWriter)
		class  jobs.Class
	}{
		"the status names a moderation": {
			status: `{"status":"COMPLETED","error":"Content flagged by the safety checker","error_type":"content_policy_violation"}`,
			class:  jobs.Moderation,
		},
		"the status names a runner failure": {
			status: `{"status":"COMPLETED","error":"CUDA out of memory","error_type":"internal_server_error"}`,
			class:  jobs.ProviderFailed,
		},
		"the result is a policy 422": {
			result: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				w.Write([]byte(`{"detail":[{"loc":["body","prompt"],"msg":"The content may violate our content policy.","type":"content_policy_violation"}]}`))
			},
			class: jobs.Moderation,
		},
		"the result is a validation 422": {
			result: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				w.Write([]byte(`{"detail":[{"loc":["body","image_url"],"msg":"Image too small","type":"image_too_small"}]}`))
			},
			class: jobs.Refused,
		},
		"every picture was blacked out": {
			result: func(w http.ResponseWriter) {
				w.Write([]byte(`{"images":[{"url":"https://v3.fal.media/a.png"}],"has_nsfw_concepts":[true]}`))
			},
			class: jobs.Moderation,
		},
		"no file": {
			result: func(w http.ResponseWriter) { w.Write([]byte(`{"images":[]}`)) },
			class:  jobs.ProviderFailed,
		},
		"a file on http": {
			result: func(w http.ResponseWriter) { w.Write([]byte(`{"images":[{"url":"http://v3.fal.media/a.png"}]}`)) },
			class:  jobs.ProviderFailed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			if tc.status != "" {
				f.statuses = []string{tc.status}
			}
			f.result = tc.result
			j := fluxJob(nil)
			j.ProviderJobID = "google/nano-banana-2.1|req-1"
			out, err := f.provider(Callbacks{}).Poll(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			if out.Err == nil || out.Err.Class != tc.class || len(out.Results) != 0 {
				t.Errorf("outcome %+v", out)
			}
		})
	}
}

func TestABlackedOutPictureIsLeftOutAndTheOthersKept(t *testing.T) {
	f := newFake(t)
	f.result = func(w http.ResponseWriter) {
		w.Write([]byte(`{"images":[{"url":"https://v3.fal.media/a.png"},{"url":"https://v3.fal.media/b.png"}],"has_nsfw_concepts":[true,false]}`))
	}
	j := fluxJob(nil)
	j.ProviderJobID = "google/nano-banana-2.1|req-1"
	out, err := f.provider(Callbacks{}).Poll(context.Background(), j)
	if err != nil || out.Err != nil || len(out.Results) != 1 || out.Results[0].URL != "https://v3.fal.media/b.png" || out.Lost == nil {
		t.Errorf("outcome %+v, %v", out, err)
	}
}

func TestALayeredSVGIsKeptAndItsPreviewLeftOut(t *testing.T) {
	f := newFake(t)
	f.result = func(w http.ResponseWriter) {
		w.Write([]byte(`{"svg":{"url":"https://v3.fal.media/a.svg","content_type":"image/svg+xml"},"preview_image":{"url":"https://v3.fal.media/a.png"},"usage":{}}`))
	}
	j := fluxJob(nil)
	j.ProviderJobID = "google/nano-banana-3/svg-layering|req-1"
	out, err := f.provider(Callbacks{}).Poll(context.Background(), j)
	if err != nil || out.Err != nil || len(out.Results) != 1 || out.Results[0].URL != "https://v3.fal.media/a.svg" || out.Results[0].ContentType != "image/svg+xml" {
		t.Errorf("outcome %+v, %v", out, err)
	}
}

func TestTroubleAskingIsNotTheRunsEnding(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		class  jobs.Class
		ready  bool
	}{
		"the key stopped working":       {status: 401, body: `{"detail":"Invalid key"}`, class: jobs.Key, ready: true},
		"the queue is down":             {status: 503, body: `{"detail":"busy"}`, class: jobs.Unavailable, ready: true},
		"the result is a 500":           {status: 500, body: `{"detail":"Internal Server Error"}`, class: jobs.ProviderFailed, ready: true},
		"the result is not found (yet)": {status: 404, body: `{"detail":"Not found"}`, class: "", ready: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.result = func(w http.ResponseWriter) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }
			j := fluxJob(nil)
			j.ProviderJobID = "google/nano-banana-2.1|req-1"
			out, err := f.provider(Callbacks{}).Poll(context.Background(), j)
			if err == nil || out.Ready != tc.ready || out.Err != nil {
				t.Fatalf("outcome %+v, %v", out, err)
			}
			var pe *jobs.Error
			if tc.class != "" && (!errors.As(err, &pe) || pe.Class != tc.class) {
				t.Errorf("error %v, want %s", err, tc.class)
			}
			if tc.class == "" && errors.As(err, &pe) {
				t.Errorf("error %v is a verdict", err)
			}
		})
	}
}

func TestCancelAsksTheQueueToDropTheRun(t *testing.T) {
	f := newFake(t)
	p := f.provider(Callbacks{})
	j := wanJob(nil)
	j.ProviderJobID = "alibaba/happy-wan/text-to-video|req-9"
	if err := p.Cancel(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "PUT /alibaba/happy-wan/requests/req-9/cancel" || f.auth[0] != "Key "+testKey {
		t.Errorf("call %q, %q", f.calls[0], f.auth[0])
	}
	f.cancel = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"status":"ALREADY_COMPLETED"}`))
	}
	if err := p.Cancel(context.Background(), j); !errors.Is(err, ErrFinished) {
		t.Errorf("error %v", err)
	}
	j.ProviderJobID = "../../x|req-9"
	if err := p.Cancel(context.Background(), j); !isClass(err, jobs.Internal) {
		t.Errorf("error %v", err)
	}
}

func TestASubmitThatFailsSaysWhyAndNeverTheKey(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		body      string
		class     jobs.Class
		keyStatus string
	}{
		"a key fal does not know": {401, `{"detail":"Invalid key ` + testKey + `"}`, jobs.Key, "invalid"},
		"no balance":              {403, `{"detail":"User is locked. Reason: Exhausted balance. Top up your balance at fal.ai/dashboard/billing."}`, jobs.Money, "no_credits"},
		"a forbidden model":       {403, `{"detail":"Not permitted"}`, jobs.Key, ""},
		"no payment":              {402, `{"detail":"Payment required"}`, jobs.Money, "no_credits"},
		"a policy refusal":        {422, `{"detail":[{"loc":["body","prompt"],"msg":"flagged as NSFW","type":"content_policy_violation"}]}`, jobs.Moderation, ""},
		"a bad setting":           {422, `{"detail":[{"loc":["body","num_images"],"msg":"must be at most 4","type":"less_than_equal"}]}`, jobs.Refused, ""},
		"a rate limit":            {429, `{"detail":"Too many requests"}`, jobs.RateLimited, ""},
		"a queue that is down":    {503, `<html>down</html>`, jobs.Unavailable, ""},
		"a 500":                   {500, `{"detail":"Internal Server Error"}`, jobs.ProviderFailed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.submit = func(w http.ResponseWriter) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}
			_, err := f.provider(Callbacks{}).Submit(context.Background(), fluxJob(nil))
			var pe *jobs.Error
			if !errors.As(err, &pe) || pe.Class != tc.class {
				t.Fatalf("error %v, want %s", err, tc.class)
			}
			var ks interface{ KeyStatus() string }
			if errors.As(err, &ks); ks == nil || ks.KeyStatus() != tc.keyStatus {
				t.Errorf("key status of %v", err)
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "00112233445566778899aabbccddeeff") {
				t.Errorf("the key is in %q", err)
			}
			if retry := pe.Class == jobs.RateLimited || pe.Class == jobs.Unavailable; retry != (pe.RetryAfter == 7e9) {
				t.Errorf("retry after %s", pe.RetryAfter)
			}
		})
	}
}

func TestASubmitThatReachesNobodyIsTriedAgain(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	p := New(Config{QueueBase: srv.URL, Key: func(context.Context, jobs.Job) (string, error) { return testKey, nil }})
	if _, err := p.Submit(context.Background(), fluxJob(nil)); !isClass(err, jobs.Unavailable) {
		t.Errorf("error %v", err)
	}
}

func TestATakenRequestWithNoIdIsNotSentAgain(t *testing.T) {
	f := newFake(t)
	f.submit = func(w http.ResponseWriter) { w.Write([]byte(`{"request_id":"../x"}`)) }
	if _, err := f.provider(Callbacks{}).Submit(context.Background(), fluxJob(nil)); !isClass(err, jobs.ProviderFailed) {
		t.Errorf("error %v", err)
	}
}
