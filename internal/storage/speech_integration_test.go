// SPDX-License-Identifier: Apache-2.0
//go:build integration

package storage_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/storage"
)

// voiceJob is a finished voice of user's.
func voiceJob(t *testing.T, h *harness, user int64) int64 {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/voice', 'speech', 'Test voice', 'test') ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		 VALUES ('openrouter:test/voice', 'test/voice', 'openrouter', 'test/voice', 'Test voice', now()) ON CONFLICT DO NOTHING`,
	} {
		if _, err := h.pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var id int64
	err := h.pool.QueryRow(ctx, `
		INSERT INTO framy.job (user_id, surface, offer_id, model_id, provider, kind, prompt, settings, status, finished_at)
		VALUES ($1, 'site', 'openrouter:test/voice', 'test/voice', 'openrouter', 'speech', 'Привіт', '{"voice": "Kore", "response_format": "mp3"}', 'done', now())
		RETURNING id`, user).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A voice is kept as the sound its bytes say, from the answer and from a
// link, with no thumbnail; a voice run that brings a picture keeps nothing.
func TestAVoiceIsKeptAsASound(t *testing.T) {
	h := newHarness(t, storage.Config{})
	ctx := context.Background()
	id := voiceJob(t, h, alice)
	mp3 := []byte("ID3\x04\x00\x00\x00\x00\x00\x00 a voice")
	links := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(mp3)
	}))
	defer links.Close()
	j := jobs.Job{ID: id, UserID: alice, Kind: catalog.Speech}
	err := h.store.Keep(ctx, j, []jobs.Result{
		{ContentType: "application/octet-stream", Data: []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00")},
		{URL: links.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.store.Results(ctx, id)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	for i, want := range []struct{ contentType, ext string }{{"audio/wav", ".wav"}, {"audio/mpeg", ".mp3"}} {
		a := got[i]
		o, ok := h.bucket.Get(a.Key)
		if a.ContentType != want.contentType || !strings.HasSuffix(a.Key, want.ext) || !ok || o.ContentType != want.contentType {
			t.Errorf("kept %s as %s, served as %q", a.Key, a.ContentType, o.ContentType)
		}
		if a.Thumb != nil {
			t.Errorf("%s has a thumbnail", a.Key)
		}
	}

	png := pngBytes(t, 4, 4, 255)
	other := voiceJob(t, h, alice)
	if err := h.store.Keep(ctx, jobs.Job{ID: other, UserID: alice, Kind: catalog.Speech}, []jobs.Result{{ContentType: "image/png", Data: png}}); err == nil {
		t.Error("a picture was kept as a voice")
	}
	image := doneJob(t, h, alice)
	if err := h.store.Keep(ctx, jobs.Job{ID: image, UserID: alice, Kind: catalog.Image}, []jobs.Result{{ContentType: "audio/mpeg", Data: mp3}}); err == nil {
		t.Error("a sound was kept as a picture")
	}
	if n := len(h.bucket.Keys()); n != 2 {
		t.Errorf("%d objects in the bucket, want the voice's 2", n)
	}
	h.workIsEmpty(t)
}

// The thumbnails' pass leaves a sound alone: there is nothing to draw.
func TestTheThumbnailsPassLeavesASoundAlone(t *testing.T) {
	h := newHarness(t, storage.Config{Media: thumbConverter(t)})
	ctx := context.Background()
	id := voiceJob(t, h, alice)
	key := "u/3001/out/voice.mp3"
	h.bucket.Put(key, r2test.Object{Data: []byte("ID3\x04"), ContentType: "audio/mpeg"})
	var asset int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO framy.asset (user_id, kind, job_id, object_key, content_type, bytes, sha256)
		VALUES ($1, 'result', $2, $3, 'audio/mpeg', 4, 'x') RETURNING id`, alice, id, key).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if made, err := h.store.FillThumbs(ctx, 5); err != nil || made != 0 {
		t.Fatalf("made %d: %v", made, err)
	}
	var tries int
	_ = h.pool.QueryRow(ctx, `SELECT thumb_tries FROM framy.asset WHERE id=$1`, asset).Scan(&tries)
	if tries != 0 {
		t.Errorf("the sound was tried %d times", tries)
	}
}
