// SPDX-License-Identifier: Apache-2.0

// Package ranky reads where framy's models stand on ranky, Asterfield's
// board of AI benchmarks (https://ranky.asterfield.dev): GET /api/places there, once
// an hour, for the model's card in the picker and its order by strength. The
// places are ranky's word, not framy's, so framy says them with a link and
// never without an answer of ranky's. Nothing waits for it: with ranky down, slow or answering nonsense
// the last good answer stands for a week, and then nothing is said.
package ranky

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/metrics"
)

const (
	// Timeout bounds one read, the body included.
	Timeout = 15 * time.Second
	// DefaultEvery is the wait between reads.
	DefaultEvery = time.Hour
	// Keep is how long the last good answer is said while no read succeeds.
	Keep = 7 * 24 * time.Hour
	// maxBody bounds an answer: a model takes about 300 bytes of it, and
	// framy has some 200.
	maxBody = 1 << 20
	// maxPlaces is more fields than a model of framy's has a place in: three
	// at most on 23 December 2026.
	maxPlaces = 12
	// maxOf is a list longer than any of ranky's.
	maxOf = 10_000
)

// Model is what ranky says of one model.
type Model struct {
	// URL is the model's page on ranky.
	URL string `json:"url"`
	// Places are where it stands, a field each, the best first.
	Places []Place `json:"places"`
}

// Place is where a model stands in one field of ranky's board.
type Place struct {
	// Field is ranky's id of the field ("edit"), which the site translates;
	// Name is its English name, for a field framy has no words for.
	Field string `json:"field"`
	Name  string `json:"name"`
	Place int    `json:"place"`
	Of    int    `json:"of"`
	// URL is the page of the field's list on ranky, empty where ranky gives
	// none that framy may link to.
	URL string `json:"url,omitempty"`
}

// Reader keeps the last good answer in memory. Every process reads its own,
// so production and the test bot share nothing here.
type Reader struct {
	// URL is ranky's /api/places. HTTP carries the time limit.
	URL       string
	HTTP      *http.Client
	UserAgent string
	Log       *slog.Logger
	// Every is the wait between reads, DefaultEvery when zero.
	Every time.Duration
	Now   func() time.Time

	mu     sync.Mutex
	models map[string]Model
	etag   string
	// good is when ranky last gave these places or said they still hold.
	good time.Time
}

// Run reads at once and then every hour until ctx ends. A failed read is not
// repeated sooner: places change once a day.
func (r *Reader) Run(ctx context.Context) {
	every := r.Every
	if every <= 0 {
		every = DefaultEvery
	}
	for {
		r.Read(ctx)
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// Read asks ranky once. An error changes nothing that is held.
func (r *Reader) Read(ctx context.Context) {
	r.mu.Lock()
	etag := r.etag
	r.mu.Unlock()
	ans, err := r.fetch(ctx, etag)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		metrics.RankyReadFailures.Inc()
		r.Log.Warn("ranky's places not read; the last ones stay for a week", "error", err)
		return
	}
	metrics.RankyReads.Inc()
	r.mu.Lock()
	r.good = r.now()
	if ans != nil {
		r.models, r.etag = ans.models, ans.etag
	}
	r.mu.Unlock()
	if ans != nil {
		r.Log.Info("ranky's places read", "date", ans.date, "models", len(ans.models), "skipped", ans.skipped)
	}
}

// Models are the models that have places, by framy's id. The map is not to be
// changed. It is empty before the first good answer and once the last one is
// older than Keep.
func (r *Reader) Models() map[string]Model {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.good.IsZero() || r.now().Sub(r.good) > Keep {
		return nil
	}
	return r.models
}

func (r *Reader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

type answer struct {
	models map[string]Model
	etag   string
	// date is ranky's day of the data, and skipped the models whose entry
	// could not be used; both for the log.
	date    string
	skipped int
}

// fetch reads the places; nil with no error is a 304: what etag names holds.
func (r *Reader) fetch(ctx context.Context, etag string) (*answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if r.UserAgent != "" {
		req.Header.Set("User-Agent", r.UserAgent)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified && etag != "":
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("the answer is over %d bytes", maxBody)
	}
	// The address that answered, after any redirect: links lead there.
	ans, err := parse(body, resp.Request.URL)
	if err != nil {
		return nil, err
	}
	ans.etag = resp.Header.Get("ETag")
	return ans, nil
}

// parse reads an answer that came from site. An entry that makes no sense is
// left out by itself; an answer with nothing but such entries is an error.
func parse(body []byte, site *url.URL) (*answer, error) {
	var in struct {
		Date   string                     `json:"date"`
		Models map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("not the places: %w", err)
	}
	if in.Models == nil {
		return nil, errors.New("not the places: no models in it")
	}
	out := &answer{models: make(map[string]Model, len(in.Models)), date: clip(in.Date, 40)}
	for id, raw := range in.Models {
		if m, ok := parseModel(raw, site); ok {
			out.models[id] = m
		} else {
			out.skipped++
		}
	}
	if len(out.models) == 0 && out.skipped > 0 {
		return nil, fmt.Errorf("none of its %d models could be read", out.skipped)
	}
	return out, nil
}

var fieldID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func parseModel(raw json.RawMessage, site *url.URL) (Model, bool) {
	var in struct {
		URL    string  `json:"url"`
		Places []Place `json:"places"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return Model{}, false
	}
	link, ok := linkOn(site, in.URL)
	if !ok {
		return Model{}, false
	}
	m := Model{URL: link}
	for _, p := range in.Places {
		p.Name = strings.TrimSpace(p.Name)
		if p.Place < 1 || p.Of < p.Place || p.Of > maxOf || !fieldID.MatchString(p.Field) || !plain(p.Name) {
			continue
		}
		p.URL, _ = linkOn(site, p.URL)
		if m.Places = append(m.Places, p); len(m.Places) == maxPlaces {
			break
		}
	}
	return m, len(m.Places) > 0
}

// linkOn is the address raw names on site, whole: ranky gives paths when it
// does not know its own address. An address of another site is refused, since
// framy shows it as ranky's.
func linkOn(site *url.URL, raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	u, err := site.Parse(raw)
	if err != nil || u.Scheme != site.Scheme || !strings.EqualFold(u.Host, site.Host) || u.User != nil || u.Opaque != "" {
		return "", false
	}
	return u.String(), true
}

// plain: a short name with nothing in it that draws no letter or turns the
// line around.
func plain(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 40 &&
		!strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError })
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}
