// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// A custom voice is asked of SpaceXSI by its id, on the person's key, and
// read with its name. The answers are recorded in the shape of SpaceXSI's
// custom voices reference (read 2 December 2026).
func TestACustomVoiceIsFoundByItsID(t *testing.T) {
	f := newFake(t)
	f.on("GET /v1/custom-voices/k3m9x0qz", ok(`{"voice_id":"k3m9x0qz","name":"Narrator","created_at":"2026-11-30T09:00:00Z"}`))
	v, err := f.provider().CustomVoice(context.Background(), testKey, " k3m9x0qz ")
	if err != nil {
		t.Fatal(err)
	}
	if v.ID != "k3m9x0qz" || v.Name != "Narrator" {
		t.Errorf("voice %+v", v)
	}
	if s := f.last(t); s.method != "GET" || s.auth != "Bearer "+testKey {
		t.Errorf("%s with %q", s.method, s.auth)
	}
}

func TestACustomVoiceSpaceXSIDoesNotKnowIsNone(t *testing.T) {
	f := newFake(t)
	f.on("GET /v1/custom-voices/zzzzzzzz", reply{status: 404, body: `{"code":"not-found","error":"Voice not found"}`})
	if _, err := f.provider().CustomVoice(context.Background(), testKey, "zzzzzzzz"); !errors.Is(err, ErrNoSuchVoice) {
		t.Errorf("404: %v", err)
	}
	// An id that is no id is never sent.
	for _, id := range []string{"", "../tts", "a b", strings.Repeat("a", 65)} {
		if _, err := f.provider().CustomVoice(context.Background(), testKey, id); !errors.Is(err, ErrNoSuchVoice) {
			t.Errorf("%q: %v", id, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) != 1 {
		t.Errorf("%d requests", len(f.got))
	}
}

// A team without custom voices, or outside the countries SpaceXSI offers
// them in, is refused with SpaceXSI's words, and the key never reaches the
// error.
func TestACustomVoiceRefusedKeepsSpaceXSIsWords(t *testing.T) {
	f := newFake(t)
	f.on("GET /v1/custom-voices/k3m9x0qz", reply{status: 403, body: `{"code":"permission-denied","error":"Custom voices are not available in your region for key ` + testKey + `"}`})
	_, err := f.provider().CustomVoice(context.Background(), testKey, "k3m9x0qz")
	var ae *APIError
	if !errors.As(err, &ae) || !strings.Contains(ae.Said(), "not available in your region") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("the key reached the error: %v", err)
	}
	f = newFake(t)
	f.on("GET /v1/custom-voices/k3m9x0qz", ok(`{"voice_id":"other123","name":"x"}`))
	if _, err := f.provider().CustomVoice(context.Background(), testKey, "k3m9x0qz"); err == nil {
		t.Error("an answer about another voice was taken")
	}
}

// A run that speaks with a custom voice sends its id as voice_id; without
// the person's word, or beside a built-in voice, nothing is sent.
func TestACustomVoiceSpeaksARun(t *testing.T) {
	custom := func(t *testing.T, settings map[string]any) jobs.Job {
		j := speechJob(t, "Hello", settings)
		j.Voice = &jobs.Voice{ID: 2, ProviderVoiceID: "k3m9x0qz"}
		j.Consent = &jobs.Consent{By: j.UserID, At: time.Now(), Version: "voice-consent-2026-12-02"}
		return j
	}
	f := newFake(t)
	f.on("POST /v1/tts", audio(mp3))
	if _, err := f.provider().Submit(context.Background(), custom(t, nil)); err != nil {
		t.Fatal(err)
	}
	if got := f.last(t).body["voice_id"]; got != "k3m9x0qz" {
		t.Errorf("voice_id %v", got)
	}

	for name, j := range map[string]jobs.Job{
		"no consent":         func() jobs.Job { j := custom(t, nil); j.Consent = nil; return j }(),
		"a built-in besides": custom(t, map[string]any{"voice": "eve"}),
		"a bad id":           func() jobs.Job { j := custom(t, nil); j.Voice.ProviderVoiceID = "a/b"; return j }(),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			_, err := f.provider().Submit(context.Background(), j)
			assertClass(t, err, jobs.Invalid)
			if name == "no consent" && !errors.Is(err, jobs.ErrNoConsent) {
				t.Errorf("%v is not ErrNoConsent", err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.got) != 0 {
				t.Errorf("%d requests", len(f.got))
			}
		})
	}
}
