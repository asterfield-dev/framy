// SPDX-License-Identifier: Apache-2.0

// Package catalogtest builds the catalog for tests of the packages that read
// it: OpenRouter's answers of 1 December 2026 (internal/catalog/testdata),
// with its voice models of 2 December, the /models/{id}/endpoints of every
// video and voice model among them, and the
// embedded catalog files, as the sync builds it. Runs lists the runs of an offer that a test
// pushes through a step of a job, one per value of every field and per role.
package catalogtest

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	catalogfiles "github.com/asterfield-dev/framy/catalog"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

var (
	once  sync.Once
	snap  catalog.Snapshot
	files catalog.Files
	err   error
)

// When is the day the fixtures were read, the time a build is made at.
var When = time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)

// Built is the catalog built from the fixtures with no catalog before, made
// once. Seedance 2.5 lists -1 among its lengths, for the model to pick the
// length, and the overlay leaves it out.
func Built(t testing.TB) (catalog.Snapshot, catalog.Files) {
	t.Helper()
	once.Do(func() {
		files, err = catalog.LoadFiles(catalogfiles.FS)
		if err != nil {
			return
		}
		srv := server(nil)
		defer srv.Close()
		snap, err = build(srv, files, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap, files
}

// Build builds the catalog from the fixtures after prior, the catalog
// before (nil for none), as the sync does, with the paths in fail answering
// 503: "/api/v1/models/google/veo-3.1/endpoints" fails Veo's upstream.
func Build(t testing.TB, prior []catalog.Model, fail ...string) catalog.Snapshot {
	t.Helper()
	f, err := catalog.LoadFiles(catalogfiles.FS)
	if err != nil {
		t.Fatal(err)
	}
	srv := server(fail)
	defer srv.Close()
	out, err := build(srv, f, prior)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// server serves the fixtures, the paths in fail with 503.
func server(fail []string) *httptest.Server {
	_, here, _, _ := runtime.Caller(0)
	fixtures := filepath.Join(filepath.Dir(here), "..", "testdata", "openrouter")
	listing := map[string]string{"/api/v1/models": "models.json", "/api/v1/images/models": "images.json", "/api/v1/videos/models": "videos.json", "/api/v1/audio/speech/models": "speech.json"}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(fail, r.URL.Path) {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if name, ok := listing[r.URL.Path]; ok {
			http.ServeFile(w, r, filepath.Join(fixtures, name))
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/models/"); ok {
			// /models/{id}/endpoints: the video and voice models' and the
			// free variants'. An image model has none, so no discount is
			// read.
			id, ok := strings.CutSuffix(rest, "/endpoints")
			name := filepath.Join(fixtures, "model-endpoints", strings.NewReplacer("/", "_", ":", "_").Replace(id)+".json")
			if _, err := os.Stat(name); !ok || err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, name)
			return
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/images/models/"), "/endpoints")
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(fixtures, "endpoints", strings.ReplaceAll(id, "/", "_")+".json"))
	}))
}

func build(srv *httptest.Server, f catalog.Files, prior []catalog.Model) (catalog.Snapshot, error) {
	src := &catalog.OpenRouterSource{Base: srv.URL + "/api/v1", HTTP: srv.Client(), Parallel: 4, Now: func() time.Time { return When }}
	up, err := src.Fetch(context.Background())
	if err != nil {
		return catalog.Snapshot{}, err
	}
	return catalog.BuildAfter(prior, up, f, When), nil
}

// Shown are the shown models with their shown offers, as the database
// gives them.
func Shown(models []catalog.Model) []catalog.Model { return catalog.ShownModels(models) }

// Case is one run of an offer.
type Case struct {
	Name string
	Run  catalog.Run
}

// Sample files of each medium, within every model's limits that the
// fixtures have: the ones a card's prices are taken with.
var (
	Picture = catalog.SamplePicture
	Clip    = catalog.SampleClip
	Sound   = catalog.SampleSound
)

// Runs are the runs of an offer a card describes: one at the defaults, one
// per value of every field (an enum's every value, a range's ends, a
// boolean both ways, a text), with what the value goes only with or needs,
// and one per role and medium the offer takes. Each has the files the model
// cannot run without.
func Runs(v catalog.Vocabulary, m catalog.Model, of catalog.Offer) []Case {
	om := v.Map(m, of)
	base := catalog.Needed(m, of)
	with := func(name string, fields map[string]any, extra ...catalog.RunFile) Case {
		files := append(slices.Clone(base), extra...)
		return Case{Name: name, Run: catalog.Run{Fields: required(om, fields, files), Files: files}}
	}
	out := []Case{with("defaults", nil)}
	for _, f := range om.Fields {
		for _, x := range valuesOf(f) {
			fields := map[string]any{f.Name: x}
			for other, allowed := range f.Only {
				fields[other] = allowed[0]
			}
			for other, allowed := range f.Needs[text(x)] {
				fields[other] = allowed[0]
			}
			out = append(out, with(f.Name+"="+text(x), fields))
		}
	}
	in := catalog.InputsOf(m, of)
	role := func(f catalog.RunFile, r string) catalog.RunFile {
		f.Role = r
		if c := clipOf(in, f); c != nil && c.Secs != nil {
			f.Seconds = within(f.Seconds, c.Secs.Min, c.Secs.Max)
		}
		return f
	}
	for _, r := range om.Roles {
		switch r {
		case catalog.RoleRef:
			if in.Images != nil && in.Images.Refs > 0 && !slices.ContainsFunc(base, func(f catalog.RunFile) bool { return f.Role == catalog.RoleStart || f.Media == "image" }) {
				if in.Images.NeedsAudio && in.Audio != nil {
					// HeyGen's scene goes with a sound of the voice.
					out = append(out, with("ref image", nil, role(Sound, r), role(Picture, r)))
				} else {
					out = append(out, with("ref image", nil, role(Picture, r)))
				}
			}
			if in.Videos != nil && in.Videos.Role == catalog.RoleReference && !hasFrame(base) {
				out = append(out, with("ref video", nil, role(Clip, r)))
			}
			if in.Audio != nil && in.Audio.Role == catalog.RoleReference && !hasFrame(base) {
				if in.Audio.NeedsVisual && in.Images != nil && in.Images.Refs > 0 {
					// PixVerse V7's sound goes with something to see.
					out = append(out, with("ref audio", nil, role(Picture, r), role(Sound, r)))
				} else {
					out = append(out, with("ref audio", nil, role(Sound, r)))
				}
			}
		case catalog.RoleStart:
			if !hasFrame(base) {
				out = append(out, with("start", nil, role(Picture, r)))
			}
		case catalog.RoleEnd:
			if hasFrame(base) {
				out = append(out, with("end", nil, role(Picture, r)))
			} else {
				out = append(out, with("start and end", nil, role(Picture, catalog.RoleStart), role(Picture, r)))
			}
		case catalog.RoleSource:
			if !slices.ContainsFunc(base, func(f catalog.RunFile) bool { return f.Role == catalog.RoleSource }) {
				if in.Videos != nil && in.Videos.Role == catalog.RoleSource {
					out = append(out, with("source", nil, role(Clip, r)))
				} else if in.Audio != nil && in.Audio.Role == catalog.RoleSource {
					out = append(out, with("source", nil, role(Sound, r)))
				}
			}
		}
	}
	return out
}

// Pairs are the runs of an offer at every pair of values of two of its
// fields, the rest at the defaults: what one value needs of another shows
// up here. A pair the card rules out is a run Resolve refuses.
func Pairs(v catalog.Vocabulary, m catalog.Model, of catalog.Offer) []Case {
	om := v.Map(m, of)
	base := catalog.Needed(m, of)
	var out []Case
	for i, f := range om.Fields {
		for _, g := range om.Fields[i+1:] {
			for _, x := range valuesOf(f) {
				for _, y := range valuesOf(g) {
					fields := map[string]any{f.Name: x, g.Name: y}
					out = append(out, Case{
						Name: f.Name + "=" + text(x) + " " + g.Name + "=" + text(y),
						Run:  catalog.Run{Fields: required(om, fields, base), Files: slices.Clone(base)},
					})
				}
			}
		}
	}
	return out
}

// required is fields with the first value of each field a run of the offer
// must set (a voice's voice) and this one leaves. A run with a ref needs
// none: a voice's recording or picture stands for its voice.
func required(om catalog.OfferFields, fields map[string]any, files []catalog.RunFile) map[string]any {
	out := maps.Clone(fields)
	if slices.ContainsFunc(files, func(f catalog.RunFile) bool { return f.Role == catalog.RoleRef }) {
		return out
	}
	for _, f := range om.Fields {
		if !f.Required || out[f.Name] != nil {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[f.Name] = valuesOf(f)[0]
	}
	return out
}

// valuesOf are the values a test runs a field at: an enum's every value, a
// range's ends, a boolean both ways, a text.
func valuesOf(f catalog.OfferField) []any {
	switch f.Type {
	case catalog.Enum, catalog.Boolean:
		return f.Values
	case catalog.Range, catalog.Integer:
		return []any{*f.Min, *f.Max}
	case catalog.Text:
		if f.Name == catalog.LanguageParam {
			return []any{"en"}
		}
		return []any{"blurry, low quality"}
	}
	return nil
}

func hasFrame(files []catalog.RunFile) bool {
	return slices.ContainsFunc(files, func(f catalog.RunFile) bool { return f.Role == catalog.RoleStart })
}

func clipOf(in catalog.Inputs, f catalog.RunFile) *catalog.ClipInputs {
	switch f.Media {
	case "video":
		return in.Videos
	case "audio":
		return in.Audio
	}
	return nil
}

func text(x any) string {
	switch v := x.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// Job is job i of a resolved run, as the queue hands it to an adapter: its
// settings, and its files in the order the run takes them, each a link.
func Job(r catalog.Resolved, run catalog.Run, i int) jobs.Job {
	prompt := "a red fox in fresh snow at dawn"
	if r.Model.Kind == catalog.Video {
		prompt = "a red fox trots through fresh snow at dawn, the camera follows"
	}
	if run.Fields[catalog.SecondVoiceParam] != nil {
		// A second voice reads a dialogue.
		prompt = "Ann: a red fox in fresh snow\nBen: at dawn"
	}
	j := jobs.Job{
		ID: 1, UserID: 7, OfferID: r.Offer.ID, ModelID: r.Model.ID, Provider: r.Offer.Provider, Kind: r.Model.Kind,
		Prompt: prompt, Settings: r.JobSettings(i), Offer: r.Offer,
	}
	types := map[string]string{"image": "image/jpeg", "video": "video/mp4", "audio": "audio/mpeg"}
	for n, k := range r.Order {
		f := run.Files[k]
		j.Inputs = append(j.Inputs, jobs.Input{
			ContentType: types[f.Media], URL: "https://files.example/" + f.Media + strconv.Itoa(n), Bytes: f.Bytes,
		})
	}
	if jobs.Clones(j.Inputs) {
		// A voice cloned from a sound goes with the person's word for it.
		j.Consent = &jobs.Consent{By: j.UserID, At: When, Version: "test"}
	}
	return j
}

// within brings x into a span of seconds, where 0 is no bound.
func within(x, lo, hi float64) float64 {
	if lo > 0 && x < lo {
		x = lo
	}
	if hi > 0 && x > hi {
		x = hi
	}
	return x
}
