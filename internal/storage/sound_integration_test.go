// SPDX-License-Identifier: Apache-2.0
//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/storage"
)

// A sound of the person's is read whole, with its length, for a voice made
// at Google; anyone else's, a picture, and one over the limit are not.
func TestASoundIsReadForAVoice(t *testing.T) {
	h := newHarness(t, storage.Config{})
	ctx := context.Background()
	wav := append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 64)...)
	h.bucket.Put("u/3001/in/voice.wav", r2test.Object{Data: wav, ContentType: "audio/wav"})
	var id int64
	err := h.pool.QueryRow(ctx, `
		INSERT INTO framy.asset (user_id, kind, object_key, content_type, bytes, sha256, seconds)
		VALUES ($1, 'upload', 'u/3001/in/voice.wav', 'audio/wav', $2, $3, 14.5) RETURNING id`, alice, len(wav), sum(wav)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	a, data, err := h.store.Sound(ctx, alice, id, 1<<20)
	if err != nil || !bytes.Equal(data, wav) || a.ContentType != "audio/wav" || a.Seconds != 14.5 {
		t.Fatalf("%+v, %d bytes, %v", a, len(data), err)
	}
	if _, _, err := h.store.Sound(ctx, bob, id, 1<<20); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("bob reads alice's: %v", err)
	}
	if _, _, err := h.store.Sound(ctx, alice, id, 10); !errors.Is(err, storage.ErrTooBig) {
		t.Errorf("over the limit: %v", err)
	}
	pic := upload(t, h, alice, "u/3001/in/p.png", pngBytes(t, 8, 8, 255))
	if _, _, err := h.store.Sound(ctx, alice, pic, 1<<20); !errors.Is(err, storage.ErrNotSound) {
		t.Errorf("a picture: %v", err)
	}
}
