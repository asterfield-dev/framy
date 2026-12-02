// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// voicesAPI is AI Studio's /voices as Google's voice replication page shows
// it: POST makes a voice, DELETE drops one.
type voicesAPI struct {
	t      *testing.T
	mu     sync.Mutex
	method string
	path   string
	body   map[string]any
	header http.Header
	answer func(w http.ResponseWriter)
}

func (v *voicesAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.method, v.path, v.header = r.Method, r.URL.Path, r.Header.Clone()
	if r.URL.RawQuery != "" {
		v.t.Errorf("query %q: a key in the URL ends up in logs", r.URL.RawQuery)
	}
	raw, _ := io.ReadAll(r.Body)
	v.body = nil
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &v.body); err != nil {
			v.t.Errorf("body: %v", err)
		}
	}
	v.answer(w)
}

func serveVoices(t *testing.T, answer func(http.ResponseWriter)) (*Provider, *voicesAPI) {
	t.Helper()
	v := &voicesAPI{t: t, answer: answer}
	srv := httptest.NewServer(v)
	t.Cleanup(srv.Close)
	return New(Config{Base: srv.URL + "/v1beta", HTTP: srv.Client()}), v
}

var (
	speaker = Recording{ContentType: "audio/wav", Data: []byte("RIFF....WAVEspeaker")}
	saying  = Recording{ContentType: "audio/mpeg", Data: []byte("ID3consent")}
)

// A voice is made with store true, both recordings inline, and kept under
// the id Google gives it, with its day.
func TestAVoiceIsMadeFromTwoRecordings(t *testing.T) {
	p, v := serveVoices(t, reply(200, `{"id":"voice_9xQ2rT","type":"replicated","model":"gemini-3.8-flash-tts",`+
		`"display_name":"Mine","create_time":"2026-12-02T10:00:00Z","expire_time":"2027-12-02T10:00:00.5Z"}`))
	got, err := p.CreateVoice(context.Background(), testKey, NewVoice{Model: flashTTS, Name: "Mine", Source: speaker, Consent: saying})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "voice_9xQ2rT" || got.Model != flashTTS || !got.ExpiresAt.Equal(time.Date(2027, 12, 2, 10, 0, 0, 5e8, time.UTC)) {
		t.Errorf("voice %+v", got)
	}
	if v.method != http.MethodPost || v.path != "/v1beta/voices" || v.header.Get("x-goog-api-key") != testKey {
		t.Errorf("%s %s, key header %q", v.method, v.path, v.header.Get("x-goog-api-key"))
	}
	if v.body["store"] != true {
		t.Errorf("store %v", v.body["store"])
	}
	voice := asMap(t, v.body["voice"])
	if voice["type"] != "replicated" || voice["model"] != flashTTS || voice["display_name"] != "Mine" {
		t.Errorf("voice %v", voice)
	}
	rep := asMap(t, voice["replicated"])
	for field, want := range map[string]Recording{"source_audio": speaker, "consent_audio": saying} {
		a := asMap(t, rep[field])
		if a["mime_type"] != want.ContentType || a["data"] != base64.StdEncoding.EncodeToString(want.Data) {
			t.Errorf("%s %v", field, a)
		}
	}
}

// Google may name the voice as a resource name.
func TestAVoiceNamedAsAResourceIsRead(t *testing.T) {
	p, _ := serveVoices(t, reply(200, `{"name":"voices/voice_abc-1"}`))
	got, err := p.CreateVoice(context.Background(), testKey, NewVoice{Name: "x", Source: speaker, Consent: saying})
	if err != nil || got.ID != "voice_abc-1" || !got.ExpiresAt.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
}

// What Google refuses is a jobs.Error of its class: a project without
// billing is a KeyError of needs_billing, and the key never reaches the
// error.
func TestAVoiceGoogleRefusesSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		class  jobs.Class
		key    string
	}{
		"the free tier": {429, `{"error":{"code":"resource_exhausted","message":"Quota exceeded for metric: voices, limit: 0"}}`, jobs.Key, StatusNeedsBilling},
		"a bad key":     {400, `{"error":{"code":"invalid_argument","message":"API key not valid. Please pass a valid API key.","details":[{"reason":"API_KEY_INVALID"}]}}`, jobs.Key, StatusInvalid},
		"a synthetic clip": {400, `{"error":{"code":"invalid_argument","message":"The source audio appears to be synthetic speech for key ` + testKey + `"}}`,
			jobs.Refused, ""},
		"down": {503, `{"error":{"code":"unavailable","message":"try later"}}`, jobs.Unavailable, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := serveVoices(t, reply(tc.status, tc.body))
			_, err := p.CreateVoice(context.Background(), testKey, NewVoice{Name: "x", Source: speaker, Consent: saying})
			if pe := classOf(t, err); pe.Class != tc.class {
				t.Errorf("class %s, want %s: %v", pe.Class, tc.class, err)
			}
			if got := KeyStatusOf(err); got != tc.key {
				t.Errorf("key status %q, want %q", got, tc.key)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the key reached the error: %v", err)
			}
		})
	}
}

// Recordings framy would not send are refused before anything goes.
func TestARecordingFramyWouldNotSendIsRefused(t *testing.T) {
	p, v := serveVoices(t, reply(200, `{"id":"voice_x"}`))
	for name, nv := range map[string]NewVoice{
		"no source":     {Source: Recording{ContentType: "audio/wav"}, Consent: saying},
		"not a sound":   {Source: Recording{ContentType: "image/png", Data: []byte("x")}, Consent: saying},
		"too large":     {Source: speaker, Consent: Recording{ContentType: "audio/wav", Data: make([]byte, maxRecording+1)}},
		"an empty pair": {},
	} {
		_, err := p.CreateVoice(context.Background(), testKey, nv)
		if pe := classOf(t, err); pe.Class != jobs.Invalid {
			t.Errorf("%s: class %s", name, pe.Class)
		}
	}
	if v.method != "" {
		t.Error("a request went")
	}
}

func TestAVoiceIsDeletedAtGoogle(t *testing.T) {
	p, v := serveVoices(t, reply(200, `{}`))
	if err := p.DeleteVoice(context.Background(), testKey, "voice_9xQ2rT"); err != nil {
		t.Fatal(err)
	}
	if v.method != http.MethodDelete || v.path != "/v1beta/voices/voice_9xQ2rT" {
		t.Errorf("%s %s", v.method, v.path)
	}
	p, _ = serveVoices(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) })
	if err := p.DeleteVoice(context.Background(), testKey, "voice_9xQ2rT"); err != nil {
		t.Errorf("204: %v", err)
	}
	p, _ = serveVoices(t, reply(404, `{"error":{"code":"not_found","message":"Voice not found"}}`))
	if err := p.DeleteVoice(context.Background(), testKey, "voice_gone"); !errors.Is(err, ErrNoSuchVoice) {
		t.Errorf("404: %v", err)
	}
	p, v = serveVoices(t, reply(200, `{}`))
	if err := p.DeleteVoice(context.Background(), testKey, "../files/x"); !errors.Is(err, ErrNoSuchVoice) || v.method != "" {
		t.Errorf("a path for an id: %v, %s", err, v.method)
	}
}

// A run that speaks with a stored voice names it as its voice; without the
// person's word, beside a voice of the model's, or in a dialogue, it is
// refused before anything goes.
func TestAStoredVoiceSpeaksARun(t *testing.T) {
	p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
	j := speechJob(t, flashTTS, "Hello there", nil)
	j.Voice = &jobs.Voice{ID: 4, ProviderVoiceID: "voice_9xQ2rT"}
	j.Consent = &jobs.Consent{By: j.UserID, At: time.Now(), Version: "voice-consent-2026-12-02"}
	if _, err := p.Submit(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(u.body)
	if !strings.Contains(string(raw), `"voice_9xQ2rT"`) {
		t.Errorf("the voice was not sent: %s", raw)
	}

	for name, change := range map[string]func(*jobs.Job){
		"no consent":     func(j *jobs.Job) { j.Consent = nil },
		"a model voice":  func(j *jobs.Job) { j.Settings = map[string]any{"voice": "Kore"} },
		"a dialogue":     func(j *jobs.Job) { j.Settings = map[string]any{"second_voice": "Puck"} },
		"not a voice id": func(j *jobs.Job) { j.Voice.ProviderVoiceID = "../x" },
		"a clip": func(j *jobs.Job) {
			j.Voice = nil
			j.Inputs = []jobs.Input{{ContentType: "audio/wav", URL: "https://r2.example/a.wav"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
			j := speechJob(t, flashTTS, "Hello there", nil)
			j.Voice = &jobs.Voice{ID: 4, ProviderVoiceID: "voice_9xQ2rT"}
			j.Consent = &jobs.Consent{By: j.UserID, At: time.Now(), Version: "voice-consent-2026-12-02"}
			change(&j)
			_, err := p.Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s: %v", pe.Class, err)
			}
			if u.calls != 0 {
				t.Error("the run went")
			}
		})
	}
}
