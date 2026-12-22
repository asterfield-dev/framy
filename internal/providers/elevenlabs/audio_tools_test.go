// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

func TestVoiceChanger(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("changed") })
	j := consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", map[string]any{
		"voice": "george", "stability": 0.4, "similarity_boost": 0.7, "style": 0.1, "use_speaker_boost": false,
		"seed": 9.0, "remove_background_noise": true, "response_format": "opus",
	}, dataInput("audio/x-wav", []byte("RIFFclip"))))
	sub, err := submit(t, f.provider(""), j)
	if err != nil {
		t.Fatal(err)
	}
	s := f.only(t)
	if s.Method != "POST" || s.Path != "/v1/voice-changer/JBFqnCBsd6RMkjVDRZzb" || s.Query != "output_format=opus_48000_128" {
		t.Errorf("request = %s %s?%s", s.Method, s.Path, s.Query)
	}
	fields, field, name, ct, file := s.form(t)
	if field != "audio" || ct != "audio/wav" || string(file) != "RIFFclip" || !strings.HasSuffix(name, ".wav") {
		t.Errorf("file: %s %s %s %q", field, name, ct, file)
	}
	if fields["model_id"][0] != "eleven_multilingual_sts_v2" || fields["seed"][0] != "9" || fields["remove_background_noise"][0] != "true" {
		t.Errorf("fields = %v", fields)
	}
	vs := fields["voice_settings"][0]
	for _, want := range []string{`"stability":0.4`, `"similarity_boost":0.7`, `"style":0.1`, `"use_speaker_boost":false`} {
		if !strings.Contains(vs, want) {
			t.Errorf("voice_settings %s lacks %s", vs, want)
		}
	}
	if s.Header.Get("Content-Length") == "" {
		t.Error("the form went chunked")
	}
	out := sub.Outcome
	if out == nil || out.Results[0].ContentType != "audio/ogg" || string(out.Results[0].Data) != "changed" {
		t.Errorf("outcome = %+v", out)
	}
	if out.CostUSD != nil {
		t.Errorf("a cost framy cannot know was made up: %v", *out.CostUSD)
	}
}

func TestVoiceChangerWithAStoredVoiceAndTheEnglishModel(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("changed") })
	j := consent(jobOf(t, "eleven_english_sts_v2", catalog.Speech, "", nil, dataInput("audio/mpeg", []byte("clip"))))
	j.Voice = &jobs.Voice{ID: 3, ProviderVoiceID: "abcDEF123456789012XY"}
	if _, err := submit(t, f.provider(""), j); err != nil {
		t.Fatal(err)
	}
	s := f.only(t)
	if s.Path != "/v1/voice-changer/abcDEF123456789012XY" || s.Query != "output_format=mp3_44100_128" {
		t.Errorf("request = %s?%s", s.Path, s.Query)
	}
	fields, _, _, _, _ := s.form(t)
	if _, ok := fields["voice_settings"]; ok {
		t.Error("empty voice_settings sent")
	}
	if fields["model_id"][0] != "eleven_english_sts_v2" {
		t.Errorf("fields = %v", fields)
	}
}

// Voice Changer v2 is what ElevenLabs runs when no model is named, so the
// model is always named, and its controls go only where they were moved off
// ElevenLabs' defaults.
func TestVoiceChangerV2(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("sung") })
	j := consent(jobOf(t, "eleven_voice_changer_v2", catalog.Speech, "", map[string]any{
		"voice": "george", "voice_changer_mode": "singing", "pitch_shift_semitones": -5.0,
	}, dataInput("audio/mpeg", []byte("clip"))))
	if _, err := submit(t, f.provider(""), j); err != nil {
		t.Fatal(err)
	}
	fields, _, _, _, _ := f.only(t).form(t)
	if fields["model_id"][0] != "eleven_voice_changer_v2" || fields["voice_changer_mode"][0] != "singing" || fields["pitch_shift_semitones"][0] != "-5" {
		t.Errorf("fields = %v", fields)
	}

	f = serve(t, func(seen) reply { return audioReply("spoken") })
	j = consent(jobOf(t, "eleven_voice_changer_v2", catalog.Speech, "", map[string]any{
		"voice": "george", "voice_changer_mode": "speech", "target_accent": "british", "accent_strength": 0.6,
		"melody_strength": 0.0, "cadence_strength": 0.25,
	}, dataInput("audio/mpeg", []byte("clip"))))
	if _, err := submit(t, f.provider(""), j); err != nil {
		t.Fatal(err)
	}
	fields, _, _, _, _ = f.only(t).form(t)
	if fields["target_accent"][0] != "british" || fields["accent_strength"][0] != "0.6" || fields["cadence_strength"][0] != "0.25" {
		t.Errorf("fields = %v", fields)
	}
	for _, name := range []string{"voice_changer_mode", "melody_strength", "pitch_shift_semitones", "voice_settings"} {
		if _, ok := fields[name]; ok {
			t.Errorf("%s was sent at its default: %v", name, fields)
		}
	}

	clip := dataInput("audio/mpeg", []byte("clip"))
	for name, settings := range map[string]map[string]any{
		"pitch in speech":       {"voice_changer_mode": "speech", "pitch_shift_semitones": 3.0},
		"cadence in singing":    {"voice_changer_mode": "singing", "cadence_strength": 0.5},
		"accent in singing":     {"voice_changer_mode": "singing", "target_accent": "indian"},
		"an unknown accent":     {"target_accent": "martian"},
		"a voice setting of v1": {"stability": 0.5},
	} {
		if _, err := speechPlan(consent(jobOf(t, "eleven_voice_changer_v2", catalog.Speech, "", settings, clip))); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	// v1 has none of the controls.
	if _, err := speechPlan(consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", map[string]any{"voice_changer_mode": "singing"}, clip))); err == nil {
		t.Error("v1 took a control of v2")
	}
}

func TestVoiceChangerRefusals(t *testing.T) {
	clip := dataInput("audio/mpeg", []byte("clip"))
	for name, j := range map[string]jobs.Job{
		"no clip":        consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", nil)),
		"two clips":      consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", nil, clip, clip)),
		"a picture":      consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", nil, dataInput("image/png", []byte("x")))),
		"without a word": jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", nil, clip),
		"a language":     consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", map[string]any{"language": "en"}, clip)),
		"bad voice":      consent(jobOf(t, "eleven_multilingual_sts_v2", catalog.Speech, "", map[string]any{"voice": "../x"}, clip)),
	} {
		if _, err := speechPlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestVoiceIsolator(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("clean") })
	j := consent(jobOf(t, "audio-isolation", catalog.Speech, "", nil, dataInput("audio/mp4", []byte("noisy"))))
	sub, err := submit(t, f.provider(""), j)
	if err != nil {
		t.Fatal(err)
	}
	s := f.only(t)
	if s.Path != "/v1/audio-isolation" || s.Query != "" {
		t.Errorf("request = %s?%s", s.Path, s.Query)
	}
	fields, field, name, ct, file := s.form(t)
	if len(fields) != 0 || field != "audio" || ct != "audio/mp4" || string(file) != "noisy" || !strings.HasSuffix(name, ".m4a") {
		t.Errorf("form: %v %s %s %s", fields, field, name, ct)
	}
	if r := sub.Outcome.Results[0]; r.ContentType != "audio/mpeg" || string(r.Data) != "clean" {
		t.Errorf("result = %+v", r)
	}
	// It takes a clip and nothing beside it.
	if _, err := speechPlan(consent(jobOf(t, "audio-isolation", catalog.Speech, "", map[string]any{"voice": "roger"}, dataInput("audio/mpeg", []byte("x"))))); err == nil {
		t.Error("a setting was taken")
	}
	if _, err := speechPlan(consent(jobOf(t, "audio-isolation", catalog.Speech, "", nil))); err == nil {
		t.Error("a run with no clip was taken")
	}
}

func TestClipFromALink(t *testing.T) {
	f := serve(t, func(s seen) reply {
		if s.Path == "/clips/a.mp3" {
			return reply{status: 200, contentType: "audio/mpeg", body: []byte("from the link")}
		}
		return audioReply("done")
	})
	in := jobs.Input{ContentType: "audio/mpeg", URL: f.URL + "/clips/a.mp3?X-Amz-Signature=abc", Bytes: 13}
	if _, err := submit(t, f.provider(""), consent(jobOf(t, "audio-isolation", catalog.Speech, "", nil, in))); err != nil {
		t.Fatal(err)
	}
	calls := f.requests()
	if len(calls) != 2 || calls[0].Header.Get("xi-api-key") != "" || calls[1].Header.Get("xi-api-key") != testKey {
		t.Fatalf("calls = %+v", calls)
	}
	_, _, _, _, file := calls[1].form(t)
	if string(file) != "from the link" {
		t.Errorf("file = %q", file)
	}
}

func TestAClipThatCannotBeFetchedStopsTheRunBeforeItIsPaid(t *testing.T) {
	f := serve(t, func(seen) reply { return reply{status: 404} })
	in := jobs.Input{ContentType: "audio/mpeg", URL: f.URL + "/clips/gone"}
	_, err := submit(t, f.provider(""), consent(jobOf(t, "audio-isolation", catalog.Speech, "", nil, in)))
	if pe := asJobError(t, err); pe.Class != jobs.Storage {
		t.Errorf("class %s", pe.Class)
	}
	for _, c := range f.requests() {
		if c.Header.Get("xi-api-key") != "" {
			t.Errorf("a paid request was sent: %s", c.Path)
		}
	}
}

// dubbingFake plays ElevenLabs' dubbing: the project is made, and languages are
// added to it; each stage answers as the test sets it.
type dubbingFake struct {
	projectStatus, langStatus string
	langIDs                   []string
	projectError, langError   string
	outputs                   string
	duration                  string
}

func (d *dubbingFake) handle(s seen) reply {
	switch {
	case s.Method == "POST" && s.Path == "/v1/dubbing/project":
		ids := `[]`
		if len(d.langIDs) > 0 {
			ids = `["` + strings.Join(d.langIDs, `","`) + `"]`
		}
		return jsonReply(201, `{"project_id":"proj1","status":"queued","language_ids":`+ids+`}`)
	case s.Method == "POST" && s.Path == "/v1/dubbing/project/proj1/language":
		return jsonReply(201, `{"language_id":"lang1","project_id":"proj1","target_language":"de","status":"queued"}`)
	case s.Method == "GET" && s.Path == "/v1/dubbing/project/proj1":
		errPart := ""
		if d.projectError != "" {
			errPart = `,"error":{"code":"unreadable_media","message":"` + d.projectError + `","retryable":false}`
		}
		ids := `[]`
		if len(d.langIDs) > 0 {
			ids = `["lang1"]`
		}
		dur := d.duration
		if dur == "" {
			dur = "null"
		}
		return jsonReply(200, `{"project_id":"proj1","status":"`+d.projectStatus+`","language_ids":`+ids+`,"media":{"duration_s":`+dur+`}`+errPart+`}`)
	case s.Method == "GET" && s.Path == "/v1/dubbing/project/proj1/language/lang1":
		extra := ""
		if d.langError != "" {
			extra += `,"error":{"code":"dub_failed","message":"` + d.langError + `","retryable":false}`
		}
		if d.outputs != "" {
			extra += `,"outputs":{"lossless_audio":"` + d.outputs + `"}`
		}
		return jsonReply(200, `{"language_id":"lang1","project_id":"proj1","target_language":"de","status":"`+d.langStatus+`"`+extra+`}`)
	}
	return reply{status: 404}
}

func dubJob(t *testing.T, settings map[string]any) jobs.Job {
	t.Helper()
	// A dubbing clones the speakers' voices from a video's soundtrack too, so
	// it goes with the person's word for them.
	return consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", settings, dataInput("video/mp4", []byte("the video"))))
}

func TestDubbingTakesItsTargetWithTheProject(t *testing.T) {
	d := &dubbingFake{langIDs: []string{"lang1"}}
	f := serve(t, d.handle)
	sub, err := submit(t, f.provider(""), dubJob(t, map[string]any{
		"language": "de", "source_language": "en", "cloning_strength": 7.0, "keyterms": "Framy, Eleven Labs, Framy,  , Asterfield",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if sub.ProviderJobID != "dub:proj1:lang1" || sub.Outcome != nil {
		t.Fatalf("submission = %+v", sub)
	}
	s := f.only(t)
	if s.Method != "POST" || s.Path != "/v1/dubbing/project" {
		t.Errorf("request = %s %s", s.Method, s.Path)
	}
	fields, field, name, ct, file := s.form(t)
	if field != "file" || ct != "video/mp4" || string(file) != "the video" || !strings.HasSuffix(name, ".mp4") {
		t.Errorf("file: %s %s %s", field, name, ct)
	}
	if fields["model_id"][0] != "dubbing_v2.5" || fields["target_language"][0] != "de" || fields["source_language"][0] != "en" {
		t.Errorf("fields = %v", fields)
	}
	if got := strings.Join(fields["keyterms"], "|"); got != "Framy|Eleven Labs|Asterfield" {
		t.Errorf("keyterms = %q", got)
	}
}

// A run that names no language is refused before anything is sent: it is not
// dubbed into English, and no credits are spent on it.
func TestDubbingNeedsALanguage(t *testing.T) {
	for _, settings := range []map[string]any{nil, {}, {"language": ""}, {"language": "  "}} {
		d := &dubbingFake{langIDs: []string{"lang1"}}
		f := serve(t, d.handle)
		_, err := submit(t, f.provider(""), dubJob(t, settings))
		if pe := asJobError(t, err); pe.Class != jobs.Refused {
			t.Errorf("%v: %v", settings, err)
		}
		if len(f.requests()) != 0 {
			t.Errorf("%v: %d requests went out", settings, len(f.requests()))
		}
	}
	d := &dubbingFake{langIDs: []string{"lang1"}}
	f := serve(t, d.handle)
	if _, err := submit(t, f.provider(""), dubJob(t, map[string]any{"language": "de"})); err != nil {
		t.Fatal(err)
	}
	fields, _, _, _, _ := f.only(t).form(t)
	if fields["target_language"][0] != "de" {
		t.Errorf("fields = %v", fields)
	}
	if _, ok := fields["source_language"]; ok {
		t.Error("a source language was made up")
	}
}

// Dubbing clones the speakers' voices from a video as from a sound, so both
// need the person's word.
func TestDubbingNeedsConsentForVideoAndSound(t *testing.T) {
	for _, in := range []jobs.Input{dataInput("video/mp4", []byte("v")), dataInput("audio/mpeg", []byte("a"))} {
		j := jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"language": "de"}, in)
		f := serve(t, (&dubbingFake{}).handle)
		_, err := submit(t, f.provider(""), j)
		if pe := asJobError(t, err); !errors.Is(pe, jobs.ErrNoConsent) {
			t.Errorf("%s with no word: %v", in.ContentType, err)
		}
		if len(f.requests()) != 0 {
			t.Errorf("%s: %d requests went out", in.ContentType, len(f.requests()))
		}
		if _, err := submit(t, f.provider(""), consent(j)); err != nil {
			t.Errorf("%s with the word: %v", in.ContentType, err)
		}
	}
}

func TestDubbingWithACloningStrengthAddsTheLanguageItself(t *testing.T) {
	d := &dubbingFake{}
	f := serve(t, d.handle)
	sub, err := submit(t, f.provider(""), dubJob(t, map[string]any{"language": "de", "cloning_strength": 3.0}))
	if err != nil {
		t.Fatal(err)
	}
	if sub.ProviderJobID != "dub:proj1:lang1" {
		t.Fatalf("id = %q", sub.ProviderJobID)
	}
	calls := f.requests()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	fields, _, _, _, _ := calls[0].form(t)
	if _, ok := fields["target_language"]; ok {
		t.Error("the project was given a target, and the language is added again")
	}
	b := calls[1].json(t)
	vs, _ := b["voice_settings"].(map[string]any)
	if calls[1].Path != "/v1/dubbing/project/proj1/language" || b["target_language"] != "de" || vs["cloning_strength"] != 3.0 || len(b) != 2 {
		t.Errorf("language call = %s %v", calls[1].Path, b)
	}
}

func TestDubbingKeepsThePaidProjectWhenItsLanguageCannotBeAddedYet(t *testing.T) {
	// The project is paid for the moment it exists, so its id is kept even if
	// the language cannot be added, and a poll adds it once the project is ready.
	added := 0
	d := &dubbingFake{projectStatus: "preparing"}
	f := serve(t, func(s seen) reply {
		if s.Method == "POST" && strings.HasSuffix(s.Path, "/language") {
			added++
			if added == 1 {
				return jsonReply(409, `{"detail":{"code":"project_not_ready","message":"Not ready."}}`)
			}
		}
		return d.handle(s)
	})
	p := f.provider("")
	sub, err := submit(t, p, dubJob(t, map[string]any{"language": "de", "cloning_strength": 10.0}))
	if err != nil || sub.ProviderJobID != "dub:proj1:" {
		t.Fatalf("submission = %+v, %v", sub, err)
	}
	job := dubJob(t, map[string]any{"language": "de", "cloning_strength": 10.0})
	job.ProviderJobID = sub.ProviderJobID
	// Still preparing: nothing is added.
	out, err := p.Poll(context.Background(), job)
	if err != nil || !out.Running || added != 1 {
		t.Fatalf("poll = %+v, %v, added %d", out, err, added)
	}
	// Ready: the language is added with the strength, and the poll goes on to it.
	d.projectStatus, d.langStatus = "ready", "processing"
	out, err = p.Poll(context.Background(), job)
	if err != nil || !out.Running || added != 2 {
		t.Fatalf("poll = %+v, %v, added %d", out, err, added)
	}
	var last seen
	for _, c := range f.requests() {
		if c.Method == "POST" && strings.HasSuffix(c.Path, "/language") {
			last = c
		}
	}
	if vs, _ := last.json(t)["voice_settings"].(map[string]any); vs["cloning_strength"] != 10.0 {
		t.Errorf("the strength was lost: %s", last.Body)
	}
}

func TestDubbingPendingLanguageUsesTheOneTheProjectHas(t *testing.T) {
	d := &dubbingFake{projectStatus: "processing", langIDs: []string{"lang1"}, langStatus: "queued"}
	f := serve(t, d.handle)
	job := dubJob(t, map[string]any{"language": "de"})
	job.ProviderJobID = "dub:proj1:"
	out, err := f.provider("").Poll(context.Background(), job)
	if err != nil || !out.Running {
		t.Fatalf("poll = %+v, %v", out, err)
	}
	for _, c := range f.requests() {
		if c.Method == "POST" {
			t.Errorf("a language was added again: %s", c.Path)
		}
	}
}

func TestDubbingPollStates(t *testing.T) {
	job := dubJob(t, map[string]any{"language": "de"})
	job.ProviderJobID = "dub:proj1:lang1"
	poll := func(d *dubbingFake) (jobs.Outcome, error) {
		f := serve(t, d.handle)
		return f.provider("").Poll(context.Background(), job)
	}
	for _, st := range []string{"queued", "processing", "stale", "new state"} {
		if out, err := poll(&dubbingFake{langStatus: st}); err != nil || !out.Running || out.Err != nil {
			t.Errorf("%s: %+v, %v", st, out, err)
		}
	}
	out, err := poll(&dubbingFake{langStatus: "failed", langError: "The audio has no speech."})
	if err != nil || out.Err == nil || out.Err.Class != jobs.ProviderFailed || out.Err.Said() != "The audio has no speech." || out.Running {
		t.Errorf("failed: %+v, %v", out, err)
	}
	out, err = poll(&dubbingFake{langStatus: "failed"})
	if err != nil || out.Err == nil {
		t.Errorf("failed with no words: %+v, %v", out, err)
	}
	out, err = poll(&dubbingFake{langStatus: "completed", outputs: "https://storage.example/dub.flac?sig=abc", projectStatus: "ready", duration: "61.5", langIDs: []string{"lang1"}})
	if err != nil || out.Err != nil || out.Running || len(out.Results) != 1 {
		t.Fatalf("completed: %+v, %v", out, err)
	}
	if r := out.Results[0]; r.ContentType != "audio/flac" || r.URL != "https://storage.example/dub.flac?sig=abc" || r.Data != nil {
		t.Errorf("result = %+v", r)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.0367*61.5 {
		t.Errorf("cost = %v", out.CostUSD)
	}
	// The length is not known: the estimate stands.
	out, _ = poll(&dubbingFake{langStatus: "completed", outputs: "https://storage.example/dub.flac"})
	if out.CostUSD != nil || len(out.Results) != 1 {
		t.Errorf("no length: %+v", out)
	}
	// A finished dubbing with no link is a failure; so is a link that is not https.
	for _, link := range []string{"", "http://storage.example/dub.flac", "file:///etc/passwd", "https://user:pw@storage.example/x"} {
		out, err := poll(&dubbingFake{langStatus: "completed", outputs: link})
		if err != nil || out.Err == nil || out.Err.Class != jobs.ProviderFailed || len(out.Results) != 0 {
			t.Errorf("link %q: %+v, %v", link, out, err)
		}
	}
}

func TestDubbingProjectThatFailed(t *testing.T) {
	d := &dubbingFake{projectStatus: "failed", projectError: "The media cannot be read."}
	f := serve(t, d.handle)
	job := dubJob(t, map[string]any{"language": "de"})
	job.ProviderJobID = "dub:proj1:"
	out, err := f.provider("").Poll(context.Background(), job)
	if err != nil || out.Err == nil || out.Err.Said() != "The media cannot be read." {
		t.Fatalf("poll = %+v, %v", out, err)
	}
}

func TestDubbingErrorsOnTheWire(t *testing.T) {
	f := serve(t, func(s seen) reply {
		return jsonReply(402, `{"detail":{"code":"paid_plan_required","message":"Dubbing needs a paid plan."}}`)
	})
	_, err := submit(t, f.provider(""), dubJob(t, map[string]any{"language": "de"}))
	pe := asJobError(t, err)
	if pe.Class != jobs.Refused || pe.Said() != "Dubbing needs a paid plan." {
		t.Errorf("error = %v", err)
	}
	// A poll that the provider refused is only said, and asked again.
	job := dubJob(t, nil)
	job.ProviderJobID = "dub:proj1:lang1"
	f = serve(t, func(seen) reply { return jsonReply(404, `{"detail":{"message":"no such language"}}`) })
	_, err = f.provider("").Poll(context.Background(), job)
	if err == nil {
		t.Fatal("no error")
	}
	if _, ok := err.(*jobs.Error); ok {
		t.Errorf("a refusal ended the run: %v", err)
	}
	// An answer with no project id.
	f = serve(t, func(seen) reply { return jsonReply(201, `{"status":"queued"}`) })
	_, err = submit(t, f.provider(""), dubJob(t, map[string]any{"language": "de"}))
	if pe := asJobError(t, err); pe.Class != jobs.ProviderFailed || !strings.Contains(err.Error(), "may have been submitted") {
		t.Errorf("error = %v", err)
	}
}

func TestDubbingRefusals(t *testing.T) {
	audio := dataInput("audio/mpeg", []byte("a"))
	for name, j := range map[string]jobs.Job{
		"no file":                   consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", nil)),
		"two files":                 consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", nil, audio, audio)),
		"a picture":                 consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", nil, dataInput("image/png", []byte("x")))),
		"without a word":            jobOf(t, "dubbing_v2.5", catalog.Speech, "", nil, audio),
		"a language the card lacks": consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"language": "tlh"}, audio)),
		"a strength":                consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"cloning_strength": 11.0}, audio)),
		"a voice":                   consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"voice": "roger"}, audio)),
		"a keyterm too long":        consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"keyterms": strings.Repeat("a", 51)}, audio)),
		"a keyterm of words":        consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"keyterms": "one two three four five six"}, audio)),
		"a keyterm with brackets":   consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"keyterms": "a<b"}, audio)),
	} {
		if _, err := speechPlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	many := make([]string, maxKeyterms+1)
	for i := range many {
		many[i] = "t" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676%26))
	}
	if _, err := terms(strings.Join(many, ",")); err == nil {
		t.Error("more than 1000 keyterms were taken")
	}
}

func TestDubbingAcceptsAnAudioFile(t *testing.T) {
	pl, err := speechPlan(consent(jobOf(t, "dubbing_v2.5", catalog.Speech, "", map[string]any{"language": "fr"}, dataInput("audio/x-m4a", []byte("a")))))
	if err != nil || pl.op != opDub || pl.target != "fr" || pl.cloned != nil {
		t.Fatalf("plan = %+v, %v", pl, err)
	}
	if extension("audio/x-m4a") != ".m4a" {
		t.Error("extension")
	}
}

func TestParseDubID(t *testing.T) {
	id, err := parseDubID("p1:l1")
	if err != nil || id.String() != "dub:p1:l1" {
		t.Errorf("id = %+v, %v", id, err)
	}
	id, err = parseDubID("p1:")
	if err != nil || id.language != "" || id.String() != "dub:p1:" {
		t.Errorf("id = %+v, %v", id, err)
	}
}

// A language ElevenLabs refuses to add ends the run with the refusal, and is
// not asked again until the deadline.
func TestDubbingEndsWhenTheLanguageIsRefused(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		class  jobs.Class
	}{
		{422, `{"detail":{"code":"unsupported_language","message":"No such language."}}`, jobs.Refused},
		{403, `{"detail":{"status":"missing_permissions","message":"The key lacks dubbing."}}`, jobs.Refused},
		{400, `{"detail":{"code":"content_against_policy","message":"Against policy."}}`, jobs.Moderation},
	} {
		d := &dubbingFake{projectStatus: "ready"}
		f := serve(t, func(s seen) reply {
			if s.Method == "POST" && strings.HasSuffix(s.Path, "/language") {
				return jsonReply(tc.status, tc.body)
			}
			return d.handle(s)
		})
		job := dubJob(t, map[string]any{"language": "de", "cloning_strength": 10.0})
		job.ProviderJobID = "dub:proj1:"
		out, err := f.provider("").Poll(context.Background(), job)
		if err != nil || out.Err == nil || out.Err.Class != tc.class || out.Running {
			t.Errorf("%d: out %+v, err %v", tc.status, out, err)
		}
	}
}

// A dubbing marked stale after an edit still has its output.
func TestAStaleDubbingWithOutputIsDone(t *testing.T) {
	poll := func(d *dubbingFake) (jobs.Outcome, error) {
		f := serve(t, d.handle)
		job := dubJob(t, map[string]any{"language": "de"})
		job.ProviderJobID = "dub:proj1:lang1"
		return f.provider("").Poll(context.Background(), job)
	}
	out, err := poll(&dubbingFake{langStatus: "stale", outputs: "https://storage.example/dub.flac"})
	if err != nil || out.Running || len(out.Results) != 1 || out.Results[0].URL != "https://storage.example/dub.flac" {
		t.Errorf("stale with output: %+v, %v", out, err)
	}
	out, err = poll(&dubbingFake{langStatus: "stale"})
	if err != nil || !out.Running {
		t.Errorf("stale with none: %+v, %v", out, err)
	}
}
