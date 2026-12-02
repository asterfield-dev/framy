// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Voices of AI Studio (docs/design.md, Voice): a voice replicated from a
// clip of a person, which Google keeps in the key's project as voice_...
// until a year after it was last used, and which a voice run names as its
// voice. Google asks for two recordings of the same adult speaker: 10 to
// 30 s of natural speech, and the speaker reading Google's consent sentence
// (voices.Phrases). It takes them inline, in base64, and checks that they
// are a person and not synthetic speech. A paid project only (Tier 1 or
// higher). framy keeps the voice (store true) rather than the 7-day
// voicekey_: a stored voice can be deleted at once, and a key would need
// framy to keep the clips to make it again every week.

// Limits of a recording sent to make a voice. Google publishes no size; a
// 30 s WAV of framy's (48 kHz, 16 bits, stereo) is under 6 MB.
const (
	// MinSourceSeconds and MaxSourceSeconds bound the clip a voice is made
	// of, as Google's page asks.
	MinSourceSeconds = 10
	MaxSourceSeconds = 30
	// MaxConsentSeconds bounds the recording of the consent sentence: the
	// longest of them takes some 15 s to read.
	MaxConsentSeconds = 30
	// maxRecording bounds one recording sent.
	maxRecording = 16 << 20
	// maxVoiceAnswer bounds the answer about a voice: a Voice resource,
	// with no audio for a replicated one.
	maxVoiceAnswer = 1 << 20
)

// Recording is a sound sent to make a voice: its media type and bytes.
type Recording struct {
	ContentType string
	Data        []byte
}

// NewVoice is what a voice is made of.
type NewVoice struct {
	// Model is the TTS model the voice is for: gemini-3.8-flash-tts, whose
	// voices the Flash-Lite model speaks with too.
	Model string
	// Name is the person's name for it, as Google keeps it.
	Name string
	// Source is the clip of the speaker, Consent the speaker reading
	// Google's consent sentence.
	Source, Consent Recording
}

// StoredVoice is a voice Google keeps.
type StoredVoice struct {
	// ID is voice_..., what a run names as its voice.
	ID    string
	Model string
	// ExpiresAt is when Google drops it unless it is used: a year after its
	// last use. Zero when the answer did not say.
	ExpiresAt time.Time
}

// voiceID is the shape of the id of a stored voice: voice_ and letters,
// digits, _ or -. It keeps an id from becoming a path.
var voiceID = regexp.MustCompile(`^voice_[A-Za-z0-9_-]{1,200}$`)

// IsVoiceID reports whether id is the id of a stored voice.
func IsVoiceID(id string) bool { return voiceID.MatchString(id) }

type voiceBody struct {
	Store bool     `json:"store"`
	Voice voiceDef `json:"voice"`
}

type voiceDef struct {
	Model       string      `json:"model,omitempty"`
	Type        string      `json:"type"`
	DisplayName string      `json:"display_name,omitempty"`
	Replicated  *replicated `json:"replicated,omitempty"`
}

type replicated struct {
	SourceAudio  inlineAudio `json:"source_audio"`
	ConsentAudio inlineAudio `json:"consent_audio"`
}

type inlineAudio struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

// voiceAnswer is the part of a Voice resource framy reads. The id may come
// as id or as name ("voices/voice_..."), as Google's resources write it.
type voiceAnswer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Model      string `json:"model"`
	ExpireTime string `json:"expire_time"`
}

// CreateVoice makes a stored voice of the person's on their key. Google's
// answer to a key it will not do this for is a *jobs.Error as a run's is: a
// project with no billing (the free tier) is a KeyError of status
// needs_billing, a wrong key one of invalid. Nothing is paid for a voice
// Google does not make; whether making one is billed, Google does not say
// (research of 2 December 2026), and its answer reports no usage.
func (p *Provider) CreateVoice(ctx context.Context, key string, v NewVoice) (StoredVoice, error) {
	for _, r := range []struct {
		what string
		rec  Recording
	}{{"the clip of the voice", v.Source}, {"the recording of the consent sentence", v.Consent}} {
		switch {
		case len(r.rec.Data) == 0:
			return StoredVoice{}, refused("%s is empty", r.what)
		case len(r.rec.Data) > maxRecording:
			return StoredVoice{}, refused("%s is larger than %d MiB", r.what, maxRecording>>20)
		case !strings.HasPrefix(r.rec.ContentType, "audio/"):
			return StoredVoice{}, refused("%s is not a sound", r.what)
		}
	}
	body, err := json.Marshal(voiceBody{Store: true, Voice: voiceDef{
		Model: v.Model, Type: "replicated", DisplayName: v.Name,
		Replicated: &replicated{
			SourceAudio:  inlineAudio{MimeType: v.Source.ContentType, Data: base64.StdEncoding.EncodeToString(v.Source.Data)},
			ConsentAudio: inlineAudio{MimeType: v.Consent.ContentType, Data: base64.StdEncoding.EncodeToString(v.Consent.Data)},
		},
	}})
	if err != nil {
		return StoredVoice{}, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	raw, err := p.do(ctx, key, http.MethodPost, "/voices", body, maxVoiceAnswer)
	if err != nil {
		return StoredVoice{}, err
	}
	var a voiceAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return StoredVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the voice gemini made: %w", err)}
	}
	id := a.ID
	if id == "" {
		id = strings.TrimPrefix(a.Name, "voices/")
	}
	if !IsVoiceID(id) {
		return StoredVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("gemini made a voice and named no voice_ id for it")}
	}
	out := StoredVoice{ID: id, Model: a.Model}
	if t, err := time.Parse(time.RFC3339Nano, a.ExpireTime); err == nil {
		out.ExpiresAt = t
	}
	return out, nil
}

// ErrNoSuchVoice: Google keeps no voice of that id in the key's project:
// it was deleted, it expired, or another project's key asks.
var ErrNoSuchVoice = errors.New("gemini keeps no such voice")

// DeleteVoice deletes a stored voice at Google. A voice Google does not
// keep is ErrNoSuchVoice, which a caller deleting it takes as done.
func (p *Provider) DeleteVoice(ctx context.Context, key, id string) error {
	if !IsVoiceID(id) {
		return ErrNoSuchVoice
	}
	_, err := p.do(ctx, key, http.MethodDelete, "/voices/"+url.PathEscape(id), nil, maxVoiceAnswer)
	var pe *jobs.Error
	var ae *APIError
	switch {
	case errors.As(err, &pe) && errors.As(pe.Err, &ae) && ae.Status == http.StatusNotFound:
		return ErrNoSuchVoice
	case errors.As(err, &pe) && errors.As(pe.Err, &ae) && ae.Status == http.StatusNoContent:
		// A delete may answer with no body at all.
		return nil
	}
	return err
}
