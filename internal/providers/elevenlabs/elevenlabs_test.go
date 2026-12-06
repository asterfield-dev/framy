// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
)

func TestTheKeyGoesInTheHeaderAndNowhereElse(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("ID3sound") })
	if _, err := submit(t, f.provider(""), jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)); err != nil {
		t.Fatal(err)
	}
	s := f.only(t)
	if got := s.Header.Get("xi-api-key"); got != testKey {
		t.Errorf("xi-api-key = %q", got)
	}
	if s.Header.Get("Authorization") != "" {
		t.Errorf("Authorization = %q", s.Header.Get("Authorization"))
	}
	if strings.Contains(s.Path+s.Query, "0123456789abcdef") || strings.Contains(string(s.Body), "0123456789abcdef") {
		t.Errorf("the key is in the URL or the body: %s?%s", s.Path, s.Query)
	}
}

func TestUserAgentIsSent(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("sound") })
	p := New(Config{Base: f.URL, HTTP: f.Client(), UserAgent: "framy-test/1", Key: func(context.Context, jobs.Job) (string, string, error) { return testKey, "", nil }})
	if _, err := submit(t, p, jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)); err != nil {
		t.Fatal(err)
	}
	if got := f.only(t).Header.Get("User-Agent"); got != "framy-test/1" {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestRegionPicksTheHost(t *testing.T) {
	// Without a base override, each region has its own host.
	for region, want := range map[string]string{
		"":       "https://api.elevenlabs.io",
		"global": "https://api.elevenlabs.io",
		"eu":     "https://api.eu.residency.elevenlabs.io",
		"in":     "https://api.in.residency.elevenlabs.io",
		"sg":     "https://api.sg.residency.elevenlabs.io",
	} {
		got, err := New(Config{}).root(region)
		if err != nil || got != want || got != keys.ElevenLabsBase(region) {
			t.Errorf("region %q: %q, %v", region, got, err)
		}
	}
	_, err := New(Config{}).root("moon")
	if pe := asJobError(t, err); pe.Class != jobs.Key {
		t.Errorf("an unknown region is %s", pe.Class)
	}
	// A test's base wins over the region.
	if got, _ := New(Config{Base: "http://x.test/"}).root("eu"); got != "http://x.test" {
		t.Errorf("base = %q", got)
	}
}

func TestKeyLookupFailures(t *testing.T) {
	j := jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)
	ctx := context.Background()
	cases := []struct {
		name  string
		p     *Provider
		class jobs.Class
	}{
		{"no lookup", New(Config{}), jobs.Key},
		{"no key", New(Config{Key: func(context.Context, jobs.Job) (string, string, error) { return "", "", nil }}), jobs.Key},
		{"a class", New(Config{Key: func(context.Context, jobs.Job) (string, string, error) {
			return "", "", &jobs.Error{Class: jobs.Money, Err: errors.New("none")}
		}}), jobs.Money},
		{"a failure", New(Config{Key: func(context.Context, jobs.Job) (string, string, error) { return "", "", errors.New("db down") }}), jobs.Internal},
	}
	for _, c := range cases {
		_, err := c.p.Submit(ctx, j)
		if pe := asJobError(t, err); pe.Class != c.class {
			t.Errorf("%s: class %s, want %s", c.name, pe.Class, c.class)
		}
	}
}

func TestNothingIsAskedForTheKeyWhenTheRunIsRefused(t *testing.T) {
	asked := false
	p := New(Config{Key: func(context.Context, jobs.Job) (string, string, error) { asked = true; return testKey, "", nil }})
	_, err := p.Submit(context.Background(), jobOf(t, "eleven_v4", catalog.Speech, "  ", nil))
	if pe := asJobError(t, err); pe.Class != jobs.Refused || asked {
		t.Errorf("class %s, key asked %v", pe.Class, asked)
	}
}

func TestOtherKindsHaveNoAdapter(t *testing.T) {
	j := jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)
	j.Kind = catalog.Kind("text")
	_, err := New(Config{}).Submit(context.Background(), j)
	if pe := asJobError(t, err); pe.Class != jobs.NoAdapter {
		t.Errorf("class %s", pe.Class)
	}
}

func TestPollRefusesIdsItDidNotMake(t *testing.T) {
	f := serve(t, func(seen) reply { t.Error("a request was sent"); return reply{} })
	p := f.provider("")
	for _, id := range []string{"", "x", "foo:bar", "img:", "img:../../etc", "img:a/b", "vid:a?b=1", "dub:", "dub:p", "dub:a/b:c", "dub:p:l/m", "dub::l", "tts:abc"} {
		_, err := p.Poll(context.Background(), jobs.Job{ProviderJobID: id, Kind: catalog.Video})
		if pe := asJobError(t, err); pe.Class != jobs.Internal {
			t.Errorf("%q: class %s", id, pe.Class)
		}
	}
}

func TestFetchBringsTheFileFromItsLinkAndNeverSendsTheKey(t *testing.T) {
	f := serve(t, func(s seen) reply {
		switch s.Path {
		case "/files/clip.mp3":
			return reply{status: 200, contentType: "audio/mpeg", body: []byte("the clip")}
		case "/files/gone":
			return reply{status: 403, body: []byte("denied")}
		case "/files/empty":
			return reply{status: 200}
		}
		return reply{status: 404}
	})
	p := f.provider("")
	ctx := context.Background()
	got, err := p.fetch(ctx, 0, jobs.Input{URL: f.URL + "/files/clip.mp3?X-Amz-Signature=secret"})
	if err != nil || string(got) != "the clip" {
		t.Fatalf("fetch = %q, %v", got, err)
	}
	if k := f.only(t).Header.Get("xi-api-key"); k != "" {
		t.Errorf("the key went to the file's host: %q", k)
	}
	for path, class := range map[string]jobs.Class{"/files/gone": jobs.Storage, "/files/empty": jobs.Storage} {
		_, err := p.fetch(ctx, 2, jobs.Input{URL: f.URL + path + "?X-Amz-Signature=secret"})
		pe := asJobError(t, err)
		if pe.Class != class || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", path, err)
		}
	}
	// A size the queue found, over the bound, is never fetched.
	_, err = p.fetch(ctx, 0, jobs.Input{URL: f.URL + "/files/clip.mp3", Bytes: maxInput + 1})
	if pe := asJobError(t, err); pe.Class != jobs.Refused {
		t.Errorf("an oversize file: %v", err)
	}
	for _, in := range []jobs.Input{{URL: "http://files.test/x"}, {URL: "ftp://x"}, {URL: ""}, {URL: "data:audio/mpeg,raw"}, {URL: "data:audio/mpeg;base64,!!!"}} {
		_, err := p.fetch(ctx, 0, in)
		if pe := asJobError(t, err); pe.Class != jobs.Refused {
			t.Errorf("%q: class %s", in.URL, pe.Class)
		}
	}
	// A refused link says nothing of its signature either.
	_, err = New(Config{HTTP: &http.Client{}}).fetch(ctx, 0, jobs.Input{URL: "https://127.0.0.1:1/x?X-Amz-Signature=secret"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v", err)
	}
}

func TestDataURLInputs(t *testing.T) {
	p := New(Config{})
	got, err := p.fetch(context.Background(), 0, dataInput("audio/mpeg", []byte("abc")))
	if err != nil || string(got) != "abc" {
		t.Fatalf("fetch = %q, %v", got, err)
	}
}

func TestMediaTypeNames(t *testing.T) {
	for in, want := range map[string]string{
		"audio/x-wav": "audio/wav", "AUDIO/WAVE; x=1": "audio/wav", "audio/mp3": "audio/mpeg", "image/jpg": "image/jpeg", "video/mp4": "video/mp4",
	} {
		if got := canonicalType(in); got != want {
			t.Errorf("canonicalType(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/ogg": ".ogg", "audio/aac": ".aac", "audio/flac": ".flac", "audio/webm": ".webm",
		"video/mp4": ".mp4", "video/quicktime": ".mov", "image/webp": ".webp", "image/heif": ".heif", "text/plain": "",
	} {
		if got := extension(in); got != want {
			t.Errorf("extension(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"audio/mpeg": "audio", "Video/MP4; a=b": "video", "image/png": "image", "text/plain": "", "": ""} {
		if got := kindOf(in); got != want {
			t.Errorf("kindOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSoundCutShortByTheDeadlineIsATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if pe := soundError(ctx, context.Canceled, 1<<20); pe.Class != jobs.Interrupted {
		t.Errorf("class %s", pe.Class)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	if pe := soundError(ctx, context.DeadlineExceeded, 1<<20); pe.Class != jobs.Timeout {
		t.Errorf("class %s", pe.Class)
	}
}
