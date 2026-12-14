// SPDX-License-Identifier: Apache-2.0
//go:build integration

package samples

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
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
	if !reflect.DeepEqual(got, want) {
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

// Migrations 045, 046 and 057: the group, the name, the description and the
// facts are kept
// where a source says them and are NULL otherwise, a row written as the
// release before them writes it is read as one with none, and the table
// refuses a group it does not know.
func TestTheTableKeepsWhoseAVoiceIs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	smp := sampleOf("fish-audio/s2.1-pro", "a")
	smp.Group, smp.Name, smp.Description = Community, "Somebody さとる", "A voice."
	smp.Facts = Facts{Language: "ja", Gender: "female", Age: "young", Tones: []string{"calm"}, Uses: []string{"narration"}, Popularity: 3}
	if err := s.Save(ctx, smp); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, smp.Model, "a")
	if err != nil || !got.Info().equal(smp.Info()) {
		t.Fatalf("%+v %v", got, err)
	}
	// Saving again moves the voice between the groups and drops what is gone.
	smp.Group, smp.Description = Official, ""
	if err := s.Save(ctx, smp); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Get(ctx, smp.Model, "a"); !got.Info().equal(smp.Info()) {
		t.Errorf("%+v", got)
	}
	nulls := func(voice string) (n int) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT num_nulls(voice_group, display_name, description) FROM voice_sample WHERE model = $1 AND voice = $2`, smp.Model, voice).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := s.Save(ctx, sampleOf(smp.Model, "b")); err != nil {
		t.Fatal(err)
	}
	if nulls("a") != 1 || nulls("b") != 3 {
		t.Errorf("NULLs: %d and %d", nulls("a"), nulls("b"))
	}
	// The released binary names only the columns of 044.
	if _, err := s.pool.Exec(ctx, `INSERT INTO voice_sample (model, voice, origin, source_url, r2_key, content_type, size_bytes, checksum, fetched_at)
		VALUES ($1, 'old', 'synced', '', 'voice/x.mp3', 'audio/mpeg', 1, $2, now())`, smp.Model, hexSum(mp3)); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Get(ctx, smp.Model, "old"); err != nil || !got.Info().equal(Info{}) {
		t.Errorf("%+v %v", got, err)
	}
	for name, mutate := range map[string]func(*Sample){
		"a group of no kind":     func(s *Sample) { s.Group = "licensed" },
		"a name too long":        func(s *Sample) { s.Name = strings.Repeat("я", MaxName+1) },
		"a description too long": func(s *Sample) { s.Description = strings.Repeat("я", MaxDescription+1) },
	} {
		bad := sampleOf(smp.Model, "bad")
		mutate(&bad)
		if err := s.Save(ctx, bad); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	long := sampleOf(smp.Model, "long")
	long.Name, long.Description = strings.Repeat("я", MaxName), strings.Repeat("я", MaxDescription)
	if err := s.Save(ctx, long); err != nil {
		t.Errorf("the longest kept were refused: %v", err)
	}
	var unvalidated int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'voice_sample'::regclass AND NOT convalidated`).Scan(&unvalidated); err != nil || unvalidated != 0 {
		t.Errorf("%d constraints not validated, %v", unvalidated, err)
	}
}
