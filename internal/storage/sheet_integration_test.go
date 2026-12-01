// SPDX-License-Identifier: Apache-2.0
//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/r2/r2test"
	"github.com/asterfield-dev/framy/internal/storage"
)

// runJob is a job of alice's or bob's of status, in batch when batch is
// not empty, as POST /api/batches leaves it.
func runJob(t *testing.T, h *harness, user int64, kind, status, batch string) int64 {
	t.Helper()
	var b *string
	if batch != "" {
		b = &batch
	}
	var id int64
	err := h.pool.QueryRow(context.Background(), `
		INSERT INTO framy.job (user_id, surface, offer_id, model_id, provider, kind, status, finished_at, batch)
		VALUES ($1, 'site', $2, 'test/image', 'openrouter', $3, $4,
		        CASE WHEN $4 IN ('done', 'failed', 'cancelled', 'expired') THEN now() END, $5)
		RETURNING id`, user, offer.ID, kind, status, b).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// keep puts data under key and records it as a file of user's: a result
// of job, or an upload when job is 0.
func keep(t *testing.T, h *harness, user, job int64, key, ctype string, data []byte, w, ht int) int64 {
	t.Helper()
	h.bucket.Put(key, r2test.Object{Data: data, ContentType: ctype})
	kind, jobID := "upload", (*int64)(nil)
	if job != 0 {
		kind, jobID = "result", &job
	}
	var id int64
	err := h.pool.QueryRow(context.Background(), `
		INSERT INTO framy.asset (user_id, kind, job_id, object_key, content_type, bytes, width, height, sha256)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		user, kind, jobID, key, ctype, len(data), w, ht, sum(data)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func solidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sheetImage decodes the sheet's object.
func sheetImage(t *testing.T, h *harness, sh storage.Sheet) image.Image {
	t.Helper()
	o, ok := h.bucket.Get(sh.Asset.Key)
	if !ok {
		t.Fatalf("no object for sheet %d at %s", sh.Asset.ID, sh.Asset.Key)
	}
	img, err := jpeg.Decode(bytes.NewReader(o.Data))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(o.Data)) != sh.Asset.Bytes || o.ContentType != "image/jpeg" {
		t.Errorf("object of %d bytes as %s, row says %d", len(o.Data), o.ContentType, sh.Asset.Bytes)
	}
	return img
}

func (h *harness) sheetKeys(t *testing.T) []string {
	t.Helper()
	var keys []string
	for _, k := range h.bucket.Keys() {
		if strings.HasPrefix(k, "sheet/") {
			keys = append(keys, k)
		}
	}
	return keys
}

func (h *harness) sheetRows(t *testing.T, user int64) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM framy.asset WHERE user_id = $1 AND kind = 'sheet'`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A clip of 10 s gives 9 frames from its first to its last, at even times,
// each cell saying when.
func TestASheetOfAClipShowsItsFramesEvenly(t *testing.T) {
	h := newHarness(t, storage.Config{Media: videoConverter(t)})
	ctx := context.Background()
	job := runJob(t, h, alice, "video", "done", "")
	clipID := keep(t, h, alice, job, "out/clip.mp4", "video/mp4", clip(t, "10"), 320, 180)

	sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: job, Frames: 9, Side: 320}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sh.Made || sh.Asset.ID == 0 || sh.Asset.Kind != "sheet" || sh.Asset.ContentType != "image/jpeg" ||
		!strings.HasPrefix(sh.Asset.Key, "sheet/") || !strings.HasSuffix(sh.Asset.Key, ".jpg") || sh.URL == "" {
		t.Fatalf("%+v", sh)
	}
	// 3 × 3 frames of 320 × 180 with a gap of 5 px between them.
	if sh.Asset.Width != 970 || sh.Asset.Height != 550 {
		t.Errorf("a sheet of %d×%d", sh.Asset.Width, sh.Asset.Height)
	}
	if b := sheetImage(t, h, sh).Bounds(); b.Dx() != 970 || b.Dy() != 550 {
		t.Errorf("the JPEG is %v", b)
	}
	if len(sh.Cells) != 9 {
		t.Fatalf("%d cells", len(sh.Cells))
	}
	// 300 frames at 30 a second: frames 0, 37, 75, … 299.
	for i, c := range sh.Cells {
		want := math.Round(float64(i)*299/8) / 30
		if c.N != i+1 || c.File != clipID || c.Result != 1 || c.At == nil || math.Abs(*c.At-want) > 0.002 {
			t.Errorf("cell %d: %+v (at %v), want at %.3f", i+1, c, deref(c.At), want)
		}
	}
	var of []int64
	var cells string
	if err := h.pool.QueryRow(ctx, `SELECT sheet_of, sheet_cells::text FROM framy.asset WHERE id = $1`, sh.Asset.ID).Scan(&of, &cells); err != nil ||
		len(of) != 1 || of[0] != clipID || !strings.Contains(cells, `"at": 0`) {
		t.Errorf("row: %v %s %v", of, cells, err)
	}
	h.workIsEmpty(t)

	// Asked again, the sheet is found, not drawn.
	again, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: job, Frames: 9, Side: 320}, nil)
	if err != nil || again.Made || again.Asset.ID != sh.Asset.ID || again.Asset.Width != 970 || len(again.Cells) != 9 ||
		*again.Cells[8].At != *sh.Cells[8].At || again.URL == "" {
		t.Fatalf("again: %+v, %v", again, err)
	}
	if keys := h.sheetKeys(t); len(keys) != 1 {
		t.Errorf("sheets in the bucket: %v", keys)
	}
	// Other frames are another sheet.
	four, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: job, Frames: 4, Side: 320}, nil)
	if err != nil || !four.Made || four.Asset.ID == sh.Asset.ID || len(four.Cells) != 4 || *four.Cells[3].At < 9.9 {
		t.Fatalf("four frames: %+v, %v", four, err)
	}
	if u, err := h.store.Usage(ctx, alice); err != nil || u.Files != 3 {
		t.Errorf("usage %+v, %v: the clip and two sheets", u, err)
	}
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// A run of 4 pictures, one job each in one batch, is a sheet of 4 cells
// at each density, numbered as the run's results.
func TestASheetOfARunOfPicturesAtEachDensity(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	colours := []color.NRGBA{{R: 220, A: 255}, {G: 200, A: 255}, {B: 220, A: 255}, {R: 230, G: 220, A: 255}}
	var jobs, files []int64
	for i, c := range colours {
		job := runJob(t, h, alice, "image", "done", "press-1")
		jobs = append(jobs, job)
		files = append(files, keep(t, h, alice, job, fmt.Sprintf("out/%d.png", i), "image/png", solidPNG(t, 400, 300, c), 400, 300))
	}
	// Another press of hers is not part of the run.
	other := runJob(t, h, alice, "image", "done", "press-2")
	keep(t, h, alice, other, "out/other.png", "image/png", solidPNG(t, 400, 300, colours[0]), 400, 300)

	for _, c := range []struct {
		side, w, h, cellW, cellH int
	}{
		{192, 387, 291, 192, 144},
		{320, 645, 485, 320, 240},
		{512, 1032, 776, 512, 384},
	} {
		sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: jobs[0], Frames: 9, Side: c.side}, nil)
		if err != nil {
			t.Fatalf("%d px: %v", c.side, err)
		}
		if !sh.Made || sh.Asset.Width != c.w || sh.Asset.Height != c.h || len(sh.Cells) != 4 {
			t.Fatalf("%d px: %+v", c.side, sh)
		}
		img := sheetImage(t, h, sh)
		gap := (c.w - 2*c.cellW)
		for i, cell := range sh.Cells {
			if cell.N != i+1 || cell.File != files[i] || cell.Result != i+1 || cell.At != nil {
				t.Errorf("%d px, cell %d: %+v", c.side, i+1, cell)
			}
			// The middle of each cell is its picture's colour, in reading
			// order.
			x, y := (i%2)*(c.cellW+gap)+c.cellW/2, (i/2)*(c.cellH+gap)+c.cellH/2
			r, g, b, _ := img.At(x, y).RGBA()
			want := colours[i]
			if diff(r>>8, want.R) > 12 || diff(g>>8, want.G) > 12 || diff(b>>8, want.B) > 12 {
				t.Errorf("%d px, cell %d at %d,%d: %d %d %d, want %v", c.side, i+1, x, y, r>>8, g>>8, b>>8, want)
			}
		}
	}
	// A sheet of pictures only has no frames: other frames find it.
	again, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: jobs[0], Frames: 16, Side: 320}, nil)
	if err != nil || again.Made {
		t.Errorf("16 frames of no clip: %+v, %v", again, err)
	}
	// Any job of the run finds the run, and its sheet.
	byThird, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: jobs[2], Frames: 9, Side: 320}, nil)
	if err != nil || byThird.Made || len(byThird.Cells) != 4 || byThird.Cells[0].File != files[0] {
		t.Errorf("by its third job: %+v, %v", byThird, err)
	}
	if n := h.sheetRows(t, alice); n != 3 {
		t.Errorf("%d sheets kept", n)
	}

	// Files by id, in the order given, with an SVG, which shows as a blank
	// of its shape.
	svg := keep(t, h, alice, 0, "in/mark.svg", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 100, 50)
	sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{files[2], svg}, Frames: 9, Side: 192}, nil)
	if err != nil || len(sh.Cells) != 2 || sh.Cells[0].File != files[2] || sh.Cells[1].File != svg || sh.Cells[0].Result != 0 {
		t.Fatalf("files: %+v, %v", sh, err)
	}
	h.workIsEmpty(t)
}

func diff(a uint32, b uint8) uint32 {
	if a > uint32(b) {
		return a - uint32(b)
	}
	return uint32(b) - a
}

// Four clips share the 36 cells: 9 frames each, whatever was asked.
func TestTheClipsOfARunShareTheSheet(t *testing.T) {
	h := newHarness(t, storage.Config{Media: videoConverter(t)})
	data := clip(t, "1")
	var first int64
	for i := range 4 {
		job := runJob(t, h, alice, "video", "done", "press-v")
		if first == 0 {
			first = job
		}
		keep(t, h, alice, job, fmt.Sprintf("out/v%d.mp4", i), "video/mp4", data, 320, 180)
	}
	sh, err := h.store.Sheet(context.Background(), alice, storage.SheetRequest{Run: first, Frames: 16, Side: 192}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Cells) != 36 {
		t.Fatalf("%d cells", len(sh.Cells))
	}
	for i, c := range sh.Cells {
		if c.Result != i/9+1 || c.At == nil || (i%9 == 0) != (*c.At == 0) {
			t.Errorf("cell %d: %+v at %v", i+1, c, deref(c.At))
		}
	}
}

// Somebody else's run or file is not found, as one that does not exist,
// and nothing is drawn.
func TestASheetIsOfThePersonsOwnFilesOnly(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	job := runJob(t, h, alice, "image", "done", "press-a")
	res := keep(t, h, alice, job, "out/a.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	up := keep(t, h, alice, 0, "in/a.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{G: 200, A: 255}), 64, 64)
	bobs := keep(t, h, bob, 0, "in/b.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{B: 200, A: 255}), 64, 64)
	bobsJob := runJob(t, h, bob, "image", "done", "press-a")

	for _, c := range []struct {
		name string
		req  storage.SheetRequest
	}{
		{"her run", storage.SheetRequest{Run: job}},
		{"her result", storage.SheetRequest{Files: []int64{res}}},
		{"her upload", storage.SheetRequest{Files: []int64{up}}},
		{"his and hers", storage.SheetRequest{Files: []int64{bobs, up}}},
		{"no such run", storage.SheetRequest{Run: job + 1000}},
		{"no such file", storage.SheetRequest{Files: []int64{bobs, bobs + 1000}}},
	} {
		c.req.Frames, c.req.Side = 9, 192
		if _, err := h.store.Sheet(ctx, bob, c.req, nil); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// His own run of the same press name holds only his jobs, and made
	// nothing.
	if _, err := h.store.Sheet(ctx, bob, storage.SheetRequest{Run: bobsJob, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoResults) {
		t.Errorf("his own empty run: %v", err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 {
		t.Errorf("drawn: %v", keys)
	}
}

func TestASheetWaitsForItsRunToEnd(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	img := solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255})
	done := runJob(t, h, alice, "image", "done", "press-r")
	keep(t, h, alice, done, "out/r.png", "image/png", img, 64, 64)
	running := runJob(t, h, alice, "image", "running", "press-r")
	alone := runJob(t, h, alice, "image", "queued", "")
	failed := runJob(t, h, alice, "image", "failed", "")
	deleted := runJob(t, h, alice, "image", "done", "")
	keep(t, h, alice, deleted, "out/d.png", "image/png", img, 64, 64)
	if _, err := h.pool.Exec(ctx, `UPDATE framy.job SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		run  int64
		want error
	}{
		{"a job of the press still running", done, storage.ErrRunActive},
		{"the running job itself", running, storage.ErrRunActive},
		{"queued", alone, storage.ErrRunActive},
		{"failed without a file", failed, storage.ErrNoResults},
		{"deleted", deleted, storage.ErrNotFound},
	} {
		if _, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: c.run, Frames: 9, Side: 192}, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := h.pool.Exec(ctx, `UPDATE framy.job SET status = 'failed', finished_at = now() WHERE id = $1`, running); err != nil {
		t.Fatal(err)
	}
	if sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Run: done, Frames: 9, Side: 192}, nil); err != nil || len(sh.Cells) != 1 {
		t.Errorf("once the press ended: %+v, %v", sh, err)
	}
}

func TestASheetShowsNoSoundAndNoSheet(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	sound := keep(t, h, alice, 0, "in/s.mp3", "audio/mpeg", []byte("ID3"), 0, 0)
	var fe *storage.FileError
	if _, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{pic, sound}, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoPicture) ||
		!errors.As(err, &fe) || fe.File != sound {
		t.Errorf("a sound: %v", err)
	}
	sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{sh.Asset.ID}, Frames: 9, Side: 192}, nil); !errors.Is(err, storage.ErrNoPicture) {
		t.Errorf("a sheet of a sheet: %v", err)
	}
}

// The same sheet asked for at once is drawn once, and waits for its gate.
func TestTheSameSheetAskedTogetherIsDrawnOnce(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 640, 480, color.NRGBA{R: 200, A: 255}), 640, 480)
	var gates atomic.Int32
	open := make(chan struct{})
	gate := func(ctx context.Context) (func(), error) {
		gates.Add(1)
		select {
		case <-open:
			return func() {}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	const n = 4
	var wg sync.WaitGroup
	got := make([]storage.Sheet, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			got[i], errs[i] = h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 320}, gate)
		})
	}
	// Every request is in before the gate opens.
	time.Sleep(200 * time.Millisecond)
	close(open)
	wg.Wait()
	made := 0
	for i := range n {
		if errs[i] != nil || got[i].Asset.ID != got[0].Asset.ID || len(got[i].Cells) != 1 {
			t.Errorf("request %d: %+v, %v", i, got[i], errs[i])
		}
		if got[i].Made {
			made++
		}
	}
	if made != 1 || gates.Load() != 1 {
		t.Errorf("drawn %d times through %d gates", made, gates.Load())
	}
	if keys := h.sheetKeys(t); len(keys) != 1 {
		t.Errorf("sheets in the bucket: %v", keys)
	}
}

// A sheet goes with any file it shows, however that file goes.
func TestASheetGoesWithItsFiles(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	img := solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255})
	a := keep(t, h, alice, 0, "in/a.png", "image/png", img, 64, 64)
	b := keep(t, h, alice, 0, "in/b.png", "image/png", img, 64, 64)
	sheet := func(files ...int64) storage.Sheet {
		t.Helper()
		sh, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: files, Frames: 9, Side: 192}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sh
	}
	both, onlyB := sheet(a, b), sheet(b)

	// Deleting a file.
	if err := h.store.Delete(ctx, alice, a); err != nil {
		t.Fatal(err)
	}
	if h.assetExists(t, both.Asset.ID) || !h.assetExists(t, onlyB.Asset.ID) || !h.assetExists(t, b) {
		t.Error("deleting a: the wrong sheets went")
	}
	if _, ok := h.bucket.Get(both.Asset.Key); ok {
		t.Error("the sheet's object stayed")
	}

	// The sweep of an upload no job took.
	aged(t, h, b, 2*time.Hour)
	if n, err := h.store.SweepUploads(ctx, time.Hour); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if h.assetExists(t, onlyB.Asset.ID) {
		t.Error("the sweep left a sheet of what it took")
	}

	// A deleted job's results and the uploads only it took.
	in := keep(t, h, alice, 0, "in/c.png", "image/png", img, 64, 64)
	job := takenBy(t, h, "done", in)
	res := keep(t, h, alice, job, "out/c.png", "image/png", img, 64, 64)
	ofRun, ofInput := sheet(res), sheet(in)
	if _, err := h.store.DeleteJobFiles(ctx, alice, job); err != nil {
		t.Fatal(err)
	}
	if h.assetExists(t, ofRun.Asset.ID) || h.assetExists(t, ofInput.Asset.ID) {
		t.Error("a deleted job left sheets of its files")
	}

	// Every file of the person, sheets with them.
	d := keep(t, h, alice, 0, "in/d.png", "image/png", img, 64, 64)
	sheet(d)
	if n, err := h.store.DeleteAll(ctx, alice, time.Now().Add(time.Minute)); err != nil || n != 2 {
		t.Errorf("deleted %d, %v; want the file and its sheet", n, err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 {
		t.Errorf("sheets left: %v", keys)
	}
}

// A file deleted while its sheet waits to be drawn is not found: nothing
// is kept, and no object stays in the bucket.
func TestASheetOfAFileDeletedMeanwhileIsNotKept(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t)})
	ctx := context.Background()
	pic := keep(t, h, alice, 0, "in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	gate := func(context.Context) (func(), error) {
		if err := h.store.Delete(ctx, alice, pic); err != nil {
			t.Error(err)
		}
		return func() {}, nil
	}
	if _, err := h.store.Sheet(ctx, alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, gate); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("drawn of a deleted file: %v", err)
	}
	if keys := h.sheetKeys(t); len(keys) != 0 || h.sheetRows(t, alice) != 0 {
		t.Errorf("kept: %v", keys)
	}
	h.workIsEmpty(t)
}

func TestATestBotsSheetIsUnderItsPrefix(t *testing.T) {
	h := newHarness(t, storage.Config{Media: converter(t), Prefix: "test/"})
	pic := keep(t, h, alice, 0, "test/in/p.png", "image/png", solidPNG(t, 64, 64, color.NRGBA{R: 200, A: 255}), 64, 64)
	sh, err := h.store.Sheet(context.Background(), alice, storage.SheetRequest{Files: []int64{pic}, Frames: 9, Side: 192}, nil)
	if err != nil || !strings.HasPrefix(sh.Asset.Key, "test/sheet/") {
		t.Errorf("%+v, %v", sh, err)
	}
}
