// SPDX-License-Identifier: Apache-2.0
//go:build integration

package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/storage"
)

// A sheet through the API and the real store: drawn once, found after,
// and nobody else's.
func TestASheetComesThroughTheAPI(t *testing.T) {
	conv := &media.Converter{}
	if err := conv.Check(context.Background()); err != nil {
		if os.Getenv("FRAMY_MEDIA_TESTS") != "" {
			t.Fatalf("ffmpeg: %v", err)
		}
		t.Skipf("ffmpeg cannot run the media tests here: %v", err)
	}
	w := newWorld(t)
	bucket := r2test.New(t)
	files, err := storage.New(storage.Config{
		Pool: w.pool, Bucket: bucket.Client(t), Media: conv, Work: media.Work{Root: filepath.Join(t.TempDir(), "work")},
		Fetch: http.DefaultClient, Log: quiet,
		Notify: func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	in := w.instance(func(o *rigOptions) {
		prev := o.cfg
		o.cfg = func(c *Config) {
			if prev != nil {
				prev(c)
			}
			c.Uploads, c.Links, c.Sheets = files, files, files
		}
	})
	resp := in.do(alice, http.MethodPost, "/api/uploads", bytes.NewReader(aPNG(t)), "Content-Type", "image/png")
	m := jsonOf(t, resp)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %v", resp.StatusCode, m)
	}
	photo := int64(m["id"].(float64))
	body := fmt.Sprintf(`{"files":[%d],"density":"low"}`, photo)

	resp = in.do(alice, http.MethodPost, sheetsPath, strings.NewReader(body), "Content-Type", "application/json")
	m = jsonOf(t, resp)
	file, _ := m["file"].(map[string]any)
	cells, _ := m["cells"].([]any)
	if resp.StatusCode != http.StatusCreated || file["content_type"] != "image/jpeg" || len(cells) != 1 {
		t.Fatalf("%d %v", resp.StatusCode, m)
	}
	// One cell of 192 × 144: the photo is 64 × 48 and grows to its cell.
	if link, _ := file["url"].(string); !strings.HasPrefix(link, bucket.URL) || file["width"] != 192.0 || file["height"] != 144.0 {
		t.Errorf("file %v", file)
	}
	if c := cells[0].(map[string]any); c["n"] != 1.0 || c["file"] != float64(photo) {
		t.Errorf("cell %v", c)
	}

	resp = in.do(alice, http.MethodPost, sheetsPath, strings.NewReader(body), "Content-Type", "application/json")
	again := jsonOf(t, resp)
	if f, _ := again["file"].(map[string]any); resp.StatusCode != http.StatusOK || f["id"] != file["id"] {
		t.Errorf("again: %d %v", resp.StatusCode, again)
	}
	resp = in.do(bob, http.MethodPost, sheetsPath, strings.NewReader(body), "Content-Type", "application/json")
	if m := jsonOf(t, resp); resp.StatusCode != http.StatusNotFound || m["error"] != "not_found" {
		t.Errorf("bob: %d %v", resp.StatusCode, m)
	}
	var sheets int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM asset WHERE kind = 'sheet'`).Scan(&sheets); err != nil || sheets != 1 {
		t.Errorf("%d sheets kept, %v", sheets, err)
	}
}
