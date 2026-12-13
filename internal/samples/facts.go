// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Facts are what a voice is like, in words framy knows in its sixteen
// languages, so a person can look for a low man's voice for a story and not
// read a thousand names. Each is what the voice's maker says of it: a field
// its maker says nothing of is empty, and framy never guesses one, a gender
// from a name least of all.
type Facts struct {
	// Language is the voice's own, a BCP 47 code with a region where the
	// maker states the accent; empty for a voice with no language of its own.
	Language string `json:"language,omitempty"`
	// Gender is female, male or neutral; Age is young, adult or old.
	Gender string `json:"gender,omitempty"`
	Age    string `json:"age,omitempty"`
	// Tones (Tones) and Uses (Uses) are how it sounds and what its maker
	// recommends it for, the most telling first.
	Tones []string `json:"tones,omitempty"`
	Uses  []string `json:"uses,omitempty"`
	// Popularity is how much the maker's library says the voice is used, to
	// order the voices of one model by. Its unit is the library's own.
	Popularity int64 `json:"popularity,omitempty"`
}

// Empty reports whether nothing is known.
func (f Facts) Empty() bool { return reflect.DeepEqual(f, Facts{}) }

// Tones, Uses, Genders and Ages are every word a Facts can hold. The site has
// a translation of each (web.tone.*, web.vuse.*, web.gender.*, web.age.*).
var (
	Genders = []string{"female", "male", "neutral"}
	Ages    = []string{"young", "adult", "old"}
	Uses    = []string{"narration", "teaching", "conversation", "social", "ads", "character", "news", "support"}
	Tones   = []string{"calm", "warm", "soft", "deep", "high", "clear", "friendly", "professional", "energetic", "bright",
		"confident", "expressive", "serious", "playful", "raspy", "dark", "relaxed", "caring", "neutral", "breathy", "sad", "angry", "curious",
		"happy", "cheerful", "excited", "frustrated", "confused", "sarcastic", "ashamed", "jealous"}
)

// Voice is a voice as a picker shows it: its name cleaned, the maker's own
// words of it, and its facts.
type Voice struct {
	Voice       string `json:"voice"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Facts
}

// known are the voices of data/voices, by model and in the maker's order:
// what the research read in the makers' documentation, whose pages and the
// day are named at the top of each file. Fish's and ElevenLabs' voices are
// not there: the sync reads what their libraries say (Info.Facts).
var known = sync.OnceValues(func() (map[string][]Voice, error) {
	files, err := fs.Glob(dataFS, "data/voices/*.tsv")
	if err != nil {
		return nil, err
	}
	out := map[string][]Voice{}
	for _, name := range files {
		b, err := dataFS.ReadFile(name)
		if err != nil {
			return nil, err
		}
		models, voices, err := parseVoices(string(b))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, m := range models {
			out[m] = append(out[m], voices...)
		}
	}
	return out, nil
})

// parseVoices reads a file of data/voices: a line "# models: <id> <id>", other
// comments, and a voice a line in eight columns: id, name, language, gender,
// age, tones, uses, description. A word framy does not know is an error.
func parseVoices(text string) (models []string, voices []Voice, err error) {
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(line, "# models:"); ok {
			models = strings.Fields(rest)
			continue
		}
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 8 || c[0] == "" {
			return nil, nil, fmt.Errorf("%q has %d columns, want 8", line, len(c))
		}
		v := Voice{Voice: c[0], Name: c[1], Description: c[7], Facts: Facts{Language: c[2], Gender: c[3], Age: c[4], Tones: words(c[5]), Uses: words(c[6])}}
		if err := v.Facts.check(); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", v.Voice, err)
		}
		if seen[v.Voice] {
			return nil, nil, fmt.Errorf("%s stands twice", v.Voice)
		}
		seen[v.Voice] = true
		voices = append(voices, v)
	}
	if len(models) == 0 {
		return nil, nil, fmt.Errorf("no line # models:")
	}
	return models, voices, nil
}

func words(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func (f Facts) check() error {
	if f.Gender != "" && !slices.Contains(Genders, f.Gender) {
		return fmt.Errorf("no such gender: %q", f.Gender)
	}
	if f.Age != "" && !slices.Contains(Ages, f.Age) {
		return fmt.Errorf("no such age: %q", f.Age)
	}
	for _, t := range f.Tones {
		if !slices.Contains(Tones, t) {
			return fmt.Errorf("no such tone: %q", t)
		}
	}
	for _, u := range f.Uses {
		if !slices.Contains(Uses, u) {
			return fmt.Errorf("no such use: %q", u)
		}
	}
	return nil
}

// VoicesKnown are the voices of a model framy can say something of: those its
// maker's documentation describes, in its order, then those whose library the
// sync read, the rows of their samples.
func VoicesKnown(model string, rows []Sample) []Voice {
	all, err := known()
	if err != nil {
		// The files are in the binary and a test reads each: an error here
		// cannot come by itself, and a picker without facts still works.
		all = nil
	}
	out := slices.Clone(all[model])
	at := map[string]int{}
	for i, v := range out {
		at[v.Voice] = i
	}
	for _, s := range rows {
		if s.Name == "" && s.Description == "" && s.Facts.Empty() {
			continue
		}
		if _, ok := at[s.Voice]; ok {
			continue
		}
		out = append(out, Voice{Voice: s.Voice, Name: DisplayName(s.Name), Description: s.Description, Facts: s.Facts})
	}
	return out
}

var titleCut = regexp.MustCompile(`\s+[-|\x{2013}\x{2014}]\s+|\s*[｜|]\s*`)

// DisplayName is the name in a library's title: what stands before the dash
// or the bar its owner put a description after ("Brian - Deep, Resonant",
// "桃桃｜软萌俏皮少女音"), without pictures, and not shouted.
func DisplayName(title string) string {
	clean := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Variation_Selector, r) {
				return ' '
			}
			return r
		}, s)
		return strings.Join(strings.Fields(s), " ")
	}
	whole := clean(title)
	name := whole
	if at := titleCut.FindStringIndex(whole); at != nil && at[0] > 0 {
		name = whole[:at[0]]
	}
	// A word of four letters or more in capitals is a name shouted; a shorter
	// one may be initials.
	parts := strings.Fields(name)
	for i, w := range parts {
		r := []rune(w)
		if len(r) >= 4 && strings.ToUpper(w) == w && strings.ToLower(w) != w && !strings.ContainsFunc(w, unicode.IsDigit) {
			parts[i] = string(r[0]) + strings.ToLower(string(r[1:]))
		}
	}
	return strings.Join(parts, " ")
}

// tagFacts are the words of a library's tags in framy's. Fish's and
// ElevenLabs' are read by it alike; a tag it does not name says nothing.
var tagFacts = map[string]struct{ gender, age, tone, use string }{
	"female": {gender: "female"}, "male": {gender: "male"}, "neutral-voice": {gender: "neutral"},
	"young": {age: "young"}, "middle-aged": {age: "adult"}, "old": {age: "old"},

	"sad": {tone: "sad"}, "angry": {tone: "angry"}, "raspy": {tone: "raspy"}, "husky": {tone: "raspy"}, "rough": {tone: "raspy"}, "gravelly": {tone: "raspy"},
	"breathy": {tone: "breathy"}, "whispery": {tone: "breathy"}, "dark": {tone: "dark"}, "mysterious": {tone: "dark"},
	"playful": {tone: "playful"}, "cute": {tone: "playful"}, "sassy": {tone: "playful"}, "quirky": {tone: "playful"}, "trickster": {tone: "playful"},
	"serious": {tone: "serious"}, "formal": {tone: "serious"}, "deep": {tone: "deep"}, "high": {tone: "high"},
	"energetic": {tone: "energetic"}, "dynamic": {tone: "energetic"}, "hyped": {tone: "energetic"}, "excited": {tone: "energetic"}, "enthusiastic": {tone: "energetic"}, "enthusiast": {tone: "energetic"}, "fierce": {tone: "energetic"},
	"bright": {tone: "bright"}, "cheerful": {tone: "bright"}, "upbeat": {tone: "bright"}, "optimist": {tone: "bright"},
	"confident": {tone: "confident"}, "authoritative": {tone: "confident"}, "dominant": {tone: "confident"}, "firm": {tone: "confident"}, "steady": {tone: "confident"},
	"expressive": {tone: "expressive"}, "dramatic": {tone: "expressive"}, "cinematic": {tone: "expressive"}, "animated": {tone: "expressive"},
	"professional": {tone: "professional"}, "friendly": {tone: "friendly"}, "charming": {tone: "friendly"}, "down-to-earth": {tone: "friendly"}, "pleasant": {tone: "friendly"},
	"empathetic": {tone: "caring"}, "comforting": {tone: "caring"}, "reassuring": {tone: "caring"},
	"soft": {tone: "soft"}, "gentle": {tone: "soft"}, "smooth": {tone: "soft"}, "velvety": {tone: "soft"},
	"clear": {tone: "clear"}, "crisp": {tone: "clear"}, "warm": {tone: "warm"},
	"relaxed": {tone: "relaxed"}, "casual": {tone: "relaxed"}, "chill": {tone: "relaxed"}, "laid-back": {tone: "relaxed"},
	"calm": {tone: "calm"}, "meditative": {tone: "calm"}, "balanced": {tone: "calm"}, "neutral": {tone: "neutral"}, "neutral-tone": {tone: "neutral"}, "monotone": {tone: "neutral"},

	"character-voice": {use: "character"}, "character": {use: "character"}, "characters-animation": {use: "character"}, "anime": {use: "character"}, "gaming": {use: "character"},
	"advertisement": {use: "ads"}, "announcer": {use: "ads"}, "customer-service": {use: "support"}, "radio": {use: "news"}, "radio-host": {use: "news"}, "broadcaster": {use: "news"}, "news": {use: "news"},
	"social-media": {use: "social"}, "youtube": {use: "social"}, "educational": {use: "teaching"}, "informative-educational": {use: "teaching"}, "teacher": {use: "teaching"}, "educator": {use: "teaching"},
	"conversational": {use: "conversation"}, "podcast": {use: "conversation"}, "host": {use: "conversation"},
	"narration": {use: "narration"}, "storytelling": {use: "narration"}, "narrative": {use: "narration"}, "narrative-story": {use: "narration"}, "narrator": {use: "narration"}, "storyteller": {use: "narration"}, "documentary": {use: "narration"}, "audiobook": {use: "narration"}, "audio-book": {use: "narration"},
}

// telling is the order the tones of a tagged voice are given in: the rarer a
// word in Fish's library, the more it says (nearly every voice there is calm
// and warm: 472 and 420 of 489, 13 December 2026).
var telling = []string{"sad", "angry", "raspy", "breathy", "dark", "playful", "serious", "energetic", "bright", "confident", "high", "deep", "expressive",
	"professional", "friendly", "neutral", "caring", "clear", "soft", "relaxed", "warm", "calm"}

// factsOf reads the tags of a voice.
func factsOf(tags ...string) Facts {
	var f Facts
	tones, uses := map[string]bool{}, map[string]bool{}
	for _, t := range tags {
		k := tagFacts[strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(t)), "_", "-"), " ", "-")]
		if f.Gender == "" {
			f.Gender = k.gender
		}
		if f.Age == "" {
			f.Age = k.age
		}
		tones[k.tone], uses[k.use] = true, true
	}
	if tones["deep"] {
		// A voice tagged both is a low one whose tags list the whole scale.
		delete(tones, "high")
	}
	for _, t := range telling {
		if tones[t] {
			f.Tones = append(f.Tones, t)
		}
	}
	for _, u := range Uses {
		if uses[u] {
			f.Uses = append(f.Uses, u)
		}
	}
	return f
}
