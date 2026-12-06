// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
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
	Delete(ctx context.Context, user, id int64) (voices.Deleted, error)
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

// voiceOut is a voice as the API answers it (agentapi.Voice).
func voiceOut(v voices.Voice) agentapi.Voice {
	return agentapi.Voice{
		ID: v.ID, Provider: v.Provider, ProviderVoiceID: v.ProviderVoiceID, Name: v.Name, Model: v.Model,
		CreatedAt: v.CreatedAt, LastUsedAt: v.LastUsedAt, ExpiresAt: v.ExpiresAt,
	}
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
	out := agentapi.Voices{
		Voices: make([]agentapi.Voice, len(list)), ConsentVersion: voices.ConsentVersion,
		ConsentText:    i18n.T(a.language(r.Context(), r, user), "voice.consent"),
		ConsentPhrases: make([]agentapi.ConsentPhrase, len(voices.Phrases)),
	}
	for i, v := range list {
		out.Voices[i] = voiceOut(v)
	}
	for i, p := range voices.Phrases {
		out.ConsentPhrases[i] = agentapi.ConsentPhrase{Locale: p.Locale, Text: p.Text}
	}
	writeJSON(w, http.StatusOK, out)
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
	var req agentapi.VoiceRequest
	if e := decodeSmall(r, &req); e != nil {
		e.write(w)
		return
	}
	if req.Provider != catalog.Gemini && req.Provider != catalog.XAI && req.Provider != catalog.ElevenLabs {
		badRequest("provider", "voices are made at gemini or elevenlabs, or brought from xai or elevenlabs").write(w)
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
	writeJSON(w, http.StatusCreated, voiceOut(v))
}

// deleteVoice answers DELETE /api/voices/{id}: 204 once the voice is gone,
// at Google too for one made there; 200 with agentapi.VoiceDeleted when
// framy forgot it but no working key let it delete it at Google, which
// says so in the person's language.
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
	d, err := a.cfg.Voices.Delete(r.Context(), user, id)
	if err != nil {
		a.voiceError(w, r, user, err)
		return
	}
	if d.LeftAt != "" {
		key := "voice.left_at_google"
		if d.LeftAt == catalog.ElevenLabs {
			key = "voice.left_at_elevenlabs"
		}
		msg := i18n.T(a.language(r.Context(), r, user), key)
		writeJSON(w, http.StatusOK, agentapi.VoiceDeleted{
			Deleted: true, LeftAt: d.LeftAt, Message: msg,
		})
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
	case errors.Is(err, voices.ErrElevenLabsUnknownVoice):
		newError(http.StatusNotFound, codeVoiceUnknown, voices.ErrElevenLabsUnknownVoice.Error()).with("provider", catalog.ElevenLabs).write(w)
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

// voiceSettings are the settings that name a voice of the model's.
var voiceSettings = []string{"voice", "second_voice"}

// isAudioSource reports whether a speech model takes an audio or video clip
// as its source input (Voice Changer, Voice Isolator, Dubbing) rather than a
// voice sample to clone.
func isAudioSource(m catalog.Model) bool {
	return m.Traits.References != nil && m.Traits.References.AudioSource
}

// ownVoice reports whether a voice run speaks with a voice that is not one
// of the model's: one the person keeps (custom_voice), or one made from its
// inputs, a sound cloned or a picture (Seed Audio's voice design).
func ownVoice(m catalog.Model, offer catalog.Offer, req createRequest, inputs []InputAsset) bool {
	return offer.Kind == catalog.Speech && (req.CustomVoice != 0 || (len(inputs) > 0 && !isAudioSource(m)))
}

// voiceOf checks the voice of a voice run as POST /api/jobs takes it: the
// person's word, which a run that clones from a sound or speaks with a voice
// they keep needs, and a kept voice only on a voice run of a model at the
// voice's provider (which the queue checks again, with the voice's day,
// when it makes the job). It fills the job's voice and word.
func (a *API) voiceOf(r *http.Request, user int64, req createRequest, m catalog.Model, offer catalog.Offer, inputs []InputAsset, n *jobs.New) *apiError {
	if offer.Kind != catalog.Speech {
		// A video's sound is no voice cloned (HeyGen's lip sync).
		if req.CustomVoice != 0 {
			return badRequest("custom_voice", "only a voice model speaks with a voice of yours")
		}
		return nil
	}
	sourceAudio := isAudioSource(m)
	if len(inputs) > 0 && !sourceAudio && n.Settings["voice"] != nil {
		// A clip or a picture sent with a voice run is the voice (HeyGen,
		// Fish, Qwen, Seed Audio), and those refuse one of their own beside
		// it (catalog.Vocabulary.Settings refuses the same for the agent API).
		return badRequest("settings.voice", "a run that speaks from a reference names no voice of the model's")
	}
	// A clip or a video among the files is a voice the run clones, as the
	// queue reads it (jobs.Clones): a voice model's reference, and a source
	// that a changer, an isolator or a dubbing works on, whose speakers' voices
	// the provider hears (a dubbing clones them from a video's soundtrack too).
	// Either way it goes with the person's word.
	clones := false
	for _, in := range inputs {
		if strings.HasPrefix(in.ContentType, "audio/") || strings.HasPrefix(in.ContentType, "video/") {
			clones = true
		}
	}
	switch {
	case req.CustomVoice != 0 && offer.Provider != catalog.Gemini && offer.Provider != catalog.XAI && offer.Provider != catalog.ElevenLabs:
		return badRequest("custom_voice", "a voice you keep speaks on a model of its provider, gemini, xai or elevenlabs")
	case req.CustomVoice != 0 && clones && !sourceAudio:
		return badRequest("custom_voice", "a run speaks with a voice you keep or clones one from a clip, not both")
	case req.CustomVoice < 0:
		return badRequest("custom_voice", "no such voice")
	case req.CustomVoice == 0 && !clones:
		return nil
	case n.Settings["voice"] != nil && (!sourceAudio || req.CustomVoice != 0):
		// The clip or the kept voice is the voice: HeyGen, Seed Audio and
		// Qwen refuse a voice of their own beside a reference. A changer's
		// voice is the one the clip is turned into, so it names one.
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
