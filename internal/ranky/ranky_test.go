// SPDX-License-Identifier: Apache-2.0
package ranky

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/asterfield-dev/framy/internal/metrics"
	"github.com/asterfield-dev/framy/internal/safehttp"
)

const (
	flux  = "black-forest-labs/flux-3-1-image"
	seed  = "bytedance/seedance-2.6"
	paths = `{"date":"2026-12-23","models":{
		"black-forest-labs/flux-3-1-image":{"url":"/m/flux-3.1-image","places":[
			{"field":"image","name":"Images","place":2,"of":24,"url":"/b/images-index"},
			{"field":"edit","name":"Photo editing","place":5,"of":19,"url":"/b/photo-editing-index"},
			{"field":"i2v","name":"Photo to video","place":9,"of":30,"url":"/b/x"}]},
		"bytedance/seedance-2.6":{"url":"/m/seedance-2.6","new":{"a":1},"places":[{"field":"video","name":"Video","place":1,"of":31}]}},
		"more":[1,2]}`
)

// board stands in for ranky: it answers with what the test sets, and keeps
// what it was asked with.
type board struct {
	mu     sync.Mutex
	status int
	body   string
	etag   string
	asked  []http.Header
}

func (b *board) set(status int, etag, body string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status, b.etag, b.body = status, etag, body
}

func (b *board) last() http.Header {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked[len(b.asked)-1]
}

func (b *board) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, r.Header.Clone())
	if b.etag != "" {
		w.Header().Set("ETag", b.etag)
		if r.Header.Get("If-None-Match") == b.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(b.status)
	_, _ = w.Write([]byte(b.body))
}

func newReader(t *testing.T, h http.Handler) (*Reader, *httptest.Server, *time.Time, *bytes.Buffer) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	log := &bytes.Buffer{}
	return &Reader{URL: ts.URL + "/api/places", HTTP: ts.Client(), UserAgent: "framy/test", Log: slog.New(slog.NewTextHandler(log, nil)),
		Now: func() time.Time { return now }}, ts, &now, log
}

// counted is a counter as /metrics gives it.
func counted(t *testing.T, name string) int {
	t.Helper()
	var page bytes.Buffer
	metrics.Write(&page)
	for line := range strings.Lines(page.String()) {
		if v, ok := strings.CutPrefix(line, name+" "); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no %s on the page", name)
	return 0
}

func TestReadsThePlaces(t *testing.T) {
	b := &board{status: 200, etag: `"a"`, body: paths}
	r, ts, _, log := newReader(t, b)
	if got := r.Models(); len(got) != 0 {
		t.Fatalf("places before the first read: %v", got)
	}
	reads := counted(t, "framy_ranky_reads_total")
	r.Read(t.Context())
	want := map[string]Model{
		// Every field, the best first; a path is made whole on the address that answered.
		flux: {URL: ts.URL + "/m/flux-3.1-image", Places: []Place{
			{"image", "Images", 2, 24, ts.URL + "/b/images-index"},
			{"edit", "Photo editing", 5, 19, ts.URL + "/b/photo-editing-index"},
			{"i2v", "Photo to video", 9, 30, ts.URL + "/b/x"}}},
		seed: {URL: ts.URL + "/m/seedance-2.6", Places: []Place{{"video", "Video", 1, 31, ""}}},
	}
	if got := r.Models(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("places = %v, want %v", got, want)
	}
	h := b.last()
	if h.Get("User-Agent") != "framy/test" || h.Get("Accept") != "application/json" || h.Get("If-None-Match") != "" || h.Get("Cookie") != "" {
		t.Errorf("asked with %v", h)
	}
	if counted(t, "framy_ranky_reads_total") != reads+1 || !strings.Contains(log.String(), "date=2026-12-23 models=2 skipped=0") {
		t.Errorf("reads %d, log %s", counted(t, "framy_ranky_reads_total")-reads, log)
	}

	// Nothing new: the same places, the tag sent back.
	r.Read(t.Context())
	if got := r.Models(); fmt.Sprint(got) != fmt.Sprint(want) || b.last().Get("If-None-Match") != `"a"` {
		t.Errorf("after a 304: %v, asked with %v", got, b.last())
	}
	// A new day, with a model gone.
	b.set(200, `"b"`, `{"date":"2026-12-24","models":{"bytedance/seedance-2.6":{"url":"`+ts.URL+`/m/seedance-2.6","places":[{"field":"video","name":"Video","place":2,"of":31}]}}}`)
	r.Read(t.Context())
	if got := r.Models(); len(got) != 1 || got[seed].Places[0].Place != 2 || got[seed].URL != ts.URL+"/m/seedance-2.6" {
		t.Errorf("the next day: %v", got)
	}
	// An answer with no models at all is ranky's word too.
	b.set(200, `"c"`, `{"date":"2026-12-25","models":{}}`)
	r.Read(t.Context())
	if got := r.Models(); len(got) != 0 {
		t.Errorf("no models: %v", got)
	}
}

// Whatever ranky does, the last good places stay, and the read is counted as
// failed.
func TestABadAnswerChangesNothing(t *testing.T) {
	b := &board{status: 200, etag: `"a"`, body: paths}
	r, _, _, log := newReader(t, b)
	r.Read(t.Context())
	good := fmt.Sprint(r.Models())
	for _, c := range []struct {
		name   string
		status int
		body   string
	}{
		{"not there yet", 404, "<html>404</html>"},
		{"before its first snapshot", 503, `{"error":"no data"}`},
		{"a page with 200", 200, "<!doctype html><title>ranky</title>"},
		{"empty", 200, ""},
		{"null", 200, "null"},
		{"a list", 200, "[]"},
		{"no models in it", 200, `{"date":"2026-12-23"}`},
		{"models of another kind", 200, `{"models":["a"]}`},
		{"cut", 200, paths[:len(paths)/2]},
		{"every entry broken", 200, `{"models":{"a/b":{"url":"/m/b","places":[]},"c/d":7}}`},
		{"too long", 200, `{"models":{},"x":"` + strings.Repeat("a", maxBody) + `"}`},
	} {
		b.set(c.status, `"other"`, c.body)
		failed := counted(t, "framy_ranky_read_failures_total")
		log.Reset()
		r.Read(t.Context())
		if got := fmt.Sprint(r.Models()); got != good {
			t.Errorf("%s: places = %v", c.name, got)
		}
		if counted(t, "framy_ranky_read_failures_total") != failed+1 || !strings.Contains(log.String(), "level=WARN") {
			t.Errorf("%s: not said to have failed: %s", c.name, log)
		}
		if b.last().Get("If-None-Match") != `"a"` {
			t.Errorf("%s: the tag asked with is not the one of the places held: %v", c.name, b.last())
		}
	}
	b.set(200, `"a"`, paths)
	r.Read(t.Context())
	if got := fmt.Sprint(r.Models()); got != good {
		t.Errorf("once it is back: %v", got)
	}
}

func TestAnEntryThatMakesNoSenseIsLeftOut(t *testing.T) {
	const ok = `{"field":"image","name":"Images","place":2,"of":24}`
	b := &board{status: 200}
	r, ts, _, _ := newReader(t, b)
	entry := func(url, places string) string { return `{"url":` + url + `,"places":[` + places + `]}` }
	for name, e := range map[string]string{
		"another site":       entry(`"https://example.com/m/x"`, ok),
		"another scheme":     entry(`"javascript:alert(1)"`, ok),
		"a host in a path":   entry(`"//example.com/m/x"`, ok),
		"a name in the host": entry(`"`+strings.Replace(ts.URL, "http://", "http://ranky@", 1)+`/m/x"`, ok),
		"no address":         entry(`""`, ok),
		"no places":          entry(`"/m/x"`, ""),
		"place 0":            entry(`"/m/x"`, `{"field":"image","name":"Images","place":0,"of":24}`),
		"past the end":       entry(`"/m/x"`, `{"field":"image","name":"Images","place":25,"of":24}`),
		"a list too long":    entry(`"/m/x"`, `{"field":"image","name":"Images","place":2,"of":99999}`),
		"no field":           entry(`"/m/x"`, `{"name":"Images","place":2,"of":24}`),
		"a field of words":   entry(`"/m/x"`, `{"field":"Best <b>","name":"Images","place":2,"of":24}`),
		"no name":            entry(`"/m/x"`, `{"field":"image","place":2,"of":24}`),
		"a name turned":      entry(`"/m/x"`, `{"field":"image","name":"a\u202eb","place":2,"of":24}`),
		"a long name":        entry(`"/m/x"`, `{"field":"image","name":"`+strings.Repeat("a", 41)+`","place":2,"of":24}`),
		"a place in words":   entry(`"/m/x"`, `{"field":"image","name":"Images","place":"2nd","of":24}`),
	} {
		b.set(200, "", `{"models":{"good/one":`+entry(`"/m/one"`, ok)+`,"bad/one":`+e+`}}`)
		r.Read(t.Context())
		got := r.Models()
		if _, in := got["bad/one"]; in || len(got) != 1 || got["good/one"].URL != ts.URL+"/m/one" {
			t.Errorf("%s: %v", name, got)
		}
	}
	// One place that makes no sense does not cost the model the others.
	b.set(200, "", `{"models":{"good/one":`+entry(`"/m/one"`, `{"field":"image","name":"Images","place":0,"of":24},{"field":"faces","name":" Faces ","place":3,"of":9}`)+`}}`)
	r.Read(t.Context())
	if got := r.Models()["good/one"].Places; len(got) != 1 || got[0] != (Place{"faces", "Faces", 3, 9, ""}) {
		t.Errorf("places = %v", got)
	}
	// Nor does a link of a place that leads to another site: the place stands without it.
	b.set(200, "", `{"models":{"good/one":`+entry(`"/m/one"`, `{"field":"image","name":"Images","place":2,"of":24,"url":"https://example.com/b/x"}`)+`}}`)
	r.Read(t.Context())
	if got := r.Models()["good/one"].Places; len(got) != 1 || got[0] != (Place{"image", "Images", 2, 24, ""}) {
		t.Errorf("places = %v", got)
	}
	// A model has no more places than framy could ever show.
	b.set(200, "", `{"models":{"good/one":`+entry(`"/m/one"`, strings.Repeat(ok+",", 40)+ok)+`}}`)
	r.Read(t.Context())
	if got := r.Models()["good/one"].Places; len(got) != maxPlaces {
		t.Errorf("%d places kept", len(got))
	}
}

func TestPlacesAreDroppedAfterAWeek(t *testing.T) {
	b := &board{status: 200, etag: `"a"`, body: paths}
	r, _, now, _ := newReader(t, b)
	r.Read(t.Context())
	*now = now.Add(6 * 24 * time.Hour)
	// A 304 is ranky's word of today.
	r.Read(t.Context())
	b.set(503, "", "")
	*now = now.Add(Keep)
	r.Read(t.Context())
	if len(r.Models()) != 2 {
		t.Errorf("a week after the last word: %v", r.Models())
	}
	*now = now.Add(time.Second)
	if len(r.Models()) != 0 {
		t.Errorf("past a week: %v", r.Models())
	}
	b.set(200, `"a"`, paths)
	r.Read(t.Context())
	if len(r.Models()) != 2 {
		t.Errorf("once ranky is back: %v", r.Models())
	}
}

// A ranky that never answers holds up nobody: a card reads what is there.
func TestASlowRankyHoldsNobody(t *testing.T) {
	stop := make(chan struct{})
	r, _, _, log := newReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer close(stop)
	r.HTTP = &http.Client{Timeout: 200 * time.Millisecond}
	done := make(chan struct{})
	go func() { r.Read(context.Background()); close(done) }()
	start := time.Now()
	if len(r.Models()) != 0 || time.Since(start) > 100*time.Millisecond {
		t.Errorf("Models waited %v", time.Since(start))
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the read has no time limit")
	}
	if !strings.Contains(log.String(), "level=WARN") {
		t.Errorf("log = %s", log)
	}
}

// framy's own client reaches public addresses only, so a name that leads into
// the server's network is refused before anything is asked.
func TestTheGuardedClientRefusesThisMachine(t *testing.T) {
	b := &board{status: 200, body: paths}
	r, _, _, log := newReader(t, b)
	r.HTTP = safehttp.Client(Timeout)
	r.Read(t.Context())
	if len(r.Models()) != 0 || len(b.asked) != 0 || !strings.Contains(log.String(), "not a public address") {
		t.Errorf("%v, asked %d times, log %s", r.Models(), len(b.asked), log)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRunReadsAtOnceAndEveryHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var at []time.Duration
		r := &Reader{URL: "https://ranky.example/api/places", Log: slog.New(slog.DiscardHandler),
			HTTP: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				at = append(at, time.Since(start))
				return nil, fmt.Errorf("down")
			})}}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.Run(ctx); close(done) }()
		time.Sleep(2*time.Hour + time.Minute)
		cancel()
		<-done
		if fmt.Sprint(at) != "[0s 1h0m0s 2h0m0s]" {
			t.Errorf("read at %v", at)
		}
	})
}
