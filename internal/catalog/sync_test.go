// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

type fakeSource struct {
	up    Upstream
	err   error
	calls chan struct{}
}

func (f *fakeSource) Fetch(context.Context) (Upstream, error) {
	if f.calls != nil {
		f.calls <- struct{}{}
	}
	return f.up, f.err
}

type fakeStore struct {
	mu     sync.Mutex
	last   time.Time
	saves  []Snapshot
	saveAt []time.Time
	err    error
}

func (f *fakeStore) SaveCatalog(_ context.Context, s Snapshot, now time.Time) (Saved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Saved{}, f.err
	}
	f.saves = append(f.saves, s)
	f.saveAt = append(f.saveAt, now)
	return Saved{Models: len(s.Models), Offers: len(s.Offers())}, nil
}

func (f *fakeStore) CatalogSyncedAt(context.Context) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last, nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSyncOnceSavesTheBuiltSnapshot(t *testing.T) {
	store := &fakeStore{}
	s := &Syncer{
		Source: &fakeSource{up: fixtureUpstream(t)},
		Files:  embeddedFiles(t),
		Store:  store,
		Log:    quiet(),
		Now:    func() time.Time { return fixtureDay },
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.saves) != 1 || !store.saveAt[0].Equal(fixtureDay) {
		t.Fatalf("saves = %d at %v", len(store.saves), store.saveAt)
	}
	nb := modelByID(t, store.saves[0], "google/gemini-nano-banana-2.1")
	if len(nb.Offers) != 2 {
		t.Fatalf("nano banana offers = %v", offerIDs(nb))
	}
}

func TestSyncOnceLogsWhatThePriceCannotRead(t *testing.T) {
	var logged strings.Builder
	store := &fakeStore{}
	s := &Syncer{
		Source: &fakeSource{up: fixtureUpstream(t)},
		Files:  embeddedFiles(t),
		Store:  store,
		Log:    slog.New(slog.NewTextHandler(&logged, nil)),
		Now:    func() time.Time { return fixtureDay },
		Check:  func(Snapshot) []string { return []string{"price: a/b bills output_hologram"} },
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.saves) != 1 {
		t.Fatalf("saves = %d; a price the estimate cannot read must not stop the sync", len(store.saves))
	}
	if !strings.Contains(logged.String(), "output_hologram") || !strings.Contains(logged.String(), "unpriced=1") {
		t.Fatalf("log:\n%s", logged.String())
	}
}

func TestSyncOnceSavesNothingAfterAFailedFetch(t *testing.T) {
	store := &fakeStore{}
	s := &Syncer{Source: &fakeSource{err: errors.New("down")}, Files: embeddedFiles(t), Store: store, Log: quiet()}
	if err := s.SyncOnce(context.Background()); err == nil {
		t.Fatal("a failed fetch passed")
	}
	if len(store.saves) != 0 {
		t.Fatal("a failed fetch was saved")
	}
}

func TestRunSyncsAtOnceWithoutAPastSync(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &fakeSource{err: errors.New("down"), calls: make(chan struct{}, 4)}
	s := &Syncer{Source: src, Files: embeddedFiles(t), Store: &fakeStore{}, Log: quiet(), Every: time.Hour, Retry: time.Hour}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	select {
	case <-src.calls:
	case <-time.After(5 * time.Second):
		t.Fatal("no sync at start")
	}
	cancel()
	<-done
}

func TestRunWaitsOutTheHourAfterARestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	src := &fakeSource{calls: make(chan struct{}, 4)}
	now := time.Now()
	s := &Syncer{Source: src, Files: embeddedFiles(t), Store: &fakeStore{last: now.Add(-10 * time.Minute)}, Log: quiet(), Every: time.Hour, Retry: time.Hour}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	select {
	case <-src.calls:
		t.Fatal("synced again ten minutes after the last sync")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	<-done
}

// priorStore gives back the catalog it saved last, as db.Store does.
type priorStore struct{ fakeStore }

func (p *priorStore) Catalog(context.Context) ([]Model, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.saves) == 0 {
		return nil, nil
	}
	return ShownModels(p.saves[len(p.saves)-1].Models), nil
}

// A sync builds after the catalog before: the store's where it gives it
// back, else the one the sync saved last. A model shown again after a while
// takes no short id from the one that held it meanwhile, and one failed
// read of a video's endpoints keeps the upstream it had. With no catalog
// before, the oldest by created keeps the short id.
func TestSyncBuildsAfterTheCatalogBefore(t *testing.T) {
	files, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte("models: {}\n")}})
	if err != nil {
		t.Fatal(err)
	}
	older, newer := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	image := func(model string, created time.Time, runs bool) Offer {
		of := Offer{ID: OfferID(OpenRouter, model), Provider: OpenRouter, ProviderModelID: model, Kind: Image, Name: "X: Same", Created: created}
		if runs {
			of.Routes = []Route{{Provider: "x"}}
		}
		return of
	}
	video := func(upstream string) Offer {
		return Offer{ID: "openrouter:v/clip", Provider: OpenRouter, ProviderModelID: "v/clip", Kind: Video, Name: "V: Clip",
			Routes: []Route{{Upstream: upstream}}, Created: older}
	}
	// A, the older, is hidden while no route runs it; B takes the name.
	hidden := Upstream{Offers: []Offer{image("a/same", older, false), image("b/same", newer, true), video("v-up")}}
	// A is back, and the video's endpoints did not answer.
	back := Upstream{Offers: []Offer{image("a/same", older, true), image("b/same", newer, true), video("")}, NoUpstream: []string{"openrouter:v/clip"}}

	check := func(name string, snap Snapshot, a, b, upstream string) {
		t.Helper()
		got := map[string]string{}
		for _, m := range snap.Models {
			got[m.ID] = ShortIDOf(m)
			if !m.Shown() {
				got[m.ID] = "hidden"
			}
		}
		clip := modelByID(t, snap, "v/clip").Offers[0].Routes[0].Upstream
		if got["a/same"] != a || got["b/same"] != b || clip != upstream {
			t.Errorf("%s: short ids %v, the video under %q", name, got, clip)
		}
	}
	for _, tc := range []struct {
		name  string
		store interface {
			Store
			saved() []Snapshot
		}
	}{
		{"after the last sync", &fakeStore{}},
		{"after the store's", &priorStore{}},
	} {
		src := &fakeSource{up: hidden}
		syncer := func() *Syncer {
			return &Syncer{Source: src, Files: files, Store: tc.store, Log: quiet(), Now: func() time.Time { return fixtureDay }}
		}
		s := syncer()
		if err := s.SyncOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		check(tc.name+", A hidden", tc.store.saved()[0], "hidden", "same", "v-up")
		src.up = back
		if _, fromStore := tc.store.(*priorStore); fromStore {
			// A restart: nothing in memory, the store's catalog is the one.
			s = syncer()
		}
		if err := s.SyncOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		check(tc.name+", A back", tc.store.saved()[1], "", "same", "v-up")
	}
	check("no catalog before", Build(back, files, fixtureDay), "same", "", "")
}

func (f *fakeStore) saved() []Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.saves)
}
