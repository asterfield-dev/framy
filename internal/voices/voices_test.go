// SPDX-License-Identifier: Apache-2.0
package voices

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/providers/gemini"
	"github.com/asterfield-dev/framy/internal/providers/xai"
	"github.com/asterfield-dev/framy/internal/storage"
)

// The version names the wording: a new wording is a new version, so what a
// person agreed to can be read from what a job or a voice keeps. When the
// English changes, change ConsentVersion and the sum here together.
func TestConsentVersionFollowsTheWording(t *testing.T) {
	const sum = "fe81a0a7705b0fcec5439cd2808d458015fdd99208afb3e47514b9c351e9e18a"
	if textSum() != sum || ConsentVersion != "voice-consent-2026-12-02" {
		t.Errorf("the wording or its version changed alone: sum %s, version %s", textSum(), ConsentVersion)
	}
	if got := i18n.T("en", "voice.consent"); got != ConsentText {
		t.Errorf("the site says %q, the agent API %q", got, ConsentText)
	}
	if !Confirmed(" " + ConsentVersion) {
		t.Error("the version is not confirmed")
	}
	for _, v := range []string{"", "yes", "true", "voice-consent-2025-01-01"} {
		if Confirmed(v) {
			t.Errorf("%q confirmed", v)
		}
	}
}

func TestGooglesPhrasesAreThirtyWithEnglishAmongThem(t *testing.T) {
	if len(Phrases) != 30 {
		t.Errorf("%d phrases", len(Phrases))
	}
	seen := map[string]bool{}
	for _, p := range Phrases {
		if p.Locale == "" || strings.TrimSpace(p.Text) == "" || seen[p.Locale] {
			t.Errorf("phrase %+v", p)
		}
		seen[p.Locale] = true
	}
	if !seen["en-US"] || !seen["ru-RU"] {
		t.Error("en-US or ru-RU is missing")
	}
}

type fakeKeys struct {
	key string
	err error
}

func (k fakeKeys) Call(ctx context.Context, _ int64, _ string, call func(context.Context, string) error) error {
	if k.err != nil {
		return k.err
	}
	return call(ctx, k.key)
}

type fakeSounds map[int64]storage.Asset

func (s fakeSounds) Sound(_ context.Context, user, id, limit int64) (storage.Asset, []byte, error) {
	a, ok := s[id]
	switch {
	case !ok || a.UserID != user:
		return storage.Asset{}, nil, storage.ErrNotFound
	case !strings.HasPrefix(a.ContentType, "audio/"):
		return storage.Asset{}, nil, storage.ErrNotSound
	case a.Bytes > limit:
		return storage.Asset{}, nil, storage.ErrTooBig
	}
	return a, []byte("sound"), nil
}

type fakeGemini struct {
	made    []gemini.NewVoice
	key     string
	err     error
	deleted []string
}

func (g *fakeGemini) CreateVoice(_ context.Context, key string, v gemini.NewVoice) (gemini.StoredVoice, error) {
	g.made, g.key = append(g.made, v), key
	if g.err != nil {
		return gemini.StoredVoice{}, g.err
	}
	return gemini.StoredVoice{ID: "voice_new", Model: v.Model}, nil
}

func (g *fakeGemini) DeleteVoice(_ context.Context, _, id string) error {
	g.deleted = append(g.deleted, id)
	return nil
}

type fakeXAI struct {
	asked []string
	err   error
}

func (x *fakeXAI) CustomVoice(_ context.Context, _, id string) (xai.CustomVoice, error) {
	x.asked = append(x.asked, id)
	return xai.CustomVoice{ID: id, Name: "Narrator"}, x.err
}

type fakeElevenLabs struct {
	made    []struct{ key, region, name, ct string }
	asked   []struct{ key, region, id string }
	deleted []struct{ key, region, id string }
	err     error
	delErr  error
	// needsVerification: the voice it makes cannot speak before it is verified.
	needsVerification bool
}

func (e *fakeElevenLabs) CreateVoice(_ context.Context, key, region, name string, _ []byte, ct string, _ bool) (ElevenLabsVoice, error) {
	e.made = append(e.made, struct{ key, region, name, ct string }{key, region, name, ct})
	if e.err != nil {
		return ElevenLabsVoice{}, e.err
	}
	return ElevenLabsVoice{ID: "el_voice_new", Name: name, RequiresVerification: e.needsVerification}, nil
}

func (e *fakeElevenLabs) GetVoice(_ context.Context, key, region, id string) (ElevenLabsVoice, error) {
	e.asked = append(e.asked, struct{ key, region, id string }{key, region, id})
	if e.err != nil {
		return ElevenLabsVoice{}, e.err
	}
	return ElevenLabsVoice{ID: id, Name: "Eleven Narrator"}, nil
}

func (e *fakeElevenLabs) DeleteVoice(_ context.Context, key, region, id string) error {
	e.deleted = append(e.deleted, struct{ key, region, id string }{key, region, id})
	return e.delErr
}

type fakeKeysWithRegion struct {
	key, region string
	err         error
}

func (k fakeKeysWithRegion) Call(ctx context.Context, user int64, provider string, call func(context.Context, string) error) error {
	return k.CallRegion(ctx, user, provider, func(ctx context.Context, key, _ string) error { return call(ctx, key) })
}

func (k fakeKeysWithRegion) CallRegion(ctx context.Context, _ int64, _ string, call func(context.Context, string, string) error) error {
	if k.err != nil {
		return k.err
	}
	return call(ctx, k.key, k.region)
}

type notFoundErr struct{}

func (notFoundErr) Error() string   { return "not found" }
func (notFoundErr) HTTPStatus() int { return http.StatusNotFound }

const alice = 1001

func rig(g *fakeGemini, x *fakeXAI, log *bytes.Buffer) *Service {
	return rigAll(g, x, &fakeElevenLabs{}, log)
}

func rigAll(g *fakeGemini, x *fakeXAI, e *fakeElevenLabs, log *bytes.Buffer) *Service {
	sounds := fakeSounds{
		1: {ID: 1, UserID: alice, ContentType: "audio/wav", Bytes: 1 << 20, Seconds: 15},
		2: {ID: 2, UserID: alice, ContentType: "audio/mpeg", Bytes: 1 << 18, Seconds: 8},
		3: {ID: 3, UserID: alice, ContentType: "audio/wav", Bytes: 1 << 20, Seconds: 5},
		4: {ID: 4, UserID: alice, ContentType: "audio/wav", Bytes: 1 << 20, Seconds: 45},
		5: {ID: 5, UserID: alice, ContentType: "image/png", Bytes: 1 << 10},
		6: {ID: 6, UserID: 2002, ContentType: "audio/wav", Bytes: 1 << 20, Seconds: 15},
		7: {ID: 7, UserID: alice, ContentType: "audio/wav", Bytes: 1 << 20},
	}
	cfg := Config{Keys: fakeKeys{key: "AIzaSyTESTKEY-not-a-real-one-0123456789"}, Sounds: sounds, Gemini: g, XAI: x, ElevenLabs: e,
		Now: func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }}
	if log != nil {
		cfg.Log = slog.New(slog.NewTextHandler(log, nil))
	}
	return New(cfg)
}

// Nothing is asked of a provider without the person's word in the wording
// framy asks for now, nor of recordings Google would not take.
func TestAVoiceIsRefusedBeforeTheProviderIsAsked(t *testing.T) {
	g, x := &fakeGemini{}, &fakeXAI{}
	s := rig(g, x, nil)
	for name, tc := range map[string]struct {
		c     Create
		field string
		err   error
	}{
		"no consent":            {Create{Provider: catalog.Gemini, Name: "a", Source: 1, ConsentRecording: 2}, "", ErrNoConsent},
		"an old consent":        {Create{Provider: catalog.XAI, VoiceID: "k3m9x0qz", Consent: "voice-consent-2020"}, "", ErrNoConsent},
		"another provider":      {Create{Provider: catalog.OpenRouter, Name: "a", Consent: ConsentVersion}, "", ErrUnsupported},
		"no name":               {Create{Provider: catalog.Gemini, Source: 1, ConsentRecording: 2, Consent: ConsentVersion}, "name", nil},
		"a long name":           {Create{Provider: catalog.Gemini, Name: strings.Repeat("я", 65), Source: 1, ConsentRecording: 2, Consent: ConsentVersion}, "name", nil},
		"no consent recording":  {Create{Provider: catalog.Gemini, Name: "a", Source: 1, Consent: ConsentVersion}, "source", nil},
		"a short source":        {Create{Provider: catalog.Gemini, Name: "a", Source: 3, ConsentRecording: 2, Consent: ConsentVersion}, "source", nil},
		"a long source":         {Create{Provider: catalog.Gemini, Name: "a", Source: 4, ConsentRecording: 2, Consent: ConsentVersion}, "source", nil},
		"a source of no length": {Create{Provider: catalog.Gemini, Name: "a", Source: 7, ConsentRecording: 2, Consent: ConsentVersion}, "source", nil},
		"a picture":             {Create{Provider: catalog.Gemini, Name: "a", Source: 1, ConsentRecording: 5, Consent: ConsentVersion}, "consent_recording", nil},
		"another's clip":        {Create{Provider: catalog.Gemini, Name: "a", Source: 6, ConsentRecording: 2, Consent: ConsentVersion}, "source", nil},
		"a long consent":        {Create{Provider: catalog.Gemini, Name: "a", Source: 1, ConsentRecording: 4, Consent: ConsentVersion}, "consent_recording", nil},
		"a path for an id":      {Create{Provider: catalog.XAI, VoiceID: "../tts", Consent: ConsentVersion}, "voice_id", nil},
		"eleven no source/id":   {Create{Provider: catalog.ElevenLabs, Name: "a", Consent: ConsentVersion}, "source", nil},
		"eleven both source/id": {Create{Provider: catalog.ElevenLabs, Name: "a", Source: 1, VoiceID: "abc", Consent: ConsentVersion}, "source", nil},
		"eleven ivc no name":    {Create{Provider: catalog.ElevenLabs, Source: 1, Consent: ConsentVersion}, "name", nil},
		"eleven ivc picture":    {Create{Provider: catalog.ElevenLabs, Name: "a", Source: 5, Consent: ConsentVersion}, "source", nil},
		"eleven ivc zero secs":  {Create{Provider: catalog.ElevenLabs, Name: "a", Source: 7, Consent: ConsentVersion}, "source", nil},
		"eleven bad id":         {Create{Provider: catalog.ElevenLabs, VoiceID: "../tts", Consent: ConsentVersion}, "voice_id", nil},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Create(context.Background(), alice, tc.c)
			var re *RequestError
			switch {
			case tc.err != nil && !errors.Is(err, tc.err):
				t.Errorf("%v, want %v", err, tc.err)
			case tc.err == nil && (!errors.As(err, &re) || re.Field != tc.field):
				t.Errorf("%v, want a refusal of %s", err, tc.field)
			}
		})
	}
	if len(g.made) != 0 || len(x.asked) != 0 {
		t.Errorf("the providers were asked: %d, %d", len(g.made), len(x.asked))
	}
}

// What a provider answers is sorted: Google's free tier is its own refusal,
// a refused key a key's, Google's own trouble a second try, and a refusal
// keeps the provider's words.
func TestAProvidersAnswerIsSorted(t *testing.T) {
	for name, tc := range map[string]struct {
		err   error
		check func(error) bool
	}{
		"the free tier": {&jobs.Error{Class: jobs.Key, Err: &gemini.KeyError{Status: gemini.StatusNeedsBilling}},
			func(err error) bool { return errors.Is(err, ErrPaidTier) }},
		"a bad key": {&jobs.Error{Class: jobs.Key, Err: &gemini.KeyError{Status: gemini.StatusInvalid}},
			func(err error) bool { var k *KeyError; return errors.As(err, &k) && k.Status == gemini.StatusInvalid }},
		"down": {&jobs.Error{Class: jobs.Unavailable, Err: errors.New("503")},
			func(err error) bool { return errors.Is(err, ErrUnavailable) }},
		"a synthetic clip": {&jobs.Error{Class: jobs.Refused, Err: &gemini.APIError{Status: 400, Message: "synthetic speech"}},
			func(err error) bool { var p *ProviderError; return errors.As(err, &p) && p.Said == "synthetic speech" }},
	} {
		t.Run(name, func(t *testing.T) {
			s := rig(&fakeGemini{err: tc.err}, &fakeXAI{}, nil)
			_, err := s.Create(context.Background(), alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
			if !tc.check(err) {
				t.Errorf("%v (%T)", err, err)
			}
		})
	}
	// A key framy may not use is the key's refusal, and nothing is asked.
	g := &fakeGemini{}
	s := rig(g, &fakeXAI{}, nil)
	s.cfg.Keys = fakeKeys{err: &jobs.Error{Class: jobs.Key, Err: errors.New("the person has no Gemini key")}}
	_, err := s.Create(context.Background(), alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	var k *KeyError
	if !errors.As(err, &k) || len(g.made) != 0 {
		t.Errorf("%v, %d asked", err, len(g.made))
	}
	// SpaceXSI's unknown id is its own refusal.
	x := &fakeXAI{err: xai.ErrNoSuchVoice}
	if _, err := rig(&fakeGemini{}, x, nil).Create(context.Background(), alice, Create{Provider: catalog.XAI, VoiceID: "K3M9X0QZ", Consent: ConsentVersion}); !errors.Is(err, ErrUnknownVoice) {
		t.Errorf("%v", err)
	}
	if len(x.asked) != 1 || x.asked[0] != "k3m9x0qz" {
		t.Errorf("asked %v: SpaceXSI's ids are lower case", x.asked)
	}
}

// SpaceXSI's 403 to a custom voice that proves nothing of the key (a team
// without custom voices) is a refusal of the voice with its words, not a
// key to replace; a blocked team is a key's, and a region a refusal too.
func TestSpaceXSIsForbiddenCustomVoiceIsNoBadKey(t *testing.T) {
	forbidden := func(msg string, class jobs.Class) error {
		return &jobs.Error{Class: class, Err: &xai.APIError{Status: http.StatusForbidden, Code: "permission-denied", Message: msg}}
	}
	for name, tc := range map[string]struct {
		err   error
		check func(error) bool
	}{
		"no custom voices": {forbidden("Custom voices are not enabled for this team", jobs.Key), func(err error) bool {
			var p *ProviderError
			return errors.As(err, &p) && p.Provider == catalog.XAI && p.Said == "Custom voices are not enabled for this team"
		}},
		"a region": {forbidden("This feature is not available in your region", jobs.Region), func(err error) bool {
			var p *ProviderError
			return errors.As(err, &p) && p.Said == "This feature is not available in your region"
		}},
		"a blocked team": {forbidden("The team is blocked", jobs.Key), func(err error) bool {
			var k *KeyError
			return errors.As(err, &k) && k.Status == "invalid"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := rig(&fakeGemini{}, &fakeXAI{err: tc.err}, nil).Create(context.Background(), alice, Create{Provider: catalog.XAI, VoiceID: "k3m9x0qz", Consent: ConsentVersion})
			if !tc.check(err) {
				t.Errorf("%v (%T)", err, err)
			}
			var je *jobs.Error
			if name == "no custom voices" && errors.As(err, &je) {
				t.Error("the refusal still reads as a key's to the store of keys")
			}
		})
	}
}

// The recordings go to Google as they are kept, with the model and name,
// and the key never reaches a log line or an error.
func TestTheRecordingsGoToGoogleAndTheKeyNowhere(t *testing.T) {
	const key = "AIzaSyTESTKEY-not-a-real-one-0123456789"
	var log bytes.Buffer
	g := &fakeGemini{err: &jobs.Error{Class: jobs.Unavailable, Err: errors.New("503 for <key>")}}
	s := rig(g, &fakeXAI{}, &log)
	_, err := s.Create(context.Background(), alice, Create{Provider: catalog.Gemini, Name: " Mine ", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if len(g.made) != 1 || g.key != key {
		t.Fatalf("made %d with %q", len(g.made), g.key)
	}
	v := g.made[0]
	if v.Model != GeminiModel || v.Name != "Mine" || v.Source.ContentType != "audio/wav" || v.Consent.ContentType != "audio/mpeg" {
		t.Errorf("sent %+v", v)
	}
	if strings.Contains(log.String(), key) || strings.Contains(err.Error(), key) {
		t.Errorf("the key reached the log or the error: %s", log.String())
	}
	if !strings.Contains(log.String(), "a provider failed a voice") {
		t.Errorf("the failure was not logged: %s", log.String())
	}
}

func TestElevenLabsRegionAndErrors(t *testing.T) {
	el := &fakeElevenLabs{err: &jobs.Error{Class: jobs.Unavailable, Err: errors.New("503")}}
	s := rigAll(&fakeGemini{}, &fakeXAI{}, el, nil)
	s.cfg.Keys = fakeKeysWithRegion{key: "sk_test_1234567890abcdef", region: "eu"}

	// IVC forwards the key, region, name and sound content type.
	_, err := s.Create(context.Background(), alice, Create{Provider: catalog.ElevenLabs, Name: " Studio ", Source: 1, Consent: ConsentVersion})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("ivc error = %v, want ErrUnavailable", err)
	}
	if len(el.made) != 1 || el.made[0].region != "eu" || el.made[0].name != "Studio" || el.made[0].ct != "audio/wav" {
		t.Errorf("made = %+v", el.made)
	}

	// Bring by voice_id forwards exact case and region, and translates 404 to ErrElevenLabsUnknownVoice.
	el.err = notFoundErr{}
	_, err = s.Create(context.Background(), alice, Create{Provider: catalog.ElevenLabs, VoiceID: "JBFqnCBsd6RMkjVDRZzb", Consent: ConsentVersion})
	if !errors.Is(err, ErrElevenLabsUnknownVoice) {
		t.Fatalf("bring 404 = %v, want ErrElevenLabsUnknownVoice", err)
	}
	if len(el.asked) != 1 || el.asked[0].id != "JBFqnCBsd6RMkjVDRZzb" || el.asked[0].region != "eu" {
		t.Errorf("asked = %+v", el.asked)
	}

	// Keys.List region fallback also works when Keys does not implement KeysRegion.
	type listKeys struct {
		fakeKeys
		conns []keys.Connection
	}
	_ = listKeys{} // compile check; test drop directly below.

	// drop deletes IVC voices at ElevenLabs, ignores 404, and skips voices brought by ID.
	el.err = nil
	if err := s.drop(context.Background(), alice, Voice{Provider: catalog.ElevenLabs, ProviderVoiceID: "brought_id"}); err != nil {
		t.Errorf("drop brought voice = %v", err)
	}
	if len(el.deleted) != 0 {
		t.Errorf("brought voice was deleted at provider: %+v", el.deleted)
	}
	el.delErr = notFoundErr{}
	if err := s.drop(context.Background(), alice, Voice{Provider: catalog.ElevenLabs, ProviderVoiceID: "el_voice_new", Model: elevenLabsIVCModel}); err != nil {
		t.Errorf("drop 404 = %v", err)
	}
	if len(el.deleted) != 1 || el.deleted[0].id != "el_voice_new" || el.deleted[0].region != "eu" {
		t.Errorf("deleted = %+v", el.deleted)
	}
}

// A voice ElevenLabs made but will not let speak before it is verified is not
// kept, and is deleted from the person's account; the person is told why.
func TestAnUnverifiedElevenLabsVoiceIsDeletedAndNotKept(t *testing.T) {
	el := &fakeElevenLabs{needsVerification: true}
	s := rigAll(&fakeGemini{}, &fakeXAI{}, el, nil)
	s.cfg.Keys = fakeKeysWithRegion{key: "sk_test_1234567890abcdef", region: "eu"}
	_, err := s.Create(context.Background(), alice, Create{Provider: catalog.ElevenLabs, Name: "Studio", Source: 1, Consent: ConsentVersion})
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.Provider != catalog.ElevenLabs || !strings.Contains(pe.Said, "verification") {
		t.Fatalf("error = %v (%T)", err, err)
	}
	if len(el.deleted) != 1 || el.deleted[0].id != "el_voice_new" || el.deleted[0].region != "eu" {
		t.Errorf("deleted = %+v", el.deleted)
	}
}

func TestAnElevenLabsVoiceIdHasTheProvidersShape(t *testing.T) {
	el := &fakeElevenLabs{}
	s := rigAll(&fakeGemini{}, &fakeXAI{}, el, nil)
	s.cfg.Keys = fakeKeysWithRegion{key: "sk_test_1234567890abcdef", region: ""}
	for _, id := range []string{"a/b", "../x", strings.Repeat("a", 65), "a b"} {
		_, err := s.Create(context.Background(), alice, Create{Provider: catalog.ElevenLabs, VoiceID: id, Consent: ConsentVersion})
		var re *RequestError
		if !errors.As(err, &re) || re.Field != "voice_id" {
			t.Errorf("%q: %v", id, err)
		}
	}
	if len(el.asked) != 0 {
		t.Errorf("ElevenLabs was asked about %+v", el.asked)
	}
}
