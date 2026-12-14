// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// voice is one item of Fish's library as a test writes it; the zero value is
// a voice that passes every filter.
type fishItem struct {
	id, title, description    string
	source, state, visibility string
	dmca                      bool
	takedown                  string // "" is null
	audio                     string
	extra                     string // more fields, with a comma before
}

func (f fishItem) json() string {
	def := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	takedown := "null"
	if f.takedown != "" {
		takedown = fmt.Sprintf("%q", f.takedown)
	}
	samples := "[]"
	if f.audio != "" {
		samples = fmt.Sprintf(`[{"audio":%q}]`, f.audio)
	}
	return fmt.Sprintf(`{"_id":%q,"title":%q,"description":%q,"source":%q,"state":%q,"visibility":%q,"dmca_taken_down":%v,"takedown_category":%s,"samples":%s%s}`,
		f.id, f.title, f.description, def(f.source, "licensed"), def(f.state, "trained"), def(f.visibility, "public"), f.dmca, takedown, samples, f.extra)
}

// fishPage is the only page of a library.
func fishPage(items ...fishItem) string { return fishList(`"has_more":false`, items...) }

// fishList is a page of the library with the fields beside its items, if any.
func fishList(fields string, items ...fishItem) string {
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = it.json()
	}
	if fields != "" {
		fields += ","
	}
	return `{"total":` + fmt.Sprint(len(items)) + `,` + fields + `"items":[` + strings.Join(parts, ",") + `]}`
}

// pages answers /model with the page the query numbers, and an empty one past
// the last.
func (r *rig) pages(t *testing.T, pages ...string) {
	t.Helper()
	r.maker.handle("/model", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		if q.Get("licensed") != "true" || q.Get("sort_by") != "score" || q.Get("page_size") != "100" {
			t.Errorf("query %v", q)
		}
		n, err := strconv.Atoi(q.Get("page_number"))
		if err != nil || n < 1 {
			t.Errorf("page %q", q.Get("page_number"))
		}
		if n < 1 || n > len(pages) {
			fmt.Fprint(w, fishList(""))
			return
		}
		fmt.Fprint(w, pages[n-1])
	})
}

// kept is the voices of a model that have a sample, as one string.
func (r *rig) kept(model string) string {
	rows, _ := r.records.List(context.Background(), model)
	var got []string
	for _, s := range rows {
		got = append(got, s.Voice)
	}
	return strings.Join(got, ",")
}

func (r *rig) fish(allow ...string) *fishLibrary {
	return &fishLibrary{http: r.maker.client(), base: "https://api.fish.audio", limit: FishVoices, allow: allow}
}

func TestFishKeepsItsOwnVoicesAndTheCommunitysApart(t *testing.T) {
	r := newRig(t)
	// Fish's voice is free text: the catalog lists none of its library.
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
	r.pages(t, fishPage(
		fishItem{id: "own", title: "さとる Satoru", description: "A calm voice.\n\tFor  stories.",
			extra: `,"tags":["male","middle-aged","calm","deep","high","storytelling","nonsense"],"languages":["tl"],"task_count":12`, audio: "https://platform.r2.fish.audio/task/own.mp3"},
		fishItem{id: "clone", source: "pvc", title: "Somebody", audio: "https://platform.r2.fish.audio/task/clone.mp3"},
		fishItem{id: "other", source: "?", audio: "https://platform.r2.fish.audio/task/other.mp3"},
		fishItem{id: "untrained", state: "created", audio: "https://platform.r2.fish.audio/task/x.mp3"},
		fishItem{id: "private", source: "pvc", visibility: "private", audio: "https://platform.r2.fish.audio/task/x.mp3"},
		fishItem{id: "unlisted", visibility: "unlist", audio: "https://platform.r2.fish.audio/task/x.mp3"},
		fishItem{id: "dmca", source: "pvc", dmca: true, audio: "https://platform.r2.fish.audio/task/x.mp3"},
		fishItem{id: "taken", source: "pvc", takedown: "impersonation", audio: "https://platform.r2.fish.audio/task/x.mp3"},
		fishItem{id: "nofile"},
	))
	for _, f := range []string{"own", "clone", "other", "x"} {
		r.maker.serve("/task/"+f+".mp3", mp3)
	}
	r.sources = []Source{r.fish()}
	rep := r.once()
	if rep.Fetched != 3 || rep.Voices != 3 {
		t.Fatalf("report %+v", rep)
	}
	if got := r.kept("fish-audio/s2.1-pro"); got != "clone,other,own" {
		t.Fatalf("kept %s", got)
	}
	for voice, want := range map[string]Info{
		"own": {Group: Official, Name: "さとる Satoru", Description: "A calm voice. For stories.",
			Facts: Facts{Language: "fil", Gender: "male", Age: "adult", Tones: []string{"deep", "calm"}, Uses: []string{"narration"}, Popularity: 12}},
		"clone": {Group: Community, Name: "Somebody"},
		"other": {Group: Community},
	} {
		s, _ := r.records.Get(context.Background(), "fish-audio/s2.1-pro", voice)
		if !s.Info().equal(want) {
			t.Errorf("%s: %+v, want %+v", voice, s.Info(), want)
		}
	}
	if r.maker.hit("/task/x.mp3") != 0 {
		t.Error("the file of a voice that fails the filters was read")
	}
}

func TestFishReadsEveryPage(t *testing.T) {
	item := func(id, source string) fishItem {
		return fishItem{id: id, source: source, audio: "https://platform.r2.fish.audio/task/" + id + ".mp3"}
	}
	for name, c := range map[string]struct {
		pages []string
		asked int
	}{
		// The library says when it ends.
		"has more": {[]string{
			fishList(`"has_more":true`, item("a", ""), item("b", "pvc")),
			// By score, which moved as it was read: b comes twice.
			fishList(`"has_more":true`, item("b", "pvc"), item("c", "pvc")),
			fishList(`"has_more":false`, item("d", "")),
		}, 3},
		// Without the field, an empty page ends it.
		"empty page": {[]string{
			fishList("", item("a", ""), item("b", "pvc")),
			fishList("", item("c", "pvc")),
			fishList("", item("d", "")),
		}, 4},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
			r.pages(t, c.pages...)
			for _, f := range []string{"a", "b", "c", "d"} {
				r.maker.serve("/task/"+f+".mp3", mp3)
			}
			r.sources = []Source{r.fish()}
			if rep := r.once(); rep.Voices != 4 || rep.Fetched != 4 {
				t.Errorf("report %+v", rep)
			}
			if got := r.kept("fish-audio/s2.1-pro"); got != "a,b,c,d" {
				t.Errorf("kept %s", got)
			}
			if n := r.maker.hit("/model"); n != c.asked {
				t.Errorf("%d pages asked for, want %d", n, c.asked)
			}
		})
	}
}

// A page that fails, or a list Fish says it cut, does not show what left the
// library: nothing is withdrawn by it.
func TestFishWithdrawsNothingByAListItDidNotReadWhole(t *testing.T) {
	a := fishItem{id: "a", audio: "https://platform.r2.fish.audio/task/a.mp3"}
	b := fishItem{id: "b", source: "pvc", audio: "https://platform.r2.fish.audio/task/b.mp3"}
	for name, c := range map[string]struct {
		second func(http.ResponseWriter)
		failed int
	}{
		"a later page fails": {func(w http.ResponseWriter) { http.Error(w, "down", 503) }, 1},
		"the list is cut": {func(w http.ResponseWriter) {
			fmt.Fprint(w, fishList(`"has_more":false,"window_limited":true`, a))
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
			r.pages(t, fishList(`"has_more":true`, a), fishPage(b))
			r.maker.serve("/task/a.mp3", mp3)
			r.maker.serve("/task/b.mp3", wav)
			r.sources = []Source{r.fish()}
			r.once()
			r.maker.handle("/model", func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Query().Get("page_number") == "1" {
					fmt.Fprint(w, fishList(`"has_more":true`, a))
					return
				}
				c.second(w)
			})
			r.sources = []Source{r.fish()}
			if rep := r.once(); rep.Withdrawn != 0 || rep.Failed != c.failed {
				t.Errorf("report %+v", rep)
			}
			if got := r.kept("fish-audio/s2.1-pro"); got != "a,b" {
				t.Errorf("kept %s", got)
			}
		})
	}
}

// A voice Fish renames, or takes into its own, changes its row at the next
// sync, though its file is fresh and is not read again; a row written before
// the groups were kept gets its group the same way.
func TestAFishVoicesGroupAndNameFollowTheList(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
	it := fishItem{id: "v", source: "pvc", title: "Old", audio: "https://platform.r2.fish.audio/task/v.mp3"}
	r.pages(t, fishPage(it))
	r.maker.serve("/task/v.mp3", mp3)
	r.sources = []Source{r.fish()}
	r.once()
	ctx := context.Background()
	before, _ := r.records.Get(ctx, "fish-audio/s2.1-pro", "v")

	it.source, it.title, it.description = "licensed", "New", "Now Fish's own."
	r.pages(t, fishPage(it))
	r.now = r.now.Add(time.Hour)
	r.sources = []Source{r.fish()}
	if rep := r.once(); rep.Unchanged != 1 || rep.Fetched != 0 || rep.Failed != 0 {
		t.Errorf("report %+v", rep)
	}
	after, _ := r.records.Get(ctx, "fish-audio/s2.1-pro", "v")
	if !after.Info().equal(Info{Group: Official, Name: "New", Description: "Now Fish's own."}) {
		t.Errorf("row %+v", after)
	}
	if after.Key != before.Key || !after.FetchedAt.Equal(before.FetchedAt) || r.maker.hit("/task/v.mp3") != 1 {
		t.Errorf("the file was read again: %+v, %d hits", after, r.maker.hit("/task/v.mp3"))
	}
	// Nothing changed: nothing is written.
	saves := r.records.saves
	r.sources = []Source{r.fish()}
	r.once()
	if r.records.saves != saves {
		t.Errorf("%d writes of an unchanged voice", r.records.saves-saves)
	}
}

func TestCleanTextKeepsWhatAMakerWroteAndNoControlCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"  さとる Satoru ":             "さとる Satoru",
		"a\r\nb\x00c\x7f\td\u2028e": "a b c d e",
		"bad\xffbyte":               "bad byte",
		"":                          "",
	} {
		if got := CleanText(in, MaxName); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := CleanText(strings.Repeat("я", 300), MaxName); got != strings.Repeat("я", MaxName) {
		t.Errorf("%d characters", len([]rune(got)))
	}
}

// The owner's allowlist pins an id beyond the pages; the filters apply to it
// as to any voice, and its source says its group.
func TestFishAllowlistPinsAVoiceBeyondThePages(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
	r.pages(t, fishPage(fishItem{id: "own", audio: "https://platform.r2.fish.audio/task/own.mp3"}))
	// Off the pages: asked for by itself, and its answer is one voice.
	r.maker.handle("/model/deep", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, fishItem{id: "something-else", source: "pvc", audio: "https://platform.r2.fish.audio/task/deep.mp3"}.json())
	})
	r.maker.handle("/model/taken", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, fishItem{id: "taken", source: "pvc", takedown: "x", audio: "https://platform.r2.fish.audio/task/x.mp3"}.json())
	})
	r.maker.handle("/model/gone", func(w http.ResponseWriter, req *http.Request) { http.NotFound(w, req) })
	for _, f := range []string{"own", "deep", "x"} {
		r.maker.serve("/task/"+f+".mp3", mp3)
	}
	r.sources = []Source{r.fish("own", "deep", "taken", "gone")}
	r.once()
	if got := r.kept("fish-audio/s2.1-pro"); got != "deep,own" {
		t.Errorf("kept %s, want deep, own", got)
	}
	if s, _ := r.records.Get(context.Background(), "fish-audio/s2.1-pro", "deep"); s.Group != Community {
		t.Errorf("group %q", s.Group)
	}
	if r.maker.hit("/model/own") != 0 || r.maker.hit("/task/x.mp3") != 0 {
		t.Error("a voice on the pages was asked for again, or a taken one's file was read")
	}
}

func TestFishAllowlistFailureWithdrawsNothing(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
	r.maker.handle("/model", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, fishPage(fishItem{id: "own", audio: "https://platform.r2.fish.audio/task/own.mp3"}))
	})
	r.maker.serve("/task/own.mp3", mp3)
	r.sources = []Source{r.fish()}
	r.once()

	// Fish answers the allowed voice with an error, not with a 404.
	r.maker.handle("/model/deep", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) })
	r.sources = []Source{r.fish("deep")}
	rep := r.once()
	if rep.Failed != 1 || rep.Withdrawn != 0 {
		t.Errorf("report %+v", rep)
	}
	if _, err := r.records.Get(context.Background(), "fish-audio/s2.1-pro", "own"); err != nil {
		t.Errorf("a failed list withdrew a sample: %v", err)
	}
}

func TestAFishVoiceThatNoLongerPassesIsNoLongerServed(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro"), speechModel("fish-audio/other")}
	items := []fishItem{
		{id: "keep", audio: "https://platform.r2.fish.audio/task/same.mp3"},
		{id: "pulled", audio: "https://platform.r2.fish.audio/task/same.mp3"}, // the same bytes: one object
		{id: "dropped", audio: "https://platform.r2.fish.audio/task/dropped.mp3"},
	}
	r.maker.handle("/model", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, fishPage(items...)) })
	r.maker.serve("/task/same.mp3", mp3)
	r.maker.serve("/task/dropped.mp3", wav)
	r.sources = []Source{r.fish()}
	r.once()
	ctx := context.Background()
	for _, m := range []string{"fish-audio/s2.1-pro", "fish-audio/other"} {
		if rows, _ := r.records.List(ctx, m); len(rows) != 3 {
			t.Fatalf("%s: %d samples", m, len(rows))
		}
	}
	// A synthesized sample of the same model is not the source's to withdraw.
	_ = r.records.Save(ctx, Sample{Model: "fish-audio/s2.1-pro", Voice: "made", Origin: Synthesized, Key: "p/voice/m.wav", ContentType: "audio/wav", Size: 9, Checksum: strings.Repeat("0", 64), FetchedAt: r.now})
	other, _ := r.records.Get(ctx, "fish-audio/other", "pulled")
	droppedKey := func() string { s, _ := r.records.Get(ctx, "fish-audio/s2.1-pro", "dropped"); return s.Key }()

	// The next sync: "pulled" was taken down, "dropped" went private.
	items = []fishItem{{id: "keep", audio: "https://platform.r2.fish.audio/task/same.mp3"}, {id: "pulled", dmca: true, audio: "x"}, {id: "dropped", visibility: "private", audio: "x"}}
	r.sources = []Source{r.fish()} // a source is made for one sync
	rep := r.once()
	if rep.Withdrawn != 4 {
		t.Errorf("report %+v, want 2 voices withdrawn from 2 models", rep)
	}
	for _, m := range []string{"fish-audio/s2.1-pro", "fish-audio/other"} {
		rows, _ := r.records.List(ctx, m)
		var got []string
		for _, s := range rows {
			got = append(got, s.Voice)
		}
		want := "keep"
		if m == "fish-audio/s2.1-pro" {
			want = "keep,made"
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%s: %v, want %s", m, got, want)
		}
	}
	// The bytes of "pulled" are the bytes of "keep": the object stays, as does
	// the one of a voice no row points at, which nothing here deletes.
	if _, ok := r.bucket.Get(other.Key); !ok {
		t.Error("an object another row points at was deleted")
	}
	if _, ok := r.bucket.Get(droppedKey); !ok {
		t.Error("an object was deleted with its row")
	}
}

func TestAFishListThatFailsOrIsEmptyWithdrawsNothing(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter){
		"error":    func(w http.ResponseWriter) { http.Error(w, "down", 503) },
		"empty":    func(w http.ResponseWriter) { fmt.Fprint(w, `{"total":0,"items":[]}`) },
		"not json": func(w http.ResponseWriter) { fmt.Fprint(w, `<html>`) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
			ok := true
			r.maker.handle("/model", func(w http.ResponseWriter, _ *http.Request) {
				if ok {
					fmt.Fprint(w, fishPage(fishItem{id: "a", audio: "https://platform.r2.fish.audio/task/a.mp3"}))
					return
				}
				answer(w)
			})
			r.maker.serve("/task/a.mp3", mp3)
			r.sources = []Source{r.fish()}
			r.once()
			ok = false
			r.sources = []Source{r.fish()}
			rep := r.once()
			if rep.Withdrawn != 0 || rep.Failed != 1 {
				t.Errorf("report %+v", rep)
			}
			if _, err := r.records.Get(context.Background(), "fish-audio/s2.1-pro", "a"); err != nil {
				t.Errorf("the sample was lost: %v", err)
			}
		})
	}
}

// The voices of other makers are not the Fish source's to withdraw: it answers
// nothing for them.
func TestFishSourceLeavesOtherModelsAlone(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a")}
	_ = r.records.Save(context.Background(), Sample{Model: "m/one", Voice: "a", Origin: Synced, SourceURL: "https://x.test/a.mp3", Key: "p/voice/a.mp3", ContentType: "audio/mpeg", Size: 9, Checksum: strings.Repeat("1", 64), FetchedAt: r.now})
	r.sources = []Source{r.fish()}
	if rep := r.once(); rep.Withdrawn != 0 {
		t.Errorf("report %+v", rep)
	}
	if _, err := r.records.Get(context.Background(), "m/one", "a"); err != nil {
		t.Error(err)
	}
}

// Fish's voices are the same files under every Fish model, and ElevenLabs'
// previews under all its models: a sync reads each file once.
func TestASyncReadsAFileOnceForAllTheModelsThatNameIt(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("fish-audio/a"), speechModel("fish-audio/b"), speechModel("fish-audio/c")}
	r.maker.handle("/model", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, fishPage(
			fishItem{id: "v1", audio: "https://platform.r2.fish.audio/task/1.mp3"},
			fishItem{id: "v2", audio: "https://platform.r2.fish.audio/task/2.mp3"}))
	})
	r.maker.serve("/task/1.mp3", mp3)
	r.maker.serve("/task/2.mp3", wav)
	r.sources = []Source{r.fish()}
	s := r.syncer()
	s.Parallel = 8
	rep, err := s.Once(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Fetched != 6 || rep.Failed != 0 {
		t.Fatalf("report %+v", rep)
	}
	if r.maker.hit("/task/1.mp3") != 1 || r.maker.hit("/task/2.mp3") != 1 {
		t.Errorf("read %d and %d times, want once each", r.maker.hit("/task/1.mp3"), r.maker.hit("/task/2.mp3"))
	}
	if r.maker.hit("/model") != 1 {
		t.Errorf("the library was read %d times", r.maker.hit("/model"))
	}
	if n := len(r.bucket.Keys()); n != 2 {
		t.Errorf("%d objects: %v", n, r.bucket.Keys())
	}
	if s, err := r.records.Get(context.Background(), "fish-audio/c", "v2"); err != nil || s.ContentType != "audio/wav" {
		t.Errorf("%+v %v", s, err)
	}
	// What was read stays for the sync: the next one reads again if it must.
	r.now = r.now.Add(31 * 24 * time.Hour)
	r.sources = []Source{r.fish()}
	r.once()
	if r.maker.hit("/task/1.mp3") != 2 {
		t.Errorf("the next sync read it %d times in all, want 2", r.maker.hit("/task/1.mp3"))
	}
}

func TestSameBytesPutTheObjectBackWhenTheBucketLostIt(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a")}
	r.maker.serve("/a.mp3", mp3)
	r.sources = []Source{fixed{name: "f", urls: map[string]map[string]string{"m/one": {"a": "https://x.test/a.mp3"}}}}
	r.once()
	s, _ := r.records.Get(context.Background(), "m/one", "a")
	bucket := r.bucket.Client(t)
	if err := bucket.Delete(context.Background(), s.Key); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.bucket.Get(s.Key); ok {
		t.Fatal("the object is still there")
	}
	r.now = r.now.Add(31 * 24 * time.Hour)
	rep := r.once()
	if rep.Unchanged != 1 || rep.Failed != 0 {
		t.Fatalf("report %+v", rep)
	}
	obj, ok := r.bucket.Get(s.Key)
	if !ok || !bytes.Equal(obj.Data, mp3) {
		t.Error("the same bytes came back and the object was not put again")
	}
	if got, _ := r.records.Get(context.Background(), "m/one", "a"); !got.FetchedAt.Equal(r.now) {
		t.Errorf("fetched_at %v", got.FetchedAt)
	}
}

func TestTheFishAllowlistIsEmptyForNowAndStrict(t *testing.T) {
	ids, err := FishAllowlist()
	if err != nil || len(ids) != 0 {
		t.Errorf("the owner has not curated it yet: %v, %v", ids, err)
	}
	id := strings.Repeat("ab", 16)
	got, err := parseFishAllowlist("# a comment\n\n" + id + " # Satoru\n" + id + "\n")
	if err != nil || len(got) != 1 || got[0] != id {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"short", strings.Repeat("AB", 16), "../model", id + "/x", strings.Repeat("g", 32)} {
		if _, err := parseFishAllowlist(bad); err == nil {
			t.Errorf("%q was taken for a voice id", bad)
		}
	}
}
