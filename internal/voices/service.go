// SPDX-License-Identifier: Apache-2.0
package voices

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/providers/gemini"
	"github.com/asterfield-dev/framy/internal/providers/xai"
	"github.com/asterfield-dev/framy/internal/storage"
)

// Keys runs a call that runs nothing on the person's key at a provider,
// and writes what the provider's answer showed about the key as the
// connection's status, as it does for a run: *keys.Service.
type Keys interface {
	Call(ctx context.Context, userID int64, provider string, call func(ctx context.Context, key string) error) error
}

// Sounds reads a sound of the person's: *storage.Store.
type Sounds interface {
	Sound(ctx context.Context, userID, assetID, limit int64) (storage.Asset, []byte, error)
}

// Gemini makes and deletes stored voices at AI Studio: *gemini.Provider.
type Gemini interface {
	CreateVoice(ctx context.Context, key string, v gemini.NewVoice) (gemini.StoredVoice, error)
	DeleteVoice(ctx context.Context, key, id string) error
}

// XAI tells whether a team has a custom voice: *xai.Provider.
type XAI interface {
	CustomVoice(ctx context.Context, key, id string) (xai.CustomVoice, error)
}

// Config is what the service works with. Sounds, Gemini and XAI may be nil:
// a voice that needs one is then ErrOff.
type Config struct {
	Pool   *pgxpool.Pool
	Keys   Keys
	Sounds Sounds
	Gemini Gemini
	XAI    XAI
	Log    *slog.Logger
	Now    func() time.Time
}

// Service keeps people's voices.
type Service struct {
	cfg   Config
	store store
	log   *slog.Logger
}

// New is the service of cfg.
func New(cfg Config) *Service {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg, store: store{pool: cfg.Pool}, log: cfg.Log}
}

// GeminiModel is the TTS model a voice of AI Studio is made for; the
// Flash-Lite model speaks with its voices too (Google's voice replication
// page, read 2 December 2026).
const GeminiModel = "gemini-3.8-flash-tts"

// maxName bounds a voice's name, as the table does.
const maxName = 64

var (
	// ErrNoConsent: the request did not carry the person's word, in the
	// wording framy asks for now (ConsentVersion).
	ErrNoConsent = errors.New("confirm that the voice is yours or that you have permission to use it")
	// ErrNotFound: no such voice of the person's.
	ErrNotFound = errors.New("no such voice")
	// ErrInUse: a queued or running job may still send the voice.
	ErrInUse = errors.New("a run that speaks with this voice is still queued or running")
	// ErrLimit: the person keeps MaxPerPerson voices already.
	ErrLimit = fmt.Errorf("you keep %d voices already; delete one first", MaxPerPerson)
	// ErrPaidTier: Google makes a voice for a project with billing only
	// (Tier 1 or higher), and the key's project has none.
	ErrPaidTier = errors.New("Google makes voices on a paid project only; turn on billing for the key's project")
	// ErrUnknownVoice: SpaceXSI knows no custom voice of that id in the
	// key's team.
	ErrUnknownVoice = errors.New("SpaceXSI knows no custom voice of that id in your team")
	// ErrUnsupported: framy keeps no voices of that provider.
	ErrUnsupported = errors.New("framy keeps voices of gemini and xai only")
	// ErrOff: framy cannot make that voice now (no storage, or the
	// provider is not set up).
	ErrOff = errors.New("framy cannot make voices of this provider just now")
	// ErrUnavailable: the provider did not answer as it should; nothing was
	// kept, and a second try may go.
	ErrUnavailable = errors.New("the provider did not answer; try again in a minute")
)

// RequestError is a request framy refuses before asking the provider: Field
// names what is wrong.
type RequestError struct {
	Field   string
	Message string
}

func (e *RequestError) Error() string { return e.Field + ": " + e.Message }

// ProviderError is a voice the provider refused to make, keep or delete,
// with its words: a clip it heard no person in, a team without custom
// voices, a region it does not serve. Said never holds a key.
type ProviderError struct {
	Provider string
	Said     string
	Err      error
}

func (e *ProviderError) Error() string { return e.Provider + " refused: " + e.Err.Error() }
func (e *ProviderError) Unwrap() error { return e.Err }

// KeyError: the person has no key at the provider that framy may use, or the
// provider refused it. Status is what the provider's answer proved of the
// key ("" when it proved nothing).
type KeyError struct {
	Provider string
	Status   string
	Err      error
}

func (e *KeyError) Error() string { return e.Provider + " key: " + e.Err.Error() }
func (e *KeyError) Unwrap() error { return e.Err }

// Create is a voice to make or bring.
type Create struct {
	// Provider is gemini (made at AI Studio from two recordings) or xai (a
	// custom voice made in SpaceXSI's console, by its id).
	Provider string
	Name     string
	// Source and ConsentRecording are files of the person's (sounds), for
	// gemini: 10 to 30 s of the speaker, and the speaker reading Google's
	// consent sentence (Phrases).
	Source, ConsentRecording int64
	// VoiceID is the custom voice's id, for xai.
	VoiceID string
	// Consent is the version of the wording the person confirmed.
	Consent string
}

// List is the person's voices that have not expired, newest first.
func (s *Service) List(ctx context.Context, user int64) ([]Voice, error) {
	return s.store.list(ctx, user)
}

// Create makes or brings a voice of the person's and keeps it. Nothing is
// asked of the provider without the person's word. The recordings stay the
// person's uploads, which go within the hour unless a run takes them
// (storage.SweepUploads): framy keeps the voice, not the clips.
func (s *Service) Create(ctx context.Context, user int64, c Create) (Voice, error) {
	if !Confirmed(c.Consent) {
		return Voice{}, ErrNoConsent
	}
	consent := jobs.Consent{By: user, At: s.cfg.Now(), Version: ConsentVersion}
	// A custom voice of SpaceXSI's may come without a name: it has one
	// there.
	name := strings.TrimSpace(c.Name)
	if (name == "" && c.Provider != catalog.XAI) || utf8.RuneCountInString(name) > maxName {
		return Voice{}, &RequestError{Field: "name", Message: fmt.Sprintf("name the voice in 1 to %d characters", maxName)}
	}
	switch c.Provider {
	case catalog.Gemini:
		return s.createGemini(ctx, user, name, c, consent)
	case catalog.XAI:
		return s.bringXAI(ctx, user, name, c, consent)
	}
	return Voice{}, ErrUnsupported
}

func (s *Service) createGemini(ctx context.Context, user int64, name string, c Create, consent jobs.Consent) (Voice, error) {
	if s.cfg.Gemini == nil || s.cfg.Sounds == nil {
		return Voice{}, ErrOff
	}
	if c.Source == 0 || c.ConsentRecording == 0 {
		return Voice{}, &RequestError{Field: "source", Message: "send source, a clip of the voice, and consent_recording, the speaker reading Google's consent sentence"}
	}
	source, err := s.recording(ctx, user, "source", c.Source, gemini.MinSourceSeconds, gemini.MaxSourceSeconds)
	if err != nil {
		return Voice{}, err
	}
	said, err := s.recording(ctx, user, "consent_recording", c.ConsentRecording, 1, gemini.MaxConsentSeconds)
	if err != nil {
		return Voice{}, err
	}
	var key string
	var made gemini.StoredVoice
	err = s.call(ctx, user, catalog.Gemini, func(ctx context.Context, k string) error {
		var err error
		key = k
		made, err = s.cfg.Gemini.CreateVoice(ctx, k, gemini.NewVoice{Model: GeminiModel, Name: name, Source: source, Consent: said})
		return err
	})
	if err != nil {
		return Voice{}, s.providerError(catalog.Gemini, err)
	}
	v := Voice{Provider: catalog.Gemini, ProviderVoiceID: made.ID, Name: name, Model: made.Model}
	if v.Model == "" {
		v.Model = GeminiModel
	}
	if !made.ExpiresAt.IsZero() {
		v.ExpiresAt = &made.ExpiresAt
	} else {
		// Google says a year after the last use; when its answer does not
		// say, framy counts the year from now.
		t := s.cfg.Now().AddDate(1, 0, 0)
		v.ExpiresAt = &t
	}
	kept, err := s.store.keep(ctx, user, v, consent)
	if err != nil {
		// Google keeps a voice framy could not write down: it goes, so
		// nothing the person cannot see or delete stays in their project.
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if derr := s.cfg.Gemini.DeleteVoice(bg, key, made.ID); derr != nil && !errors.Is(derr, gemini.ErrNoSuchVoice) {
			s.log.Error("a voice made at google was kept nowhere", "provider", catalog.Gemini, "error", derr)
		}
		return Voice{}, err
	}
	s.log.Info("voice made", "provider", catalog.Gemini, "voice", kept.ID)
	return kept, nil
}

// recording reads a sound of the person's for a voice of Google's, of
// min to max seconds.
func (s *Service) recording(ctx context.Context, user int64, field string, id int64, min, max float64) (gemini.Recording, error) {
	a, data, err := s.cfg.Sounds.Sound(ctx, user, id, 16<<20)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return gemini.Recording{}, &RequestError{Field: field, Message: "not one of your files"}
	case errors.Is(err, storage.ErrNotSound):
		return gemini.Recording{}, &RequestError{Field: field, Message: "not a sound"}
	case errors.Is(err, storage.ErrTooBig):
		return gemini.Recording{}, &RequestError{Field: field, Message: "larger than 16 MiB"}
	case err != nil:
		return gemini.Recording{}, err
	case a.Seconds <= 0:
		return gemini.Recording{}, &RequestError{Field: field, Message: "its length could not be read; send it again as WAV or MP3"}
	case a.Seconds < min || a.Seconds > max:
		return gemini.Recording{}, &RequestError{Field: field, Message: fmt.Sprintf("%.1f s long, and Google takes %g to %g s", a.Seconds, min, max)}
	}
	return gemini.Recording{ContentType: a.ContentType, Data: data}, nil
}

func (s *Service) bringXAI(ctx context.Context, user int64, name string, c Create, consent jobs.Consent) (Voice, error) {
	if s.cfg.XAI == nil {
		return Voice{}, ErrOff
	}
	id := strings.ToLower(strings.TrimSpace(c.VoiceID))
	if !xai.IsCustomVoiceID(id) {
		return Voice{}, &RequestError{Field: "voice_id", Message: "paste the id of a custom voice from SpaceXSI's console"}
	}
	var found xai.CustomVoice
	err := s.call(ctx, user, catalog.XAI, func(ctx context.Context, key string) error {
		var err error
		found, err = s.cfg.XAI.CustomVoice(ctx, key, id)
		if refused := customVoicesRefused(err); refused != nil {
			// Not the key's fault, so the key's status stays.
			return refused
		}
		return err
	})
	switch {
	case errors.Is(err, xai.ErrNoSuchVoice):
		return Voice{}, ErrUnknownVoice
	case err != nil:
		return Voice{}, s.providerError(catalog.XAI, err)
	}
	if name == "" {
		name = found.Name
		if r := []rune(name); len(r) > maxName {
			name = string(r[:maxName])
		}
	}
	if name == "" {
		name = found.ID
	}
	kept, err := s.store.keep(ctx, user, Voice{Provider: catalog.XAI, ProviderVoiceID: found.ID, Name: name}, consent)
	if err != nil {
		return Voice{}, err
	}
	s.log.Info("voice brought", "provider", catalog.XAI, "voice", kept.ID)
	return kept, nil
}

// call runs call on the person's key at provider (Keys.Call). A key framy
// may not use, or none, is a *KeyError, and call is not run.
func (s *Service) call(ctx context.Context, user int64, provider string, call func(ctx context.Context, key string) error) error {
	if s.cfg.Keys == nil {
		return &KeyError{Provider: provider, Err: errors.New("framy keeps no keys")}
	}
	called := false
	err := s.cfg.Keys.Call(ctx, user, provider, func(ctx context.Context, key string) error {
		called = true
		return call(ctx, key)
	})
	var je *jobs.Error
	if !called && errors.As(err, &je) && je.Class == jobs.Key {
		return &KeyError{Provider: provider, Err: je.Err}
	}
	return err
}

// customVoicesRefused is SpaceXSI's 403 to GET /v1/custom-voices/{id} that
// proves nothing of the key (xai.APIError.KeyStatus): a team without custom
// voices, or a key whose ACLs leave the endpoint out. Its region refusal is
// the Region class already. It is a refusal of the voice with SpaceXSI's
// words (voice_refused), not a key to replace; nil for any other answer.
func customVoicesRefused(err error) error {
	var pe *jobs.Error
	var ae *xai.APIError
	if !errors.As(err, &pe) || pe.Class != jobs.Key || !errors.As(err, &ae) ||
		ae.Status != http.StatusForbidden || ae.KeyStatus() != "" {
		return nil
	}
	return &ProviderError{Provider: catalog.XAI, Said: ae.Said(), Err: ae}
}

// providerError sorts what a provider answered to a voice: a key it
// refused, a project without billing (Google's free tier), its own trouble,
// or a refusal with its words. None of them holds the key: the adapters cut
// it out.
func (s *Service) providerError(provider string, err error) error {
	var pe *jobs.Error
	var ke *KeyError
	var pv *ProviderError
	if errors.As(err, &ke) || errors.As(err, &pv) || !errors.As(err, &pe) {
		return err
	}
	status := gemini.KeyStatusOf(err)
	switch {
	case provider == catalog.Gemini && status == gemini.StatusNeedsBilling:
		return ErrPaidTier
	case pe.Class == jobs.Key || pe.Class == jobs.Money:
		return &KeyError{Provider: provider, Status: status, Err: pe.Err}
	case pe.Class == jobs.Unavailable || pe.Class == jobs.ProviderFailed || pe.Class == jobs.RateLimited:
		s.log.Warn("a provider failed a voice", "provider", provider, "error", err)
		return ErrUnavailable
	}
	return &ProviderError{Provider: provider, Said: said(err), Err: pe.Err}
}

// said is the provider's own words in err, "" when it has none.
func said(err error) string {
	var s interface{ Said() string }
	if errors.As(err, &s) {
		return s.Said()
	}
	return ""
}

// Deleted is how a delete went.
type Deleted struct {
	// LeftAt is the provider where the voice stays though framy forgot it:
	// gemini, when no working key let framy delete it in the person's
	// Google project, where it stays until they remove it in AI Studio or
	// it expires. "" when nothing stays.
	LeftAt string
}

// Delete deletes a voice of the person's: at Google too, with their key,
// for a voice of AI Studio; a SpaceXSI custom voice stays in its console,
// where the person made it, and framy only forgets it. A voice Google no
// longer keeps is deleted all the same, and so is one Google cannot be
// asked about without a working key (Deleted.LeftAt): the person can still
// remove it in AI Studio, and keeping the row would not help them.
//
// No transaction is open while Google is asked. The voice is held first
// (store.hold: no new run can take it), then deleted at Google, then
// forgotten; if Google failed otherwise, it is released for another try.
func (s *Service) Delete(ctx context.Context, user, id int64) (Deleted, error) {
	h, err := s.store.hold(ctx, user, id)
	if err != nil {
		return Deleted{}, err
	}
	var out Deleted
	if err := s.drop(ctx, user, h.voice); err != nil {
		if !keyGone(err) {
			s.store.release(ctx, h, s.log)
			return Deleted{}, err
		}
		out.LeftAt = h.voice.Provider
		s.log.Info("a voice forgotten without a key to delete it at its provider", "provider", h.voice.Provider, "voice", h.voice.ID)
	}
	if err := s.store.forget(ctx, user, id); err != nil {
		return Deleted{}, err
	}
	return out, nil
}

// keyGone: no key framy may use let it ask the provider, or the provider
// refused it, or Google's project lost its billing.
func keyGone(err error) bool {
	var ke *KeyError
	return errors.As(err, &ke) || errors.Is(err, ErrPaidTier)
}

// drop deletes a voice at its provider, where framy made it.
func (s *Service) drop(ctx context.Context, user int64, v Voice) error {
	if v.Provider != catalog.Gemini {
		return nil
	}
	if s.cfg.Gemini == nil {
		return ErrOff
	}
	err := s.call(ctx, user, catalog.Gemini, func(ctx context.Context, key string) error {
		return s.cfg.Gemini.DeleteVoice(ctx, key, v.ProviderVoiceID)
	})
	if err == nil || errors.Is(err, gemini.ErrNoSuchVoice) {
		return nil
	}
	return s.providerError(catalog.Gemini, err)
}

// DeleteAll deletes the voices of an account that is being deleted, at
// Google as far as its key still lets framy; the rows themselves go with
// the account's (api's Forget). A voice Google would not delete is logged
// and left to expire there: the person may have removed the key already.
func (s *Service) DeleteAll(ctx context.Context, user int64) {
	all, err := s.store.all(ctx, user)
	if err != nil {
		s.log.Error("read the voices of a deleted account", "error", err)
		return
	}
	for _, v := range all {
		if err := s.drop(ctx, user, v); err != nil {
			s.log.Warn("a voice of a deleted account stays at its provider until it expires", "provider", v.Provider, "voice", v.ID, "error", err)
		}
	}
}

// Sweep deletes the voices past their day (store.sweep), for the hourly
// upkeep.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	return s.store.sweep(ctx)
}
