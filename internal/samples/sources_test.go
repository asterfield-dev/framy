// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"context"
	"net/url"
	"strings"
	"testing"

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
		{"seed-tts", "bytedance-seed/seed-tts-3-0", 512},
		{"mistral", "mistralai/voxtral-mini-tts-3-0", 36},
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
