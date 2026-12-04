// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// Source is where the synced offers come from: OpenRouter, or a fake in
// tests.
type Source interface {
	Fetch(context.Context) (Upstream, error)
}

// Store saves a snapshot and says when the last one was saved and from
// which catalog files (Snapshot.FilesSHA256, "" when unknown).
type Store interface {
	SaveCatalog(context.Context, Snapshot, time.Time) (Saved, error)
	CatalogSyncedAt(context.Context) (time.Time, error)
	CatalogFilesSHA256(context.Context) (string, error)
}

// PriorStore is a store that gives back the catalog it saved: its shown
// models with their shown offers (db.Store.Catalog). A sync builds after it
// (BuildAfter).
type PriorStore interface {
	Catalog(context.Context) ([]Model, error)
}

// Saved is what a save changed, by offer id.
type Saved struct {
	Added    []string
	Restored []string
	Disabled []string
	Offers   int
	Models   int
}

// Syncer refreshes the catalog every Every, and after a failure sooner, every
// Retry. A failed sync changes nothing, so the catalog stays as the last good
// hour left it.
type Syncer struct {
	Source Source
	Files  Files
	Store  Store
	Log    *slog.Logger
	Every  time.Duration
	Retry  time.Duration
	Now    func() time.Time
	// Check lists what the price estimate cannot read in a snapshot; the
	// sync logs each line as a warning and saves the snapshot anyway.
	Check func(Snapshot) []string

	mu sync.Mutex
	// last is the snapshot the last sync saved: the catalog before, where
	// the store cannot give it back.
	last []Model
}

// Run syncs until ctx ends. After a restart it waits out what is left of the
// hour since the last sync, so a restart does not cost an extra round of
// requests, unless the last sync was built from other catalog files: a
// deploy that changed the overlay or a descriptor syncs at once, or the site
// would show the new models without what the files say of them for up to
// an hour.
//
// Only production syncs (upkeepOf in cmd/framy), so production alone reads
// and writes the files' SHA-256 in runtime_state: the test bot, on dev with
// files of its own, shares the row but never syncs and never compares.
func (s *Syncer) Run(ctx context.Context) {
	wait := s.firstWait(ctx)
	for {
		if !sleep(ctx, wait) {
			return
		}
		wait = s.Every
		if err := s.SyncOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			wait = s.Retry
		}
	}
}

// firstWait is how long a start waits before its first sync: nothing when
// the last sync's time or files are unknown or its files differ from these.
func (s *Syncer) firstWait(ctx context.Context) time.Duration {
	last, err := s.Store.CatalogSyncedAt(ctx)
	if err != nil {
		s.Log.Warn("catalog sync time unknown; syncing now", "error", err)
		return 0
	}
	if last.IsZero() {
		return 0
	}
	files, err := s.Store.CatalogFilesSHA256(ctx)
	switch {
	case err != nil:
		s.Log.Warn("catalog files of the last sync unknown; syncing now", "error", err)
		return 0
	case files == "" || files != s.Files.SHA256:
		s.Log.Info("catalog files changed since the last sync; syncing now")
		return 0
	}
	return max(0, s.Every-s.now().Sub(last))
}

// SyncOnce fetches, builds and saves one snapshot.
func (s *Syncer) SyncOnce(ctx context.Context) error {
	started := s.now()
	up, err := s.Source.Fetch(ctx)
	if err != nil {
		metrics.CatalogSyncFailures.Inc()
		s.Log.Error("catalog fetch failed; catalog unchanged", "error", err)
		return err
	}
	snap := BuildAfter(s.prior(ctx), up, s.Files, started)
	for _, w := range snap.Warnings {
		s.Log.Warn("catalog overlay mismatch", "detail", w)
	}
	for _, id := range snap.Keep {
		s.Log.Warn("catalog offer not refreshed; kept as it was", "offer", id, "why", up.Why[id])
	}
	for _, kind := range snap.KeepKinds {
		s.Log.Warn("catalog listing not read; its models kept as they were", "kind", string(kind), "why", up.Unread[kind])
	}
	for _, w := range up.Unreadable {
		s.Log.Warn("catalog entry not understood; skipped", "detail", w)
	}
	for _, w := range snap.Untaken {
		s.Log.Warn("catalog model not taken; nobody can pick it", "detail", w)
	}
	for _, id := range snap.Undescribed {
		s.Log.Warn("catalog model not in the overlay; it has no family, languages or mark until it is", "model", id)
	}
	if len(up.NoDiscount) > 0 {
		s.Log.Warn("catalog discounts not read; those offers show their listed price until the next sync",
			"offers", len(up.NoDiscount), "first", up.NoDiscount[0])
	}
	discounted := 0
	for _, of := range snap.Offers() {
		if slices.ContainsFunc(of.Routes, func(r Route) bool { return r.Discount > 0 }) {
			discounted++
		}
	}
	var unpriced []string
	if s.Check != nil {
		unpriced = s.Check(snap)
	}
	for _, w := range unpriced {
		s.Log.Warn("catalog price not understood", "detail", w)
	}
	// A parameter no field of the vocabulary maps: an agent cannot set it,
	// and its card lists it under unmapped until catalog/fields.yaml does.
	unmapped, unsendable := s.Files.Vocabulary.Unmapped(snap)
	for _, w := range unmapped {
		s.Log.Warn("catalog field not mapped", "detail", w)
	}
	// A field an offer cannot send is left off its card until it can.
	for _, w := range unsendable {
		s.Log.Warn("catalog field cannot be sent", "detail", w, "why", "the catalog names no one upstream for the video's own setting")
	}
	saved, err := s.Store.SaveCatalog(ctx, snap, started)
	if err != nil {
		metrics.CatalogSyncFailures.Inc()
		s.Log.Error("catalog save failed; catalog unchanged", "error", err)
		return err
	}
	s.mu.Lock()
	s.last = ShownModels(snap.Models)
	s.mu.Unlock()
	metrics.CatalogSyncs.Inc()
	s.Log.Info("catalog synced",
		"models", saved.Models, "offers", saved.Offers,
		"added", saved.Added, "restored", saved.Restored, "disabled", saved.Disabled,
		"kept", len(snap.Keep), "kept_kinds", len(snap.KeepKinds), "warnings", len(snap.Warnings), "untaken", len(snap.Untaken), "undescribed", len(snap.Undescribed), "unpriced", len(unpriced), "unmapped", len(unmapped), "unsendable", len(unsendable), "discounted", discounted,
		"took", s.now().Sub(started).Round(time.Millisecond).String())
	return nil
}

// prior is the catalog before a build: the store's, else the one the last
// sync saved, nil before the first.
func (s *Syncer) prior(ctx context.Context) []Model {
	if ps, ok := s.Store.(PriorStore); ok {
		models, err := ps.Catalog(ctx)
		switch {
		case err != nil:
			s.Log.Warn("catalog before not read; building after the last sync's", "error", err)
		case len(models) > 0:
			return models
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
