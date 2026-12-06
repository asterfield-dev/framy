// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/jobs"
)

func TestListAccountVoices(t *testing.T) {
	pages := 0
	f := serve(t, func(s seen) reply {
		pages++
		if pages == 1 {
			return jsonReply(200, `{"voices":[
				{"voice_id":"aaaaaaaaaaaaaaaaaaaa","name":"Mine","category":"cloned","preview_url":"https://p.example/a.mp3","labels":{"accent":"british","age":"","n":3}},
				{"voice_id":"../bad","name":"Bad","category":"cloned","labels":{}}],
				"has_more":true,"total_count":3,"next_page_token":"tok 1"}`)
		}
		return jsonReply(200, `{"voices":[{"voice_id":"bbbbbbbbbbbbbbbbbbbb","name":"Added","category":"generated","labels":null}],"has_more":false,"total_count":3}`)
	})
	got, err := f.provider("").ListAccountVoices(context.Background(), testKey, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "aaaaaaaaaaaaaaaaaaaa" || got[0].Name != "Mine" || got[0].Category != "cloned" ||
		got[0].PreviewURL != "https://p.example/a.mp3" || got[1].ID != "bbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("voices = %+v", got)
	}
	if l := got[0].Labels; len(l) != 1 || l["accent"] != "british" {
		t.Errorf("labels = %v", l)
	}
	calls := f.requests()
	if len(calls) != 2 {
		t.Fatalf("%d calls", len(calls))
	}
	q, _ := url.ParseQuery(calls[0].Query)
	if calls[0].Method != "GET" || calls[0].Path != "/v2/voices" || q.Get("voice_type") != "non-default" || q.Get("page_size") != "100" || q.Has("next_page_token") {
		t.Errorf("first call = %s?%s", calls[0].Path, calls[0].Query)
	}
	if q2, _ := url.ParseQuery(calls[1].Query); q2.Get("next_page_token") != "tok 1" {
		t.Errorf("second call = %s", calls[1].Query)
	}
	if calls[0].Header.Get("xi-api-key") != testKey {
		t.Error("no key")
	}
}

func TestListAccountVoicesStopsAtItsBound(t *testing.T) {
	n := 0
	f := serve(t, func(seen) reply {
		n++
		return jsonReply(200, `{"voices":[],"has_more":true,"total_count":0,"next_page_token":"again"}`)
	})
	if _, err := f.provider("").ListAccountVoices(context.Background(), testKey, ""); err != nil || n != maxVoicePages {
		t.Errorf("%d pages, %v", n, err)
	}
}

func TestListAccountVoicesErrors(t *testing.T) {
	f := serve(t, func(seen) reply { return jsonReply(401, `{"detail":{"message":"bad `+testKey+`"}}`) })
	_, err := f.provider("").ListAccountVoices(context.Background(), testKey, "")
	pe := asJobError(t, err)
	var ks interface{ KeyStatus() string }
	if pe.Class != jobs.Key || !errors.As(err, &ks) || ks.KeyStatus() != "invalid" || strings.Contains(err.Error(), "0123456789abcdef") {
		t.Errorf("error = %v", err)
	}
	if _, err := New(Config{}).ListAccountVoices(context.Background(), testKey, "moon"); err == nil {
		t.Error("an unknown region was taken")
	}
}

func TestGetVoice(t *testing.T) {
	f := serve(t, func(s seen) reply {
		switch s.Path {
		case "/v1/voices/aaaaaaaaaaaaaaaaaaaa":
			return jsonReply(200, `{"voice_id":"aaaaaaaaaaaaaaaaaaaa","name":"Mine","category":"professional","labels":{"gender":"female"},"preview_url":"https://p.example/x.mp3"}`)
		case "/v1/voices/cccccccccccccccccccc":
			return jsonReply(200, `{"voice_id":"dddddddddddddddddddd","name":"Other"}`)
		case "/v1/voices/gone":
			return jsonReply(404, `{"detail":{"code":"voice_not_found","message":"No such voice."}}`)
		case "/v1/voices/legacy":
			return jsonReply(400, `{"detail":{"status":"voice_not_found","message":"No such voice."}}`)
		}
		return jsonReply(500, `{}`)
	})
	p := f.provider("")
	v, err := p.GetVoice(context.Background(), testKey, "", " aaaaaaaaaaaaaaaaaaaa ")
	if err != nil || v.ID != "aaaaaaaaaaaaaaaaaaaa" || v.Name != "Mine" || v.Category != "professional" || v.Labels["gender"] != "female" {
		t.Fatalf("voice = %+v, %v", v, err)
	}
	if c := f.requests()[0]; c.Method != "GET" || c.Query != "with_settings=false" {
		t.Errorf("request = %s?%s", c.Method, c.Query)
	}
	for _, id := range []string{"gone", "legacy", "../x", "", "a/b"} {
		if _, err := p.GetVoice(context.Background(), testKey, "", id); !errors.Is(err, ErrNoSuchVoice) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := p.GetVoice(context.Background(), testKey, "", "cccccccccccccccccccc"); err == nil || errors.Is(err, ErrNoSuchVoice) {
		t.Errorf("another voice's answer was taken: %v", err)
	}
	for _, id := range []string{"../x", "a/b"} {
		for _, c := range f.requests() {
			if strings.Contains(c.Path, "..") || c.Path == "/v1/voices/"+id {
				t.Errorf("an id that is a path was sent: %s", c.Path)
			}
		}
	}
	// A key problem is not "no such voice".
	f = serve(t, func(seen) reply { return jsonReply(401, `{"detail":{"message":"bad"}}`) })
	if _, err := f.provider("").GetVoice(context.Background(), testKey, "", "aaaaaaaaaaaaaaaaaaaa"); errors.Is(err, ErrNoSuchVoice) {
		t.Error("a bad key reads as a missing voice")
	}
}

func TestCreateVoice(t *testing.T) {
	f := serve(t, func(seen) reply {
		return jsonReply(200, `{"voice_id":"eeeeeeeeeeeeeeeeeeee","requires_verification":true}`)
	})
	v, err := f.provider("eu").CreateVoice(context.Background(), testKey, "eu", NewVoice{
		Name: "  My voice ", Audio: []byte("the clip"), ContentType: "audio/x-wav", RemoveNoise: true,
	})
	if err != nil || v.ID != "eeeeeeeeeeeeeeeeeeee" || v.Name != "My voice" || !v.RequiresVerification {
		t.Fatalf("voice = %+v, %v", v, err)
	}
	s := f.only(t)
	if s.Method != "POST" || s.Path != "/v1/voices/add" {
		t.Errorf("request = %s %s", s.Method, s.Path)
	}
	fields, field, name, ct, file := s.form(t)
	if field != "files" || ct != "audio/wav" || string(file) != "the clip" || !strings.HasSuffix(name, ".wav") {
		t.Errorf("file: %s %s %s", field, name, ct)
	}
	if fields["name"][0] != "My voice" || fields["remove_background_noise"][0] != "true" || len(fields) != 2 {
		t.Errorf("fields = %v", fields)
	}
	// Without the clean-up, the field is not sent.
	f = serve(t, func(seen) reply {
		return jsonReply(200, `{"voice_id":"eeeeeeeeeeeeeeeeeeee","requires_verification":false}`)
	})
	if v, err := f.provider("").CreateVoice(context.Background(), testKey, "", NewVoice{Name: "x", Audio: []byte("a"), ContentType: "audio/mpeg"}); err != nil || v.RequiresVerification {
		t.Fatalf("voice = %+v, %v", v, err)
	}
	if fields, _, _, _, _ := f.only(t).form(t); len(fields) != 1 {
		t.Errorf("fields = %v", fields)
	}
}

func TestCreateVoiceRefusalsAndErrors(t *testing.T) {
	f := serve(t, func(seen) reply { t.Error("a request was sent"); return reply{} })
	p := f.provider("")
	ok := NewVoice{Name: "x", Audio: []byte("a"), ContentType: "audio/mpeg"}
	for name, v := range map[string]NewVoice{
		"no name":     {Name: " ", Audio: ok.Audio, ContentType: ok.ContentType},
		"long name":   {Name: strings.Repeat("я", 101), Audio: ok.Audio, ContentType: ok.ContentType},
		"no audio":    {Name: "x", ContentType: ok.ContentType},
		"a big clip":  {Name: "x", Audio: make([]byte, maxRecording+1), ContentType: ok.ContentType},
		"not a sound": {Name: "x", Audio: ok.Audio, ContentType: "image/png"},
	} {
		_, err := p.CreateVoice(context.Background(), testKey, "", v)
		if pe := asJobError(t, err); pe.Class != jobs.Refused {
			t.Errorf("%s: %v", name, err)
		}
	}
	f = serve(t, func(seen) reply {
		return jsonReply(402, `{"detail":{"code":"paid_plan_required","message":"Cloning needs a paid plan."}}`)
	})
	_, err := f.provider("").CreateVoice(context.Background(), testKey, "", ok)
	pe := asJobError(t, err)
	var ks interface{ KeyStatus() string }
	if pe.Class != jobs.Refused || !errors.As(err, &ks) || ks.KeyStatus() != "" || pe.Said() != "Cloning needs a paid plan." {
		t.Errorf("error = %v", err)
	}
	f = serve(t, func(seen) reply { return jsonReply(200, `{"requires_verification":false}`) })
	if _, err := f.provider("").CreateVoice(context.Background(), testKey, "", ok); asJobError(t, err).Class != jobs.ProviderFailed {
		t.Errorf("an answer with no id: %v", err)
	}
}

func TestDeleteVoice(t *testing.T) {
	f := serve(t, func(s seen) reply {
		if s.Path == "/v1/voices/gone" {
			return jsonReply(404, `{"detail":{"code":"voice_not_found","message":"no"}}`)
		}
		if s.Path == "/v1/voices/denied" {
			return jsonReply(403, `{"detail":{"code":"missing_permissions","message":"no"}}`)
		}
		return jsonReply(200, `{"status":"ok"}`)
	})
	p := f.provider("")
	if err := p.DeleteVoice(context.Background(), testKey, "", "aaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if c := f.requests()[0]; c.Method != "DELETE" || c.Path != "/v1/voices/aaaaaaaaaaaaaaaaaaaa" {
		t.Errorf("request = %s %s", c.Method, c.Path)
	}
	if err := p.DeleteVoice(context.Background(), testKey, "", "gone"); !errors.Is(err, ErrNoSuchVoice) {
		t.Errorf("gone: %v", err)
	}
	for _, id := range []string{"", "../x", "a/b"} {
		if err := p.DeleteVoice(context.Background(), testKey, "", id); !errors.Is(err, ErrNoSuchVoice) {
			t.Errorf("%q: %v", id, err)
		}
	}
	err := p.DeleteVoice(context.Background(), testKey, "", "denied")
	if pe := asJobError(t, err); pe.Class != jobs.Refused {
		t.Errorf("denied: %v", err)
	}
	if len(f.requests()) != 3 {
		t.Errorf("%d requests: ids that are paths were sent", len(f.requests()))
	}
}

func TestIsVoiceID(t *testing.T) {
	for id, want := range map[string]bool{"JBFqnCBsd6RMkjVDRZzb": true, "a_b-c": true, "": false, "a/b": false, "a b": false, "..": false} {
		if IsVoiceID(id) != want {
			t.Errorf("%q: %v", id, !want)
		}
	}
}
