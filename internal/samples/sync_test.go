// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/safehttp"
)

// fixed is a source with a fixed answer.
type fixed struct {
	name string
	urls map[string]map[string]string
	err  error
}

func (f fixed) Name() string { return f.name }
func (f fixed) URLs(_ context.Context, model string, _ []string) (map[string]string, error) {
	return f.urls[model], f.err
}

type rig struct {
	t       *testing.T
	maker   *maker
	bucket  *r2test.Server
	records *memRecords
	now     time.Time
	models  []catalog.Model
	sources []Source
}

func (r *rig) syncer() *Syncer {
	return &Syncer{
		Models:  func(context.Context) ([]catalog.Model, error) { return r.models, nil },
		Sources: func() []Source { return r.sources },
		Records: r.records, Bucket: r.bucket.Client(r.t), Prefix: "p/",
		HTTP: r.maker.client(), Log: slog.New(slog.DiscardHandler),
		Refresh: 30 * 24 * time.Hour, Now: func() time.Time { return r.now },
	}
}

func newRig(t *testing.T) *rig {
	return &rig{t: t, maker: newMaker(t), bucket: r2test.New(t), records: newRecords(), now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
}

func (r *rig) once() Report {
	r.t.Helper()
	rep, err := r.syncer().Once(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return rep
}

func TestSyncKeepsOnlyTheVoicesTheCatalogOffers(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{
		speechModel("elevenlabs/eleven-v4", "george", "sarah"),
		{ID: "bytedance-seed/seed-tts-3-0", Kind: catalog.Image}, // not a voice model
	}
	r.maker.serve("/el/george.mp3", mp3)
	r.maker.serve("/el/sarah.mp3", wav)
	r.maker.serve("/el/roger.mp3", mp3)
	r.maker.handle("/v1/voices", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"voices":[
			{"name":"George - Warm, Captivating","preview_url":"https://x.test/el/george.mp3"},
			{"name":"Sarah - Mature","preview_url":"https://x.test/el/sarah.mp3"},
			{"name":"Roger - Laid-Back","preview_url":"https://x.test/el/roger.mp3"},
			{"name":"No Preview","preview_url":""}]}`)
	})
	r.sources = []Source{&elevenLabs{http: r.maker.client(), base: "https://api.elevenlabs.io"}}

	rep := r.once()
	if rep.Models != 1 || rep.Voices != 2 || rep.Fetched != 2 || rep.Failed != 0 {
		t.Fatalf("report %+v", rep)
	}
	g, err := r.records.Get(context.Background(), "elevenlabs/eleven-v4", "george")
	if err != nil {
		t.Fatal(err)
	}
	if g.Origin != Synced || g.ContentType != "audio/mpeg" || g.SourceURL != "https://x.test/el/george.mp3" || g.Size != int64(len(mp3)) {
		t.Errorf("george: %+v", g)
	}
	if want := KeyOf("p/", g.Checksum, "audio/mpeg"); g.Key != want || !strings.HasPrefix(g.Key, "p/voice/") || !strings.HasSuffix(g.Key, ".mp3") {
		t.Errorf("key %q, want %q", g.Key, want)
	}
	obj, ok := r.bucket.Get(g.Key)
	if !ok || !bytes.Equal(obj.Data, mp3) || obj.ContentType != "audio/mpeg" {
		t.Errorf("the object under %s: %v %q", g.Key, ok, obj.ContentType)
	}
	if s, _ := r.records.Get(context.Background(), "elevenlabs/eleven-v4", "sarah"); s.ContentType != "audio/wav" {
		t.Errorf("sarah is %q, want what her bytes say, audio/wav", s.ContentType)
	}
	if _, err := r.records.Get(context.Background(), "elevenlabs/eleven-v4", "roger"); err == nil {
		t.Error("roger is not offered by the catalog and was kept")
	}
	if r.maker.hit("/el/roger.mp3") != 0 {
		t.Error("the file of a voice the catalog does not offer was read")
	}
}

func TestSyncIsIdempotent(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a", "b")}
	r.maker.serve("/a.mp3", mp3)
	r.maker.serve("/b.mp3", mp3) // the same bytes: one object
	r.sources = []Source{fixed{name: "f", urls: map[string]map[string]string{"m/one": {"a": "https://x.test/a.mp3", "b": "https://x.test/b.mp3"}}}}

	if rep := r.once(); rep.Fetched != 2 {
		t.Fatalf("first: %+v", rep)
	}
	if n := len(r.bucket.Keys()); n != 1 {
		t.Errorf("two voices of the same bytes are %d objects: %v", n, r.bucket.Keys())
	}
	puts, saves := r.bucket.Calls(http.MethodPut), r.records.saves

	rep := r.once()
	if rep.Unchanged != 2 || rep.Fetched != 0 {
		t.Errorf("second: %+v", rep)
	}
	if r.maker.hit("/a.mp3") != 1 || r.maker.hit("/b.mp3") != 1 {
		t.Errorf("a fresh sample was read again: %d, %d", r.maker.hit("/a.mp3"), r.maker.hit("/b.mp3"))
	}
	if r.bucket.Calls(http.MethodPut) != puts || r.records.saves != saves {
		t.Error("a second sync wrote")
	}

	// Past Refresh the file is read again; the same bytes change nothing but the day.
	r.now = r.now.Add(31 * 24 * time.Hour)
	rep = r.once()
	if rep.Unchanged != 2 || rep.Fetched != 0 || r.maker.hit("/a.mp3") != 2 {
		t.Errorf("after the refresh time: %+v, a read %d times", rep, r.maker.hit("/a.mp3"))
	}
	if s, _ := r.records.Get(context.Background(), "m/one", "a"); !s.FetchedAt.Equal(r.now) {
		t.Errorf("fetched_at %v, want %v", s.FetchedAt, r.now)
	}
	if r.bucket.Calls(http.MethodPut) != puts {
		t.Error("the same bytes were put again")
	}

	// A file that changed is a new object and the row follows it.
	r.now = r.now.Add(31 * 24 * time.Hour)
	r.maker.serve("/a.mp3", append(bytes.Clone(mp3), 1, 2, 3))
	rep = r.once()
	if rep.Fetched != 1 || rep.Unchanged != 1 {
		t.Errorf("after a file changed: %+v", rep)
	}
	s, _ := r.records.Get(context.Background(), "m/one", "a")
	if s.Size != int64(len(mp3)+3) {
		t.Errorf("the row still has the old file: %+v", s)
	}
	if _, ok := r.bucket.Get(s.Key); !ok {
		t.Error("the new file is not in the bucket")
	}
}

func TestSyncTakesNoFileForASample(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "gone", "html", "huge", "ok", "moved")}
	r.maker.serve("/html.mp3", []byte("<html>Not found, but 200</html>"))
	r.maker.serve("/huge.mp3", append(bytes.Clone(mp3), make([]byte, MaxBytes)...))
	r.maker.serve("/ok.mp3", mp3)
	r.maker.handle("/moved.mp3", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "gone", http.StatusGone) })
	r.sources = []Source{fixed{name: "f", urls: map[string]map[string]string{"m/one": {
		"gone": "https://x.test/gone.mp3", "html": "https://x.test/html.mp3", "huge": "https://x.test/huge.mp3",
		"ok": "https://x.test/ok.mp3", "moved": "https://x.test/moved.mp3",
	}}}}
	rep := r.once()
	// A 404 or a page that is no sound is "no sample", not a failure; a file
	// past the limit could not be taken, and is.
	if rep.Fetched != 1 || rep.Missing != 3 || rep.Failed != 1 {
		t.Errorf("report %+v", rep)
	}
	if rows, _ := r.records.List(context.Background(), "m/one"); len(rows) != 1 || rows[0].Voice != "ok" {
		t.Errorf("rows %+v", rows)
	}
}

func TestSyncKeepsACopyWhenTheMakersFileIsGone(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a")}
	r.maker.serve("/a.mp3", mp3)
	r.sources = []Source{fixed{name: "f", urls: map[string]map[string]string{"m/one": {"a": "https://x.test/a.mp3"}}}}
	r.once()
	r.now = r.now.Add(31 * 24 * time.Hour)
	r.maker.handle("/a.mp3", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	if rep := r.once(); rep.Missing != 1 || rep.Failed != 0 {
		t.Errorf("report %+v", rep)
	}
	s, err := r.records.Get(context.Background(), "m/one", "a")
	if err != nil {
		t.Fatalf("the copy was lost: %v", err)
	}
	if _, ok := r.bucket.Get(s.Key); !ok {
		t.Error("the object was lost")
	}
}

func TestOneSourceFailingDoesNotStopTheRest(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a", "b")}
	r.maker.serve("/b.mp3", mp3)
	r.sources = []Source{
		fixed{name: "down", err: fmt.Errorf("503")},
		fixed{name: "up", urls: map[string]map[string]string{"m/one": {"b": "https://x.test/b.mp3"}}},
	}
	rep := r.once()
	if rep.Fetched != 1 || rep.Failed != 1 {
		t.Errorf("report %+v", rep)
	}
}

func TestSyncNeverKeepsTheFiveCelebrityVoices(t *testing.T) {
	r := newRig(t)
	celebrities := []string{
		"multi_female_zendaya_p1_v3_uranus_bigtts", "multi_male_brad_pitt_p1_v3_uranus_bigtts",
		"multi_male_tom_hiddleston_p1_v3_uranus_bigtts", "multi_female_lana_del_rey_parky_s_p1_v3_uranus_bigtts",
		"multi_female_lana_del_rey_kelley_d_p1_v3_uranus_bigtts",
	}
	// Even a catalog that offered them, and a maker that named a file.
	r.models = []catalog.Model{speechModel("bytedance-seed/seed-tts-3-0", append(celebrities, "multi_male_ryan_v3_uranus_bigtts")...)}
	urls := map[string]string{"multi_male_ryan_v3_uranus_bigtts": "https://x.test/ryan.wav"}
	r.maker.serve("/ryan.wav", wav)
	for _, c := range celebrities {
		urls[c] = "https://x.test/" + c + ".wav"
		r.maker.serve("/"+c+".wav", wav)
	}
	r.sources = []Source{fixed{name: "seed", urls: map[string]map[string]string{"bytedance-seed/seed-tts-3-0": urls}}}
	rep := r.once()
	if rep.Fetched != 1 || rep.Voices != 1 {
		t.Errorf("report %+v", rep)
	}
	for _, c := range celebrities {
		if r.maker.hit("/"+c+".wav") != 0 {
			t.Errorf("the file of %s was read", c)
		}
	}
}

func TestAPublicFileReplacesASynthesizedSample(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("m/one", "a")}
	r.maker.serve("/a.mp3", mp3)
	r.sources = []Source{fixed{name: "f", urls: map[string]map[string]string{"m/one": {"a": "https://x.test/a.mp3"}}}}
	_ = r.records.Save(context.Background(), Sample{Model: "m/one", Voice: "a", Origin: Synthesized, Key: "p/voice/old.wav", ContentType: "audio/wav", Size: 9, Checksum: strings.Repeat("0", 64), FetchedAt: r.now})
	if rep := r.once(); rep.Fetched != 1 {
		t.Fatalf("report %+v", rep)
	}
	if s, _ := r.records.Get(context.Background(), "m/one", "a"); s.Origin != Synced || s.ContentType != "audio/mpeg" {
		t.Errorf("sample %+v", s)
	}
}

func TestFishLibraryIsOfferedWholeAndOnlyTrainedVoices(t *testing.T) {
	r := newRig(t)
	// Fish's voice is free text: the catalog lists none of its library.
	r.models = []catalog.Model{speechModel("fish-audio/s2.1-pro")}
	r.maker.handle("/model", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		if q.Get("licensed") != "true" || q.Get("sort_by") != "score" || q.Get("page_size") != "100" {
			t.Errorf("query %v", q)
		}
		fmt.Fprint(w, `{"items":[
			{"_id":"aaa","state":"trained","samples":[{"audio":"https://platform.r2.fish.audio/task/1.mp3"}]},
			{"_id":"bbb","state":"created","samples":[{"audio":"https://platform.r2.fish.audio/task/2.mp3"}]},
			{"_id":"ccc","state":"trained","samples":[]}]}`)
	})
	r.maker.serve("/task/1.mp3", mp3)
	r.sources = []Source{&fishLibrary{http: r.maker.client(), base: "https://api.fish.audio", limit: FishVoices}}
	rep := r.once()
	if rep.Fetched != 1 {
		t.Fatalf("report %+v", rep)
	}
	if _, err := r.records.Get(context.Background(), "fish-audio/s2.1-pro", "aaa"); err != nil {
		t.Error(err)
	}
}

func TestSpaceXSIFilesAreNamedByVoice(t *testing.T) {
	r := newRig(t)
	r.models = []catalog.Model{speechModel("x-ai/grok-voice-tts-1.0", "eve", "Ara", "../evil")}
	r.maker.serve("/assets/audio/voice_eve.mp3", mp3)
	r.maker.serve("/assets/audio/voice_ara.mp3", mp3)
	r.sources = []Source{&grokDocs{base: "https://docs.grok.com"}}
	rep := r.once()
	if rep.Fetched != 2 || rep.Voices != 2 {
		t.Errorf("report %+v: an id with a slash must not name a file", rep)
	}
	if s, err := r.records.Get(context.Background(), "x-ai/grok-voice-tts-1.0", "Ara"); err != nil || !strings.HasSuffix(s.SourceURL, "/voice_ara.mp3") {
		t.Errorf("Ara: %+v %v", s, err)
	}
}

// What a maker's list names is not trusted: a URL to the host's own network
// is refused by the dialer, and nothing is kept.
func TestSyncRefusesPrivateAddresses(t *testing.T) {
	r := newRig(t)
	inside := newMaker(t)
	inside.serve("/secret.mp3", mp3)
	r.models = []catalog.Model{speechModel("m/one", "lo", "meta", "dns", "http")}
	r.sources = []Source{fixed{name: "evil", urls: map[string]map[string]string{"m/one": {
		"lo":   inside.URL + "/secret.mp3", // https://127.0.0.1:<port>
		"meta": "https://169.254.169.254/latest/meta-data/",
		"dns":  "https://localhost/secret.mp3",
		"http": "http://example.com/a.mp3",
	}}}}
	s := r.syncer()
	s.HTTP = safehttp.Client(5 * time.Second)
	rep, err := s.Once(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 4 || rep.Fetched != 0 {
		t.Errorf("report %+v", rep)
	}
	if rows, _ := r.records.List(context.Background(), "m/one"); len(rows) != 0 {
		t.Errorf("kept %+v", rows)
	}
	if inside.hit("/secret.mp3") != 0 {
		t.Error("the server on a private address was reached")
	}
}

func TestPutDoesNotWriteAnObjectTwice(t *testing.T) {
	bucket := r2test.New(t)
	c := bucket.Client(t)
	smp := Sample{Key: "voice/x.mp3", ContentType: "audio/mpeg", Checksum: fmt.Sprintf("%x", sum(mp3))}
	for range 2 {
		if err := Put(context.Background(), c, smp, mp3); err != nil {
			t.Fatal(err)
		}
	}
	if bucket.Calls(http.MethodPut) != 1 {
		t.Errorf("%d puts", bucket.Calls(http.MethodPut))
	}
}

func TestSoundTypeTrustsTheBytes(t *testing.T) {
	for _, c := range []struct {
		name string
		head []byte
		want string
	}{
		{"mp3 with a tag", mp3, "audio/mpeg"},
		{"mp3 frame", []byte{0xff, 0xfb, 0x90, 0xc4, 0, 0, 0, 0, 0, 0, 0, 0}, "audio/mpeg"},
		{"wav", wav, "audio/wav"},
		{"m4a", m4a, "audio/mp4"},
		{"ogg", []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00"), "audio/ogg"},
		{"flac", []byte("fLaC\x00\x00\x00\x22\x10\x00\x10\x00"), "audio/flac"},
		{"html", []byte("<!doctype html><html>"), ""},
		{"empty", nil, ""},
	} {
		if got := SoundType(c.head); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
