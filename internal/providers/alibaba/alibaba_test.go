// SPDX-License-Identifier: Apache-2.0
package alibaba

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const testKey = "sk-sp-0123456789abcdef0123456789abcdef"

func offerOf(t *testing.T, offerID string) catalog.Offer {
	t.Helper()
	snap, _ := catalogtest.Built(t)
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == offerID {
				return of
			}
		}
	}
	t.Fatalf("offer %s not found in built catalog", offerID)
	return catalog.Offer{}
}

func newTestProvider(t *testing.T, srv *httptest.Server, region string) *Provider {
	t.Helper()
	return New(Config{
		Base: srv.URL,
		HTTP: srv.Client(),
		Key: func(context.Context, jobs.Job) (string, string, error) {
			return testKey, region, nil
		},
	})
}

func TestImageQwenAndWan(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"request_id": "req-1",
			"output": {"choices": [{"message": {"content": [{"type": "image", "image": "https://dashscope.oss-accelerate.aliyuncs.com/out.png"}]}}]},
			"usage": {"output_width": 2048, "output_height": 2048, "input_image_count": 1, "output_image_count": 1, "output_image_type": "qima_output_2k"}
		}`))
	}))
	defer srv.Close()

	p := newTestProvider(t, srv, "ap-southeast-1")
	of := offerOf(t, "alibaba:qwen-image-3.0-pro")
	sub, err := p.Submit(context.Background(), jobs.Job{
		Provider: catalog.Alibaba,
		Kind:     catalog.Image,
		OfferID:  of.ID,
		Offer:    of,
		Prompt:   "make the sky golden",
		Settings: map[string]any{"resolution": "2K", "aspect_ratio": "1:1", "n": 1, "seed": 42},
		Inputs:   []jobs.Input{{ContentType: "image/jpeg", URL: "https://r2.example/in.jpg"}},
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if gotPath != imagePath || gotAuth != "Bearer "+testKey {
		t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
	}
	params := gotBody["parameters"].(map[string]any)
	if params["size"] != "2048*2048" || params["watermark"] != false || params["seed"] != float64(42) {
		t.Errorf("params = %+v", params)
	}
	if sub.Outcome == nil || len(sub.Outcome.Results) != 1 || sub.Outcome.Results[0].URL != "https://dashscope.oss-accelerate.aliyuncs.com/out.png" {
		t.Fatalf("outcome = %+v", sub.Outcome)
	}
	wantUSD := 0.075 + 0.003
	if sub.Outcome.CostUSD == nil || math.Abs(*sub.Outcome.CostUSD-wantUSD) > 1e-9 {
		t.Errorf("cost = %v, want %v", sub.Outcome.CostUSD, wantUSD)
	}

	// Wan 2.7 with aspect_ratio=auto sends resolution keyword "2K".
	wanOf := offerOf(t, "alibaba:wan2.7-image")
	_, err = p.Submit(context.Background(), jobs.Job{
		Provider: catalog.Alibaba,
		Kind:     catalog.Image,
		OfferID:  wanOf.ID,
		Offer:    wanOf,
		Prompt:   "a blue mug",
		Settings: map[string]any{"resolution": "2K", "aspect_ratio": "auto"},
	})
	if err != nil {
		t.Fatalf("wan Submit: %v", err)
	}
	if got := gotBody["parameters"].(map[string]any)["size"]; got != "2K" {
		t.Errorf("wan auto size = %v, want 2K", got)
	}
}

func TestVideoSubmitAndPoll(t *testing.T) {
	var asyncHeader string
	var gotSubmit map[string]any
	pollStep := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == videoPath:
			asyncHeader = r.Header.Get("X-DashScope-Async")
			_ = json.NewDecoder(r.Body).Decode(&gotSubmit)
			_, _ = w.Write([]byte(`{"output":{"task_id":"task-123","task_status":"PENDING"}}`))
		case r.Method == http.MethodGet && r.URL.Path == taskPath+"task-123":
			pollStep++
			if pollStep == 1 {
				_, _ = w.Write([]byte(`{"output":{"task_id":"task-123","task_status":"RUNNING"}}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"output":{"task_id":"task-123","task_status":"SUCCEEDED","video_url":"https://dashscope.oss-accelerate.aliyuncs.com/v.mp4"},
				"usage":{"duration":5.0,"output_video_duration":5.0,"input_video_duration":3.0,"SR":720}
			}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	p := newTestProvider(t, srv, "eu-central-1")
	of := offerOf(t, "alibaba:wan3.0-video")
	j := jobs.Job{
		Provider: catalog.Alibaba,
		Kind:     catalog.Video,
		OfferID:  of.ID,
		Offer:    of,
		Prompt:   "a fox running",
		Settings: map[string]any{
			"resolution":      "720p",
			"duration":        5,
			"aspect_ratio":    "auto",
			"generate_audio":  true,
			"negative_prompt": "blurry",
			"frame_images":    []string{"first_frame"},
		},
		Inputs: []jobs.Input{{ContentType: "image/png", URL: "https://r2.example/frame.png"}},
	}
	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if asyncHeader != "enable" || sub.ProviderJobID != "task-123" {
		t.Fatalf("async=%q id=%q", asyncHeader, sub.ProviderJobID)
	}
	params := gotSubmit["parameters"].(map[string]any)
	if params["resolution"] != "720P" || params["ratio"] != "adaptive" || params["audio"] != true || params["negative_prompt"] != "blurry" {
		t.Errorf("params = %+v", params)
	}
	media := gotSubmit["input"].(map[string]any)["media"].([]any)
	if len(media) != 1 || media[0].(map[string]any)["type"] != "first_frame" {
		t.Errorf("media = %+v", media)
	}

	j.ProviderJobID = sub.ProviderJobID
	out1, err := p.Poll(context.Background(), j)
	if err != nil || !out1.Running {
		t.Fatalf("poll 1 = %+v, %v", out1, err)
	}
	out2, err := p.Poll(context.Background(), j)
	if err != nil || out2.Running || len(out2.Results) != 1 || out2.Results[0].URL != "https://dashscope.oss-accelerate.aliyuncs.com/v.mp4" {
		t.Fatalf("poll 2 = %+v, %v", out2, err)
	}
	// (5 + 3) s at 720p ($0.10/s) = $0.80.
	if out2.CostUSD == nil || math.Abs(*out2.CostUSD-0.80) > 1e-9 {
		t.Errorf("cost = %v, want 0.80", out2.CostUSD)
	}
}

func TestSpeechUpgradesOSSHTTPAndPrices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != speechPath {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"output":{"audio":{"url":"http://dashscope-result-sgp.oss-ap-southeast-1.aliyuncs.com/a.mp3"}},
			"usage":{"characters":17}
		}`))
	}))
	defer srv.Close()

	p := newTestProvider(t, srv, "ap-southeast-1")
	of := offerOf(t, "alibaba:qwen-audio-3.0-tts-plus")
	sub, err := p.Submit(context.Background(), jobs.Job{
		Provider: catalog.Alibaba,
		Kind:     catalog.Speech,
		OfferID:  of.ID,
		Offer:    of,
		Prompt:   "Hello from framy.",
		Settings: map[string]any{"voice": "longanlingxin", "response_format": "mp3", "speed": 1.1, "instructions": "warmly"},
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	wantURL := "https://dashscope-result-sgp.oss-ap-southeast-1.aliyuncs.com/a.mp3"
	if sub.Outcome == nil || len(sub.Outcome.Results) != 1 || sub.Outcome.Results[0].URL != wantURL {
		t.Fatalf("outcome = %+v", sub.Outcome)
	}
	wantUSD := 17 * 0.00002
	if sub.Outcome.CostUSD == nil || math.Abs(*sub.Outcome.CostUSD-wantUSD) > 1e-12 {
		t.Errorf("cost = %v, want %v", sub.Outcome.CostUSD, wantUSD)
	}
}

func TestErrorsAndKeyRedaction(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantClass jobs.Class
		wantKey   string
	}{
		{"401 invalid key", 401, `{"code":"InvalidApiKey","message":"Invalid API-key provided: ` + testKey + `"}`, jobs.Key, statusInvalid},
		{"402 no credits", 402, `{"code":"Arrearage","message":"Access denied, please make sure your account is in good standing."}`, jobs.Money, statusNoCredits},
		{"400 moderation", 400, `{"code":"DataInspectionFailed","message":"Input data may contain inappropriate content."}`, jobs.Moderation, ""},
		{"429 throttling", 429, `{"code":"Throttling.RateQuota","message":"Requests rate limit exceeded"}`, jobs.RateLimited, ""},
		{"503 unavailable", 503, `<html>bad gateway</html>`, jobs.Unavailable, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := statusError(tc.status, http.Header{"Retry-After": []string{"5"}}, []byte(tc.body), testKey)
			if err.Class != tc.wantClass {
				t.Errorf("class = %v, want %v", err.Class, tc.wantClass)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("error leaked key: %v", err)
			}
			var ae *APIError
			if !errors.As(err, &ae) {
				t.Fatalf("expected APIError, got %T", err.Err)
			}
			if got := ae.KeyStatus(); got != tc.wantKey {
				t.Errorf("KeyStatus = %q, want %q", got, tc.wantKey)
			}
		})
	}
}

func TestCredsResolvesRegionBase(t *testing.T) {
	p := New(Config{
		Key: func(context.Context, jobs.Job) (string, string, error) {
			return testKey, "eu-central-1", nil
		},
	})
	_, base, err := p.creds(context.Background(), jobs.Job{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if base != "https://token-plan.eu-central-1.maas.aliyuncs.com" {
		t.Errorf("base = %q", base)
	}

	// Missing region fails with jobs.Key instead of silently routing elsewhere.
	pEmpty := New(Config{
		Key: func(context.Context, jobs.Job) (string, string, error) {
			return testKey, "", nil
		},
	})
	_, _, err = pEmpty.creds(context.Background(), jobs.Job{})
	var je *jobs.Error
	if !errors.As(err, &je) || je.Class != jobs.Key {
		t.Errorf("empty region err = %v, want jobs.Key", err)
	}
}

func TestReviewEdgeCases(t *testing.T) {
	// 1K 1:4 image (512x2048 = 1.05 MP) must price as 1K ($0.04), not 2K.
	c := imageCost(modelQwenImage3Pro, &imageUsage{OutputWidth: 512, OutputHeight: 2048, OutputImageCount: 1}, 1, 0, "1K")
	if c == nil || math.Abs(*c-0.04) > 1e-9 {
		t.Errorf("1K 1:4 cost = %v, want 0.04", c)
	}

	// Wan 2.7 non-Pro 2K 21:9 must stay within 2048px cap and floor to step 32.
	if sz := imageSize(modelWan27Image, "2K", "21:9"); sz != "2048*864" {
		t.Errorf("wan2.7-image 2K 21:9 = %q, want 2048*864", sz)
	}

	// UNKNOWN video task ends as ProviderFailed instead of spinning forever.
	out := videoOutcome(taskPollAnswer{Output: struct {
		TaskID     string `json:"task_id"`
		TaskStatus string `json:"task_status"`
		VideoURL   string `json:"video_url"`
		Code       string `json:"code"`
		Message    string `json:"message"`
	}{TaskID: "t1", TaskStatus: "UNKNOWN"}}, nil, testKey)
	if out.Running || out.Err == nil || out.Err.Class != jobs.ProviderFailed {
		t.Errorf("UNKNOWN outcome = %+v", out)
	}

	// 403 "denied by policy" must map to jobs.Key, not jobs.Moderation.
	pe := statusError(403, nil, []byte(`{"code":"AccessDenied","message":"Access denied by policy"}`), testKey)
	if pe.Class != jobs.Key {
		t.Errorf("403 denied by policy class = %v, want jobs.Key", pe.Class)
	}

	// Multibyte UTF-8 truncation must preserve valid UTF-8 runes.
	long := strings.Repeat("Ж", 500)
	got := cleanMessage(long, "")
	if len([]rune(got)) != 400 || !strings.HasPrefix(got, "ЖЖЖ") {
		t.Errorf("cleanMessage runes = %d", len([]rune(got)))
	}
}
