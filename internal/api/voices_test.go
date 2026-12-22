// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/voices"
)

const (
	clonerOffer = "openrouter:heygen/heygen-voice-1"
	geminiTTS   = "gemini:gemini-3.8-flash-tts"
)

// voiceModel is a voice model on provider; with clips, one that clones a
// voice from one sound.
func voiceModel(id, provider string, clips bool) catalog.Model {
	modelID := strings.TrimPrefix(id, provider+":")
	in := []string{"text"}
	var refs *catalog.References
	if clips {
		in = append(in, "audio")
		refs = &catalog.References{Audio: 1}
	}
	of := catalog.Offer{
		ID: id, ModelID: modelID, Provider: provider, ProviderModelID: modelID, Kind: catalog.Speech, Name: "Voice",
		InputModalities: in,
		Params:          map[string]catalog.Param{"voice": {Type: catalog.Enum, Values: []any{"nadine"}}},
		Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitCharacter, CostUSD: 0.00001}}}},
	}
	return catalog.Model{ID: modelID, Kind: catalog.Speech, Name: "Voice", Offers: []catalog.Offer{of}, Traits: catalog.Traits{References: refs}}
}

func voiceRig(t *testing.T, v *fakeVoices) *rig {
	t.Helper()
	r := jobRig(t, func(o *rigOptions) {
		o.cfg = func(c *Config) {
			if v != nil {
				c.Voices = v
			}
		}
	})
	r.store.offers[clonerOffer] = voiceModel(clonerOffer, catalog.OpenRouter, true)
	r.store.offers[geminiTTS] = voiceModel(geminiTTS, catalog.Gemini, false)
	r.conns.list = []keys.Connection{{Provider: catalog.OpenRouter, Status: keys.Valid}, {Provider: catalog.Gemini, Status: keys.Valid}}
	r.data.addAsset(alice, InputAsset{ID: 80, ContentType: "audio/wav", Bytes: 1 << 20, Seconds: 12})
	return r
}

// A voice run that clones from a sound goes with the person's word, kept
// on the job; without it, or with an older wording, it is refused with what
// to show and send back, before the queue.
func TestACloneNeedsThePersonsWord(t *testing.T) {
	r := voiceRig(t, nil)
	calls := r.queue.calls()
	for name, extra := range map[string]string{
		"no word":       `"inputs":[80]`,
		"an old word":   `"inputs":[80],"voice_consent":"voice-consent-2020-01-01"`,
		"a word of yes": `"inputs":[80],"voice_consent":"yes"`,
	} {
		resp := r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key", extra))
		m := jsonOf(t, resp)
		if resp.StatusCode != http.StatusUnprocessableEntity || m["error"] != "voice_consent" ||
			m["consent_version"] != voices.ConsentVersion || m["consent_text"] != voices.ConsentText {
			t.Errorf("%s: %d %v", name, resp.StatusCode, m)
		}
	}
	if r.queue.calls() != calls {
		t.Fatal("a run without the word reached the queue")
	}
	resp := r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key", `"inputs":[80]`, `"voice_consent":"`+voices.ConsentVersion+`"`))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("with the word: %d %v", resp.StatusCode, jsonOf(t, resp))
	}
	n := r.queue.last()
	if n.Consent == nil || n.Consent.By != alice || n.Consent.Version != voices.ConsentVersion || n.Consent.At.IsZero() || n.Voice != 0 {
		t.Errorf("the job's word %+v, voice %d", n.Consent, n.Voice)
	}
	// A run of the model's own voice asks for no word, and keeps none.
	resp = r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key"))
	if resp.StatusCode != http.StatusAccepted || r.queue.last().Consent != nil {
		t.Errorf("a plain voice: %d, word %+v", resp.StatusCode, r.queue.last().Consent)
	}
}

// A voice the person keeps goes with their word, on a voice model of its
// provider only; the queue finds it theirs and not expired (jobs).
func TestACustomVoiceGoesWithTheWord(t *testing.T) {
	r := voiceRig(t, nil)
	word := `"voice_consent":"` + voices.ConsentVersion + `"`
	resp := r.post(alice, "/api/jobs", nextKey(), body(geminiTTS, "key", `"custom_voice":7`, word))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%d %v", resp.StatusCode, jsonOf(t, resp))
	}
	if n := r.queue.last(); n.Voice != 7 || n.Consent == nil {
		t.Errorf("voice %d, word %+v", n.Voice, n.Consent)
	}
	calls := r.queue.calls()
	for name, tc := range map[string]struct {
		body, code string
	}{
		"no word":           {body(geminiTTS, "key", `"custom_voice":7`), "voice_consent"},
		"on an image model": {body(testOffer, "key", `"custom_voice":7`, word), "bad_request"},
		"on OpenRouter":     {body(clonerOffer, "key", `"custom_voice":7`, word), "bad_request"},
		"beside a clip":     {body(geminiTTS, "key", `"custom_voice":7`, `"inputs":[80]`, word), "wrong_inputs"},
		"a negative id":     {body(geminiTTS, "key", `"custom_voice":-1`, word), "bad_request"},
		"a voice besides":   {body(geminiTTS, "key", `"custom_voice":7`, `"settings":{"voice":"nadine"}`, word), "bad_request"},
		"a clone besides":   {body(clonerOffer, "key", `"inputs":[80]`, `"settings":{"voice":"nadine"}`, word), "bad_request"},
	} {
		resp := r.post(alice, "/api/jobs", nextKey(), tc.body)
		if m := jsonOf(t, resp); m["error"] != tc.code {
			t.Errorf("%s: %d %v", name, resp.StatusCode, m)
		}
	}
	if r.queue.calls() != calls {
		t.Error("a refused run reached the queue")
	}
	// The queue's refusals are the voice's; its voice_consent carries the
	// wording to show, and a library voice framy does not offer is
	// bad_value on voice.
	for err, code := range map[error]string{jobs.ErrNoVoice: "voice_not_found", jobs.ErrNoConsent: "voice_consent", jobs.ErrNotLibraryVoice: "bad_value"} {
		r.queue.err = err
		resp := r.post(alice, "/api/jobs", nextKey(), body(geminiTTS, "key", `"custom_voice":7`, word))
		m := jsonOf(t, resp)
		if m["error"] != code {
			t.Errorf("%v: %d %v", err, resp.StatusCode, m)
		}
		if code == "voice_consent" && (m["consent_text"] != i18n.T("en", "voice.consent") || m["consent_version"] != voices.ConsentVersion) {
			t.Errorf("the queue's voice_consent: %v", m)
		}
		if code == "bad_value" && (resp.StatusCode != http.StatusBadRequest || m["field"] != "voice") {
			t.Errorf("the queue's library refusal: %d %v", resp.StatusCode, m)
		}
	}
}

// A free-text voice the overlay excludes (Seed Audio's ids named after
// real actors) is bad_value before the queue.
func TestAnExcludedTextVoiceIsRefused(t *testing.T) {
	r := voiceRig(t, nil)
	const seed = "openrouter:bytedance-seed/seed-audio-1-0"
	m := voiceModel(seed, catalog.OpenRouter, false)
	m.Offers[0].Params = map[string]catalog.Param{"voice": {Type: catalog.Text, Refused: []any{"multi_female_zendaya_p1_v3_uranus_bigtts"}}}
	r.store.offers[seed] = m
	calls := r.queue.calls()
	resp := r.post(alice, "/api/jobs", nextKey(), body(seed, "key", `"settings":{"voice":"MULTI_FEMALE_ZENDAYA_P1_V3_URANUS_BIGTTS"}`))
	if got := jsonOf(t, resp); resp.StatusCode != http.StatusBadRequest || got["error"] != "bad_value" || got["field"] != "voice" {
		t.Errorf("%d %v", resp.StatusCode, got)
	}
	if r.queue.calls() != calls {
		t.Error("the run reached the queue")
	}
	if resp := r.post(alice, "/api/jobs", nextKey(), body(seed, "key", `"settings":{"voice":"multi_male_ryan_v3_uranus_bigtts"}`)); resp.StatusCode != http.StatusAccepted {
		t.Errorf("another voice: %d %v", resp.StatusCode, jsonOf(t, resp))
	}
}

// Until the CLI shows voices, a voice model is no offer of the agent API;
// the site runs it (#116).
func TestVoiceRunsOnTheSiteAndTheAgentAPI(t *testing.T) {
	r := jobRig(t)
	r.store.offers[clonerOffer] = voiceModel(clonerOffer, catalog.OpenRouter, true)
	r.conns.list = []keys.Connection{{Provider: catalog.OpenRouter, Status: keys.Valid}}
	if resp := r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key")); resp.StatusCode != http.StatusAccepted {
		t.Errorf("a voice on the site: %d %v", resp.StatusCode, jsonOf(t, resp))
	}
	req := httptest.NewRequest(http.MethodPost, "/api/agent/v1/runs", nil)
	if _, refusal, err := r.api.PrepareRun(req, alice, []RunSpec{{Offer: clonerOffer, Prompt: "Hello there."}}); err != nil || refusal != nil {
		t.Errorf("a voice through the agent API: %v, %v", refusal, err)
	}
}

type fakeVoices struct {
	mu      sync.Mutex
	list    []voices.Voice
	created []voices.Create
	err     error
	deleted []int64
	left    string
	all     []int64
}

func (f *fakeVoices) List(context.Context, int64) ([]voices.Voice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.list, f.err
}

func (f *fakeVoices) Create(_ context.Context, _ int64, c voices.Create) (voices.Voice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, c)
	if f.err != nil {
		return voices.Voice{}, f.err
	}
	return voices.Voice{ID: 9, Provider: c.Provider, ProviderVoiceID: "voice_x", Name: c.Name, CreatedAt: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}, nil
}

func (f *fakeVoices) Delete(_ context.Context, _, id int64) (voices.Deleted, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return voices.Deleted{LeftAt: f.left}, f.err
}

func (f *fakeVoices) DeleteAll(_ context.Context, user int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.all = append(f.all, user)
}

// GET voices lists the person's voices with the wording of the consent in
// their language and Google's sentences, on the site and the agent API.
func TestTheVoicesAreListedWithTheWording(t *testing.T) {
	v := &fakeVoices{list: []voices.Voice{{ID: 3, Provider: catalog.XAI, ProviderVoiceID: "k3m9x0qz", Name: "Narrator"}}}
	r := voiceRig(t, v)
	r.store.lang[alice] = "ru"
	for _, path := range []string{"/api/voices", "/api/agent/v1/voices"} {
		m := jsonOf(t, r.do(alice, http.MethodGet, path, nil))
		list, _ := m["voices"].([]any)
		phrases, _ := m["consent_phrases"].([]any)
		if len(list) != 1 || m["consent_version"] != voices.ConsentVersion || len(phrases) != 30 ||
			!strings.HasPrefix(fmt.Sprint(m["consent_text"]), "Это мой голос") {
			t.Errorf("%s: %v", path, m)
		}
	}
	if resp := r.do(0, http.MethodGet, "/api/voices", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("nobody: %d", resp.StatusCode)
	}
}

// POST voices makes a voice only with the word, on a connected key, and
// says why it would not.
func TestAVoiceIsMadeOrSaysWhyNot(t *testing.T) {
	v := &fakeVoices{}
	r := voiceRig(t, v)
	word := `"consent":"` + voices.ConsentVersion + `"`
	resp := r.post(alice, "/api/voices", "", `{"provider":"gemini","name":"Mine","source":80,"consent_recording":81,`+word+`}`)
	m := jsonOf(t, resp)
	if resp.StatusCode != http.StatusCreated || m["provider_voice_id"] != "voice_x" || resp.Header.Get("Location") != "/api/voices/9" {
		t.Fatalf("%d %v", resp.StatusCode, m)
	}
	if c := v.created[0]; c.Source != 80 || c.ConsentRecording != 81 || c.Consent != voices.ConsentVersion {
		t.Errorf("asked %+v", c)
	}

	made := len(v.created)
	for name, tc := range map[string]struct {
		body, code string
		status     int
	}{
		"no word":      {`{"provider":"gemini","name":"Mine","source":80,"consent_recording":81}`, "voice_consent", 422},
		"openrouter":   {`{"provider":"openrouter","name":"Mine",` + word + `}`, "bad_request", 400},
		"an extra key": {`{"provider":"xai","voice_id":"k3m9x0qz","key":"x",` + word + `}`, "bad_request", 400},
		"no xai key":   {`{"provider":"xai","voice_id":"k3m9x0qz",` + word + `}`, "no_connection", 402},
	} {
		resp := r.post(alice, "/api/voices", "", tc.body)
		if m := jsonOf(t, resp); resp.StatusCode != tc.status || m["error"] != tc.code {
			t.Errorf("%s: %d %v", name, resp.StatusCode, m)
		}
	}
	// A Gemini key without billing is told so before Google is asked.
	r.conns.list = []keys.Connection{{Provider: catalog.Gemini, Status: keys.NeedsBilling}}
	resp = r.post(alice, "/api/voices", "", `{"provider":"gemini","name":"Mine","source":80,"consent_recording":81,`+word+`}`)
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusPaymentRequired || m["error"] != "voice_paid_tier" {
		t.Errorf("free tier: %d %v", resp.StatusCode, m)
	}
	if len(v.created) != made {
		t.Errorf("the service was asked %d times more", len(v.created)-made)
	}

	r.conns.list = []keys.Connection{{Provider: catalog.Gemini, Status: keys.Valid}, {Provider: catalog.XAI, Status: keys.Valid}}
	for err, want := range map[error]struct {
		status int
		code   string
	}{
		voices.ErrPaidTier:     {402, "voice_paid_tier"},
		voices.ErrUnknownVoice: {404, "voice_unknown"},
		voices.ErrLimit:        {409, "voice_limit"},
		voices.ErrUnavailable:  {503, "unavailable"},
		&voices.RequestError{Field: "source", Message: "5.0 s long"}:                                     {422, "bad_request"},
		&voices.KeyError{Provider: catalog.Gemini, Status: "invalid", Err: errors.New("no")}:             {402, "connection_invalid"},
		&voices.ProviderError{Provider: catalog.XAI, Said: "not in your region", Err: errors.New("403")}: {422, "voice_refused"},
	} {
		v.err = err
		resp := r.post(alice, "/api/voices", "", `{"provider":"xai","voice_id":"k3m9x0qz",`+word+`}`)
		m := jsonOf(t, resp)
		if resp.StatusCode != want.status || m["error"] != want.code {
			t.Errorf("%v: %d %v", err, resp.StatusCode, m)
		}
		if want.code == "voice_refused" && m["said"] != "not in your region" {
			t.Errorf("SpaceXSI's words are lost: %v", m)
		}
	}
}

// DELETE voices/{id} deletes it, or says why not.
func TestAVoiceIsDeleted(t *testing.T) {
	v := &fakeVoices{}
	r := voiceRig(t, v)
	if resp := r.do(alice, http.MethodDelete, "/api/voices/9", nil); resp.StatusCode != http.StatusNoContent || len(v.deleted) != 1 || v.deleted[0] != 9 {
		t.Fatalf("%d %v", resp.StatusCode, v.deleted)
	}
	for err, code := range map[error]string{voices.ErrNotFound: "voice_not_found", voices.ErrInUse: "voice_in_use"} {
		v.err = err
		if m := jsonOf(t, r.do(alice, http.MethodDelete, "/api/agent/v1/voices/9", nil)); m["error"] != code {
			t.Errorf("%v: %v", err, m)
		}
	}
	if m := jsonOf(t, r.do(alice, http.MethodDelete, "/api/voices/x", nil)); m["error"] != "voice_not_found" {
		t.Errorf("a word for an id: %v", m)
	}
	// Forgotten without a key to delete it at Google: framy says it stays
	// in the person's project, in their language.
	v.err, v.left = nil, catalog.Gemini
	resp := r.do(alice, http.MethodDelete, "/api/agent/v1/voices/9", nil)
	var d agentapi.VoiceDeleted
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if !d.Deleted || d.LeftAt != catalog.Gemini || d.Message != i18n.T("en", "voice.left_at_google") || !strings.Contains(d.Message, "AI Studio") {
		t.Errorf("%+v", d)
	}
}

// Without the service the routes say so.
func TestNoVoicesIsUnavailable(t *testing.T) {
	r := voiceRig(t, nil)
	if resp := r.do(alice, http.MethodGet, "/api/voices", nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("%d", resp.StatusCode)
	}
}

// Deleting the account deletes the voices made at Google too.
func TestDeletingTheAccountDeletesTheVoices(t *testing.T) {
	v := &fakeVoices{}
	r := voiceRig(t, v)
	resp := r.do(alice, http.MethodDelete, "/api/me", strings.NewReader(`{"confirm":true}`), "Content-Type", "application/json")
	if resp.StatusCode != http.StatusNoContent || len(v.all) != 1 || v.all[0] != alice {
		t.Fatalf("%d, voices deleted for %v", resp.StatusCode, v.all)
	}
}

// A picture or a clip sent with a voice run is the voice: a voice of the
// model's beside it is refused before the queue, as a provider would refuse
// the pair after the person paid for nothing (Seed Audio).
func TestAReferenceTakesNoVoiceOfTheModels(t *testing.T) {
	r := voiceRig(t, nil)
	const seed = "openrouter:bytedance/seed-audio"
	m := voiceModel(seed, catalog.OpenRouter, false)
	m.Offers[0].InputModalities = []string{"text", "image"}
	m.Traits.References = &catalog.References{Image: 1}
	r.store.offers[seed] = m
	r.data.addAsset(alice, InputAsset{ID: 81, ContentType: "image/png", Bytes: 1 << 16, Width: 512, Height: 512})
	calls := r.queue.calls()
	word := `"voice_consent":"` + voices.ConsentVersion + `"`
	for name, b := range map[string]string{
		"a picture": body(seed, "key", `"inputs":[81]`, `"settings":{"voice":"nadine"}`),
		"a clip":    body(clonerOffer, "key", `"inputs":[80]`, `"settings":{"voice":"nadine"}`, word),
	} {
		resp := r.post(alice, "/api/jobs", nextKey(), b)
		if m := jsonOf(t, resp); resp.StatusCode != http.StatusBadRequest || m["field"] != "settings.voice" {
			t.Errorf("%s: %d %v", name, resp.StatusCode, m)
		}
	}
	if r.queue.calls() != calls {
		t.Error("a run with two voices reached the queue")
	}
	if resp := r.post(alice, "/api/jobs", nextKey(), body(seed, "key", `"inputs":[81]`)); resp.StatusCode != http.StatusAccepted {
		t.Errorf("a voice from a picture alone: %d %v", resp.StatusCode, jsonOf(t, resp))
	}
}

// A run with a voice of the person's goes without a voice of the model's,
// as the providers take it, on the descriptors as they are: Gemini's voice
// is required and SpaceXSI's and the cloners' have a default, neither of
// which a voice of the person's needs. One the run names is still refused.
func TestAVoiceOfYoursNeedsNoneOfTheModels(t *testing.T) {
	r := voiceRig(t, nil)
	set := func(id string, p catalog.Param) {
		m := r.store.offers[id]
		m.Offers[0].Params = map[string]catalog.Param{"voice": p, "second_voice": {Type: catalog.Enum, Values: []any{"nadine", "mika"}, Default: "mika"}}
		r.store.offers[id] = m
	}
	set(geminiTTS, catalog.Param{Type: catalog.Enum, Values: []any{"nadine"}, Required: true})
	set(clonerOffer, catalog.Param{Type: catalog.Enum, Values: []any{"nadine"}, Default: "nadine"})
	const seed = "openrouter:bytedance/seed-audio"
	sm := voiceModel(seed, catalog.OpenRouter, false)
	sm.Offers[0].InputModalities = []string{"text", "image"}
	sm.Traits.References = &catalog.References{Image: 1}
	r.store.offers[seed] = sm
	set(seed, catalog.Param{Type: catalog.Enum, Values: []any{"nadine"}, Default: "nadine"})
	r.data.addAsset(alice, InputAsset{ID: 81, ContentType: "image/png", Bytes: 1 << 16, Width: 512, Height: 512})
	word := `"voice_consent":"` + voices.ConsentVersion + `"`
	for name, b := range map[string]string{
		"a kept voice on a required voice": body(geminiTTS, "key", `"custom_voice":7`, word),
		"a clone beside a default voice":   body(clonerOffer, "key", `"inputs":[80]`, word),
		"a picture beside a default voice": body(seed, "key", `"inputs":[81]`),
	} {
		resp := r.post(alice, "/api/jobs", nextKey(), b)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: %d %v", name, resp.StatusCode, jsonOf(t, resp))
		}
		if n := r.queue.last(); n.Settings["voice"] != nil || n.Settings["second_voice"] != nil {
			t.Errorf("%s: a voice of the model's went: %v", name, n.Settings)
		}
	}
	// Without a voice of the person's, the required voice is still required.
	if m := jsonOf(t, r.post(alice, "/api/jobs", nextKey(), body(geminiTTS, "key"))); m["error"] != "bad_request" || m["field"] != "settings.voice" {
		t.Errorf("no voice at all: %v", m)
	}
	if m := jsonOf(t, r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key", `"inputs":[80]`, `"settings":{"voice":"nadine"}`, word))); m["error"] != "bad_request" {
		t.Errorf("a voice named beside a clone: %v", m)
	}
}

// The takes of a voice go as one press, each with its own voice: one of
// the person's goes with the press's word, and a take of the model's own
// voice keeps none. A voice of theirs without the word starts nothing.
func TestTakesOfAVoiceGoAsOnePress(t *testing.T) {
	r := voiceRig(t, nil)
	word := `"voice_consent":"` + voices.ConsentVersion + `"`
	mine, plain := frame(geminiTTS, "key", `"custom_voice":7`), frame(clonerOffer, "key", `"settings":{"voice":"nadine"}`)
	resp := r.post(alice, "/api/batches", nextKey(), pressWith(word, mine, plain, frame(geminiTTS, "key")))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%d %v", resp.StatusCode, jsonOf(t, resp))
	}
	got := r.queue.batches[len(r.queue.batches)-1]
	if len(got) != 3 {
		t.Fatalf("%d jobs", len(got))
	}
	if got[0].Voice != 7 || got[0].Consent == nil || got[0].Consent.Version != voices.ConsentVersion {
		t.Errorf("the first take: voice %d, word %+v", got[0].Voice, got[0].Consent)
	}
	for i, n := range got[1:] {
		if n.Voice != 0 || n.Consent != nil || n.Offer.Kind != catalog.Speech || fmt.Sprint(n.BatchFrames) != fmt.Sprint([]int32{int32(i + 1)}) {
			t.Errorf("take %d: voice %d, word %+v, kind %s, frames %v", i+1, n.Voice, n.Consent, n.Offer.Kind, n.BatchFrames)
		}
	}
	calls := r.queue.calls()
	for name, tc := range map[string]struct {
		body, code string
		frame      any
	}{
		"no word":         {pressWith(`"surface":"site"`, plain, mine), "voice_consent", 1.0},
		"five takes":      {pressWith(word, plain, plain, plain, plain, plain), "bad_request", nil},
		"a voice and art": {pressWith(word, plain, frame(testOffer, "key")), "bad_request", 1.0},
	} {
		resp := r.post(alice, "/api/batches", nextKey(), tc.body)
		if m := jsonOf(t, resp); m["error"] != tc.code || m["frame"] != tc.frame {
			t.Errorf("%s: %d %v", name, resp.StatusCode, m)
		}
	}
	if r.queue.calls() != calls {
		t.Error("a refused press reached the queue")
	}
}

func TestElevenLabsVoicesPromptlessAudioToolsAndGating(t *testing.T) {
	v := &fakeVoices{}
	r := voiceRig(t, v)
	r.conns.list = append(r.conns.list, keys.Connection{
		Provider:     catalog.ElevenLabs,
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "starter", ImageVideo: false},
	})
	const (
		elTTS      = "elevenlabs:eleven_v4"
		elChanger  = "elevenlabs:eleven_multilingual_sts_v2"
		elIsolator = "elevenlabs:audio-isolation"
		elDubbing  = "elevenlabs:dubbing_v2.5"
		elImg      = "elevenlabs:gpt-image-2"
	)
	r.store.offers[elTTS] = catalog.Model{
		ID: "elevenlabs/eleven-v4", Kind: catalog.Speech, Name: "Eleven v4",
		Traits: catalog.Traits{Speaking: &catalog.Speaking{MaxChars: 10000}},
		Offers: []catalog.Offer{{
			ID: elTTS, ModelID: "elevenlabs/eleven-v4", Provider: catalog.ElevenLabs,
			ProviderModelID: "eleven_v4", Kind: catalog.Speech,
			InputModalities: []string{"text"},
			Params:          map[string]catalog.Param{"voice": {Type: catalog.Text}},
			Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitCharacter, CostUSD: 0.00008}}}},
		}},
	}
	r.store.offers[elChanger] = catalog.Model{
		ID: "elevenlabs/voice-changer", Kind: catalog.Speech, Name: "Eleven Voice Changer",
		Traits: catalog.Traits{References: &catalog.References{Audio: 1, AudioRequired: true, AudioSource: true}},
		Offers: []catalog.Offer{{
			ID: elChanger, ModelID: "elevenlabs/voice-changer", Provider: catalog.ElevenLabs,
			ProviderModelID: "eleven_multilingual_sts_v2", Kind: catalog.Speech,
			InputModalities: []string{"audio"},
			Params:          map[string]catalog.Param{"voice": {Type: catalog.Text}},
			Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: catalog.InputAudio, Unit: catalog.UnitSecond, CostUSD: 0.002}}}},
		}},
	}
	r.store.offers[elIsolator] = catalog.Model{
		ID: "elevenlabs/voice-isolator", Kind: catalog.Speech, Name: "Eleven Voice Isolator",
		Traits: catalog.Traits{References: &catalog.References{Audio: 1, AudioRequired: true, AudioSource: true}},
		Offers: []catalog.Offer{{
			ID: elIsolator, ModelID: "elevenlabs/voice-isolator", Provider: catalog.ElevenLabs,
			ProviderModelID: "audio-isolation", Kind: catalog.Speech,
			InputModalities: []string{"audio"},
			Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: catalog.InputAudio, Unit: catalog.UnitSecond, CostUSD: 0.002}}}},
		}},
	}
	r.store.offers[elDubbing] = catalog.Model{
		ID: "elevenlabs/dubbing", Kind: catalog.Speech, Name: "Eleven Dubbing v2.5",
		Traits: catalog.Traits{References: &catalog.References{Audio: 1, AudioSource: true, Video: 1, Files: 1, FilesMin: 1}},
		Offers: []catalog.Offer{{
			ID: elDubbing, ModelID: "elevenlabs/dubbing", Provider: catalog.ElevenLabs,
			ProviderModelID: "dubbing_v2.5", Kind: catalog.Speech,
			InputModalities: []string{"audio", "video"},
			Params:          map[string]catalog.Param{"language": {Type: catalog.Enum, Values: []any{"es", "fr"}, Default: "es"}},
			Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: catalog.InputAudio, Unit: catalog.UnitSecond, CostUSD: 0.0367}, {Billable: catalog.InputVideo, Unit: catalog.UnitSecond, CostUSD: 0.0367}}}},
		}},
	}
	r.store.offers[elImg] = image(elImg, catalog.ElevenLabs)
	r.data.addAsset(alice, InputAsset{ID: 82, ContentType: "video/mp4", Bytes: 2 << 20, Width: 1280, Height: 720, Seconds: 10})

	// Create kept voice at ElevenLabs (IVC and bring by voice_id).
	word := `"consent":"` + voices.ConsentVersion + `"`
	resp := r.post(alice, "/api/voices", "", `{"provider":"elevenlabs","name":"Studio","source":80,`+word+`}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("elevenlabs ivc create = %d %v", resp.StatusCode, jsonOf(t, resp))
	}
	resp = r.post(alice, "/api/voices", "", `{"provider":"elevenlabs","voice_id":"JBFqnCBsd6RMkjVDRZzb",`+word+`}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("elevenlabs bring create = %d %v", resp.StatusCode, jsonOf(t, resp))
	}
	v.err = voices.ErrElevenLabsUnknownVoice
	if resp := r.post(alice, "/api/voices", "", `{"provider":"elevenlabs","voice_id":"bad",`+word+`}`); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown elevenlabs voice = %d", resp.StatusCode)
	}
	v.err = nil

	// Custom voice works on ElevenLabs TTS.
	runWord := `"voice_consent":"` + voices.ConsentVersion + `"`
	resp = r.post(alice, "/api/jobs", nextKey(), body(elTTS, "key", `"custom_voice":9`, runWord))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("elevenlabs custom_voice job = %d %v", resp.StatusCode, jsonOf(t, resp))
	}

	// The tools work on a clip, or a video, whose speakers' voices the provider
	// hears, so each goes with the person's word, as the queue and the adapter
	// ask: without it, a refusal that names the wording.
	for _, tc := range []struct {
		name, offer, input, shown string
	}{{"voice changer", elChanger, "80", "0.024"}, {"voice isolator", elIsolator, "80", "0.024"}, {"dubbing of a video", elDubbing, "82", "0.367"}} {
		settings := ""
		if tc.offer == elChanger {
			settings = `,"settings":{"voice":"JBFqnCBsd6RMkjVDRZzb"}`
		}
		resp = r.post(alice, "/api/jobs", nextKey(), `{"offer":"`+tc.offer+`","pay":"key","prompt":"","inputs":[`+tc.input+`]`+settings+`,"shown_usd":`+tc.shown+`}`)
		if m := jsonOf(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || m["error"] != "voice_consent" {
			t.Fatalf("%s without the word = %d %v", tc.name, resp.StatusCode, m)
		}
		resp = r.post(alice, "/api/jobs", nextKey(), `{"offer":"`+tc.offer+`","pay":"key","prompt":"","inputs":[`+tc.input+`]`+settings+`,`+runWord+`,"shown_usd":`+tc.shown+`}`)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s = %d %v", tc.name, resp.StatusCode, jsonOf(t, resp))
		}
		if n := r.queue.last(); n.Consent == nil || n.Consent.Version != voices.ConsentVersion || n.Consent.By != alice || n.Voice != 0 {
			t.Errorf("%s job = consent=%+v voice=%d", tc.name, n.Consent, n.Voice)
		}
	}
	if n := r.queue.last(); n.Estimate == nil {
		t.Errorf("the dubbing job has no estimate")
	}

	// Voice Changer with kept custom_voice works with voice_consent.
	resp = r.post(alice, "/api/jobs", nextKey(), `{"offer":"`+elChanger+`","pay":"key","prompt":"","inputs":[80],"custom_voice":9,`+runWord+`,"shown_usd":0.024}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("voice changer custom_voice = %d %v", resp.StatusCode, jsonOf(t, resp))
	}
	if n := r.queue.last(); n.Voice != 9 || n.Consent == nil {
		t.Errorf("voice changer custom_voice job = voice=%d consent=%+v", n.Voice, n.Consent)
	}

	// A tool reads no text: a prompt would be dropped without a word, so it
	// is refused.
	for _, offer := range []string{elChanger, elIsolator, elDubbing} {
		resp = r.post(alice, "/api/jobs", nextKey(), `{"offer":"`+offer+`","pay":"key","prompt":"make it warmer","inputs":[80],`+runWord+`,"shown_usd":0.024}`)
		if m := jsonOf(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || m["field"] != "prompt" {
			t.Errorf("%s with a prompt = %d %v", offer, resp.StatusCode, m)
		}
	}

	// ElevenLabs Flows image offer refused with 422 paid_plan_required without ImageVideo capability.
	resp = r.post(alice, "/api/jobs", nextKey(), body(elImg, "key"))
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || m["error"] != "paid_plan_required" {
		t.Fatalf("elevenlabs image without cap = %d %v", resp.StatusCode, m)
	}

	// Delete voice LeftAt elevenlabs returns 200 with message.
	v.left = catalog.ElevenLabs
	resp = r.do(alice, http.MethodDelete, "/api/voices/9", nil)
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusOK || m["left_at"] != catalog.ElevenLabs || !strings.Contains(fmt.Sprint(m["message"]), "ElevenLabs") {
		t.Fatalf("delete left_at elevenlabs = %d %v", resp.StatusCode, m)
	} else if m["message"] != i18n.T("en", "voice.left_at_elevenlabs") {
		t.Errorf("the message is %q, not the translated line", m["message"])
	}
}
