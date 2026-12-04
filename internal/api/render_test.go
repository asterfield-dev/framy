// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/price"
)

func TestAnErrorIsShownWhenItWasWrittenForPeople(t *testing.T) {
	for _, c := range []struct {
		class jobs.Class
		msg   string
		want  string
	}{
		{jobs.Moderation, "moderation: the provider refused the prompt (violence)", "moderation: the provider refused the prompt (violence)"},
		{jobs.Key, "the person has no OpenAI key", "the person has no OpenAI key"},
		{jobs.Storage, "fetch the result from files.example: 502", "fetch the result from files.example: 502"},
		// A Go error from inside framy may name a table or a path.
		{jobs.Internal, `insert into "job": relation does not exist`, ""},
		{jobs.DraftExpired, "anything", ""},
		{jobs.Class("a class from the future"), "anything", ""},
		// A link may open a person's file to whoever holds it.
		{jobs.Refused, "cannot fetch https://r2.example/u/1/in/a.jpg?X-Amz-Signature=abc&X-Amz-Expires=900 for the run", "cannot fetch <link> for the run"},
		{jobs.ProviderFailed, "   padded   ", "padded"},
		// A real person in an input, in the provider's words.
		{jobs.Faces, "The request failed because the input video 'content[1]' may contain real person.", "The request failed because the input video 'content[1]' may contain real person."},
		// The provider refused the sound the model made, in its words.
		{jobs.Sound, "The request failed because the output audio may be related to copyright restrictions", "The request failed because the output audio may be related to copyright restrictions"},
		// framy's own words on a run it did not send.
		{jobs.Invalid, "invalid_request: fast is not a setting of openrouter:alibaba/wan-3.0", "invalid_request: fast is not a setting of openrouter:alibaba/wan-3.0"},
	} {
		if got := publicMessage(c.class, c.msg); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.class, c.msg, got, c.want)
		}
	}
	long := publicMessage(jobs.ProviderFailed, strings.Repeat("я", 1000))
	if n := len([]rune(long)); n > maxMessage+3 {
		t.Errorf("%d characters", n)
	}
}

func TestAJobShowsItsErrorAndItsRetry(t *testing.T) {
	r := newRig(t)
	at := time.Date(2026, 10, 27, 12, 5, 0, 0, time.UTC)
	st := queuedState(7)
	st.ErrorClass, st.Error, st.RetryAt = jobs.Unavailable, "unavailable: 503", &at
	r.data.set(alice, st)
	m := jsonOf(t, r.do(alice, "GET", "/api/jobs/7", nil))
	e := m["error"].(map[string]any)
	if m["status"] != "queued" || e["class"] != "unavailable" || e["message"] != "unavailable: 503" || m["retry_at"] != "2026-10-27T12:05:00Z" {
		t.Errorf("%v", m)
	}
	failed := State{ID: 8, Status: jobs.Failed, Kind: "image", ErrorClass: jobs.Internal, Error: "pq: secret detail"}
	r.data.set(alice, failed)
	m = jsonOf(t, r.do(alice, "GET", "/api/jobs/8", nil))
	if e := m["error"].(map[string]any); e["class"] != "internal" || e["message"] != nil {
		t.Errorf("%v", e)
	}
}

// S3 Pro's free requests spent for the day: the job says so and names S2.1
// Pro, the paid model of the same voices and settings, with the price of
// the same text on it, per UTF-8 byte (a Cyrillic letter is two).
func TestAFreeVoiceOverTheDailyLimitNamesItsPaidTwin(t *testing.T) {
	r := newRig(t)
	r.store.offers = map[string]catalog.Model{}
	for _, m := range fixtureCatalog(t) {
		r.store.offers[m.Offers[0].ID] = m
	}
	text := "Привет, мир"
	st := State{ID: 9, Status: jobs.Failed, Kind: catalog.Speech, Offer: "openrouter:fish-audio/s3-pro", Model: "fish-audio/s3-pro",
		Prompt: text, Settings: map[string]any{"voice": "e58b0d7efca34eb38d5c4985e378abcb"}, ErrorClass: jobs.FreeDaily,
		Error: "Rate limit exceeded: free-models-per-day.", Said: true}
	r.data.set(alice, st)
	m := jsonOf(t, r.do(alice, "GET", "/api/jobs/9", nil))
	e := m["error"].(map[string]any)
	in, _ := e["instead"].(map[string]any)
	if e["class"] != "free_daily" || e["from_provider"] != true || in == nil || in["model"] != "fish-audio/s2.1-pro" || in["offer"] != "openrouter:fish-audio/s2.1-pro" {
		t.Fatalf("%v", e)
	}
	est := in["estimate"].(map[string]any)
	models, _ := r.store.Catalog(context.Background())
	twin, _ := InsteadOf(models, st)
	if want := price.Of(twin.Model, twin.Offer, price.Request{Prompt: text, Settings: st.Settings}); est["usd"] != want.USD || want.USD <= 0 || est["label"] == "" {
		t.Errorf("estimate %v, want %v", est, want.USD)
	}

	// A model with no paid twin, and a twin the catalog does not show, name none.
	for _, model := range []string{"fish-audio/s2.1-pro", "google/gemini-3.8-flash-tts"} {
		other := st
		other.Model, other.Offer = model, "openrouter:"+model
		if _, ok := InsteadOf(models, other); ok {
			t.Errorf("%s has a paid twin", model)
		}
	}
	hidden := slices.Clone(models)
	for i := range hidden {
		if hidden[i].ID == "fish-audio/s2.1-pro" {
			hidden[i].Hidden = "gone"
		}
	}
	if _, ok := InsteadOf(hidden, st); ok {
		t.Error("a hidden twin is offered")
	}
}

func TestAResultWithoutAStoreHasNoLink(t *testing.T) {
	r := newRig(t, func(o *rigOptions) { o.cfg = func(c *Config) { c.Links = nil } })
	r.data.set(alice, doneState(7))
	m := jsonOf(t, r.do(alice, "GET", "/api/jobs/7", nil))
	res := m["results"].([]any)[0].(map[string]any)
	if _, ok := res["url"]; ok || res["id"] != float64(70) {
		t.Errorf("%v", res)
	}
	if _, ok := res["download"]; ok {
		t.Errorf("%v", res)
	}
}

// Each result of a job saves under the job's id and its place among the
// results, with the extension of its type; an input is not saved.
func TestResultsSaveAsFilesOfTheJob(t *testing.T) {
	r := newRig(t)
	r.data.set(alice, State{ID: 9, Status: jobs.Done, Kind: catalog.Video,
		Inputs:  []Result{{ID: 80, ContentType: "image/jpeg"}},
		Results: []Result{{ID: 90, ContentType: "image/webp"}, {ID: 91, ContentType: "video/mp4"}}})
	m := jsonOf(t, r.do(alice, "GET", "/api/jobs/9", nil))
	if in := m["inputs"].([]any)[0].(map[string]any); in["url"] == nil || in["download"] != nil {
		t.Errorf("input %v", in)
	}
	res := m["results"].([]any)
	for i, want := range []string{"framy-9-1.webp", "framy-9-2.mp4"} {
		if got, _ := res[i].(map[string]any)["download"].(string); !strings.HasSuffix(got, "&save="+want) {
			t.Errorf("result %d saves as %q, want %s", i, got, want)
		}
	}
}

// A continuation shows the clip joined to it beside its own video, saved as
// the job's joined clip; a job without one has no field.
func TestAContinuationShowsItsJoinedClip(t *testing.T) {
	r := newRig(t)
	r.data.set(alice, State{ID: 9, Status: jobs.Done, Kind: catalog.Video,
		Results: []Result{{ID: 91, ContentType: "video/mp4", Seconds: 5}},
		Joined:  &Result{ID: 93, ContentType: "video/mp4", Seconds: 9.96, Width: 1280, Height: 720, Segments: []float64{0, 5}}})
	m := jsonOf(t, r.do(alice, "GET", "/api/jobs/9", nil))
	if res := m["results"].([]any); len(res) != 1 || res[0].(map[string]any)["id"] != float64(91) {
		t.Errorf("results %v", res)
	}
	j, _ := m["joined"].(map[string]any)
	if j["id"] != float64(93) || j["seconds"] != 9.96 || j["url"] == nil || j["thumb"] == nil {
		t.Errorf("joined %v", j)
	}
	if got, _ := j["download"].(string); !strings.HasSuffix(got, "&save=framy-9-joined.mp4") {
		t.Errorf("the joined clip saves as %q", got)
	}
	if seg, _ := j["segments"].([]any); len(seg) != 2 || seg[0] != float64(0) || seg[1] != float64(5) {
		t.Errorf("the parts begin at %v", j["segments"])
	}
	if _, ok := m["results"].([]any)[0].(map[string]any)["segments"]; ok {
		t.Error("a result shows segments")
	}
	r.data.set(alice, State{ID: 10, Status: jobs.Done, Kind: catalog.Video, Results: []Result{{ID: 95, ContentType: "video/mp4"}}})
	if _, ok := jsonOf(t, r.do(alice, "GET", "/api/jobs/10", nil))["joined"]; ok {
		t.Error("a job with no joined clip shows one")
	}
}

// A result with a thumbnail shows it with its size; one without has no
// field, and the client shows the file itself.
func TestAResultShowsItsThumbnail(t *testing.T) {
	r := newRig(t)
	r.data.set(alice, State{ID: 9, Status: jobs.Done, Kind: catalog.Video,
		Results: []Result{{ID: 90, ContentType: "image/png"}, {ID: 91, ContentType: "video/mp4"}}})
	res := jsonOf(t, r.do(alice, "GET", "/api/jobs/9", nil))["results"].([]any)
	if _, ok := res[0].(map[string]any)["thumb"]; ok {
		t.Errorf("a result without a thumbnail: %v", res[0])
	}
	th, _ := res[1].(map[string]any)["thumb"].(map[string]any)
	if th["url"] != "https://files.example/obj-91.thumb?sig=secret" || th["width"] != float64(480) || th["height"] != float64(270) {
		t.Errorf("the thumbnail: %v", th)
	}
}

func TestADownloadNameHasTheExtensionOfItsType(t *testing.T) {
	for ct, want := range map[string]string{
		"image/jpeg": "framy-3-1.jpg", "image/png": "framy-3-1.png", "video/quicktime": "framy-3-1.mov", "application/x-what": "framy-3-1.bin",
	} {
		if got := downloadName(3, 1, ct); got != want {
			t.Errorf("%s: %s, want %s", ct, got, want)
		}
	}
}

func TestAcceptLangIsTheFirstFramySpeaks(t *testing.T) {
	for in, want := range map[string]string{
		"uk-UA,uk;q=0.9,en;q=0.8": "uk", "en": "en", "pl-PL": "pl", "*": "", "": "", "x": "", "fil-PH": "",
		"123": "", "uk;q=0.1": "uk", " BE-by ": "be",
		// The page speaks the first language of the browser it can: so do the notes and the amounts.
		"kk-KZ,kk;q=0.9,ru;q=0.8,en;q=0.7": "ru", "pt-BR, pt;q=0.9, en;q=0.5, de;q=0.7": "de",
		"ru;q=0,en": "en", "ja;q=oops,fr": "fr", "zh_CN": "zh", "nl,sv;q=0.8,de;q=0.8": "sv",
	} {
		if got := acceptLang(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPersonKeyCountsByTheId(t *testing.T) {
	key := PersonKey(func(*http.Request) (int64, bool, error) { return 42, true, nil })
	if got := key(nil); got != "42" {
		t.Errorf("%q", got)
	}
	if got := PersonKey(func(*http.Request) (int64, bool, error) { return 0, false, nil })(nil); got != "" {
		t.Errorf("%q", got)
	}
}
