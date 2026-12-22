// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// The ids of ElevenLabs' models, as catalog/elevenlabs.yaml names them.
const (
	modelV4          = "eleven_v4"
	modelV4Turbo     = "eleven_v4_turbo"
	modelFlashV25    = "eleven_flash_v2_5"
	modelFlashV2     = "eleven_flash_v2"
	modelV3          = "eleven_v3"
	modelMultiV2     = "eleven_multilingual_v2"
	modelSTSv2       = "eleven_voice_changer_v2"
	modelSTSMulti    = "eleven_multilingual_sts_v2"
	modelSTSEnglish  = "eleven_english_sts_v2"
	modelIsolation   = "audio-isolation"
	modelDubbing     = "dubbing_v2.5"
	modelDubbingV2   = "dubbing_v2" // runs made before 2.5 took its place
	referencesParam  = "input_references"
	framesSetting    = "frame_images"
	voiceSetting     = "voice"
	secondVoiceParam = "second_voice"
)

// op is what a plan does once the key is found.
type op int

const (
	// opSpeak: a JSON call that answers with the audio of a text.
	opSpeak op = iota
	// opConvert: a multipart call that answers with the audio of a clip
	// changed to another voice; opIsolate the same with the voice cleaned.
	opConvert
	opIsolate
	// opDub starts a dubbing project.
	opDub
	// opImage and opVideo start a generation of the Flows.
	opImage
	opVideo
)

// idPattern is the shape of an id ElevenLabs gave: a project, a language, a
// generation, an asset. It keeps an id from becoming anything but a segment
// of a path.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// voiceIDPattern is the shape of a voice id: ElevenLabs' are twenty letters
// and digits. It is kept a little wider, so an id of another length is
// ElevenLabs' to refuse, and it keeps a pasted string from becoming a path.
var voiceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// plan is a run framy has checked before asking for the key. The body of a
// JSON call keeps a slot where a file of the person's goes.
type plan struct {
	op    op
	model string
	// path is the path of the call and its query, under the API root.
	path string
	// json is the body of a JSON call; form and file those of a multipart one.
	json map[string]any
	form []field
	// input is the file of the multipart call, as an index of the job's files.
	input     int
	fileField string
	// outType is the media type of the audio a voice call answers with.
	outType string
	// cost is what a voice's text costs, nil where framy cannot say.
	cost *float64
	// rate is the dollars of one character of the model, so the characters
	// ElevenLabs reports in its character-cost header can be priced.
	rate float64
	// media are the files a Flows body refers to, by the slots it holds.
	media []mediaSlot
	// dubbing: the target language, and whether it is added in a second call
	// so that the cloning strength can be set.
	target string
	cloned *int
}

// slot stands in a JSON body for a file of the person's, as its index among
// the job's files. It is replaced by the reference that names the file.
type slot int

// mediaSlot says what the file of a slot is, so it is sent in a form its field
// takes.
type mediaSlot struct {
	input int
	// kind is image, video or audio.
	kind string
}

func (pl *plan) refer(input int, kind string) slot {
	if !slices.ContainsFunc(pl.media, func(m mediaSlot) bool { return m.input == input }) {
		pl.media = append(pl.media, mediaSlot{input: input, kind: kind})
	}
	return slot(input)
}

// fill puts the references in the places of the slots.
func fill(v any, refs map[int]map[string]any) any {
	switch x := v.(type) {
	case slot:
		return refs[int(x)]
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = fill(e, refs)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = fill(e, refs)
		}
		return out
	}
	return v
}

// settingsOf walks the settings of a job in order, checks each against the
// offer's descriptor and hands it to take. A setting the offer lacks, or that
// the descriptor does not allow the value of, is refused; so is one the
// adapter has no field for, so a request never carries a field ElevenLabs
// rejects.
func settingsOf(j jobs.Job, skip map[string]bool, take func(name string, v any) error) error {
	of := j.Offer
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil || skip[name] {
			continue
		}
		if err := listed(of, name, v); err != nil {
			return err
		}
		if err := take(name, v); err != nil {
			return err
		}
	}
	return nil
}

func listed(of catalog.Offer, name string, v any) error {
	p, ok := of.Params[name]
	if !ok {
		return refused("%s is not a setting of %s", name, of.ID)
	}
	switch p.Type {
	case catalog.Enum:
		for _, allowed := range p.Values {
			if sameValue(allowed, v) {
				return nil
			}
		}
		return refused("%s does not accept %v for %s", of.ID, v, name)
	case catalog.Range:
		n, ok := floatNumber(v)
		if !ok {
			return refused("%s must be a number", name)
		}
		if (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
			return refused("%s = %v is outside %v..%v", name, v, deref(p.Min), deref(p.Max))
		}
		if (name == "seed" || name == "cloning_strength") && math.Trunc(n) != n {
			return refused("%s must be a whole number", name)
		}
		return nil
	case catalog.Boolean:
		if _, ok := v.(bool); !ok {
			return refused("%s must be true or false", name)
		}
		return nil
	case catalog.Text:
		if _, ok := v.(string); !ok {
			return refused("%s must be text", name)
		}
		return nil
	}
	return refused("%s has unsupported type %q", name, p.Type)
}

func deref(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}

func sameValue(a, b any) bool {
	if an, aok := floatNumber(a); aok {
		if bn, bok := floatNumber(b); bok {
			return an == bn
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func floatNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return float64(x), !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func wholeNumber(v any) (int, bool) {
	f, ok := floatNumber(v)
	if !ok || math.Trunc(f) != f {
		return 0, false
	}
	return int(f), true
}

func text(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// kindOf is the kind of file a media type is: image, video or audio.
func kindOf(contentType string) string {
	t, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	k, _, _ := strings.Cut(t, "/")
	switch k {
	case "image", "video", "audio":
		return k
	}
	return ""
}

// canonicalType is the media type ElevenLabs names a file's by, for the
// spellings players and phones write.
func canonicalType(contentType string) string {
	t, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	switch t {
	case "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return "audio/wav"
	case "audio/mp3", "audio/x-mpeg":
		return "audio/mpeg"
	case "image/jpg", "image/pjpeg":
		return "image/jpeg"
	}
	return t
}

// frames reads frame_images: the roles of the first files, in order.
func frames(of catalog.Offer, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var list []string
	switch v := raw.(type) {
	case []string:
		list = v
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, refused("frame_images must be a list of frame roles")
			}
			list = append(list, s)
		}
	default:
		return nil, refused("frame_images must be a list of frame roles")
	}
	if len(list) == 0 {
		return nil, nil
	}
	p, ok := of.Params[framesSetting]
	if !ok {
		return nil, refused("%s takes no frame images", of.ID)
	}
	seen := map[string]bool{}
	for _, f := range list {
		if seen[f] {
			return nil, refused("frame_images lists %q twice", f)
		}
		if !slices.ContainsFunc(p.Values, func(v any) bool { return fmt.Sprint(v) == f }) {
			return nil, refused("%s does not accept %q in frame_images", of.ID, f)
		}
		seen[f] = true
	}
	if seen["last_frame"] && !seen["first_frame"] {
		return nil, refused("%s needs a first frame beside a last frame", of.ID)
	}
	return list, nil
}
