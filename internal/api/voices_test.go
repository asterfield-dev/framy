// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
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
			c.VoiceRuns = true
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
	// The queue's refusals are the voice's.
	for err, code := range map[error]string{jobs.ErrNoVoice: "voice_not_found", jobs.ErrNoConsent: "voice_consent"} {
		r.queue.err = err
		resp := r.post(alice, "/api/jobs", nextKey(), body(geminiTTS, "key", `"custom_voice":7`, word))
		if m := jsonOf(t, resp); m["error"] != code {
			t.Errorf("%v: %d %v", err, resp.StatusCode, m)
		}
	}
}

// Until the site and the CLI show voices, a voice model is no offer.
func TestVoiceRunsAreOffUntilTurnedOn(t *testing.T) {
	r := jobRig(t)
	r.store.offers[clonerOffer] = voiceModel(clonerOffer, catalog.OpenRouter, true)
	resp := r.post(alice, "/api/jobs", nextKey(), body(clonerOffer, "key"))
	if m := jsonOf(t, resp); m["error"] != "unknown_offer" {
		t.Errorf("%d %v", resp.StatusCode, m)
	}
}

type fakeVoices struct {
	mu      sync.Mutex
	list    []voices.Voice
	created []voices.Create
	err     error
	deleted []int64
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

func (f *fakeVoices) Delete(_ context.Context, _, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return f.err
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
