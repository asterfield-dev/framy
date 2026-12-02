// SPDX-License-Identifier: Apache-2.0
//go:build integration

package samples

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/migrations"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	raw := os.Getenv("FRAMY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set FRAMY_TEST_DATABASE_URL to run the database tests")
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.Contains(strings.TrimPrefix(u.Path, "/"), "test") {
		t.Fatalf("FRAMY_TEST_DATABASE_URL must point at a disposable database whose name contains \"test\", got %q", raw)
	}
	ctx := context.Background()
	bootstrap, err := os.ReadFile(filepath.Join("..", "..", "deploy", "core-init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if _, err := store.Pool().Exec(ctx, string(bootstrap)); err != nil {
		t.Fatalf("core bootstrap: %v", err)
	}
	if err := store.Migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, `TRUNCATE voice_sample`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(ctx, `TRUNCATE voice_sample`) })
	return NewStore(store.Pool())
}

func sampleOf(model, voice string) Sample {
	return Sample{
		Model: model, Voice: voice, Origin: Synced, SourceURL: "https://maker.test/" + voice + ".mp3",
		Key: KeyOf("", hexSum(mp3), "audio/mpeg"), ContentType: "audio/mpeg", Size: 74, Checksum: hexSum(mp3),
		FetchedAt: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	}
}

func TestTheTableKeepsASamplePerModelAndVoice(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	if _, err := s.Get(ctx, "m/one", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an empty table: %v", err)
	}
	for _, smp := range []Sample{sampleOf("m/one", "b"), sampleOf("m/one", "a"), sampleOf("m/two", "a")} {
		if err := s.Save(ctx, smp); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Get(ctx, "m/one", "a")
	if err != nil {
		t.Fatal(err)
	}
	want := sampleOf("m/one", "a")
	if !got.FetchedAt.Equal(want.FetchedAt) {
		t.Errorf("fetched_at %v, want %v", got.FetchedAt, want.FetchedAt)
	}
	got.FetchedAt = want.FetchedAt
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// A model's samples, by voice, and no other model's.
	rows, err := s.List(ctx, "m/one")
	if err != nil || len(rows) != 2 || rows[0].Voice != "a" || rows[1].Voice != "b" {
		t.Errorf("list %+v %v", rows, err)
	}
	if rows, err := s.List(ctx, "m/none"); err != nil || len(rows) != 0 {
		t.Errorf("an unknown model: %+v %v", rows, err)
	}
}

func TestSavingAgainReplacesTheRow(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.Save(ctx, Sample{Model: "m/one", Voice: "a", Origin: Synthesized, Key: "voice/" + hexSum(wav) + ".wav", ContentType: "audio/wav", Size: 9, Checksum: hexSum(wav), FetchedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// A maker's file found later takes the place of the one framy made.
	if err := s.Save(ctx, sampleOf("m/one", "a")); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "m/one", "a")
	if got.Origin != Synced || got.ContentType != "audio/mpeg" || got.SourceURL == "" {
		t.Errorf("row %+v", got)
	}
	if rows, _ := s.List(ctx, "m/one"); len(rows) != 1 {
		t.Errorf("%d rows for one voice", len(rows))
	}
}

func TestTheTableRefusesWhatIsNotASample(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for name, mutate := range map[string]func(*Sample){
		"an origin of no kind":    func(s *Sample) { s.Origin = "copied" },
		"a type that is no sound": func(s *Sample) { s.ContentType = "text/html" },
		"an empty file":           func(s *Sample) { s.Size = 0 },
		"a checksum of no hash":   func(s *Sample) { s.Checksum = "abc" },
	} {
		smp := sampleOf("m/one", "bad")
		mutate(&smp)
		if err := s.Save(ctx, smp); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
}

func TestDeletingARowTakesThatVoiceAndNoOther(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, k := range [][2]string{{"m/one", "a"}, {"m/one", "b"}, {"m/two", "a"}} {
		if err := s.Save(ctx, sampleOf(k[0], k[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(ctx, "m/one", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "m/one", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the row is still there: %v", err)
	}
	if _, err := s.Get(ctx, "m/one", "b"); err != nil {
		t.Errorf("another voice went too: %v", err)
	}
	if _, err := s.Get(ctx, "m/two", "a"); err != nil {
		t.Errorf("the same voice of another model went too: %v", err)
	}
	if err := s.Delete(ctx, "m/one", "a"); err != nil {
		t.Errorf("deleting what is not there: %v", err)
	}
}
