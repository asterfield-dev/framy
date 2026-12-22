// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func loadOverlay(t *testing.T, overlay string) Files {
	t.Helper()
	f, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(overlay)}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// namesFish reports whether a line of untaken is about a model of Fish's.
func namesFish(untaken []string) bool {
	return slices.ContainsFunc(untaken, func(l string) bool { return strings.Contains(l, " fish-audio/") })
}

func hasModel(snap Snapshot, id string) bool {
	return slices.ContainsFunc(snap.Models, func(m Model) bool { return m.ID == id })
}

// beforePaidS3Pro serves the speech list as it was until OpenRouter served a
// paid S3 Pro (16 December 2026): Fish's S3 Pro was then on /models only as
// its free id, and these tests read the free-only path on it.
func beforePaidS3Pro(t *testing.T) map[string]http.HandlerFunc {
	t.Helper()
	return map[string]http.HandlerFunc{"/api/v1/audio/speech/models": edited(t, "speech.json", func(entries []map[string]any) []map[string]any {
		return slices.DeleteFunc(entries, func(e map[string]any) bool { return e["id"] == "fish-audio/s3-pro" })
	})}
}

func freeOnlyUpstream(t *testing.T) Upstream {
	t.Helper()
	up, err := source(fixtureServer(t, beforePaidS3Pro(t))).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return up
}

// s3ProFiles is the overlay of those days, which gave S3 Pro S2.1 Pro's
// settings.
func s3ProFiles(t *testing.T) Files {
	t.Helper()
	f := embeddedFiles(t)
	f.Overlay.Models = maps.Clone(f.Overlay.Models)
	ov := f.Overlay.Models["fish-audio/s3-pro"]
	ov.ParamsFrom = "fish-audio/s2.1-pro"
	f.Overlay.Models["fish-audio/s3-pro"] = ov
	return f
}

// Fish's S3 Pro is on /models only as its free id, which no listing names
// (4 December 2026): the fetch reads it as a free-only offer of the id
// without ":free", whose one route is the free id on Fish, at no price and
// with no settings of its own.
func TestFetchReadsAFreeOnlyModel(t *testing.T) {
	up := freeOnlyUpstream(t)
	if slices.ContainsFunc(up.Offers, func(of Offer) bool { return strings.HasPrefix(of.ProviderModelID, "fish-audio/s3-pro") }) {
		t.Fatal("S3 Pro is an ordinary offer")
	}
	s3 := offerByID(t, up.FreeOnly, "openrouter:fish-audio/s3-pro")
	if s3.ProviderModelID != "fish-audio/s3-pro" || s3.Kind != Speech || s3.Name != "Fish Audio: S3 Pro" || len(s3.Params) != 0 || s3.Created.IsZero() {
		t.Fatalf("S3 Pro = %+v", s3)
	}
	r := routeOf(t, s3, "fish-audio")
	if len(s3.Routes) != 1 || len(r.Prices) != 0 || r.Free == nil || r.Free.Model != "fish-audio/s3-pro:free" || r.Free.Until != "" {
		t.Fatalf("S3 Pro's routes = %+v, free %+v", s3.Routes, r.Free)
	}
	// Fish's old free id is one too; the overlay hides it.
	offerByID(t, up.FreeOnly, "openrouter:fish-audio/s2.1-pro-free")
	// A free variant of a listed model is no free-only one.
	if slices.ContainsFunc(up.FreeOnly, func(of Offer) bool {
		return strings.HasPrefix(of.ID, "openrouter:heygen/") || strings.HasPrefix(of.ID, "openrouter:recraft/")
	}) {
		t.Errorf("free-only = %v", up.FreeOnly)
	}
	if up.Listed["fish-audio/s3-pro:free"] != Speech || up.Listed["microsoft/mai-image-2.7"] != Image {
		t.Errorf("listed kinds: %v", up.Listed)
	}
}

// The overlay gives S3 Pro S2.1 Pro's settings, inputs and per-upstream
// settings, and its free variant takes a clip as S2.1 Pro does: every run
// goes to the free id and costs nothing. S3 Pro is the one the row opens
// on and the first voice suggested (owner, 4 December 2026), with S2.1 Pro
// as its paid twin, for a day whose free requests are spent.
func TestS3ProIsAFreeVoiceWithS21ProsSettings(t *testing.T) {
	snap := Build(freeOnlyUpstream(t), s3ProFiles(t), fixtureDay)
	s3, s21 := modelByID(t, snap, "fish-audio/s3-pro"), modelByID(t, snap, "fish-audio/s2.1-pro")
	if s3.Hidden != "" || s3.Name != "S3 Pro" || s3.Maker != "Fish Audio" || len(s3.Offers) != 1 {
		t.Fatalf("S3 Pro = %+v", s3)
	}
	of, src := s3.Offers[0], s21.Offers[0]
	if !slices.Equal(slices.Sorted(maps.Keys(of.Params)), slices.Sorted(maps.Keys(src.Params))) || !slices.Contains(of.InputModalities, "audio") {
		t.Errorf("S3 Pro takes %v and %v, S2.1 Pro %v and %v", slices.Sorted(maps.Keys(of.Params)), of.InputModalities, slices.Sorted(maps.Keys(src.Params)), src.InputModalities)
	}
	r := routeOf(t, of, "fish-audio")
	if r.Free == nil || r.Free.Model != "fish-audio/s3-pro:free" || !slices.Contains(r.Free.Inputs, "audio") || len(r.Prices) != 0 {
		t.Fatalf("S3 Pro's route = %+v, free %+v", r, r.Free)
	}
	if _, ok := r.Params["response_format"]; !ok {
		t.Errorf("S3 Pro's route has no format: %v", r.Params)
	}
	// A clip to clone from goes free too.
	if _, ok := of.FreeRoute(fixtureDay, 0, 1); !ok {
		t.Error("S3 Pro has no free route")
	}
	sp := s3.Traits.Speaking
	if sp == nil || len(sp.Languages) != 70 || !slices.Contains(sp.Languages, "ru") || !slices.Contains(sp.Languages, "uk") || slices.Contains(sp.Languages, "be") {
		t.Errorf("S3 Pro speaks %+v", sp)
	}
	if f := s3.Traits.Family; f == nil || f.ID != "fish-s" || !f.Default || f.OutdatedBy != "" {
		t.Errorf("S3 Pro's family: %+v", f)
	}
	if f := s21.Traits.Family; f.Default || f.OutdatedBy != "fish-audio/s3-pro" {
		t.Errorf("S2.1 Pro's family: %+v", f)
	}
	if s3.Traits.PaidTwin != "fish-audio/s2.1-pro" || s21.Traits.PaidTwin != "" {
		t.Errorf("paid twins: S3 Pro %q, S2.1 Pro %q", s3.Traits.PaidTwin, s21.Traits.PaidTwin)
	}
	if s3.Traits.Recommend[ForSpeech] != 1 {
		t.Errorf("S3 Pro is suggested at %v", s3.Traits.Recommend)
	}
	if namesFish(snap.Untaken) {
		t.Errorf("untaken: %q", snap.Untaken)
	}
}

// When OpenRouter drops the free id, the model leaves the snapshot, so the
// store disables it, and the overlay's entry is in no source.
func TestAFreeOnlyModelLeavesWithItsFreeID(t *testing.T) {
	up := freeOnlyUpstream(t)
	up.FreeOnly = slices.DeleteFunc(up.FreeOnly, func(of Offer) bool { return of.ID == "openrouter:fish-audio/s3-pro" })
	delete(up.Listed, "fish-audio/s3-pro:free")
	snap := Build(up, s3ProFiles(t), fixtureDay)
	if hasModel(snap, "fish-audio/s3-pro") {
		t.Fatal("S3 Pro stayed")
	}
	if !slices.Contains(snap.Warnings, "overlay: model fish-audio/s3-pro is in no source") {
		t.Errorf("warnings: %q", snap.Warnings)
	}
}

// An hour whose read of the free id's endpoints fails keeps S3 Pro as the
// store has it, as a voice whose rates were not read is kept.
func TestAFreeOnlyModelWhoseEndpointsFailIsKept(t *testing.T) {
	override := beforePaidS3Pro(t)
	override["/api/v1/models/fish-audio/s3-pro:free/endpoints"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	up, err := source(fixtureServer(t, override)).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snap := Build(up, s3ProFiles(t), fixtureDay)
	if !slices.Contains(snap.Keep, "openrouter:fish-audio/s3-pro") || hasModel(snap, "fish-audio/s3-pro") {
		t.Fatalf("keep = %v", snap.Keep)
	}
	// S1's successor is S3 Pro, which this hour's snapshot is without.
	if want := []string{"model fish-audio/s1: its successor fish-audio/s3-pro is not shown"}; !slices.Equal(snap.Warnings, want) || namesFish(snap.Untaken) {
		t.Errorf("warnings %q, untaken %q", snap.Warnings, snap.Untaken)
	}
}

// Since OpenRouter serves a paid S3 Pro (16 December 2026), the sync takes
// it as any model, with the free id as its free variant: its own settings,
// its rates in bytes as the overlay says, and a warning while the overlay
// still names params_from.
func TestAPaidModelTakesOverFromTheFreeOnlyPath(t *testing.T) {
	up := fixtureUpstream(t)
	if slices.ContainsFunc(up.FreeOnly, func(of Offer) bool { return of.ID == "openrouter:fish-audio/s3-pro" }) {
		t.Fatal("a paid S3 Pro is still free-only")
	}
	snap := Build(up, embeddedFiles(t), fixtureDay)
	s3 := modelByID(t, snap, "fish-audio/s3-pro")
	of := s3.Offers[0]
	if p := pricesOf(of.Routes[0])[InputText]; p.Unit != UnitByte || of.Routes[0].Free == nil || of.Routes[0].Free.Model != "fish-audio/s3-pro:free" {
		t.Errorf("paid S3 Pro's route: %+v", of.Routes[0])
	}
	if _, ok := of.Params["voice"]; !ok {
		t.Errorf("paid S3 Pro has no voice: %v", of.Params)
	}
	if f := s3.Traits.Family; f == nil || !f.Default || f.OutdatedBy != "" {
		t.Errorf("S3 Pro's family: %+v", f)
	}
	// A run takes the free route first, so the day's limit spent offers
	// S2.1 Pro (paid_twin).
	if s3.Traits.PaidTwin != "fish-audio/s2.1-pro" {
		t.Errorf("S3 Pro's paid twin: %q", s3.Traits.PaidTwin)
	}
	if slices.ContainsFunc(snap.Warnings, func(w string) bool { return strings.Contains(w, "fish-audio/") }) || namesFish(snap.Untaken) {
		t.Errorf("warnings %q, untaken %q", snap.Warnings, snap.Untaken)
	}

	snap = Build(up, s3ProFiles(t), fixtureDay)
	want := "model fish-audio/s3-pro: params_from is set, but OpenRouter lists the model's own settings; remove it"
	if !slices.Contains(snap.Warnings, want) {
		t.Errorf("warnings %q", snap.Warnings)
	}
}

// A free-only model the overlay does not describe is taken for no model and
// named, unless the overlay hides it; one whose params_from OpenRouter does
// not list is left out with a warning.
func TestAFreeOnlyModelNeedsParamsFrom(t *testing.T) {
	up := freeOnlyUpstream(t)
	snap := Build(up, loadOverlay(t, "models: {}\n"), fixtureDay)
	line := "openrouter: fish-audio/s3-pro:free, a speech model on /models, is taken for no model: OpenRouter lists it only as this free id; name the model whose settings it takes in the overlay (params_from), or hide it"
	if hasModel(snap, "fish-audio/s3-pro") || !slices.Contains(snap.Untaken, line) {
		t.Fatalf("untaken: %q", snap.Untaken)
	}
	// Each id once.
	seen := map[string]bool{}
	for _, l := range snap.Untaken {
		id := strings.Fields(l)[1]
		if seen[id] {
			t.Errorf("%s named twice", id)
		}
		seen[id] = true
	}
	// Taken models, and the free variants of taken ones, are not named.
	for _, id := range []string{"fish-audio/s2.1-pro,", "heygen/heygen-voice-1-turbo:free,", "recraft/recraft-v4.1-flash-v2:free,"} {
		if seen[id] {
			t.Errorf("%s is named as not taken", id)
		}
	}

	snap = Build(up, loadOverlay(t, "hide:\n  - {match: fish-audio/s3-pro*, why: test}\nmodels: {}\n"), fixtureDay)
	if slices.ContainsFunc(snap.Untaken, func(l string) bool { return strings.Contains(l, "fish-audio/s3-pro") }) {
		t.Errorf("a hidden free id is named: %q", snap.Untaken)
	}

	snap = Build(up, loadOverlay(t, "models:\n  fish-audio/s3-pro: {params_from: vendor/gone}\n"), fixtureDay)
	if hasModel(snap, "fish-audio/s3-pro") || !slices.Contains(snap.Warnings, "model fish-audio/s3-pro: params_from vendor/gone, which OpenRouter does not list; left out") {
		t.Errorf("warnings %q", snap.Warnings)
	}
	snap = Build(up, loadOverlay(t, "models:\n  fish-audio/s3-pro: {params_from: microsoft/mai-image-2.7}\n"), fixtureDay)
	if hasModel(snap, "fish-audio/s3-pro") || !slices.Contains(snap.Warnings, "model fish-audio/s3-pro: params_from microsoft/mai-image-2.7 is a image model, and it is a speech one; left out") {
		t.Errorf("warnings %q", snap.Warnings)
	}
}

// A model taken from OpenRouter with no entry in the overlay is named, once;
// one the overlay describes or hides is not.
func TestUndescribedNamesAModelWithoutAnEntry(t *testing.T) {
	snap := Build(fixtureUpstream(t), loadOverlay(t, "hide:\n  - {match: fish-audio/s2-pro, why: test}\nmodels:\n  fish-audio/s1: {}\n"), fixtureDay)
	if !slices.Contains(snap.Undescribed, "fish-audio/s2.1-pro") || slices.Contains(snap.Undescribed, "fish-audio/s2-pro") || slices.Contains(snap.Undescribed, "fish-audio/s1") {
		t.Errorf("undescribed: %v", snap.Undescribed)
	}
	if len(slices.Compact(slices.Sorted(slices.Values(snap.Undescribed)))) != len(snap.Undescribed) {
		t.Errorf("a model named twice: %v", snap.Undescribed)
	}
}

// The sync logs each, one line per id.
func TestSyncOnceLogsWhatItDidNotTakeOrDescribe(t *testing.T) {
	var logged strings.Builder
	s := &Syncer{
		Source: &fakeSource{up: freeOnlyUpstream(t)},
		Files:  loadOverlay(t, "models: {}\n"),
		Store:  &fakeStore{},
		Log:    slog.New(slog.NewTextHandler(&logged, nil)),
		Now:    func() time.Time { return fixtureDay },
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	log := logged.String()
	if n := strings.Count(log, `msg="catalog model not taken; nobody can pick it" detail="openrouter: fish-audio/s3-pro:free,`); n != 1 {
		t.Errorf("S3 Pro's free id is logged %d times:\n%s", n, log)
	}
	if n := strings.Count(log, `model=fish-audio/s2.1-pro`+"\n"); n != 1 {
		t.Errorf("S2.1 Pro is logged %d times as not in the overlay:\n%s", n, log)
	}
}

func TestParamsFromIsChecked(t *testing.T) {
	for _, bad := range []string{
		"models:\n  a/x: {params_from: a/x}\n",
		"models:\n  a/x: {params_from: \"a/y:free\"}\n",
		"models:\n  a/x: {params_from: a/y}\n  a/y: {params_from: a/z}\n",
	} {
		if _, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(bad)}}); err == nil {
			t.Errorf("%q loaded", bad)
		}
	}
}

func TestPaidTwinIsChecked(t *testing.T) {
	for _, bad := range []string{
		"models:\n  a/x: {paid_twin: a/x}\n",
		"models:\n  a/x: {paid_twin: a/y}\n",
	} {
		if _, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(bad)}}); err == nil {
			t.Errorf("%q loaded", bad)
		}
	}
	if _, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte("models:\n  a/x: {paid_twin: a/y}\n  a/y: {}\n")}}); err != nil {
		t.Error(err)
	}
}
