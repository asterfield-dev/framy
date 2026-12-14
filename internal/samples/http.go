// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/web"
)

// The routes of the samples, which read no person: a sample is public data
// of a maker's voice, so they answer anyone, the signed-in site, the Mini App
// and a CLI alike, by address within web.ClassSample's limit. A CLI sends no
// token to them (docs/agents.md, What a token reaches).
const (
	// ListPath: GET ?model=<id> lists the model's samples.
	ListPath = "/api/voice-samples"
	// AudioPath: GET ?model=<id>&voice=<id> answers 302 to the sound.
	AudioPath = "/api/voice-samples/audio"
)

// linkEvery and linkTTL give the sound's link its life. The link is signed
// as of the start of the current window, so everyone who asks within it gets
// the same URL and a browser plays a voice it has heard again from its
// cache; it dies between a window and two after.
const (
	linkEvery = 10 * time.Minute
	linkTTL   = 20 * time.Minute
)

// Presigner links to an object for a time: *r2.Client.
type Presigner interface {
	PresignGetAt(key string, at time.Time, ttl time.Duration, disposition, cacheControl string) (string, error)
}

// Handler serves the samples.
type Handler struct {
	Records Records
	Links   Presigner
	Log     *slog.Logger
	Now     func() time.Time
}

// List is the answer of ListPath: the samples of a model, a voice each. A
// model with none, or one the catalog does not know, answers an empty list.
type List struct {
	Model   string `json:"model"`
	Samples []Item `json:"samples"`
	// Voices are what framy knows of the model's voices, with a sample or
	// without (VoicesKnown).
	Voices []Voice `json:"voices"`
}

// Item is one sample in a List.
type Item struct {
	Voice       string `json:"voice"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	// Origin is "synced" for a maker's own file and "synthesized" for one
	// framy made, the same text for every voice, so the picker can say so.
	Origin Origin `json:"origin"`
	// Group is "official" for a voice of the maker's own and "community" for
	// one a person uploaded to the maker's library (Fish's). A maker with no
	// such split has only official voices.
	Group Group `json:"group"`
	// Name and Description are what the maker's list calls the voice, as it
	// gives them; they are left out where it gives none, and the voice id is
	// then the name.
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// Language is the language the voice speaks, where its id says so
	// (VoiceLanguage); left out for every other voice.
	Language string `json:"language,omitempty"`
	// URL is a path of the site that answers 302 to the sound.
	URL string `json:"url"`
}

// Register puts the routes on the public server. Over the limit they answer
// 429 with Retry-After, as every route of the site does.
func (h *Handler) Register(site *web.Server) {
	site.HandleFunc("GET "+ListPath, h.list, web.Limit(web.ClassSample))
	site.HandleFunc("GET "+AudioPath, h.audio, web.Limit(web.ClassSample))
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) log() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}

// idOf reads a model or a voice id from the query: present, short, valid
// UTF-8 (the query is percent-decoded, so %ff arrives as a lone byte, which
// the table and a JSON answer would not carry) and with no control
// character.
func idOf(q url.Values, name string) (string, bool) {
	v := q.Get(name)
	if v == "" || len(v) > 200 || !utf8.ValidString(v) {
		return "", false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return v, true
}

func write(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

func bad(w http.ResponseWriter, field string) {
	write(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Message: "name the " + field + " in the query", Field: field})
}

func (h *Handler) failed(w http.ResponseWriter, r *http.Request, err error) {
	h.log().Error("voice samples", "path", r.URL.Path, "error", err)
	write(w, http.StatusInternalServerError, agentapi.Error{Code: "internal", Message: "something went wrong; try again"})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	model, ok := idOf(r.URL.Query(), "model")
	if !ok {
		bad(w, "model")
		return
	}
	rows, err := h.Records.List(r.Context(), model)
	if err != nil {
		h.failed(w, r, err)
		return
	}
	out := List{Model: model, Samples: make([]Item, 0, len(rows)), Voices: VoicesKnown(model, rows)}
	if out.Voices == nil {
		out.Voices = []Voice{}
	}
	for _, s := range rows {
		q := url.Values{"model": {model}, "voice": {s.Voice}}
		group := s.Group
		if group == "" {
			group = Official
		}
		out.Samples = append(out.Samples, Item{
			Voice: s.Voice, ContentType: s.ContentType, SizeBytes: s.Size, Origin: s.Origin,
			Group: group, Name: s.Name, Description: s.Description, Language: VoiceLanguage(model, s.Voice),
			URL: AudioPath + "?" + q.Encode(),
		})
	}
	// Under /api the cache rules answer no-store whatever is said here, and
	// that is wanted: the list changes when the sync adds a voice, and it is
	// small. What a person plays is cached (audio).
	write(w, http.StatusOK, out)
}

// audio answers 302 to a short-lived link to the object in R2, which serves
// the bytes with Range, as a browser's audio element and Safari need, and
// takes the traffic off framy's own uplink: a sample is 15 KB to 1 MB, and
// the picker plays dozens. The redirect itself is not cached (under /api it
// is no-store, and its Location expires); the link tells the browser to keep
// the sound for the window it was signed for, since the file under a key
// never changes (its key is its checksum).
func (h *Handler) audio(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	model, ok := idOf(q, "model")
	if !ok {
		bad(w, "model")
		return
	}
	voice, ok := idOf(q, "voice")
	if !ok {
		bad(w, "voice")
		return
	}
	s, err := h.Records.Get(r.Context(), model, voice)
	switch {
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrNotFound, Message: "no sample of this voice"})
		return
	case err != nil:
		h.failed(w, r, err)
		return
	}
	now := h.now()
	link, err := h.Links.PresignGetAt(s.Key, now.Truncate(linkEvery), linkTTL, "", "private, max-age="+strconv.Itoa(int(linkEvery/time.Second)))
	if err != nil {
		h.failed(w, r, err)
		return
	}
	w.Header().Set("Location", link)
	w.WriteHeader(http.StatusFound)
}
