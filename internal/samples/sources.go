// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bufio"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// The public sample files of the makers (docs/research/voice.md, section 8).
// None of them is an API contract: a page's files are renamed with the page,
// so a file that is not there is "no sample" and a voice with no sample is
// synthesized, never an error of the sync.
//
//go:embed data/*.tsv data/*.txt data/voices/*.tsv
var dataFS embed.FS

// Source knows where the public samples of some models are.
type Source interface {
	// Name is the source's name in the log.
	Name() string
	// URLs are the sample files of the model's voices, by voice id: those the
	// source knows, which are not always all of voices. A source that has
	// nothing for the model answers nil. A source is made for one sync (see
	// Syncer.Sources), so it may keep what it read.
	URLs(ctx context.Context, model string, voices []string) (map[string]string, error)
}

// Authority is a source that says which voices of a model may be served, not
// only which have a file: a sample of such a model that this source did not
// name, on a sync where it answered, is withdrawn (its row is deleted; the
// object in R2 stays, as another row may point at it). A source that failed
// withdraws nothing.
type Authority interface {
	Source
	Authoritative(model string) bool
}

// Describer is a source that says more of a voice than where its file is: its
// group and what the maker calls it.
type Describer interface {
	Source
	// Describe is the details of the voices the last URLs call named for the
	// model, by voice id.
	Describe(model string) map[string]Info
}

// Endpoints are the hosts the sources that ask a maker's server read. A
// zero field is the maker's own.
type Endpoints struct {
	ElevenLabs string
	FishAudio  string
	GrokDocs   string
}

func (e Endpoints) withDefaults() Endpoints {
	if e.ElevenLabs == "" {
		e.ElevenLabs = "https://api.elevenlabs.io"
	}
	if e.FishAudio == "" {
		e.FishAudio = "https://api.fish.audio"
	}
	if e.GrokDocs == "" {
		e.GrokDocs = "https://docs.grok.com"
	}
	return e
}

// FishVoices is how many voices of Fish's library one request asks for, and
// FishPages how many pages are read at most: the library is paged until an
// answer is empty, and 100 pages of 100 are ten times what it holds.
const (
	FishVoices = 100
	FishPages  = 100
)

// DefaultSources are the sources of the makers named in the design, reading
// through h, which must be the dialer that refuses private addresses
// (safehttp.Client): a list answered by a maker names the files to fetch,
// and a list is not trusted.
func DefaultSources(h *http.Client, e Endpoints) ([]Source, error) {
	e = e.withDefaults()
	static, err := staticSources()
	if err != nil {
		return nil, err
	}
	allow, err := FishAllowlist()
	if err != nil {
		return nil, err
	}
	return append([]Source{
		&elevenLabs{http: h, base: e.ElevenLabs},
		&fishLibrary{http: h, base: e.FishAudio, limit: FishVoices, allow: allow},
		&grokDocs{base: e.GrokDocs},
	}, static...), nil
}

// statusError is a maker's answer that is not 200.
type statusError struct {
	url    string
	code   int
	status string
}

func (e statusError) Error() string { return e.url + ": " + e.status }

// getJSON reads a maker's list: at most 8 MiB of it.
func getJSON(ctx context.Context, h *http.Client, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return statusError{url: u, code: resp.StatusCode, status: resp.Status}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into)
}

// elevenLabs reads GET /v1/voices (the 21 premade voices, no key) and
// GET /v1/shared-voices (featured and top-used public library voices, no key).
// OpenRouter's voice ids are the premade voices' first names in lower case
// ("Roger - Laid-Back, Casual" is roger), so a text model lists a premade
// voice by that name alone; a voice changer takes voice_id, so it lists one
// by its id alone. The library's voices are listed by id for both, and are
// the community's: only the premade ones are Official.
type elevenLabs struct {
	http *http.Client
	base string

	once     sync.Once
	urls     map[string]string
	urlsByID map[string]string
	info     map[string]Info
	infoByID map[string]Info
	err      error
}

func (*elevenLabs) Name() string { return "elevenlabs" }

func (*elevenLabs) mine(model string) bool {
	return strings.HasPrefix(model, "elevenlabs/eleven-") ||
		model == "elevenlabs/voice-changer" ||
		model == "elevenlabs/voice-changer-en"
}

func (s *elevenLabs) URLs(ctx context.Context, model string, _ []string) (map[string]string, error) {
	if !s.mine(model) {
		return nil, nil
	}
	s.once.Do(func() { s.err = s.read(ctx) })
	if s.err != nil {
		return nil, s.err
	}
	if model == "elevenlabs/voice-changer" || model == "elevenlabs/voice-changer-en" {
		return s.urlsByID, nil
	}
	return s.urls, nil
}

func (s *elevenLabs) Describe(model string) map[string]Info {
	if !s.mine(model) {
		return nil
	}
	if model == "elevenlabs/voice-changer" || model == "elevenlabs/voice-changer-en" {
		return s.infoByID
	}
	return s.info
}

func (s *elevenLabs) read(ctx context.Context) error {
	var list struct {
		Voices []struct {
			VoiceID     string `json:"voice_id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			PreviewURL  string `json:"preview_url"`
			Labels      struct {
				Gender      string `json:"gender"`
				Age         string `json:"age"`
				Accent      string `json:"accent"`
				Language    string `json:"language"`
				Descriptive string `json:"descriptive"`
				UseCase     string `json:"use_case"`
			} `json:"labels"`
		} `json:"voices"`
	}
	if err := getJSON(ctx, s.http, s.base+"/v1/voices", &list); err != nil {
		return err
	}
	urls := map[string]string{}
	urlsByID := map[string]string{}
	info := map[string]Info{}
	infoByID := map[string]Info{}
	// The premade voices are one entry of each picker: a text model names
	// them by first name (OpenRouter's ids) and a voice changer by id, so a
	// voice never stands twice in one list.
	premade := map[string]bool{}
	for _, v := range list.Voices {
		if v.PreviewURL == "" {
			continue
		}
		inf := Info{
			Group:       Official,
			Name:        CleanText(v.Name, MaxName),
			Description: CleanText(v.Description, MaxDescription),
			Facts:       elevenFacts(v.Labels.Gender, v.Labels.Age, v.Labels.Descriptive, v.Labels.UseCase, v.Name),
		}
		inf.Facts.Language = withAccent(v.Labels.Language, v.Labels.Accent)
		first, _, _ := strings.Cut(v.Name, " - ")
		first = strings.ToLower(strings.TrimSpace(first))
		if first != "" {
			urls[first] = v.PreviewURL
			info[first] = inf
		}
		if v.VoiceID != "" {
			premade[v.VoiceID] = true
			urlsByID[v.VoiceID] = v.PreviewURL
			infoByID[v.VoiceID] = inf
			if first == "" {
				// No first name to list it under: its id is all it has.
				urls[v.VoiceID] = v.PreviewURL
				info[v.VoiceID] = inf
			}
		}
	}
	// The library's voices are the community's, whatever the library features
	// of them: only the premade voices are the maker's own. A custom rate
	// (include_custom_rates=false) would bill their text above the model's
	// rate, which the price shown does not know, so voices with one are left
	// out. The library is a bonus: a request of it that fails leaves the
	// premade voices, not a sync without them.
	for _, q := range []string{
		"/v1/shared-voices?featured=true&page_size=100&include_custom_rates=false",
		"/v1/shared-voices?sort=usage_character_count_1y&page_size=100&include_custom_rates=false",
	} {
		var shared struct {
			Voices []struct {
				VoiceID     string `json:"voice_id"`
				Name        string `json:"name"`
				Description string `json:"description"`
				PreviewURL  string `json:"preview_url"`
				Gender      string `json:"gender"`
				Age         string `json:"age"`
				Language    string `json:"language"`
				Locale      string `json:"locale"`
				Descriptive string `json:"descriptive"`
				UseCase     string `json:"use_case"`
				Used        int64  `json:"usage_character_count_1y"`
			} `json:"voices"`
		}
		if err := getJSON(ctx, s.http, s.base+q, &shared); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		for _, v := range shared.Voices {
			if v.VoiceID == "" || v.PreviewURL == "" || premade[v.VoiceID] || urlsByID[v.VoiceID] != "" {
				continue
			}
			inf := Info{
				Group:       Community,
				Name:        CleanText(v.Name, MaxName),
				Description: CleanText(v.Description, MaxDescription),
				Facts:       elevenFacts(v.Gender, v.Age, v.Descriptive, v.UseCase, v.Name),
			}
			inf.Facts.Language, inf.Facts.Popularity = cmp.Or(languageTag(v.Locale), languageTag(v.Language)), v.Used
			urls[v.VoiceID] = v.PreviewURL
			urlsByID[v.VoiceID] = v.PreviewURL
			info[v.VoiceID] = inf
			infoByID[v.VoiceID] = inf
		}
	}
	s.urls, s.urlsByID, s.info, s.infoByID = urls, urlsByID, info, infoByID
	return nil
}

// fishLibrary reads Fish's voice library, the licensed voices by score,
// which answers without a key: each item's id is what a run names as its
// voice, and samples[].audio is an MP3 of it. Fish's voice is free text, so
// the catalog lists no voices of its models and the library's are all
// offered. Every page is read, until one is empty (456 voices on 2 December
// 2026, five pages).
//
// The library holds Fish's own voices (source "licensed", served as
// Official) and clones that people uploaded (source "pvc" and any other,
// served as Community), with the names and descriptions as Fish gives them:
// the picker shows the two apart (owner, 2 December 2026). A voice is kept
// only when it is trained and public and has not been taken down; a voice
// that stops passing has its sample withdrawn (Authority). The owner can
// pin an id beyond the pages in data/fish-allowlist.txt, which is asked
// for by itself; it is no longer needed for a community voice.
type fishLibrary struct {
	http  *http.Client
	base  string
	limit int
	// allow are the ids the owner pins besides the pages.
	allow []string

	once sync.Once
	urls map[string]string
	info map[string]Info
	// partial is a list Fish says it cut: what is missing from it may still
	// be in the library, so nothing is withdrawn by it.
	partial bool
	err     error
}

func (*fishLibrary) Name() string { return "fish-audio" }

func (*fishLibrary) mine(model string) bool { return strings.HasPrefix(model, "fish-audio/") }

func (s *fishLibrary) Authoritative(model string) bool { return s.mine(model) && !s.partial }

// fishVoice is the part of a library item the filter reads.
type fishVoice struct {
	ID          string `json:"_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Source      string `json:"source"`
	State       string `json:"state"`
	Visibility  string `json:"visibility"`
	DMCA        bool   `json:"dmca_taken_down"`
	// Takedown is null for a voice nobody took down; any value is a reason.
	Takedown any `json:"takedown_category"`
	// Tags are words of Fish's own list, Languages the codes of those the
	// voice was recorded in, TaskCount the runs it was used in.
	Tags      []string `json:"tags"`
	Languages []string `json:"languages"`
	TaskCount int64    `json:"task_count"`
	Samples   []struct {
		Audio string `json:"audio"`
	} `json:"samples"`
}

// admit is the sample file of a voice that may be served and what is known
// of it, or "" when it may not.
func (v fishVoice) admit() (string, Info) {
	if v.ID == "" || len(v.Samples) == 0 || v.Samples[0].Audio == "" {
		return "", Info{}
	}
	if v.State != "trained" || v.Visibility != "public" || v.DMCA || v.Takedown != nil {
		return "", Info{}
	}
	group := Community
	if v.Source == "licensed" {
		group = Official
	}
	facts := factsOf(v.Tags...)
	if len(v.Languages) > 0 {
		facts.Language = languageTag(v.Languages[0])
	}
	facts.Popularity = max(v.TaskCount, 0)
	return v.Samples[0].Audio, Info{Group: group, Name: CleanText(v.Title, MaxName), Description: CleanText(v.Description, MaxDescription), Facts: facts}
}

// elevenFacts reads ElevenLabs' labels of a voice, and the words its title
// has after the name ("Charlie - Deep, Confident, Energetic"): the label
// gives one tone and the title the rest.
func elevenFacts(gender, age, descriptive, use, title string) Facts {
	if gender == "neutral" {
		gender = "neutral-voice"
	}
	tags := []string{gender, age, use, descriptive}
	if _, rest, ok := strings.Cut(title, " - "); ok {
		tags = append(tags, strings.FieldsFunc(rest, func(r rune) bool { return r == ',' || r == ' ' })...)
	}
	return factsOf(tags...)
}

// accents are the regions of the accents ElevenLabs' premade voices have.
var accents = map[string]string{"american": "US", "british": "GB", "australian": "AU", "irish": "IE", "indian": "IN", "canadian": "CA"}

func withAccent(language, accent string) string {
	l := languageTag(language)
	if r := accents[accent]; l == "en" && r != "" {
		return l + "-" + r
	}
	return l
}

var tagShape = regexp.MustCompile(`^([a-z]{2,3})(-[A-Z]{2}|-[0-9]{3})?$`)

// languageTag is a library's code of a language as framy writes it, and ""
// for anything that is not one.
func languageTag(code string) string {
	m := tagShape.FindStringSubmatch(code)
	if m == nil {
		return ""
	}
	if m[1] == "tl" {
		return "fil" + m[2]
	}
	return code
}

// CleanText is a maker's text made safe to keep and show: invalid UTF-8
// and control characters become spaces, runs of white space one space, the
// ends are trimmed, and it is cut at limit characters.
func CleanText(s string, limit int) string {
	s = strings.ToValidUTF8(s, " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit]))
	}
	return s
}

func (s *fishLibrary) URLs(ctx context.Context, model string, _ []string) (map[string]string, error) {
	if !s.mine(model) {
		return nil, nil
	}
	s.once.Do(func() { s.err = s.read(ctx) })
	return s.urls, s.err
}

func (s *fishLibrary) Describe(model string) map[string]Info {
	if !s.mine(model) {
		return nil
	}
	return s.info
}

func (s *fishLibrary) read(ctx context.Context) error {
	allowed := map[string]bool{}
	for _, id := range s.allow {
		allowed[id] = true
	}
	urls := map[string]string{}
	info := map[string]Info{}
	seen := map[string]bool{}
	partial := false
	for page := 1; ; page++ {
		if page > FishPages {
			partial = true
			break
		}
		q := url.Values{"page_size": {fmt.Sprint(s.limit)}, "page_number": {fmt.Sprint(page)}, "licensed": {"true"}, "sort_by": {"score"}}
		var list struct {
			Items         []fishVoice `json:"items"`
			HasMore       *bool       `json:"has_more"`
			WindowLimited bool        `json:"window_limited"`
		}
		if err := getJSON(ctx, s.http, s.base+"/model?"+q.Encode(), &list); err != nil {
			return err
		}
		if len(list.Items) == 0 {
			if page == 1 {
				// An empty page is a fault of the list, not a library with no
				// voice: answering it would withdraw every sample.
				return errors.New("fish audio: the library page is empty")
			}
			break
		}
		for _, it := range list.Items {
			// The list is by score, which moves as it is read: a voice can
			// come twice.
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			if u, in := it.admit(); u != "" {
				urls[it.ID], info[it.ID] = u, in
			}
		}
		if list.WindowLimited {
			partial = true
		}
		if list.HasMore != nil && !*list.HasMore {
			break
		}
	}
	// An id the owner pinned that is not on the pages is asked for by itself.
	// A voice Fish no longer has is none; any other failure fails the read,
	// and a failed read withdraws nothing.
	for _, id := range s.allow {
		if seen[id] {
			continue
		}
		var it fishVoice
		err := getJSON(ctx, s.http, s.base+"/model/"+url.PathEscape(id), &it)
		var st statusError
		if errors.As(err, &st) && (st.code == http.StatusNotFound || st.code == http.StatusGone) {
			continue
		} else if err != nil {
			return err
		}
		it.ID = id // the answer names the voice we asked for, and no other
		if u, in := it.admit(); u != "" {
			urls[id], info[id] = u, in
		}
	}
	s.urls, s.info, s.partial = urls, info, partial
	return nil
}

var fishID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// FishAllowlist is the ids of data/fish-allowlist.txt.
func FishAllowlist() ([]string, error) {
	b, err := dataFS.ReadFile("data/fish-allowlist.txt")
	if err != nil {
		return nil, err
	}
	return parseFishAllowlist(string(b))
}

func parseFishAllowlist(text string) ([]string, error) {
	var ids []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		id := strings.TrimSpace(line)
		switch {
		case id == "":
		case !fishID.MatchString(id):
			return nil, fmt.Errorf("fish-allowlist.txt: %q is not a Fish voice id (32 hex characters)", id)
		case !seen[id]:
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// grokDocs names the files of docs.grok.com, one per voice id:
// /assets/audio/voice_<id>.mp3. A voice it has no file of is a 404 at the
// fetch.
type grokDocs struct{ base string }

func (*grokDocs) Name() string { return "spacexsi-docs" }

var plainID = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

func (s *grokDocs) URLs(_ context.Context, model string, voices []string) (map[string]string, error) {
	if !strings.HasPrefix(model, "x-ai/") {
		return nil, nil
	}
	out := map[string]string{}
	for _, v := range voices {
		if id := strings.ToLower(v); plainID.MatchString(id) {
			out[v] = s.base + "/assets/audio/voice_" + id + ".mp3"
		}
	}
	return out, nil
}

// table is a source of files the research collected from the makers' doc
// pages: voice by voice, for the models it names.
type table struct {
	name string
	// urls is by model, then voice.
	urls map[string]map[string]string
}

func (t *table) Name() string { return t.name }

func (t *table) URLs(_ context.Context, model string, _ []string) (map[string]string, error) {
	return t.urls[model], nil
}

// staticSources are Seed-TTS 3.0 (its voices from BytePlus's voice pages,
// each under its long id and, where another upstream of OpenRouter names it
// short, under that one too), Seed Audio 1.5 (the recordings BytePlus keeps of
// the same speakers under Seed-TTS 2.0), Mistral's Voxtral 3 presets (36 voices, 37 files: Mei has a
// Beijing and a Sichuan one, and the first is kept), Qwen (the four voices
// OpenRouter lists on 3.0, from Alibaba's voice list, and every voice of 3.1,
// which no catalog lists yet) and Deepgram's Aura-2 (all 90). The 30 older
// Voxtral presets and Deepgram's Flux have no public file, so they are
// synthesized.
func staticSources() ([]Source, error) {
	read := func(file string, cols int) ([][]string, error) {
		f, err := dataFS.Open("data/" + file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var rows [][]string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) != cols {
				return nil, fmt.Errorf("%s: %q has %d columns, want %d", file, line, len(parts), cols)
			}
			rows = append(rows, parts)
		}
		return rows, sc.Err()
	}
	// forModel makes a table of two-column files (voice, url) for one model.
	forModel := func(name, file, model string) (*table, error) {
		rows, err := read(file, 2)
		if err != nil {
			return nil, err
		}
		t := &table{name: name, urls: map[string]map[string]string{model: {}}}
		for _, r := range rows {
			t.urls[model][r[0]] = r[1]
		}
		return t, nil
	}
	seed, err := forModel("seed-tts", "seed-tts-3-0.tsv", "bytedance-seed/seed-tts-3-0")
	if err != nil {
		return nil, err
	}
	seedAudio, err := forModel("seed-audio", "seed-audio-1-5.tsv", "bytedance-seed/seed-audio-1-5")
	if err != nil {
		return nil, err
	}
	mistral, err := forModel("mistral", "mistral-voxtral-3.tsv", "mistralai/voxtral-mini-tts-3-0")
	if err != nil {
		return nil, err
	}
	// 3.1 speaks with 3.0's presets.
	mistral.urls["mistralai/voxtral-mini-tts-3-1"] = mistral.urls["mistralai/voxtral-mini-tts-3-0"]
	deepgram, err := forModel("deepgram", "deepgram-aura-2.tsv", "deepgram/aura-2")
	if err != nil {
		return nil, err
	}
	stepfun, err := forModel("stepfun", "stepfun-stepaudio.tsv", "stepfun/stepaudio-3-tts")
	if err != nil {
		return nil, err
	}
	qwen := &table{name: "qwen", urls: map[string]map[string]string{}}
	rows, err := read("qwen.tsv", 3)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if qwen.urls[r[0]] == nil {
			qwen.urls[r[0]] = map[string]string{}
		}
		qwen.urls[r[0]][r[1]] = r[2]
	}
	return []Source{seed, seedAudio, mistral, qwen, deepgram, stepfun}, nil
}
