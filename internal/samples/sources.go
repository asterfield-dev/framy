// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bufio"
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
)

// The public sample files of the makers (docs/research/voice.md, section 8).
// None of them is an API contract: a page's files are renamed with the page,
// so a file that is not there is "no sample" and a voice with no sample is
// synthesized, never an error of the sync.
//
//go:embed data/*.tsv data/*.txt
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

// FishVoices is how many of the library's voices are looked at: the first
// page of the licensed ones by score, so the sync is one request.
const FishVoices = 100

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

// elevenLabs reads GET /v1/voices, which answers without a key with the 21
// default voices and their preview_url. OpenRouter's voice ids are their
// first names in lower case ("Roger - Laid-Back, Casual" is roger).
type elevenLabs struct {
	http *http.Client
	base string

	once  sync.Once
	byVoc map[string]string
	err   error
}

func (*elevenLabs) Name() string { return "elevenlabs" }

func (s *elevenLabs) URLs(ctx context.Context, model string, _ []string) (map[string]string, error) {
	if !strings.HasPrefix(model, "elevenlabs/") {
		return nil, nil
	}
	s.once.Do(func() {
		var list struct {
			Voices []struct {
				Name       string `json:"name"`
				PreviewURL string `json:"preview_url"`
			} `json:"voices"`
		}
		if s.err = getJSON(ctx, s.http, s.base+"/v1/voices", &list); s.err != nil {
			return
		}
		s.byVoc = map[string]string{}
		for _, v := range list.Voices {
			if v.PreviewURL == "" {
				continue
			}
			first, _, _ := strings.Cut(v.Name, " - ")
			first = strings.ToLower(strings.TrimSpace(first))
			if first != "" {
				s.byVoc[first] = v.PreviewURL
			}
		}
	})
	return s.byVoc, s.err
}

// fishLibrary reads the first page of Fish's voice library, the licensed
// voices by score, which answers without a key: each item's id is what a
// run names as its voice, and samples[].audio is an MP3 of it. Fish's voice
// is free text, so the catalog lists no voices of its models and the
// library's are all offered.
//
// The list is mostly clones that people uploaded (source "pvc"), some of them
// imitating real people, so a voice is kept only when it is Fish's own
// (source "licensed"), is trained and public, and has not been taken down; or
// when the owner listed its id in data/fish-allowlist.txt, which excuses the
// source and nothing else. A voice a sync no longer finds in that set has its
// sample withdrawn (Authority).
type fishLibrary struct {
	http  *http.Client
	base  string
	limit int
	// allow are the ids the owner allows besides Fish's own.
	allow []string

	once sync.Once
	urls map[string]string
	err  error
}

func (*fishLibrary) Name() string { return "fish-audio" }

func (*fishLibrary) Authoritative(model string) bool { return strings.HasPrefix(model, "fish-audio/") }

// fishVoice is the part of a library item the filter reads.
type fishVoice struct {
	ID         string `json:"_id"`
	Source     string `json:"source"`
	State      string `json:"state"`
	Visibility string `json:"visibility"`
	DMCA       bool   `json:"dmca_taken_down"`
	// Takedown is null for a voice nobody took down; any value is a reason.
	Takedown any `json:"takedown_category"`
	Samples  []struct {
		Audio string `json:"audio"`
	} `json:"samples"`
}

// sample is the file of a voice that may be served, or "".
func (v fishVoice) sample(allowed bool) string {
	if v.ID == "" || len(v.Samples) == 0 || v.Samples[0].Audio == "" {
		return ""
	}
	if v.Source != "licensed" && !allowed {
		return ""
	}
	if v.State != "trained" || v.Visibility != "public" || v.DMCA || v.Takedown != nil {
		return ""
	}
	return v.Samples[0].Audio
}

func (s *fishLibrary) URLs(ctx context.Context, model string, _ []string) (map[string]string, error) {
	if !s.Authoritative(model) {
		return nil, nil
	}
	s.once.Do(func() { s.urls, s.err = s.read(ctx) })
	return s.urls, s.err
}

func (s *fishLibrary) read(ctx context.Context) (map[string]string, error) {
	q := url.Values{"page_size": {fmt.Sprint(s.limit)}, "page_number": {"1"}, "licensed": {"true"}, "sort_by": {"score"}}
	var page struct {
		Items []fishVoice `json:"items"`
	}
	if err := getJSON(ctx, s.http, s.base+"/model?"+q.Encode(), &page); err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		// An empty page is a fault of the list, not a library with no voice:
		// answering it would withdraw every sample.
		return nil, errors.New("fish audio: the library page is empty")
	}
	allowed := map[string]bool{}
	for _, id := range s.allow {
		allowed[id] = true
	}
	urls := map[string]string{}
	seen := map[string]bool{}
	for _, it := range page.Items {
		seen[it.ID] = true
		if u := it.sample(allowed[it.ID]); u != "" {
			urls[it.ID] = u
		}
	}
	// An id the owner allowed that is not on the first page is asked for by
	// itself. A voice Fish no longer has is none; any other failure fails the
	// read, and a failed read withdraws nothing.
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
			return nil, err
		}
		it.ID = id // the answer names the voice we asked for, and no other
		if u := it.sample(true); u != "" {
			urls[id] = u
		}
	}
	return urls, nil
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

// staticSources are Seed-TTS 3.0 (all its voices, from BytePlus's voice
// page), Mistral's Voxtral 3 presets (36 voices, 37 files: Mei has a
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
	mistral, err := forModel("mistral", "mistral-voxtral-3.tsv", "mistralai/voxtral-mini-tts-3-0")
	if err != nil {
		return nil, err
	}
	deepgram, err := forModel("deepgram", "deepgram-aura-2.tsv", "deepgram/aura-2")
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
	return []Source{seed, mistral, qwen, deepgram}, nil
}
