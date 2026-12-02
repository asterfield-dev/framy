// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const testKey = "xai-Kq7vT2mWb8Rz3Lp0Xn5Yc1Hd6Fg9Js4Te2Ua7Vi"

// fake is SpaceXSI as the tests record it: one canned answer per path, and
// every request it was sent.
type fake struct {
	*httptest.Server
	mu      sync.Mutex
	answers map[string][]reply
	got     []sent
}

type reply struct {
	status int
	body   string
	header http.Header
}

type sent struct {
	method, path, auth, raw string
	body                    map[string]any
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{answers: map[string][]reply{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s := sent{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), raw: r.URL.RequestURI()}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &s.body); err != nil {
				t.Errorf("the body of %s is not JSON: %v", r.URL.Path, err)
			}
		}
		f.mu.Lock()
		f.got = append(f.got, s)
		queue := f.answers[r.Method+" "+r.URL.Path]
		var a reply
		if len(queue) > 0 {
			a = queue[0]
			if len(queue) > 1 {
				f.answers[r.Method+" "+r.URL.Path] = queue[1:]
			}
		}
		f.mu.Unlock()
		if a.status == 0 {
			t.Errorf("no answer for %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
			return
		}
		for k, v := range a.header {
			w.Header()[k] = v
		}
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(a.status)
		_, _ = w.Write([]byte(a.body))
	}))
	t.Cleanup(f.Close)
	return f
}

// on queues answers for a method and a path, given in order.
func (f *fake) on(route string, replies ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[route] = append(f.answers[route], replies...)
}

func (f *fake) last(t *testing.T) sent {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) == 0 {
		t.Fatal("nothing was sent")
	}
	return f.got[len(f.got)-1]
}

func (f *fake) provider() *Provider {
	return New(Config{
		Base: f.URL + "/v1", HTTP: f.Client(), UserAgent: "framy-test",
		Key: func(context.Context, jobs.Job) (string, error) { return testKey, nil },
	})
}

func ok(body string) reply { return reply{status: 200, body: body} }

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// offer is a SpaceXSI offer as the catalog builds it, by its id.
func offer(t *testing.T, id string) catalog.Offer {
	t.Helper()
	snap, _ := catalogtest.Built(t)
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == "xai:"+id {
				return of
			}
		}
	}
	t.Fatalf("no offer xai:%s", id)
	return catalog.Offer{}
}

func imageJob(t *testing.T, id string, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	of := offer(t, id)
	return jobs.Job{ID: 11, UserID: 7, OfferID: of.ID, Provider: catalog.XAI, Kind: catalog.Image,
		Prompt: "a red fox in fresh snow", Settings: settings, Offer: of, Inputs: inputs}
}

func videoJob(t *testing.T, id string, settings map[string]any, inputs ...jobs.Input) jobs.Job {
	j := imageJob(t, id, settings, inputs...)
	j.Kind = catalog.Video
	j.Prompt = "the fox trots through the snow"
	return j
}

func photo(n int) jobs.Input {
	return jobs.Input{ContentType: "image/jpeg", URL: "https://r2.example/in/" + strconv.Itoa(n) + "?X-Amz-Signature=abc"}
}

func clip() jobs.Input {
	return jobs.Input{ContentType: "video/mp4", URL: "https://r2.example/in/clip.mp4?X-Amz-Signature=abc"}
}

func TestImageFromWords(t *testing.T) {
	f := newFake(t)
	b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
	f.on("POST /v1/images/generations", ok(`{"data":[{"b64_json":"`+b64+`","mime_type":"image/png"},{"b64_json":"`+b64+`","mime_type":"image/png"}],"usage":{"cost_in_usd_ticks":1000000000}}`))
	j := imageJob(t, "grok-imagine-image-2.0", map[string]any{"resolution": "1.5K", "quality": "low", "aspect_ratio": "21:9", "n": float64(2)})
	sub, err := f.provider().Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || len(out.Results) != 2 {
		t.Fatalf("outcome = %+v", out)
	}
	if r := out.Results[0]; r.ContentType != "image/png" || len(r.Data) == 0 || r.URL != "" {
		t.Errorf("result = %s, %d bytes, %q", r.ContentType, len(r.Data), r.URL)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.1 {
		t.Errorf("cost = %v", out.CostUSD)
	}
	s := f.last(t)
	if s.auth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", s.auth)
	}
	if strings.Contains(s.raw, testKey) {
		t.Error("the key is in the URL")
	}
	want := map[string]any{
		"model": "grok-imagine-image-2.0", "prompt": "a red fox in fresh snow", "response_format": "b64_json",
		"resolution": "1.5k", "quality": "low", "aspect_ratio": "21:9", "n": float64(2), "user": jobs.SafetyID(7),
	}
	if !same(s.body, want) {
		t.Errorf("body = %v\nwant %v", s.body, want)
	}
}

func TestImageEdits(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
	answer := ok(`{"data":[{"b64_json":"` + b64 + `"}],"usage":{"cost_in_usd_ticks":"700000000"}}`)

	t.Run("one picture goes as image", func(t *testing.T) {
		f := newFake(t)
		f.on("POST /v1/images/edits", answer)
		sub, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil, photo(0)))
		if err != nil || sub.Outcome.Err != nil {
			t.Fatal(err, sub.Outcome)
		}
		if c := sub.Outcome.CostUSD; c == nil || *c != 0.07 {
			t.Errorf("cost = %v", c)
		}
		s := f.last(t)
		if !same(s.body["image"], map[string]any{"url": photo(0).URL}) || s.body["images"] != nil {
			t.Errorf("body = %v", s.body)
		}
	})
	t.Run("several go as images", func(t *testing.T) {
		f := newFake(t)
		f.on("POST /v1/images/edits", answer)
		in := []jobs.Input{photo(0), photo(1), photo(2), photo(3), photo(4)}
		if _, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil, in...)); err != nil {
			t.Fatal(err)
		}
		s := f.last(t)
		list, _ := s.body["images"].([]any)
		if len(list) != 5 || s.body["image"] != nil || !same(list[4], map[string]any{"url": photo(4).URL}) {
			t.Errorf("body = %v", s.body)
		}
	})
	t.Run("more than the model takes is not sent", func(t *testing.T) {
		f := newFake(t)
		in := []jobs.Input{photo(0), photo(1), photo(2), photo(3)}
		_, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image", nil, in...))
		assertClass(t, err, jobs.Invalid)
	})
	t.Run("a GIF is not sent", func(t *testing.T) {
		f := newFake(t)
		_, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil, jobs.Input{ContentType: "image/gif", URL: "https://r2.example/a.gif"}))
		assertClass(t, err, jobs.Invalid)
	})
}

// A picture moderation withheld is billed; the others are kept.
func TestImageModeration(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
	f := newFake(t)
	f.on("POST /v1/images/generations",
		ok(`{"data":[{"b64_json":"","respect_moderation":false}],"usage":{"cost_in_usd_ticks":400000000}}`),
		ok(`{"data":[{"b64_json":"`+b64+`","respect_moderation":true},{"b64_json":"","respect_moderation":false}],"usage":{"cost_in_usd_ticks":800000000}}`),
	)
	p := f.provider()
	sub, err := p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if o := sub.Outcome; o.Err == nil || o.Err.Class != jobs.Moderation || o.CostUSD == nil || *o.CostUSD != 0.04 {
		t.Errorf("all withheld: %+v", o)
	}
	sub, err = p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", map[string]any{"n": 2}))
	if err != nil {
		t.Fatal(err)
	}
	if o := sub.Outcome; o.Err != nil || len(o.Results) != 1 || o.Lost == nil || *o.CostUSD != 0.08 {
		t.Errorf("one withheld: %+v", o)
	}
}

func TestVideoStartsAndIsPolled(t *testing.T) {
	f := newFake(t)
	f.on("POST /v1/videos/generations", ok(`{"request_id":"d97415a1-5796-b7ec-379b-4e6819e08fdf"}`))
	f.on("GET /v1/videos/d97415a1-5796-b7ec-379b-4e6819e08fdf",
		reply{status: 202, body: `{"status":"pending","progress":40}`},
		ok(`{"status":"pending","progress":90}`),
		ok(`{"status":"done","model":"grok-imagine-video-1.5","video":{"url":"https://vidgen.x.ai/abc/video.mp4","duration":8,"respect_moderation":true},"usage":{"cost_in_usd_ticks":11200000000}}`),
	)
	p := f.provider()
	j := videoJob(t, "grok-imagine-video-1.5", map[string]any{"duration": float64(8), "resolution": "720p", "aspect_ratio": "9:16", "generate_audio": false})
	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ProviderJobID != "d97415a1-5796-b7ec-379b-4e6819e08fdf" || sub.Outcome != nil {
		t.Fatalf("submission = %+v", sub)
	}
	want := map[string]any{
		"model": "grok-imagine-video-1.5", "prompt": "the fox trots through the snow", "user": jobs.SafetyID(7),
		"duration": float64(8), "resolution": "720p", "aspect_ratio": "9:16", "generate_audio": false,
	}
	if s := f.last(t); !same(s.body, want) {
		t.Errorf("body = %v\nwant %v", s.body, want)
	}

	j.ProviderJobID = sub.ProviderJobID
	for range 2 {
		out, err := p.Poll(context.Background(), j)
		if err != nil || !out.Running {
			t.Fatalf("pending: %+v, %v", out, err)
		}
	}
	out, err := p.Poll(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if out.Running || out.Err != nil || len(out.Results) != 1 {
		t.Fatalf("done: %+v", out)
	}
	if r := out.Results[0]; r.URL != "https://vidgen.x.ai/abc/video.mp4" || r.ContentType != "video/mp4" || r.Data != nil {
		t.Errorf("result = %+v", r)
	}
	if out.CostUSD == nil || *out.CostUSD != 1.12 {
		t.Errorf("cost = %v", out.CostUSD)
	}
	s := f.last(t)
	if s.method != http.MethodGet || s.auth != "Bearer "+testKey {
		t.Errorf("poll = %s, %q", s.method, s.auth)
	}
}

func TestVideoInputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		id       string
		settings map[string]any
		inputs   []jobs.Input
		want     map[string]any
		path     string
	}{
		{
			name: "a first frame", id: "grok-imagine-video-1.5-lite",
			settings: map[string]any{"frame_images": []any{"first_frame"}},
			inputs:   []jobs.Input{photo(0)},
			want:     map[string]any{"image": map[string]any{"url": photo(0).URL}},
		},
		{
			name: "a first and a last frame", id: "grok-imagine-video-1.5",
			settings: map[string]any{"frame_images": []any{"first_frame", "last_frame"}, "resolution": "720p"},
			inputs:   []jobs.Input{photo(0), photo(1)},
			want:     map[string]any{"image": map[string]any{"url": photo(0).URL}, "last_frame": map[string]any{"url": photo(1).URL}},
		},
		{
			name: "a last frame alone", id: "grok-imagine-video-1.5",
			settings: map[string]any{"frame_images": []any{"last_frame"}},
			inputs:   []jobs.Input{photo(0)},
			want:     map[string]any{"last_frame": map[string]any{"url": photo(0).URL}},
		},
		{
			name: "references", id: "grok-imagine-video",
			inputs: []jobs.Input{photo(0), photo(1)},
			want:   map[string]any{"reference_images": []any{map[string]any{"url": photo(0).URL}, map[string]any{"url": photo(1).URL}}},
		},
		{
			name: "a first frame, keyframes and a reference", id: "grok-imagine-video-1.5",
			settings: map[string]any{"frame_images": []any{"first_frame"}, "keyframes": []any{float64(2), 4.0 / 3}, "duration": float64(6)},
			inputs:   []jobs.Input{photo(0), photo(1), photo(2), photo(3)},
			want: map[string]any{
				"image": map[string]any{"url": photo(0).URL},
				"keyframes": []any{
					map[string]any{"image": map[string]any{"url": photo(1).URL}, "timestamp_s": float64(2)},
					map[string]any{"image": map[string]any{"url": photo(2).URL}, "timestamp_s": 4.0 / 3},
				},
				"reference_images": []any{map[string]any{"url": photo(3).URL}},
				"duration":         float64(6),
			},
		},
		{
			name: "an edit", id: "grok-imagine-video/edits", path: "/v1/videos/edits",
			inputs: []jobs.Input{clip()},
			want:   map[string]any{"model": "grok-imagine-video", "video": map[string]any{"url": clip().URL}, "user": jobs.SafetyID(7), "duration": nil},
		},
		{
			name: "an extension", id: "grok-imagine-video/extensions", path: "/v1/videos/extensions",
			settings: map[string]any{"duration": float64(4)},
			inputs:   []jobs.Input{clip()},
			want:     map[string]any{"model": "grok-imagine-video", "video": map[string]any{"url": clip().URL}, "duration": float64(4), "user": nil},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			path := tc.path
			if path == "" {
				path = "/v1/videos/generations"
			}
			f.on("POST "+path, ok(`{"request_id":"r1"}`))
			sub, err := f.provider().Submit(context.Background(), videoJob(t, tc.id, tc.settings, tc.inputs...))
			if err != nil {
				t.Fatal(err)
			}
			if sub.ProviderJobID != "r1" {
				t.Errorf("id = %q", sub.ProviderJobID)
			}
			s := f.last(t)
			for k, v := range tc.want {
				if v == nil {
					if _, has := s.body[k]; has {
						t.Errorf("%s was sent: %v", k, s.body[k])
					}
					continue
				}
				if !same(s.body[k], v) {
					t.Errorf("%s = %v, want %v", k, s.body[k], v)
				}
			}
		})
	}
}

// A run framy can tell would fail is refused before the key is asked for.
func TestVideoRefusedBeforeItIsSent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		id       string
		settings map[string]any
		inputs   []jobs.Input
	}{
		{"1080p with references", "grok-imagine-video-1.5", map[string]any{"resolution": "1080p"}, []jobs.Input{photo(0)}},
		{"1080p with a last frame", "grok-imagine-video-1.5", map[string]any{"resolution": "1080p", "frame_images": []any{"first_frame", "last_frame"}}, []jobs.Input{photo(0), photo(1)}},
		{"a last frame on Lite", "grok-imagine-video-1.5-lite", map[string]any{"frame_images": []any{"last_frame"}}, []jobs.Input{photo(0)}},
		{"keyframes on Lite", "grok-imagine-video-1.5-lite", map[string]any{"keyframes": []any{1.0}}, []jobs.Input{photo(0)}},
		{"a keyframe off the grid", "grok-imagine-video-1.5", map[string]any{"keyframes": []any{1.5}, "duration": 6}, []jobs.Input{photo(0)}},
		{"a keyframe at the end", "grok-imagine-video-1.5", map[string]any{"keyframes": []any{6.0}, "duration": 6}, []jobs.Input{photo(0)}},
		{"five keyframes", "grok-imagine-video-1.5", map[string]any{"keyframes": []any{1.0, 2.0, 3.0, 4.0, 5.0}}, []jobs.Input{photo(0), photo(1), photo(2), photo(3), photo(4)}},
		{"a first frame and references on 1.0", "grok-imagine-video", map[string]any{"frame_images": []any{"first_frame"}}, []jobs.Input{photo(0), photo(1)}},
		{"references on Lite", "grok-imagine-video-1.5-lite", nil, []jobs.Input{photo(0)}},
		{"1080p on 1.0", "grok-imagine-video", map[string]any{"resolution": "1080p"}, nil},
		{"an edit of a QuickTime", "grok-imagine-video/edits", nil, []jobs.Input{{ContentType: "video/quicktime", URL: "https://r2.example/a.mov"}}},
		{"an edit of two clips", "grok-imagine-video/edits", nil, []jobs.Input{clip(), clip()}},
		{"an edit with a length", "grok-imagine-video/edits", map[string]any{"duration": 5}, []jobs.Input{clip()}},
		{"an extension of 12 s", "grok-imagine-video/extensions", map[string]any{"duration": 12}, []jobs.Input{clip()}},
		{"a setting the catalog lacks", "grok-imagine-video-1.5", map[string]any{"seed": 3}, nil},
		{"a link that is not https", "grok-imagine-video-1.5", map[string]any{"frame_images": []any{"first_frame"}}, []jobs.Input{{ContentType: "image/jpeg", URL: "http://r2.example/a.jpg"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := false
			p := New(Config{Base: "http://127.0.0.1:1/v1", Key: func(context.Context, jobs.Job) (string, error) {
				asked = true
				return testKey, nil
			}})
			_, err := p.Submit(context.Background(), videoJob(t, tc.id, tc.settings, tc.inputs...))
			assertClass(t, err, jobs.Invalid)
			if asked {
				t.Error("the key was asked for")
			}
		})
	}
}

func TestVideoEnds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  string
		class jobs.Class
		cost  *float64
	}{
		{"moderation withheld it", `{"status":"done","video":{"url":"","respect_moderation":false},"usage":{"cost_in_usd_ticks":5000000000}}`, jobs.Moderation, ptr(0.5)},
		{"done with no link", `{"status":"done","video":{"url":""},"usage":{"cost_in_usd_ticks":5000000000}}`, jobs.ProviderFailed, ptr(0.5)},
		{"done with a link that is not https", `{"status":"done","video":{"url":"http://vidgen.x.ai/a.mp4"}}`, jobs.ProviderFailed, nil},
		{"failed for an argument", `{"status":"failed","error":{"code":"invalid_argument","message":"Image could not be decoded."}}`, jobs.Refused, nil},
		{"failed for moderation", `{"status":"failed","error":{"code":"invalid_argument","message":"The request was rejected by content moderation."},"usage":{"cost_in_usd_ticks":1000000000}}`, jobs.Moderation, ptr(0.1)},
		{"failed for a precondition", `{"status":"failed","error":{"code":"failed_precondition","message":"last_frame is not supported for this model."}}`, jobs.Refused, nil},
		{"failed for permission", `{"status":"failed","error":{"code":"permission_denied","message":"The API key does not have access to this model."}}`, jobs.Key, nil},
		{"failed for credits", `{"status":"failed","error":{"code":"permission_denied","message":"Your team has either used all available credits or reached its monthly spending limit."}}`, jobs.Money, nil},
		{"failed for load", `{"status":"failed","error":{"code":"service_unavailable","message":"The service is overloaded."}}`, jobs.ProviderFailed, nil},
		{"failed inside", `{"status":"failed","error":{"code":"internal_error","message":"Internal error."}}`, jobs.ProviderFailed, nil},
		{"failed with no error", `{"status":"failed"}`, jobs.ProviderFailed, nil},
		{"expired", `{"status":"expired"}`, jobs.Timeout, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on("GET /v1/videos/r1", ok(tc.body))
			j := videoJob(t, "grok-imagine-video-1.5", nil)
			j.ProviderJobID = "r1"
			out, err := f.provider().Poll(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			if out.Running || len(out.Results) != 0 || out.Err == nil || out.Err.Class != tc.class {
				t.Fatalf("outcome = %+v", out)
			}
			switch {
			case tc.cost == nil && out.CostUSD != nil:
				t.Errorf("cost = %v", *out.CostUSD)
			case tc.cost != nil && (out.CostUSD == nil || *out.CostUSD != *tc.cost):
				t.Errorf("cost = %v, want %v", out.CostUSD, *tc.cost)
			}
			if strings.Contains(out.Err.Error(), "vidgen") {
				t.Errorf("the error carries the link: %v", out.Err)
			}
		})
	}
}

// A poll that gets no verdict asks again: the run may be paid and
// finishing.
func TestPollAsksAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		class  jobs.Class // "" for a plain error
	}{
		{"not found", 404, `{"code":"not-found","error":"Request not found"}`, ""},
		{"a 400", 400, `{"code":"invalid-argument","error":"Bad request id"}`, ""},
		{"a revoked key", 401, `{"code":"unauthenticated","error":"Invalid credentials"}`, jobs.Key},
		{"a rate", 429, `{"code":"resource-exhausted","error":"Too many requests"}`, jobs.RateLimited},
		{"down", 503, ``, jobs.Unavailable},
		{"not JSON", 200, `<html>`, jobs.ProviderFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on("GET /v1/videos/r1", reply{status: tc.status, body: tc.body})
			j := videoJob(t, "grok-imagine-video-1.5", nil)
			j.ProviderJobID = "r1"
			out, err := f.provider().Poll(context.Background(), j)
			if err == nil || out.Err != nil || len(out.Results) > 0 {
				t.Fatalf("outcome = %+v, err = %v", out, err)
			}
			var pe *jobs.Error
			switch {
			case tc.class == "" && errors.As(err, &pe):
				t.Errorf("a verdict: %v", err)
			case tc.class != "" && (!errors.As(err, &pe) || pe.Class != tc.class):
				t.Errorf("err = %v, want %s", err, tc.class)
			}
		})
	}
	// An unknown status is a run still going.
	f := newFake(t)
	f.on("GET /v1/videos/r1", ok(`{"status":"queued"}`))
	j := videoJob(t, "grok-imagine-video-1.5", nil)
	j.ProviderJobID = "r1"
	if out, err := f.provider().Poll(context.Background(), j); err != nil || !out.Running {
		t.Errorf("unknown status: %+v, %v", out, err)
	}
	// An id that does not fit a path is not asked about.
	j.ProviderJobID = "../key"
	if _, err := f.provider().Poll(context.Background(), j); err == nil {
		t.Error("a bad id was asked about")
	}
}

func TestVideoAnswerWithoutAnID(t *testing.T) {
	f := newFake(t)
	f.on("POST /v1/videos/generations", ok(`{"status":"pending"}`))
	_, err := f.provider().Submit(context.Background(), videoJob(t, "grok-imagine-video-1.5", nil))
	// Likely paid: never sent again.
	assertClass(t, err, jobs.ProviderFailed)
}

// The cost is SpaceXSI's ticks, 10^10 to the dollar, as exact as a float
// holds the decimal: the same float strconv reads the decimal as.
func TestCostFromTicks(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`400000000`, "0.04"},
		{`"400000000"`, "0.04"},
		{`700000000`, "0.07"},
		{`11200000000`, "1.12"},
		{`37500000000`, "3.75"},
		{`1`, "0.0000000001"},
		{`3333333333`, "0.3333333333"},
		{`123456789012345`, "12345.6789012345"},
		{`0`, "0"},
	} {
		var u usage
		if err := json.Unmarshal([]byte(`{"cost_in_usd_ticks":`+tc.raw+`}`), &u); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		want, _ := strconv.ParseFloat(tc.want, 64)
		if got := u.cost(); got == nil || *got != want {
			t.Errorf("%s ticks: %v, want %s", tc.raw, got, tc.want)
		}
	}
	// A figure that is not a count of ticks is no figure, and no error.
	for _, raw := range []string{`-5`, `"abc"`, `"-5"`, `""`, `1.5`, `4e8`, `4E8`, `"1.5"`, `true`, `[1]`, `{}`, `null`, `99999999999999999999`} {
		var u usage
		if err := json.Unmarshal([]byte(`{"cost_in_usd_ticks":`+raw+`}`), &u); err != nil {
			t.Errorf("%s fails the reply: %v", raw, err)
		}
		if c := u.cost(); c != nil {
			t.Errorf("%s has a cost: %v", raw, *c)
		}
	}
	var none *usage
	if none.cost() != nil {
		t.Error("no usage has a cost")
	}
	if (&usage{}).cost() != nil {
		t.Error("usage with no ticks has a cost")
	}
}

// Every answer that is not a 2xx, as the classes and the key statuses read
// it.
func TestStatusErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		class  jobs.Class
		key    string
		retry  time.Duration
		header http.Header
	}{
		{"no key", 401, `{"code":"unauthenticated:no-credentials","error":"No credentials presented."}`, jobs.Key, "invalid", 0, nil},
		{"a wrong key", 400, `{"code":"invalid-argument","error":"Incorrect API key provided: xai-Kq7v***Vi. You can obtain an API key from https://console.x.ai."}`, jobs.Key, "invalid", 0, nil},
		{"a blocked key", 403, `{"code":"permission-denied","error":"Your API key or team is blocked."}`, jobs.Key, "invalid", 0, nil},
		{"a key kept from the model", 403, `{"code":"permission-denied","error":"The caller does not have permission to execute the specified operation."}`, jobs.Key, "", 0, nil},
		{"no credits yet", 403, `{"code":"permission-denied","error":"Your newly created team doesn't have any credits yet. You can purchase credits on https://console.x.ai."}`, jobs.Money, "no_credits", 0, nil},
		{"the spending limit", 429, `{"code":"resource-exhausted","error":"Your team has either used all available credits or reached its monthly spending limit."}`, jobs.Money, "no_credits", 0, nil},
		{"a 402", 402, `{"error":"Payment required"}`, jobs.Money, "no_credits", 0, nil},
		{"a rate", 429, `{"code":"resource-exhausted","error":"Too many requests"}`, jobs.RateLimited, "", 7 * time.Second, http.Header{"Retry-After": {"7"}}},
		{"a region", 403, `{"error":"This service is not available in your region."}`, jobs.Region, "", 0, nil},
		{"a model it does not know", 404, `{"code":"not-found","error":"The model grok-imagine-video-9 does not exist."}`, jobs.Refused, "", 0, nil},
		{"a setting", 400, `{"code":"invalid-argument","error":"Invalid aspect_ratio."}`, jobs.Refused, "", 0, nil},
		{"a prompt moderation stopped", 400, `{"code":"invalid-argument","error":"Generated image rejected by content moderation."}`, jobs.Moderation, "", 0, nil},
		{"an OpenAI-shaped error", 422, `{"error":{"message":"duration must be between 1 and 15","code":"invalid_request"}}`, jobs.Refused, "", 0, nil},
		{"busy", 503, `{"code":"unavailable","error":"Service temporarily unavailable"}`, jobs.Unavailable, "", 0, nil},
		{"Cloudflare could not reach it", 522, `<html>`, jobs.Unavailable, "", 0, nil},
		{"Cloudflare gave up", 524, `<html>`, jobs.Timeout, "", 0, nil},
		{"a gateway timeout", 504, ``, jobs.Timeout, "", 0, nil},
		{"an internal error", 500, `{"code":"internal","error":"Internal error"}`, jobs.ProviderFailed, "", 0, nil},
		{"a bad gateway", 502, ``, jobs.ProviderFailed, "", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on("POST /v1/images/generations", reply{status: tc.status, body: tc.body, header: tc.header})
			_, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
			var pe *jobs.Error
			if !errors.As(err, &pe) || pe.Class != tc.class {
				t.Fatalf("err = %v, want %s", err, tc.class)
			}
			var hint interface{ KeyStatus() string }
			got := ""
			if errors.As(err, &hint) {
				got = hint.KeyStatus()
			}
			if got != tc.key {
				t.Errorf("key status = %q, want %q", got, tc.key)
			}
			if pe.RetryAfter != tc.retry {
				t.Errorf("retry after = %v", pe.RetryAfter)
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "xai-Kq7v") {
				t.Errorf("the error carries the key: %v", err)
			}
		})
	}
}

// What SpaceXSI says reaches the person in its words, with any key cut out;
// a page that is not SpaceXSI's says nothing.
func TestSaid(t *testing.T) {
	pe := statusError(400, http.Header{}, []byte(`{"code":"invalid-argument","error":"Incorrect API key provided: `+testKey+`."}`), testKey)
	if got := pe.Said(); got != "Incorrect API key provided: <key>." {
		t.Errorf("said = %q", got)
	}
	if got := statusError(524, http.Header{}, []byte(`<html>`), testKey).Said(); got != "" {
		t.Errorf("said = %q", got)
	}
}

func TestUnreachable(t *testing.T) {
	f := newFake(t)
	p := f.provider()
	f.Close()
	_, err := p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
	assertClass(t, err, jobs.Unavailable)
}

func TestNoKey(t *testing.T) {
	p := New(Config{Base: "http://127.0.0.1:1/v1"})
	_, err := p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
	assertClass(t, err, jobs.Key)
	p = New(Config{Base: "http://127.0.0.1:1/v1", Key: func(context.Context, jobs.Job) (string, error) {
		return "", &jobs.Error{Class: jobs.Key, Err: errors.New("no connection")}
	}})
	_, err = p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
	assertClass(t, err, jobs.Key)
	p = New(Config{Base: "http://127.0.0.1:1/v1", Key: func(context.Context, jobs.Job) (string, error) {
		return "", errors.New("the database is away")
	}})
	_, err = p.Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
	assertClass(t, err, jobs.Internal)
}

func assertClass(t *testing.T, err error, want jobs.Class) {
	t.Helper()
	var pe *jobs.Error
	if !errors.As(err, &pe) || pe.Class != want {
		t.Fatalf("err = %v, want class %s", err, want)
	}
}

func ptr(f float64) *float64 { return &f }

// A figure of cost that cannot be read does not lose a result already paid
// for: the reply is read, the cost is left unknown, and the run keeps its
// estimate.
func TestUnreadableCostKeepsTheResult(t *testing.T) {
	for _, raw := range []string{`1.5`, `4e8`, `-400000000`, `"many"`} {
		t.Run("image "+raw, func(t *testing.T) {
			f := newFake(t)
			b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
			f.on("POST /v1/images/generations", ok(`{"data":[{"b64_json":"`+b64+`","mime_type":"image/png"}],"usage":{"cost_in_usd_ticks":`+raw+`}}`))
			sub, err := f.provider().Submit(context.Background(), imageJob(t, "grok-imagine-image-2.0", nil))
			if err != nil {
				t.Fatal(err)
			}
			out := sub.Outcome
			if out == nil || out.Err != nil || len(out.Results) != 1 {
				t.Fatalf("outcome = %+v", out)
			}
			if out.CostUSD != nil {
				t.Errorf("cost = %v", *out.CostUSD)
			}
		})
		t.Run("video "+raw, func(t *testing.T) {
			f := newFake(t)
			f.on("GET /v1/videos/r1", ok(`{"status":"done","video":{"url":"https://vidgen.x.ai/abc/video.mp4","duration":8,"respect_moderation":true},"usage":{"cost_in_usd_ticks":`+raw+`}}`))
			j := videoJob(t, "grok-imagine-video-1.5", nil)
			j.ProviderJobID = "r1"
			out, err := f.provider().Poll(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			if out.Running || out.Err != nil || len(out.Results) != 1 {
				t.Fatalf("outcome = %+v", out)
			}
			if out.CostUSD != nil {
				t.Errorf("cost = %v", *out.CostUSD)
			}
		})
	}
}

// Quality is never auto: a job that names none goes at medium, which the
// estimate shows, and one that names low keeps low. A model with no quality
// is sent none.
func TestImageQualityIsNeverAuto(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
	answer := ok(`{"data":[{"b64_json":"` + b64 + `"}],"usage":{"cost_in_usd_ticks":600000000}}`)
	for _, tc := range []struct {
		name     string
		id       string
		settings map[string]any
		inputs   []jobs.Input
		path     string
		want     any
	}{
		{"words, none chosen", "grok-imagine-image-2.0", nil, nil, "POST /v1/images/generations", "medium"},
		{"an edit, none chosen", "grok-imagine-image-2.0", nil, []jobs.Input{photo(0)}, "POST /v1/images/edits", "medium"},
		{"a nil choice", "grok-imagine-image-2.0", map[string]any{"quality": nil}, nil, "POST /v1/images/generations", "medium"},
		{"low chosen", "grok-imagine-image-2.0", map[string]any{"quality": "low"}, nil, "POST /v1/images/generations", "low"},
		{"image 1.0 has none", "grok-imagine-image", nil, nil, "POST /v1/images/generations", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on(tc.path, answer)
			if _, err := f.provider().Submit(context.Background(), imageJob(t, tc.id, tc.settings, tc.inputs...)); err != nil {
				t.Fatal(err)
			}
			if got := f.last(t).body["quality"]; got != tc.want {
				t.Errorf("quality = %v, want %v", got, tc.want)
			}
		})
	}
}
