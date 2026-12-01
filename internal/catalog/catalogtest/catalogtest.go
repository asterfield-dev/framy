// SPDX-License-Identifier: Apache-2.0

// Package catalogtest builds the catalog for tests of the packages that read
// it: OpenRouter's answers of 27 October 2026 (internal/catalog/testdata)
// and the embedded catalog files, as the sync builds it. Runs lists the
// runs of an offer that a test pushes through a step of a job, one per value
// of every field and per role.
package catalogtest

import (
	"context"
	"net/http"
	"net/http/httptest"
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

// Built is the catalog built from the fixtures, made once. Seedance 2.5
// lists -1 among its lengths, as OpenRouter has since November: the model
// picks the length.
func Built(t testing.TB) (catalog.Snapshot, catalog.Files) {
	t.Helper()
	once.Do(func() { snap, files, err = build() })
	if err != nil {
		t.Fatal(err)
	}
	return snap, files
}

func build() (catalog.Snapshot, catalog.Files, error) {
	_, here, _, _ := runtime.Caller(0)
	fixtures := filepath.Join(filepath.Dir(here), "..", "testdata", "openrouter")
	listing := map[string]string{"/api/v1/models": "models.json", "/api/v1/images/models": "images.json", "/api/v1/videos/models": "videos.json"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := listing[r.URL.Path]; ok {
			http.ServeFile(w, r, filepath.Join(fixtures, name))
			return
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/images/models/"), "/endpoints")
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(fixtures, "endpoints", strings.ReplaceAll(id, "/", "_")+".json"))
	}))
	defer srv.Close()
	up, err := (&catalog.OpenRouterSource{Base: srv.URL + "/api/v1", HTTP: srv.Client(), Parallel: 4}).Fetch(context.Background())
	if err != nil {
		return catalog.Snapshot{}, catalog.Files{}, err
	}
	for i, of := range up.Offers {
		if of.ID == "openrouter:bytedance/seedance-2.5" {
			params := make(map[string]catalog.Param, len(of.Params))
			for k, p := range of.Params {
				params[k] = p
			}
			d := params["duration"]
			d.Values = append([]any{-1.0}, d.Values...)
			params["duration"] = d
			of.Params = params
			up.Offers[i] = of
		}
	}
	f, err := catalog.LoadFiles(catalogfiles.FS)
	if err != nil {
		return catalog.Snapshot{}, catalog.Files{}, err
	}
	return catalog.Build(up, f, time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)), f, nil
}

// Shown are the shown models with their shown offers, as the database
// gives them.
func Shown(models []catalog.Model) []catalog.Model {
	var out []catalog.Model
	for _, m := range models {
		if !m.Shown() {
			continue
		}
		m.Offers = slices.DeleteFunc(slices.Clone(m.Offers), func(of catalog.Offer) bool { return of.Hidden != "" })
		out = append(out, m)
	}
	return out
}

// Case is one run of an offer.
type Case struct {
	Name string
	Run  catalog.Run
}

// Sample files of each medium, within every model's limits that the
// fixtures have.
var (
	Picture = catalog.RunFile{Media: "image", Width: 1024, Height: 1024, Bytes: 300_000}
	Clip    = catalog.RunFile{Media: "video", Width: 1280, Height: 720, Seconds: 5, Bytes: 4_000_000, FPS: 30}
	Sound   = catalog.RunFile{Media: "audio", Seconds: 5, Bytes: 100_000}
)

// Runs are the runs of an offer a card describes: one at the defaults, one
// per value of every field (an enum's every value, a range's ends, a
// boolean both ways, a text), with what the value goes only with or needs,
// and one per role and medium the offer takes. Each has the files the model
// cannot run without.
func Runs(v catalog.Vocabulary, m catalog.Model, of catalog.Offer) []Case {
	om := v.Map(m, of)
	base := needed(m, of)
	with := func(name string, fields map[string]any, extra ...catalog.RunFile) Case {
		return Case{Name: name, Run: catalog.Run{Fields: fields, Files: append(slices.Clone(base), extra...)}}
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
			if in.Images != nil && in.Images.Refs > 0 && !slices.ContainsFunc(base, func(f catalog.RunFile) bool { return f.Role == catalog.RoleStart }) {
				out = append(out, with("ref image", nil, role(Picture, r)))
			}
			if in.Videos != nil && in.Videos.Role == catalog.RoleReference && !hasFrame(base) {
				out = append(out, with("ref video", nil, role(Clip, r)))
			}
			if in.Audio != nil && !hasFrame(base) {
				out = append(out, with("ref audio", nil, role(Sound, r)))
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
				out = append(out, with("source", nil, role(Clip, r)))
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
	base := needed(m, of)
	var out []Case
	for i, f := range om.Fields {
		for _, g := range om.Fields[i+1:] {
			for _, x := range valuesOf(f) {
				for _, y := range valuesOf(g) {
					fields := map[string]any{f.Name: x, g.Name: y}
					out = append(out, Case{
						Name: f.Name + "=" + text(x) + " " + g.Name + "=" + text(y),
						Run:  catalog.Run{Fields: fields, Files: slices.Clone(base)},
					})
				}
			}
		}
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
		return []any{"blurry, low quality"}
	}
	return nil
}

// needed are the files a model cannot run without: a start frame, a
// source, a reference picture.
func needed(m catalog.Model, of catalog.Offer) []catalog.RunFile {
	in := catalog.InputsOf(m, of)
	var out []catalog.RunFile
	switch img := in.Images; {
	case img == nil || img.Min == 0:
	case m.Kind == catalog.Video && img.Frames > 0:
		f := Picture
		f.Role = catalog.RoleStart
		out = append(out, f)
	default:
		for range img.Min {
			f := Picture
			f.Role = catalog.RoleRef
			out = append(out, f)
		}
	}
	if v := in.Videos; v != nil && v.Min > 0 {
		f := Clip
		f.Role = catalog.RoleRef
		if v.Role == catalog.RoleSource {
			f.Role = catalog.RoleSource
		}
		if v.Secs != nil {
			f.Seconds = within(f.Seconds, v.Secs.Min, v.Secs.Max)
		}
		out = append(out, f)
	}
	return out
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
	return j
}
