// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Voices of the person's account (docs/design.md, Voice): the ones they made
// or added at ElevenLabs, which a voice run names by id, and the ones framy
// makes for them from a clip (Instant Voice Cloning, POST /v1/voices/add).
// ElevenLabs keeps a voice in the account until it is deleted. Every call is
// made on the person's own key, in the region it was found in, so a voice
// never leaves the account that made it.

const (
	// maxRecording bounds the clip a voice is made of. ElevenLabs publishes no
	// size for the API; the app takes up to 10 MB a file, and a minute of MP3
	// is under 2.
	maxRecording = 32 << 20
	// maxVoiceName bounds the name of a voice, as ElevenLabs keeps it.
	maxVoiceName = 100
	// voicePageSize and maxVoicePages bound a listing: 100 voices a page, and
	// at most a thousand of them.
	voicePageSize = 100
	maxVoicePages = 10
)

// ErrNoSuchVoice: the account keeps no voice of that id: it was deleted, or
// another account's key asks.
var ErrNoSuchVoice = errors.New("elevenlabs keeps no such voice")

// AccountVoice is a voice of the account as ElevenLabs describes it.
type AccountVoice struct {
	ID, Name, Category, PreviewURL string
	Labels                         map[string]string
}

// NewVoice is what a voice is made of.
type NewVoice struct {
	// Name is the person's name for it, as ElevenLabs keeps it.
	Name string
	// Audio is the clip of the speaker, and ContentType its media type.
	Audio       []byte
	ContentType string
	// RemoveNoise asks ElevenLabs to clean the clip first.
	RemoveNoise bool
}

// StoredVoice is a voice ElevenLabs keeps.
type StoredVoice struct {
	// ID is the voice_id a run names as its voice.
	ID   string
	Name string
	// RequiresVerification: the clip matches a protected voice of ElevenLabs'
	// library, and the voice cannot be used until its speaker is verified.
	RequiresVerification bool
}

type voiceAnswer struct {
	ID         string         `json:"voice_id"`
	Name       string         `json:"name"`
	Category   string         `json:"category"`
	PreviewURL string         `json:"preview_url"`
	Labels     map[string]any `json:"labels"`
}

func (a voiceAnswer) voice() AccountVoice {
	v := AccountVoice{ID: a.ID, Name: a.Name, Category: a.Category, PreviewURL: a.PreviewURL, Labels: map[string]string{}}
	for k, l := range a.Labels {
		if s, ok := l.(string); ok && s != "" {
			v.Labels[k] = s
		}
	}
	return v
}

// IsVoiceID reports whether id has the shape of the id of a voice.
func IsVoiceID(id string) bool { return voiceIDPattern.MatchString(id) }

// ListAccountVoices lists the voices the account made or added, not the
// premade ones every account has. Its pages are followed to a thousand voices.
func (p *Provider) ListAccountVoices(ctx context.Context, key, region string) ([]AccountVoice, error) {
	base, err := p.root(region)
	if err != nil {
		return nil, err
	}
	var out []AccountVoice
	token := ""
	for page := 0; page < maxVoicePages; page++ {
		q := url.Values{"voice_type": {"non-default"}, "page_size": {strconv.Itoa(voicePageSize)}, "include_total_count": {"false"}}
		if token != "" {
			q.Set("next_page_token", token)
		}
		req, _ := jsonRequest(http.MethodGet, "/v2/voices?"+q.Encode(), nil)
		var a struct {
			Voices        []voiceAnswer `json:"voices"`
			HasMore       bool          `json:"has_more"`
			NextPageToken string        `json:"next_page_token"`
		}
		if _, err := p.call(ctx, base, key, req, &a); err != nil {
			return nil, err
		}
		for _, v := range a.Voices {
			if voiceIDPattern.MatchString(v.ID) {
				out = append(out, v.voice())
			}
		}
		if !a.HasMore || a.NextPageToken == "" {
			break
		}
		token = a.NextPageToken
	}
	return out, nil
}

// GetVoice asks whether the account has a voice of that id, and what it is.
// A voice it lacks is ErrNoSuchVoice.
func (p *Provider) GetVoice(ctx context.Context, key, region, voiceID string) (AccountVoice, error) {
	voiceID = strings.TrimSpace(voiceID)
	if !IsVoiceID(voiceID) {
		return AccountVoice{}, ErrNoSuchVoice
	}
	base, err := p.root(region)
	if err != nil {
		return AccountVoice{}, err
	}
	req, _ := jsonRequest(http.MethodGet, "/v1/voices/"+url.PathEscape(voiceID)+"?with_settings=false", nil)
	var a voiceAnswer
	if _, err := p.call(ctx, base, key, req, &a); err != nil {
		if noVoice(err) {
			return AccountVoice{}, ErrNoSuchVoice
		}
		return AccountVoice{}, err
	}
	if a.ID != "" && a.ID != voiceID {
		return AccountVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("elevenlabs answered about another voice")}
	}
	a.ID = voiceID
	return a.voice(), nil
}

// CreateVoice makes a voice of the person's in their account from a clip
// (Instant Voice Cloning). A key whose plan has no cloning, or a wrong one, is
// a *jobs.Error as a run's is. The clip is the person's, sent with their word
// that the voice is theirs or that they may use it, which the caller holds
// (voices.ConsentVersion).
func (p *Provider) CreateVoice(ctx context.Context, key, region string, v NewVoice) (StoredVoice, error) {
	name := strings.TrimSpace(v.Name)
	switch {
	case name == "":
		return StoredVoice{}, refused("the voice has no name")
	case len([]rune(name)) > maxVoiceName:
		return StoredVoice{}, refused("the name of the voice is longer than %d characters", maxVoiceName)
	case len(v.Audio) == 0:
		return StoredVoice{}, refused("the clip of the voice is empty")
	case len(v.Audio) > maxRecording:
		return StoredVoice{}, refused("the clip of the voice is larger than %d MiB", maxRecording>>20)
	case kindOf(v.ContentType) != "audio":
		return StoredVoice{}, refused("the clip of the voice is not a sound")
	}
	base, err := p.root(region)
	if err != nil {
		return StoredVoice{}, err
	}
	fields := []field{{"name", name}}
	if v.RemoveNoise {
		fields = append(fields, field{"remove_background_noise", "true"})
	}
	req, err := formRequest(http.MethodPost, "/v1/voices/add", fields, filePart{
		field: "files", filename: "voice" + extension(v.ContentType), contentType: canonicalType(v.ContentType), data: v.Audio,
	})
	if err != nil {
		return StoredVoice{}, err
	}
	var a struct {
		ID                   string `json:"voice_id"`
		RequiresVerification bool   `json:"requires_verification"`
	}
	if _, err := p.call(ctx, base, key, req, &a); err != nil {
		return StoredVoice{}, err
	}
	if !voiceIDPattern.MatchString(a.ID) {
		return StoredVoice{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("elevenlabs made a voice and named no voice_id for it")}
	}
	return StoredVoice{ID: a.ID, Name: name, RequiresVerification: a.RequiresVerification}, nil
}

// DeleteVoice deletes a voice of the account. A voice it does not keep is
// ErrNoSuchVoice, which a caller deleting it takes as done.
func (p *Provider) DeleteVoice(ctx context.Context, key, region, voiceID string) error {
	if !IsVoiceID(voiceID) {
		return ErrNoSuchVoice
	}
	base, err := p.root(region)
	if err != nil {
		return err
	}
	req, _ := jsonRequest(http.MethodDelete, "/v1/voices/"+url.PathEscape(voiceID), nil)
	if _, err := p.call(ctx, base, key, req, nil); err != nil {
		if noVoice(err) {
			return ErrNoSuchVoice
		}
		return err
	}
	return nil
}

// noVoice reports whether an answer says the voice is not in the account:
// a 404, or the 400 or 422 that names voice_not_found.
func noVoice(err error) bool {
	var pe *jobs.Error
	var ae *APIError
	if !errors.As(err, &pe) || !errors.As(pe.Err, &ae) {
		return false
	}
	return ae.Status == http.StatusNotFound || strings.Contains(strings.ToLower(ae.Code), "voice_not_found")
}
