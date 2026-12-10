// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// dialogueOffer is Gemini 3.8 Flash TTS as the catalog lists it where its
// text input takes turns: second_voice beside voice, on both routes.
func dialogueOffer() catalog.Offer {
	of := geminiOffer()
	of.Params["second_voice"] = of.Params["voice"]
	for i := range of.Routes {
		of.Routes[i].Params = of.Params
	}
	return of
}

func TestADialogueGoesAsTurnsOfTwoVoices(t *testing.T) {
	j := voiceJob(dialogueOffer(), map[string]any{"voice": "Kore", "second_voice": "Puck", "instructions": "cheerful"})
	j.Prompt = "Ann: Hi, how are you?\nBen (tired, yawning): Not too bad,\nhow about you?\nann: Fine."
	call, err := speechRequest(j, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"input":[{"text":"Hi, how are you?","voice":"Kore"},{"instructions":"tired, yawning","text":"Not too bad,\nhow about you?","voice":"Puck"},{"text":"Fine.","voice":"Kore"}],` +
		`"instructions":"cheerful","model":"google/gemini-3.8-flash-tts","provider":{"sort":"price"},"response_format":"wav","user":"` + jobs.SafetyID(j.UserID) + `","voice":"Kore"}`
	if got := bodyJSON(t, call.body); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if _, sent := call.body["second_voice"]; sent {
		t.Error("second_voice went as a field of the request")
	}
}

func TestOneVoiceStaysOneText(t *testing.T) {
	j := voiceJob(dialogueOffer(), map[string]any{"voice": "Kore"})
	j.Prompt = "Ann: this is read as it is."
	call, err := speechRequest(j, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if call.body["input"] != j.Prompt {
		t.Errorf("input %v", call.body["input"])
	}
}

func TestADialogueThatCannotBeRightIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name     string
		of       catalog.Offer
		settings map[string]any
		prompt   string
		inputs   []jobs.Input
		want     string
	}{
		{name: "a model whose text takes no turns", of: geminiOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Puck"}, prompt: "Ann: hi\nBen: hi", want: "second_voice is not a setting here"},
		{name: "no first voice", of: dialogueOffer(), settings: map[string]any{"second_voice": "Puck"}, prompt: "Ann: hi\nBen: hi", want: "first speaker"},
		{name: "one speaker", of: dialogueOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Puck"}, prompt: "Ann: hi\nAnn: again", want: "has 1"},
		{name: "a third speaker", of: dialogueOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Puck"}, prompt: "Ann: hi\nBen: hi\nCid: hi", want: "brings a third"},
		{name: "no speaker first", of: dialogueOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Puck"}, prompt: "hello\nAnn: hi", want: "starts with a line"},
		{name: "a turn with no words", of: dialogueOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Puck"}, prompt: "Ann:\nBen: hi", want: "no words"},
		{name: "a voice not the model's", of: dialogueOffer(), settings: map[string]any{"voice": "Kore", "second_voice": "Zed"}, prompt: "Ann: hi\nBen: hi", want: "second_voice=Zed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := voiceJob(tc.of, tc.settings)
			j.Prompt, j.Inputs = tc.prompt, tc.inputs
			_, err := speechRequest(j, time.Now())
			pe := classOf(t, err)
			if pe.Class != jobs.Invalid || !strings.Contains(pe.Error(), tc.want) {
				t.Errorf("class %s, error %q; want a refusal mentioning %q", pe.Class, pe.Error(), tc.want)
			}
		})
	}
}

// Fish takes no reference with turns: a dialogue speaks with the voices.
func TestADialogueTakesNoClipOfAVoice(t *testing.T) {
	_, err := dialogue("Ann: hi\nBen: hi", "", "b", true)
	if pe := classOf(t, err); pe.Class != jobs.Invalid || !strings.Contains(pe.Error(), "no clip") {
		t.Errorf("error %v", err)
	}
}
