// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// The voice tools work on the person's clip: the voice changer speaks it in
// another voice, the voice isolator takes the noise and the music out of it,
// and dubbing speaks it in another language. A clip of the person's is a
// sound framy sends to ElevenLabs, so each tool asks for the person's word
// for it as a voice run does (jobs.CheckVoice), and one that already holds it
// is never asked twice.
//
// ElevenLabs reports no figure for the changer or the isolator, which it bills
// by the seconds of the clip, and framy does not read a clip's length from its
// bytes, so their cost stays nil and the job keeps its estimate.

const (
	// dubbingRate is the price of a second of dubbing, $2.20 a minute of
	// automated dubbing, 2.5's as v2's (catalog/elevenlabs.yaml).
	dubbingRate = 0.0367
	// defaultCloning is the cloning strength ElevenLabs dubs with when none is
	// set.
	defaultCloning = 7
	// maxKeyterms and its kin are the limits of Dubbing's keyterms.
	maxKeyterms     = 1000
	maxKeytermChars = 50
	maxKeytermWords = 5
)

// oneClip checks that the run takes one file of the given kinds and returns
// its index. The run's text is not used.
func oneClip(j jobs.Job, kinds ...string) (jobs.Input, error) {
	of := j.Offer
	if len(j.Inputs) != 1 {
		return jobs.Input{}, refused("%s takes one file, and the run has %d", of.ID, len(j.Inputs))
	}
	in := j.Inputs[0]
	k := kindOf(in.ContentType)
	for _, want := range kinds {
		if k == want {
			return in, nil
		}
	}
	return jobs.Input{}, refused("%s takes %s, and the file is %q", of.ID, strings.Join(kinds, " or "), in.ContentType)
}

// convertPlan builds POST /v1/voice-changer/{voice_id}: the clip, the model
// and the voice settings as a JSON string, as the endpoint takes them.
func convertPlan(j jobs.Job) (plan, error) {
	of := j.Offer
	if err := jobs.CheckVoice(j); err != nil {
		return plan{}, err
	}
	if _, err := oneClip(j, "audio"); err != nil {
		return plan{}, err
	}
	r, err := readVoiceRun(j, []string{"stability", "similarity_boost", "style", "use_speaker_boost"})
	if err != nil {
		return plan{}, err
	}
	if r.second != "" || r.language != "" || r.norm != "" || r.effects != nil {
		return plan{}, refused("%s changes the voice of a clip and takes no such setting", of.ID)
	}
	controls, err := changerFields(of.ID, r.changer)
	if err != nil {
		return plan{}, err
	}
	voice, err := voiceID(of.ID, j.Voice, r.voice)
	if err != nil {
		return plan{}, err
	}
	// model_id is always sent: without it ElevenLabs runs Voice Changer v2,
	// whatever the offer was priced as.
	fields := []field{{"model_id", of.ProviderModelID}}
	fields = append(fields, controls...)
	if len(r.settings) > 0 {
		raw, err := json.Marshal(r.settings)
		if err != nil {
			return plan{}, &jobs.Error{Class: jobs.Internal, Err: err}
		}
		fields = append(fields, field{"voice_settings", string(raw)})
	}
	if r.seed != nil {
		fields = append(fields, field{"seed", strconv.Itoa(*r.seed)})
	}
	if r.noise != nil {
		fields = append(fields, field{"remove_background_noise", strconv.FormatBool(*r.noise)})
	}
	return plan{
		op:        opConvert,
		model:     of.ProviderModelID,
		path:      "/v1/voice-changer/" + url.PathEscape(voice) + "?output_format=" + url.QueryEscape(r.format.output),
		form:      fields,
		fileField: "audio",
		outType:   r.format.contentType,
	}, nil
}

// changerDefaults are Voice Changer v2's controls (catalog/elevenlabs.yaml)
// with ElevenLabs' defaults. A control at its default is left out, so a
// request asks only for what was chosen; melody_strength's 0 is the
// speaker's contour, which is also what ElevenLabs does with it unset, and
// target_accent's none is framy's word for unset.
var changerDefaults = map[string]any{
	"voice_changer_mode":    "speech",
	"pitch_shift_semitones": 0,
	"accent_strength":       0,
	"target_accent":         "none",
	"melody_strength":       0,
	"cadence_strength":      0,
}

// changerModes are the controls ElevenLabs takes in one mode only. It
// refuses pitch in speech and melody or cadence in singing, and the accent
// does nothing in singing, so a control away from its default in the other
// mode is refused here.
var changerModes = map[string]string{
	"pitch_shift_semitones": "singing",
	"accent_strength":       "speech",
	"target_accent":         "speech",
	"melody_strength":       "speech",
	"cadence_strength":      "speech",
}

// changerFields are the form fields of the controls of a voice change.
func changerFields(of string, set map[string]any) ([]field, error) {
	mode := changerDefaults["voice_changer_mode"].(string)
	if m := text(set["voice_changer_mode"]); m != "" {
		mode = m
	}
	var out []field
	for _, name := range slices.Sorted(maps.Keys(set)) {
		v := set[name]
		if sameValue(v, changerDefaults[name]) {
			continue
		}
		if want, ok := changerModes[name]; ok && want != mode {
			return nil, refused("%s takes %s in %s mode only", of, name, want)
		}
		if s, ok := v.(string); ok {
			out = append(out, field{name, s})
			continue
		}
		f, ok := floatNumber(v)
		if !ok {
			return nil, refused("%s must be a number", name)
		}
		out = append(out, field{name, strconv.FormatFloat(f, 'f', -1, 64)})
	}
	return out, nil
}

// isolatePlan builds POST /v1/audio-isolation: the clip and nothing else.
func isolatePlan(j jobs.Job) (plan, error) {
	if err := jobs.CheckVoice(j); err != nil {
		return plan{}, err
	}
	if _, err := oneClip(j, "audio"); err != nil {
		return plan{}, err
	}
	err := settingsOf(j, nil, func(name string, _ any) error {
		return refused("framy does not send %s to ElevenLabs for %s", name, j.Offer.ID)
	})
	if err != nil {
		return plan{}, err
	}
	return plan{op: opIsolate, model: j.Offer.ProviderModelID, path: "/v1/audio-isolation", fileField: "audio", outType: "audio/mpeg"}, nil
}

// convert runs the changer or the isolator: the clip goes up and the audio
// comes back.
func (p *Provider) convert(ctx context.Context, base, key string, j jobs.Job, pl plan) (jobs.Submission, error) {
	in := j.Inputs[0]
	data, err := p.fetch(ctx, 0, in)
	if err != nil {
		return jobs.Submission{}, err
	}
	req, err := formRequest(http.MethodPost, pl.path, pl.form, filePart{
		field: pl.fileField, filename: "audio" + extension(in.ContentType), contentType: canonicalType(in.ContentType), data: data,
	})
	if err != nil {
		return jobs.Submission{}, err
	}
	out, err := p.audio(ctx, base, key, req, pl)
	if err != nil {
		return jobs.Submission{}, err
	}
	return jobs.Submission{Outcome: &out}, nil
}

// extension is the suffix of a file's name for its media type, which
// ElevenLabs reads to tell the format of a file.
func extension(contentType string) string {
	switch canonicalType(contentType) {
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4", "audio/x-m4a", "audio/m4a":
		return ".m4a"
	case "audio/aac":
		return ".aac"
	case "audio/flac":
		return ".flac"
	case "audio/webm", "video/webm":
		return ".webm"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/heic":
		return ".heic"
	case "image/heif":
		return ".heif"
	case "image/bmp":
		return ".bmp"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	}
	return ""
}

// dubPlan checks a dubbing run: one clip of sound or video, the language to
// dub it into, and the optional source language, cloning strength and
// keyterms. Dubbing clones the speakers' voices from a video's soundtrack as
// from a sound, so either needs the person's word for them.
func dubPlan(j jobs.Job) (plan, error) {
	of := j.Offer
	if err := jobs.CheckVoice(j); err != nil {
		return plan{}, err
	}
	if j.Consent == nil {
		return plan{}, &jobs.Error{Class: jobs.Invalid, Err: jobs.ErrNoConsent}
	}
	if _, err := oneClip(j, "audio", "video"); err != nil {
		return plan{}, err
	}
	pl := plan{op: opDub, model: of.ProviderModelID, path: "/v1/dubbing/project", fileField: "file"}
	var source string
	var keyterms []string
	err := settingsOf(j, nil, func(name string, v any) error {
		switch name {
		case languageSetting:
			pl.target = elevenLang(text(v))
		case "source_language":
			source = elevenLang(text(v))
		case "cloning_strength":
			n, _ := wholeNumber(v)
			if n != defaultCloning {
				pl.cloned = &n
			}
		case "keyterms":
			var err error
			keyterms, err = terms(text(v))
			return err
		default:
			return refused("framy does not send %s to ElevenLabs for %s", name, of.ID)
		}
		return nil
	})
	if err != nil {
		return plan{}, err
	}
	if pl.target == "" {
		// No silent default: a person who named no language is not dubbed into
		// English, and the credits for it are not spent.
		return plan{}, refused("the run names no language to dub into")
	}
	pl.form = []field{{"model_id", of.ProviderModelID}}
	if source != "" {
		pl.form = append(pl.form, field{"source_language", source})
	}
	for _, k := range keyterms {
		pl.form = append(pl.form, field{"keyterms", k})
	}
	if pl.cloned == nil {
		pl.form = append(pl.form, field{"target_language", pl.target})
	}
	return pl, nil
}

// terms reads keyterms: names and brands told apart by commas, which
// ElevenLabs takes one to a field, at most 1,000 of at most 50 characters and 5
// words, with none of <>{}[]\ among them. They are trimmed and deduplicated.
func terms(s string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || seen[t] {
			continue
		}
		switch {
		case utf8.RuneCountInString(t) > maxKeytermChars:
			return nil, refused("the keyterm %q is longer than %d characters", t, maxKeytermChars)
		case len(strings.Fields(t)) > maxKeytermWords:
			return nil, refused("the keyterm %q has more than %d words", t, maxKeytermWords)
		case strings.ContainsAny(t, `<>{}[]\`):
			return nil, refused("the keyterm %q has a character ElevenLabs does not take", t)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > maxKeyterms {
		return nil, refused("at most %d keyterms, not %d", maxKeyterms, len(out))
	}
	return out, nil
}

// dubID is a dubbing as the queue keeps it: "dub:<project>:<language>", and
// "dub:<project>:" while the language is not added yet.
type dubID struct {
	project, language string
}

func (d dubID) String() string { return "dub:" + d.project + ":" + d.language }

func parseDubID(rest string) (dubID, error) {
	project, language, ok := strings.Cut(rest, ":")
	if !ok || !idPattern.MatchString(project) || (language != "" && !idPattern.MatchString(language)) {
		return dubID{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable ElevenLabs dubbing id")}
	}
	return dubID{project: project, language: language}, nil
}

type dubProject struct {
	ID          string   `json:"project_id"`
	Status      string   `json:"status"`
	LanguageIDs []string `json:"language_ids"`
	Media       *struct {
		Duration float64 `json:"duration_s"`
	} `json:"media"`
	Error *dubError `json:"error"`
}

type dubError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type dubLanguage struct {
	ID      string `json:"language_id"`
	Status  string `json:"status"`
	Outputs *struct {
		Lossless string `json:"lossless_audio"`
	} `json:"outputs"`
	Error *dubError `json:"error"`
}

// startDub creates the dubbing project. ElevenLabs charges for one language
// when the project is created, so the id is kept the moment it comes back, and
// a language that cannot be added then is added by a poll: nothing is sent
// twice.
//
// The project takes its first target with it, unless the run sets the cloning
// strength: that belongs to the language target, so the project is made
// without one and the language is added beside the strength.
func (p *Provider) startDub(ctx context.Context, base, key string, j jobs.Job, pl plan) (jobs.Submission, error) {
	in := j.Inputs[0]
	data, err := p.fetch(ctx, 0, in)
	if err != nil {
		return jobs.Submission{}, err
	}
	req, err := formRequest(http.MethodPost, pl.path, pl.form, filePart{
		field: pl.fileField, filename: "source" + extension(in.ContentType), contentType: canonicalType(in.ContentType), data: data,
	})
	if err != nil {
		return jobs.Submission{}, err
	}
	var created dubProject
	if _, err := p.call(ctx, base, key, req, &created); err != nil {
		return jobs.Submission{}, err
	}
	if !idPattern.MatchString(created.ID) {
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the dubbing request has no project id; the run may have been submitted")}
	}
	id := dubID{project: created.ID}
	if len(created.LanguageIDs) > 0 && idPattern.MatchString(created.LanguageIDs[0]) {
		id.language = created.LanguageIDs[0]
	} else if pl.cloned != nil {
		// One try at once; a poll makes the next, when the project is ready.
		if lang, err := p.addLanguage(ctx, base, key, id.project, pl.target, pl.cloned); err == nil {
			id.language = lang
		}
	}
	return jobs.Submission{ProviderJobID: id.String()}, nil
}

// addLanguage adds a language target to a project and returns its id.
func (p *Provider) addLanguage(ctx context.Context, base, key, project, target string, cloning *int) (string, error) {
	body := map[string]any{"target_language": target}
	if cloning != nil {
		body["voice_settings"] = map[string]any{"cloning_strength": *cloning}
	}
	req, err := jsonRequest(http.MethodPost, "/v1/dubbing/project/"+url.PathEscape(project)+"/language", body)
	if err != nil {
		return "", err
	}
	var lang dubLanguage
	if _, err := p.call(ctx, base, key, req, &lang); err != nil {
		return "", err
	}
	if !idPattern.MatchString(lang.ID) {
		return "", &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the language request has no language id")}
	}
	return lang.ID, nil
}

// pollDub asks where a dubbing is. A project whose language was not added yet
// is asked about first: it gets its language once it is ready.
func (p *Provider) pollDub(ctx context.Context, base, key string, j jobs.Job, id dubID) (jobs.Outcome, error) {
	if id.language == "" {
		out, lang, err := p.pendingLanguage(ctx, base, key, j, id.project)
		if err != nil || out != nil {
			if out == nil {
				return jobs.Outcome{}, err
			}
			return *out, err
		}
		id.language = lang
	}
	var lang dubLanguage
	path := "/v1/dubbing/project/" + url.PathEscape(id.project) + "/language/" + url.PathEscape(id.language)
	req, _ := jsonRequest(http.MethodGet, path, nil)
	if _, err := p.call(ctx, base, key, req, &lang); err != nil {
		return jobs.Outcome{}, pollFailure(err)
	}
	status := strings.ToLower(lang.Status)
	if status == "stale" && lang.Outputs != nil && strings.TrimSpace(lang.Outputs.Lossless) != "" {
		// A dubbing edited after it was rendered is marked stale, and its
		// output is there and paid for.
		status = "completed"
	}
	switch status {
	case "completed":
		u, ok := httpsURL("")
		if lang.Outputs != nil {
			u, ok = httpsURL(lang.Outputs.Lossless)
		}
		if !ok {
			return jobs.Outcome{Err: &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("ElevenLabs finished the dubbing without a usable link")}}, nil
		}
		return jobs.Outcome{
			Results: []jobs.Result{{ContentType: "audio/flac", URL: u}},
			CostUSD: p.dubCost(ctx, base, key, id.project),
		}, nil
	case "failed":
		msg, code := "ElevenLabs failed the dubbing", "dubbing_failed"
		if lang.Error != nil {
			msg, code = cleanOr(lang.Error.Message, msg), cleanOr(lang.Error.Code, code)
		}
		return jobs.Outcome{Err: failedError(code, msg, key)}, nil
	}
	// queued, processing, and a stale one with no output yet.
	return jobs.Outcome{Running: true}, nil
}

func cleanOr(s, fallback string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	return fallback
}

// pendingLanguage settles a dubbing whose language is not known yet: the
// project failed (an outcome), has a language (its id), is ready for one to be
// added, or is still being made (running).
func (p *Provider) pendingLanguage(ctx context.Context, base, key string, j jobs.Job, project string) (*jobs.Outcome, string, error) {
	var pr dubProject
	req, _ := jsonRequest(http.MethodGet, "/v1/dubbing/project/"+url.PathEscape(project), nil)
	if _, err := p.call(ctx, base, key, req, &pr); err != nil {
		return nil, "", pollFailure(err)
	}
	switch {
	case strings.EqualFold(pr.Status, "failed"):
		msg, code := "ElevenLabs failed to prepare the dubbing", "dubbing_failed"
		if pr.Error != nil {
			msg, code = cleanOr(pr.Error.Message, msg), cleanOr(pr.Error.Code, code)
		}
		return &jobs.Outcome{Err: failedError(code, msg, key)}, "", nil
	case len(pr.LanguageIDs) > 0 && idPattern.MatchString(pr.LanguageIDs[0]):
		return nil, pr.LanguageIDs[0], nil
	case !strings.EqualFold(pr.Status, "ready"):
		return &jobs.Outcome{Running: true}, "", nil
	}
	pl, err := dubPlan(j)
	if err != nil {
		return nil, "", err
	}
	lang, err := p.addLanguage(ctx, base, key, project, pl.target, pl.cloned)
	if err != nil {
		var pe *jobs.Error
		if errors.As(err, &pe) && (pe.Class == jobs.Refused || pe.Class == jobs.Moderation) {
			// ElevenLabs refused the language: asking again will not change
			// it, so the run ends here instead of polling to its deadline.
			return &jobs.Outcome{Err: pe}, "", nil
		}
		return nil, "", pollFailure(err)
	}
	return nil, lang, nil
}

// dubCost is the cost of the dubbing: its seconds at the rate, from the
// source's length the project reports. Nil when it does not say, and the job
// keeps its estimate.
func (p *Provider) dubCost(ctx context.Context, base, key, project string) *float64 {
	var pr dubProject
	req, _ := jsonRequest(http.MethodGet, "/v1/dubbing/project/"+url.PathEscape(project), nil)
	if _, err := p.call(ctx, base, key, req, &pr); err != nil || pr.Media == nil || pr.Media.Duration <= 0 {
		return nil
	}
	usd := dubbingRate * pr.Media.Duration
	return &usd
}

// pollFailure keeps a poll's error from ending the run: an error means no
// answer yet, and what the provider refused is only said.
func pollFailure(err error) error {
	var pe *jobs.Error
	if errors.As(err, &pe) && (pe.Class == jobs.Refused || pe.Class == jobs.Moderation) {
		return pe.Err
	}
	return err
}

// httpsURL checks a link ElevenLabs gave for a result: https, with a host and
// no credentials in it.
func httpsURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}
