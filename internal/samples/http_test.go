// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/asterfield-dev/framy/internal/r2"
	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/web"
)

type siteRig struct {
	site    *web.Server
	records *memRecords
	bucket  *r2test.Server
	now     time.Time
}

func newSite(t *testing.T, limits web.Limits) *siteRig {
	t.Helper()
	r := &siteRig{records: newRecords(), bucket: r2test.New(t), now: time.Date(2026, 12, 2, 12, 34, 56, 0, time.UTC)}
	site, err := web.New(web.Config{Limits: limits, R2Endpoint: r.bucket.URL})
	if err != nil {
		t.Fatal(err)
	}
	cfg := r.bucket.Config()
	cfg.Now = func() time.Time { return r.now }
	links, err := r2.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	(&Handler{Records: r.records, Links: links, Now: func() time.Time { return r.now }}).Register(site)
	r.site = site
	r.bucket.SetNow(func() time.Time { return r.now })
	return r
}

func (r *siteRig) keep(t *testing.T, model, voice string, body []byte, origin Origin) Sample {
	t.Helper()
	ct := SoundType(body)
	smp := Sample{Model: model, Voice: voice, Origin: origin, Key: KeyOf("", hexSum(body), ct), ContentType: ct, Size: int64(len(body)), Checksum: hexSum(body), FetchedAt: r.now}
	r.bucket.Put(smp.Key, r2test.Object{Data: body, ContentType: ct})
	if err := r.records.Save(context.Background(), smp); err != nil {
		t.Fatal(err)
	}
	return smp
}

func (r *siteRig) get(target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = "203.0.113.9:4000"
	w := httptest.NewRecorder()
	r.site.ServeHTTP(w, req)
	return w
}

func TestTheListOfAModelsSamples(t *testing.T) {
	r := newSite(t, nil)
	r.keep(t, "elevenlabs/eleven-v4", "sarah", wav, Synced)
	r.keep(t, "elevenlabs/eleven-v4", "george", mp3, Synthesized)
	r.keep(t, "other/model", "x", mp3, Synced)

	w := r.get(ListPath + "?" + url.Values{"model": {"elevenlabs/eleven-v4"}}.Encode())
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	// Under /api nothing is stored by a cache: the list changes with the sync.
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control %q", cc)
	}
	var got List
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "elevenlabs/eleven-v4" || len(got.Samples) != 2 || got.Samples[0].Voice != "george" || got.Samples[1].Voice != "sarah" {
		t.Fatalf("list %+v", got)
	}
	g := got.Samples[0]
	if g.ContentType != "audio/mpeg" || g.Origin != Synthesized || g.SizeBytes != int64(len(mp3)) {
		t.Errorf("george %+v", g)
	}
	// The item's URL is a path of the site that answers for that voice.
	u, err := url.Parse(g.URL)
	if err != nil || u.Path != AudioPath || u.Query().Get("model") != "elevenlabs/eleven-v4" || u.Query().Get("voice") != "george" {
		t.Errorf("url %q", g.URL)
	}
	if body := w.Body.String(); strings.Contains(body, "voice/") || strings.Contains(body, "r2_key") {
		t.Errorf("the list shows where the object is kept: %s", body)
	}
}

// A picker shows Fish's own voices and the community's apart, by name.
func TestTheListSaysWhoseAVoiceIsAndWhatItIsCalled(t *testing.T) {
	r := newSite(t, nil)
	for voice, in := range map[string]Info{
		"a": {Group: Official, Name: "さとる Satoru", Description: "A calm voice."},
		"b": {Group: Community, Name: "Somebody"},
		"c": {},
	} {
		s := r.keep(t, "fish-audio/s2.1-pro", voice, mp3, Synced)
		s.Group, s.Name, s.Description = in.Group, in.Name, in.Description
		if err := r.records.Save(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	w := r.get(ListPath + "?model=fish-audio%2Fs2.1-pro")
	var got struct {
		Samples []map[string]any `json:"samples"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Samples) != 3 {
		t.Fatalf("%v %s", err, w.Body.String())
	}
	a, b, c := got.Samples[0], got.Samples[1], got.Samples[2]
	if a["group"] != "official" || a["name"] != "さとる Satoru" || a["description"] != "A calm voice." {
		t.Errorf("%v", a)
	}
	if b["group"] != "community" || b["name"] != "Somebody" {
		t.Errorf("%v", b)
	}
	// A maker with no such split: the voice is its own, and has no name but
	// its id.
	if c["group"] != "official" {
		t.Errorf("%v", c)
	}
	for _, k := range []string{"name", "description"} {
		if _, ok := c[k]; ok {
			t.Errorf("%s of a voice with none: %v", k, c)
		}
	}
	if _, ok := b["description"]; ok {
		t.Errorf("an empty description is listed: %v", b)
	}
}

func TestAModelWithNoSamplesHasAnEmptyList(t *testing.T) {
	r := newSite(t, nil)
	w := r.get(ListPath + "?model=nothing/here")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"samples":[]`) {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestTheSoundIsALinkToTheBytesInR2(t *testing.T) {
	r := newSite(t, nil)
	r.keep(t, "m/one", "Zephyr", wav, Synced)
	target := AudioPath + "?" + url.Values{"model": {"m/one"}, "voice": {"Zephyr"}}.Encode()

	w := r.get(target)
	if w.Code != http.StatusFound {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		// The Location expires, so the redirect is never kept.
		t.Errorf("Cache-Control %q", cc)
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, r.bucket.URL+"/") || !strings.Contains(loc, "X-Amz-Signature=") {
		t.Fatalf("Location %q", loc)
	}
	// The link plays: R2 checks its signature, and the file is what was kept.
	resp, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, wav) || resp.Header.Get("Content-Type") != "audio/wav" {
		t.Errorf("the link: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	// The browser is told to keep the sound for the window it was signed for.
	if cc := strings.Join(mustQuery(t, loc)["response-cache-control"], ""); cc != "private, max-age=600" {
		t.Errorf("the link's Cache-Control %q", cc)
	}

	// Everyone who asks in the same window gets the same link, so a browser
	// takes the voice it already heard from its cache; the next window, another.
	r.now = r.now.Add(2 * time.Minute)
	if again := r.get(target).Header().Get("Location"); again != loc {
		t.Errorf("a second ask in the window got another link:\n%s\n%s", loc, again)
	}
	r.now = r.now.Add(10 * time.Minute)
	if next := r.get(target).Header().Get("Location"); next == loc {
		t.Error("the link did not change in the next window")
	}
}

func TestAnExpiredLinkIsRefusedByR2(t *testing.T) {
	r := newSite(t, nil)
	r.keep(t, "m/one", "a", mp3, Synced)
	loc := r.get(AudioPath + "?model=m/one&voice=a").Header().Get("Location")
	// It lives 20 minutes from the window's start, no more.
	r.bucket.SetNow(func() time.Time { return r.now.Add(21 * time.Minute) })
	resp, err := http.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("an expired link answered %d", resp.StatusCode)
	}
}

func TestAnUnknownVoiceAndABadQueryAreNotServed(t *testing.T) {
	r := newSite(t, nil)
	r.keep(t, "m/one", "a", mp3, Synced)
	for _, c := range []struct {
		target string
		want   int
	}{
		{AudioPath + "?model=m/one&voice=b", http.StatusNotFound},
		{AudioPath + "?model=m/two&voice=a", http.StatusNotFound},
		{AudioPath + "?model=m/one", http.StatusBadRequest},
		{AudioPath + "?voice=a", http.StatusBadRequest},
		{AudioPath + "?model=m/one&voice=" + strings.Repeat("a", 201), http.StatusBadRequest},
		{AudioPath + "?model=m/one&voice=a%00", http.StatusBadRequest},
		// Not UTF-8 once percent-decoded: a lone byte, and a cut sequence.
		{AudioPath + "?model=m/one&voice=%ff", http.StatusBadRequest},
		{AudioPath + "?model=m/one&voice=%c3%28", http.StatusBadRequest},
		{AudioPath + "?model=%ff&voice=a", http.StatusBadRequest},
		{AudioPath + "?model=m/%c3%28&voice=a", http.StatusBadRequest},
		{ListPath + "?model=%ff", http.StatusBadRequest},
		{ListPath + "?model=%c3%28", http.StatusBadRequest},
		{ListPath + "?model=m/%e2%82", http.StatusBadRequest},
		{ListPath, http.StatusBadRequest},
	} {
		w := r.get(c.target)
		if w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.target, w.Code, w.Body.String(), c.want)
		}
		if c.want != http.StatusFound && !strings.Contains(w.Body.String(), `"error":`) {
			t.Errorf("%s: no error code in %q", c.target, w.Body.String())
		}
	}
}

func TestAMultiByteIdIsNoFault(t *testing.T) {
	r := newSite(t, nil)
	w := r.get(ListPath + "?model=m/%d0%b3%d0%be%d0%bb%d0%be%d1%81")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "m/голос") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestSamplesReadNoPersonAndTakeNoTokenOfOne(t *testing.T) {
	r := newSite(t, nil)
	r.keep(t, "m/one", "a", mp3, Synced)
	req := httptest.NewRequest(http.MethodGet, AudioPath+"?model=m/one&voice=a", nil)
	req.RemoteAddr = "203.0.113.9:4000"
	// A request that carries a cookie and a bearer is answered as any other:
	// the sample is the same for everyone.
	req.Header.Set("Authorization", "Bearer something")
	req.AddCookie(&http.Cookie{Name: "framy_session", Value: "x"})
	w := httptest.NewRecorder()
	r.site.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Errorf("%d", w.Code)
	}
}

// The class of its own limits an address, as a route that signs links must.
func TestSamplesAreRateLimitedByAddress(t *testing.T) {
	r := newSite(t, web.Limits{
		web.ClassDefault: web.ClassLimit{},
		web.ClassSample:  web.ClassLimit{IP: web.Bucket{Rate: rate.Every(time.Hour), Burst: 2}},
	})
	r.keep(t, "m/one", "a", mp3, Synced)
	codes := []int{}
	for range 3 {
		codes = append(codes, r.get(AudioPath+"?model=m/one&voice=a").Code)
	}
	if codes[0] != http.StatusFound || codes[1] != http.StatusFound || codes[2] != http.StatusTooManyRequests {
		t.Errorf("codes %v", codes)
	}
	if w := r.get(ListPath + "?model=m/one"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("the list is in the same class: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	// Another address has its own bucket.
	req := httptest.NewRequest(http.MethodGet, ListPath+"?model=m/one", nil)
	req.RemoteAddr = "203.0.113.77:1"
	w := httptest.NewRecorder()
	r.site.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("another address: %d", w.Code)
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}
