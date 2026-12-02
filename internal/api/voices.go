// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/voices"
)

// Voices are the voices people keep at a provider (docs/design.md, Voice;
// docs/agents.md, Voices): *voices.Service.
type Voices interface {
	List(ctx context.Context, user int64) ([]voices.Voice, error)
	Create(ctx context.Context, user int64, c voices.Create) (voices.Voice, error)
	Delete(ctx context.Context, user, id int64) error
	DeleteAll(ctx context.Context, user int64)
}

// Codes of the voice routes and of a voice run.
const (
	codeVoiceConsent  = "voice_consent"
	codeVoiceNotFound = "voice_not_found"
	codeVoiceInUse    = "voice_in_use"
	codeVoiceLimit    = "voice_limit"
	codeVoicePaidTier = "voice_paid_tier"
	codeVoiceUnknown  = "voice_unknown"
	codeVoiceRefused  = "voice_refused"
)

// voicesAnswer is GET /api/voices: the person's voices, and what a client
// asks before one is used or made: the wording of the consent in the
// person's language with its version, and Google's consent sentences, one
// of which the speaker reads aloud for a voice of AI Studio.
type voicesAnswer struct {
	Voices         []voices.Voice  `json:"voices"`
	ConsentVersion string          `json:"consent_version"`
	ConsentText    string          `json:"consent_text"`
	ConsentPhrases []voices.Phrase `json:"consent_phrases"`
}

// consentError is the refusal of a voice that came without the person's
// word, with what to show them and send back.
func (a *API) consentError(ctx context.Context, r *http.Request, user int64) *apiError {
	return newError(http.StatusUnprocessableEntity, codeVoiceConsent,
		"confirm that the voice is yours or that you have permission to use it: send voice_consent with consent_version").
		with("consent_version", voices.ConsentVersion).
		with("consent_text", i18n.T(a.language(ctx, r, user), "voice.consent"))
}

// listVoices answers GET /api/voices.
func (a *API) listVoices(w http.ResponseWriter, r *http.Request) {
	user, ok := a.person(w, r)
	if !ok {
		return
	}
	if a.cfg.Voices == nil {
		voicesOff().write(w)
		return
	}
	list, err := a.cfg.Voices.List(r.Context(), user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if list == nil {
		list = []voices.Voice{}
	}
	writeJSON(w, http.StatusOK, voicesAnswer{
		Voices: list, ConsentVersion: voices.ConsentVersion,
		ConsentText:    i18n.T(a.language(r.Context(), r, user), "voice.consent"),
		ConsentPhrases: voices.Phrases,
	})
}

// voiceRequest is the body of POST /api/voices.
type voiceRequest struct {
	// Provider is gemini or xai.
	Provider string `json:"provider"`
	Name     string `json:"name"`
	// Source and ConsentRecording are ids of the person's sounds (POST
	// /api/videos), for gemini.
	Source           int64 `json:"source"`
	ConsentRecording int64 `json:"consent_recording"`
	// VoiceID is a SpaceXSI custom voice's id, for xai.
	VoiceID string `json:"voice_id"`
	// Consent is the consent_version the person confirmed.
	Consent string `json:"consent"`
}

// createVoice answers POST /api/voices: 201 with the voice made at AI Studio
// from two sounds of the person's, or the SpaceXSI custom voice whose id
// they pasted, once the provider made or found it on their own key.
func (a *API) createVoice(w http.ResponseWriter, r *http.Request) {
	user, ok := a.person(w, r)
	if !ok {
		return
	}
	if a.cfg.Voices == nil {
		voicesOff().write(w)
		return
	}
	var req voiceRequest
	if e := decodeSmall(r, &req); e != nil {
		e.write(w)
		return
	}
	if req.Provider != catalog.Gemini && req.Provider != catalog.XAI {
		badRequest("provider", "voices are made at gemini or brought from xai").write(w)
		return
	}
	if !voices.Confirmed(req.Consent) {
		a.consentError(r.Context(), r, user).write(w)
		return
	}
	conns, err := a.connections(r, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if e := checkConnection(conns, req.Provider); e != nil {
		e.write(w)
		return
	}
	if req.Provider == catalog.Gemini && statusOf(conns, req.Provider) == keys.NeedsBilling {
		paidTier().write(w)
		return
	}
	v, err := a.cfg.Voices.Create(r.Context(), user, voices.Create{
		Provider: req.Provider, Name: req.Name, Source: req.Source, ConsentRecording: req.ConsentRecording,
		VoiceID: req.VoiceID, Consent: req.Consent,
	})
	if err != nil {
		a.voiceError(w, r, user, err)
		return
	}
	w.Header().Set("Location", "/api/voices/"+strconv.FormatInt(v.ID, 10))
	writeJSON(w, http.StatusCreated, v)
}

// deleteVoice answers DELETE /api/voices/{id}: 204 once the voice is gone,
// at Google too for one made there.
func (a *API) deleteVoice(w http.ResponseWriter, r *http.Request) {
	user, ok := a.person(w, r)
	if !ok {
		return
	}
	if a.cfg.Voices == nil {
		voicesOff().write(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		newError(http.StatusNotFound, codeVoiceNotFound, "no such voice").write(w)
		return
	}
	if err := a.cfg.Voices.Delete(r.Context(), user, id); err != nil {
		a.voiceError(w, r, user, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// statusOf is the status of the person's connection to provider, "" for
// none.
func statusOf(conns []keys.Connection, provider string) keys.Status {
	for _, c := range conns {
		if c.Provider == provider {
			return c.Status
		}
	}
	return ""
}

func voicesOff() *apiError {
	return newError(http.StatusServiceUnavailable, codeUnavailable, "framy keeps no voices just now")
}

func paidTier() *apiError {
	return newError(http.StatusPaymentRequired, codeVoicePaidTier,
		"Google makes voices on a paid project only; turn on billing for the key's project").with("provider", catalog.Gemini)
}

// voiceError answers a voice the service would not make, find or delete.
func (a *API) voiceError(w http.ResponseWriter, r *http.Request, user int64, err error) {
	var (
		req *voices.RequestError
		key *voices.KeyError
		pe  *voices.ProviderError
	)
	switch {
	case errors.Is(err, voices.ErrNoConsent):
		a.consentError(r.Context(), r, user).write(w)
	case errors.Is(err, voices.ErrNotFound):
		newError(http.StatusNotFound, codeVoiceNotFound, "no such voice").write(w)
	case errors.Is(err, voices.ErrInUse):
		newError(http.StatusConflict, codeVoiceInUse, voices.ErrInUse.Error()).write(w)
	case errors.Is(err, voices.ErrLimit):
		newError(http.StatusConflict, codeVoiceLimit, voices.ErrLimit.Error()).with("limit", voices.MaxPerPerson).write(w)
	case errors.Is(err, voices.ErrPaidTier):
		paidTier().write(w)
	case errors.Is(err, voices.ErrUnknownVoice):
		newError(http.StatusNotFound, codeVoiceUnknown, voices.ErrUnknownVoice.Error()).with("provider", catalog.XAI).write(w)
	case errors.Is(err, voices.ErrUnsupported):
		badRequest("provider", voices.ErrUnsupported.Error()).write(w)
	case errors.Is(err, voices.ErrOff):
		voicesOff().write(w)
	case errors.Is(err, voices.ErrUnavailable):
		e := newError(http.StatusServiceUnavailable, codeUnavailable, voices.ErrUnavailable.Error())
		e.retryAfter = time.Minute
		e.write(w)
	case errors.As(err, &req):
		newError(http.StatusUnprocessableEntity, codeBadRequest, req.Message).with("field", req.Field).write(w)
	case errors.As(err, &key):
		e := newError(http.StatusPaymentRequired, codeConnectionInvalid, "the provider refused the key; replace it").with("provider", key.Provider)
		if key.Status != "" {
			e.with("status", key.Status)
		}
		e.write(w)
	case errors.As(err, &pe):
		e := newError(http.StatusUnprocessableEntity, codeVoiceRefused, "the provider refused the voice").with("provider", pe.Provider)
		if pe.Said != "" {
			e.with("said", pe.Said)
		}
		e.write(w)
	default:
		a.internal(w, r, err)
	}
}

// voiceOf checks the voice of a voice run as POST /api/jobs takes it: the
// person's word, which a run that clones from a sound or speaks with a voice
// they keep needs, and a kept voice only on a voice run of a model at the
// voice's provider (which the queue checks again, with the voice's day,
// when it makes the job). It fills the job's voice and word.
func (a *API) voiceOf(r *http.Request, user int64, req createRequest, offer catalog.Offer, inputs []InputAsset, n *jobs.New) *apiError {
	if offer.Kind != catalog.Speech {
		// A video's sound is no voice cloned (HeyGen's lip sync).
		if req.CustomVoice != 0 {
			return badRequest("custom_voice", "only a voice model speaks with a voice of yours")
		}
		return nil
	}
	clones := false
	for _, in := range inputs {
		if strings.HasPrefix(in.ContentType, "audio/") {
			clones = true
		}
	}
	switch {
	case req.CustomVoice != 0 && offer.Provider != catalog.Gemini && offer.Provider != catalog.XAI:
		return badRequest("custom_voice", "a voice you keep speaks on a model of its provider, gemini or xai")
	case req.CustomVoice != 0 && clones:
		return badRequest("custom_voice", "a run speaks with a voice you keep or clones one from a clip, not both")
	case req.CustomVoice < 0:
		return badRequest("custom_voice", "no such voice")
	case req.CustomVoice == 0 && !clones:
		return nil
	case n.Settings["voice"] != nil:
		// The clip or the kept voice is the voice: HeyGen, Seed Audio and
		// Qwen refuse a voice of their own beside a reference.
		return badRequest("settings.voice", "a run that clones a voice or speaks with yours names no voice of the model's")
	case n.Settings["second_voice"] != nil:
		return badRequest("settings.second_voice", "a voice of yours speaks alone, not in a dialogue")
	case !voices.Confirmed(req.VoiceConsent):
		return a.consentError(r.Context(), r, user)
	}
	n.Voice = req.CustomVoice
	n.Consent = &jobs.Consent{By: user, At: a.now(), Version: voices.ConsentVersion}
	return nil
}
