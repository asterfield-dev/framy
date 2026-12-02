// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// cloner is a voice model that takes sounds, and a picture where image is
// set, as OpenRouter's speech list gives HeyGen Voice 1 and Seed Audio 1.0.
func cloner(id string, image bool) catalog.Offer {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Enum, Values: []any{"nadine"}},
		"response_format": {Type: catalog.Enum, Values: []any{"mp3", "pcm"}},
	}
	in := []string{"text", "audio"}
	if image {
		in = append(in, "image")
	}
	return catalog.Offer{
		ID: "openrouter:" + id, ModelID: id, Provider: catalog.OpenRouter, ProviderModelID: id,
		Kind: catalog.Speech, Params: params, InputModalities: in,
		Routes: []catalog.Route{{Provider: "seed", Params: params}},
	}
}

// cloneFake answers a voice and its cost at once.
func cloneFake() *speechFake {
	return &speechFake{
		speech:     sound("audio/mpeg", mp3),
		generation: []func(http.ResponseWriter){record(`"total_cost":0.002,"usage":0.002,"is_byok":false,"upstream_inference_cost":null`)},
	}
}

func consented(j jobs.Job) jobs.Job {
	j.Consent = &jobs.Consent{By: j.UserID, At: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), Version: "voice-consent-2026-12-02"}
	return j
}

func clip(n string) jobs.Input {
	return jobs.Input{ContentType: "audio/wav", URL: "https://r2.example/incoming/" + n + ".wav", Bytes: 1 << 20}
}

// A clip goes as input_references, as a link OpenRouter fetches with its
// format, and a picture after the sounds; the request names no voice.
func TestAClipGoesAsAReference(t *testing.T) {
	f := cloneFake()
	j := consented(voiceJob(cloner("heygen/heygen-voice-1", true), map[string]any{"response_format": "mp3"}))
	j.Inputs = []jobs.Input{
		{ContentType: "image/jpeg", URL: "https://r2.example/scene.jpg"},
		{ContentType: "audio/mpeg", URL: "https://r2.example/voice.mp3"},
	}
	if _, err := serveSpeech(t, f).Submit(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"type": "input_audio", "input_audio": map[string]any{"url": "https://r2.example/voice.mp3", "format": "mp3"}},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://r2.example/scene.jpg"}},
	}
	if got := f.body["input_references"]; !reflect.DeepEqual(got, want) {
		t.Errorf("input_references %v, want %v", got, want)
	}
	if _, set := f.body["voice"]; set {
		t.Errorf("a cloned voice named a voice too: %v", f.body["voice"])
	}
}

// Seed Audio takes up to three clips, and with more than one the text names
// each where it speaks, as @Audio1 to @Audio3.
func TestSeedAudioNamesItsClips(t *testing.T) {
	seed := cloner("bytedance-seed/seed-audio-1-0", true)
	f := cloneFake()
	j := consented(voiceJob(seed, nil))
	j.Prompt = "@Audio1: Hello. @Audio2: Hi there."
	j.Inputs = []jobs.Input{clip("a"), clip("b")}
	if _, err := serveSpeech(t, f).Submit(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if refs, _ := f.body["input_references"].([]any); len(refs) != 2 {
		t.Fatalf("input_references %v", f.body["input_references"])
	}

	for name, tc := range map[string]struct {
		text  string
		clips int
		want  string
	}{
		"a clip not named":        {"@Audio1: Hello.", 2, "@Audio2 is not named"},
		"a clip named not sent":   {"@Audio1 and @Audio3", 2, "names @Audio3"},
		"four clips":              {"@Audio1 @Audio2 @Audio3 @Audio4", 4, "at most 3"},
		"one clip, none named ok": {"Hello.", 1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := cloneFake()
			j := consented(voiceJob(seed, nil))
			j.Prompt = tc.text
			for i := range tc.clips {
				j.Inputs = append(j.Inputs, clip(string(rune('a'+i))))
			}
			_, err := serveSpeech(t, f).Submit(context.Background(), j)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if pe := classOf(t, err); pe.Class != jobs.Invalid || !strings.Contains(pe.Error(), tc.want) {
				t.Errorf("%v, want Invalid with %q", err, tc.want)
			}
			if f.speeches != 0 {
				t.Error("the run went")
			}
		})
	}
}

// A voice made from a picture alone (Seed Audio's voice design) is no
// clone: it needs no word of the person's.
func TestAVoiceFromAPictureNeedsNoConsent(t *testing.T) {
	f := cloneFake()
	j := voiceJob(cloner("bytedance-seed/seed-audio-1-0", true), nil)
	j.Inputs = []jobs.Input{{ContentType: "image/png", URL: "https://r2.example/face.png"}}
	if _, err := serveSpeech(t, f).Submit(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if refs, _ := f.body["input_references"].([]any); len(refs) != 1 {
		t.Errorf("input_references %v", f.body["input_references"])
	}
}

// Nothing is sent of a clone without the person's word, of a clone that
// also names a voice, of a voice kept elsewhere, or of a file the model
// does not take.
func TestACloneIsRefusedBeforeTheRun(t *testing.T) {
	heygen := cloner("heygen/heygen-voice-1", true)
	for name, j := range map[string]jobs.Job{
		"no consent": func() jobs.Job {
			j := voiceJob(heygen, nil)
			j.Inputs = []jobs.Input{clip("a")}
			return j
		}(),
		"consent with no version": func() jobs.Job {
			j := consented(voiceJob(heygen, nil))
			j.Consent.Version = ""
			j.Inputs = []jobs.Input{clip("a")}
			return j
		}(),
		"a voice beside the clip": func() jobs.Job {
			j := consented(voiceJob(heygen, map[string]any{"voice": "nadine"}))
			j.Inputs = []jobs.Input{clip("a")}
			return j
		}(),
		"a stored voice": func() jobs.Job {
			j := consented(voiceJob(heygen, nil))
			j.Voice = &jobs.Voice{ID: 3, ProviderVoiceID: "voice_abc"}
			return j
		}(),
		"a picture to a model without": func() jobs.Job {
			j := consented(voiceJob(cloner("fish-audio/s2.1-pro", false), nil))
			j.Inputs = []jobs.Input{clip("a"), {ContentType: "image/png", URL: "https://r2.example/p.png"}}
			return j
		}(),
		"a sound of another format": func() jobs.Job {
			j := consented(voiceJob(heygen, nil))
			j.Inputs = []jobs.Input{{ContentType: "audio/ogg", URL: "https://r2.example/v.ogg"}}
			return j
		}(),
		"a link that is no link": func() jobs.Job {
			j := consented(voiceJob(heygen, nil))
			j.Inputs = []jobs.Input{{ContentType: "audio/wav", URL: "file:///etc/passwd"}}
			return j
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			f := &speechFake{}
			_, err := serveSpeech(t, f).Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s, want %s", pe.Class, jobs.Invalid)
			}
			if name == "no consent" && !errors.Is(err, jobs.ErrNoConsent) {
				t.Errorf("%v is not ErrNoConsent", err)
			}
			if f.speeches != 0 {
				t.Errorf("%d requests went", f.speeches)
			}
		})
	}
}

// textVoice is a voice model whose voice is free text, as Fish's and Seed
// Audio's are, refusing the values the overlay excludes.
func textVoice(id string, refused ...any) catalog.Offer {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Text, Refused: refused},
		"response_format": {Type: catalog.Enum, Values: []any{"mp3"}},
	}
	return catalog.Offer{
		ID: "openrouter:" + id, ModelID: id, Provider: catalog.OpenRouter, ProviderModelID: id,
		Kind: catalog.Speech, Params: params, InputModalities: []string{"text", "audio"},
		Routes: []catalog.Route{{Provider: "fish", Params: params}},
	}
}

// Fish's voice is one of the public library voices framy offers, asked
// again before anything is paid: any other id may be a clone of someone's
// made at Fish, and is refused, as every id is when framy cannot ask.
func TestAFishVoiceIsOneOfTheLibrarys(t *testing.T) {
	const public, someones = "8ef4a238714b45718ce04243307c57a7", "0123456789abcdef0123456789abcdef"
	fish := textVoice("fish-audio/s2.1-pro")
	for name, tc := range map[string]struct {
		voice   string
		library func(context.Context, string, string) (bool, error)
		class   jobs.Class
	}{
		"public": {public, func(_ context.Context, model, v string) (bool, error) {
			return model == fish.ModelID && v == public, nil
		}, ""},
		"someone's":  {someones, func(_ context.Context, _, v string) (bool, error) { return v == public, nil }, jobs.Invalid},
		"no library": {public, nil, jobs.Invalid},
		"unread":     {public, func(context.Context, string, string) (bool, error) { return false, errors.New("db down") }, jobs.Internal},
	} {
		t.Run(name, func(t *testing.T) {
			f := cloneFake()
			p := serveSpeech(t, f)
			p.cfg.LibraryVoice = tc.library
			_, err := p.Submit(context.Background(), voiceJob(fish, map[string]any{"voice": tc.voice}))
			if tc.class == "" {
				if err != nil || f.body["voice"] != public {
					t.Fatalf("%v, voice %v", err, f.body["voice"])
				}
				return
			}
			if pe := classOf(t, err); pe.Class != tc.class {
				t.Errorf("class %s, want %s", pe.Class, tc.class)
			}
			if tc.class == jobs.Invalid && !errors.Is(err, jobs.ErrNotLibraryVoice) {
				t.Errorf("%v is not ErrNotLibraryVoice", err)
			}
			if f.speeches != 0 {
				t.Errorf("%d requests went", f.speeches)
			}
		})
	}
}

// Seed Audio's free-text voice refuses the ids the overlay excludes, in any
// case, before anything is paid.
func TestSeedAudioRefusesAnExcludedVoice(t *testing.T) {
	seed := textVoice("bytedance-seed/seed-audio-1-0", "multi_male_brad_pitt_p1_v3_uranus_bigtts")
	f := cloneFake()
	_, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(seed, map[string]any{"voice": "Multi_Male_Brad_Pitt_P1_V3_Uranus_BigTTS"}))
	if pe := classOf(t, err); pe.Class != jobs.Invalid {
		t.Errorf("class %s", pe.Class)
	}
	if f.speeches != 0 {
		t.Errorf("%d requests went", f.speeches)
	}
	f = cloneFake()
	if _, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(seed, map[string]any{"voice": "multi_male_ryan_v3_uranus_bigtts"})); err != nil {
		t.Errorf("another voice: %v", err)
	}
}
