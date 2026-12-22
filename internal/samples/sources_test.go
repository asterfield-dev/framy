// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/safehttp"
)

func tableOf(t *testing.T, name string) *table {
	t.Helper()
	sources, err := staticSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		if s.Name() == name {
			return s.(*table)
		}
	}
	t.Fatalf("no source %q", name)
	return nil
}

// The tables are what the research collected from the makers' pages
// (docs/research/voice/data and voice.md, section 8).
func TestTheTablesOfTheMakersAreWhole(t *testing.T) {
	for _, c := range []struct {
		source, model string
		count         int
	}{
		{"seed-tts", "bytedance-seed/seed-tts-3-0", 1027},
		{"seed-audio", "bytedance-seed/seed-audio-1-5", 180},
		{"mistral", "mistralai/voxtral-mini-tts-3-0", 36},
		{"mistral", "mistralai/voxtral-mini-tts-3-1", 36},
		{"deepgram", "deepgram/aura-2", 90},
		{"qwen", "qwen/qwen-audio-3.0-tts-flash", 2},
		{"qwen", "qwen/qwen-audio-3.0-tts-plus", 2},
		{"qwen", "qwen/qwen-audio-3.1-tts-plus", 4},
		{"qwen", "qwen/qwen-audio-3.1-tts-flash", 153},
	} {
		got := tableOf(t, c.source).urls[c.model]
		if len(got) != c.count {
			t.Errorf("%s of %s: %d files, want %d", c.source, c.model, len(got), c.count)
		}
		for voice, u := range got {
			p, err := url.Parse(u)
			if err != nil || safehttp.CheckURL(p) != nil || !strings.HasPrefix(u, "https://") {
				t.Errorf("%s %s: %q is not a URL framy fetches", c.model, voice, u)
			}
		}
	}
}

// The voices OpenRouter lists for Qwen-Audio 3.0, whose files are on
// Alibaba's help pages.
func TestQwenThreePointZeroHasItsFourVoices(t *testing.T) {
	q := tableOf(t, "qwen")
	for model, voices := range map[string][]string{
		"qwen/qwen-audio-3.0-tts-flash": {"loongjohn", "longanhuan_v3.6"},
		"qwen/qwen-audio-3.0-tts-plus":  {"longanlingxin", "longanlufeng"},
	} {
		for _, v := range voices {
			u := q.urls[model][v]
			if !strings.HasPrefix(u, "https://help-static-aliyun-doc.aliyuncs.com/") || !strings.HasSuffix(u, ".wav") {
				t.Errorf("%s %s: %q", model, v, u)
			}
		}
	}
}

func TestNoTableNamesACelebrityVoice(t *testing.T) {
	sources, err := staticSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		for model, voices := range s.(*table).urls {
			for v := range voices {
				if Excluded(v) {
					t.Errorf("%s names %s of %s", s.Name(), v, model)
				}
			}
		}
	}
}

func TestMistralNamesBothFormatsItsFilesCome(t *testing.T) {
	m := tableOf(t, "mistral").urls["mistralai/voxtral-mini-tts-3-0"]
	if !strings.HasSuffix(m["voice_3132"], "/Russian-default.m4a") || !strings.HasSuffix(m["voice_478"], ".mp3") {
		t.Errorf("Tatiana %q, Sheila %q", m["voice_3132"], m["voice_478"])
	}
	// Mei has two files, Beijing and Sichuan; the first is kept.
	if !strings.HasSuffix(m["voice_3142"], "Chinese-Beijing-Mei.mp3") {
		t.Errorf("Mei %q", m["voice_3142"])
	}
}

func TestASourceAnswersOnlyForItsOwnModels(t *testing.T) {
	sources, err := DefaultSources(nil, Endpoints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		urls, err := s.URLs(context.Background(), "openai/not-a-voice-model", []string{"a"})
		if err != nil || len(urls) != 0 {
			t.Errorf("%s answered %v, %v for a model that is not its", s.Name(), urls, err)
		}
	}
}

func TestElevenLabsReadsPremadeAndSharedVoices(t *testing.T) {
	r := newRig(t)
	r.maker.handle("/v1/voices", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"voices":[
			{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George - Warm, Captivating","description":"Warm\nstoryteller","labels":{"gender":"male","accent":"british","age":"middle_aged","language":"en","use_case":"narrative_story"},"preview_url":"https://x.test/el/george.mp3"},
			{"voice_id":"NO_PREVIEW","name":"Silent","preview_url":""}
		]}`)
	})
	r.maker.handle("/v1/shared-voices", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		if q.Get("page_size") != "100" {
			t.Errorf("page_size = %q", q.Get("page_size"))
		}
		// A voice with a custom rate would bill above the price shown.
		if q.Get("include_custom_rates") != "false" {
			t.Errorf("include_custom_rates = %q", q.Get("include_custom_rates"))
		}
		switch {
		case q.Get("featured") == "true":
			fmt.Fprint(w, `{"voices":[
				{"voice_id":"feat1","name":"Featured\tVoice","description":"Curated  voice.","preview_url":"https://x.test/el/feat1.mp3","featured":true,"notice_period":0},
				{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"Duplicate Premade","preview_url":"https://x.test/el/dup.mp3","featured":false}
			]}`)
		case q.Get("sort") == "usage_character_count_1y":
			fmt.Fprint(w, `{"voices":[
				{"voice_id":"longNotice","name":"Long Notice","description":"Licensed","preview_url":"https://x.test/el/long.mp3","featured":false,"notice_period":365},
				{"voice_id":"comm1","name":"Community Voice","description":"User shared","gender":"female","age":"young","language":"en","locale":"en-GB","descriptive":"sassy","use_case":"social_media","usage_character_count_1y":7,"preview_url":"https://x.test/el/comm1.mp3","featured":false,"notice_period":90},
				{"voice_id":"feat1","name":"Featured Duplicate","preview_url":"https://x.test/el/dup2.mp3","featured":false},
				{"voice_id":"noprev","name":"No Preview","preview_url":""}
			]}`)
		default:
			t.Errorf("unexpected shared-voices query: %v", q)
			http.NotFound(w, req)
		}
	})

	src := &elevenLabs{http: r.maker.client(), base: "https://api.elevenlabs.io"}
	ctx := context.Background()

	// Models without a voice parameter get nothing.
	for _, m := range []string{"elevenlabs/voice-isolator", "elevenlabs/dubbing", "openai/gpt-image-2"} {
		urls, err := src.URLs(ctx, m, nil)
		if err != nil || urls != nil {
			t.Errorf("%s: %v, %v", m, urls, err)
		}
		if d := src.Describe(m); d != nil {
			t.Errorf("%s describe: %v", m, d)
		}
	}

	// TTS models list a premade voice by its lowercase name alone, which both
	// the OpenRouter and the direct offer take, and the library's by id.
	ttsURLs, err := src.URLs(ctx, "elevenlabs/eleven-v4", nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTTS := map[string]string{
		"george":     "https://x.test/el/george.mp3",
		"feat1":      "https://x.test/el/feat1.mp3",
		"longNotice": "https://x.test/el/long.mp3",
		"comm1":      "https://x.test/el/comm1.mp3",
	}
	if len(ttsURLs) != len(wantTTS) {
		t.Fatalf("tts urls = %v, want %v", ttsURLs, wantTTS)
	}
	for k, w := range wantTTS {
		if ttsURLs[k] != w {
			t.Errorf("tts %s = %q, want %q", k, ttsURLs[k], w)
		}
	}
	info := src.Describe("elevenlabs/eleven-v4")
	for k, want := range map[string]Info{
		"george": {Group: Official, Name: "George - Warm, Captivating", Description: "Warm storyteller",
			Facts: Facts{Language: "en-GB", Gender: "male", Age: "adult", Tones: []string{"warm"}, Uses: []string{"narration"}}},
		"feat1":      {Group: Community, Name: "Featured Voice", Description: "Curated voice."},
		"longNotice": {Group: Community, Name: "Long Notice", Description: "Licensed"},
		"comm1": {Group: Community, Name: "Community Voice", Description: "User shared",
			Facts: Facts{Language: "en-GB", Gender: "female", Age: "young", Tones: []string{"playful"}, Uses: []string{"social"}, Popularity: 7}},
	} {
		if !info[k].equal(want) {
			t.Errorf("info[%s] = %+v, want %+v", k, info[k], want)
		}
	}
	if len(info) != len(wantTTS) {
		t.Errorf("info = %v", info)
	}

	// Voice Changer models only take direct voice_ids (no OpenRouter lowercase names).
	for _, m := range []string{"elevenlabs/voice-changer", "elevenlabs/voice-changer-en"} {
		vcURLs, err := src.URLs(ctx, m, nil)
		if err != nil {
			t.Fatal(err)
		}
		if vcURLs["george"] != "" || vcURLs["JBFqnCBsd6RMkjVDRZzb"] != "https://x.test/el/george.mp3" || len(vcURLs) != 4 {
			t.Errorf("%s urls = %v", m, vcURLs)
		}
		vcInfo := src.Describe(m)
		if _, ok := vcInfo["george"]; ok || vcInfo["comm1"].Group != Community || vcInfo["JBFqnCBsd6RMkjVDRZzb"].Group != Official || vcInfo["feat1"].Group != Community {
			t.Errorf("%s info = %v", m, vcInfo)
		}
	}
}

// The library is a bonus: when it does not answer, the premade voices stay.
func TestElevenLabsKeepsThePremadeVoicesWhenTheLibraryFails(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"a 500":        func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
		"a 429":        func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "slow down", http.StatusTooManyRequests) },
		"not JSON":     func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"a 404":        func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) },
		"a bad answer": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"voices":"x"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.maker.handle("/v1/voices", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"voices":[{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George - Warm","preview_url":"https://x.test/el/george.mp3"}]}`)
			})
			r.maker.handle("/v1/shared-voices", handler)
			src := &elevenLabs{http: r.maker.client(), base: "https://api.elevenlabs.io"}
			urls, err := src.URLs(context.Background(), "elevenlabs/eleven-v4", nil)
			if err != nil || len(urls) != 1 || urls["george"] == "" {
				t.Errorf("urls = %v, %v", urls, err)
			}
		})
	}
}

func TestSyncKeepsSharedVoicesWhenModelTakesTextVoice(t *testing.T) {
	r := newRig(t)
	r.maker.serve("/el/george.mp3", mp3)
	r.maker.serve("/el/shared.mp3", wav)
	r.maker.handle("/v1/voices", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"voices":[{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George - Warm","preview_url":"https://x.test/el/george.mp3"}]}`)
	})
	r.maker.handle("/v1/shared-voices", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("featured") == "true" {
			fmt.Fprint(w, `{"voices":[{"voice_id":"shared1","name":"Shared Official","preview_url":"https://x.test/el/shared.mp3","featured":true}]}`)
			return
		}
		fmt.Fprint(w, `{"voices":[]}`)
	})
	r.models = []catalog.Model{
		{
			ID: "elevenlabs/eleven-v4", Kind: catalog.Speech, Name: "Eleven v4",
			Offers: []catalog.Offer{
				{ID: "openrouter:elevenlabs/eleven-v4", ModelID: "elevenlabs/eleven-v4", Provider: catalog.OpenRouter, Kind: catalog.Speech,
					Params: map[string]catalog.Param{"voice": {Type: catalog.Enum, Values: []any{"george"}}}},
				{ID: "elevenlabs:eleven_v4", ModelID: "elevenlabs/eleven-v4", Provider: catalog.ElevenLabs, Kind: catalog.Speech,
					Params: map[string]catalog.Param{"voice": {Type: catalog.Text}}},
			},
		},
	}
	r.sources = []Source{&elevenLabs{http: r.maker.client(), base: "https://api.elevenlabs.io"}}

	rep := r.once()
	// A premade voice is one entry (its name), not two (name and id).
	if rep.Voices != 2 || rep.Fetched != 2 || rep.Failed != 0 {
		t.Fatalf("report = %+v", rep)
	}
	for _, voice := range []string{"george", "shared1"} {
		if _, err := r.records.Get(context.Background(), "elevenlabs/eleven-v4", voice); err != nil {
			t.Errorf("missing %s: %v", voice, err)
		}
	}
	if _, err := r.records.Get(context.Background(), "elevenlabs/eleven-v4", "JBFqnCBsd6RMkjVDRZzb"); err == nil {
		t.Error("a premade voice is listed by its id as well as by its name")
	}
}
