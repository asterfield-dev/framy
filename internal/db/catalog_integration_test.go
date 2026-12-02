// SPDX-License-Identifier: Apache-2.0
//go:build integration

package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
)

func catalogStore(t *testing.T) *Store {
	t.Helper()
	store := testStore(t)
	reset := func() {
		for _, stmt := range []string{
			`TRUNCATE framy.catalog_offer, framy.catalog_model CASCADE`,
			`UPDATE framy.runtime_state SET catalog_synced_at = NULL, catalog_files_sha256 = NULL`,
		} {
			if _, err := store.pool.Exec(context.Background(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
	reset()
	t.Cleanup(reset)
	return store
}

func orOffer(id string, kind catalog.Kind) catalog.Offer {
	return catalog.Offer{
		ID: catalog.OfferID(catalog.OpenRouter, id), ModelID: id, Provider: catalog.OpenRouter, ProviderModelID: id,
		Kind: kind, Name: "Maker: " + id,
		Params: map[string]catalog.Param{"n": {Type: catalog.Boolean}},
		Routes: []catalog.Route{{Provider: "up", Prices: []catalog.Price{{Billable: "output_image", Unit: "image", CostUSD: 0.04}}}},
	}
}

func model(id string, offers ...catalog.Offer) catalog.Model {
	return catalog.Model{ID: id, Kind: offers[0].Kind, Name: id, Maker: "Maker", Offers: offers}
}

// nanoBanana is one model at two providers.
func nanoBanana() catalog.Model {
	direct := catalog.Offer{
		ID: "gemini:gemini-nano-banana-2.1", ModelID: "google/gemini-nano-banana-2.1", Provider: catalog.Gemini,
		ProviderModelID: "gemini-nano-banana-2.1", Kind: catalog.Image, Name: "Nano Banana 2.1",
		InputModalities: []string{"text", "image"},
		Params:          map[string]catalog.Param{"thinking_level": {Type: catalog.Enum, Values: []any{"minimal", "high"}}},
		Routes:          []catalog.Route{{Prices: []catalog.Price{{Billable: "output_image", Unit: "token", CostUSD: 3e-05}}}},
	}
	m := model("google/gemini-nano-banana-2.1", direct, orOffer("google/gemini-nano-banana-2.1", catalog.Image))
	m.Name, m.Maker, m.Featured = "Nano Banana 2.1", "Google", true
	m.Traits.Effort = &catalog.Effort{Parameter: "thinking_level", Values: []string{"minimal", "high"}}
	return m
}

func TestCatalogSaveShowsNanoBananaWithTwoOffers(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	expires := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	seedance := orOffer("bytedance/seedance-1-5-pro", catalog.Video)
	seedance.ExpiresOn = &expires
	preview := model("google/gemini-3-pro-image-preview", orOffer("google/gemini-3-pro-image-preview", catalog.Image))
	preview.Hidden = "a preview id"
	seedanceModel := model("bytedance/seedance-1-5-pro", seedance)
	seedanceModel.Traits.SourceVideo = &catalog.SourceVideo{MaxSeconds: 15, KeepsLength: true}
	snap := catalog.Snapshot{Models: []catalog.Model{nanoBanana(), seedanceModel, preview}}

	saved, err := store.SaveCatalog(ctx, snap, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Added) != 4 || saved.Models != 3 || saved.Offers != 4 {
		t.Fatalf("saved = %+v", saved)
	}
	models, err := store.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "google/gemini-nano-banana-2.1" {
		t.Fatalf("catalog = %+v; the hidden preview must stay out and the featured model come first", models)
	}
	nb := models[0]
	if len(nb.Offers) != 2 || nb.Offers[0].ID != "gemini:gemini-nano-banana-2.1" || nb.Offers[1].ID != "openrouter:google/gemini-nano-banana-2.1" {
		t.Fatalf("nano banana offers = %+v", nb.Offers)
	}
	if nb.Traits.Effort == nil || nb.Traits.Effort.Parameter != "thinking_level" || !nb.Featured || nb.Maker != "Google" {
		t.Fatalf("nano banana = %+v", nb)
	}
	if p := nb.Offers[0].Params["thinking_level"]; p.Type != catalog.Enum || len(p.Values) != 2 {
		t.Fatalf("params did not survive the round trip: %+v", nb.Offers[0].Params)
	}
	if r := nb.Offers[0].Routes; len(r) != 1 || r[0].Prices[0].CostUSD != 3e-05 {
		t.Fatalf("routes did not survive the round trip: %+v", r)
	}
	if got := models[1].Offers[0].ExpiresOn; got == nil || !got.Equal(expires) {
		t.Fatalf("expires_on = %v", got)
	}
	if got := models[1].Traits.SourceVideo; got == nil || !reflect.DeepEqual(*got, catalog.SourceVideo{MaxSeconds: 15, KeepsLength: true}) {
		t.Fatalf("source_video did not survive the round trip: %+v", got)
	}
	if at, err := store.CatalogSyncedAt(ctx); err != nil || !at.Equal(now) {
		t.Fatalf("synced at = %v, %v", at, err)
	}
}

// A save keeps the SHA-256 of the catalog files the snapshot was built
// from, for the next start to compare; none is kept as unknown.
func TestCatalogKeepsTheFilesItWasBuiltFrom(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	if sum, err := store.CatalogFilesSHA256(ctx); err != nil || sum != "" {
		t.Fatalf("before the first sync: %q, %v", sum, err)
	}
	t0 := time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)
	first := strings.Repeat("a", 64)
	snap := catalog.Snapshot{Models: []catalog.Model{nanoBanana()}, FilesSHA256: first}
	if _, err := store.SaveCatalog(ctx, snap, t0); err != nil {
		t.Fatal(err)
	}
	if sum, err := store.CatalogFilesSHA256(ctx); err != nil || sum != first {
		t.Fatalf("after a sync: %q, %v", sum, err)
	}
	// A snapshot that knows no files (a test's, or a caller's that did not
	// load them) leaves the next start to sync at once.
	snap.FilesSHA256 = ""
	if _, err := store.SaveCatalog(ctx, snap, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if sum, err := store.CatalogFilesSHA256(ctx); err != nil || sum != "" {
		t.Fatalf("after a sync of unknown files: %q, %v", sum, err)
	}
}

func TestCatalogDisablesWhatLeftAndRestoresWhatCameBack(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	gone := model("vendor/gone", orOffer("vendor/gone", catalog.Image))
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana(), gone}}, t0); err != nil {
		t.Fatal(err)
	}

	saved, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana()}}, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.Disabled, []string{"openrouter:vendor/gone"}) || len(saved.Added) != 0 {
		t.Fatalf("saved = %+v", saved)
	}
	var offerOff, modelOff *time.Time
	if err := store.pool.QueryRow(ctx, `
		SELECT o.disabled_at, m.disabled_at FROM catalog_offer o JOIN catalog_model m ON m.id = o.model_id
		WHERE o.id = 'openrouter:vendor/gone'`).Scan(&offerOff, &modelOff); err != nil {
		t.Fatal(err)
	}
	if offerOff == nil || modelOff == nil || !offerOff.Equal(t0.Add(time.Hour)) {
		t.Fatalf("disabled_at offer = %v, model = %v", offerOff, modelOff)
	}
	models, err := store.Catalog(ctx)
	if err != nil || len(models) != 1 {
		t.Fatalf("catalog = %+v, %v", models, err)
	}

	// The direct offer leaving takes one offer, not the model.
	onlyOR := nanoBanana()
	onlyOR.Offers = onlyOR.Offers[1:]
	if saved, err = store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{onlyOR, gone}}, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.Restored, []string{"openrouter:vendor/gone"}) || !slices.Equal(saved.Disabled, []string{"gemini:gemini-nano-banana-2.1"}) {
		t.Fatalf("saved = %+v", saved)
	}
	if models, err = store.Catalog(ctx); err != nil || len(models) != 2 || len(models[0].Offers) != 1 {
		t.Fatalf("catalog = %+v, %v", models, err)
	}
}

func TestCatalogKeepsAnOfferItCouldNotRefresh(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	krea := model("krea/k3-edit", orOffer("krea/k3-edit", catalog.Image))
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana(), krea}}, t0); err != nil {
		t.Fatal(err)
	}
	saved, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana()}, Keep: []string{"openrouter:krea/k3-edit"}}, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Disabled) != 0 {
		t.Fatalf("a kept offer was disabled: %+v", saved)
	}
	var fetched time.Time
	if err := store.pool.QueryRow(ctx, `SELECT fetched_at FROM catalog_offer WHERE id = 'openrouter:krea/k3-edit'`).Scan(&fetched); err != nil || !fetched.Equal(t0) {
		t.Fatalf("fetched_at = %v, %v; a kept offer is left as it was", fetched, err)
	}
}

// A sync whose speech list was not read (Snapshot.KeepKinds) refreshes the
// images and leaves every voice as it was, a hidden one too; a voice already
// disabled stays so, and an image the sync no longer has is disabled as
// ever.
func TestCatalogKeepsTheVoicesWhenTheirListIsNotRead(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	voice := model("elevenlabs/eleven-v4", orOffer("elevenlabs/eleven-v4", catalog.Speech))
	hidden := model("sesame/csm-1b", orOffer("sesame/csm-1b", catalog.Speech))
	hidden.Hidden = "an English-only base model"
	gone := model("vendor/old-voice", orOffer("vendor/old-voice", catalog.Speech))
	krea := model("krea/k3-edit", orOffer("krea/k3-edit", catalog.Image))
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana(), krea, voice, hidden, gone}}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana(), krea, voice, hidden}}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	nb := nanoBanana()
	nb.Description = "refreshed"
	saved, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nb}, KeepKinds: []catalog.Kind{catalog.Speech}}, t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.Disabled, []string{"openrouter:krea/k3-edit"}) || len(saved.Restored) != 0 {
		t.Fatalf("disabled %v, restored %v", saved.Disabled, saved.Restored)
	}
	for id, want := range map[string]bool{
		"openrouter:elevenlabs/eleven-v4": false,
		"openrouter:sesame/csm-1b":        false,
		"openrouter:vendor/old-voice":     true,
	} {
		var off bool
		if err := store.pool.QueryRow(ctx, `SELECT disabled_at IS NOT NULL FROM catalog_offer WHERE id = $1`, id).Scan(&off); err != nil || off != want {
			t.Errorf("%s disabled %v, want %v (%v)", id, off, want, err)
		}
	}
	var desc string
	if err := store.pool.QueryRow(ctx, `SELECT description FROM catalog_model WHERE id = 'google/gemini-nano-banana-2.1'`).Scan(&desc); err != nil || desc != "refreshed" {
		t.Errorf("the image was not refreshed: %q, %v", desc, err)
	}
}

func TestCatalogRefusesToLoseMostOfOpenRouter(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	var many []catalog.Model
	for i := range 12 {
		id := fmt.Sprintf("vendor/m%02d", i)
		many = append(many, model(id, orOffer(id, catalog.Image)))
	}
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: many}, t0); err != nil {
		t.Fatal(err)
	}
	_, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: many[:5]}, t0.Add(time.Hour))
	if !errors.Is(err, ErrCatalogShrank) {
		t.Fatalf("err = %v, want ErrCatalogShrank", err)
	}
	var off int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM catalog_offer WHERE disabled_at IS NOT NULL`).Scan(&off); err != nil || off != 0 {
		t.Fatalf("%d offers disabled by a refused sync, %v", off, err)
	}
	// Losing a few is an ordinary hour.
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: many[:9]}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogLeavesUnchangedRowsAlone(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	snap := catalog.Snapshot{Models: []catalog.Model{nanoBanana()}}
	for _, at := range []time.Time{t0, t0.Add(time.Hour)} {
		if _, err := store.SaveCatalog(ctx, snap, at); err != nil {
			t.Fatal(err)
		}
	}
	var modelUpdated, offerUpdated, fetched time.Time
	if err := store.pool.QueryRow(ctx, `
		SELECT m.updated_at, o.updated_at, o.fetched_at FROM catalog_model m JOIN catalog_offer o ON o.model_id = m.id
		WHERE o.id = 'gemini:gemini-nano-banana-2.1'`).Scan(&modelUpdated, &offerUpdated, &fetched); err != nil {
		t.Fatal(err)
	}
	if !modelUpdated.Equal(t0) || !offerUpdated.Equal(t0) || !fetched.Equal(t0) {
		t.Fatalf("model updated %v, offer updated %v, fetched %v: nothing moves when nothing changed", modelUpdated, offerUpdated, fetched)
	}
	// The row was not written at all: no new version, so no WAL and no
	// vacuum for a sync that found nothing new. The sync's own time is
	// kept in runtime_state.
	var updates int64
	if err := store.pool.QueryRow(ctx, `SELECT xmin::text::bigint FROM catalog_offer WHERE id = 'gemini:gemini-nano-banana-2.1'`).Scan(&updates); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCatalog(ctx, snap, t0.Add(90*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var after int64
	if err := store.pool.QueryRow(ctx, `SELECT xmin::text::bigint FROM catalog_offer WHERE id = 'gemini:gemini-nano-banana-2.1'`).Scan(&after); err != nil || after != updates {
		t.Fatalf("the offer row was rewritten by a sync that changed nothing: xmin %d -> %d, %v", updates, after, err)
	}
	if at, err := store.CatalogSyncedAt(ctx); err != nil || !at.Equal(t0.Add(90*time.Minute)) {
		t.Fatalf("catalog_synced_at = %v, %v; the sync's time still moves", at, err)
	}

	// A price change shows in updated_at.
	changed := nanoBanana()
	changed.Offers[0].Routes[0].Prices[0].CostUSD = 4e-05
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{changed}}, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `SELECT updated_at, fetched_at FROM catalog_offer WHERE id = 'gemini:gemini-nano-banana-2.1'`).Scan(&offerUpdated, &fetched); err != nil ||
		!offerUpdated.Equal(t0.Add(2*time.Hour)) || !fetched.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("offer updated %v, fetched %v, %v", offerUpdated, fetched, err)
	}
}

// A voice is a model of the catalog like any other: kept with what it
// speaks and how it is billed, and disabled, not deleted, when the sync
// stops seeing it (migration 042 lets the kind in).
func TestCatalogKeepsAVoiceAndDisablesItWhenItLeaves(t *testing.T) {
	store := catalogStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	fish := orOffer("fish-audio/s2.1-pro", catalog.Speech)
	fish.Params = map[string]catalog.Param{"voice": {Type: catalog.Text}, "speed": {Type: catalog.Range}}
	fish.Routes = []catalog.Route{{Provider: "fish-audio", Prices: []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitByte, CostUSD: 0.000015}}}}
	voice := model("fish-audio/s2.1-pro", fish)
	voice.Traits.Speaking = &catalog.Speaking{Languages: []string{"en", "ru", "uk"}, LanguageFrom: catalog.LanguageText, MaxChars: 10000}
	voice.Traits.Price = &catalog.PriceHints{AudioTokensPerSecond: 25}
	if _, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana(), voice}}, t0); err != nil {
		t.Fatal(err)
	}
	m, of, err := store.Offer(ctx, fish.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != catalog.Speech || of.Kind != catalog.Speech {
		t.Fatalf("kinds %s and %s", m.Kind, of.Kind)
	}
	if !reflect.DeepEqual(m.Traits.Speaking, voice.Traits.Speaking) {
		t.Fatalf("speaking did not survive the round trip: %+v", m.Traits.Speaking)
	}
	if p := m.Traits.Price; p == nil || p.AudioTokensPerSecond != 25 {
		t.Fatalf("price hints did not survive the round trip: %+v", p)
	}
	if !reflect.DeepEqual(of.Routes, fish.Routes) {
		t.Fatalf("routes did not survive the round trip: %+v", of.Routes)
	}

	saved, err := store.SaveCatalog(ctx, catalog.Snapshot{Models: []catalog.Model{nanoBanana()}}, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.Disabled, []string{fish.ID}) {
		t.Fatalf("saved = %+v", saved)
	}
	var kind string
	var off *time.Time
	if err := store.pool.QueryRow(ctx, `SELECT kind, disabled_at FROM catalog_model WHERE id = $1`, voice.ID).Scan(&kind, &off); err != nil {
		t.Fatal(err)
	}
	if kind != "speech" || off == nil {
		t.Fatalf("the voice's row: kind %q, disabled_at %v", kind, off)
	}
	if _, _, err := store.Offer(ctx, fish.ID); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("a voice that left is offered: %v", err)
	}
}
